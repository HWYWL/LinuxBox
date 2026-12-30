package terminal

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"sort"
	"strings"
)

// 终端会话自动加载「运行环境」模块写入的环境文件（如 <安装目录>/env.sh）：
// 在只读根文件系统（原厂 glibc 固件）上 /etc/profile.d 与 /usr/bin 不可写，
// 运行环境只能把 PATH 等写进安装目录下的 env.sh。
//
// 除了会话启动时合入子进程环境外，本文件还实现了「运行中会话的环境热更新」所需的纯逻辑：
// Manager.RunEnvSync 轮询环境文件变化，把新的覆盖项脚本写到 /tmp，并在 Shell 空闲于提示符时
// 自动向 PTY 注入一条 ` . '<脚本>' ` 命令，使已打开的终端无需退出重登即可使用新装的运行时。

// runtimeEnvFilesHook 可被测试替换的环境文件发现函数。
var runtimeEnvFilesHook = runtimeEnvFiles

// envPair 是一个有序的环境覆盖项。
type envPair struct {
	name, val string
}

// parseRuntimeEnvFiles 解析 files 中的 `export KEY=value` 语句，返回按首次出现顺序排列的最终覆盖项。
// 仅做静态解析（不执行脚本）；支持双引号/单引号/裸值以及 $VAR、${VAR} 展开。
// 变量展开以上一层环境（base 与之前解析出的项）为底。
func parseRuntimeEnvFiles(base map[string]string, files []string) []envPair {
	vals := make(map[string]string, len(base)+8)
	for k, v := range base {
		vals[k] = v
	}
	index := make(map[string]int, 8)
	out := make([]envPair, 0, 8)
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
			if i, exists := index[name]; exists {
				out[i].val = val
			} else {
				index[name] = len(out)
				out = append(out, envPair{name: name, val: val})
			}
			vals[name] = val
		}
	}
	return out
}

// envSliceToMap 将 []string 形式的环境切片转为 map（忽略不含 '=' 的异常项）。
func envSliceToMap(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, kv := range env {
		i := strings.IndexByte(kv, '=')
		if i <= 0 {
			continue
		}
		out[kv[:i]] = kv[i+1:]
	}
	return out
}

// applyRuntimeEnvFiles 解析 files 中的 `export KEY=value` 语句并合并进 env。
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
	pairs := parseRuntimeEnvFiles(vals, files)
	if len(pairs) == 0 {
		return env
	}
	for _, p := range pairs {
		if _, exists := vals[p.name]; !exists {
			order = append(order, p.name)
		}
		vals[p.name] = p.val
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

// runtimeEnvTracker 跟踪单个会话的运行环境覆盖项：
//
//	base    —— 会话创建时的基础环境（不含运行环境文件）
//	applied —— 已实际写入 Shell 的覆盖项
//	pending —— 已写好脚本、等待 Shell 回到提示符时注入的覆盖项
//
// 覆盖项脚本始终是「当前完整状态」（全部覆盖项 + 已移除项的恢复/删除），可重复 source。
type runtimeEnvTracker struct {
	base    map[string]string
	applied map[string]string
	pending map[string]string
	stale   bool
}

func newRuntimeEnvTracker(base []string, files []string) *runtimeEnvTracker {
	bm := envSliceToMap(base)
	t := &runtimeEnvTracker{base: bm, applied: map[string]string{}}
	pairs := parseRuntimeEnvFiles(bm, files)
	if len(pairs) > 0 {
		m := make(map[string]string, len(pairs))
		for _, p := range pairs {
			m[p.name] = p.val
		}
		t.applied = m
	}
	return t
}

// preview 计算相对最新环境文件所需的更新，不修改状态。
// cancel=true 表示之前排队但尚未注入的更新已不再需要（最新覆盖项回到了已注入状态）。
func (t *runtimeEnvTracker) preview(files []string) (next map[string]string, script string, changed, cancel bool) {
	pairs := parseRuntimeEnvFiles(t.base, files)
	next = make(map[string]string, len(pairs))
	for _, p := range pairs {
		next[p.name] = p.val
	}
	if t.stale {
		if envMapsEqual(next, t.pending) {
			return nil, "", false, false
		}
		if envMapsEqual(next, t.applied) {
			return nil, "", false, true
		}
	} else if envMapsEqual(next, t.applied) {
		return nil, "", false, false
	}
	return next, renderRuntimeEnvUpdate(t.base, t.applied, pairs), true, false
}

// commit 在脚本成功写入后登记待注入状态。
func (t *runtimeEnvTracker) commit(next map[string]string) {
	t.pending = next
	t.stale = true
}

// discardPending 放弃尚未注入的更新。
func (t *runtimeEnvTracker) discardPending() {
	t.pending = nil
	t.stale = false
}

// markApplied 在脚本已注入 Shell 后调用（幂等）。
func (t *runtimeEnvTracker) markApplied() {
	if !t.stale {
		return
	}
	t.applied = t.pending
	t.pending = nil
	t.stale = false
}

func envMapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

// shellQuote 返回 POSIX Shell 单引号字面量。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// renderRuntimeEnvUpdate 生成让 Shell 从 applied 追平到 pairs 的脚本：
// 每项覆盖变量输出 export；之前覆盖过但现已移除的变量恢复为基础值，基础环境中没有的则 unset。
func renderRuntimeEnvUpdate(base, applied map[string]string, pairs []envPair) string {
	var b strings.Builder
	b.WriteString("# LinuxBox 终端：运行环境自动同步（由运行环境安装器触发，请勿手工修改）\n")
	inNext := make(map[string]bool, len(pairs))
	for _, p := range pairs {
		b.WriteString("export " + p.name + "=" + shellQuote(p.val) + "\n")
		inNext[p.name] = true
	}
	removed := make([]string, 0)
	for k := range applied {
		if !inNext[k] {
			removed = append(removed, k)
		}
	}
	sort.Strings(removed)
	for _, k := range removed {
		if v, ok := base[k]; ok {
			b.WriteString("export " + k + "=" + shellQuote(v) + "\n")
		} else {
			b.WriteString("unset " + k + "\n")
		}
	}
	return b.String()
}

// envFilesSignature 计算环境文件集合（路径 + 内容）的指纹，用于发现安装/卸载带来的变化。
func envFilesSignature(files []string) string {
	h := sha256.New()
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		h.Write([]byte(f))
		h.Write([]byte{0})
		h.Write(raw)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
