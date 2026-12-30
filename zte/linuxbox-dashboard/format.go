package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// U 盘格式化为 ext4：仅允许格式化挂载在 /mnt 下、通过 USB 接入的可移动块设备，
// 系统分区（/、/Plugin、/usercfg 等内部闪存）一律拒绝。流程：卸载 → mkfs.ext4 → 重新挂载。
const (
	formatFSAllowed = "ext4"
	formatLabel     = "LinuxBox"
	formatTimeout   = 5 * time.Minute
)

var (
	errFormatBusy = errors.New("已有格式化任务正在进行，请稍候")
	errOnlyExt4   = errors.New("仅支持格式化为 ext4")
)

type formatRequest struct {
	Mount string `json:"mount"`
	FS    string `json:"fs"`
}

type formatStatus struct {
	State      string `json:"state"` // idle | running | done | error
	Step       string `json:"step"`  // prepare | unmount | mkfs | mount | done
	Message    string `json:"message"`
	Error      string `json:"error,omitempty"`
	Mount      string `json:"mount,omitempty"`
	Device     string `json:"device,omitempty"`
	FS         string `json:"fs,omitempty"`
	StartedAt  int64  `json:"startedAt,omitempty"`
	FinishedAt int64  `json:"finishedAt,omitempty"`
}

type formatManager struct {
	mu      sync.Mutex
	running bool
	st      formatStatus

	mounts  func() map[string]mountEntry
	sysRoot string
	goos    string
	run     func(ctx context.Context, name string, args ...string) (string, error)
	lookBin func(name string) (string, error)
	now     func() time.Time
	timeout time.Duration
}

func newFormatManager() *formatManager {
	return &formatManager{
		mounts: func() map[string]mountEntry {
			b, err := os.ReadFile("/proc/mounts")
			if err != nil {
				return map[string]mountEntry{}
			}
			return parseMounts(string(b))
		},
		sysRoot: "/sys",
		goos:    runtime.GOOS,
		run: func(ctx context.Context, name string, args ...string) (string, error) {
			cmd := exec.CommandContext(ctx, name, args...)
			out, err := cmd.CombinedOutput()
			return string(out), err
		},
		lookBin: defaultLookBin,
		now:     time.Now,
		timeout: formatTimeout,
	}
}

// defaultLookBin 先查 PATH，再回退常见 sbin/bin 目录；插件进程的 PATH 在宿主环境下可能很精简。
func defaultLookBin(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	for _, dir := range []string{"/bin", "/sbin", "/usr/bin", "/usr/sbin"} {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("未找到 %s 工具", name)
}

// blockDiskName 从分区设备名推出整盘名：sda1→sda、mmcblk0p1→mmcblk0、nvme0n1p1→nvme0n1。
func blockDiskName(name string) string {
	name = path.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == "/" {
		return ""
	}
	if strings.HasPrefix(name, "mmcblk") || strings.HasPrefix(name, "nvme") {
		if i := strings.LastIndex(name, "p"); i > 0 && i < len(name)-1 && allDigits(name[i+1:]) {
			return name[:i]
		}
		return name
	}
	if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "nbd") || strings.HasPrefix(name, "ram") {
		return name
	}
	i := len(name)
	for i > 0 && name[i-1] >= '0' && name[i-1] <= '9' {
		i--
	}
	return name[:i]
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isUSBBlockDevice 判断块设备是否为 USB 外接存储：sysfs 设备路径包含 /usb，或标注为可移除（读卡器等）。
func isUSBBlockDevice(sysRoot, dev string) bool {
	if !strings.HasPrefix(dev, "/dev/") {
		return false
	}
	disk := blockDiskName(path.Base(dev))
	if disk == "" {
		return false
	}
	base := filepath.Join(sysRoot, "block", disk)
	if real, err := filepath.EvalSymlinks(filepath.Join(base, "device")); err == nil {
		if strings.Contains(strings.ToLower(filepath.ToSlash(real)), "/usb") {
			return true
		}
	}
	if b, err := os.ReadFile(filepath.Join(base, "removable")); err == nil && strings.TrimSpace(string(b)) == "1" {
		return true
	}
	return false
}

// isFormatCandidate 判断某个挂载点是否应在界面上提供「格式化为 ext4」按钮。
func isFormatCandidate(mount, dev, sysRoot string) bool {
	m := path.Clean(strings.TrimSpace(mount))
	if m == "/mnt" || !strings.HasPrefix(m, "/mnt/") {
		return false
	}
	if !strings.HasPrefix(dev, "/dev/") {
		return false
	}
	disk := blockDiskName(path.Base(dev))
	if !strings.HasPrefix(disk, "sd") && !strings.HasPrefix(disk, "mmcblk") {
		return false
	}
	return isUSBBlockDevice(sysRoot, dev)
}

// validateFormatMount 校验目标挂载点（只允许 /mnt 下的 USB 块设备分区）。
func validateFormatMount(mount string, mounts map[string]mountEntry) (mountEntry, error) {
	raw := strings.TrimSpace(mount)
	if raw == "" || !strings.HasPrefix(raw, "/") {
		return mountEntry{}, errors.New("缺少有效的 U 盘挂载点")
	}
	m := path.Clean(raw)
	if m == "/mnt" || !strings.HasPrefix(m, "/mnt/") {
		return mountEntry{}, errors.New("只能格式化挂载在 /mnt 下的 U 盘（系统分区与内部闪存不允许格式化）")
	}
	me, ok := mounts[m]
	if !ok || strings.TrimSpace(me.Mount) == "" {
		return mountEntry{}, errors.New("挂载点不存在或 U 盘已拔出")
	}
	if !strings.HasPrefix(me.Device, "/dev/") {
		return mountEntry{}, errors.New("只能格式化块设备上的 U 盘")
	}
	disk := blockDiskName(path.Base(me.Device))
	if !strings.HasPrefix(disk, "sd") && !strings.HasPrefix(disk, "mmcblk") {
		return mountEntry{}, errors.New("只能格式化 U 盘等外接存储，不能格式化系统分区")
	}
	me.Mount = m
	return me, nil
}

func (m *formatManager) status() formatStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return m.st
	}
	if m.st.State == "" {
		return formatStatus{State: "idle", Message: "当前没有格式化任务"}
	}
	return m.st
}

// start 校验参数并异步启动格式化任务；校验失败不会改动磁盘。
func (m *formatManager) start(req formatRequest) (formatStatus, int, error) {
	fs := strings.ToLower(strings.TrimSpace(req.FS))
	if fs == "" {
		fs = formatFSAllowed
	}
	if fs != formatFSAllowed {
		return formatStatus{}, http.StatusBadRequest, errOnlyExt4
	}
	if m.goos != "" && m.goos != "linux" {
		return formatStatus{}, http.StatusBadRequest, errors.New("仅 Linux 设备支持格式化 U 盘")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return m.st, http.StatusConflict, errFormatBusy
	}
	me, err := validateFormatMount(req.Mount, m.mounts())
	if err != nil {
		return formatStatus{}, http.StatusBadRequest, err
	}
	if !isUSBBlockDevice(m.sysRoot, me.Device) {
		return formatStatus{}, http.StatusBadRequest, errors.New("只能格式化通过 USB 接口接入的 U 盘或移动硬盘（系统分区和内部存储不允许格式化）")
	}
	if _, err := m.lookBin("mkfs.ext4"); err != nil {
		return formatStatus{}, http.StatusBadRequest, errors.New("系统缺少 mkfs.ext4 工具，无法格式化为 ext4")
	}
	for _, tool := range []string{"umount", "mount"} {
		if _, err := m.lookBin(tool); err != nil {
			return formatStatus{}, http.StatusBadRequest, fmt.Errorf("系统缺少 %s 工具，无法格式化", tool)
		}
	}
	m.st = formatStatus{
		State:     "running",
		Step:      "prepare",
		Message:   "正在准备格式化…",
		Mount:     me.Mount,
		Device:    me.Device,
		FS:        formatFSAllowed,
		StartedAt: m.now().UnixMilli(),
	}
	m.running = true
	job := m.st
	go m.execute(job)
	return job, http.StatusOK, nil
}

func (m *formatManager) execute(job formatStatus) {
	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()
	mount, dev := job.Mount, job.Device

	fail := func(step, msg string) {
		m.mu.Lock()
		m.running = false
		m.st.State = "error"
		m.st.Step = step
		m.st.Error = msg
		m.st.Message = msg
		m.st.FinishedAt = m.now().UnixMilli()
		m.mu.Unlock()
	}
	setStep := func(step, msg string) {
		m.mu.Lock()
		m.st.Step = step
		m.st.Message = msg
		m.mu.Unlock()
	}

	if p, err := m.lookBin("sync"); err == nil {
		_, _ = m.run(ctx, p)
	}
	setStep("unmount", "正在卸载 "+mount+" …")
	umountBin, err := m.lookBin("umount")
	if err != nil {
		fail("unmount", "未找到 umount 工具")
		return
	}
	if out, err := m.run(ctx, umountBin, mount); err != nil {
		fail("unmount", "卸载失败（可能有程序正在使用该 U 盘，请关闭后重试）："+cmdErrText(out, err))
		return
	}
	if _, still := m.mounts()[mount]; still {
		fail("unmount", "卸载失败：挂载点仍在使用中，请关闭占用该 U 盘的程序后重试")
		return
	}

	setStep("mkfs", "正在将 "+dev+" 格式化为 ext4（大容量磁盘可能需要一些时间）…")
	mkfsBin, err := m.lookBin("mkfs.ext4")
	if err != nil {
		fail("mkfs", "未找到 mkfs.ext4 工具")
		return
	}
	if out, err := m.run(ctx, mkfsBin, "-F", "-L", formatLabel, "-m", "0", dev); err != nil {
		fail("mkfs", "格式化为 ext4 失败："+cmdErrText(out, err))
		return
	}

	setStep("mount", "正在重新挂载 "+mount+" …")
	if err := os.MkdirAll(mount, 0o755); err != nil {
		fail("mount", "格式化为 ext4 成功，但创建挂载点失败："+err.Error())
		return
	}
	mountBin, err := m.lookBin("mount")
	if err != nil {
		fail("mount", "格式化为 ext4 成功，但未找到 mount 工具")
		return
	}
	if out, err := m.run(ctx, mountBin, "-t", "ext4", "-o", "rw,noatime", dev, mount); err != nil {
		fail("mount", "格式化为 ext4 成功，但重新挂载失败："+cmdErrText(out, err))
		return
	}
	if me, ok := m.mounts()[mount]; !ok || me.Device != dev || strings.ToLower(me.FSType) != formatFSAllowed {
		fail("mount", "格式化为 ext4 成功，但重新挂载校验失败（挂载表中未出现 ext4 挂载）")
		return
	}
	if p, err := m.lookBin("sync"); err == nil {
		_, _ = m.run(ctx, p)
	}

	m.mu.Lock()
	m.running = false
	m.st.State = "done"
	m.st.Step = "done"
	m.st.Error = ""
	m.st.Message = "已格式化为 ext4 并重新挂载到 " + mount
	m.st.FinishedAt = m.now().UnixMilli()
	m.mu.Unlock()
}

// cmdErrText 把命令输出压缩为一行短提示（保留最后几行，避免把整段 mkfs 日志塞给用户）。
func cmdErrText(out string, err error) string {
	s := strings.TrimSpace(strings.ReplaceAll(out, "\r\n", "\n"))
	var msg string
	if s != "" {
		lines := strings.Split(s, "\n")
		if len(lines) > 4 {
			lines = lines[len(lines)-4:]
		}
		msg = strings.Join(lines, "；")
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
	}
	if err != nil {
		if msg != "" {
			msg += "（" + err.Error() + "）"
		} else {
			msg = err.Error()
		}
	}
	if msg == "" {
		msg = "未知错误"
	}
	return msg
}

// ---------- HTTP 接口 ----------

func (s *Server) handleFormat(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var req formatRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
	if err := dec.Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "请求体不是合法 JSON")
		return
	}
	st, code, err := s.formatter.start(req)
	if err != nil {
		codeName := "bad_request"
		if code == http.StatusConflict {
			codeName = "busy"
		}
		writeErr(w, code, codeName, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": st})
}

func (s *Server) handleFormatStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": s.formatter.status()})
}
