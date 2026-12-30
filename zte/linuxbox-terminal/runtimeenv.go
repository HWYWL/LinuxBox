package terminal

import (
	"os"
	"strings"
)

// 终端会话自动加载「运行环境」模块写入的环境文件（如 <安装目录>/env.sh）：
// 在只读根文件系统（原厂 glibc 固件）上 /etc/profile.d 与 /usr/bin 不可写，
// 运行环境只能把 PATH 等写进安装目录下的 env.sh；这里在创建 PTY 时把其中
// export 的变量合并进子进程环境，使用户打开终端即可直接调用 python3 / node 等命令。

// applyRuntimeEnvFiles 解析 files 中的 `export KEY=value` 语句并合并进 env。
// 仅做静态解析（不执行脚本）；支持双引号/单引号/裸值以及 $VAR、${VAR} 展开。
func applyRuntimeEnvFiles(env []string, files []string) []string {
	if len(files) == 0 {
		return env
	}
	vals := make(map[string]string, len(env)+8)
	order := make([]string, 0, len(env)+8)
	for _, kv := range env {
		i := strings.IndexByte(kv, '=')
		if i <= 0 {
			continue
		}
		k := kv[:i]
		if _, ok := vals[k]; !ok {
			order = append(order, k)
		}
		vals[k] = kv[i+1:]
	}
	changed := false
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			name, val, expand, ok := parseExportLine(line)
			if !ok {
				continue
			}
			if expand {
				val = expandShellVars(val, vals)
			}
			if _, exists := vals[name]; !exists {
				order = append(order, name)
			}
			vals[name] = val
			changed = true
		}
	}
	if !changed {
		return env
	}
	out := make([]string, 0, len(order))
	for _, k := range order {
		out = append(out, k+"="+vals[k])
	}
	return out
}

func validEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (i > 0 && c >= '0' && c <= '9') {
			continue
		}
		return false
	}
	return true
}

// parseExportLine 解析一行 `export KEY=...`；expand 表示值中是否允许变量展开（单引号不展开）。
func parseExportLine(line string) (name, val string, expand, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") || !strings.HasPrefix(line, "export") {
		return "", "", false, false
	}
	rest := line[len("export"):]
	if rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
		return "", "", false, false
	}
	rest = strings.TrimSpace(rest)
	eq := strings.IndexByte(rest, '=')
	if eq <= 0 {
		return "", "", false, false
	}
	name = strings.TrimSpace(rest[:eq])
	if !validEnvName(name) {
		return "", "", false, false
	}
	v := strings.TrimSpace(rest[eq+1:])
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return name, v[1 : len(v)-1], false, true
	}
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
		v = strings.ReplaceAll(v, `\"`, `"`)
		v = strings.ReplaceAll(v, `\\`, `\`)
		return name, v, true, true
	}
	return name, v, true, true
}

// expandShellVars 展开 $VAR 与 ${VAR}；未定义变量按空串处理，反斜杠转义保留下一字符。
func expandShellVars(s string, vals map[string]string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			i++
			b.WriteByte(s[i])
			continue
		}
		if c != '$' {
			b.WriteByte(c)
			continue
		}
		if i+1 < len(s) && s[i+1] == '{' {
			end := strings.IndexByte(s[i+2:], '}')
			if end >= 0 {
				expr := s[i+2 : i+2+end]
				if validEnvName(expr) {
					b.WriteString(vals[expr])
					i = i + 2 + end
					continue
				}
			}
			b.WriteByte(c)
			continue
		}
		j := i + 1
		for j < len(s) && (s[j] == '_' || (s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= 'a' && s[j] <= 'z') || (s[j] >= '0' && s[j] <= '9')) {
			j++
		}
		if j == i+1 {
			b.WriteByte(c)
			continue
		}
		if name := s[i+1 : j]; validEnvName(name) {
			b.WriteString(vals[name])
		}
		i = j - 1
	}
	return b.String()
}

// envValue 从 env 切片中取指定键的值（用于测试与诊断）。
func envValue(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return kv[len(prefix):], true
		}
	}
	return "", false
}
