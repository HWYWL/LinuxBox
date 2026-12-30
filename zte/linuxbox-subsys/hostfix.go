package subsys

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// 宿主环境一键修复：
//
// 原厂 / OpenWrt 精简宿主常见缺失：
//   - ip-full：自带的 ip 是老版 iproute2/busybox，不支持网络命名空间（ip netns）
//   - udhcpc：精简 busybox 未带该 applet
//   - veth：能力探测在 IPFull=false 时不探测；换用完整 iproute2 后自动验证（内核多已内置 veth）
//   - cgroup2：内核支持但未挂载（原厂 /sys/fs/cgroup 下是 cgroup v1 层级）
//
// 修复方式（不修改只读根目录，全部装在状态目录 <state_dir>/hostfix 下）：
//   - 从 Alpine 官方仓库下载 iproute2-minimal 与依赖库（libcap2/libmnl/libelf/zlib/zstd-libs）、
//     busybox-static（提供 udhcpc），校验 SHA256 后解包到 hostfix；
//   - 内嵌 musl 加载器写到 hostfix/lib，bin/ip 为包装脚本，用「加载器 --library-path」运行 ip；
//   - bin/udhcpc 软链到静态 busybox；把 hostfix/bin 前置进本进程 PATH；
//   - 挂载 cgroup2 到 /sys/fs/cgroup/unified（原厂 v1 层级保留，资源限制走 v1 回退）；
//   - 重启后模块启动时若检测到已安装标记，自动恢复 PATH 与 cgroup2 挂载。

const (
	hostFixDirName     = "hostfix"
	hostFixMarkerFile  = "installed.json"
	hostFixAlpineLine  = "v3.25"
	hostFixAlpineMain  = "/main/"
	hostFixMaxAPKBytes = 32 << 20
)

// hostFixMirrors 是 Alpine 仓库镜像（国内优先；实际下载按顺序尝试，失败回退目录解析）。
var hostFixMirrors = []string{
	"https://mirrors.tuna.tsinghua.edu.cn/alpine/",
	"https://dl-cdn.alpinelinux.org/alpine/",
	"https://mirrors.aliyun.com/alpine/",
}

// hostFixAllowed 判断当前宿主是否允许执行修复（仅 Linux 且 root）。
var hostFixAllowed = func() bool {
	return runtime.GOOS == "linux" && os.Geteuid() == 0
}

// hostFixRun 是后台修复入口（测试可替换）。
var hostFixRun = func(e *Engine) { e.runHostFix() }

type hostFixProgress func(stage, msg string, pct int)

type hostFixMarker struct {
	Arch        string   `json:"arch"`
	Line        string   `json:"line"`
	InstalledAt int64    `json:"installed_at"`
	Packages    []string `json:"packages"`
	Bytes       int64    `json:"bytes"`
}

type hostFixResult struct {
	Ok        bool     `json:"ok"`
	Fixed     []string `json:"fixed"`
	Missing   []string `json:"missing"`
	Message   string   `json:"message"`
	ElapsedMS int64    `json:"elapsed_ms"`
	Bytes     int64    `json:"bytes,omitempty"`
}

type hostFixState struct {
	Running   bool           `json:"running"`
	Stage     string         `json:"stage,omitempty"`
	Pct       int            `json:"pct,omitempty"`
	Message   string         `json:"message,omitempty"`
	Error     string         `json:"error,omitempty"`
	Result    *hostFixResult `json:"result,omitempty"`
	UpdatedAt int64          `json:"updated_at,omitempty"`
}

// hostFixInfo 是 /api/status 与 /api/hostfix 返回的宿主修复状态。
type hostFixInfo struct {
	Installed   bool           `json:"installed"`
	CanFix      bool           `json:"can_fix"`
	Dir         string         `json:"dir"`
	Arch        string         `json:"arch,omitempty"`
	Line        string         `json:"line,omitempty"`
	InstalledAt int64          `json:"installed_at,omitempty"`
	Running     bool           `json:"running"`
	Stage       string         `json:"stage,omitempty"`
	Pct         int            `json:"pct,omitempty"`
	Message     string         `json:"message,omitempty"`
	Error       string         `json:"error,omitempty"`
	Result      *hostFixResult `json:"result,omitempty"`
}

type apkMemberSpec struct {
	Pattern *regexp.Regexp
	Dest    string
	Mode    os.FileMode
}

type hostFixPkgSpec struct {
	Name    string
	Files   map[string]string // 架构 -> 固定 apk 文件名
	SHAs    map[string]string // 架构 -> 固定 apk 的 SHA256
	Members []apkMemberSpec
}

type hostFixReport struct {
	Dir      string
	Packages []string
	Bytes    int64
}

var hostFixPackageList = []hostFixPkgSpec{
	{
		Name:  "iproute2-minimal",
		Files: map[string]string{"aarch64": "iproute2-minimal-7.3.0-r0.apk", "x86_64": "iproute2-minimal-7.3.0-r0.apk"},
		SHAs: map[string]string{
			"aarch64": "c1500852f4cefc6308201cc6afb0ff1e84479aa7c5cc3f504562f404b2dca1c4",
			"x86_64":  "d6d3f4dfd84c1ca646454561d2bf45a08bb51203c5073cee780d931ab1fb7d0f",
		},
		Members: []apkMemberSpec{
			{Pattern: regexp.MustCompile(`^sbin/ip$`), Dest: "libexec/ip", Mode: 0o755},
		},
	},
	{
		Name:  "libcap2",
		Files: map[string]string{"aarch64": "libcap2-2.78-r1.apk", "x86_64": "libcap2-2.78-r1.apk"},
		SHAs: map[string]string{
			"aarch64": "341fad50d0bf53b22e178590bf56b8c71f5c3500f90968351b34fb6a8a10a0d4",
			"x86_64":  "8631839ce731173f4071578c685abfe175d71045a2aa48b359905b5f08e63192",
		},
		Members: []apkMemberSpec{
			{Pattern: regexp.MustCompile(`^usr/lib/libcap\.so\.2\.[0-9.]+$`), Dest: "lib/libcap.so.2", Mode: 0o644},
		},
	},
	{
		Name:  "libmnl",
		Files: map[string]string{"aarch64": "libmnl-1.0.5-r2.apk", "x86_64": "libmnl-1.0.5-r2.apk"},
		SHAs: map[string]string{
			"aarch64": "9b43d814e521455d7cf2d63a3109013c590402439b39494fbeeb03d0211f3cfd",
			"x86_64":  "75437d7d5a421b754655691bc63825fbe963d65e872cc83793d136737b516988",
		},
		Members: []apkMemberSpec{
			{Pattern: regexp.MustCompile(`^usr/lib/libmnl\.so\.0\.[0-9.]+$`), Dest: "lib/libmnl.so.0", Mode: 0o644},
		},
	},
	{
		Name:  "libelf",
		Files: map[string]string{"aarch64": "libelf-0.195-r0.apk", "x86_64": "libelf-0.195-r0.apk"},
		SHAs: map[string]string{
			"aarch64": "f779928a2af51c4d93d3a0c549b55d1119a198836b6ea0cd385afc08e6471c6b",
			"x86_64":  "3a4d6cc35d04d7bc671c0d95aff95d128849a2928fd437eff0d149a1ecaafe66",
		},
		Members: []apkMemberSpec{
			{Pattern: regexp.MustCompile(`^usr/lib/libelf-[0-9.]+\.so$`), Dest: "lib/libelf.so.1", Mode: 0o644},
		},
	},
	{
		Name:  "zlib",
		Files: map[string]string{"aarch64": "zlib-1.4-r0.apk", "x86_64": "zlib-1.4-r0.apk"},
		SHAs: map[string]string{
			"aarch64": "dd5fd78f4a41e92bb11a06c8895dd1f751ed77b12b17a8e9df4a7920520f8bb0",
			"x86_64":  "c81f2e580754a6bebb9b3a17034082d35cfa275723d5a27c47e8bfdfab18aca7",
		},
		Members: []apkMemberSpec{
			{Pattern: regexp.MustCompile(`^usr/lib/libz\.so\.1\.[0-9.]+$`), Dest: "lib/libz.so.1", Mode: 0o644},
		},
	},
	{
		Name:  "zstd-libs",
		Files: map[string]string{"aarch64": "zstd-libs-1.6.0-r1.apk", "x86_64": "zstd-libs-1.6.0-r1.apk"},
		SHAs: map[string]string{
			"aarch64": "550368c84713ae0b199e2acdeb2151310b97688f2c8cc89f71ffa8870dc03d30",
			"x86_64":  "caf4a298cda1f30b9c538dc51cd6871993f4595d2e05c95d611dab305a713b7b",
		},
		Members: []apkMemberSpec{
			{Pattern: regexp.MustCompile(`^usr/lib/libzstd\.so\.1\.[0-9.]+$`), Dest: "lib/libzstd.so.1", Mode: 0o644},
		},
	},
	{
		Name:  "busybox-static",
		Files: map[string]string{"aarch64": "busybox-static-1.38.0-r13.apk", "x86_64": "busybox-static-1.38.0-r13.apk"},
		SHAs: map[string]string{
			"aarch64": "7b67f19e3bda637873475a1e7073c6f5e380ec34e12065865c58b9e308afdbcb",
			"x86_64":  "5822fd18865b838db1b7a803084e9c54c72055d6d471d2482ac2444315a6a41d",
		},
		Members: []apkMemberSpec{
			{Pattern: regexp.MustCompile(`^bin/busybox\.static$`), Dest: "libexec/busybox", Mode: 0o755},
		},
	},
}

func hostFixDir(stateDir string) string { return filepath.Join(stateDir, hostFixDirName) }

// hostFixCapReport 把宿主机能力映射为界面上的修复项名称（已就绪 / 仍缺失）。
func hostFixCapReport(c capsInfo) (fixed, missing []string) {
	add := func(label string, ok bool) {
		if ok {
			fixed = append(fixed, label)
		} else {
			missing = append(missing, label)
		}
	}
	add("ip-full", c.IPFull)
	add("veth", c.Veth)
	add("udhcpc", c.Udhcpc)
	add("cgroup2", c.Cgroup2)
	return fixed, missing
}

func readHostFixMarker(dir, arch string) (hostFixMarker, bool) {
	var m hostFixMarker
	b, err := os.ReadFile(filepath.Join(dir, hostFixMarkerFile))
	if err != nil {
		return m, false
	}
	if err := json.Unmarshal(b, &m); err != nil || m.Arch != arch {
		return hostFixMarker{}, false
	}
	for _, rel := range []string{"bin/ip", "bin/udhcpc", "libexec/ip", "lib/ld-musl-" + arch + ".so.1"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			return hostFixMarker{}, false
		}
	}
	return m, true
}

// hostFixInstalled 判断宿主修复是否已安装且文件完整。
func hostFixInstalled(dir, arch string) bool {
	_, ok := readHostFixMarker(dir, arch)
	return ok
}

// prependPathEntry 把 dir 放到 PATH 最前（去重，保留其余顺序）。
func prependPathEntry(oldPath, dir string) string {
	if dir == "" {
		return oldPath
	}
	var out []string
	out = append(out, dir)
	for _, p := range strings.Split(oldPath, string(os.PathListSeparator)) {
		if p == "" || p == dir {
			continue
		}
		out = append(out, p)
	}
	return strings.Join(out, string(os.PathListSeparator))
}

func hostFixPrependPATH(binDir string) {
	os.Setenv("PATH", prependPathEntry(os.Getenv("PATH"), binDir))
}

// hostFixShellQuote 单引号转义（供包装脚本安全嵌入路径）。
func hostFixShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// hostFixWrapperScript 生成 bin/ip 包装脚本：用内嵌 musl 加载器运行 libexec/ip。
func hostFixWrapperScript(dir, arch string) string {
	loader := filepath.ToSlash(filepath.Join(dir, "lib", "ld-musl-"+arch+".so.1"))
	libDir := filepath.ToSlash(filepath.Join(dir, "lib"))
	ipBin := filepath.ToSlash(filepath.Join(dir, "libexec", "ip"))
	return "#!/bin/sh\n" +
		"# LinuxBox 子系统宿主修复：用内置 musl 加载器运行 Alpine iproute2（不写只读根目录）\n" +
		"exec " + hostFixShellQuote(loader) + " --library-path " + hostFixShellQuote(libDir) + " " + hostFixShellQuote(ipBin) + ` "$@"` + "\n"
}

// writeHostFixLoader 把内嵌的 gzip 压缩 musl 加载器解压到目标路径（先写临时文件再改名）。
func writeHostFixLoader(dst, arch string) error {
	gzBytes := muslLoaderAsset(arch)
	if len(gzBytes) == 0 {
		return fmt.Errorf("缺少内置 musl 加载器资源：%s", arch)
	}
	gz, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return fmt.Errorf("musl 加载器资源损坏：%w", err)
	}
	defer gz.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, cerr := io.Copy(out, gz)
	closeErr := out.Close()
	if cerr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if cerr != nil {
			return cerr
		}
		return closeErr
	}
	_ = os.Chmod(tmp, 0o755)
	return os.Rename(tmp, dst)
}

// hostFixELFMachine 返回目标架构对应的 ELF Machine。
func hostFixELFMachine(arch string) elf.Machine {
	if arch == "x86_64" {
		return elf.EM_X86_64
	}
	return elf.EM_AARCH64
}

// hostFixCheckELF 校验提取出的 ELF 为 64 位目标架构。
// kind 决定对 PT_INTERP 的要求：needMusl 要求解释器为 musl 加载器（ip 等动态可执行文件）；
// static 要求无 PT_INTERP（busybox 静态构建）；any 只校验架构（共享库，
// Alpine 的 libcap.so.2 本身也带 PT_INTERP，不能按静态约束检查）。
func hostFixCheckELF(file, arch, kind string) error {
	ef, err := elf.Open(file)
	if err != nil {
		return fmt.Errorf("不是有效的 ELF：%w", err)
	}
	defer ef.Close()
	if ef.Class != elf.ELFCLASS64 {
		return errors.New("ELF 不是 64 位")
	}
	if ef.Machine != hostFixELFMachine(arch) {
		return fmt.Errorf("ELF 架构为 %s，与目标 %s 不一致", ef.Machine, arch)
	}
	hasInterp := false
	muslInterp := false
	for _, p := range ef.Progs {
		if p.Type != elf.PT_INTERP {
			continue
		}
		hasInterp = true
		b, rerr := io.ReadAll(io.LimitReader(p.Open(), 512))
		if rerr == nil && strings.Contains(string(b), "ld-musl-") {
			muslInterp = true
		}
	}
	switch kind {
	case "needMusl":
		if !hasInterp || !muslInterp {
			return errors.New("可执行文件不是 musl 动态构建（缺少 ld-musl 解释器）")
		}
	case "static":
		if hasInterp {
			return errors.New("文件存在 PT_INTERP（不是静态可执行文件）")
		}
	}
	return nil
}

func isZeroBlock(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

func hostFixWriteMember(tr io.Reader, dst string, mode os.FileMode, size int64) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	n, cerr := io.Copy(f, io.LimitReader(tr, size))
	closeErr := f.Close()
	if cerr != nil || closeErr != nil || n != size {
		_ = os.Remove(tmp)
		if cerr != nil {
			return cerr
		}
		if closeErr != nil {
			return closeErr
		}
		return fmt.Errorf("写入 %s 不完整（%d/%d）", dst, n, size)
	}
	_ = os.Chmod(tmp, mode)
	return os.Rename(tmp, dst)
}

// extractAPKMembers 从 Alpine apk（多个 gzip 流 + 多个 tar 归档：签名/控制流 + 数据流）中
// 按成员规则提取所需文件到 outRoot；所有规则都必须命中，否则报错。
func extractAPKMembers(apkPath, outRoot string, members []apkMemberSpec) error {
	f, err := os.Open(apkPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("不是有效的 APK：%w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(gz, 64<<20))
	_ = gz.Close()
	if err != nil {
		return fmt.Errorf("解压 APK 失败：%w", err)
	}
	matched := make([]bool, len(members))
	br := bytes.NewReader(raw)
	for br.Len() > 0 {
		// 跳过 tar 结束的零块与块对齐填充，定位到下一个 tar 流头（apk 的控制流 + 数据流）
		for br.Len() >= 512 {
			pos, _ := br.Seek(0, io.SeekCurrent)
			if pos+512 > int64(len(raw)) || !isZeroBlock(raw[pos:pos+512]) {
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
			if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
				continue
			}
			name := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
			for i, m := range members {
				if matched[i] || !m.Pattern.MatchString(name) {
					continue
				}
				if hdr.Size <= 0 || hdr.Size > hostFixMaxAPKBytes {
					return fmt.Errorf("APK 成员 %s 大小异常：%d", name, hdr.Size)
				}
				dst := filepath.Join(outRoot, filepath.FromSlash(m.Dest))
				if err := hostFixWriteMember(tr, dst, m.Mode, hdr.Size); err != nil {
					return err
				}
				matched[i] = true
			}
		}
	}
	for i, ok := range matched {
		if !ok {
			return fmt.Errorf("APK 中未找到 %s", members[i].Dest)
		}
	}
	return nil
}

// hostFixVersionCmp 比较点分版本号（如 7.3.0 与 7.10.0）；a<b 返回 -1。
func hostFixVersionCmp(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		av, bv := 0, 0
		if i < len(as) {
			av, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			bv, _ = strconv.Atoi(bs[i])
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	return 0
}

// pickLatestAPKName 从 Alpine 目录页 HTML 中挑选同名包版本/修订号最大的 apk 文件名。
func pickLatestAPKName(html, base string) string {
	re := regexp.MustCompile(regexp.QuoteMeta(base) + `-([0-9][0-9.]*)-r([0-9]+)\.apk`)
	bestName, bestVer, bestRev := "", "", -1
	for _, m := range re.FindAllStringSubmatch(html, -1) {
		rev, err := strconv.Atoi(m[2])
		if err != nil {
			continue
		}
		cmp := hostFixVersionCmp(m[1], bestVer)
		if bestName == "" || cmp > 0 || (cmp == 0 && rev > bestRev) {
			bestName, bestVer, bestRev = m[0], m[1], rev
		}
	}
	return bestName
}

func hostFixFetchTo(ctx context.Context, client *http.Client, rawURL, dst, wantSHA string, timeout time.Duration) error {
	c, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "LinuxBox-Subsys/"+buildVersion)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	part := dst + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, cerr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 32<<20))
	closeErr := f.Close()
	if cerr != nil || closeErr != nil {
		_ = os.Remove(part)
		if cerr != nil {
			return cerr
		}
		return closeErr
	}
	if wantSHA != "" {
		got := hex.EncodeToString(h.Sum(nil))
		if !strings.EqualFold(got, wantSHA) {
			_ = os.Remove(part)
			return fmt.Errorf("SHA256 校验失败（得到 %s）", got[:12])
		}
	}
	return os.Rename(part, dst)
}

func hostFixFetchText(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "LinuxBox-Subsys/"+buildVersion)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// hostFixDownloadPkg 下载一个 apk：先试固定地址 + SHA256；全部失败（如 Alpine 更新了包修订号）
// 则查询仓库目录解析当前文件名（不预置哈希，后续由解包与 ELF 校验兜底）。
func hostFixDownloadPkg(ctx context.Context, client *http.Client, pkg hostFixPkgSpec, arch, dlDir string) (string, error) {
	file := pkg.Files[arch]
	if file == "" {
		return "", fmt.Errorf("不支持的架构：%s", arch)
	}
	dst := filepath.Join(dlDir, file)
	sha := pkg.SHAs[arch]
	var lastErr error
	for _, m := range hostFixMirrors {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		u := m + hostFixAlpineLine + hostFixAlpineMain + arch + "/" + file
		if err := hostFixFetchTo(ctx, client, u, dst, sha, 90*time.Second); err == nil {
			return dst, nil
		} else {
			lastErr = err
		}
	}
	for _, m := range hostFixMirrors {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		listURL := m + hostFixAlpineLine + hostFixAlpineMain + arch + "/"
		html, err := hostFixFetchText(ctx, client, listURL, 8<<20)
		if err != nil {
			if lastErr == nil {
				lastErr = err
			}
			continue
		}
		name := pickLatestAPKName(string(html), pkg.Name)
		if name == "" {
			continue
		}
		if err := hostFixFetchTo(ctx, client, listURL+url.PathEscape(name), dst, "", 90*time.Second); err == nil {
			return dst, nil
		} else if lastErr == nil {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的下载源")
	}
	return "", lastErr
}

// hostFixInstall 下载并安装修复组件到 <stateDir>/hostfix（先写临时目录，成功后原子替换）。
func hostFixInstall(ctx context.Context, stateDir, arch string, client *http.Client, progress hostFixProgress) (hostFixReport, error) {
	report := hostFixReport{Dir: hostFixDir(stateDir)}
	if arch != "aarch64" && arch != "x86_64" {
		return report, fmt.Errorf("宿主修复暂不支持架构 %s", arch)
	}
	final := report.Dir
	staging := final + ".tmp"
	if err := os.RemoveAll(staging); err != nil {
		return report, err
	}
	swapped := false
	defer func() {
		if !swapped {
			_ = os.RemoveAll(staging)
		}
	}()
	for _, sub := range []string{"bin", "lib", "libexec"} {
		if err := os.MkdirAll(filepath.Join(staging, sub), 0o755); err != nil {
			return report, err
		}
	}
	dlDir, err := os.MkdirTemp("", "linuxbox-hostfix-*")
	if err != nil {
		return report, err
	}
	defer os.RemoveAll(dlDir)

	total := len(hostFixPackageList)
	for i, pkg := range hostFixPackageList {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if progress != nil {
			progress("download", fmt.Sprintf("下载 %s（%d/%d）…", pkg.Name, i+1, total), 8+i*58/total)
		}
		apk, err := hostFixDownloadPkg(ctx, client, pkg, arch, dlDir)
		if err != nil {
			return report, fmt.Errorf("下载 %s 失败：%w", pkg.Name, err)
		}
		if fi, err := os.Stat(apk); err == nil {
			report.Bytes += fi.Size()
		}
		if progress != nil {
			progress("extract", fmt.Sprintf("解包 %s（%d/%d）…", pkg.Name, i+1, total), 68+i*20/total)
		}
		if err := extractAPKMembers(apk, staging, pkg.Members); err != nil {
			return report, fmt.Errorf("解包 %s 失败：%w", pkg.Name, err)
		}
		report.Packages = append(report.Packages, pkg.Name)
	}

	if progress != nil {
		progress("apply", "写入 musl 加载器与启动包装…", 90)
	}
	loaderPath := filepath.Join(staging, "lib", "ld-musl-"+arch+".so.1")
	if err := writeHostFixLoader(loaderPath, arch); err != nil {
		return report, fmt.Errorf("写入 musl 加载器失败：%w", err)
	}
	report.Bytes += int64(len(muslLoaderAsset(arch)))
	wrapper := hostFixWrapperScript(final, arch)
	if err := os.WriteFile(filepath.Join(staging, "bin", "ip"), []byte(wrapper), 0o755); err != nil {
		return report, err
	}
	_ = os.Chmod(filepath.Join(staging, "bin", "ip"), 0o755)
	if err := os.Symlink("../libexec/busybox", filepath.Join(staging, "bin", "udhcpc")); err != nil {
		return report, fmt.Errorf("创建 udhcpc 软链失败：%w", err)
	}

	// 校验：ip 为 musl 动态构建；busybox 为静态构建；依赖库为本架构 ELF
	if err := hostFixCheckELF(filepath.Join(staging, "libexec", "ip"), arch, "needMusl"); err != nil {
		return report, fmt.Errorf("ip 可执行文件校验失败：%w", err)
	}
	if err := hostFixCheckELF(filepath.Join(staging, "libexec", "busybox"), arch, "static"); err != nil {
		return report, fmt.Errorf("busybox 可执行文件校验失败：%w", err)
	}
	for _, lib := range []string{"libcap.so.2", "libmnl.so.0", "libelf.so.1", "libz.so.1", "libzstd.so.1"} {
		if err := hostFixCheckELF(filepath.Join(staging, "lib", lib), arch, "any"); err != nil {
			return report, fmt.Errorf("依赖库 %s 校验失败：%w", lib, err)
		}
	}

	marker := hostFixMarker{
		Arch: arch, Line: hostFixAlpineLine, InstalledAt: time.Now().Unix(),
		Packages: report.Packages, Bytes: report.Bytes,
	}
	mb, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return report, err
	}
	if err := os.WriteFile(filepath.Join(staging, hostFixMarkerFile), mb, 0o644); err != nil {
		return report, err
	}
	if err := os.RemoveAll(final); err != nil {
		return report, fmt.Errorf("清理旧目录失败：%w", err)
	}
	if err := os.Rename(staging, final); err != nil {
		return report, fmt.Errorf("替换修复目录失败：%w", err)
	}
	swapped = true
	return report, nil
}

// initHostFix 在模块启动时恢复上次已安装的宿主修复（PATH 与 cgroup2 挂载不随重启保留）。
func initHostFix(e *Engine) {
	if runtime.GOOS != "linux" {
		return
	}
	arch := archName(runtime.GOARCH)
	dir := hostFixDir(e.cfg.StateDir)
	if !hostFixInstalled(dir, arch) {
		return
	}
	hostFixPrependPATH(filepath.Join(dir, "bin"))
	if ok, err := ensureCgroup2Mount(); ok {
		logf("宿主修复：已加载 %s 并确保 cgroup2 就绪", filepath.Join(dir, "bin"))
	} else if !cgroup2OK() {
		logf("宿主修复：启动时挂载 cgroup2 失败：%v", err)
	}
}

// hostFixInfo 汇总宿主修复状态（供 /api/status 与 /api/hostfix 使用）。
func (e *Engine) hostFixInfo() hostFixInfo {
	arch := archName(runtime.GOARCH)
	dir := hostFixDir(e.cfg.StateDir)
	info := hostFixInfo{Dir: dir, CanFix: hostFixAllowed() && !e.running()}
	if m, ok := readHostFixMarker(dir, arch); ok {
		info.Installed = true
		info.Arch = m.Arch
		info.Line = m.Line
		info.InstalledAt = m.InstalledAt
	}
	e.hfMu.Lock()
	st := e.hfState
	e.hfMu.Unlock()
	info.Running = st.Running
	info.Stage = st.Stage
	info.Pct = st.Pct
	info.Message = st.Message
	info.Error = st.Error
	info.Result = st.Result
	if info.Running {
		info.CanFix = false
	}
	return info
}

// capabilitiesForce 清空能力探测缓存并立即重新探测。
func (e *Engine) capabilitiesForce() capsInfo {
	e.capsMu.Lock()
	e.capsAt = time.Time{}
	e.capsMu.Unlock()
	return e.capabilities()
}

// startHostFix 启动后台宿主修复任务，立即返回提示文案。
func (e *Engine) startHostFix() (string, error) {
	if !hostFixAllowed() {
		return "", fmt.Errorf("%w: 需要 root 权限且仅支持 Linux 宿主", errBadRequest)
	}
	if e.running() {
		return "", fmt.Errorf("%w: 子系统安装任务进行中，请完成后再修复宿主环境", errBusy)
	}
	e.hfMu.Lock()
	if e.hfState.Running {
		e.hfMu.Unlock()
		return "", fmt.Errorf("%w: 宿主环境修复正在进行中", errBusy)
	}
	e.hfState = hostFixState{Running: true, Stage: "prepare", Pct: 2, Message: "准备修复宿主环境…", UpdatedAt: time.Now().Unix()}
	e.hfMu.Unlock()
	go hostFixRun(e)
	return "已开始修复宿主环境，正在下载并安装 ip-full / udhcpc 等组件…", nil
}

func (e *Engine) runHostFix() {
	t0 := time.Now()
	arch := archName(runtime.GOARCH)
	set := func(stage, msg string, pct int) {
		e.hfMu.Lock()
		e.hfState.Running = true
		e.hfState.Stage = stage
		e.hfState.Message = msg
		e.hfState.Pct = pct
		e.hfState.UpdatedAt = time.Now().Unix()
		e.hfMu.Unlock()
	}
	dir := hostFixDir(e.cfg.StateDir)
	report, err := hostFixInstall(context.Background(), e.cfg.StateDir, arch, e.client, set)
	if err != nil {
		logf("宿主修复失败: %v", err)
		e.hfMu.Lock()
		e.hfState = hostFixState{Running: false, Stage: "fail", Message: "修复失败", Error: err.Error(), UpdatedAt: time.Now().Unix()}
		e.hfMu.Unlock()
		return
	}
	set("apply", "应用宿主修复（PATH 与 cgroup2 挂载）…", 94)
	hostFixPrependPATH(filepath.Join(dir, "bin"))
	var cgErr error
	if ok, e2 := ensureCgroup2Mount(); !ok {
		cgErr = e2
	}
	caps := e.capabilitiesForce()
	fixed, missing := hostFixCapReport(caps)
	res := &hostFixResult{
		Ok: len(missing) == 0, Fixed: fixed, Missing: missing,
		ElapsedMS: time.Since(t0).Milliseconds(), Bytes: report.Bytes,
	}
	if res.Ok {
		res.Message = "宿主环境已就绪：" + strings.Join(fixed, " / ") + " 全部可用"
	} else {
		res.Message = "修复完成，但仍缺少：" + strings.Join(missing, " / ")
		if len(fixed) > 0 {
			res.Message += "（已就绪：" + strings.Join(fixed, " / ") + "）"
		}
		if cgErr != nil {
			res.Message += "；cgroup2：" + cgErr.Error()
		}
	}
	logf("宿主修复完成：ok=%v fixed=%v missing=%v 耗时=%dms", res.Ok, fixed, missing, res.ElapsedMS)
	e.hfMu.Lock()
	e.hfState = hostFixState{Running: false, Stage: "done", Pct: 100, Message: res.Message, Result: res, UpdatedAt: time.Now().Unix()}
	e.hfMu.Unlock()
}
