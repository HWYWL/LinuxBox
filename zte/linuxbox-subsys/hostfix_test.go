package subsys

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestHostFixCatalog(t *testing.T) {
	pkgs := hostFixPackageList
	if len(pkgs) != 7 {
		t.Fatalf("修复包数量 = %d，期望 7", len(pkgs))
	}
	seen := map[string]bool{}
	shaRe := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, p := range pkgs {
		if p.Name == "" || seen[p.Name] {
			t.Errorf("包名重复或为空：%q", p.Name)
		}
		seen[p.Name] = true
		for _, arch := range []string{"aarch64", "x86_64"} {
			if !strings.HasSuffix(p.Files[arch], ".apk") || !strings.HasPrefix(p.Files[arch], p.Name+"-") {
				t.Errorf("%s/%s 文件名异常：%q", p.Name, arch, p.Files[arch])
			}
			if !shaRe.MatchString(p.SHAs[arch]) {
				t.Errorf("%s/%s SHA 格式异常：%q", p.Name, arch, p.SHAs[arch])
			}
		}
		if len(p.Members) == 0 {
			t.Errorf("%s 缺少成员规则", p.Name)
		}
		for _, m := range p.Members {
			if m.Pattern == nil || m.Dest == "" {
				t.Errorf("%s 成员规则不完整", p.Name)
			}
		}
	}
	if len(hostFixMirrors) < 2 {
		t.Errorf("镜像数量不足：%v", hostFixMirrors)
	}
	// 内嵌加载器资源应可用（aarch64 / x86_64）
	for _, arch := range []string{"aarch64", "x86_64"} {
		if len(muslLoaderAsset(arch)) < 100000 {
			t.Errorf("%s 的 musl 加载器资源大小异常：%d", arch, len(muslLoaderAsset(arch)))
		}
	}
	// 包装脚本应包含加载器、library-path 与 ip 二进制绝对路径
	ws := hostFixWrapperScript("/opt/hostfix", "aarch64")
	for _, must := range []string{"#!/bin/sh", "/opt/hostfix/lib/ld-musl-aarch64.so.1", "--library-path", "'/opt/hostfix/lib'", "'/opt/hostfix/libexec/ip'", `"$@"`} {
		if !strings.Contains(ws, must) {
			t.Errorf("wrapper 缺少 %q：%s", must, ws)
		}
	}
}

func TestPickLatestAPKName(t *testing.T) {
	html := `<a href="iproute2-minimal-7.3.0-r0.apk">x</a>
<a href="iproute2-minimal-7.3.0-r1.apk">x</a>
<a href="iproute2-minimal-7.10.0-r0.apk">x</a>
<a href="iproute2-minimal-7.4.0-r3.apk">x</a>
<a href="iproute2-7.3.0-r0.apk">x</a>
<a href="libcap2-2.78-r1.apk">x</a>`
	if got := pickLatestAPKName(html, "iproute2-minimal"); got != "iproute2-minimal-7.10.0-r0.apk" {
		t.Errorf("选中的 iproute2-minimal = %q", got)
	}
	// 同版本取修订号最大
	html2 := `<a href="libcap2-2.78-r1.apk">x</a><a href="libcap2-2.78-r2.apk">x</a><a href="libcap2-2.79-r0.apk">x</a>`
	if got := pickLatestAPKName(html2, "libcap2"); got != "libcap2-2.79-r0.apk" {
		t.Errorf("选中的 libcap2 = %q", got)
	}
	if got := pickLatestAPKName(html, "busybox-static"); got != "" {
		t.Errorf("不存在的包应返回空，得到 %q", got)
	}
	// 版本比较
	if hostFixVersionCmp("7.10.0", "7.3.0") <= 0 || hostFixVersionCmp("7.3.0", "7.3.0") != 0 || hostFixVersionCmp("7.2", "7.2.1") >= 0 {
		t.Error("hostFixVersionCmp 比较异常")
	}
}

type testTarEntry struct {
	name    string
	data    string
	mode    int64
	symlink string
}

func buildTestAPK(t *testing.T, streams [][]testTarEntry) string {
	t.Helper()
	var out bytes.Buffer
	for _, entries := range streams {
		var tb bytes.Buffer
		tw := tar.NewWriter(&tb)
		for _, e := range entries {
			hdr := &tar.Header{Name: e.name, Mode: e.mode, Typeflag: tar.TypeReg, Size: int64(len(e.data))}
			if e.symlink != "" {
				hdr.Typeflag = tar.TypeSymlink
				hdr.Linkname = e.symlink
				hdr.Size = 0
			}
			if err := tw.WriteHeader(hdr); err != nil {
				t.Fatal(err)
			}
			if e.symlink == "" {
				if _, err := tw.Write([]byte(e.data)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		zw := gzip.NewWriter(&out)
		if _, err := zw.Write(tb.Bytes()); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	}
	p := filepath.Join(t.TempDir(), "test.apk")
	if err := os.WriteFile(p, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractAPKMembers(t *testing.T) {
	apk := buildTestAPK(t, [][]testTarEntry{
		{ // 控制流：签名、元信息、软链
			{name: ".SIGN.RSA.test", data: "sig", mode: 0o644},
			{name: ".PKGINFO", data: "pkgname = test", mode: 0o644},
			{name: "sbin/ip", mode: 0o777, symlink: "../bin/busybox"},
		},
		{ // 数据流：真实文件
			{name: "sbin/ip", data: "IP-BIN", mode: 0o755},
			{name: "usr/lib/libcap.so.2", mode: 0o777, symlink: "libcap.so.2.78"},
			{name: "usr/lib/libcap.so.2.78", data: "LIBCAP", mode: 0o644},
			{name: "usr/share/other.txt", data: "OTHER", mode: 0o644},
		},
	})
	out := t.TempDir()
	specs := []apkMemberSpec{
		{Pattern: regexp.MustCompile(`^sbin/ip$`), Dest: "libexec/ip", Mode: 0o755},
		{Pattern: regexp.MustCompile(`^usr/lib/libcap\.so\.2\.[0-9]+$`), Dest: "lib/libcap.so.2", Mode: 0o644},
	}
	if err := extractAPKMembers(apk, out, specs); err != nil {
		t.Fatalf("extractAPKMembers: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(out, "libexec", "ip"))
	if err != nil || string(got) != "IP-BIN" {
		t.Errorf("libexec/ip = %q err=%v", got, err)
	}
	got2, err := os.ReadFile(filepath.Join(out, "lib", "libcap.so.2"))
	if err != nil || string(got2) != "LIBCAP" {
		t.Errorf("lib/libcap.so.2 = %q err=%v", got2, err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(filepath.Join(out, "libexec", "ip")); err != nil || fi.Mode().Perm()&0o111 == 0 {
			t.Errorf("ip 缺少可执行权限：%v err=%v", fi, err)
		}
	}
	// 成员缺失应报错
	bad := []apkMemberSpec{{Pattern: regexp.MustCompile(`^bin/none$`), Dest: "bin/none", Mode: 0o755}}
	if err := extractAPKMembers(apk, t.TempDir(), bad); err == nil {
		t.Error("缺少成员时应返回错误")
	}
	// 非 APK 文件应报错
	notApk := filepath.Join(t.TempDir(), "x.apk")
	_ = os.WriteFile(notApk, []byte("not gzip"), 0o644)
	if err := extractAPKMembers(notApk, t.TempDir(), specs); err == nil {
		t.Error("非 gzip 文件应报错")
	}
}

func TestPrependPathEntry(t *testing.T) {
	sep := string(os.PathListSeparator)
	got := prependPathEntry("/bin"+sep+"/usr/bin", "/opt/hostfix/bin")
	if got != "/opt/hostfix/bin"+sep+"/bin"+sep+"/usr/bin" {
		t.Errorf("prepend = %q", got)
	}
	// 已存在时去重并提到最前
	got = prependPathEntry("/bin"+sep+"/opt/hostfix/bin"+sep+"/usr/bin"+sep+"/opt/hostfix/bin", "/opt/hostfix/bin")
	if got != "/opt/hostfix/bin"+sep+"/bin"+sep+"/usr/bin" {
		t.Errorf("dedupe prepend = %q", got)
	}
	if prependPathEntry("/bin", "") != "/bin" {
		t.Error("空目录不应改动 PATH")
	}
}

func fakeHostFixELF(machine elf.Machine, interp string) []byte {
	const ehsize, phentsize = 64, 56
	interpOff := uint64(ehsize + phentsize)
	var b bytes.Buffer
	b.Write(make([]byte, ehsize+phentsize))
	if interp != "" {
		b.WriteString(interp)
		b.WriteByte(0)
	}
	buf := b.Bytes()
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4] = 2 // ELFCLASS64
	buf[5] = 1 // little endian
	buf[6] = 1
	le := binary.LittleEndian
	le.PutUint16(buf[16:], 3) // ET_DYN
	le.PutUint16(buf[18:], uint16(machine))
	le.PutUint32(buf[20:], 1)
	le.PutUint64(buf[32:], ehsize)
	le.PutUint16(buf[52:], ehsize)
	le.PutUint16(buf[54:], phentsize)
	le.PutUint16(buf[56:], 1)
	if interp != "" {
		ph := buf[ehsize : ehsize+phentsize]
		le.PutUint32(ph[0:], 3) // PT_INTERP
		le.PutUint32(ph[4:], 4)
		le.PutUint64(ph[8:], interpOff)
		le.PutUint64(ph[16:], interpOff)
		le.PutUint64(ph[24:], interpOff)
		le.PutUint64(ph[32:], uint64(len(interp)+1))
		le.PutUint64(ph[40:], uint64(len(interp)+1))
		le.PutUint64(ph[48:], 1)
	}
	return buf
}

func TestHostFixCheckELF(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	dynA := write("ip-a", fakeHostFixELF(elf.EM_AARCH64, "/lib/ld-musl-aarch64.so.1"))
	staticA := write("bb-a", fakeHostFixELF(elf.EM_AARCH64, ""))
	dynX := write("ip-x", fakeHostFixELF(elf.EM_X86_64, "/lib/ld-musl-x86_64.so.1"))
	other := write("other", []byte("not elf"))

	if err := hostFixCheckELF(dynA, "aarch64", "needMusl"); err != nil {
		t.Errorf("aarch64 musl 动态 ELF 应通过：%v", err)
	}
	if err := hostFixCheckELF(dynA, "aarch64", "static"); err == nil {
		t.Error("带 PT_INTERP 的文件按静态校验应失败")
	}
	if err := hostFixCheckELF(staticA, "aarch64", "static"); err != nil {
		t.Errorf("静态 ELF 应通过：%v", err)
	}
	if err := hostFixCheckELF(staticA, "aarch64", "needMusl"); err == nil {
		t.Error("静态 ELF 按动态校验应失败")
	}
	if err := hostFixCheckELF(dynA, "x86_64", "needMusl"); err == nil {
		t.Error("架构不一致应失败")
	}
	if err := hostFixCheckELF(dynX, "x86_64", "needMusl"); err != nil {
		t.Errorf("x86_64 musl 动态 ELF 应通过：%v", err)
	}
	if err := hostFixCheckELF(other, "aarch64", "any"); err == nil {
		t.Error("非 ELF 应失败")
	}
	// 非 musl 解释器（glibc）按动态 musl 校验应失败；any 模式（共享库）只校验架构
	glibc := write("glibc", fakeHostFixELF(elf.EM_AARCH64, "/lib/ld-linux-aarch64.so.1"))
	if err := hostFixCheckELF(glibc, "aarch64", "needMusl"); err == nil {
		t.Error("非 musl 解释器应失败")
	}
	if err := hostFixCheckELF(dynA, "aarch64", "any"); err != nil {
		t.Errorf("any 模式应接受带解释器的行为共享库：%v", err)
	}
}

func TestCgroupV1LimitsInfo(t *testing.T) {
	oldBase := cgroupV1Base
	defer func() { cgroupV1Base = oldBase }()
	base := t.TempDir()
	cgroupV1Base = base
	// 构造 cgroup v1 目录结构
	mustWrite := func(rel, data string) {
		p := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("memory/cgroup.procs", "")
	mustWrite("cpu/cgroup.procs", "")
	if !cgroupV1Available() {
		t.Fatal("cgroupV1Available 应为 true")
	}
	mustWrite("memory/linuxbox/memory.limit_in_bytes", "268435456\n")
	mustWrite("memory/linuxbox/cgroup.procs", "123\n456\n")
	mustWrite("cpu/linuxbox/cpu.cfs_period_us", "100000\n")
	mustWrite("cpu/linuxbox/cpu.cfs_quota_us", "50000\n")

	li := limitsInfo(&Sub{ID: "linuxbox", MemLimitMB: 512, CPULimitPct: 80})
	if li.MemMB != 512 || li.CPUPct != 80 {
		t.Errorf("配置值异常：%+v", li)
	}
	if li.MemEffMB != 256 || li.CPUEffPct != 50 || li.Procs != 2 {
		t.Errorf("cgroup v1 生效值异常：%+v", li)
	}
	// 不限（-1 / 接近 2^63 的无限值）应回退显示配置值
	mustWrite("memory/linuxbox/memory.limit_in_bytes", "9223372036854771712\n")
	mustWrite("cpu/linuxbox/cpu.cfs_quota_us", "-1\n")
	li2 := limitsInfo(&Sub{ID: "linuxbox", MemLimitMB: 128, CPULimitPct: 30})
	if li2.MemEffMB != 128 || li2.CPUEffPct != 30 {
		t.Errorf("不限时应回退配置值：%+v", li2)
	}
	// 非默认子系统使用独立子目录
	mustWrite("memory/linuxbox/demo/memory.limit_in_bytes", "104857600\n")
	mustWrite("memory/linuxbox/demo/cgroup.procs", "9\n")
	if got := cgroupV1Dir("memory", "demo"); got != filepath.Join(base, "memory", "linuxbox", "demo") {
		t.Errorf("cgroupV1Dir(demo) = %q", got)
	}
	li3 := limitsInfo(&Sub{ID: "demo", MemLimitMB: 512, CPULimitPct: 0})
	if li3.MemEffMB != 100 || li3.Procs != 1 {
		t.Errorf("demo 子系统 limits = %+v", li3)
	}
}

func TestHostFixAPI(t *testing.T) {
	eng, srv, _ := newTestEngine(t)
	h := srv.Handler()

	// GET 状态（未安装）
	code, m, _ := doReq(t, h, "GET", "/api/hostfix", nil)
	if code != 200 || m["ok"] != true {
		t.Fatalf("GET /api/hostfix = %d %v", code, m)
	}
	hf, _ := m["hostfix"].(map[string]any)
	if hf == nil || hf["installed"] != false || hf["running"] != false {
		t.Errorf("hostfix 初始状态异常：%v", m["hostfix"])
	}

	// 默认（非 root / 非 Linux）POST 应拒绝
	oldAllowed, oldRun := hostFixAllowed, hostFixRun
	defer func() { hostFixAllowed, hostFixRun = oldAllowed, oldRun }()
	hostFixAllowed = func() bool { return false }
	code, m, _ = doReq(t, h, "POST", "/api/hostfix", map[string]any{})
	if code != 400 || m["error"] != "bad_request" {
		t.Errorf("不允许时 POST = %d %v", code, m)
	}

	// 允许后：POST 启动后台任务，运行中重复 POST 返回 409，GET 可见进度，结束后可见结果
	hostFixAllowed = func() bool { return true }
	release := make(chan struct{})
	stopped := make(chan struct{})
	hostFixRun = func(e *Engine) {
		<-release
		e.hfMu.Lock()
		e.hfState = hostFixState{Running: false, Stage: "done", Pct: 100, Result: &hostFixResult{
			Ok: true, Fixed: []string{"ip-full", "veth", "udhcpc", "cgroup2"}, Message: "宿主环境已就绪", ElapsedMS: 1234,
		}}
		e.hfMu.Unlock()
		close(stopped)
	}
	code, m, _ = doReq(t, h, "POST", "/api/hostfix", map[string]any{})
	if code != 200 || m["ok"] != true {
		t.Fatalf("POST /api/hostfix = %d %v", code, m)
	}
	if hf, _ := m["hostfix"].(map[string]any); hf == nil || hf["running"] != true {
		t.Errorf("启动后 running 应为 true：%v", m["hostfix"])
	}
	code, m, _ = doReq(t, h, "POST", "/api/hostfix", map[string]any{})
	if code != 409 || m["error"] != "busy" {
		t.Errorf("重复 POST 应 409 busy：%d %v", code, m)
	}
	code, m, _ = doReq(t, h, "GET", "/api/hostfix", nil)
	if code != 200 {
		t.Fatalf("GET 进行中 = %d", code)
	}
	if hf, _ := m["hostfix"].(map[string]any); hf["running"] != true || hf["can_fix"] != false {
		t.Errorf("进行中状态异常：%v", m["hostfix"])
	}
	close(release)
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("等待宿主修复任务结束超时")
	}
	// 轮询直到状态更新（goroutine 关闭 channel 前已写状态，这里是同步的）
	code, m, _ = doReq(t, h, "GET", "/api/hostfix", nil)
	if code != 200 {
		t.Fatalf("GET 结束 = %d", code)
	}
	hf, _ = m["hostfix"].(map[string]any)
	if hf["running"] != false {
		t.Errorf("结束后 running 应为 false：%v", hf)
	}
	res, _ := hf["result"].(map[string]any)
	if res == nil || res["ok"] != true || res["message"] != "宿主环境已就绪" {
		t.Errorf("结果异常：%v", hf["result"])
	}
	// /api/status 也应携带 hostfix 字段
	code, m, _ = doReq(t, h, "GET", "/api/status", nil)
	if code != 200 {
		t.Fatalf("GET /api/status = %d", code)
	}
	if _, ok := m["hostfix"].(map[string]any); !ok {
		t.Errorf("status 缺少 hostfix 字段：%v", m["hostfix"])
	}
	_ = eng
}

func TestHostFixMarkerAndInit(t *testing.T) {
	dir := t.TempDir()
	arch := "aarch64"
	mk := func(rel, data string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mk("bin/ip", "wrapper")
	mk("bin/udhcpc", "link")
	mk("libexec/ip", "ip")
	mk("lib/ld-musl-aarch64.so.1", "loader")
	marker, _ := json.Marshal(hostFixMarker{Arch: arch, Line: hostFixAlpineLine, InstalledAt: 1700000000, Packages: []string{"iproute2-minimal"}})
	mk(hostFixMarkerFile, string(marker))
	if !hostFixInstalled(dir, arch) {
		t.Error("完整文件 + 标记应判定为已安装")
	}
	if hostFixInstalled(dir, "x86_64") {
		t.Error("架构不匹配不应判定为已安装")
	}
	_ = os.Remove(filepath.Join(dir, "bin", "ip"))
	if hostFixInstalled(dir, arch) {
		t.Error("缺少 bin/ip 不应判定为已安装")
	}
	// initHostFix 对未安装目录应静默返回
	e := &Engine{cfg: Config{StateDir: t.TempDir()}}
	initHostFix(e)
}

func TestHostFixCapReport(t *testing.T) {
	fixed, missing := hostFixCapReport(capsInfo{IPFull: true, Veth: true, Udhcpc: true, Cgroup2: false})
	if strings.Join(fixed, ",") != "ip-full,veth,udhcpc" || strings.Join(missing, ",") != "cgroup2" {
		t.Errorf("fixed=%v missing=%v", fixed, missing)
	}
	fixed, missing = hostFixCapReport(capsInfo{IPFull: true, Veth: true, Udhcpc: true, Cgroup2: true})
	if len(fixed) != 4 || len(missing) != 0 {
		t.Errorf("全部就绪时 fixed=%v missing=%v", fixed, missing)
	}
}

func TestHostFixMemberPatterns(t *testing.T) {
	samples := map[string][2]string{
		"iproute2-minimal": {"sbin/ip", ""},
		"libcap2":          {"usr/lib/libcap.so.2.78", "usr/lib/libcap.so.2"},
		"libmnl":           {"usr/lib/libmnl.so.0.2.0", "usr/lib/libmnl.so.0"},
		"libelf":           {"usr/lib/libelf-0.195.so", "usr/lib/libelf.so.1"},
		"zlib":             {"usr/lib/libz.so.1.4", "usr/lib/libz.so.1"},
		"zstd-libs":        {"usr/lib/libzstd.so.1.6.0", "usr/lib/libzstd.so.1"},
		"busybox-static":   {"bin/busybox.static", ""},
	}
	byName := map[string]hostFixPkgSpec{}
	for _, p := range hostFixPackageList {
		byName[p.Name] = p
	}
	for name, sp := range samples {
		sample, link := sp[0], sp[1]
		p, ok := byName[name]
		if !ok {
			t.Errorf("缺少包 %s", name)
			continue
		}
		matched := false
		for _, m := range p.Members {
			if m.Pattern.MatchString(sample) {
				matched = true
			}
			if link != "" && m.Pattern.MatchString(link) {
				t.Errorf("%s 的正则不应匹配软链名 %s", name, link)
			}
		}
		if !matched {
			t.Errorf("%s 的成员规则未匹配真实文件名 %s", name, sample)
		}
	}
}
