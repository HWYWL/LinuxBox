//go:build linux

package terminal

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	// systemProfileFile 是运行环境模块在可写系统上的标准 profile 位置。
	systemProfileFile = "/etc/profile.d/runtime-installer.sh"
	// runtimeEnvRegistry 由运行环境模块写入，记录当前生效的环境文件路径（每行一个）。
	runtimeEnvRegistry = "/tmp/linuxbox-runtime.env"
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
