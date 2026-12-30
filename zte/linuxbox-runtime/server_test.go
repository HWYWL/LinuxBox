package runtimeenv

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// ---------------- 版本清单 ----------------

func TestCatalog(t *testing.T) {
	c := newCatalog()
	names := c.Names()
	want := []string{"python", "nodejs", "go", "rust", "zig", "java", "deno", "bun", "luajit", "php", "busybox"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("组件顺序=%v want %v", names, want)
	}
	counts := map[string]int{"python": 5, "nodejs": 3, "go": 1, "rust": 1, "zig": 1, "java": 5, "deno": 2, "bun": 1, "luajit": 1, "php": 5, "busybox": 3}
	for _, comp := range c.List() {
		if len(comp.Options) != counts[comp.Name] {
			t.Errorf("%s 版本数=%d want %d", comp.Name, len(comp.Options), counts[comp.Name])
		}
		if comp.Pick("") == nil {
			t.Errorf("%s 无默认版本", comp.Name)
		}
		if comp.Sel && comp.Option(comp.DefaultKey) == nil {
			t.Errorf("%s 默认版本键 %q 不存在", comp.Name, comp.DefaultKey)
		}
		if !comp.Sel && len(comp.Options) != 1 {
			t.Errorf("%s 不支持选择版本却有多个版本", comp.Name)
		}
	}
	// 默认键
	defs := map[string]string{"python": "313", "nodejs": "26", "java": "25", "deno": "29", "bun": "14", "luajit": "21", "php": "85", "busybox": "138"}
	for n, k := range defs {
		comp := c.Get(n)
		if comp == nil || comp.DefaultKey != k {
			t.Errorf("%s 默认键=%v want %s", n, comp, k)
		}
		if got := comp.Pick("nope"); got == nil || got.Key != k {
			t.Errorf("%s 非法键应回退默认 %s", n, k)
		}
		if got := comp.Pick("399"); got == nil || got.Key != k {
			t.Errorf("%s 不存在的键应回退默认 %s", n, k)
		}
	}
	// Python 选 311 时应命中正确版本
	if o := c.Get("python").Pick("311"); o == nil || o.Ver != "3.11.18" || o.Tag == "" || o.SizeMB != 130 {
		t.Fatalf("python 311=%+v", o)
	}
	// Display / Desc
	java := c.Get("java")
	if d := java.DisplayFor(java.Pick("25")); d != "JDK 25 LTS" {
		t.Errorf("java display=%q", d)
	}
	j21 := java.Pick("21")
	if desc := java.DescFor(j21); desc != "Eclipse Temurin musl 构建（JDK 21 LTS）" {
		t.Errorf("java desc=%q", desc)
	}
	if j8 := java.Pick("8"); j8.Vendor != "Azul Zulu" || !strings.Contains(j8.URLFor("aarch64"), "azul.com") {
		t.Errorf("java 8=%+v", j8)
	}
	lj := c.Get("luajit")
	if d := lj.DisplayFor(lj.Pick("21")); d != "v2.1.0-beta3" {
		t.Errorf("luajit display=%q", d)
	}
	php := c.Get("php")
	if d := php.DescFor(php.Pick("86")); !strings.Contains(d, "Alpine musl") {
		t.Errorf("php86 desc=%q", d)
	}
	if d := php.DescFor(php.Pick("85")); d != php.Desc {
		t.Errorf("php85 desc=%q want %q", d, php.Desc)
	}
	if got := c.Get("go").Pick(""); got.Ver != "1.27.4" {
		t.Errorf("go=%+v", got)
	}
	if got := c.Get("zig").Pick(""); got.Ver != "0.17.1" {
		t.Errorf("zig=%+v", got)
	}
	if got := c.Get("rust").Pick(""); got.Ver != "stable" || got.Latest != "" {
		t.Errorf("rust=%+v", got)
	}
}

func TestCatalogNormalize(t *testing.T) {
	c := newCatalog()
	got, bad := c.Normalize([]string{"php", "python", "python", " go "})
	if bad != "" || strings.Join(got, ",") != "python,go,php" {
		t.Fatalf("normalize=%v bad=%q", got, bad)
	}
	if got, bad := c.Normalize([]string{"python", "ruby"}); bad != "ruby" || got != nil {
		t.Fatalf("未知组件未被拒绝: %v %q", got, bad)
	}
	if got, bad := c.Normalize(nil); len(got) != 0 || bad != "" {
		t.Fatalf("空列表=%v %q", got, bad)
	}
}

func findURL(urls []string, sub string) bool {
	for _, u := range urls {
		if u == sub {
			return true
		}
	}
	return false
}

func TestSourceURLs(t *testing.T) {
	e := newEngine(Config{StateDir: t.TempDir(), SystemLinks: true})
	c := e.catalog
	mirror := "https://mirror.example.com/lbx/"

	cases := []struct {
		comp string
		key  string
		arch string
		want []string // 必须按顺序出现的候选地址片段
	}{
		{"python", "313", "aarch64", []string{
			mirror + "cpython-3.13.18+20261201-aarch64-unknown-linux-musl-install_only.tar.gz",
			"https://mirror.nju.edu.cn/github-release/astral-sh/python-build-standalone/20261201/cpython-3.13.18+20261201-aarch64-unknown-linux-musl-install_only.tar.gz",
			"https://gh-proxy.com/https://github.com/astral-sh/python-build-standalone/releases/download/20261201/cpython-3.13.18+20261201-aarch64-unknown-linux-musl-install_only.tar.gz",
			"https://github.com/astral-sh/python-build-standalone/releases/download/20261201/cpython-3.13.18+20261201-aarch64-unknown-linux-musl-install_only.tar.gz",
		}},
		{"python", "313", "x86_64", []string{
			mirror + "cpython-3.13.18+20261201-x86_64-unknown-linux-musl-install_only.tar.gz",
			"https://mirror.nju.edu.cn/github-release/astral-sh/python-build-standalone/20261201/cpython-3.13.18+20261201-x86_64-unknown-linux-musl-install_only.tar.gz",
			"https://gh-proxy.com/https://github.com/astral-sh/python-build-standalone/releases/download/20261201/cpython-3.13.18+20261201-x86_64-unknown-linux-musl-install_only.tar.gz",
			"https://github.com/astral-sh/python-build-standalone/releases/download/20261201/cpython-3.13.18+20261201-x86_64-unknown-linux-musl-install_only.tar.gz",
		}},
		{"nodejs", "26", "aarch64", []string{
			mirror + "node-v26.14.0-linux-arm64-musl.tar.xz",
			"https://cdn.npmmirror.com/binaries/node-unofficial-builds/v26.14.0/node-v26.14.0-linux-arm64-musl.tar.xz",
			"https://unofficial-builds.nodejs.org/download/release/v26.14.0/node-v26.14.0-linux-arm64-musl.tar.xz",
		}},
		{"nodejs", "26", "x86_64", []string{
			mirror + "node-v26.14.0-linux-x64-musl.tar.xz",
			"https://cdn.npmmirror.com/binaries/node-unofficial-builds/v26.14.0/node-v26.14.0-linux-x64-musl.tar.xz",
			"https://unofficial-builds.nodejs.org/download/release/v26.14.0/node-v26.14.0-linux-x64-musl.tar.xz",
		}},
		{"go", "current", "aarch64", []string{
			mirror + "go1.27.4.linux-arm64.tar.gz",
			"https://mirrors.aliyun.com/golang/go1.27.4.linux-arm64.tar.gz",
			"https://mirrors.ustc.edu.cn/golang/go1.27.4.linux-arm64.tar.gz",
		}},
		{"go", "current", "x86_64", []string{
			mirror + "go1.27.4.linux-amd64.tar.gz",
			"https://mirrors.aliyun.com/golang/go1.27.4.linux-amd64.tar.gz",
			"https://mirrors.ustc.edu.cn/golang/go1.27.4.linux-amd64.tar.gz",
		}},
		{"rust", "current", "aarch64", []string{
			mirror + "rustup-init-aarch64",
			"https://rsproxy.cn/rustup/dist/aarch64-unknown-linux-musl/rustup-init",
			"https://static.rust-lang.org/rustup/dist/aarch64-unknown-linux-musl/rustup-init",
		}},
		{"zig", "current", "aarch64", []string{
			mirror + "zig-aarch64-linux-0.17.1.tar.xz",
			"https://ziglang.org/download/0.17.1/zig-aarch64-linux-0.17.1.tar.xz",
		}},
		{"deno", "29", "aarch64", []string{
			mirror + "deno/v2.9.8/deno-aarch64-unknown-linux-gnu.zip",
			"https://gh-proxy.com/https://github.com/denoland/deno/releases/download/v2.9.8/deno-aarch64-unknown-linux-gnu.zip",
			"https://github.com/denoland/deno/releases/download/v2.9.8/deno-aarch64-unknown-linux-gnu.zip",
		}},
		{"bun", "14", "aarch64", []string{
			mirror + "bun/v1.4.5/bun-linux-aarch64-musl.zip",
			"https://gh-proxy.com/https://github.com/oven-sh/bun/releases/download/bun-v1.4.5/bun-linux-aarch64-musl.zip",
			"https://github.com/oven-sh/bun/releases/download/bun-v1.4.5/bun-linux-aarch64-musl.zip",
		}},
		{"bun", "14", "x86_64", []string{
			mirror + "bun/v1.4.5/bun-linux-x64-musl.zip",
			"https://gh-proxy.com/https://github.com/oven-sh/bun/releases/download/bun-v1.4.5/bun-linux-x64-musl.zip",
			"https://github.com/oven-sh/bun/releases/download/bun-v1.4.5/bun-linux-x64-musl.zip",
		}},
		{"php", "85", "aarch64", []string{
			mirror + "php/8.5.8/php-8.5.8-cli-linux-aarch64.tar.gz",
			"https://gh-proxy.com/https://dl.static-php.dev/static-php-cli/common/php-8.5.8-cli-linux-aarch64.tar.gz",
			"https://dl.static-php.dev/static-php-cli/common/php-8.5.8-cli-linux-aarch64.tar.gz",
		}},
		{"php", "86", "aarch64", []string{
			mirror + "php86-rootfs-aarch64.tar.gz",
			"https://gh-proxy.com/https://github.com/HWYWL/runtime-env/releases/download/v1.0.16/php86-rootfs-aarch64.tar.gz",
			"https://github.com/HWYWL/runtime-env/releases/download/v1.0.16/php86-rootfs-aarch64.tar.gz",
		}},
	}
	for _, tc := range cases {
		comp := c.Get(tc.comp)
		opt := comp.Pick(tc.key)
		urls := e.sourceURLs(tc.comp, opt, mirror, tc.arch)
		if len(urls) != len(tc.want) {
			t.Errorf("%s/%s/%s 候选数=%d want %d: %v", tc.comp, tc.key, tc.arch, len(urls), len(tc.want), urls)
			continue
		}
		for i, seg := range tc.want {
			if !strings.Contains(urls[i], seg) {
				t.Errorf("%s/%s/%s [%d]=%q 应包含 %q", tc.comp, tc.key, tc.arch, i, urls[i], seg)
			}
		}
	}
	// Java：GitHub 直链追加 gh-proxy 兜底；Azul 直链不追加
	java := c.Get("java")
	j25 := java.Pick("25")
	u25 := e.sourceURLs("java", j25, mirror, "aarch64")
	if len(u25) != 3 || !strings.HasPrefix(u25[0], mirror) || u25[1] != j25.URLFor("aarch64") || u25[2] != "https://gh-proxy.com/"+j25.URLFor("aarch64") {
		t.Errorf("java25 urls=%v", u25)
	}
	j8 := java.Pick("8")
	u8 := e.sourceURLs("java", j8, mirror, "aarch64")
	if len(u8) != 2 || u8[1] != j8.URLFor("aarch64") {
		t.Errorf("java8 urls=%v", u8)
	}
	// LuaJIT 无需下载
	if urls := e.sourceURLs("luajit", c.Get("luajit").Pick("21"), mirror, "aarch64"); urls != nil {
		t.Errorf("luajit urls=%v", urls)
	}
	// 无镜像时只返回官方候选
	u := e.sourceURLs("go", c.Get("go").Pick(""), "", "aarch64")
	if len(u) != 2 || !strings.HasPrefix(u[0], "https://mirrors.aliyun.com/") {
		t.Errorf("无镜像 go urls=%v", u)
	}
	if urls := e.sourceURLs("go", nil, mirror, "aarch64"); urls != nil {
		t.Errorf("nil option urls=%v", urls)
	}
}

// ---------------- 参数校验 ----------------

func TestValidTarget(t *testing.T) {
	ok := []string{"/opt/dev-env", "/mnt/mmcblk0p6/dev-env", "/mnt/sda1/a/b", "/srv/dev-env"}
	for _, p := range ok {
		if err := validTarget(p); err != nil {
			t.Errorf("%q 应合法: %v", p, err)
		}
	}
	bad := []string{"", "   ", "relative/dev-env", "/", "/opt", "/usr", "/usr/local/dev-env", "/etc/dev-env", "/tmp/dev-env", "/root/dev-env", "/mnt/../etc/dev-env/x"}
	for _, p := range bad {
		if err := validTarget(p); err == nil {
			t.Errorf("%q 应被拒绝", p)
		}
	}
	if err := validTarget("/mnt/../etc/dev-env"); err == nil {
		t.Error("含 .. 的路径清理后位于 /etc 下应被拒绝")
	}
}

func TestHumanKB(t *testing.T) {
	cases := map[int64]string{0: "0K", 7: "7K", 1023: "1023K", 1024: "1.0M", 1536: "1.5M", 1048575: "1024.0M", 1048576: "1.0G", 2726297: "2.6G"}
	for in, want := range cases {
		if got := humanKB(in); got != want {
			t.Errorf("humanKB(%d)=%q want %q", in, got, want)
		}
	}
}

func TestTailLinesAndSanitize(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 150; i++ {
		b.WriteString("line")
		b.WriteString(string(rune('0' + i%10)))
		b.WriteString("\r\n")
	}
	out := tailLines(b.String(), 120)
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 120 {
		t.Fatalf("行数=%d want 120", len(lines))
	}
	if strings.ContainsAny(out, "\r") {
		t.Error("输出不应包含 \\r")
	}
	if !strings.HasSuffix(out, "\n") {
		t.Error("输出应以换行结尾")
	}
	if tailLines("", 120) != "" {
		t.Error("空输入应返回空串")
	}
	if got := tailLines("a\nb\n", 1); got != "b\n" {
		t.Errorf("tail1=%q", got)
	}
	if got := sanitizeDetail("a\"b\\c\nd\re"); got != "abcde" {
		t.Errorf("sanitize=%q", got)
	}
}

// ---------------- 磁盘探测 ----------------

func TestParseProcMountsAndUnescape(t *testing.T) {
	text := `overlay / overlay rw,relatime 0 0
/dev/mmcblk0p6 /mnt/mmcblk0p6 ext4 rw,relatime 0 0
/dev/sda1 /mnt/my\040disk vfat rw 0 0
tmpfs /tmp tmpfs rw 0 0
badline
`
	ms := parseProcMounts(text)
	if len(ms) != 4 {
		t.Fatalf("mounts=%d want 4: %+v", len(ms), ms)
	}
	if ms[2].Mount != "/mnt/my disk" || ms[2].Dev != "/dev/sda1" || ms[2].FSType != "vfat" {
		t.Errorf("转义挂载点解析错误: %+v", ms[2])
	}
	if fstypeForMount(ms, "/mnt/mmcblk0p6") != "ext4" || fstypeForMount(ms, "/nope") != "unknown" {
		t.Error("fstypeForMount 错误")
	}
}

func TestBuildDiskListAndTargets(t *testing.T) {
	mounts := []mountEntry{
		{Dev: "overlay", Mount: "/", FSType: "overlay"},
		{Dev: "/dev/mmcblk0p6", Mount: "/mnt/mmcblk0p6", FSType: "ext4"},
		{Dev: "/dev/mmcblk0p6", Mount: "/mnt/other-same-dev", FSType: "ext4"},
		{Dev: "/dev/sda1", Mount: "/mnt/sda1", FSType: "ext4"},
		{Dev: "/dev/sdb1", Mount: "/mnt/tiny", FSType: "vfat"},
		{Dev: "/dev/sdc1", Mount: "/mnt/docker/data", FSType: "ext4"},
		{Dev: "/dev/sdd1", Mount: "/mnt/ro", FSType: "ext4"},
		{Dev: "/dev/sde1", Mount: "/mnt/file", FSType: "ext4"},
		{Dev: "tmpfs", Mount: "/mnt/tmpfs", FSType: "tmpfs"},
	}
	const GB = uint64(1024 * 1024 * 1024)
	stat := func(p string) (uint64, uint64, bool, bool) {
		switch p {
		case "/mnt/mmcblk0p6":
			return 120 * GB, 100 * GB, true, true
		case "/mnt/other-same-dev":
			return 120 * GB, 110 * GB, true, true // 同设备只取首个
		case "/mnt/sda1":
			return 60 * GB, 30 * GB, true, true
		case "/mnt/tiny":
			return 8 * GB, 1 * GB, true, true // 可用 < 2048 MB
		case "/mnt/docker/data":
			return 200 * GB, 150 * GB, true, true // 容器目录排除
		case "/mnt/ro":
			return 64 * GB, 40 * GB, true, false // 不可写
		case "/mnt/file":
			return 64 * GB, 40 * GB, false, true // 不是目录
		default:
			return 0, 0, false, false
		}
	}
	list := buildDiskList(mounts, stat)
	if len(list) != 2 {
		t.Fatalf("候选磁盘=%d want 2: %+v", len(list), list)
	}
	if list[0].Path != "/mnt/mmcblk0p6" || list[0].AvailMB != 100*1024 || list[0].TotalMB != 120*1024 || list[0].FSType != "ext4" || list[0].Dev != "/dev/mmcblk0p6" {
		t.Errorf("list[0]=%+v", list[0])
	}
	if list[1].Path != "/mnt/sda1" || list[1].AvailMB != 30*1024 {
		t.Errorf("list[1]=%+v", list[1])
	}
	assignTargets(list)
	if list[0].Target != "/mnt/mmcblk0p6/dev-env" || !list[0].Recommended || list[1].Recommended || list[1].Target != "/mnt/sda1/dev-env" {
		t.Errorf("targets=%+v", list)
	}

	// 自定义安装目录命中现有候选的挂载点：只改 Target 并标记 custom
	custom := applyCustomTarget(list, "/mnt/sda1/custom-env", mounts, stat)
	if len(custom) != 2 {
		t.Fatalf("custom 修改不应新增候选: %+v", custom)
	}
	if custom[1].Target != "/mnt/sda1/custom-env" || !custom[1].Custom || custom[1].Path != "/mnt/sda1" {
		t.Errorf("custom 命中=%+v", custom[1])
	}
	if list[1].Target != "/mnt/sda1/dev-env" || list[1].Custom {
		t.Error("applyCustomTarget 不应修改原切片")
	}
	// 自定义安装目录不在候选中：以父目录追加候选，可用空间按父目录统计
	custom2 := applyCustomTarget(list, "/data2/lbx/env", mounts, func(p string) (uint64, uint64, bool, bool) {
		if p == "/data2" {
			return 50 * GB, 20 * GB, true, true
		}
		return 0, 0, false, false
	})
	if len(custom2) != 3 {
		t.Fatalf("custom 追加候选失败: %+v", custom2)
	}
	last := custom2[2]
	if last.Path != "/data2/lbx" || last.Target != "/data2/lbx/env" || !last.Custom || last.AvailMB != 20*1024 || last.FSType != "custom" || last.Dev != "custom" || last.Recommended {
		t.Errorf("追加候选=%+v", last)
	}
	// 非绝对路径/空串不生效
	if got := applyCustomTarget(list, "rel/path", mounts, stat); len(got) != 2 {
		t.Error("相对路径自定义目录应被忽略")
	}
	if got := applyCustomTarget(list, "  ", mounts, stat); len(got) != 2 {
		t.Error("空白自定义目录应被忽略")
	}
}

// ---------------- 设置与引擎 ----------------

func TestSettingsAndEngineOps(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{StateDir: dir, Mirror: "https://cfg.example.com/mirror/", SystemLinks: true}
	e := newEngine(cfg)
	if e.arch != archName(runtime.GOARCH) {
		t.Errorf("arch=%q", e.arch)
	}
	// 默认 mode=skip，镜像取配置
	s := e.settingsSnapshot()
	if e.effectiveMode(s) != "skip" || e.effectiveMirror(s) != "https://cfg.example.com/mirror" {
		t.Errorf("默认设置 mode=%q mirror=%q", e.effectiveMode(s), e.effectiveMirror(s))
	}
	// 选择版本
	opt, err := e.SetVersion("python", "311")
	if err != nil || opt.Ver != "3.11.18" {
		t.Fatalf("SetVersion=%+v err=%v", opt, err)
	}
	if _, err := e.SetVersion("go", "current"); err == nil {
		t.Error("不支持选版本的组件应报错")
	}
	if _, err := e.SetVersion("python", "999"); err == nil {
		t.Error("不存在的版本键应报错")
	}
	if _, err := e.SetVersion("ruby", "1"); err == nil {
		t.Error("未知组件应报错")
	}
	// 镜像保存/清除
	if v, err := e.SetMirror("https://my.mirror.example.com/lbx/"); err != nil || v != "https://my.mirror.example.com/lbx" {
		t.Fatalf("SetMirror=%q err=%v", v, err)
	}
	if s := e.settingsSnapshot(); e.effectiveMirror(s) != "https://my.mirror.example.com/lbx" {
		t.Errorf("保存后的镜像=%q", e.effectiveMirror(s))
	}
	if _, err := e.SetMirror("ftp://bad"); err == nil {
		t.Error("非 http(s) 镜像应报错")
	}
	if v, err := e.SetMirror("   "); err != nil || v != "" {
		t.Fatalf("清除镜像=%q err=%v", v, err)
	}
	// 清除后回退到配置里的镜像
	if s := e.settingsSnapshot(); e.effectiveMirror(s) != "https://cfg.example.com/mirror" {
		t.Errorf("清除后应回退配置镜像，实际=%q", e.effectiveMirror(s))
	}
	// 持久化：重新加载应保留所选版本与模式
	e.mu.Lock()
	e.settings.Mode = "overwrite"
	e.settings.LastTarget = "/mnt/data/dev-env"
	if err := e.saveSettingsLocked(); err != nil {
		t.Fatalf("saveSettings: %v", err)
	}
	e.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(dir, settingsFileName))
	if err != nil {
		t.Fatalf("读取设置文件: %v", err)
	}
	if !strings.Contains(string(raw), `"python_ver": "311"`) || !strings.Contains(string(raw), `"mode": "overwrite"`) {
		t.Errorf("settings.json 内容异常: %s", raw)
	}
	e2 := newEngine(cfg)
	s2 := e2.settingsSnapshot()
	if s2.PythonVer != "311" || s2.Mode != "overwrite" || s2.LastTarget != "/mnt/data/dev-env" {
		t.Errorf("重新加载设置=%+v", s2)
	}
	if e2.catalog.Get("python").Pick(s2.selectedKey(e2.catalog.Get("python"))).Key != "311" {
		t.Error("selectedKey 未使用持久化选择")
	}
	// 损坏的设置文件应被忽略而不崩溃
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte("{bad json"), 0o644); err != nil {
		t.Fatal(err)
	}
	e3 := newEngine(cfg)
	if e3.settingsSnapshot().PythonVer != "" {
		t.Error("损坏的设置文件不应被加载")
	}
}

// ---------------- 解压 ----------------

func makeTarGz(t *testing.T, entries []struct {
	name, body string
	mode       int64
}) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pkg.tar.gz")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func newTestTask(t *testing.T, target string) *task {
	t.Helper()
	tmpDir := filepath.Join(target, ".rtdl")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return &task{
		ctx:      context.Background(),
		target:   target,
		arch:     "aarch64",
		tmpDir:   tmpDir,
		stateDir: t.TempDir(),
		links:    false,
		warned:   map[string]bool{},
	}
}

func TestExtractTarStripAndNoStrip(t *testing.T) {
	arc := makeTarGz(t, []struct {
		name, body string
		mode       int64
	}{
		{"tool-1.0/bin/hello", "hello world\n", 0o755},
		{"tool-1.0/lib/data.txt", "data", 0o644},
	})
	base := t.TempDir()
	tk := newTestTask(t, base)
	dest := filepath.Join(base, "tool")
	if err := tk.extractTar(arc, dest, true, ""); err != nil {
		t.Fatalf("extractTar strip: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "bin", "hello"))
	if err != nil || string(got) != "hello world\n" {
		t.Fatalf("解压内容错误: %q err=%v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "lib", "data.txt")); err != nil || string(got) != "data" {
		t.Fatalf("lib 内容错误: %q err=%v", got, err)
	}
	if runtime.GOOS == "linux" {
		fi, err := os.Stat(filepath.Join(dest, "bin", "hello"))
		if err != nil || fi.Mode().Perm()&0o111 == 0 {
			t.Errorf("可执行权限未保留: %v %v", fi, err)
		}
	}
	if gzipISize(arc) <= 0 {
		t.Error("gzipISize 应返回正数")
	}
	// 不 strip：保留顶层目录
	dest2 := filepath.Join(base, "raw")
	if err := tk.extractTar(arc, dest2, false, ""); err != nil {
		t.Fatalf("extractTar no-strip: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest2, "tool-1.0", "lib", "data.txt")); err != nil {
		t.Errorf("no-strip 应保留顶层目录: %v", err)
	}
}

func TestExtractTarRejectsTraversal(t *testing.T) {
	arc := makeTarGz(t, []struct {
		name, body string
		mode       int64
	}{
		{"../evil.txt", "evil", 0o644},
	})
	base := t.TempDir()
	tk := newTestTask(t, base)
	if err := tk.extractTar(arc, filepath.Join(base, "dest"), false, ""); err == nil {
		t.Fatal("含路径穿越的归档应被拒绝")
	}
	if _, err := os.Stat(filepath.Join(base, "evil.txt")); err == nil {
		t.Error("路径穿越文件不应被写出")
	}
	// 顶层目录前缀（./ 允许）
	okArc := makeTarGz(t, []struct {
		name, body string
		mode       int64
	}{
		{"./pkg/a.txt", "ok", 0o644},
	})
	if err := tk.extractTar(okArc, filepath.Join(base, "dest2"), true, ""); err != nil {
		t.Fatalf("./ 前缀应允许: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(base, "dest2", "a.txt")); err != nil || string(b) != "ok" {
		t.Errorf("解压结果=%q err=%v", b, err)
	}
}

func TestEmbeddedAssets(t *testing.T) {
	// 生产构建按目标平台只内嵌对应架构资源（arm64 → aarch64、amd64 → x86_64）；非 Linux 开发机构建内嵌全部。
	arches := []string{"aarch64", "x86_64"}
	if runtime.GOOS == "linux" {
		switch runtime.GOARCH {
		case "arm64":
			arches = []string{"aarch64"}
		case "amd64":
			arches = []string{"x86_64"}
		}
	}
	for _, arch := range arches {
		for _, a := range []string{"assets/luajit-" + arch + ".tar.gz", "assets/glibc-" + arch + ".tar.gz"} {
			f, err := embeddedAssets.Open(a)
			if err != nil {
				t.Errorf("缺少内置资源 %s: %v", a, err)
				continue
			}
			_ = f.Close()
		}
	}
	if slices.Contains(arches, "x86_64") {
		if raw, err := embeddedAssets.ReadFile("lib/libgcc_s.so.1.x86_64"); err != nil || len(raw) == 0 {
			t.Errorf("缺少 libgcc_s.so.1.x86_64: %v", err)
		}
	} else if _, err := embeddedAssets.Open("assets/glibc-x86_64.tar.gz"); err == nil {
		t.Error("arm64 构建不应内嵌 x86_64 资源")
	}
	// LuaJIT 内嵌包解压到 dest 根下 bin/ 与 lib/
	base := t.TempDir()
	tk := newTestTask(t, base)
	dest := filepath.Join(base, "luajit")
	if err := tk.extractAsset("assets/luajit-"+arches[0]+".tar.gz", dest, false); err != nil {
		t.Fatalf("extractAsset luajit: %v", err)
	}
	for _, rel := range []string{"bin/luajit.real", "lib/libluajit-5.1.so.2"} {
		fi, err := os.Stat(filepath.Join(dest, filepath.FromSlash(rel)))
		if err != nil || fi.Size() == 0 {
			t.Errorf("内置 LuaJIT 缺少 %s: %v", rel, err)
		}
	}
}

// ---------------- 包装脚本与卸载 ----------------

func TestPhpIniAndWrapper(t *testing.T) {
	dir := t.TempDir()
	if err := phpWriteIni(dir, "8.5.8"); err != nil {
		t.Fatal(err)
	}
	ini, err := os.ReadFile(filepath.Join(dir, "etc", "php.ini"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PHP 8.5.8", "memory_limit = 256M", "date.timezone = Asia/Shanghai", "display_errors = On", "phar.readonly = Off"} {
		if !strings.Contains(string(ini), want) {
			t.Errorf("php.ini 缺少 %q", want)
		}
	}
	extra := "LD_LIBRARY_PATH=\"$D/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}\"\nexport LD_LIBRARY_PATH"
	if err := phpWriteWrapper(dir, extra); err != nil {
		t.Fatal(err)
	}
	w, err := os.ReadFile(filepath.Join(dir, "bin", "php"))
	if err != nil {
		t.Fatal(err)
	}
	ws := string(w)
	for _, want := range []string{"#!/bin/sh", "D=\"" + dir + "\"", extra, "PHPRC=\"$D/etc\"", "export PHPRC", "exec \"$D/bin/php.real\" \"$@\""} {
		if !strings.Contains(ws, want) {
			t.Errorf("php 包装脚本缺少 %q:\n%s", want, ws)
		}
	}
}

func TestSyncProfileAndUninstall(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "dev-env")
	if err := os.MkdirAll(filepath.Join(target, "go", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(target, "go-path", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(target, "python", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(target, "cargo", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(target, "php", "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"go/bin/go", "python/bin/python3", "cargo/bin/rustc", "php/etc/php.ini", "bin/go"} {
		if err := os.WriteFile(filepath.Join(target, filepath.FromSlash(p)), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tk := &task{ctx: context.Background(), target: target, arch: "aarch64", tmpDir: filepath.Join(target, ".rtdl"), links: false, warned: map[string]bool{}}
	tk.syncProfile()
	envSh := filepath.Join(target, "env.sh")
	raw, err := os.ReadFile(envSh)
	if err != nil {
		t.Fatalf("未生成 env.sh: %v", err)
	}
	env := string(raw)
	// 非系统接入模式：<target>/bin 置于 PATH 最前；组件 bin 按原版顺序（靠后的在前）
	wantPrefix := "export PATH=\"" + strings.Join([]string{
		filepath.Join(target, "bin"),
		filepath.Join(target, "cargo", "bin"),
		filepath.Join(target, "go-path", "bin"),
		filepath.Join(target, "go", "bin"),
		filepath.Join(target, "python", "bin"),
	}, ":")
	if !strings.Contains(env, wantPrefix) {
		t.Errorf("PATH 前缀异常:\n%s", env)
	}
	for _, want := range []string{
		"export GOROOT=\"" + target + "/go\"",
		"export GOPATH=\"" + target + "/go-path\"",
		"export GOENV=\"" + target + "/go-path/env\"",
		"export RUSTUP_HOME=\"" + target + "/rustup\"",
		"export CARGO_HOME=\"" + target + "/cargo\"",
		"export PHPRC=\"" + target + "/php/etc\"",
	} {
		if !strings.Contains(env, want) {
			t.Errorf("env.sh 缺少 %q:\n%s", want, env)
		}
	}
	if strings.Contains(env, "JAVA_HOME") || strings.Contains(env, "DENO_DIR") || strings.Contains(env, "BUN_INSTALL") {
		t.Errorf("未安装的组件不应出现在 env.sh:\n%s", env)
	}

	// 卸载 go：删除 go 与 go-path 目录、<target>/bin/go 软链/占位，并重写 env.sh
	if err := tk.uninstallComponent(newCatalog().Get("go")); err != nil {
		t.Fatalf("uninstallComponent: %v", err)
	}
	for _, gone := range []string{filepath.Join(target, "go"), filepath.Join(target, "go-path"), filepath.Join(target, "bin", "go")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s 应被删除", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(target, "python", "bin")); err != nil {
		t.Errorf("卸载 go 不应影响其它组件: %v", err)
	}
	raw2, _ := os.ReadFile(envSh)
	if strings.Contains(string(raw2), "GOROOT") || strings.Contains(string(raw2), "go-path") {
		t.Errorf("卸载后 env.sh 仍包含 Go 配置:\n%s", raw2)
	}
	if !strings.Contains(string(raw2), filepath.Join(target, "python", "bin")) {
		t.Errorf("卸载后 env.sh 应保留 Python:\n%s", raw2)
	}
	if err := tk.uninstallComponent(&Component{Name: "ruby"}); err == nil {
		t.Error("未知组件卸载应报错")
	}
}

func TestRustHelpers(t *testing.T) {
	if !isHex64(strings.Repeat("a1", 32)) || isHex64("xyz") || isHex64(strings.Repeat("g", 64)) {
		t.Error("isHex64 判断错误")
	}
	base := t.TempDir()
	home := filepath.Join(base, "rustup")
	if err := os.MkdirAll(filepath.Join(home, "toolchains", "stable-aarch64-unknown-linux-musl"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findRustToolchain(home); got != filepath.Join(home, "toolchains", "stable-aarch64-unknown-linux-musl") {
		t.Errorf("findRustToolchain=%q", got)
	}
	if got := findRustToolchain(filepath.Join(base, "missing")); got != "" {
		t.Errorf("不存在的目录应返回空: %q", got)
	}
}

// ---------------- HTTP 接口 ----------------

func newTestServer(t *testing.T, mutate func(*Config)) (*Engine, http.Handler, Config) {
	t.Helper()
	cfg := Config{StateDir: t.TempDir(), SystemLinks: true}
	if mutate != nil {
		mutate(&cfg)
	}
	e := newEngine(cfg)
	return e, NewServer(cfg, e).Handler(), cfg
}

func doReq(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("响应不是合法 JSON: %v\n%s", err, rec.Body.String())
	}
	return m
}

func TestAPIHealthMetaDetectStatusLog(t *testing.T) {
	_, h, _ := newTestServer(t, func(c *Config) {
		c.Mirror = "https://cfg.example.com/m"
		c.LANIP = "192.168.1.1"
	})

	rec := doReq(t, h, http.MethodGet, "/api/health", "")
	if rec.Code != 200 {
		t.Fatalf("health 状态码=%d", rec.Code)
	}
	m := decodeBody(t, rec)
	if m["ok"] != true || m["id"] != "linuxbox-runtime" || m["version"] != buildVersion || m["running"] != false {
		t.Errorf("health=%v", m)
	}
	if _, ok := m["uptimeS"]; !ok {
		t.Error("health 缺少 uptimeS")
	}

	rec = doReq(t, h, http.MethodGet, "/api/meta", "")
	if rec.Code != 200 {
		t.Fatalf("meta 状态码=%d", rec.Code)
	}
	m = decodeBody(t, rec)
	if m["ok"] != true || m["id"] != "linuxbox-runtime" || m["systemLinks"] != true || m["mirror"] != "https://cfg.example.com/m" || m["mode"] != "skip" || m["arch"] != archName(runtime.GOARCH) {
		t.Errorf("meta=%v", m)
	}
	if m["lanIP"] != "192.168.1.1" {
		t.Errorf("meta.lanIP=%v", m["lanIP"])
	}
	if _, ok := m["stateDir"].(string); !ok {
		t.Error("meta 缺少 stateDir")
	}

	rec = doReq(t, h, http.MethodGet, "/api/detect", "")
	if rec.Code != 200 {
		t.Fatalf("detect 状态码=%d", rec.Code)
	}
	m = decodeBody(t, rec)
	if m["ok"] != true {
		t.Errorf("detect=%v", m)
	}
	if _, ok := m["disks"].([]any); !ok {
		t.Errorf("detect.disks 应为数组: %v", m["disks"])
	}
	if runtime.GOOS != "linux" && len(m["disks"].([]any)) != 0 {
		t.Errorf("非 Linux 平台不应探测到磁盘: %v", m["disks"])
	}

	rec = doReq(t, h, http.MethodGet, "/api/status", "")
	if rec.Code != 200 {
		t.Fatalf("status 状态码=%d", rec.Code)
	}
	m = decodeBody(t, rec)
	if m["ok"] != true || m["arch"] != archName(runtime.GOARCH) || m["mode"] != "skip" || m["mirror"] != "https://cfg.example.com/m" {
		t.Errorf("status 概要=%v", m)
	}
	list, _ := m["comps"].([]any)
	if len(list) != 11 {
		t.Fatalf("comps=%d want 11", len(list))
	}
	first := list[0].(map[string]any)
	if first["name"] != "python" || first["title"] != "Python" || first["latest"] != "3.13.18" || first["installed"] != false || first["size_mb"].(float64) != 140 || first["base_desc"] == "" {
		t.Errorf("python 状态=%v", first)
	}
	if first["display"] != "3.13.18" {
		t.Errorf("python display=%v", first["display"])
	}
	sel, _ := m["sel"].(map[string]any)
	for _, k := range []string{"python", "nodejs", "java", "deno", "bun", "luajit", "php", "busybox"} {
		if _, ok := sel[k]; !ok {
			t.Errorf("sel 缺少 %s", k)
		}
	}
	for _, k := range []string{"go", "rust", "zig"} {
		if _, ok := sel[k]; ok {
			t.Errorf("sel 不应包含 %s", k)
		}
	}
	py := sel["python"].(map[string]any)
	if py["def"] != "313" || py["sel"] != "313" || len(py["opts"].([]any)) != 5 {
		t.Errorf("sel.python=%v", py)
	}
	javaSel := sel["java"].(map[string]any)
	opts := javaSel["opts"].([]any)
	j25 := opts[len(opts)-1].(map[string]any)
	if j25["v"] != "25" || j25["vnd"] != "Eclipse Temurin" || j25["ver"] != "25.0.5.1+2" {
		t.Errorf("sel.java 25=%v", j25)
	}
	for i := 5; i < len(list); i++ {
		c := list[i].(map[string]any)
		if c["display"] == "" || c["base_desc"] == "" {
			t.Errorf("组件 %v 缺少 display/base_desc", c["name"])
		}
	}
	bbSel := sel["busybox"].(map[string]any)
	if bbSel["def"] != "138" || len(bbSel["opts"].([]any)) != 3 {
		t.Errorf("sel.busybox=%v", bbSel)
	}
	links, _ := m["links"].(map[string]any)
	if links["enabled"] != true || links["profile"] != profileSystem {
		t.Errorf("links=%v", links)
	}

	rec = doReq(t, h, http.MethodGet, "/api/log", "")
	if rec.Code != 200 {
		t.Fatalf("log 状态码=%d", rec.Code)
	}
	m = decodeBody(t, rec)
	if m["ok"] != true || m["running"] != false || m["done"] != false || m["text"] != "" {
		t.Errorf("log=%v", m)
	}
}

func TestAPIVersionMirrorPersistence(t *testing.T) {
	e, h, cfg := newTestServer(t, nil)

	rec := doReq(t, h, http.MethodPost, "/api/version", `{"comp":"python","key":"311"}`)
	if rec.Code != 200 {
		t.Fatalf("version 状态码=%d body=%s", rec.Code, rec.Body)
	}
	m := decodeBody(t, rec)
	if m["ok"] != true || m["comp"] != "python" || m["v"] != "311" || m["ver"] != "3.11.18" || m["size"].(float64) != 130 {
		t.Errorf("version=%v", m)
	}
	rec = doReq(t, h, http.MethodGet, "/api/status", "")
	st := decodeBody(t, rec)
	if st["sel"].(map[string]any)["python"].(map[string]any)["sel"] != "311" {
		t.Error("status 未反映新选择的 python 版本")
	}
	if py := st["comps"].([]any)[0].(map[string]any); py["latest"] != "3.11.18" {
		t.Errorf("python latest=%v", py["latest"])
	}
	// 设置已落盘：新建引擎读取同一 stateDir 应保留
	e2 := newEngine(cfg)
	if got := e2.settingsSnapshot().PythonVer; got != "311" {
		t.Errorf("python_ver 未持久化: %q", got)
	}
	// 选择 Java 21 后描述随之变化
	rec = doReq(t, h, http.MethodPost, "/api/version", `{"comp":"java","key":"21"}`)
	if rec.Code != 200 {
		t.Fatalf("version java 状态码=%d body=%s", rec.Code, rec.Body)
	}
	st = decodeBody(t, doReq(t, h, http.MethodGet, "/api/status", ""))
	javaComp := st["comps"].([]any)[5].(map[string]any)
	if javaComp["display"] != "JDK 21 LTS" || !strings.Contains(javaComp["desc"].(string), "Eclipse Temurin") || javaComp["size_mb"].(float64) != 200 {
		t.Errorf("java 状态=%v", javaComp)
	}
	// 非法版本请求
	for _, body := range []string{`{"comp":"python","key":"999"}`, `{"comp":"go","key":"current"}`, `{"comp":"ruby","key":"1"}`, `not-json`} {
		rec = doReq(t, h, http.MethodPost, "/api/version", body)
		if rec.Code != 400 {
			t.Errorf("version %s 状态码=%d want 400", body, rec.Code)
		}
		if m := decodeBody(t, rec); m["ok"] != false {
			t.Errorf("version %s 响应=%v", body, m)
		}
	}

	// 镜像
	rec = doReq(t, h, http.MethodPost, "/api/mirror", `{"mirror":" https://my.mirror.example.com/lbx/ "}`)
	if rec.Code != 200 {
		t.Fatalf("mirror 状态码=%d body=%s", rec.Code, rec.Body)
	}
	m = decodeBody(t, rec)
	if m["ok"] != true || m["mirror"] != "https://my.mirror.example.com/lbx" {
		t.Errorf("mirror=%v", m)
	}
	st = decodeBody(t, doReq(t, h, http.MethodGet, "/api/status", ""))
	if st["mirror"] != "https://my.mirror.example.com/lbx" {
		t.Errorf("status.mirror=%v", st["mirror"])
	}
	if e.settingsSnapshot().Mirror == nil || *e.settingsSnapshot().Mirror != "https://my.mirror.example.com/lbx" {
		t.Error("mirror 未持久化到设置")
	}
	rec = doReq(t, h, http.MethodPost, "/api/mirror", `{"mirror":"ftp://bad"}`)
	if rec.Code != 400 {
		t.Errorf("非法镜像状态码=%d want 400", rec.Code)
	}
	if e.settingsSnapshot().Mirror == nil {
		t.Error("非法镜像不应清除已保存值")
	}
	rec = doReq(t, h, http.MethodPost, "/api/mirror", `{"mirror":""}`)
	if rec.Code != 200 {
		t.Fatalf("清除镜像状态码=%d", rec.Code)
	}
	m = decodeBody(t, rec)
	if m["ok"] != true || m["mirror"] != "" {
		t.Errorf("清除镜像响应=%v", m)
	}
	if e.settingsSnapshot().Mirror != nil {
		t.Error("清除镜像应置空设置")
	}
	if v := e.JobLog(); !v.Ok {
		t.Error("JobLog ok 应为 true")
	}
}

func TestAPIInstallStopUninstallValidation(t *testing.T) {
	e, h, _ := newTestServer(t, nil)

	// 方法不允许
	for _, path := range []string{"/api/install", "/api/stop", "/api/uninstall", "/api/version", "/api/mirror"} {
		rec := doReq(t, h, http.MethodGet, path, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s 状态码=%d want 405", path, rec.Code)
		}
		if rec.Header().Get("Allow") != "POST" {
			t.Errorf("GET %s Allow=%q", path, rec.Header().Get("Allow"))
		}
		m := decodeBody(t, rec)
		if m["ok"] != false || m["error"] != "method_not_allowed" {
			t.Errorf("GET %s 响应=%v", path, m)
		}
	}

	// 非法安装请求应在启动任务前被拒绝
	badReq := []struct {
		body string
		code string
	}{
		{`not-json`, "bad_request"},
		{`{"target":"","comps":["python"]}`, "bad_target"},
		{`{"target":"/etc/dev-env","comps":["python"]}`, "bad_target"},
		{`{"target":"relative/dev","comps":["python"]}`, "bad_target"},
		{`{"target":"/opt/dev-env","comps":[]}`, "bad_request"},
		{`{"target":"/opt/dev-env","comps":["ruby"]}`, "bad_request"},
	}
	for _, tc := range badReq {
		rec := doReq(t, h, http.MethodPost, "/api/install", tc.body)
		if rec.Code != 400 {
			t.Errorf("install %s 状态码=%d want 400", tc.body, rec.Code)
		}
		m := decodeBody(t, rec)
		if m["ok"] != false || m["error"] != tc.code {
			t.Errorf("install %s 响应=%v want error=%s", tc.body, m, tc.code)
		}
	}
	if e.running() {
		t.Fatal("非法请求不应留下运行中的任务")
	}
	// 没有任务时停止 → 409
	rec := doReq(t, h, http.MethodPost, "/api/stop", `{}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("无任务 stop 状态码=%d want 409", rec.Code)
	}
	if m := decodeBody(t, rec); m["error"] != "not_running" {
		t.Errorf("stop 响应=%v", m)
	}

	// 卸载参数校验
	rec = doReq(t, h, http.MethodPost, "/api/uninstall", `not-json`)
	if rec.Code != 400 {
		t.Errorf("uninstall 非法 JSON 状态码=%d", rec.Code)
	}
	rec = doReq(t, h, http.MethodPost, "/api/uninstall", `{"comp":"ruby"}`)
	if rec.Code != 400 {
		t.Errorf("uninstall 未知组件状态码=%d want 400", rec.Code)
	}

	// 模拟已有任务在运行：并发安装 / 卸载都应返回 409
	e.mu.Lock()
	e.job = &jobState{done: make(chan struct{}), started: make(chan struct{})}
	e.mu.Unlock()
	rec = doReq(t, h, http.MethodPost, "/api/install", `{"target":"/opt/dev-env","comps":["python"]}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("并发 install 状态码=%d want 409 body=%s", rec.Code, rec.Body)
	}
	if m := decodeBody(t, rec); m["error"] != "already_running" {
		t.Errorf("并发 install 响应=%v", m)
	}
	rec = doReq(t, h, http.MethodPost, "/api/uninstall", `{"comp":"python"}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("运行中 uninstall 状态码=%d want 409 body=%s", rec.Code, rec.Body)
	}
	if m := decodeBody(t, rec); m["error"] != "busy" {
		t.Errorf("运行中 uninstall 响应=%v", m)
	}
	if m := decodeBody(t, doReq(t, h, http.MethodGet, "/api/health", "")); m["running"] != true {
		t.Errorf("health.running=%v want true", m["running"])
	}
	e.mu.Lock()
	e.job = nil
	e.mu.Unlock()
}

func TestAPIStaticAndFrontendCSP(t *testing.T) {
	_, h, _ := newTestServer(t, nil)

	rec := doReq(t, h, http.MethodGet, "/", "")
	if rec.Code != 200 {
		t.Fatalf("index 状态码=%d", rec.Code)
	}
	html := rec.Body.String()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("index Content-Type=%q", ct)
	}
	for _, want := range []string{"运行环境", `href="style.css`, `src="app.js`, `src="/api/v1/rpkg-sdk/bridge.js"`, `id="rt-disk"`, `id="rt-rows"`, `id="rt-logbox"`, `id="rt-install"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html 缺少 %q", want)
		}
	}
	// 宿主 CSP: script-src 'self' → 不允许内联脚本/内联事件处理器/内联样式
	if strings.Contains(html, "<script>") || strings.Contains(html, "onclick=") || strings.Contains(html, "onchange=") || strings.Contains(html, "style=") {
		t.Error("index.html 含宿主 CSP 禁止的内联脚本/事件/样式")
	}
	if strings.Contains(html, "remove-app") || strings.Contains(html, "移除本应用") {
		t.Error("不应移植「移除本应用」")
	}

	rec = doReq(t, h, http.MethodGet, "/app.js", "")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/javascript") {
		t.Fatalf("app.js 状态码=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	js := rec.Body.String()
	for _, want := range []string{"STAGE_LABEL", "api/install", "api/stop", "api/uninstall", "api/version", "api/mirror", "api/log", "api/detect", "api/status", "__RTENV_DONE__", "rt-sel-", "ZTEPlusSDK"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js 缺少 %q", want)
		}
	}
	if strings.Contains(js, "innerHTML") {
		t.Error("app.js 不应使用 innerHTML 拼接数据")
	}

	rec = doReq(t, h, http.MethodGet, "/style.css", "")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("style.css 状态码=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	css := rec.Body.String()
	for _, want := range []string{"--rt-primary: var(--primary", ".rt-grid", ".rt-comp", ".rt-ver", ".rt-detail", ".rt-pbar", ".rt-log"} {
		if !strings.Contains(css, want) {
			t.Errorf("style.css 缺少 %q", want)
		}
	}

	if rec := doReq(t, h, http.MethodGet, "/api/nope", ""); rec.Code != 404 {
		t.Errorf("未知接口状态码=%d want 404", rec.Code)
	}
	if rec := doReq(t, h, http.MethodGet, "/missing.js", ""); rec.Code != 404 {
		t.Errorf("未知静态文件状态码=%d want 404", rec.Code)
	}
}

// ---------------- 存储空间下限（1G） ----------------

func TestMinStorageGuard(t *testing.T) {
	err := checkMinStorage("/mnt/usb/dev-env", 300*1024, true)
	if err == nil {
		t.Fatal("可用空间 300 MB 应被拒绝安装")
	}
	for _, want := range []string{"存储空间小于 1G", "不能安装", "300 MB", "U 盘", "扩容"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("提示文案缺少 %q：%s", want, err.Error())
		}
	}
	if !strings.Contains(err.Error(), "/mnt/usb/dev-env") {
		t.Errorf("提示文案应包含安装目录：%s", err.Error())
	}
	if err := checkMinStorage("/mnt/usb/dev-env", minStorageKB, true); err != nil {
		t.Errorf("恰好 1G 应放行：%v", err)
	}
	if err := checkMinStorage("/mnt/usb/dev-env", minStorageKB*2, true); err != nil {
		t.Errorf("大于 1G 应放行：%v", err)
	}
	if err := checkMinStorage("/mnt/usb/dev-env", 0, false); err != nil {
		t.Errorf("无法获取空间信息时应放行：%v", err)
	}
	if err := checkMinStorage("/mnt/usb/dev-env", 0, true); err == nil || !strings.Contains(err.Error(), "0 MB") {
		t.Errorf("0 可用应拒绝并提示 0 MB：%v", err)
	}
	if runtime.GOOS != "linux" {
		if kb, ok := availKBAtPath("/opt/dev-env"); ok || kb != 0 {
			t.Errorf("非 Linux 下 availKBAtPath = (%d, %v)，应为 (0, false)", kb, ok)
		}
	}
}

// ---------------- 目标磁盘可执行性（noexec / fmask） ----------------

func TestExecCapabilityGuard(t *testing.T) {
	mounts := []mountEntry{
		{Mount: "/", FSType: "jffs2", Options: "ro,relatime"},
		{Mount: "/mnt/usb1_1", FSType: "exfat", Options: "rw,nosuid,nodev,noexec,noatime,nodiratime,fmask=0111,dmask=0000,allow_utime=0022,iocharset=utf8,namecase=0,errors=remount-ro"},
		{Mount: "/mnt/ext4", FSType: "ext4", Options: "rw,relatime"},
		{Mount: "/mnt/vfat", FSType: "vfat", Options: "rw,noatime,fmask=0111,dmask=0000"},
		{Mount: "/mnt/umask", FSType: "vfat", Options: "rw,noatime,umask=0077"},
	}
	if ok, reason := checkExecCapable("/mnt/usb1_1/dev-env", mounts); ok || reason != "noexec" {
		t.Errorf("exfat noexec 挂载应判定不可执行：ok=%v reason=%q", ok, reason)
	}
	if ok, reason := checkExecCapable("/mnt/vfat/dev-env", mounts); ok || reason != "mask" {
		t.Errorf("fmask=0111 应判定不可执行：ok=%v reason=%q", ok, reason)
	}
	if ok, reason := checkExecCapable("/mnt/umask/dev-env", mounts); ok || reason != "mask" {
		t.Errorf("umask=0077 应判定不可执行：ok=%v reason=%q", ok, reason)
	}
	if ok, reason := checkExecCapable("/mnt/ext4/dev-env", mounts); !ok || reason != "" {
		t.Errorf("ext4 可执行挂载应放行：ok=%v reason=%q", ok, reason)
	}
	if ok, reason := checkExecCapable("/opt/dev-env", mounts); !ok || reason != "" {
		t.Errorf("根文件系统可执行时应放行：ok=%v reason=%q", ok, reason)
	}
	if ok, _ := checkExecCapable("/mnt/other/dev-env", nil); !ok {
		t.Error("无法读取挂载表时应放行")
	}

	for reason, want := range map[string][]string{
		"noexec": {"noexec", "不能安装", "允许执行", "/mnt/usb1_1/dev-env"},
		"mask":   {"fmask/umask", "不能安装", "允许执行", "/mnt/usb1_1/dev-env"},
	} {
		err := execUnsupportedError("/mnt/usb1_1/dev-env", reason)
		if err == nil {
			t.Fatalf("reason=%s 应返回错误", reason)
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("reason=%s 文案缺少 %q：%s", reason, w, err.Error())
			}
		}
	}

	parsed := parseProcMounts("devtmpfs /dev devtmpfs rw,relatime 0 0\n/dev/sda1 /mnt/usb1_1 exfat rw,noexec,fmask=0111 0 0\n")
	if len(parsed) != 2 || parsed[1].Options != "rw,noexec,fmask=0111" {
		t.Errorf("parseProcMounts 应解析挂载选项：%+v", parsed)
	}

	if runtime.GOOS != "linux" {
		if ok, reason := execCapableAt("/mnt/usb1_1/dev-env"); !ok || reason != "" {
			t.Errorf("非 Linux 下 execCapableAt 应放行：ok=%v reason=%q", ok, reason)
		}
	}
}
