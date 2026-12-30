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
