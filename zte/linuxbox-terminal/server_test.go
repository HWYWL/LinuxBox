package terminal

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// ---------- 测试辅助 ----------

func testConfig() Config {
	return Config{
		Enabled:      true,
		MaxSessions:  3,
		FontSize:     14,
		Scrollback:   2000,
		IdleTimeoutS: 0,
		PluginVer:    "0.1.0",
	}
}

func newTestServer(t *testing.T, cfg Config) (*Server, *Manager) {
	t.Helper()
	mgr := NewManager(cfg)
	return NewServer(cfg, mgr), mgr
}

// clientFrame 构造带掩码的客户端帧。
func clientFrame(fin bool, op byte, payload []byte) []byte {
	b0 := op
	if fin {
		b0 |= 0x80
	}
	out := []byte{b0}
	n := len(payload)
	switch {
	case n < 126:
		out = append(out, 0x80|byte(n))
	case n <= 0xffff:
		out = append(out, 0x80|126, byte(n>>8), byte(n))
	default:
		out = append(out, 0x80|127)
		var l [8]byte
		binary.BigEndian.PutUint64(l[:], uint64(n))
		out = append(out, l[:]...)
	}
	mask := [4]byte{0x12, 0x34, 0x56, 0x78}
	out = append(out, mask[:]...)
	for i, c := range payload {
		out = append(out, c^mask[i&3])
	}
	return out
}

// readServerFrame 读取服务端发出的单帧（服务端帧不掩码）。
func readServerFrame(t *testing.T, r *bufio.Reader) (fin bool, op byte, payload []byte, err error) {
	t.Helper()
	var hdr [2]byte
	if _, err = io.ReadFull(r, hdr[:]); err != nil {
		return false, 0, nil, err
	}
	fin = hdr[0]&0x80 != 0
	op = hdr[0] & 0x0f
	if hdr[1]&0x80 != 0 {
		return false, 0, nil, errors.New("服务端发出的帧不应带掩码位")
	}
	ln := int64(hdr[1] & 0x7f)
	switch ln {
	case 126:
		var b [2]byte
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return false, 0, nil, err
		}
		ln = int64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return false, 0, nil, err
		}
		ln = int64(binary.BigEndian.Uint64(b[:]))
	}
	payload = make([]byte, ln)
	_, err = io.ReadFull(r, payload)
	return fin, op, payload, err
}

func newPipeWS(maxMsg int64) (*wsConn, net.Conn, *bufio.Reader, func()) {
	srv, cli := net.Pipe()
	_ = srv.SetDeadline(time.Now().Add(5 * time.Second))
	_ = cli.SetDeadline(time.Now().Add(5 * time.Second))
	ws := &wsConn{conn: srv, br: bufio.NewReader(srv), maxMsg: maxMsg, closed: make(chan struct{})}
	cleanup := func() {
		_ = cli.Close()
		_ = srv.Close()
	}
	return ws, cli, bufio.NewReader(cli), cleanup
}

// ---------- WebSocket 协议 ----------

func TestWSAcceptKeyRFC6455(t *testing.T) {
	got := wsAcceptKey("dGhlIHNhbXBsZSBub25jZQ==")
	if got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("Sec-WebSocket-Accept 计算错误: %q", got)
	}
}

func TestWSServerWriteAndRead(t *testing.T) {
	ws, cli, cr, cleanup := newPipeWS(wsMaxMessage)
	defer cleanup()

	// 1) 文本帧
	go func() { _ = ws.WriteText("hello 终端") }()
	fin, op, p, err := readServerFrame(t, cr)
	if err != nil || !fin || op != wsOpText || string(p) != "hello 终端" {
		t.Fatalf("文本帧异常: fin=%v op=%d payload=%q err=%v", fin, op, p, err)
	}

	// 2) 二进制帧（终端输出）
	go func() { _ = ws.WriteBinary([]byte{0x1b, '[', 'A', 0x00}) }()
	fin, op, p, err = readServerFrame(t, cr)
	if err != nil || !fin || op != wsOpBinary || !bytes.Equal(p, []byte{0x1b, '[', 'A', 0x00}) {
		t.Fatalf("二进制帧异常: fin=%v op=%d payload=%v err=%v", fin, op, p, err)
	}

	// 3) JSON 文本帧
	go func() {
		_ = ws.WriteJSON(map[string]any{"type": "session", "id": "abcd1234", "cols": 100, "rows": 30})
	}()
	_, op, p, err = readServerFrame(t, cr)
	if err != nil || op != wsOpText {
		t.Fatalf("JSON 帧异常: op=%d err=%v", op, err)
	}
	var m map[string]any
	if json.Unmarshal(p, &m) != nil || m["type"] != "session" || m["id"] != "abcd1234" {
		t.Fatalf("JSON 内容异常: %s", p)
	}

	// 4) 客户端二进制帧 → 服务端 ReadMessage
	go func() { _, _ = cli.Write(clientFrame(true, wsOpBinary, []byte("ls -la\n"))) }()
	op, p, err = ws.ReadMessage()
	if err != nil || op != wsOpBinary || string(p) != "ls -la\n" {
		t.Fatalf("读取客户端二进制帧异常: op=%d payload=%q err=%v", op, p, err)
	}

	// 5) 分片文本帧（text + continuation）→ 合并
	go func() {
		var b []byte
		b = append(b, clientFrame(false, wsOpText, []byte("he"))...)
		b = append(b, clientFrame(false, wsOpContinuation, []byte("llo "))...)
		b = append(b, clientFrame(true, wsOpContinuation, []byte("世界"))...)
		_, _ = cli.Write(b)
	}()
	op, p, err = ws.ReadMessage()
	if err != nil || op != wsOpText || string(p) != "hello 世界" {
		t.Fatalf("分片重组异常: op=%d payload=%q err=%v", op, p, err)
	}

	// 6) 长载荷（126 扩展长度，> 125 字节）
	long := bytes.Repeat([]byte("x"), 300)
	go func() { _, _ = cli.Write(clientFrame(true, wsOpBinary, long)) }()
	op, p, err = ws.ReadMessage()
	if err != nil || op != wsOpBinary || !bytes.Equal(p, long) {
		t.Fatalf("126 扩展长度帧异常: op=%d len=%d err=%v", op, len(p), err)
	}
}

func TestWSPingPongAndClose(t *testing.T) {
	ws, cli, cr, cleanup := newPipeWS(wsMaxMessage)
	defer cleanup()

	// ping → 服务端回 pong，并继续等待后续数据消息
	type res struct {
		op  byte
		p   []byte
		err error
	}
	done := make(chan res, 1)
	go func() {
		op, p, err := ws.ReadMessage()
		done <- res{op, p, err}
	}()
	go func() { _, _ = cli.Write(clientFrame(true, wsOpPing, []byte("p1"))) }()
	fin, op, p, err := readServerFrame(t, cr)
	if err != nil || !fin || op != wsOpPong || string(p) != "p1" {
		t.Fatalf("pong 应答异常: fin=%v op=%d payload=%q err=%v", fin, op, p, err)
	}
	go func() { _, _ = cli.Write(clientFrame(true, wsOpText, []byte("after"))) }()
	got := <-done
	if got.err != nil || got.op != wsOpText || string(got.p) != "after" {
		t.Fatalf("ping 后的数据消息异常: %+v", got)
	}

	// 客户端 close 帧 → 服务端回 close 并返回 io.EOF
	closeDone := make(chan error, 1)
	go func() {
		_, _, e := ws.ReadMessage()
		closeDone <- e
	}()
	payload := []byte{0x03, 0xE8} // 1000
	go func() { _, _ = cli.Write(clientFrame(true, wsOpClose, payload)) }()
	_, op, p, err = readServerFrame(t, cr)
	if err != nil || op != wsOpClose {
		t.Fatalf("close 应答异常: op=%d payload=%v err=%v", op, p, err)
	}
	if !errors.Is(<-closeDone, io.EOF) {
		t.Fatalf("客户端关闭后 ReadMessage 应返回 io.EOF")
	}
}

func TestWSProtocolErrors(t *testing.T) {
	t.Run("unmasked", func(t *testing.T) {
		ws, cli, cr, cleanup := newPipeWS(wsMaxMessage)
		defer cleanup()
		errc := make(chan error, 1)
		go func() {
			_, _, e := ws.ReadMessage()
			errc <- e
		}()
		go func() { _, _ = cli.Write([]byte{0x81, 0x02, 'h', 'i'}) }() // 未掩码
		_, op, p, err := readServerFrame(t, cr)
		if err != nil || op != wsOpClose || len(p) < 2 || binary.BigEndian.Uint16(p[:2]) != 1002 {
			t.Fatalf("未掩码帧应回 close 1002: op=%d payload=%v err=%v", op, p, err)
		}
		if !errors.Is(<-errc, errWSProtocol) {
			t.Fatalf("应返回 errWSProtocol")
		}
	})

	t.Run("too_big", func(t *testing.T) {
		ws, cli, cr, cleanup := newPipeWS(16)
		defer cleanup()
		errc := make(chan error, 1)
		go func() {
			_, _, e := ws.ReadMessage()
			errc <- e
		}()
		go func() { _, _ = cli.Write(clientFrame(true, wsOpBinary, bytes.Repeat([]byte("a"), 20))) }()
		_, op, p, err := readServerFrame(t, cr)
		if err != nil || op != wsOpClose || len(p) < 2 || binary.BigEndian.Uint16(p[:2]) != 1009 {
			t.Fatalf("超限消息应回 close 1009: op=%d payload=%v err=%v", op, p, err)
		}
		if !errors.Is(<-errc, errWSMessageBig) {
			t.Fatalf("应返回 errWSMessageBig")
		}
	})

	t.Run("bad_rsv", func(t *testing.T) {
		ws, cli, cr, cleanup := newPipeWS(wsMaxMessage)
		defer cleanup()
		errc := make(chan error, 1)
		go func() {
			_, _, e := ws.ReadMessage()
			errc <- e
		}()
		// RSV1 置位且带掩码的最小帧
		frame := []byte{0xC1, 0x80, 0x00, 0x00, 0x00, 0x00}
		go func() { _, _ = cli.Write(frame) }()
		_, op, p, err := readServerFrame(t, cr)
		if err != nil || op != wsOpClose || len(p) < 2 || binary.BigEndian.Uint16(p[:2]) != 1002 {
			t.Fatalf("RSV 非零应回 close 1002: op=%d payload=%v err=%v", op, p, err)
		}
		if !errors.Is(<-errc, errWSProtocol) {
			t.Fatalf("RSV 非零应返回 errWSProtocol")
		}
	})
}

func TestWSCloseWithIdempotent(t *testing.T) {
	ws, _, cr, cleanup := newPipeWS(wsMaxMessage)
	defer cleanup()
	go func() {
		ws.CloseWith(4001, "idle")
		ws.CloseWith(4002, "again") // 二次调用应为空操作
	}()
	_, op, p, err := readServerFrame(t, cr)
	if err != nil || op != wsOpClose || len(p) < 2 || binary.BigEndian.Uint16(p[:2]) != 4001 || string(p[2:]) != "idle" {
		t.Fatalf("close 帧异常: op=%d payload=%v err=%v", op, p, err)
	}
	if !waitFor(time.Second, func() bool {
		select {
		case <-ws.closed:
			return true
		default:
			return false
		}
	}) {
		t.Fatalf("CloseWith 后 closed 通道应关闭")
	}
}

// ---------- 配置 ----------

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"RPKG_CONFIG_DIR", "RPKG_ADMIN_PORT", "LBX_LISTEN", "LBX_IDLE_TIMEOUT_S", "RPKG_VERSION", "RPKG_HOST_VERSION"} {
		t.Setenv(k, "")
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	clearConfigEnv(t)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.Listen != "127.0.0.1:19140" {
		t.Errorf("默认监听地址异常: %q", cfg.Listen)
	}
	if !cfg.Enabled || cfg.MaxSessions != 3 || cfg.FontSize != 14 || cfg.Scrollback != 2000 || cfg.IdleTimeoutS != 0 {
		t.Errorf("默认参数异常: %+v", cfg)
	}
	if cfg.PluginVer != buildVersion || cfg.DefaultShell != "" {
		t.Errorf("PluginVer/DefaultShell 异常: %+v", cfg)
	}
}

func TestLoadConfigMainJSONAndClamp(t *testing.T) {
	dir := t.TempDir()
	clearConfigEnv(t)
	t.Setenv("RPKG_CONFIG_DIR", dir)
	t.Setenv("RPKG_ADMIN_PORT", "23456")
	body := `{"enabled": false, "default_shell": "/nonexistent-shell-xyz", "max_sessions": 99, "idle_timeout_s": -5, "font_size": 3, "scrollback": 50000}`
	if err := os.WriteFile(filepath.Join(dir, "main.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.Listen != "127.0.0.1:23456" {
		t.Errorf("RPKG_ADMIN_PORT 未生效: %q", cfg.Listen)
	}
	if cfg.Enabled {
		t.Errorf("enabled=false 未生效")
	}
	if cfg.DefaultShell != "" {
		t.Errorf("不可执行的 default_shell 应被忽略: %q", cfg.DefaultShell)
	}
	if cfg.MaxSessions != 8 || cfg.FontSize != 12 || cfg.Scrollback != 10000 {
		t.Errorf("越界参数未夹紧: %+v", cfg)
	}
	if cfg.IdleTimeoutS != 0 {
		t.Errorf("负数 idle_timeout_s 应回退为 0: %d", cfg.IdleTimeoutS)
	}
}

func TestLoadConfigIdleAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	clearConfigEnv(t)
	t.Setenv("RPKG_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "main.json"), []byte(`{"idle_timeout_s": 2, "max_sessions": 5}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _ := loadConfig()
	if cfg.IdleTimeoutS != 5 {
		t.Errorf("低于下限的 idle_timeout_s 应夹紧为 5: %d", cfg.IdleTimeoutS)
	}
	if cfg.MaxSessions != 5 {
		t.Errorf("max_sessions 未生效: %d", cfg.MaxSessions)
	}
	// 环境变量覆盖 main.json
	t.Setenv("LBX_IDLE_TIMEOUT_S", "3600")
	t.Setenv("LBX_LISTEN", "127.0.0.2:29999")
	cfg, _ = loadConfig()
	if cfg.IdleTimeoutS != 3600 || cfg.Listen != "127.0.0.2:29999" {
		t.Errorf("环境变量覆盖失败: %+v", cfg)
	}
	t.Setenv("LBX_IDLE_TIMEOUT_S", "999999")
	cfg, _ = loadConfig()
	if cfg.IdleTimeoutS != maxIdleTimeoutS {
		t.Errorf("idle_timeout_s 上限未夹紧: %d", cfg.IdleTimeoutS)
	}
	// 损坏的 JSON 应忽略并使用默认值
	if err := os.WriteFile(filepath.Join(dir, "main.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig()
	if err != nil || cfg.MaxSessions != defaultMaxSessions || !cfg.Enabled {
		t.Errorf("损坏 JSON 应回退默认: %+v err=%v", cfg, err)
	}
}

func TestLoadConfigDefaultShellExecutable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("仅 Linux 上有 /bin/sh")
	}
	dir := t.TempDir()
	clearConfigEnv(t)
	t.Setenv("RPKG_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "main.json"), []byte(`{"default_shell": "/bin/sh"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _ := loadConfig()
	if cfg.DefaultShell != "/bin/sh" {
		t.Errorf("可执行的 default_shell 应保留: %q", cfg.DefaultShell)
	}
}

// ---------- Shell 选择与辅助函数 ----------

func TestMatchShell(t *testing.T) {
	shells := []string{"/bin/bash", "/bin/sh"}
	cases := []struct {
		req  string
		want string
		ok   bool
	}{
		{"sh", "/bin/sh", true},
		{"bash", "/bin/bash", true},
		{"/bin/bash", "/bin/bash", true},
		{" /bin/sh ", "/bin/sh", true},
		{"zsh", "", false},
		{"", "", false},
		{"/usr/bin/sh", "", false},
	}
	for _, c := range cases {
		got, ok := matchShell(c.req, shells)
		if got != c.want || ok != c.ok {
			t.Errorf("matchShell(%q) = (%q,%v)，期望 (%q,%v)", c.req, got, ok, c.want, c.ok)
		}
	}
}

func TestDefaultShellPath(t *testing.T) {
	shells := []string{"/bin/bash", "/bin/sh"}
	if got := defaultShellPath(Config{}, shells); got != "/bin/bash" {
		t.Errorf("默认应取候选表第一项: %q", got)
	}
	if got := defaultShellPath(Config{}, nil); got != "" {
		t.Errorf("无可用 Shell 时应返回空: %q", got)
	}
	// 不存在的配置路径应回退候选表首项
	if got := defaultShellPath(Config{DefaultShell: "/no/such/shell"}, shells); got != "/bin/bash" {
		t.Errorf("无效 default_shell 应回退: %q", got)
	}
}

func TestBuildEnv(t *testing.T) {
	t.Setenv("TERM", "dumb")
	t.Setenv("LANG", "")
	env := buildEnv("sess01")
	count := func(prefix string) (int, string) {
		n, val := 0, ""
		for _, kv := range env {
			if strings.HasPrefix(kv, prefix) {
				n++
				val = kv
			}
		}
		return n, val
	}
	if n, v := count("TERM="); n != 1 || v != "TERM=xterm-256color" {
		t.Errorf("TERM 应被覆盖且唯一: n=%d v=%q", n, v)
	}
	if n, v := count("COLORTERM="); n != 1 || v != "COLORTERM=truecolor" {
		t.Errorf("COLORTERM 异常: n=%d v=%q", n, v)
	}
	if n, v := count("LBX_TERM_SESSION="); n != 1 || v != "LBX_TERM_SESSION=sess01" {
		t.Errorf("LBX_TERM_SESSION 异常: n=%d v=%q", n, v)
	}
	if n, v := count("LBX_TERM_PLUGIN="); n != 1 || v != "LBX_TERM_PLUGIN="+pluginID {
		t.Errorf("LBX_TERM_PLUGIN 异常: n=%d v=%q", n, v)
	}
	if n, v := count("LANG="); n != 1 || v != "LANG=C.UTF-8" {
		t.Errorf("空 LANG 应补 C.UTF-8: n=%d v=%q", n, v)
	}
	t.Setenv("LANG", "zh_CN.UTF-8")
	env = buildEnv("sess02")
	n, v := 0, ""
	for _, kv := range env {
		if strings.HasPrefix(kv, "LANG=") {
			n++
			v = kv
		}
	}
	if n != 1 || v != "LANG=zh_CN.UTF-8" {
		t.Errorf("已有 LANG 应保留: n=%d v=%q", n, v)
	}
}

func TestHomeDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := homeDir(); got != home {
		t.Errorf("HOME 存在时应返回 HOME: %q", got)
	}
	t.Setenv("HOME", filepath.Join(home, "whatever"))
	got := homeDir()
	if got == "" || got == filepath.Join(home, "whatever") {
		t.Errorf("HOME 不存在时应回退到已存在目录: %q", got)
	}
	if fi, err := os.Stat(got); err != nil || !fi.IsDir() {
		t.Errorf("回退目录 %q 不可用: %v", got, err)
	}
}

func TestOriginAllowed(t *testing.T) {
	cases := []struct {
		origin string
		host   string
		want   bool
	}{
		{"", "127.0.0.1:19140", true},
		{"http://127.0.0.1:19140", "127.0.0.1:19140", true},
		{"HTTP://127.0.0.1:19140", "127.0.0.1:19140", true},
		{"https://router.local", "router.local", true},
		{"http://evil.example", "127.0.0.1:19140", false},
		{"http://127.0.0.1:19141", "127.0.0.1:19140", false},
		{"null", "127.0.0.1:19140", false},
		{"file:///etc/passwd", "127.0.0.1:19140", false},
		{"://bad", "127.0.0.1:19140", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "http://"+c.host+"/api/ws", nil)
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if got := originAllowed(r); got != c.want {
			t.Errorf("originAllowed(origin=%q, host=%q) = %v，期望 %v", c.origin, c.host, got, c.want)
		}
	}
}

func TestQuerySize(t *testing.T) {
	cases := []struct {
		query      string
		cols, rows int
	}{
		{"", defaultCols, defaultRows},
		{"?cols=120&rows=40", 120, 40},
		{"?cols=abc&rows=-1", defaultCols, defaultRows},
		{"?cols=1&rows=9999", minCols, maxRows},
		{"?cols=9999&rows=0", maxCols, defaultRows},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/api/ws"+c.query, nil)
		cols, rows := querySize(r)
		if cols != c.cols || rows != c.rows {
			t.Errorf("querySize(%q) = %d×%d，期望 %d×%d", c.query, cols, rows, c.cols, c.rows)
		}
	}
}

// ---------- HTTP 接口 ----------

func TestServerHealthMetaSessions(t *testing.T) {
	cfg := testConfig()
	srv, _ := newTestServer(t, cfg)
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != 200 {
		t.Fatalf("health 状态码 %d", rec.Code)
	}
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("health JSON 解析失败: %v", err)
	}
	if health["ok"] != true || health["id"] != pluginID || health["enabled"] != true || health["maxSessions"].(float64) != 3 {
		t.Errorf("health 字段异常: %v", health)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/meta", nil))
	if rec.Code != 200 {
		t.Fatalf("meta 状态码 %d", rec.Code)
	}
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("meta JSON 解析失败: %v", err)
	}
	if meta["version"] != buildVersion || meta["pty"] != ptySupported() || meta["maxSessions"].(float64) != 3 ||
		meta["fontSize"].(float64) != 14 || meta["scrollback"].(float64) != 2000 {
		t.Errorf("meta 字段异常: %v", meta)
	}
	if _, ok := meta["shells"].([]any); !ok {
		t.Errorf("meta.shells 应为数组: %v", meta["shells"])
	}
	if sessions, ok := meta["sessions"].([]any); !ok || len(sessions) != 0 {
		t.Errorf("meta.sessions 初始应为空数组: %v", meta["sessions"])
	}
	if _, ok := meta["root"].(bool); !ok {
		t.Errorf("meta.root 应为布尔值")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"count":0`) {
		t.Errorf("sessions 接口异常: %d %s", rec.Code, rec.Body.String())
	}

	// 删除不存在的会话 → 404 not_found
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/sessions/deadbeef", nil))
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "not_found") {
		t.Errorf("删除不存在会话应 404 not_found: %d %s", rec.Code, rec.Body.String())
	}
}

func TestServerStaticAssets(t *testing.T) {
	srv, _ := newTestServer(t, testConfig())
	h := srv.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	rec := get("/")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("首页异常: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	body := rec.Body.String()
	for _, needle := range []string{"LinuxBox 终端", "vendor/xterm.js", "vendor/addon-fit.js", "app.js", "tm-stage", "tm-keys", "/api/v1/rpkg-sdk/bridge.js"} {
		if !strings.Contains(body, needle) {
			t.Errorf("index.html 缺少 %q", needle)
		}
	}
	rec = get("/app.js")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") || !strings.Contains(rec.Body.String(), "new WebSocket") {
		t.Errorf("app.js 异常: %d len=%d", rec.Code, rec.Body.Len())
	}
	css := get("/style.css")
	if css.Code != 200 || !strings.Contains(css.Body.String(), "--tm-term-bg") {
		t.Errorf("style.css 异常: %d", css.Code)
	}
	xt := get("/vendor/xterm.js")
	if xt.Code != 200 || xt.Body.Len() < 200000 || !strings.Contains(xt.Body.String(), "Terminal") {
		t.Errorf("vendor/xterm.js 异常: %d len=%d", xt.Code, xt.Body.Len())
	}
	fit := get("/vendor/addon-fit.js")
	if fit.Code != 200 || !strings.Contains(fit.Body.String(), "FitAddon") {
		t.Errorf("vendor/addon-fit.js 异常: %d", fit.Code)
	}
	xcss := get("/vendor/xterm.css")
	if xcss.Code != 200 || !strings.Contains(xcss.Body.String(), ".xterm") {
		t.Errorf("vendor/xterm.css 异常: %d", xcss.Code)
	}
	// 未知接口返回 JSON 404；未知静态文件返回 404；路径穿越被清理
	rec = get("/api/nope")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "not_found") {
		t.Errorf("未知接口应 404 not_found: %d %s", rec.Code, rec.Body.String())
	}
	if rec = get("/nope.txt"); rec.Code != 404 {
		t.Errorf("未知静态文件应 404: %d", rec.Code)
	}
	if rec = get("/../config.go"); (rec.Code != 404 && rec.Code != 301 && rec.Code != 307 && rec.Code != 308) || strings.Contains(rec.Body.String(), "package main") {
		t.Errorf("路径穿越不应命中源文件: %d", rec.Code)
	}
}

func TestHandleWSRejections(t *testing.T) {
	t.Run("non_upgrade", func(t *testing.T) {
		if !ptySupported() {
			t.Skip("非 Linux 平台在 PTY 检查处返回 501，升级校验由 Linux E2E 覆盖")
		}
		srv, _ := newTestServer(t, testConfig())
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ws", nil))
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "bad_request") {
			t.Errorf("普通 GET 应 400 bad_request: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("disabled", func(t *testing.T) {
		cfg := testConfig()
		cfg.Enabled = false
		srv, _ := newTestServer(t, cfg)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ws", nil))
		if rec.Code != 503 || !strings.Contains(rec.Body.String(), "disabled") {
			t.Errorf("停用时应 503 disabled: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("bad_origin", func(t *testing.T) {
		srv, _ := newTestServer(t, testConfig())
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:19140/api/ws", nil)
		r.Header.Set("Origin", "http://evil.example")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, r)
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), "bad_origin") {
			t.Errorf("跨站来源应 403 bad_origin: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("bad_version_and_key", func(t *testing.T) {
		srv, _ := newTestServer(t, testConfig())
		if ptySupported() {
			// 版本错误 → 426
			r := httptest.NewRequest(http.MethodGet, "/api/ws", nil)
			r.Header.Set("Connection", "Upgrade")
			r.Header.Set("Upgrade", "websocket")
			r.Header.Set("Sec-WebSocket-Version", "8")
			r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, r)
			if rec.Code != http.StatusUpgradeRequired || rec.Header().Get("Sec-WebSocket-Version") != "13" {
				t.Errorf("版本错误应 426 并带 Sec-WebSocket-Version: 13: %d", rec.Code)
			}
			// 缺 key → 400
			r = httptest.NewRequest(http.MethodGet, "/api/ws", nil)
			r.Header.Set("Connection", "Upgrade")
			r.Header.Set("Upgrade", "websocket")
			r.Header.Set("Sec-WebSocket-Version", "13")
			rec = httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, r)
			if rec.Code != 400 || !strings.Contains(rec.Body.String(), "bad_request") {
				t.Errorf("缺 Key 应 400: %d %s", rec.Code, rec.Body.String())
			}
			// 不支持的 shell → 400 bad_shell
			r = httptest.NewRequest(http.MethodGet, "/api/ws?shell=zsh-nonexistent", nil)
			rec = httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, r)
			if rec.Code != 400 || !strings.Contains(rec.Body.String(), "bad_shell") {
				t.Errorf("非法 shell 应 400 bad_shell: %d %s", rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("unsupported_platform", func(t *testing.T) {
		if ptySupported() {
			t.Skip("Linux 上支持 PTY")
		}
		srv, _ := newTestServer(t, testConfig())
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ws", nil))
		if rec.Code != 501 || !strings.Contains(rec.Body.String(), "unsupported") {
			t.Errorf("非 Linux 应 501 unsupported: %d %s", rec.Code, rec.Body.String())
		}
	})
}

// ---------- Linux 专属：真实 PTY / 会话 / 退出码 ----------

func TestDecodeExitLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("仅 Linux")
	}
	code, sig := decodeExit(exec.Command("/bin/sh", "-c", "exit 7").Run())
	if code != 7 || sig != "" {
		t.Errorf("退出码解析异常: code=%d sig=%q", code, sig)
	}
	code, sig = decodeExit(exec.Command("/bin/sh", "-c", "kill -TERM $$").Run())
	if code != 143 || sig != "SIGTERM" {
		t.Errorf("信号解析异常: code=%d sig=%q", code, sig)
	}
	if c, sig := decodeExit(nil); c != 0 || sig != "" {
		t.Errorf("nil 错误应为 0/空: %d %q", c, sig)
	}
}

func TestPTYShellResizeAndExit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("仅 Linux")
	}
	h, err := startPTY("/bin/sh", buildEnv("ptytest"), t.TempDir(), 90, 25)
	if err != nil {
		t.Fatalf("startPTY: %v", err)
	}
	defer h.KillGroup()
	waitDone := make(chan error, 1)
	go func() { waitDone <- h.Wait() }()

	chunks := make(chan []byte, 128)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := h.Read(buf)
			if n > 0 {
				c := make([]byte, n)
				copy(c, buf[:n])
				chunks <- c
			}
			if err != nil {
				close(chunks)
				return
			}
		}
	}()

	var acc strings.Builder
	readUntil := func(want string) {
		t.Helper()
		deadline := time.After(6 * time.Second)
		for {
			if strings.Contains(acc.String(), want) {
				return
			}
			select {
			case b, ok := <-chunks:
				if !ok {
					t.Fatalf("等待 %q 时 PTY 已关闭，已收到 %q", want, acc.String())
				}
				acc.Write(b)
			case <-deadline:
				t.Fatalf("等待 %q 超时，已收到 %q", want, acc.String())
			}
		}
	}

	if _, err := h.Write([]byte("echo pty-$((6*7)); stty size\n")); err != nil {
		t.Fatalf("写入 PTY 失败: %v", err)
	}
	readUntil("25 90")
	readUntil("pty-42")

	if err := h.Resize(120, 40); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if _, err := h.Write([]byte("stty size\n")); err != nil {
		t.Fatalf("写入 PTY 失败: %v", err)
	}
	readUntil("40 120")

	if _, err := h.Write([]byte("exit 7\n")); err != nil {
		t.Fatalf("写入 exit 失败: %v", err)
	}
	select {
	case err := <-waitDone:
		code, sig := decodeExit(err)
		if code != 7 || sig != "" {
			t.Errorf("退出码异常: code=%d sig=%q err=%v", code, sig, err)
		}
	case <-time.After(6 * time.Second):
		t.Fatalf("Shell 未在预期时间内退出")
	}
}

// TestSessionOverPipe 用 net.Pipe 模拟 WebSocket 客户端，验证完整会话生命周期：
// 环境变量、输入输出、resize、退出码通知、并发上限与 API 终止。
func TestSessionOverPipe(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("仅 Linux 支持 PTY")
	}
	cfg := testConfig()
	cfg.MaxSessions = 1
	mgr := NewManager(cfg)

	type frame struct {
		op   byte
		data []byte
	}

	type peer struct {
		ws     *wsConn
		cli    net.Conn
		frames chan frame
		acc    *strings.Builder
	}

	dial := func(shell string, cols, rows int) *peer {
		t.Helper()
		srvConn, cliConn := net.Pipe()
		_ = srvConn.SetDeadline(time.Now().Add(15 * time.Second))
		_ = cliConn.SetDeadline(time.Now().Add(15 * time.Second))
		ws := &wsConn{conn: srvConn, br: bufio.NewReader(srvConn), maxMsg: wsMaxMessage, closed: make(chan struct{})}
		sess, err := mgr.Create(ws, shell, cols, rows)
		if err != nil {
			_ = srvConn.Close()
			_ = cliConn.Close()
			t.Fatalf("mgr.Create: %v", err)
		}
		p := &peer{ws: ws, cli: cliConn, frames: make(chan frame, 256), acc: &strings.Builder{}}
		br := bufio.NewReader(cliConn)
		go func() {
			for {
				_, op, data, err := readServerFrame(t, br)
				if err != nil {
					close(p.frames)
					return
				}
				select {
				case p.frames <- frame{op: op, data: data}:
				case <-time.After(3 * time.Second):
					close(p.frames)
					return
				}
			}
		}()
		go sess.Run()
		t.Cleanup(func() {
			_ = cliConn.Close()
			_ = srvConn.Close()
		})
		return p
	}

	// 读取下一帧（文本/二进制都追加到 acc；close 帧单独返回码）
	next := func(p *peer, timeout time.Duration) (op byte, data []byte, code int, ok bool) {
		t.Helper()
		select {
		case f, alive := <-p.frames:
			if !alive {
				return 0, nil, 0, false
			}
			if f.op == wsOpText || f.op == wsOpBinary {
				p.acc.Write(f.data)
			}
			c := 0
			if f.op == wsOpClose && len(f.data) >= 2 {
				c = int(binary.BigEndian.Uint16(f.data[:2]))
			}
			return f.op, f.data, c, true
		case <-time.After(timeout):
			return 0, nil, 0, false
		}
	}
	readUntil := func(p *peer, want string) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for {
			if strings.Contains(p.acc.String(), want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("等待输出 %q 超时，已收到 %q", want, p.acc.String())
			}
			if _, _, _, ok := next(p, time.Second); !ok && len(p.acc.String()) == 0 {
				// 连接可能已关闭
			}
		}
	}

	p1 := dial("/bin/sh", 100, 30)
	readUntil(p1, `"type":"session"`)
	readUntil(p1, `"/bin/sh"`)

	// 并发上限：已有 1 个会话，再创建应失败
	if _, err := mgr.Create(p1.ws, "/bin/sh", 80, 24); !errors.Is(err, errTooManySessions) {
		t.Fatalf("超过上限应返回 errTooManySessions: %v", err)
	}

	// 输入命令：环境变量（会话 ID 为 8 位十六进制）+ 初始尺寸
	_, _ = p1.cli.Write(clientFrame(true, wsOpBinary, []byte("echo env=$LBX_TERM_SESSION:$TERM:$LBX_TERM_PLUGIN; stty size\n")))
	readUntil(p1, "30 100")
	deadline := time.Now().Add(8 * time.Second)
	for {
		out := p1.acc.String()
		idx := strings.Index(out, "env=")
		if idx >= 0 {
			line := out[idx:]
			if nl := strings.IndexAny(line, "\r\n"); nl > 0 {
				fields := strings.Split(line[len("env="):nl], ":")
				if len(fields) != 3 || len(fields[0]) != 8 || fields[1] != "xterm-256color" || fields[2] != pluginID {
					t.Errorf("子进程环境变量异常: %q", line[:nl])
				}
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("未等到环境变量输出: %q", out)
		}
		next(p1, 500*time.Millisecond)
	}

	// resize 控制消息（100×30 → 111×33）
	_, _ = p1.cli.Write(clientFrame(true, wsOpText, []byte(`{"type":"resize","cols":111,"rows":33}`)))
	time.Sleep(200 * time.Millisecond)
	_, _ = p1.cli.Write(clientFrame(true, wsOpBinary, []byte("stty size\n")))
	readUntil(p1, "33 111")

	// ping → pong
	p1.acc.Reset()
	_, _ = p1.cli.Write(clientFrame(true, wsOpText, []byte(`{"type":"ping","t":123}`)))
	readUntil(p1, `"type":"pong"`)
	readUntil(p1, `"t":123`)

	// exit 7 → exit 文本消息 + close 1000
	p1.acc.Reset()
	_, _ = p1.cli.Write(clientFrame(true, wsOpBinary, []byte("exit 7\n")))
	var exitPayload []byte
	var closeCode int
	deadline = time.Now().Add(8 * time.Second)
	for {
		op, data, code, ok := next(p1, time.Second)
		if !ok {
			break
		}
		if op == wsOpText && bytes.Contains(data, []byte(`"type":"exit"`)) {
			exitPayload = data
		}
		if op == wsOpClose {
			closeCode = code
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 exit/close 超时，已收到 %q", p1.acc.String())
		}
	}
	if exitPayload == nil {
		t.Fatalf("未收到 exit 消息，已收到 %q", p1.acc.String())
	}
	var exitMsg map[string]any
	if err := json.Unmarshal(exitPayload, &exitMsg); err != nil || exitMsg["code"].(float64) != 7 || exitMsg["signal"] != "" {
		t.Errorf("exit 消息异常: %s", exitPayload)
	}
	if closeCode != 1000 {
		t.Errorf("正常退出 close code 应为 1000，实际 %d", closeCode)
	}
	if !waitFor(2*time.Second, func() bool { return mgr.Count() == 0 }) {
		t.Errorf("会话退出后未注销，count=%d", mgr.Count())
	}

	// 会话 2：通过 API 终止
	p2 := dial("/bin/sh", 90, 25)
	readUntil(p2, `"type":"session"`)
	sess := mgr.Get(mgr.List()[0].ID)
	if sess == nil {
		t.Fatalf("会话 2 未注册")
	}
	go sess.shutdown("killed", "会话已被管理员终止")
	var gotClosed bool
	deadline = time.Now().Add(5 * time.Second)
	for {
		op, data, code, ok := next(p2, time.Second)
		if !ok {
			break
		}
		if op == wsOpText && bytes.Contains(data, []byte(`"type":"closed"`)) && bytes.Contains(data, []byte("管理员终止")) {
			gotClosed = true
		}
		if op == wsOpClose {
			if code != 4002 {
				t.Errorf("API 终止 close code 应为 4002，实际 %d", code)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 closed/close 超时")
		}
	}
	if !gotClosed {
		t.Errorf("未收到 closed 文本消息")
	}
	if !waitFor(3*time.Second, func() bool { return mgr.Count() == 0 }) {
		t.Errorf("API 终止后会话未注销")
	}
}

func waitFor(timeout time.Duration, fn func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fn()
}
