package runtimeenv

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// BusyBox：静态多合一命令工具，从 Alpine 官方 busybox-static 包提取二进制并生成 applet 软链。
//
// 版本来源（均仍在发行版中维护构建）：
//   - 1.38.0（最新，2026-05）：Alpine v3.25 / edge
//   - 1.37.0（2024-09）：Alpine v3.24 / v3.23 / v3.22
//   - 1.36.1（2023-05，稳定分支）：Alpine v3.20
//
// 正常路径使用内置的固定 apk 地址与 SHA256（阿里云 / 清华 / 官方 CDN 三源）。
// 当 Alpine 分支更新包修订号（-rNN）导致固定地址 404 时，自动查询仓库目录列出当前
// 该版本的 apk，并在下载后校验「静态 ELF（无 PT_INTERP）、架构匹配、版本输出匹配」。
const (
	busyboxAlpineCDN = "https://dl-cdn.alpinelinux.org/alpine/"
)

var (
	// busyboxAlpineMirrors 依次尝试的 Alpine 仓库镜像（国内优先）。
	busyboxAlpineMirrors = []string{
		"https://mirrors.aliyun.com/alpine/",
		"https://mirrors.tuna.tsinghua.edu.cn/alpine/",
		busyboxAlpineCDN,
	}
	// busyboxAlpineBranches 每个 BusyBox 版本对应的 Alpine 分支（按新到旧）。
	busyboxAlpineBranches = map[string][]string{
		"1.38.0": {"v3.25", "edge"},
		"1.37.0": {"v3.24", "v3.23", "v3.22"},
		"1.36.1": {"v3.20"},
	}
	busyboxAPKRe    = regexp.MustCompile(`busybox-static-([0-9]+\.[0-9]+\.[0-9]+)-r([0-9]+)\.apk`)
	errBusyboxNotIn = errors.New("APK 中未找到 bin/busybox.static")
)

func busyboxURL(arch, branch, file string) string {
	return busyboxAlpineCDN + branch + "/main/" + arch + "/" + file
}

// newBusyboxComponent 返回 BusyBox 组件（多版本可选，默认最新 1.38.0）。
func newBusyboxComponent() *Component {
	urlA := func(branch, file string) string { return busyboxURL("aarch64", branch, file) }
	urlX := func(branch, file string) string { return busyboxURL("x86_64", branch, file) }
	return &Component{
		Name:       "busybox",
		Title:      "BusyBox",
		Desc:       "静态多合一 BusyBox（Alpine 官方静态构建），补齐系统精简缺失的 head / od / dd / env / sha* 等命令；追加在 PATH 末尾，不覆盖系统命令",
		Dir:        "busybox",
		Sel:        true,
		DefaultKey: "138",
		Options: []optionData{
			{
				Key: "138", Ver: "1.38.0", Latest: "1.38.0", SizeMB: 2, Tag: "v3.25",
				URL: archPair{Aarch64: urlA("v3.25", "busybox-static-1.38.0-r13.apk"), X86_64: urlX("v3.25", "busybox-static-1.38.0-r13.apk")},
				SHA: archPair{Aarch64: "7b67f19e3bda637873475a1e7073c6f5e380ec34e12065865c58b9e308afdbcb", X86_64: "5822fd18865b838db1b7a803084e9c54c72055d6d471d2482ac2444315a6a41d"},
			},
			{
				Key: "137", Ver: "1.37.0", Latest: "1.37.0", SizeMB: 2, Tag: "v3.24",
				URL: archPair{Aarch64: urlA("v3.24", "busybox-static-1.37.0-r35.apk"), X86_64: urlX("v3.24", "busybox-static-1.37.0-r35.apk")},
				SHA: archPair{Aarch64: "dccb891593802ade9f50584c5f88f1e7f3899e34bb13b4c5d9c56ee37441b0f8", X86_64: "c20eb385b7b283b15141ffbe78c9bbe8684a6fda9c4a28f0c0a9052e1c46d8da"},
			},
			{
				Key: "136", Ver: "1.36.1", Latest: "1.36.1", SizeMB: 2, Tag: "v3.20",
				URL: archPair{Aarch64: urlA("v3.20", "busybox-static-1.36.1-r31.apk"), X86_64: urlX("v3.20", "busybox-static-1.36.1-r31.apk")},
				SHA: archPair{Aarch64: "1d8e7a7fc2ed69bdb8eb7be9d962489c21a0f75b72d8a325437c8a09d4cfac70", X86_64: "1ca8a2894b073edea2a04231f335ad48795f92617c5eacae59458c51202068ed"},
			},
		},
	}
}

// busyboxSourceURLs 按固定文件名拼出候选下载地址（镜像优先，再阿里云 / 清华 / 官方 CDN）。
func busyboxSourceURLs(opt *optionData, mirror, arch string) []string {
	raw := opt.URLFor(arch)
	if raw == "" {
		return nil
	}
	file := path.Base(raw)
	branch := opt.Tag
	cands := []string{
		"https://mirrors.aliyun.com/alpine/" + branch + "/main/" + arch + "/" + file,
		"https://mirrors.tuna.tsinghua.edu.cn/alpine/" + branch + "/main/" + arch + "/" + file,
		raw,
	}
	return prependMirror(mirror, file, cands...)
}

// pickBusyboxAPKName 从 Alpine 仓库目录页 HTML 中挑选指定版本修订号最大的 apk 文件名。
func pickBusyboxAPKName(html, ver string) string {
	bestRev := -1
	bestName := ""
	for _, m := range busyboxAPKRe.FindAllStringSubmatch(html, -1) {
		if m[1] != ver {
			continue
		}
		rev, err := strconv.Atoi(m[2])
		if err != nil {
			continue
		}
		if rev > bestRev {
			bestRev = rev
			bestName = m[0]
		}
	}
	return bestName
}

// resolveBusyboxURLs 查询 Alpine 仓库目录（阿里云 / 清华 / 官方 CDN），找出当前版本的 apk 地址。
func (t *task) resolveBusyboxURLs(ver, arch string) ([]string, error) {
	branches := busyboxAlpineBranches[ver]
	if len(branches) == 0 {
		return nil, fmt.Errorf("未知的 BusyBox 版本：%s", ver)
	}
	base := t.cmdContext()
	var lastErr error
	for _, br := range branches {
		var cands []string
		for _, mir := range busyboxAlpineMirrors {
			listURL := mir + br + "/main/" + arch + "/"
			name, err := t.fetchBusyboxListing(listURL, ver)
			if err != nil {
				if lastErr == nil {
					lastErr = err
				}
				continue
			}
			if name != "" {
				cands = append(cands, listURL+name)
			}
		}
		if len(cands) > 0 {
			return cands, nil
		}
		if base.Err() != nil {
			return nil, errStopped
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, nil
}

func (t *task) fetchBusyboxListing(listURL, ver string) (string, error) {
	ctx, cancel := context.WithTimeout(t.cmdContext(), 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "LinuxBox-Runtime/"+buildVersion)
	resp, err := t.eng.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	return pickBusyboxAPKName(string(data), ver), nil
}

// downloadBusybox 下载 BusyBox apk：先试固定地址 + SHA256；失败则回退为目录解析（无预置哈希，
// 后续以静态 ELF 与版本输出校验）。
func (t *task) downloadBusybox(opt *optionData, arc, what string) error {
	urls := t.eng.sourceURLs("busybox", opt, t.mirror, t.arch)
	if t.tryBusyboxSources(urls, arc, opt.SHAFor(t.arch), what) {
		return nil
	}
	if t.cmdContext().Err() != nil {
		return errStopped
	}
	t.warnf("固定版本链接不可用（Alpine 可能已更新包修订号），改为查询 Alpine 仓库当前构建")
	dyn, err := t.resolveBusyboxURLs(opt.Ver, t.arch)
	if err != nil {
		if errors.Is(err, errStopped) || t.cmdContext().Err() != nil {
			return errStopped
		}
		return t.die("解析 BusyBox %s 下载地址失败：%v", opt.Ver, err)
	}
	if len(dyn) == 0 {
		return t.die("未在 Alpine 仓库找到 BusyBox %s（%s）的静态包", opt.Ver, t.arch)
	}
	if t.tryBusyboxSources(dyn, arc, "", what) {
		return nil
	}
	if t.cmdContext().Err() != nil {
		return errStopped
	}
	return t.die("全部下载源均失败：%s", what)
}

func (t *task) tryBusyboxSources(urls []string, arc, sha, what string) bool {
	if len(urls) == 0 {
		return false
	}
	if err := os.MkdirAll(filepath.Dir(arc), 0o755); err != nil {
		return false
	}
	part := arc + ".part"
	for _, u := range urls {
		if t.cmdContext().Err() != nil {
			_ = os.Remove(part)
			return false
		}
		t.logf("      源 %s", u)
		t.prog("download", 0, "连接源："+schemeHost(u), 0)
		if err := t.fetchOne(u, part, what); err != nil {
			_ = os.Remove(part)
			if t.cmdContext().Err() != nil || errors.Is(err, errStopped) {
				return false
			}
			t.warnf("该源不可用，换下一个")
			continue
		}
		if sha != "" {
			t.prog("verify", 0, "校验 SHA256（"+what+"）", 0)
			got, err := fileSHA256(part)
			if err != nil || !strings.EqualFold(got, sha) {
				if got != "" {
					t.warnf("校验不符（%s…），换下一个源", shortHash(got))
				} else {
					t.warnf("该源不可用，换下一个")
				}
				_ = os.Remove(part)
				continue
			}
			t.logf("SHA256 校验通过")
		} else if got, err := fileSHA256(part); err == nil {
			t.logf("已下载 %s（sha256 %s…，未预置校验值，稍后校验静态 ELF 与版本）", what, shortHash(got))
		}
		if err := os.Rename(part, arc); err != nil {
			_ = os.Remove(part)
			return false
		}
		return true
	}
	_ = os.Remove(part)
	return false
}

func isZeroTarBlock(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// extractBusyboxAPK 从 Alpine .apk（多个 gzip 流串联：签名 / 控制 / 数据）中提取 bin/busybox.static。
func extractBusyboxAPK(apkPath, outPath string) error {
	f, err := os.Open(apkPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("不是有效的 APK 包：%w", err)
	}
	defer gz.Close()
	raw, err := io.ReadAll(io.LimitReader(gz, 64<<20))
	if err != nil {
		return fmt.Errorf("解压 APK 失败：%w", err)
	}
	br := bytes.NewReader(raw)
	for br.Len() > 0 {
		// 跳过 tar 结束块与块对齐填充，定位到下一个 tar 流头
		for br.Len() >= 512 {
			pos, _ := br.Seek(0, io.SeekCurrent)
			if pos+512 > int64(len(raw)) || !isZeroTarBlock(raw[pos:pos+512]) {
				break
			}
			_, _ = br.Seek(512, io.SeekCurrent)
		}
		if br.Len() == 0 {
			break
		}
		tr := tar.NewReader(br)
		for {
			hdr, terr := tr.Next()
			if terr == io.EOF {
				break
			}
			if terr != nil {
				return fmt.Errorf("解析 APK 归档失败：%w", terr)
			}
			name := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
			if name != "bin/busybox.static" {
				continue
			}
			if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
				return errBusyboxNotIn
			}
			if hdr.Size <= 0 || hdr.Size > 16<<20 {
				return fmt.Errorf("APK 中 busybox.static 大小异常：%d", hdr.Size)
			}
			tmp := outPath + ".tmp"
			if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(out, tr)
			closeErr := out.Close()
			if cerr != nil || closeErr != nil {
				_ = os.Remove(tmp)
				if cerr != nil {
					return cerr
				}
				return closeErr
			}
			_ = os.Chmod(tmp, 0o755)
			return os.Rename(tmp, outPath)
		}
	}
	return errBusyboxNotIn
}

// verifyBusyboxStaticELF 校验提取出的文件是目标架构的静态可执行文件（无 PT_INTERP，不依赖 musl 加载器）。
func verifyBusyboxStaticELF(filePath, arch string) error {
	ef, err := elf.Open(filePath)
	if err != nil {
		return fmt.Errorf("不是有效的 ELF 可执行文件：%w", err)
	}
	defer ef.Close()
	if ef.Class != elf.ELFCLASS64 {
		return errors.New("ELF 位数不是 64 位")
	}
	want := elf.EM_AARCH64
	if arch == "x86_64" {
		want = elf.EM_X86_64
	}
	if ef.Machine != want {
		return fmt.Errorf("ELF 架构为 %s，与目标 %s 不一致", ef.Machine, arch)
	}
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP {
			return errors.New("可执行文件不是静态构建（存在 PT_INTERP）")
		}
	}
	return nil
}

// parseBusyboxAppletList 解析 `busybox --list` 输出（每行一个 applet 名）。
func parseBusyboxAppletList(out string) []string {
	seen := make(map[string]bool, 256)
	var list []string
	for _, line := range strings.Split(out, "\n") {
		name := strings.TrimSpace(line)
		if name == "" || name == "." || name == ".." || name == "busybox" || seen[name] {
			continue
		}
		if strings.ContainsAny(name, "/\\ \t") {
			continue
		}
		seen[name] = true
		list = append(list, name)
	}
	return list
}

// installBusyboxApplets 在 appletDir 为每个 applet 建立指向 linkTarget（busybox 二进制相对路径）的软链，返回新建数量。
func installBusyboxApplets(appletDir, linkTarget string, applets []string) int {
	n := 0
	for _, a := range applets {
		if a == "busybox" || a == "" || strings.ContainsAny(a, "/\\") {
			continue
		}
		dst := filepath.Join(appletDir, a)
		if lexists(dst) {
			continue
		}
		if err := os.Symlink(linkTarget, dst); err == nil {
			n++
		}
	}
	return n
}

func busyboxVersionMatches(out, ver string) bool {
	return strings.Contains(out, "BusyBox v"+ver)
}

// installBusybox 安装静态 BusyBox：下载 Alpine busybox-static 包 → 提取 → 校验 → 生成 applet 软链。
func (t *task) installBusybox(opt *optionData) error {
	ver := opt.Ver
	t.step("BusyBox %s", ver)
	dest := filepath.Join(t.target, "busybox")
	if t.skipVersion(dest, "BusyBox "+ver, ver) {
		return nil
	}
	arc := filepath.Join(t.tmpDir, "busybox.apk")
	what := fmt.Sprintf("BusyBox %s (%s static)", ver, t.arch)
	if err := t.downloadBusybox(opt, arc, what); err != nil {
		if t.cmdContext().Err() != nil {
			return errStopped
		}
		return err
	}

	t.prog("extract", 0, "从 APK 提取 BusyBox 静态二进制", 0)
	binTmp := filepath.Join(t.tmpDir, "busybox.bin")
	if err := extractBusyboxAPK(arc, binTmp); err != nil {
		if t.cmdContext().Err() != nil {
			return errStopped
		}
		return t.die("解压 BusyBox 失败：%v", err)
	}
	_ = os.Remove(arc)
	if err := verifyBusyboxStaticELF(binTmp, t.arch); err != nil {
		return t.die("BusyBox 校验失败：%v", err)
	}

	var applets []string
	canRun := runtime.GOOS == "linux" && archName(runtime.GOARCH) == t.arch
	if canRun {
		t.prog("verify", 0, "自检 BusyBox 版本与命令清单", 0)
		out, _ := t.runCmd(nil, "", binTmp)
		if !busyboxVersionMatches(out, ver) {
			return t.die("BusyBox 自检失败：版本输出与 %s 不符", ver)
		}
		listOut, lerr := t.runCmd(nil, "", binTmp, "--list")
		if lerr != nil {
			return t.die("BusyBox 无法列出内置命令：%v", lerr)
		}
		applets = parseBusyboxAppletList(listOut)
		if len(applets) == 0 {
			return t.die("BusyBox 未返回任何内置命令")
		}
		t.logf("BusyBox 自检通过（%d 个内置命令）", len(applets))
	} else {
		t.warnf("当前平台无法执行目标架构二进制，跳过版本自检与命令软链生成")
	}

	t.wipeForce(dest, "BusyBox")
	binDir := filepath.Join(dest, "bin")
	appletDir := filepath.Join(dest, "applets")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return t.die("创建目录失败：%s（%v）", binDir, err)
	}
	bb := filepath.Join(binDir, "busybox")
	if err := os.Rename(binTmp, bb); err != nil {
		return t.die("写入 %s 失败：%v", bb, err)
	}
	_ = os.Chmod(bb, 0o755)

	if len(applets) > 0 {
		t.prog("config", 0, "生成 BusyBox applet 命令软链", 0)
		if err := os.MkdirAll(appletDir, 0o755); err != nil {
			return t.die("创建目录失败：%s（%v）", appletDir, err)
		}
		n := installBusyboxApplets(appletDir, "../bin/busybox", applets)
		t.logf("已生成 %d 个 BusyBox 命令软链（%s，追加在 PATH 末尾，不覆盖系统命令；busybox 命令本身优先使用 %s）", n, appletDir, ver)
	}

	t.prog("link", 0, "建立 busybox 命令软链", 0)
	_ = t.link(bb, "busybox")

	_ = t.mark(dest, ver)
	t.prog("done", 100, fmt.Sprintf("BusyBox %s 安装完成（%s）", ver, t.humanSize(dest)), 0)
	t.logf("BusyBox 完成：%s（%s）", dest, t.humanSize(dest))
	return nil
}
