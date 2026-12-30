package runtimeenv

import (
	"compress/gzip"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// 宿主兼容层（musl 加载器）：
//
// 组件目录来自上游 musl 构建（OpenWrt 原生可跑），可执行文件的 ELF 解释器是
// /lib/ld-musl-<arch>.so.1。真实中兴原厂固件等 glibc 宿主上没有这个文件，
// 直接执行会因解释器 ENOENT 被 shell 报成 "not found"。
//
// 处理方式：把内嵌的 musl 动态加载器解到 <安装目录>/musl/，在安装目录下建立
// 短文件名软链 m（绝对路径不超过原解释器槽位 25 字节），然后把可执行文件的
// PT_INTERP 原地改写为该短路径。改写后所有可执行文件都能直接 exec，
// 子进程（如 Python subprocess 调用 sys.executable）与 shebang 均不受影响。
const (
	muslLoaderDir    = "musl"
	muslLinkLeaf     = "m"
	muslFallbackLink = "/tmp/linuxbox-musl"
	muslCompatMarker = ".musl-compat"
	muslInterpPrefix = "/lib/ld-musl-"
)

// maxInterpPathLen 返回原解释器字符串可容纳的路径字节数（不含结尾 NUL）。
func maxInterpPathLen(arch string) int {
	if arch == "x86_64" {
		return len("/lib/ld-musl-x86_64.so.1") // 24
	}
	return len("/lib/ld-musl-aarch64.so.1") // 25
}

func muslLoaderFile(arch string) string  { return "ld-musl-" + arch + ".so.1" }
func muslLoaderAsset(arch string) string { return "assets/ld-musl-" + arch + ".so.1.gz" }

// hostNeedsMuslCompat 判断给定系统/架构的宿主是否缺少系统 musl 动态加载器。
// exists 用于探测 /lib/ld-musl-<arch>.so.1 是否存在（测试可注入）。
func hostNeedsMuslCompat(goos, arch string, exists func(string) bool) bool {
	if goos != "linux" || (arch != "aarch64" && arch != "x86_64") {
		return false
	}
	return !exists("/lib/" + muslLoaderFile(arch))
}

func currentHostNeedsMuslCompat(arch string) bool {
	return hostNeedsMuslCompat(runtime.GOOS, arch, func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	})
}

// writeMuslLoader 解压内嵌的 gzip 加载器到目标路径（先写临时文件再改名，避免半截文件）。
func writeMuslLoader(loaderPath, arch string) error {
	src, err := embeddedAssets.Open(muslLoaderAsset(arch))
	if err != nil {
		return fmt.Errorf("缺少内置 musl 加载器资源：%s", muslLoaderAsset(arch))
	}
	defer src.Close()
	gz, err := gzip.NewReader(src)
	if err != nil {
		return fmt.Errorf("musl 加载器资源损坏：%w", err)
	}
	defer gz.Close()
	if err := os.MkdirAll(filepath.Dir(loaderPath), 0o755); err != nil {
		return err
	}
	tmp := loaderPath + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, gz)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	_ = os.Chmod(tmp, 0o755)
	return os.Rename(tmp, loaderPath)
}

// ensureMuslCompat 确保安装目录下存在 musl 加载器与可写入 ELF 短路径软链，返回短路径。
// 安装目录路径过长放不下短名软链时回退到 /tmp/linuxbox-musl（重启后由本函数重建）。
func ensureMuslCompat(target, arch string) (string, error) {
	if target == "" {
		return "", errors.New("未指定安装目录")
	}
	loaderPath := filepath.Join(target, muslLoaderDir, muslLoaderFile(arch))
	if fi, err := os.Stat(loaderPath); err != nil || fi.Size() == 0 {
		if err := writeMuslLoader(loaderPath, arch); err != nil {
			return "", err
		}
	}
	_ = os.Chmod(loaderPath, 0o755)
	link := filepath.Join(target, muslLinkLeaf)
	if len(link) > maxInterpPathLen(arch) {
		link = muslFallbackLink
	}
	if cur, err := os.Readlink(link); err != nil || cur != loaderPath {
		_ = os.Remove(link)
		if err := os.Symlink(loaderPath, link); err != nil {
			return "", err
		}
	}
	return link, nil
}

// patchMuslInterp 把一个 ELF 可执行文件的 PT_INTERP 改写为 link。
// 返回 true 表示实际发生了改写；非 ELF 或解释器不是 musl 加载器时返回 false, nil。
func patchMuslInterp(file, link string) (bool, error) {
	f, err := os.Open(file)
	if err != nil {
		return false, err
	}
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		_ = f.Close()
		return false, nil
	}
	if magic != [4]byte{0x7f, 'E', 'L', 'F'} {
		_ = f.Close()
		return false, nil
	}
	ef, err := elf.NewFile(f)
	if err != nil {
		_ = f.Close()
		return false, nil
	}
	var (
		interp    string
		off, size uint64
	)
	for _, p := range ef.Progs {
		if p.Type != elf.PT_INTERP || p.Filesz == 0 {
			continue
		}
		buf := make([]byte, p.Filesz)
		if _, err := f.ReadAt(buf, int64(p.Off)); err != nil {
			break
		}
		s := string(buf)
		if i := strings.IndexByte(s, 0); i >= 0 {
			s = s[:i]
		}
		interp, off, size = s, p.Off, p.Filesz
		break
	}
	_ = f.Close()
	if interp == "" || !strings.HasPrefix(interp, muslInterpPrefix) {
		return false, nil
	}
	if interp == link {
		return false, nil
	}
	if len(link)+1 > int(size) {
		return false, fmt.Errorf("加载器短路径 %q（%d 字节）超过 ELF 解释器槽位 %d 字节", link, len(link)+1, size)
	}
	w, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err != nil {
		return false, err
	}
	defer w.Close()
	buf := make([]byte, size)
	copy(buf, link)
	if _, err := w.WriteAt(buf, int64(off)); err != nil {
		return false, err
	}
	return true, nil
}

// patchMuslTree 递归改写 root 下所有带执行权限的 musl ELF 可执行文件的解释器。
// 返回实际改写数量与失败数量。
func patchMuslTree(root, link string) (patched, failed int) {
	if root == "" || link == "" {
		return 0, 0
	}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || info.Size() < 64 || info.Mode().Perm()&0o111 == 0 {
			return nil
		}
		f, oerr := os.Open(p)
		if oerr != nil {
			return nil
		}
		var magic [4]byte
		_, rerr := io.ReadFull(f, magic[:])
		_ = f.Close()
		if rerr != nil || magic != [4]byte{0x7f, 'E', 'L', 'F'} {
			return nil
		}
		ok, perr := patchMuslInterp(p, link)
		if perr != nil {
			failed++
			return nil
		}
		if ok {
			patched++
		}
		return nil
	})
	return patched, failed
}

func muslMarkerPath(target string) string { return filepath.Join(target, muslCompatMarker) }

// repairMuslCompat 修复已安装目录在非 musl 宿主上的可执行性：解出加载器、建立短路径软链、
// 批量改写可执行文件解释器。完成后写入 <target>/.musl-compat 标记，后续检查直接跳过。
func repairMuslCompat(target, arch string, logf func(string, ...any)) error {
	if target == "" || !currentHostNeedsMuslCompat(arch) {
		return nil
	}
	link, err := ensureMuslCompat(target, arch)
	if err != nil {
		return err
	}
	marker := muslMarkerPath(target)
	if raw, err := os.ReadFile(marker); err == nil && strings.TrimSpace(string(raw)) == link {
		return nil
	}
	n, failed := patchMuslTree(target, link)
	if werr := os.WriteFile(marker, []byte(link+"\n"), 0o644); werr != nil {
		return werr
	}
	if logf != nil && (n > 0 || failed > 0) {
		if failed > 0 {
			logf("musl 兼容层：已改写 %d 个可执行文件，%d 个失败（%s）", n, failed, link)
		} else {
			logf("musl 兼容层：已为 %d 个可执行文件写入加载器路径（%s）", n, link)
		}
	}
	return nil
}

// repairMuslTargets 对配置目标、上次安装目标与所有候选磁盘的安装目录做幂等修复。
func (e *Engine) repairMuslTargets() {
	if !currentHostNeedsMuslCompat(e.arch) {
		return
	}
	targets := map[string]bool{}
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t != "" && strings.HasPrefix(t, "/") {
			targets[filepath.Clean(t)] = true
		}
	}
	add(e.cfg.TargetDir)
	if s := e.settingsSnapshot(); s.LastTarget != "" {
		add(s.LastTarget)
	}
	for _, d := range probeDisks() {
		add(d.Target)
	}
	for t := range targets {
		if !dirExists(t) {
			continue
		}
		// 自定义安装目录的环境文件不在默认扫描路径内，启动时顺手补回登记文件，供终端加载。
		if envFile := filepath.Join(t, "env.sh"); fileExists(envFile) {
			if raw, err := os.ReadFile(runtimeEnvRegistry); err != nil || strings.TrimSpace(string(raw)) == "" {
				_ = os.WriteFile(runtimeEnvRegistry, []byte(envFile+"\n"), 0o644)
			}
		}
		if err := repairMuslCompat(t, e.arch, log.Printf); err != nil {
			log.Printf("musl 兼容层处理失败（%s）：%v", t, err)
		}
	}
}

// patchMuslPath 是任务上下文里的批量改写封装：失败只警告不中断安装。
func (t *task) muslCompatLink() string {
	if !currentHostNeedsMuslCompat(t.arch) {
		return ""
	}
	if t.muslLinkReady {
		return t.muslLink
	}
	t.muslLinkReady = true
	link, err := ensureMuslCompat(t.target, t.arch)
	if err != nil {
		t.warnOnce("muslcompat", "启用 musl 兼容层失败：%v", err)
		return ""
	}
	t.muslLink = link
	return link
}

func (t *task) patchMuslPath(root string) {
	link := t.muslCompatLink()
	if link == "" || root == "" || !dirExists(root) {
		return
	}
	n, failed := patchMuslTree(root, link)
	if n > 0 {
		t.logf("已为 %d 个可执行文件写入 musl 加载器路径（%s）", n, link)
	}
	if failed > 0 {
		t.warnf("有 %d 个可执行文件写入 musl 加载器路径失败", failed)
	}
}

func (t *task) patchMuslFile(file string) {
	link := t.muslCompatLink()
	if link == "" || file == "" {
		return
	}
	if _, err := patchMuslInterp(file, link); err != nil {
		t.warnf("写入 musl 加载器路径失败（%s）：%v", file, err)
	}
}

// finalizeMuslCompat 在安装收尾时对整棵安装目录再扫一遍（覆盖组件安装后新增的文件）并写标记。
func (t *task) finalizeMuslCompat() {
	link := t.muslCompatLink()
	if link == "" {
		return
	}
	t.patchMuslPath(t.target)
	_ = os.WriteFile(muslMarkerPath(t.target), []byte(link+"\n"), 0o644)
}
