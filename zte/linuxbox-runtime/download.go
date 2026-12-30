package runtimeenv

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const mb = 1024 * 1024

func shortHash(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func schemeHost(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return raw
}

// prependMirror 在候选地址前插入「镜像根地址/文件名」（镜像根下直接放各安装包，文件名与官方一致）。
func prependMirror(mirror, file string, rest ...string) []string {
	var out []string
	if m := strings.TrimRight(strings.TrimSpace(mirror), "/"); m != "" {
		out = append(out, m+"/"+file)
	}
	return append(out, rest...)
}

// sourceURLs 按原版 install.sh 的规则拼出某组件、某架构的候选下载地址（镜像优先）。
func (e *Engine) sourceURLs(compName string, opt *optionData, mirror, arch string) []string {
	if opt == nil {
		return nil
	}
	a := func(aa, xx string) string {
		if arch == "x86_64" {
			return xx
		}
		return aa
	}
	switch compName {
	case "python":
		pyarch := a("aarch64-unknown-linux-musl", "x86_64-unknown-linux-musl")
		file := fmt.Sprintf("cpython-%s+%s-%s-install_only.tar.gz", opt.Ver, opt.Tag, pyarch)
		return prependMirror(mirror, file,
			fmt.Sprintf("https://mirror.nju.edu.cn/github-release/astral-sh/python-build-standalone/%s/%s", opt.Tag, file),
			"https://gh-proxy.com/https://github.com/astral-sh/python-build-standalone/releases/download/"+opt.Tag+"/"+file,
			"https://github.com/astral-sh/python-build-standalone/releases/download/"+opt.Tag+"/"+file,
		)
	case "nodejs":
		file := fmt.Sprintf("node-%s-linux-%s-musl.tar.xz", opt.Ver, a("arm64", "x64"))
		return prependMirror(mirror, file,
			"https://cdn.npmmirror.com/binaries/node-unofficial-builds/"+opt.Ver+"/"+file,
			"https://unofficial-builds.nodejs.org/download/release/"+opt.Ver+"/"+file,
		)
	case "go":
		file := fmt.Sprintf("go%s.linux-%s.tar.gz", opt.Ver, a("arm64", "amd64"))
		return prependMirror(mirror, file,
			"https://mirrors.aliyun.com/golang/"+file,
			"https://mirrors.ustc.edu.cn/golang/"+file,
		)
	case "rust":
		file := "rustup-init-" + arch
		return prependMirror(mirror, file,
			"https://rsproxy.cn/rustup/dist/"+arch+"-unknown-linux-musl/rustup-init",
			"https://static.rust-lang.org/rustup/dist/"+arch+"-unknown-linux-musl/rustup-init",
		)
	case "zig":
		file := fmt.Sprintf("zig-%s-linux-%s.tar.xz", arch, opt.Ver)
		return prependMirror(mirror, file, "https://ziglang.org/download/"+opt.Ver+"/"+file)
	case "java":
		raw := opt.URLFor(arch)
		if raw == "" {
			return nil
		}
		file := path.Base(raw)
		if strings.Contains(raw, "github.com") {
			return prependMirror(mirror, file, raw, "https://gh-proxy.com/"+raw)
		}
		return prependMirror(mirror, file, raw)
	case "deno":
		file := fmt.Sprintf("deno-%s-unknown-linux-gnu.zip", arch)
		base := "https://github.com/denoland/deno/releases/download/v" + opt.Ver + "/" + file
		return prependMirror(mirror, "deno/v"+opt.Ver+"/"+file, "https://gh-proxy.com/"+base, base)
	case "bun":
		file := fmt.Sprintf("bun-linux-%s-musl.zip", a("aarch64", "x64"))
		base := "https://github.com/oven-sh/bun/releases/download/bun-" + opt.Ver + "/" + file
		return prependMirror(mirror, "bun/"+opt.Ver+"/"+file, "https://gh-proxy.com/"+base, base)
	case "busybox":
		return busyboxSourceURLs(opt, mirror, arch)
	case "php":
		par := a("aarch64", "x86_64")
		if opt.Key == "86" {
			file := "php86-rootfs-" + par + ".tar.gz"
			base := "https://github.com/HWYWL/runtime-env/releases/download/" + php86AssetTag + "/" + file
			return prependMirror(mirror, file, "https://gh-proxy.com/"+base, base)
		}
		file := fmt.Sprintf("php-%s-cli-linux-%s.tar.gz", opt.Ver, par)
		base := "https://dl.static-php.dev/static-php-cli/common/" + file
		return prependMirror(mirror, "php/"+opt.Ver+"/"+file, "https://gh-proxy.com/"+base, base)
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// fetchOne 下载单个 URL 到 part 文件，并按秒刷新进度（与原版 rt_fetch_prog 对应）。
func (t *task) fetchOne(rawURL, part, what string) error {
	req, err := http.NewRequestWithContext(t.ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "LinuxBox-Runtime/"+buildVersion)
	resp, err := t.eng.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	total := resp.ContentLength
	var got int64
	lastReport := time.Now()
	var lastBytes int64
	report := func(force bool) {
		now := time.Now()
		if !force && now.Sub(lastReport) < time.Second {
			return
		}
		el := now.Sub(lastReport).Seconds()
		if el <= 0 {
			el = 1
		}
		speed := float64(got-lastBytes) / mb / el
		lastReport = now
		lastBytes = got
		if total > 0 {
			pct := int(got * 100 / total)
			if pct > 99 {
				pct = 99
			}
			txt := fmt.Sprintf("下载 %s · %.0f / %.0f MB · %.1f MB/s", what, float64(got)/mb, float64(total)/mb, speed)
			t.prog("download", pct, txt, total)
		} else {
			txt := fmt.Sprintf("下载 %s · %.0f MB · %.1f MB/s", what, float64(got)/mb, speed)
			t.prog("download", 0, txt, 0)
		}
	}
	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				return werr
			}
			got += int64(n)
			report(false)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			if t.ctx.Err() != nil {
				return errStopped
			}
			return rerr
		}
		if t.ctx.Err() != nil {
			_ = f.Close()
			return errStopped
		}
	}
	if got > 0 || total > 0 {
		report(true)
	}
	return f.Close()
}

// download 按候选地址逐个尝试，SHA256 通过后才落盘（与原版 rt_download 对应）。
func (t *task) download(urls []string, out, sha, what string) error {
	if len(urls) == 0 {
		return t.die("没有可用的下载地址：%s", what)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return t.die("创建下载目录失败：%v", err)
	}
	t.logf("下载 %s", what)
	part := out + ".part"
	for _, u := range urls {
		if t.ctx.Err() != nil {
			_ = os.Remove(part)
			return errStopped
		}
		t.logf("      源 %s", u)
		t.prog("download", 0, "连接源："+schemeHost(u), 0)
		t0 := time.Now()
		if err := t.fetchOne(u, part, what); err != nil {
			_ = os.Remove(part)
			if t.ctx.Err() != nil || errors.Is(err, errStopped) {
				return errStopped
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
		}
		if err := os.Rename(part, out); err != nil {
			_ = os.Remove(part)
			return t.die("保存下载文件失败：%v", err)
		}
		sizeMB := 0.0
		if st, err := os.Stat(out); err == nil {
			sizeMB = float64(st.Size()) / mb
		}
		sp := ""
		if el := time.Since(t0).Seconds(); el > 0 {
			sp = fmt.Sprintf(" (%.1f MB/s)", sizeMB/el)
		}
		t.logf("已下载 %.0f MB%s", sizeMB, sp)
		if sha != "" {
			t.logf("SHA256 校验通过")
		}
		return nil
	}
	_ = os.Remove(part)
	if sha == "" {
		t.warnf("该组件未提供校验值")
	}
	return t.die("全部下载源均失败：%s", strings.Join(urls, " "))
}
