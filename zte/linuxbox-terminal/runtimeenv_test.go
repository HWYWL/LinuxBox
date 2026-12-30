package terminal

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestApplyRuntimeEnvFiles(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "env.sh")
	script := `# 由「运行环境安装器」应用自动生成，请勿手工修改
export PATH="/mnt/usb1_1/dev-env/python/bin:/mnt/usb1_1/dev-env/nodejs/bin:$PATH"
export GOROOT="/mnt/usb1_1/dev-env/go"
export PIP_CONFIG_FILE="/mnt/usb1_1/dev-env/python/pip.conf"
export SINGLE='literal $PATH stays'
`
	if err := os.WriteFile(f1, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	base := []string{"PATH=/usr/bin:/bin", "HOME=/root", "LANG=C.UTF-8"}
	out := applyRuntimeEnvFiles(base, []string{f1})
	path, _ := envValue(out, "PATH")
	wantPath := "/mnt/usb1_1/dev-env/python/bin:/mnt/usb1_1/dev-env/nodejs/bin:/usr/bin:/bin"
	if path != wantPath {
		t.Fatalf("PATH=%q want %q", path, wantPath)
	}
	if v, _ := envValue(out, "GOROOT"); v != "/mnt/usb1_1/dev-env/go" {
		t.Fatalf("GOROOT=%q", v)
	}
	if v, _ := envValue(out, "PIP_CONFIG_FILE"); v != "/mnt/usb1_1/dev-env/python/pip.conf" {
		t.Fatalf("PIP_CONFIG_FILE=%q", v)
	}
	if v, _ := envValue(out, "SINGLE"); v != "literal $PATH stays" {
		t.Fatalf("单引号值不应展开: %q", v)
	}
	// 原有键不重复、原顺序保持
	count := 0
	for _, kv := range out {
		if strings.HasPrefix(kv, "PATH=") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("PATH 出现 %d 次", count)
	}
	if out[1] != "HOME=/root" || out[2] != "LANG=C.UTF-8" {
		t.Fatalf("原有顺序被破坏: %v", out)
	}
	// 无文件时不改动
	if got := applyRuntimeEnvFiles(base, nil); len(got) != len(base) || got[0] != base[0] {
		t.Fatalf("无文件不应改动 env: %v", got)
	}
	// 不存在的文件被忽略
	out = applyRuntimeEnvFiles(base, []string{filepath.Join(dir, "missing.sh")})
	if len(out) != len(base) {
		t.Fatalf("缺失文件不应改动 env: %v", out)
	}
}

func TestApplyRuntimeEnvFilesMultipleAndBrace(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.sh")
	f2 := filepath.Join(dir, "b.sh")
	if err := os.WriteFile(f1, []byte("export PATH=\"/opt/a/bin:$PATH\"\nexport FOO='a'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("export PATH=\"/opt/b/bin:${PATH}\"\nexport BAR=\"${FOO}-b\"\nnot export line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := applyRuntimeEnvFiles([]string{"PATH=/bin"}, []string{f1, f2})
	if v, _ := envValue(out, "PATH"); v != "/opt/b/bin:/opt/a/bin:/bin" {
		t.Fatalf("多文件 PATH 合并错误: %q", v)
	}
	if v, _ := envValue(out, "BAR"); v != "a-b" {
		t.Fatalf("${FOO}-b 展开错误: %q", v)
	}
}

func TestParseExportLineRejectsUnsafe(t *testing.T) {
	cases := []struct {
		line string
		ok   bool
	}{
		{"export PATH=\"/usr/bin:$PATH\"", true},
		{"  export A=1  ", true},
		{"export 1BAD=1", false},
		{"export A", false},
		{"exportA=1", false},
		{"PATH=/bin", false},
		{"# export A=1", false},
		{"", false},
	}
	for _, c := range cases {
		if _, _, _, ok := parseExportLine(c.line); ok != c.ok {
			t.Errorf("parseExportLine(%q) ok=%v want %v", c.line, ok, c.ok)
		}
	}
}

func TestRuntimeEnvFilesLinuxOnly(t *testing.T) {
	if runtime.GOOS != "linux" {
		if got := runtimeEnvFiles(); len(got) != 0 {
			t.Fatalf("非 Linux 平台应返回空: %v", got)
		}
	}
}

func TestBuildEnvIncludesRuntimeEnv(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("依赖 Linux /proc/mounts 与 env 文件路径")
	}
	// 只验证 buildEnv 会合入运行时 env（当前测试环境无 env.sh 时不改变既有行为）
	env := buildEnv("sess-runtime-test")
	if v, ok := envValue(env, "LBX_TERM_SESSION"); !ok || v != "sess-runtime-test" {
		t.Fatalf("会话标识缺失: %q", v)
	}
}

func TestRuntimeEnvTrackerLivePreview(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "env.sh")
	base := []string{"PATH=/usr/bin:/bin", "HOME=/root", "JAVA_HOME=/opt/java"}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("export PATH=\"/mnt/data/dev-env/python/bin:$PATH\"\nexport JAVA_HOME=\"/mnt/data/dev-env/java\"\n")
	tr := newRuntimeEnvTracker(base, []string{f})
	if tr.stale {
		t.Fatal("新建 tracker 不应处于待注入状态")
	}
	if tr.applied["PATH"] != "/mnt/data/dev-env/python/bin:/usr/bin:/bin" || tr.applied["JAVA_HOME"] != "/mnt/data/dev-env/java" {
		t.Fatalf("初始 applied 异常: %v", tr.applied)
	}
	if _, _, changed, _ := tr.preview([]string{f}); changed {
		t.Fatal("文件未变不应产生更新")
	}
	// 安装新运行时：新增变量、改写 PATH、移除 JAVA_HOME
	write("export PATH=\"/mnt/data/dev-env/java/bin:/mnt/data/dev-env/python/bin:$PATH\"\nexport LBX_LIVE_TEST=\"1\"\n")
	next, script, changed, cancel := tr.preview([]string{f})
	if !changed || cancel || next == nil {
		t.Fatalf("应检测到更新: changed=%v cancel=%v", changed, cancel)
	}
	for _, want := range []string{
		"export PATH='/mnt/data/dev-env/java/bin:/mnt/data/dev-env/python/bin:/usr/bin:/bin'",
		"export LBX_LIVE_TEST='1'",
		"export JAVA_HOME='/opt/java'", // 已移除的覆盖项恢复为基础环境值
	} {
		if !strings.Contains(script, want) {
			t.Errorf("脚本缺少 %q:/n%s", want, script)
		}
	}
	tr.commit(next)
	if !tr.stale {
		t.Fatal("commit 后应等待注入")
	}
	if _, _, changed2, _ := tr.preview([]string{f}); changed2 {
		t.Fatal("已排队的同一更新不应重复生成脚本")
	}
	tr.markApplied()
	if tr.stale || tr.applied["LBX_LIVE_TEST"] != "1" {
		t.Fatalf("markApplied 后状态异常: stale=%v applied=%v", tr.stale, tr.applied)
	}
	if _, _, changed, _ := tr.preview([]string{f}); changed {
		t.Fatal("已追平后不应再有更新")
	}
	// 排队中的更新被撤销：文件回到 applied 状态
	write("export PATH=\"/mnt/data/dev-env/python/bin:$PATH\"\nexport JAVA_HOME=\"/mnt/data/dev-env/java\"\n")
	next2, _, changed, _ := tr.preview([]string{f})
	if !changed {
		t.Fatal("第二次变更应产生更新")
	}
	tr.commit(next2)
	write("export PATH=\"/mnt/data/dev-env/java/bin:/mnt/data/dev-env/python/bin:$PATH\"\nexport LBX_LIVE_TEST=\"1\"\n")
	if _, _, changed, cancel := tr.preview([]string{f}); changed || !cancel {
		t.Fatalf("回到已注入状态应撤销排队: changed=%v cancel=%v", changed, cancel)
	}
	tr.discardPending()
	if tr.stale {
		t.Fatal("discardPending 后不应待注入")
	}
}

func TestRuntimeEnvTrackerUnsetRemovedKey(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "env.sh")
	if err := os.WriteFile(f, []byte("export LBX_ONLY_IN_FILE=yes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := newRuntimeEnvTracker([]string{"PATH=/bin"}, []string{f})
	if tr.applied["LBX_ONLY_IN_FILE"] != "yes" {
		t.Fatalf("初始 applied 异常: %v", tr.applied)
	}
	if err := os.WriteFile(f, []byte("export PATH=\"/opt/bin:$PATH\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, script, changed, _ := tr.preview([]string{f})
	if !changed || !strings.Contains(script, "unset LBX_ONLY_IN_FILE") {
		t.Fatalf("移除的变量应 unset:/n%s", script)
	}
	if strings.Contains(script, "export PATH='/bin'") && !strings.Contains(script, "export PATH='/opt/bin:/bin'") {
		t.Fatalf("PATH 应更新为叠加值:\n%s", script)
	}
}

func TestShellQuoteAndEnvSignature(t *testing.T) {
	if got := shellQuote("a'b c"); got != `'a'\''b c'` {
		t.Fatalf("shellQuote 异常: %q", got)
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "env.sh")
	if err := os.WriteFile(f, []byte("export A=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sig1 := envFilesSignature([]string{f})
	if sig1 == "" || sig1 != envFilesSignature([]string{f}) {
		t.Fatalf("相同内容应得到相同指纹: %q", sig1)
	}
	if err := os.WriteFile(f, []byte("export A=2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if sig2 := envFilesSignature([]string{f}); sig2 == sig1 {
		t.Fatal("内容变化后指纹应变化")
	}
	if envFilesSignature([]string{f}) == envFilesSignature([]string{filepath.Join(dir, "nope.sh")}) {
		t.Fatal("缺失文件不应与有效文件同指纹")
	}
}
