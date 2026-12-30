package dashboard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func makeUSBSysRoot(t *testing.T) (usbRoot, plainRoot string) {
	t.Helper()
	// 真实 sysfs 中 USB 设备的 device 路径包含 /usb；用目录名模拟，避免依赖符号链接权限。
	usbRoot = filepath.Join(t.TempDir(), "usb", "sys")
	if err := os.MkdirAll(filepath.Join(usbRoot, "block", "sda", "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(usbRoot, "block", "sdc", "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(usbRoot, "block", "sdc", "removable"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plainRoot = filepath.Join(t.TempDir(), "sys")
	if err := os.MkdirAll(filepath.Join(plainRoot, "block", "sdb", "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plainRoot, "block", "sdb", "removable"), []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return usbRoot, plainRoot
}

func TestBlockDiskName(t *testing.T) {
	cases := map[string]string{
		"sda1": "sda", "sda": "sda", "sdb12": "sdb", "mmcblk0p1": "mmcblk0",
		"mmcblk0": "mmcblk0", "nvme0n1p2": "nvme0n1", "loop0": "loop0", "": "",
	}
	for in, want := range cases {
		if got := blockDiskName(in); got != want {
			t.Errorf("blockDiskName(%q)=%q want %q", in, got, want)
		}
	}
}

func TestIsUSBBlockDeviceAndCandidate(t *testing.T) {
	usbSys, plainSys := makeUSBSysRoot(t)
	if !isUSBBlockDevice(usbSys, "/dev/sda1") {
		t.Fatal("设备路径包含 /usb 应判定为 USB")
	}
	if isUSBBlockDevice(plainSys, "/dev/sdb1") {
		t.Fatal("非 USB 且 removable=0 不应判定为 USB")
	}
	if !isUSBBlockDevice(usbSys, "/dev/sdc1") {
		t.Fatal("removable=1 应判定为可移除设备")
	}
	if isUSBBlockDevice(plainSys, "/dev/mmcblk0p1") {
		t.Fatal("不存在的 sysfs 设备应返回 false")
	}
	if !isFormatCandidate("/mnt/usb1_1", "/dev/sda1", usbSys) {
		t.Fatal("/mnt 下的 USB 分区应可格式化")
	}
	if isFormatCandidate("/mnt/data", "/dev/sdb1", plainSys) {
		t.Fatal("非 USB 设备不应提供格式化")
	}
	if isFormatCandidate("/mnt", "/dev/sda1", usbSys) || isFormatCandidate("/Plugin", "/dev/sda1", usbSys) {
		t.Fatal("/mnt 自身与非 /mnt 挂载不应提供格式化")
	}
	if isFormatCandidate("/mnt/data", "/dev/mtdblock9", usbSys) || isFormatCandidate("/mnt/data", "/dev/loop0", usbSys) {
		t.Fatal("系统分区与 loop 设备不应提供格式化")
	}
}

func TestValidateFormatMount(t *testing.T) {
	mounts := map[string]mountEntry{
		"/mnt/usb1_1": {Device: "/dev/sda1", Mount: "/mnt/usb1_1", FSType: "exfat"},
		"/Plugin":     {Device: "/dev/mtdblock9", Mount: "/Plugin", FSType: "jffs2"},
		"/mnt/bad":    {Device: "/dev/mtdblock9", Mount: "/mnt/bad", FSType: "jffs2"},
		"/mnt/fake":   {Device: "tmpfs", Mount: "/mnt/fake", FSType: "tmpfs"},
	}
	me, err := validateFormatMount(" /mnt/usb1_1/ ", mounts)
	if err != nil || me.Device != "/dev/sda1" || me.Mount != "/mnt/usb1_1" {
		t.Fatalf("合法挂载点校验失败: %+v err=%v", me, err)
	}
	for _, bad := range []string{"", "mnt/usb1_1", "/", "/Plugin", "/mnt", "/mnt/missing", "/mnt/bad", "/mnt/fake"} {
		if _, err := validateFormatMount(bad, mounts); err == nil {
			t.Errorf("应拒绝挂载点 %q", bad)
		}
	}
}

type fakeCmd struct {
	name string
	args []string
}

type formatHarness struct {
	m      *formatManager
	mu     sync.Mutex
	cmds   []fakeCmd
	mounts map[string]mountEntry
	sys    string
}

func newFormatHarness(t *testing.T, runHook func(h *formatHarness, name string, args []string) (string, error)) *formatHarness {
	t.Helper()
	usbSys, _ := makeUSBSysRoot(t)
	h := &formatHarness{
		sys: usbSys,
		mounts: map[string]mountEntry{
			"/":           {Device: "/dev/root", Mount: "/", FSType: "jffs2"},
			"/Plugin":     {Device: "/dev/mtdblock9", Mount: "/Plugin", FSType: "jffs2"},
			"/mnt/usb1_1": {Device: "/dev/sda1", Mount: "/mnt/usb1_1", FSType: "exfat"},
		},
	}
	m := &formatManager{
		sysRoot: h.sys,
		goos:    "linux",
		mounts: func() map[string]mountEntry {
			h.mu.Lock()
			defer h.mu.Unlock()
			out := make(map[string]mountEntry, len(h.mounts))
			for k, v := range h.mounts {
				out[k] = v
			}
			return out
		},
		lookBin: func(name string) (string, error) { return "/bin/" + name, nil },
		now:     func() time.Time { return time.Unix(1700000000, 0) },
		timeout: 5 * time.Second,
	}
	m.run = func(ctx context.Context, name string, args ...string) (string, error) {
		h.mu.Lock()
		h.cmds = append(h.cmds, fakeCmd{name: filepath.Base(name), args: append([]string{}, args...)})
		h.mu.Unlock()
		if runHook != nil {
			return runHook(h, filepath.Base(name), args)
		}
		return "", nil
	}
	h.m = m
	return h
}

func (h *formatHarness) snapshotCmds() []fakeCmd {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]fakeCmd{}, h.cmds...)
}

func waitFormatDone(t *testing.T, m *formatManager) formatStatus {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := m.status()
		if st.State == "done" || st.State == "error" || st.State == "idle" {
			if st.State != "running" {
				return st
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等待格式化任务结束超时")
	return formatStatus{}
}

func TestFormatFlowSuccess(t *testing.T) {
	h := newFormatHarness(t, func(h *formatHarness, name string, args []string) (string, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		switch name {
		case "umount":
			delete(h.mounts, "/mnt/usb1_1")
		case "mkfs.ext4":
			// 模拟 mkfs 格式化后分区仍处于未挂载状态
		case "mount":
			h.mounts["/mnt/usb1_1"] = mountEntry{Device: "/dev/sda1", Mount: "/mnt/usb1_1", FSType: "ext4"}
		}
		return "ok", nil
	})
	st, code, err := h.m.start(formatRequest{Mount: "/mnt/usb1_1", FS: "ext4"})
	if err != nil || code != http.StatusOK {
		t.Fatalf("start 失败: code=%d err=%v", code, err)
	}
	if st.State != "running" || st.Mount != "/mnt/usb1_1" || st.Device != "/dev/sda1" {
		t.Fatalf("初始状态错误: %+v", st)
	}
	final := waitFormatDone(t, h.m)
	if final.State != "done" || !strings.Contains(final.Message, "已格式化为 ext4") {
		t.Fatalf("最终状态错误: %+v", final)
	}
	cmds := h.snapshotCmds()
	want := []fakeCmd{
		{name: "sync"},
		{name: "umount", args: []string{"/mnt/usb1_1"}},
		{name: "mkfs.ext4", args: []string{"-F", "-L", "LinuxBox", "-m", "0", "/dev/sda1"}},
		{name: "mount", args: []string{"-t", "ext4", "-o", "rw,noatime", "/dev/sda1", "/mnt/usb1_1"}},
		{name: "sync"},
	}
	if len(cmds) != len(want) {
		t.Fatalf("命令序列=%+v want=%+v", cmds, want)
	}
	for i := range want {
		if cmds[i].name != want[i].name || strings.Join(cmds[i].args, " ") != strings.Join(want[i].args, " ") {
			t.Fatalf("第 %d 条命令=%+v want=%+v", i, cmds[i], want[i])
		}
	}
}

func TestFormatRejectsUnsafeRequests(t *testing.T) {
	h := newFormatHarness(t, nil)
	// 非 ext4
	if _, code, err := h.m.start(formatRequest{Mount: "/mnt/usb1_1", FS: "xfs"}); code != http.StatusBadRequest || err == nil {
		t.Fatalf("非 ext4 应拒绝: code=%d err=%v", code, err)
	}
	// 系统分区 / 闪存
	for _, mnt := range []string{"/", "/Plugin", "/mnt"} {
		if _, code, err := h.m.start(formatRequest{Mount: mnt, FS: "ext4"}); code != http.StatusBadRequest || err == nil {
			t.Fatalf("挂载点 %q 应拒绝: code=%d err=%v", mnt, code, err)
		}
	}
	// 设备不是 USB（sdb removable=0）
	h2 := newFormatHarness(t, nil)
	h2.mounts = map[string]mountEntry{
		"/mnt/data": {Device: "/dev/sdb1", Mount: "/mnt/data", FSType: "ext4"},
	}
	if _, code, err := h2.m.start(formatRequest{Mount: "/mnt/data", FS: "ext4"}); code != http.StatusBadRequest || err == nil || !strings.Contains(err.Error(), "USB") {
		t.Fatalf("非 USB 设备应拒绝: code=%d err=%v", code, err)
	}
	// 缺少 mkfs.ext4
	h3 := newFormatHarness(t, nil)
	h3.m.lookBin = func(name string) (string, error) {
		if name == "mkfs.ext4" {
			return "", errors.New("missing")
		}
		return "/bin/" + name, nil
	}
	if _, code, err := h3.m.start(formatRequest{Mount: "/mnt/usb1_1", FS: "ext4"}); code != http.StatusBadRequest || err == nil || !strings.Contains(err.Error(), "mkfs.ext4") {
		t.Fatalf("缺少 mkfs.ext4 应拒绝: code=%d err=%v", code, err)
	}
	// 非 Linux
	h4 := newFormatHarness(t, nil)
	h4.m.goos = "windows"
	if _, code, err := h4.m.start(formatRequest{Mount: "/mnt/usb1_1", FS: "ext4"}); code != http.StatusBadRequest || err == nil {
		t.Fatalf("非 Linux 应拒绝: code=%d err=%v", code, err)
	}
	// 并发任务
	h5 := newFormatHarness(t, nil)
	h5.m.mu.Lock()
	h5.m.running = true
	h5.m.mu.Unlock()
	if _, code, err := h5.m.start(formatRequest{Mount: "/mnt/usb1_1", FS: "ext4"}); code != http.StatusConflict || !errors.Is(err, errFormatBusy) {
		t.Fatalf("并发任务应返回 409: code=%d err=%v", code, err)
	}
	// 以上校验失败都不应执行任何命令
	for i, hh := range []*formatHarness{h, h2, h3, h4, h5} {
		if cmds := hh.snapshotCmds(); len(cmds) != 0 {
			t.Fatalf("第 %d 组校验失败仍执行了命令: %+v", i, cmds)
		}
	}
}

func TestFormatFailureModes(t *testing.T) {
	t.Run("umount-fail", func(t *testing.T) {
		h := newFormatHarness(t, func(h *formatHarness, name string, args []string) (string, error) {
			if name == "umount" {
				return "umount: device busy", errors.New("exit status 1")
			}
			return "", nil
		})
		if _, _, err := h.m.start(formatRequest{Mount: "/mnt/usb1_1", FS: "ext4"}); err != nil {
			t.Fatal(err)
		}
		st := waitFormatDone(t, h.m)
		if st.State != "error" || !strings.Contains(st.Error, "卸载失败") || !strings.Contains(st.Error, "device busy") {
			t.Fatalf("状态=%+v", st)
		}
		for _, c := range h.snapshotCmds() {
			if c.name == "mkfs.ext4" {
				t.Fatal("卸载失败后不应继续执行 mkfs.ext4")
			}
		}
	})
	t.Run("still-mounted", func(t *testing.T) {
		h := newFormatHarness(t, func(h *formatHarness, name string, args []string) (string, error) {
			return "", nil // umount 返回成功但挂载表未变化
		})
		if _, _, err := h.m.start(formatRequest{Mount: "/mnt/usb1_1", FS: "ext4"}); err != nil {
			t.Fatal(err)
		}
		st := waitFormatDone(t, h.m)
		if st.State != "error" || !strings.Contains(st.Error, "仍在使用中") {
			t.Fatalf("状态=%+v", st)
		}
	})
	t.Run("mkfs-fail", func(t *testing.T) {
		h := newFormatHarness(t, func(h *formatHarness, name string, args []string) (string, error) {
			switch name {
			case "umount":
				h.mu.Lock()
				delete(h.mounts, "/mnt/usb1_1")
				h.mu.Unlock()
			case "mkfs.ext4":
				return "mke2fs: Permission denied", errors.New("exit status 1")
			}
			return "", nil
		})
		if _, _, err := h.m.start(formatRequest{Mount: "/mnt/usb1_1", FS: "ext4"}); err != nil {
			t.Fatal(err)
		}
		st := waitFormatDone(t, h.m)
		if st.State != "error" || !strings.Contains(st.Error, "格式化为 ext4 失败") || !strings.Contains(st.Error, "Permission denied") {
			t.Fatalf("状态=%+v", st)
		}
		if st.Mount != "/mnt/usb1_1" || st.Device != "/dev/sda1" {
			t.Fatalf("失败状态应保留目标信息: %+v", st)
		}
	})
	t.Run("mount-fail", func(t *testing.T) {
		h := newFormatHarness(t, func(h *formatHarness, name string, args []string) (string, error) {
			switch name {
			case "umount":
				h.mu.Lock()
				delete(h.mounts, "/mnt/usb1_1")
				h.mu.Unlock()
			case "mount":
				return "mount: wrong fs type", errors.New("exit status 1")
			}
			return "", nil
		})
		if _, _, err := h.m.start(formatRequest{Mount: "/mnt/usb1_1", FS: "ext4"}); err != nil {
			t.Fatal(err)
		}
		st := waitFormatDone(t, h.m)
		if st.State != "error" || !strings.Contains(st.Error, "重新挂载失败") {
			t.Fatalf("状态=%+v", st)
		}
	})
	t.Run("mount-verify-fail", func(t *testing.T) {
		h := newFormatHarness(t, func(h *formatHarness, name string, args []string) (string, error) {
			if name == "umount" {
				h.mu.Lock()
				delete(h.mounts, "/mnt/usb1_1")
				h.mu.Unlock()
			}
			return "", nil // mount 返回成功但挂载表未出现 ext4
		})
		if _, _, err := h.m.start(formatRequest{Mount: "/mnt/usb1_1", FS: "ext4"}); err != nil {
			t.Fatal(err)
		}
		st := waitFormatDone(t, h.m)
		if st.State != "error" || !strings.Contains(st.Error, "校验失败") {
			t.Fatalf("状态=%+v", st)
		}
	})
}

func TestServerFormatEndpoints(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// 非法 JSON
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/format", strings.NewReader("{bad")))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "bad_request") {
		t.Fatalf("非法 JSON -> %d %s", rec.Code, rec.Body.String())
	}
	// GET /api/format 不允许
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/format", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Fatalf("GET /api/format -> %d allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
	// 初始 status 为 idle
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/format/status", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"idle"`) {
		t.Fatalf("status -> %d %s", rec.Code, rec.Body.String())
	}
	// 注入 fake manager 验证接口启动成功
	fh := newFormatHarness(t, func(h *formatHarness, name string, args []string) (string, error) {
		if name == "umount" {
			h.mu.Lock()
			delete(h.mounts, "/mnt/usb1_1")
			h.mu.Unlock()
		}
		if name == "mount" {
			h.mu.Lock()
			h.mounts["/mnt/usb1_1"] = mountEntry{Device: "/dev/sda1", Mount: "/mnt/usb1_1", FSType: "ext4"}
			h.mu.Unlock()
		}
		return "", nil
	})
	srv.formatter = fh.m
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/format", strings.NewReader(`{"mount":"/mnt/usb1_1","fs":"ext4"}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("POST /api/format -> %d %s", rec.Code, rec.Body.String())
	}
	waitFormatDone(t, fh.m)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/format/status", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("done status -> %d %s", rec.Code, rec.Body.String())
	}
}
