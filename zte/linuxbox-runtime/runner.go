package runtimeenv

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

func (t *task) cmdContext() context.Context {
	if t.ctx != nil {
		return t.ctx
	}
	return context.Background()
}

// runCmd 执行外部命令并合并捕获输出；任务被取消时杀掉整个进程组。
func (t *task) runCmd(env []string, dir, name string, args ...string) (string, error) {
	ctx := t.cmdContext()
	if ctx.Err() != nil {
		return "", errStopped
	}
	cmd := exec.Command(name, args...)
	prepareProc(cmd)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if ctx.Err() != nil {
			return buf.String(), errStopped
		}
		return buf.String(), err
	case <-ctx.Done():
		killProc(cmd)
		<-done
		return buf.String(), errStopped
	}
}

// headOK 探测 URL 是否可访问（用于判断自定义镜像是否带完整 rustup 分发树）。
func (t *task) headOK(rawURL string) bool {
	ctx, cancel := context.WithTimeout(t.cmdContext(), 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "LinuxBox-Runtime/"+buildVersion)
	resp, err := t.eng.client.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 400
}

// fetchSmall 读取小文件（如 rustup-init.sha256），带 15 秒超时。
func (t *task) fetchSmall(rawURL, out string) error {
	ctx, cancel := context.WithTimeout(t.cmdContext(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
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
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return err
	}
	return nil
}

// ---------- 系统包管理（OpenWrt 25.x 起用 apk，24.10 及更早用 opkg） ----------

func pkgMgrName() string {
	if fi, err := os.Stat("/etc/apk/arch"); err == nil && fi.Size() > 0 {
		return "apk"
	}
	return "opkg"
}

func (t *task) pkgInstalled(name string) bool {
	if pkgMgrName() == "apk" {
		_, err := t.runCmd(nil, "", "apk", "info", "-e", name)
		return err == nil
	}
	out, err := t.runCmd(nil, "", "opkg", "status", name)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "Status:") {
			f := strings.Fields(line)
			if len(f) > 0 && f[len(f)-1] == "installed" {
				return true
			}
		}
	}
	return false
}

func (t *task) pkgInstall(names ...string) bool {
	if pkgMgrName() == "apk" {
		args := append([]string{"add", "--allow-untrusted"}, names...)
		_, err := t.runCmd(nil, "", "apk", args...)
		return err == nil
	}
	args := append([]string{"install"}, names...)
	_, err := t.runCmd(nil, "", "opkg", args...)
	return err == nil
}

func (t *task) pkgRemove(names ...string) bool {
	if pkgMgrName() == "apk" {
		args := append([]string{"del"}, names...)
		_, err := t.runCmd(nil, "", "apk", args...)
		return err == nil
	}
	args := append([]string{"remove", "--force-depends"}, names...)
	_, err := t.runCmd(nil, "", "opkg", args...)
	return err == nil
}

func (t *task) pkgUpdate() {
	if pkgMgrName() == "apk" {
		_, _ = t.runCmd(nil, "", "apk", "update")
		return
	}
	_, _ = t.runCmd(nil, "", "opkg", "update")
}

// pkgEnsure 已装跳过；首次失败时刷新软件包索引再试一次（同原版 rt_pkg_ensure）。
func (t *task) pkgEnsure(names ...string) bool {
	for _, p := range names {
		if t.pkgInstalled(p) {
			continue
		}
		if t.pkgInstall(p) {
			continue
		}
		if t.cmdContext().Err() != nil {
			return false
		}
		t.logf("刷新软件包索引后重试安装 %s", p)
		t.pkgUpdate()
		if t.pkgInstalled(p) {
			continue
		}
		if !t.pkgInstall(p) {
			return false
		}
	}
	return true
}
