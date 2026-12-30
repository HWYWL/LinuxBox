package runtimeenv

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Human-readable 体积与文件系统小工具。

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func lexists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func isExecutable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0
}

func majorMinor(ver string) string {
	parts := strings.SplitN(ver, ".", 3)
	if len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return ver
}

func writeTextFile(path, content string, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), perm)
}

func (t *task) humanSize(dir string) string {
	return humanKB(dirSizeKB(dir))
}

func (t *task) mark(dir, ver string) error {
	return os.WriteFile(filepath.Join(dir, ".rtenv-version"), []byte(ver+"\n"), 0o644)
}

// ---------- 软链与目录 ----------

// linkTargetDir 返回命令软链目录：默认接入系统 /usr/bin；关闭系统接入时放进 <target>/bin。
func (t *task) linkTargetDir() string {
	if t.links {
		return "/usr/bin"
	}
	return filepath.Join(t.target, "bin")
}

func (t *task) linkPath(name string) string {
	return filepath.Join(t.linkTargetDir(), name)
}

// link 强制建立软链（等价 ln -sf src /usr/bin/name）。
func (t *task) link(src, name string) error {
	dir := t.linkTargetDir()
	// 只读根文件系统（如原厂固件）上 /usr/bin 不可写：不再逐个报错，统一提示一次，
	// 命令由插件终端的 PATH 与环境文件（env.sh）提供。
	if t.links && !isWritable("/usr/bin") {
		t.warnOnce("syslink", "系统 /usr/bin 不可写，跳过命令软链；命令由插件终端的 PATH 与环境文件（env.sh）提供")
		return fmt.Errorf("%s 不可写", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.warnf("创建软链失败：%s -> %s（%v）", filepath.Join(dir, name), src, err)
		return err
	}
	dst := filepath.Join(dir, name)
	_ = os.Remove(dst)
	if err := os.Symlink(src, dst); err != nil {
		t.warnf("创建软链失败：%s -> %s（%v）", dst, src, err)
		return err
	}
	return nil
}

// ensureLink 仅在目标不存在（或为指向不存在目标的软链）时补建软链。
func (t *task) ensureLink(src, name string) {
	if t.links && !isWritable("/usr/bin") {
		t.warnOnce("syslink", "系统 /usr/bin 不可写，跳过命令软链；命令由插件终端的 PATH 与环境文件（env.sh）提供")
		return
	}
	dst := t.linkPath(name)
	if fileExists(dst) {
		return
	}
	if !fileExists(src) && !lexists(src) {
		return
	}
	dir := t.linkTargetDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = os.Remove(dst)
	if err := os.Symlink(src, dst); err != nil {
		t.warnf("创建软链失败：%s -> %s（%v）", dst, src, err)
	}
}

// ---------- 覆盖 / 跳过 ----------

// wipeForce 无条件清除安装基准目录内的旧目录（下载/校验通过后调用）。
func (t *task) wipeForce(dest, title string) {
	if !lexists(dest) {
		return
	}
	cleanTarget := filepath.Clean(t.target)
	cleanDest := filepath.Clean(dest)
	if !strings.HasPrefix(cleanDest, cleanTarget+string(filepath.Separator)) {
		t.warnf("拒绝清除安装目录之外的路径：%s", dest)
		return
	}
	t.logf("%s 覆盖安装：清除 %s（%s）", title, dest, t.humanSize(dest))
	if err := os.RemoveAll(dest); err != nil {
		t.warnf("清除 %s 失败：%v", dest, err)
	}
}

// wipeIfForce 仅在覆盖重装模式下清除（同原版 rt_wipe）。
func (t *task) wipeIfForce(dest, title string) {
	if !t.force {
		return
	}
	t.wipeForce(dest, title)
}

// skipVersion 已装同版本时跳过；版本不同提示「切换」并返回 false（下载成功后才删旧目录）。
func (t *task) skipVersion(dest, title, want string) bool {
	marker, ok := readMarker(dest)
	if !ok {
		return false
	}
	if marker == want {
		if t.force {
			return false
		}
		t.logf("%s 已安装（%s），跳过", title, marker)
		t.prog("skip", 100, title+" 已安装，跳过", 0)
		return true
	}
	t.logf("%s 当前已装 %s，将切换为 %s（下载成功后才删除旧目录）", title, marker, want)
	return false
}

// skipAny 只认标记文件（不比对版本），同原版 rt_skip 用于 Go / Rust / Zig。
func (t *task) skipAny(dest, title string) bool {
	marker, ok := readMarker(dest)
	if !ok || t.force {
		return false
	}
	t.logf("%s 已安装（%s），跳过", title, marker)
	t.prog("skip", 100, title+" 已安装，跳过", 0)
	return true
}

// ---------- 解压前准备 ----------

// ensureXZ 对应原版：缺少 xz 时尝试装包，失败仅警告（Node.js / Zig 的 .tar.xz 需要）。
func (t *task) ensureXZ() {
	if _, _, ok := findXZ(); ok {
		return
	}
	t.logf("系统缺少 xz 解压工具，尝试安装 xz-utils")
	if t.pkgEnsure("xz") || t.pkgEnsure("xz-utils") {
		// 已安装，后面统一复查
	}
	if _, _, ok := findXZ(); !ok {
		t.warnf("xz 不可用，Node.js / Zig（.tar.xz）可能安装失败")
	}
}

// ---------- 各运行时 ----------

func (t *task) installComponent(comp *Component, opt *optionData) error {
	if opt == nil {
		return t.die("组件 %s 没有可用版本", comp.Name)
	}
	if t.ctx != nil && t.ctx.Err() != nil {
		return errStopped
	}
	var err error
	switch comp.Name {
	case "python":
		err = t.installPython(opt)
	case "nodejs":
		err = t.installNode(opt)
	case "go":
		err = t.installGo(opt)
	case "rust":
		err = t.installRust(opt)
	case "zig":
		err = t.installZig(opt)
	case "java":
		err = t.installJava(opt)
	case "deno":
		err = t.installDeno(opt)
	case "bun":
		err = t.installBun(opt)
	case "luajit":
		err = t.installLuajit(opt)
	case "php":
		err = t.installPHP(opt)
	case "busybox":
		err = t.installBusybox(opt)
	default:
		err = t.die("未知组件：%s", comp.Name)
	}
	if t.ctx != nil && t.ctx.Err() != nil {
		return errStopped
	}
	return err
}

// ---- Python ----

func (t *task) fixPythonWrappers(dest, mm string) {
	binDir := filepath.Join(dest, "bin")
	pybin := "python" + mm
	if !isExecutable(filepath.Join(binDir, pybin)) {
		pybin = ""
		entries, err := os.ReadDir(binDir)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, "python3.") && isExecutable(filepath.Join(binDir, name)) {
				pybin = name
				break
			}
		}
		if pybin == "" {
			return
		}
	}
	line := fmt.Sprintf("'''exec' %s %q %q", filepath.Join(binDir, pybin), "$0", "$@")
	// 原版：line="'''exec' $dest/bin/$pybin \"\$0\" \"\$@\"" → '''exec' <path> "$0" "$@"
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(binDir, e.Name())
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		if fi.Size() >= 16384 {
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s := string(raw)
		if !strings.HasPrefix(s, "#!/bin/sh") || !strings.Contains(s, "realpath") {
			continue
		}
		lines := strings.Split(s, "\n")
		if len(lines) < 2 || !strings.Contains(lines[1], "realpath") {
			continue
		}
		lines[1] = line
		tmp := p + ".new"
		if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")), 0o755); err != nil {
			continue
		}
		if err := os.Rename(tmp, p); err != nil {
			_ = os.Remove(tmp)
			continue
		}
		_ = os.Chmod(p, 0o755)
		t.logf("  修正包装脚本：%s", e.Name())
	}
}

func (t *task) installPython(opt *optionData) error {
	ver := opt.Ver
	mm := majorMinor(ver)
	t.step("Python %s（%s）", ver, mm)
	dest := filepath.Join(t.target, "python")
	if t.skipVersion(dest, "Python "+ver, ver) {
		return nil
	}
	arc := filepath.Join(t.tmpDir, "py.tar.gz")
	if err := t.download(t.eng.sourceURLs("python", opt, t.mirror, t.arch), arc, opt.SHAFor(t.arch),
		fmt.Sprintf("Python %s (%s)", ver, t.arch)); err != nil {
		return err
	}
	// 下载并校验通过后才清空旧目录：中途失败不会把可用版本弄丢
	t.wipeForce(dest, "Python")
	// 与系统包冲突时先卸载，否则软链会被覆盖
	if t.links && t.pkgInstalled("python3") {
		t.logf("检测到系统包 python3（%s），先卸载以避免冲突", pkgMgrName())
		if !t.pkgRemove("python3", "python3-pip") {
			t.warnf("卸载系统 python3 失败，继续")
		}
	}
	if err := t.extractOrDie(arc, dest, true, ""); err != nil {
		return err
	}
	_ = os.Remove(arc)

	t.prog("config", 0, "修正 pip 包装脚本", 0)
	t.fixPythonWrappers(dest, mm)

	t.prog("link", 0, "建立 python / pip 命令软链", 0)
	_ = t.link(filepath.Join(dest, "bin", "python3"), "python3")
	_ = t.link(filepath.Join(dest, "bin", "python3"), "python")
	_ = t.link(filepath.Join(dest, "bin", "pip3"), "pip3")
	_ = t.link(filepath.Join(dest, "bin", "pip3"), "pip")

	t.prog("config", 0, "写入 pip 镜像配置（阿里云）", 0)
	_ = os.MkdirAll(filepath.Join(dest, "pip-cache"), 0o755)
	pipConf := fmt.Sprintf(`[global]
index-url = https://mirrors.aliyun.com/pypi/simple/
trusted-host = mirrors.aliyun.com
cache-dir = %s/pip-cache
disable-pip-version-check = true
timeout = 60
`, dest)
	confPath := "/etc/pip.conf"
	if !t.links {
		confPath = filepath.Join(dest, "pip.conf")
	}
	if err := writeTextFile(confPath, pipConf, 0o644); err != nil {
		fallback := filepath.Join(dest, "pip.conf")
		if t.links && fallback != confPath {
			t.warnf("写入 %s 失败：%v，改用 %s", confPath, err, fallback)
			if werr := writeTextFile(fallback, pipConf, 0o644); werr != nil {
				t.warnf("写入 %s 失败：%v", fallback, werr)
			}
		} else {
			t.warnf("写入 %s 失败：%v", confPath, err)
		}
	}

	_ = t.mark(dest, ver)
	t.prog("done", 100, fmt.Sprintf("Python %s 安装完成（%s）", ver, t.humanSize(dest)), 0)
	t.logf("Python 完成：%s（%s）", dest, t.humanSize(dest))
	return nil
}

// ---- Node.js ----

func (t *task) installNode(opt *optionData) error {
	ver := opt.Ver
	t.step("Node.js %s", ver)
	dest := filepath.Join(t.target, "nodejs")
	if t.skipVersion(dest, "Node.js "+ver, ver) {
		return nil
	}
	arc := filepath.Join(t.tmpDir, "node.tar.xz")
	if err := t.download(t.eng.sourceURLs("nodejs", opt, t.mirror, t.arch), arc, opt.SHAFor(t.arch),
		fmt.Sprintf("Node.js %s (%s musl)", ver, t.arch)); err != nil {
		return err
	}
	t.wipeForce(dest, "Node.js")
	if err := t.extractOrDie(arc, dest, true, ""); err != nil {
		return err
	}
	_ = os.Remove(arc)

	t.prog("config", 0, "检查 Node.js 运行依赖", 0)
	nodeBin := filepath.Join(dest, "bin", "node")
	if _, err := t.runCmd(nil, "", nodeBin, "-v"); err != nil {
		if t.cmdContext().Err() != nil {
			return errStopped
		}
		// unofficial-builds 的 musl 版 node 动态依赖 libstdc++（原生 OpenWrt 默认未装）
		t.logf("Node.js 依赖 libstdc++，尝试安装 libstdcpp6")
		if !t.pkgEnsure("libstdcpp6") && !t.pkgEnsure("libstdcpp") {
			t.warnf("libstdc++ 安装失败")
		}
	}

	t.prog("link", 0, "建立 node / npm / npx 命令软链", 0)
	_ = t.link(filepath.Join(dest, "bin", "node"), "node")
	_ = t.link(filepath.Join(dest, "bin", "npm"), "npm")
	_ = t.link(filepath.Join(dest, "bin", "npx"), "npx")

	t.prog("config", 0, "写入 npm 镜像配置（npmmirror）", 0)
	_ = os.MkdirAll(filepath.Join(dest, "etc"), 0o755)
	_ = os.MkdirAll(filepath.Join(dest, "npm-cache"), 0o755)
	npmrc := fmt.Sprintf("registry=https://registry.npmmirror.com\ncache=%s/npm-cache\nfund=false\naudit=false\n", dest)
	if err := writeTextFile(filepath.Join(dest, "etc", "npmrc"), npmrc, 0o644); err != nil {
		t.warnf("写入 npmrc 失败：%v", err)
	}

	_ = t.mark(dest, ver)
	t.prog("done", 100, fmt.Sprintf("Node.js %s 安装完成（%s）", ver, t.humanSize(dest)), 0)
	t.logf("Node.js 完成：%s（%s）", dest, t.humanSize(dest))
	return nil
}

// ---- Go ----

func (t *task) installGo(opt *optionData) error {
	ver := opt.Ver
	t.step("Go %s", ver)
	dest := filepath.Join(t.target, "go")
	if t.skipAny(dest, "Go") {
		return nil
	}
	t.wipeIfForce(dest, "Go")
	t.wipeIfForce(filepath.Join(t.target, "go-path"), "Go 缓存")
	arc := filepath.Join(t.tmpDir, "go.tar.gz")
	if err := t.download(t.eng.sourceURLs("go", opt, t.mirror, t.arch), arc, opt.SHAFor(t.arch),
		fmt.Sprintf("Go %s (%s)", ver, t.arch)); err != nil {
		return err
	}
	if err := t.extractOrDie(arc, dest, true, ""); err != nil {
		return err
	}
	_ = os.Remove(arc)

	t.prog("config", 0, "初始化 GOPATH 与编译缓存", 0)
	gopath := filepath.Join(t.target, "go-path")
	for _, sub := range []string{"bin", "pkg/mod", "cache/build"} {
		_ = os.MkdirAll(filepath.Join(gopath, sub), 0o755)
	}
	goBin := filepath.Join(dest, "bin", "go")
	env := []string{"GOENV=" + filepath.Join(gopath, "env")}
	settings := [][2]string{
		{"GOPATH", gopath},
		{"GOCACHE", filepath.Join(gopath, "cache", "build")},
		{"GOMODCACHE", filepath.Join(gopath, "pkg", "mod")},
		{"GOPROXY", "https://goproxy.cn,direct"},
		{"GOSUMDB", "sum.golang.google.cn"},
		{"GOFLAGS", "-buildvcs=false"},
	}
	for _, kv := range settings {
		if _, err := t.runCmd(env, "", goBin, "env", "-w", kv[0]+"="+kv[1]); err != nil {
			if t.cmdContext().Err() != nil {
				return errStopped
			}
			t.warnOnce("goenv", "写入 go env（%s）失败：%v", kv[0], err)
		}
	}

	t.prog("link", 0, "建立 go / gofmt 命令软链", 0)
	_ = t.link(goBin, "go")
	_ = t.link(filepath.Join(dest, "bin", "gofmt"), "gofmt")

	_ = t.mark(dest, ver)
	t.prog("done", 100, fmt.Sprintf("Go %s 安装完成（%s）", ver, t.humanSize(dest)), 0)
	t.logf("Go 完成：%s（%s），GOPATH=%s", dest, t.humanSize(dest), gopath)
	return nil
}

// ---- Rust ----

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'f':
		case r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

func findRustToolchain(rustupHome string) string {
	entries, err := os.ReadDir(filepath.Join(rustupHome, "toolchains"))
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "stable-") {
			return filepath.Join(rustupHome, "toolchains", e.Name())
		}
	}
	return ""
}

// rustTry 运行一次 rustup-init，同时每 2 秒按 rustup_home 已写入体积刷新进度。
func (t *task) rustTry(dist, upd, rustupHome, cargoHome, triple string) bool {
	initPath := filepath.Join(t.tmpDir, "rustup-init")
	cmd := exec.Command(initPath, "-y", "--no-modify-path", "--profile", "minimal", "--default-toolchain", "stable-"+triple)
	prepareProc(cmd)
	cmd.Env = append(os.Environ(),
		"RUSTUP_HOME="+rustupHome,
		"CARGO_HOME="+cargoHome,
		"RUSTUP_DIST_SERVER="+dist,
		"RUSTUP_UPDATE_ROOT="+upd,
	)
	devnull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err == nil {
		cmd.Stdout = devnull
		cmd.Stderr = devnull
		defer devnull.Close()
	}
	if err := cmd.Start(); err != nil {
		return false
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	ctx := t.cmdContext()
	const total = int64(419430400)
	t0 := time.Now()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			return err == nil
		case <-ctx.Done():
			killProc(cmd)
			<-done
			return false
		case <-ticker.C:
			if time.Since(t0) >= 7200*time.Second {
				t.warnf("工具链安装超时，已中止")
				killProc(cmd)
				<-done
				return false
			}
			got := int64(0)
			if dirExists(rustupHome) {
				got = dirSizeKB(rustupHome) * 1024
			}
			pct := int(got * 100 / total)
			if pct > 97 {
				pct = 97
			}
			if pct < 0 {
				pct = 0
			}
			src := strings.TrimSuffix(dist, "/rust")
			txt := fmt.Sprintf("安装 rustup 工具链 · 已写入 %.0f / %.0f MB（源 %s）", float64(got)/mb, float64(total)/mb, src)
			t.prog("toolchain", pct, txt, total)
		}
	}
}

func (t *task) installRust(opt *optionData) error {
	t.step("Rust (rustup, musl 工具链)")
	rustupHome := filepath.Join(t.target, "rustup")
	cargoHome := filepath.Join(t.target, "cargo")
	if t.skipAny(cargoHome, "Rust") {
		return nil
	}
	t.wipeIfForce(cargoHome, "Rust")
	t.wipeIfForce(rustupHome, "Rust 工具链")
	triple := t.arch + "-unknown-linux-musl"

	// rustup-init 滚动更新，优先读取官方 .sha256，拿不到再回退内置校验值
	sha := ""
	shaFile := filepath.Join(t.tmpDir, "rustup-init.sha256")
	_ = os.Remove(shaFile)
	for _, u := range []string{
		"https://static.rust-lang.org/rustup/dist/" + triple + "/rustup-init.sha256",
		"https://rsproxy.cn/rustup/dist/" + triple + "/rustup-init.sha256",
	} {
		if t.cmdContext().Err() != nil {
			_ = os.Remove(shaFile)
			return errStopped
		}
		if err := t.fetchSmall(u, shaFile); err != nil {
			continue
		}
		raw, _ := os.ReadFile(shaFile)
		fields := strings.Fields(string(raw))
		if len(fields) > 0 && isHex64(fields[0]) {
			sha = fields[0]
			t.logf("rustup-init 校验值取自官方 .sha256：%s…", sha[:12])
			break
		}
	}
	_ = os.Remove(shaFile)
	if sha == "" {
		sha = opt.SHAFor(t.arch)
		t.logf("未能读取官方 .sha256，回退使用内置校验值：%s…", shortHash(sha))
	}

	initPath := filepath.Join(t.tmpDir, "rustup-init")
	if err := t.download(t.eng.sourceURLs("rust", opt, t.mirror, t.arch), initPath, sha,
		fmt.Sprintf("rustup-init (%s musl)", t.arch)); err != nil {
		return err
	}
	_ = os.Chmod(initPath, 0o755)
	t.patchMuslFile(initPath)

	_ = os.MkdirAll(rustupHome, 0o755)
	_ = os.MkdirAll(cargoHome, 0o755)
	t.prog("toolchain", 0, "安装 rustup 工具链（约 400 MB，需数分钟）", 0)
	t.logf("正在安装工具链（约 400 MB，请耐心等待）...")

	// 自定义镜像若含完整 rustup 分发树，工具链也走镜像，避免再连外网
	distSrv, updRoot := "https://rsproxy.cn", "https://rsproxy.cn/rustup"
	if m := strings.TrimRight(t.mirror, "/"); m != "" {
		if t.headOK(m + "/rust/dist/channel-rust-stable.toml") {
			distSrv, updRoot = m+"/rust", m+"/rust/rustup"
		}
	}
	if distSrv != "https://rsproxy.cn" {
		t.logf("工具链使用自定义镜像：%s", distSrv)
	}

	_ = t.rustTry(distSrv, updRoot, rustupHome, cargoHome, triple)
	if t.cmdContext().Err() != nil {
		_ = os.Remove(initPath)
		return errStopped
	}
	rustcBin := filepath.Join(cargoHome, "bin", "rustc")
	if !isExecutable(rustcBin) {
		t.warnf("首选源失败，改用 rsproxy 重试")
		_ = t.rustTry("https://rsproxy.cn", "https://rsproxy.cn/rustup", rustupHome, cargoHome, triple)
	}
	if t.cmdContext().Err() != nil {
		_ = os.Remove(initPath)
		return errStopped
	}
	if !isExecutable(rustcBin) {
		t.warnf("镜像均失败，改用官方源重试")
		_ = t.rustTry("https://static.rust-lang.org", "https://static.rust-lang.org/rustup", rustupHome, cargoHome, triple)
	}
	if t.cmdContext().Err() != nil {
		_ = os.Remove(initPath)
		return errStopped
	}
	if !isExecutable(rustcBin) {
		return t.die("Rust 工具链安装失败")
	}
	// 非 musl 宿主：rustup 刚写出的代理与工具链二进制同样需要改写到内置 musl 加载器
	t.patchMuslPath(rustupHome)
	t.patchMuslPath(cargoHome)
	_ = os.Remove(initPath)

	// x86_64 的 rustc/cargo 动态依赖 libgcc_s.so.1（musl 自身不提供，aarch64 产物不需要）
	env := []string{"RUSTUP_HOME=" + rustupHome, "CARGO_HOME=" + cargoHome}
	if _, err := t.runCmd(env, "", rustcBin, "-V"); err != nil {
		if t.cmdContext().Err() != nil {
			return errStopped
		}
		if !lexists("/usr/lib/libgcc_s.so.1") && !lexists("/lib/libgcc_s.so.1") {
			t.logf("补齐 libgcc_s.so.1（rustc 运行时依赖）")
			_ = t.pkgEnsure("libgcc1")
		}
		if !lexists("/usr/lib/libgcc_s.so.1") && !lexists("/lib/libgcc_s.so.1") {
			if raw, rerr := embeddedAssets.ReadFile("lib/libgcc_s.so.1." + t.arch); rerr == nil {
				if werr := writeTextFile("/usr/lib/libgcc_s.so.1", string(raw), 0o755); werr != nil {
					t.warnf("写入 libgcc_s.so.1 失败：%v", werr)
				} else {
					_ = os.Chmod("/usr/lib/libgcc_s.so.1", 0o755)
				}
			} else {
				t.warnf("缺少 libgcc_s.so.1，rustc 可能无法运行")
			}
		}
		if _, err := t.runCmd(env, "", rustcBin, "-V"); err != nil {
			if t.cmdContext().Err() != nil {
				return errStopped
			}
			t.warnf("rustc 仍无法运行，请手动安装 libgcc1（apk add libgcc1 / opkg install libgcc1）")
		}
	}

	t.prog("config", 0, "安装 rustfmt / clippy 组件", 0)
	t.logf("安装 rustfmt / clippy 组件")
	if _, err := t.runCmd(env, "", filepath.Join(cargoHome, "bin", "rustup"), "component", "add", "rustfmt", "clippy"); err != nil {
		if t.cmdContext().Err() != nil {
			return errStopped
		}
		t.warnf("组件安装失败，不影响基本使用")
	}

	cfgToml := fmt.Sprintf(`[source.crates-io]
replace-with = 'rsproxy-sparse'

[source.rsproxy-sparse]
registry = "sparse+https://rsproxy.cn/index/"

[net]
git-fetch-with-cli = true

[target.%s]
linker = "rust-lld"
`, triple)
	if err := writeTextFile(filepath.Join(cargoHome, "config.toml"), cfgToml, 0o644); err != nil {
		t.warnf("写入 cargo config.toml 失败：%v", err)
	}

	if tc := findRustToolchain(rustupHome); tc != "" {
		lld := filepath.Join(tc, "lib", "rustlib", triple, "bin", "rust-lld")
		if fileExists(lld) {
			_ = t.link(lld, "rust-lld")
		}
	}

	t.prog("link", 0, "建立 rustc / cargo 命令软链", 0)
	for _, b := range []string{"rustc", "cargo", "rustup", "rustfmt", "cargo-clippy", "clippy-driver"} {
		src := filepath.Join(cargoHome, "bin", b)
		if fileExists(src) {
			_ = t.link(src, b)
		}
	}

	// 让 cron / 服务无需环境变量也能找到
	if t.links {
		_ = os.RemoveAll("/root/.cargo")
		_ = os.RemoveAll("/root/.rustup")
		if err := os.Symlink(cargoHome, "/root/.cargo"); err != nil {
			t.warnOnce("root-cargo", "创建 /root/.cargo 软链失败：%v", err)
		}
		if err := os.Symlink(rustupHome, "/root/.rustup"); err != nil {
			t.warnOnce("root-rustup", "创建 /root/.rustup 软链失败：%v", err)
		}
	}

	ver := "stable"
	if out, err := t.runCmd(env, "", rustcBin, "-V"); err == nil {
		if fields := strings.Fields(out); len(fields) >= 2 {
			ver = fields[1]
		}
	}
	_ = t.mark(cargoHome, ver)
	t.prog("done", 100, fmt.Sprintf("Rust 工具链安装完成（%s）", t.humanSize(rustupHome)), 0)
	t.logf("Rust 完成：%s（%s + 工具链 %s）", cargoHome, t.humanSize(cargoHome), t.humanSize(rustupHome))
	return nil
}

// ---- Zig ----

func (t *task) installZig(opt *optionData) error {
	ver := opt.Ver
	t.step("Zig %s", ver)
	dest := filepath.Join(t.target, "zig")
	if t.skipAny(dest, "Zig") {
		return nil
	}
	t.wipeIfForce(dest, "Zig")
	t.wipeIfForce(filepath.Join(t.target, "zig-cache"), "Zig 缓存")
	arc := filepath.Join(t.tmpDir, "zig.tar.xz")
	if err := t.download(t.eng.sourceURLs("zig", opt, t.mirror, t.arch), arc, opt.SHAFor(t.arch),
		fmt.Sprintf("Zig %s (%s)", ver, t.arch)); err != nil {
		return err
	}
	if err := t.extractOrDie(arc, dest, true, ""); err != nil {
		return err
	}
	_ = os.Remove(arc)

	t.prog("config", 0, "初始化 Zig 全局缓存目录", 0)
	_ = os.MkdirAll(filepath.Join(t.target, "zig-cache", "global-cache"), 0o755)
	_ = t.link(filepath.Join(dest, "zig"), "zig")

	_ = t.mark(dest, ver)
	t.prog("done", 100, fmt.Sprintf("Zig %s 安装完成（%s）", ver, t.humanSize(dest)), 0)
	t.logf("Zig 完成：%s（%s）", dest, t.humanSize(dest))
	return nil
}

// ---- Java ----

func (t *task) installJava(opt *optionData) error {
	vnd := opt.Vendor
	if vnd == "" {
		vnd = "OpenJDK"
	}
	t.step("Java %s LTS (OpenJDK %s, %s musl)", opt.Key, opt.Ver, vnd)
	dest := filepath.Join(t.target, "java")
	if marker, ok := readMarker(dest); ok {
		if marker == opt.Ver {
			if !t.force {
				t.logf("Java %s 已安装（%s），跳过", opt.Key, marker)
				t.prog("skip", 100, fmt.Sprintf("Java %s 已安装，跳过", opt.Key), 0)
				return nil
			}
		} else {
			t.logf("Java 当前已装 %s，将切换为 %s（%s）：下载成功后才删除旧目录", marker, opt.Key, opt.Ver)
		}
	}
	arc := filepath.Join(t.tmpDir, "java.tar.gz")
	if err := t.download(t.eng.sourceURLs("java", opt, t.mirror, t.arch), arc, opt.SHAFor(t.arch),
		fmt.Sprintf("OpenJDK %s (%s musl)", opt.Key, t.arch)); err != nil {
		return err
	}
	t.wipeForce(dest, "Java")
	if err := t.extractOrDie(arc, dest, true, ""); err != nil {
		return err
	}
	_ = os.Remove(arc)

	t.prog("link", 0, "建立 java / javac 等命令软链", 0)
	// JDK 8 没有 jshell/jlink，存在才建软链
	for _, b := range []string{"java", "javac", "jar", "jshell", "keytool", "jlink"} {
		src := filepath.Join(dest, "bin", b)
		if fileExists(src) {
			_ = t.link(src, b)
		}
	}

	_ = t.mark(dest, opt.Ver)
	t.prog("done", 100, fmt.Sprintf("JDK %s LTS（%s）安装完成（%s）", opt.Key, opt.Ver, t.humanSize(dest)), 0)
	t.logf("Java 完成：%s（%s，JDK %s LTS / %s）", dest, t.humanSize(dest), opt.Key, opt.Ver)
	return nil
}

// ---- Deno ----

func (t *task) installDeno(opt *optionData) error {
	ver := opt.Ver
	t.step("Deno %s", ver)
	dest := filepath.Join(t.target, "deno")
	if t.skipVersion(dest, "Deno "+ver, ver) {
		return nil
	}
	arc := filepath.Join(t.tmpDir, "deno.zip")
	if err := t.download(t.eng.sourceURLs("deno", opt, t.mirror, t.arch), arc, opt.SHAFor(t.arch),
		fmt.Sprintf("Deno %s (%s)", ver, t.arch)); err != nil {
		return err
	}
	t.wipeForce(dest, "Deno")

	t.prog("extract", 0, "解压 deno 可执行文件", 0)
	_ = os.MkdirAll(filepath.Join(dest, "bin"), 0o755)
	_ = os.MkdirAll(filepath.Join(dest, "compat"), 0o755)
	err := extractZipEntry(arc, filepath.Join(dest, "bin", "deno.bin"), func(name string) int {
		if strings.TrimPrefix(name, "./") == "deno" {
			return 2
		}
		return 0
	})
	if err != nil {
		if errors.Is(err, errZipEntryNotFound) {
			return t.die("deno 压缩包结构异常")
		}
		return t.die("解压失败：deno.zip（%v）", err)
	}
	_ = os.Chmod(filepath.Join(dest, "bin", "deno.bin"), 0o755)
	_ = os.Remove(arc)

	t.prog("extract", 0, "释放 glibc 兼容层", 0)
	if err := t.extractAsset("assets/glibc-"+t.arch+".tar.gz", filepath.Join(dest, "compat"), false); err != nil {
		if t.cmdContext().Err() != nil {
			return errStopped
		}
		t.warnf("缺少 glibc 兼容层：assets/glibc-%s.tar.gz", t.arch)
	}

	t.prog("config", 0, "生成 deno 启动包装脚本", 0)
	denoWrapper := `#!/bin/sh
# 由「运行环境安装器」生成：用内置 glibc 加载器启动 deno（OpenWrt 为 musl）
D="@DEST@"
L=$(ls "$D"/compat/ld-linux*.so.* 2>/dev/null | head -n 1)
[ -n "$L" ] || { echo "deno: 缺少 glibc 兼容层（$D/compat）" >&2; exit 1; }
[ -n "$DENO_DIR" ] || DENO_DIR="$D/cache"
export DENO_DIR
mkdir -p "$DENO_DIR" 2>/dev/null
exec "$L" --library-path "$D/compat" "$D/bin/deno.bin" "$@"
`
	denoWrapper = strings.ReplaceAll(denoWrapper, "@DEST@", dest)
	if err := writeTextFile(filepath.Join(dest, "bin", "deno"), denoWrapper, 0o755); err != nil {
		return t.die("写入 deno 包装脚本失败：%v", err)
	}
	_ = os.Chmod(filepath.Join(dest, "bin", "deno"), 0o755)

	t.prog("link", 0, "建立 deno 命令软链", 0)
	_ = t.link(filepath.Join(dest, "bin", "deno"), "deno")

	_ = t.mark(dest, ver)
	t.prog("done", 100, fmt.Sprintf("Deno %s 安装完成（%s）", ver, t.humanSize(dest)), 0)
	t.logf("Deno 完成：%s（%s）", dest, t.humanSize(dest))
	return nil
}

// ---- Bun ----

func (t *task) installBun(opt *optionData) error {
	ver := opt.Ver
	t.step("Bun %s", ver)
	dest := filepath.Join(t.target, "bun")
	if t.skipVersion(dest, "Bun "+ver, ver) {
		return nil
	}
	arc := filepath.Join(t.tmpDir, "bun.zip")
	if err := t.download(t.eng.sourceURLs("bun", opt, t.mirror, t.arch), arc, opt.SHAFor(t.arch),
		fmt.Sprintf("Bun %s (%s musl)", ver, t.arch)); err != nil {
		return err
	}
	t.wipeForce(dest, "Bun")

	t.prog("extract", 0, "解压 bun 可执行文件", 0)
	_ = os.MkdirAll(filepath.Join(dest, "bin"), 0o755)
	err := extractZipEntry(arc, filepath.Join(dest, "bin", "bun"), func(name string) int {
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(name)), "./")
		if filepath.Base(clean) != "bun" {
			return 0
		}
		// 原版优先 <目录>/bun，再退回根目录 bun
		if strings.Count(clean, "/") == 1 {
			return 2
		}
		if clean == "bun" {
			return 1
		}
		return 0
	})
	if err != nil {
		if errors.Is(err, errZipEntryNotFound) {
			return t.die("bun 压缩包结构异常")
		}
		return t.die("解压失败：bun.zip（%v）", err)
	}
	_ = os.Chmod(filepath.Join(dest, "bin", "bun"), 0o755)
	_ = os.Remove(arc)
	t.patchMuslPath(filepath.Join(dest, "bin"))

	t.prog("link", 0, "建立 bun / bunx 命令软链", 0)
	_ = t.link(filepath.Join(dest, "bin", "bun"), "bun")
	_ = t.link(filepath.Join(dest, "bin", "bun"), "bunx")

	_ = t.mark(dest, ver)
	t.prog("done", 100, fmt.Sprintf("Bun %s 安装完成（%s）", ver, t.humanSize(dest)), 0)
	t.logf("Bun 完成：%s（%s）", dest, t.humanSize(dest))
	return nil
}

// ---- LuaJIT ----

func (t *task) installLuajit(opt *optionData) error {
	ver := opt.Ver
	t.step("LuaJIT %s", ver)
	dest := filepath.Join(t.target, "luajit")
	if marker, ok := readMarker(dest); ok {
		if marker == ver {
			if !t.force {
				t.logf("LuaJIT %s 已安装（%s），跳过", ver, marker)
				t.prog("skip", 100, "LuaJIT "+ver+" 已安装，跳过", 0)
				return nil
			}
		} else {
			t.logf("LuaJIT 当前已装 %s，将切换为 %s", marker, ver)
		}
	}
	t.wipeForce(dest, "LuaJIT")

	t.prog("extract", 0, "释放 LuaJIT（内置包）", 0)
	asset := "assets/luajit-" + t.arch + ".tar.gz"
	if err := t.extractAsset(asset, dest, false); err != nil {
		if t.cmdContext().Err() != nil {
			return errStopped
		}
		return t.die("缺少 LuaJIT 内置包（%s）", asset)
	}
	for _, f := range []string{filepath.Join("bin", "luajit.real"), filepath.Join("lib", "libluajit-5.1.so.2")} {
		_ = os.Chmod(filepath.Join(dest, f), 0o755)
	}
	t.patchMuslPath(dest)

	t.prog("config", 0, "生成 luajit 启动包装脚本", 0)
	wrapper := `#!/bin/sh
# 由「运行环境安装器」生成：带上自带的 libluajit
D="@DEST@"
LD_LIBRARY_PATH="$D/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
export LD_LIBRARY_PATH
exec "$D/bin/luajit.real" "$@"
`
	wrapper = strings.ReplaceAll(wrapper, "@DEST@", dest)
	if err := writeTextFile(filepath.Join(dest, "bin", "luajit"), wrapper, 0o755); err != nil {
		return t.die("写入 luajit 包装脚本失败：%v", err)
	}
	_ = os.Chmod(filepath.Join(dest, "bin", "luajit"), 0o755)

	t.prog("link", 0, "建立 luajit 命令软链", 0)
	_ = t.link(filepath.Join(dest, "bin", "luajit"), "luajit")

	_ = t.mark(dest, ver)
	t.prog("done", 100, fmt.Sprintf("LuaJIT %s 安装完成（%s）", ver, t.humanSize(dest)), 0)
	t.logf("LuaJIT 完成：%s（%s）", dest, t.humanSize(dest))
	return nil
}

// ---- PHP ----

func phpWriteIni(dest, ver string) error {
	ini := fmt.Sprintf(`; 由「运行环境安装器」生成：PHP %s
memory_limit = 256M
date.timezone = Asia/Shanghai
display_errors = On
error_reporting = E_ALL & ~E_DEPRECATED & ~E_STRICT
phar.readonly = Off
`, ver)
	return writeTextFile(filepath.Join(dest, "etc", "php.ini"), ini, 0o644)
}

func phpWriteWrapper(dest, extra string) error {
	wrapper := fmt.Sprintf(`#!/bin/sh
# 由「运行环境安装器」生成
D="%s"
%s
PHPRC="$D/etc"
export PHPRC
exec "$D/bin/php.real" "$@"
`, dest, extra)
	return writeTextFile(filepath.Join(dest, "bin", "php"), wrapper, 0o755)
}

func (t *task) installPHP(opt *optionData) error {
	ver := opt.Ver
	t.step("PHP %s", ver)
	dest := filepath.Join(t.target, "php")
	if t.skipVersion(dest, "PHP "+ver, ver) {
		return nil
	}
	arc := filepath.Join(t.tmpDir, "php.tar.gz")
	what := fmt.Sprintf("PHP %s (%s static)", ver, t.arch)
	if opt.Key == "86" {
		what = fmt.Sprintf("PHP %s (%s musl)", ver, t.arch)
	}
	if err := t.download(t.eng.sourceURLs("php", opt, t.mirror, t.arch), arc, opt.SHAFor(t.arch), what); err != nil {
		return err
	}
	t.wipeForce(dest, "PHP")
	_ = os.MkdirAll(dest, 0o755)

	if opt.Key == "86" {
		// 8.6 上游还没有 musl 静态构建，用 Alpine 的 musl 构建 + 随包依赖库
		t.prog("extract", 0, "解压 PHP 8.6 与依赖库（约 45 MB）", 0)
		if err := t.extractTar(arc, dest, false, ""); err != nil {
			if t.cmdContext().Err() != nil {
				return errStopped
			}
			return t.die("解压失败：php86-rootfs")
		}
		if !isExecutable(filepath.Join(dest, "php", "bin", "php86")) {
			return t.die("PHP 压缩包结构异常")
		}
		_ = os.MkdirAll(filepath.Join(dest, "bin"), 0o755)
		_ = os.MkdirAll(filepath.Join(dest, "lib"), 0o755)
		if err := os.Rename(filepath.Join(dest, "php", "bin", "php86"), filepath.Join(dest, "bin", "php.real")); err != nil {
			return t.die("解压失败：php86-rootfs（%v）", err)
		}
		if entries, err := os.ReadDir(filepath.Join(dest, "php", "lib")); err == nil {
			for _, e := range entries {
				_ = os.Rename(filepath.Join(dest, "php", "lib", e.Name()), filepath.Join(dest, "lib", e.Name()))
			}
		}
		_ = os.Remove(filepath.Join(dest, "php", "lib"))
		_ = os.Remove(filepath.Join(dest, "php", "bin"))
		_ = os.Remove(filepath.Join(dest, "php"))
		_ = os.Chmod(filepath.Join(dest, "bin", "php.real"), 0o755)
		t.patchMuslPath(dest)

		t.prog("config", 0, "写入 php.ini（含扩展清单）", 0)
		_ = os.MkdirAll(filepath.Join(dest, "etc"), 0o755)
		if raw, err := os.ReadFile(filepath.Join(dest, "php86.ini.in")); err == nil {
			ini := strings.ReplaceAll(string(raw), "@DEST@", dest)
			if werr := writeTextFile(filepath.Join(dest, "etc", "php.ini"), ini, 0o644); werr != nil {
				t.warnf("写入 php.ini 失败：%v", werr)
			}
			_ = os.Remove(filepath.Join(dest, "php86.ini.in"))
		} else {
			_ = phpWriteIni(dest, ver)
		}
		extra := "LD_LIBRARY_PATH=\"$D/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}\"\nexport LD_LIBRARY_PATH"
		if err := phpWriteWrapper(dest, extra); err != nil {
			return t.die("写入 php 包装脚本失败：%v", err)
		}
	} else {
		t.prog("extract", 0, "解压 PHP 静态可执行文件", 0)
		if err := t.extractTar(arc, filepath.Join(dest, "bin"), false, ""); err != nil {
			if t.cmdContext().Err() != nil {
				return errStopped
			}
			return t.die("解压失败：php.tar.gz")
		}
		if !fileExists(filepath.Join(dest, "bin", "php")) {
			return t.die("PHP 压缩包结构异常")
		}
		if err := os.Rename(filepath.Join(dest, "bin", "php"), filepath.Join(dest, "bin", "php.real")); err != nil {
			return t.die("解压失败：php.tar.gz（%v）", err)
		}
		_ = os.Chmod(filepath.Join(dest, "bin", "php.real"), 0o755)
		t.patchMuslPath(dest)
		if err := phpWriteIni(dest, ver); err != nil {
			t.warnf("写入 php.ini 失败：%v", err)
		}
		if err := phpWriteWrapper(dest, ""); err != nil {
			return t.die("写入 php 包装脚本失败：%v", err)
		}
	}
	_ = os.Remove(arc)

	t.prog("config", 0, "自检：php -v", 0)
	if _, err := t.runCmd(nil, "", filepath.Join(dest, "bin", "php"), "-r", "echo PHP_VERSION, PHP_EOL;"); err != nil {
		if t.cmdContext().Err() != nil {
			return errStopped
		}
		t.warnf("php 自检未通过（可稍后手动运行 php -v 查看）")
	}

	t.prog("link", 0, "建立 php 命令软链", 0)
	_ = t.link(filepath.Join(dest, "bin", "php"), "php")

	_ = t.mark(dest, ver)
	t.prog("done", 100, fmt.Sprintf("PHP %s 安装完成（%s）", ver, t.humanSize(dest)), 0)
	t.logf("PHP 完成：%s（%s）", dest, t.humanSize(dest))
	return nil
}

// ---------- 收尾：补齐软链 / cc 垫片 / 环境文件 ----------

func (t *task) ensureLinks() {
	d := t.target
	if _, ok := readMarker(filepath.Join(d, "python")); ok {
		t.ensureLink(filepath.Join(d, "python", "bin", "python3"), "python3")
		t.ensureLink(filepath.Join(d, "python", "bin", "python3"), "python")
		t.ensureLink(filepath.Join(d, "python", "bin", "pip3"), "pip3")
		t.ensureLink(filepath.Join(d, "python", "bin", "pip3"), "pip")
	}
	if _, ok := readMarker(filepath.Join(d, "nodejs")); ok {
		t.ensureLink(filepath.Join(d, "nodejs", "bin", "node"), "node")
		t.ensureLink(filepath.Join(d, "nodejs", "bin", "npm"), "npm")
		t.ensureLink(filepath.Join(d, "nodejs", "bin", "npx"), "npx")
	}
	if _, ok := readMarker(filepath.Join(d, "go")); ok {
		t.ensureLink(filepath.Join(d, "go", "bin", "go"), "go")
		t.ensureLink(filepath.Join(d, "go", "bin", "gofmt"), "gofmt")
	}
	if _, ok := readMarker(filepath.Join(d, "cargo")); ok {
		for _, b := range []string{"rustc", "cargo", "rustup", "rustfmt", "cargo-clippy", "clippy-driver"} {
			src := filepath.Join(d, "cargo", "bin", b)
			if fileExists(src) {
				t.ensureLink(src, b)
			}
		}
		if !fileExists(t.linkPath("rust-lld")) {
			if tc := findRustToolchain(filepath.Join(d, "rustup")); tc != "" {
				lld := filepath.Join(tc, "lib", "rustlib", t.arch+"-unknown-linux-musl", "bin", "rust-lld")
				if fileExists(lld) {
					_ = t.link(lld, "rust-lld")
				}
			}
		}
	}
	if _, ok := readMarker(filepath.Join(d, "zig")); ok {
		t.ensureLink(filepath.Join(d, "zig", "zig"), "zig")
	}
	if _, ok := readMarker(filepath.Join(d, "java")); ok {
		for _, b := range []string{"java", "javac", "jar", "jshell", "keytool", "jlink"} {
			src := filepath.Join(d, "java", "bin", b)
			if fileExists(src) {
				t.ensureLink(src, b)
			}
		}
	}
	if _, ok := readMarker(filepath.Join(d, "deno")); ok {
		t.ensureLink(filepath.Join(d, "deno", "bin", "deno"), "deno")
	}
	if _, ok := readMarker(filepath.Join(d, "bun")); ok {
		t.ensureLink(filepath.Join(d, "bun", "bin", "bun"), "bun")
		t.ensureLink(filepath.Join(d, "bun", "bin", "bun"), "bunx")
	}
	if _, ok := readMarker(filepath.Join(d, "luajit")); ok {
		t.ensureLink(filepath.Join(d, "luajit", "bin", "luajit"), "luajit")
	}
	if _, ok := readMarker(filepath.Join(d, "php")); ok {
		t.ensureLink(filepath.Join(d, "php", "bin", "php"), "php")
	}
	if _, ok := readMarker(filepath.Join(d, "busybox")); ok {
		t.ensureLink(filepath.Join(d, "busybox", "bin", "busybox"), "busybox")
	}
	t.installCCShim()
}

const ccShimScript = `#!/bin/sh
# 由「运行环境安装器」生成：gcc 风格链接参数 -> LLD 原生参数
set -f
out=""
for a in "$@"; do
	case "$a" in
		-Wl,*)
			body=${a#-Wl,}
			oldIFS=$IFS; IFS=,
			for p in $body; do out="$out $p"; done
			IFS=$oldIFS
			;;
		-nostartfiles|-nodefaultlibs|-m64|-m32) ;;
		*) out="$out $a" ;;
	esac
done
exec /usr/bin/rust-lld -flavor gnu $out
`

// installCCShim 在系统没有 cc 时为 rustc 直接编译提供链接垫片（不覆盖真实编译器）。
func (t *task) installCCShim() {
	if !t.links {
		return
	}
	if !isExecutable(filepath.Join(t.target, "cargo", "bin", "rustc")) {
		return
	}
	if !fileExists("/usr/bin/rust-lld") {
		return
	}
	if fileExists("/usr/bin/cc") || fileExists("/bin/cc") {
		return
	}
	shim := "/usr/libexec/runtime-installer/cc"
	if err := writeTextFile(shim, ccShimScript, 0o755); err != nil {
		t.warnOnce("ccshim", "写入 cc 垫片失败：%v", err)
		return
	}
	_ = os.Chmod(shim, 0o755)
	_ = os.Remove("/usr/bin/cc")
	if err := os.Symlink(shim, "/usr/bin/cc"); err != nil {
		t.warnOnce("ccshim", "创建 /usr/bin/cc 软链失败：%v", err)
		return
	}
	t.logf("已提供 cc 链接垫片：rustc 直接编译可用（仅链接 Rust 产物，不提供 C 编译）")
}

// syncProfile 生成统一的 PATH / 环境文件：默认写 /etc/profile.d/runtime-installer.sh，
// 若系统目录不可写（如原厂只读根文件系统）则回退写入 <target>/env.sh；返回实际写入的路径。
func (t *task) syncProfile() string {
	target := t.target
	p := ""
	if dirExists(filepath.Join(target, "python", "bin")) {
		p = filepath.Join(target, "python", "bin") + ":" + p
	}
	if dirExists(filepath.Join(target, "nodejs", "bin")) {
		p = filepath.Join(target, "nodejs", "bin") + ":" + p
	}
	if dirExists(filepath.Join(target, "go", "bin")) {
		p = filepath.Join(target, "go", "bin") + ":" + p
	}
	if dirExists(filepath.Join(target, "go-path", "bin")) {
		p = filepath.Join(target, "go-path", "bin") + ":" + p
	}
	if dirExists(filepath.Join(target, "cargo", "bin")) {
		p = filepath.Join(target, "cargo", "bin") + ":" + p
	}
	if dirExists(filepath.Join(target, "java", "bin")) {
		p = filepath.Join(target, "java", "bin") + ":" + p
	}
	if dirExists(filepath.Join(target, "deno", "bin")) {
		p = filepath.Join(target, "deno", "bin") + ":" + p
	}
	if dirExists(filepath.Join(target, "bun", "bin")) {
		p = filepath.Join(target, "bun", "bin") + ":" + p
	}
	if dirExists(filepath.Join(target, "luajit", "bin")) {
		p = filepath.Join(target, "luajit", "bin") + ":" + p
	}
	if dirExists(filepath.Join(target, "php", "bin")) {
		p = filepath.Join(target, "php", "bin") + ":" + p
	}
	if isExecutable(filepath.Join(target, "zig", "zig")) {
		p = filepath.Join(target, "zig") + ":" + p
	}
	if !t.links {
		p = filepath.Join(target, "bin") + ":" + p
	}

	var b strings.Builder
	b.WriteString("# 由「运行环境安装器」应用自动生成，请勿手工修改\n")
	fmt.Fprintf(&b, "export PATH=\"%s$PATH\"\n", p)
	// BusyBox：bin 仅含 busybox 本体，放在 PATH 前面让 `busybox` 命令指向新版本；
	// applets 放在 PATH 末尾作兜底，只补齐系统缺失的命令（head/od/dd/env 等），不覆盖系统自带命令。
	if dirExists(filepath.Join(target, "busybox", "bin")) {
		fmt.Fprintf(&b, "export PATH=\"%s:$PATH\"\n", filepath.Join(target, "busybox", "bin"))
	}
	if dirExists(filepath.Join(target, "busybox", "applets")) {
		fmt.Fprintf(&b, "export PATH=\"$PATH:%s\"\n", filepath.Join(target, "busybox", "applets"))
	}
	if dirExists(filepath.Join(target, "go")) {
		fmt.Fprintf(&b, "export GOROOT=\"%s/go\"\n", target)
		fmt.Fprintf(&b, "export GOPATH=\"%s/go-path\"\n", target)
		fmt.Fprintf(&b, "export GOENV=\"%s/go-path/env\"\n", target)
	}
	if dirExists(filepath.Join(target, "cargo", "bin")) {
		fmt.Fprintf(&b, "export RUSTUP_HOME=\"%s/rustup\"\n", target)
		fmt.Fprintf(&b, "export CARGO_HOME=\"%s/cargo\"\n", target)
	}
	if dirExists(filepath.Join(target, "java", "bin")) {
		fmt.Fprintf(&b, "export JAVA_HOME=\"%s/java\"\n", target)
	}
	if isExecutable(filepath.Join(target, "zig", "zig")) {
		fmt.Fprintf(&b, "export ZIG_GLOBAL_CACHE_DIR=\"%s/zig-cache/global-cache\"\n", target)
	}
	if dirExists(filepath.Join(target, "deno")) {
		fmt.Fprintf(&b, "export DENO_DIR=\"%s/deno/cache\"\n", target)
	}
	if dirExists(filepath.Join(target, "bun")) {
		fmt.Fprintf(&b, "export BUN_INSTALL=\"%s/bun\"\n", target)
	}
	if dirExists(filepath.Join(target, "php", "etc")) {
		fmt.Fprintf(&b, "export PHPRC=\"%s/php/etc\"\n", target)
	}
	if fileExists(filepath.Join(target, "python", "pip.conf")) {
		fmt.Fprintf(&b, "export PIP_CONFIG_FILE=\"%s/python/pip.conf\"\n", target)
	}

	content := b.String()
	fallback := filepath.Join(target, "env.sh")
	candidates := []string{}
	if t.links {
		candidates = append(candidates, profileSystem)
	}
	candidates = append(candidates, fallback)
	for _, path := range candidates {
		if err := writeTextFile(path, content, 0o644); err != nil {
			if path == profileSystem {
				t.warnf("写入 %s 失败：%v，改用 %s", path, err, fallback)
			} else {
				t.warnf("写入 %s 失败：%v", path, err)
			}
			continue
		}
		_ = os.Chmod(path, 0o644)
		t.logf("已写入 %s", path)
		// 记录当前环境文件位置，插件终端启动会话时据此自动加载（/tmp 重启后清空，终端另有默认扫描回退）。
		if dirExists("/tmp") {
			_ = os.WriteFile(runtimeEnvRegistry, []byte(path+"\n"), 0o644)
		}
		return path
	}
	return fallback
}

// ---------- 卸载 ----------

// uninstallComponent 卸载单个运行时（对应原版 uninstall.sh）。
func (t *task) uninstallComponent(c *Component) error {
	rmAll := func(paths ...string) {
		for _, p := range paths {
			_ = os.RemoveAll(p)
		}
	}
	rmLinks := func(names ...string) {
		dir := t.linkTargetDir()
		for _, n := range names {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
	d := t.target
	switch c.Name {
	case "python":
		rmAll(filepath.Join(d, "python"))
		rmLinks("python3", "python", "pip3", "pip")
		if t.links {
			_ = os.Remove("/etc/pip.conf")
		}
	case "nodejs":
		rmAll(filepath.Join(d, "nodejs"))
		rmLinks("node", "npm", "npx")
	case "go":
		rmAll(filepath.Join(d, "go"), filepath.Join(d, "go-path"))
		rmLinks("go", "gofmt")
	case "rust":
		rmAll(filepath.Join(d, "rustup"), filepath.Join(d, "cargo"))
		rmLinks("rustc", "cargo", "rustup", "rustfmt", "cargo-clippy", "clippy-driver", "rust-lld")
		if t.links {
			// cc 垫片由本应用创建时才移除，避免删掉系统真实编译器
			if target, err := os.Readlink("/usr/bin/cc"); err == nil && target == "/usr/libexec/runtime-installer/cc" {
				_ = os.Remove("/usr/bin/cc")
			}
			rmAll("/root/.cargo", "/root/.rustup")
		}
	case "zig":
		rmAll(filepath.Join(d, "zig"), filepath.Join(d, "zig-cache"))
		rmLinks("zig")
	case "java":
		rmAll(filepath.Join(d, "java"))
		rmLinks("java", "javac", "jar", "jshell", "keytool", "javadoc", "jlink")
	case "deno":
		rmAll(filepath.Join(d, "deno"))
		rmLinks("deno")
	case "bun":
		rmAll(filepath.Join(d, "bun"))
		rmLinks("bun", "bunx")
	case "luajit":
		rmAll(filepath.Join(d, "luajit"))
		rmLinks("luajit")
	case "php":
		rmAll(filepath.Join(d, "php"))
		rmLinks("php")
	case "busybox":
		rmAll(filepath.Join(d, "busybox"))
		rmLinks("busybox")
	default:
		return fmt.Errorf("未知组件：%s", c.Name)
	}
	t.syncProfile()
	return nil
}
