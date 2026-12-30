//go:build linux

package terminal

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// systemProfileFile 是运行环境模块在可写系统上的标准 profile 位置。
	systemProfileFile = "/etc/profile.d/runtime-installer.sh"
	// runtimeEnvRegistry 由运行环境模块写入，记录当前生效的环境文件路径（每行一个）。
	runtimeEnvRegistry = "/tmp/linuxbox-runtime.env"
	// runtimeEnvSyncDir 存放终端「环境热更新」的每会话脚本（/tmp 为内存文件系统，重启即清）。
	runtimeEnvSyncDir = "/tmp/linuxbox-terminal"
)

// runtimeEnvFiles 返回终端会话启动时需要加载的运行环境脚本，按加载顺序：
//  1. /etc/profile.d/runtime-installer.sh（系统可写时）；
//  2. 运行环境模块登记的环境文件（含自定义安装目录）；
//  3. 各已挂载数据盘默认安装目录 <挂载点>/dev-env/env.sh（只读根文件系统上的回退位置）；
//  4. /mnt/*/dev-env/env.sh 兜底扫描。
func runtimeEnvFiles() []string {
	seen := map[string]bool{}
	out := make([]string, 0, 4)
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] || !strings.HasPrefix(p, "/") {
			return
		}
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	add(systemProfileFile)
	if raw, err := os.ReadFile(runtimeEnvRegistry); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			add(line)
		}
	}
	if raw, err := os.ReadFile("/proc/mounts"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 3 {
				continue
			}
			mnt := unescapeMountPath(fields[1])
			if !strings.HasPrefix(mnt, "/") {
				continue
			}
			switch mnt {
			case "/proc", "/sys", "/dev", "/tmp", "/usr", "/etc", "/var", "/rom", "/overlay":
				continue
			}
			// 运行环境默认把组件装到 <挂载点>/dev-env，只加载这一约定位置，避免遍历任意目录。
			add(filepath.Join(mnt, "dev-env", "env.sh"))
		}
	}
	if matches, err := filepath.Glob("/mnt/*/dev-env/env.sh"); err == nil {
		for _, p := range matches {
			add(p)
		}
	}
	return out
}

func unescapeMountPath(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

// runtimeEnvHookSupported 表示当前平台支持已打开会话的运行环境热更新（依赖 Linux PTY 与 /tmp）。
func runtimeEnvHookSupported() bool { return true }

// prepareRuntimeEnvSyncDir 创建热更新脚本目录。
func prepareRuntimeEnvSyncDir() error {
	if err := os.MkdirAll(runtimeEnvSyncDir, 0o755); err != nil {
		return fmt.Errorf("创建 %s 失败: %w", runtimeEnvSyncDir, err)
	}
	return nil
}

// runtimeEnvFilePath 返回会话热更新脚本路径。
func runtimeEnvFilePath(id string) string {
	return filepath.Join(runtimeEnvSyncDir, "sess-"+id+".env")
}

// writeRuntimeEnvUpdateFile 原子写入会话热更新脚本（临时文件 + 重命名）。
func writeRuntimeEnvUpdateFile(id, script string) error {
	if err := prepareRuntimeEnvSyncDir(); err != nil {
		return err
	}
	final := runtimeEnvFilePath(id)
	tmp := final + ".tmp"
	if err := os.WriteFile(tmp, []byte(script), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// cleanupRuntimeEnvSync 会话结束时清理其热更新脚本。
func cleanupRuntimeEnvSync(id string) {
	_ = os.Remove(runtimeEnvFilePath(id))
}
