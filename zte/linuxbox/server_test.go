package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// startFakeModule 启动一个假子模块并把它接到 suite 的对应模块上。
func startFakeModule(t *testing.T, s *Suite, key string, h http.Handler) (host string) {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatalf("parse %s: %v", ts.URL, err)
	}
	port, _ := strconv.Atoi(u.Port())
	m := s.byKey[key]
	if m == nil {
		t.Fatalf("unknown module key %s", key)
	}
	m.port = port
	m.proxy = newModuleProxy(port)
	m.ready = true
	return u.Host
}

func doReq(t *testing.T, h http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestShellStaticAndRoutes(t *testing.T) {
	cfg := Config{PluginVer: "1.0.0"}
	s := NewSuite(cfg)
	startFakeModule(t, s, "overview", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "path": r.URL.Path, "query": r.URL.RawQuery})
	}))
	startFakeModule(t, s, "files", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "module": "files"})
	}))
	h := s.Handler()

	// 1. 壳页与静态资源
	rec := doReq(t, h, "GET", "/", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `id="lb-nav"`) {
		t.Fatalf("GET / 应返回壳页: code=%d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("首页 Content-Type=%q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("首页 Cache-Control=%q", cc)
	}
	body := rec.Body.String()
	for _, bad := range []string{"onclick=", "style=\"", "<script>", "javascript:"} {
		if strings.Contains(body, bad) {
			t.Fatalf("壳页不应包含 %q（需适配宿主 CSP）", bad)
		}
	}
	for _, tab := range []string{"lb-tab-overview", "lb-tab-files", "lb-tab-terminal", "lb-tab-jobs", "lb-tab-env", "lb-tab-subsys"} {
		if !strings.Contains(body, tab) {
			t.Fatalf("壳页缺少导航标签 %s", tab)
		}
	}

	rec = doReq(t, h, "GET", "/style.css", nil)
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("style.css 应返回 200 css: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("静态资源应带 nosniff")
	}
	rec = doReq(t, h, "GET", "/app.js", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "zteplus-rpkg-height") {
		t.Fatalf("app.js 应包含高度同步逻辑: code=%d", rec.Code)
	}
	for _, tab := range []string{"key: 'overview'", "key: 'files'", "key: 'terminal'", "key: 'jobs'", "key: 'env'", "key: 'subsys'"} {
		if !strings.Contains(rec.Body.String(), tab) {
			t.Fatalf("app.js 应包含模块定义 %s", tab)
		}
	}

	// 2. 壳 API
	rec = doReq(t, h, "GET", "/api/health", nil)
	if rec.Code != 200 {
		t.Fatalf("health code=%d", rec.Code)
	}
	var hr struct {
		Ok      bool           `json:"ok"`
		ID      string         `json:"id"`
		Version string         `json:"version"`
		Ready   bool           `json:"ready"`
		Modules []moduleStatus `json:"modules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &hr); err != nil {
		t.Fatalf("health json: %v", err)
	}
	if !hr.Ok || hr.ID != "linuxbox" || hr.Version != buildVersion || len(hr.Modules) != 6 {
		t.Fatalf("health 响应异常: %+v", hr)
	}
	if hr.Ready {
		t.Fatalf("只就绪了 2 个模块，ready 应为 false")
	}
	wantKeys := []string{"overview", "files", "terminal", "jobs", "env", "subsys"}
	for i, k := range wantKeys {
		if hr.Modules[i].Key != k {
			t.Fatalf("模块顺序应为 overview/files/terminal/jobs/env/subsys: %+v", hr.Modules)
		}
	}
	if hr.Modules[4].ID != "linuxbox-runtime" || hr.Modules[4].Label != "运行环境" || hr.Modules[4].Prefix != "/env/" {
		t.Fatalf("第五个模块应为运行环境（env → linuxbox-runtime）: %+v", hr.Modules[4])
	}
	if hr.Modules[5].ID != "linuxbox-subsys" || hr.Modules[5].Label != "子系统" || hr.Modules[5].Prefix != "/subsys/" {
		t.Fatalf("第六个模块应为子系统（subsys → linuxbox-subsys）: %+v", hr.Modules[5])
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("API 应 no-store")
	}

	rec = doReq(t, h, "GET", "/api/meta", nil)
	if rec.Code != 200 {
		t.Fatalf("meta code=%d", rec.Code)
	}
	var mr map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &mr); err != nil {
		t.Fatalf("meta json: %v", err)
	}
	for _, k := range []string{"id", "version", "pluginVersion", "modules", "goos", "pid", "hostname"} {
		if _, ok := mr[k]; !ok {
			t.Fatalf("meta 缺少字段 %s", k)
		}
	}
	if mr["pluginVersion"] != "1.0.0" {
		t.Fatalf("pluginVersion=%v", mr["pluginVersion"])
	}
	if mods, ok := mr["modules"].([]any); !ok || len(mods) != 6 {
		t.Fatalf("meta.modules 应为 6 项数组")
	}

	rec = doReq(t, h, "GET", "/api/unknown", nil)
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"not_found"`) {
		t.Fatalf("未知 API 应 404 JSON: code=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, "POST", "/api/health", nil)
	if rec.Code != 405 || rec.Header().Get("Allow") != "GET" {
		t.Fatalf("POST health 应 405+Allow: code=%d allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
	rec = doReq(t, h, "GET", "/not-found.txt", nil)
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"not_found"`) {
		t.Fatalf("未知静态文件应 404 JSON: code=%d", rec.Code)
	}
	rec = doReq(t, h, "GET", "/..%2fmanifest.json", nil)
	if rec.Code == 200 && strings.Contains(rec.Body.String(), `"format"`) {
		t.Fatalf("路径穿越不应泄露文件")
	}

	// 3. 模块前缀与反代
	rec = doReq(t, h, "GET", "/overview/api/ping?x=1", nil)
	if rec.Code != 200 {
		t.Fatalf("反代 overview 失败: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var pr map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &pr)
	if pr["path"] != "/api/ping" || pr["query"] != "x=1" {
		t.Fatalf("反代应剥离模块前缀并保留查询串: %+v", pr)
	}
	rec = doReq(t, h, "GET", "/files/api/meta", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"files"`) {
		t.Fatalf("反代 files 失败: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. /files 无斜杠 → 相对跳转 files/（兼容宿主反代前缀）
	rec = doReq(t, h, "GET", "/files?x=1", nil)
	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("/files 应 301，实际 %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "files/?x=1" {
		t.Fatalf("/files Location=%q，应为相对路径 files/?x=1", loc)
	}
}

func TestModuleUnavailableWhenNotReady(t *testing.T) {
	s := NewSuite(Config{})
	s.gateWait = 80 * time.Millisecond
	h := s.Handler()
	start := time.Now()
	rec := doReq(t, h, "GET", "/jobs/api/jobs", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("未就绪模块应 503，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"module_unavailable"`) {
		t.Fatalf("503 响应体异常: %s", rec.Body.String())
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("网关等待超时未生效: %v", elapsed)
	}
}

func TestProxyRewritesHostOriginAndErrors(t *testing.T) {
	s := NewSuite(Config{})
	var got struct {
		host, origin, referer, path, query string
	}
	host := startFakeModule(t, s, "terminal", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.host = r.Host
		got.origin = r.Header.Get("Origin")
		got.referer = r.Header.Get("Referer")
		got.path = r.URL.Path
		got.query = r.URL.RawQuery
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	h := s.Handler()
	rec := doReq(t, h, "GET", "/terminal/api/meta?a=b", map[string]string{
		"Host":    "router.example:8080",
		"Origin":  "http://router.example:8080",
		"Referer": "http://router.example:8080/api/v1/rpkg-ui/linuxbox/terminal/",
	})
	if rec.Code != 200 {
		t.Fatalf("反代失败: %d %s", rec.Code, rec.Body.String())
	}
	if got.host != host {
		t.Fatalf("Host 应重写为子模块地址 %q，实际 %q", host, got.host)
	}
	if got.origin != "http://"+host {
		t.Fatalf("Origin 应重写为 http://%s，实际 %q", host, got.origin)
	}
	if u, err := url.Parse(got.referer); err != nil || u.Host != host || u.Scheme != "http" {
		t.Fatalf("Referer 主机应重写: %q", got.referer)
	} else if u.Path != "/api/v1/rpkg-ui/linuxbox/terminal/" {
		t.Fatalf("Referer 路径应保留: %q", u.Path)
	}
	if got.path != "/api/meta" || got.query != "a=b" {
		t.Fatalf("反代路径/查询串错误: path=%q query=%q", got.path, got.query)
	}

	// 子模块端口关闭时返回 502 JSON
	ts := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	ts.Close()
	m := s.byKey["terminal"]
	m.port = port
	m.proxy = newModuleProxy(port)
	rec = doReq(t, h, "GET", "/terminal/api/meta", nil)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), `"module_unavailable"`) {
		t.Fatalf("上游不可达应 502 JSON: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestWriteChildConfigsMapping(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{ConfigDir: dir}
	s := NewSuite(cfg)
	for _, m := range s.mods {
		_ = os.MkdirAll(filepath.Join(dir, m.def.Key), 0o755)
	}

	root := `{
	  "overview_refresh_interval_s": 1,
	  "overview_history_points": 20,
	  "overview_temp_warn_c": 88,
	  "overview_show_all_plugins": true,
	  "fm_start_path": "/tmp",
	  "fm_show_hidden": false,
	  "fm_max_edit_kb": 1024,
	  "fm_readonly": true,
	  "term_enabled": false,
	  "term_default_shell": "/bin/ash",
	  "term_max_sessions": 2,
	  "term_idle_timeout_s": 60,
	  "term_font_size": 16,
	  "term_scrollback": 5000,
	  "jobs_enabled": false,
	  "jobs_default_timeout_s": 30,
	  "jobs_backup_dir": "/mnt/usb/bk",
	  "env_target_dir": "/mnt/data/dev-env",
	  "env_mirror": "https://mirror.example/releases",
	  "env_system_links": false,
	  "subsys_lan_if": "br-guest",
	  "subsys_data_root": "/mnt/data/lbx",
	  "subsys_mirror": "https://mirror.example/lbx",
	  "subsys_dhcp_timeout": 40,
	  "subsys_autostart": false,
	  "unknown_key": "ignored"
	}`
	if err := os.WriteFile(filepath.Join(dir, "main.json"), []byte(root), 0o644); err != nil {
		t.Fatal(err)
	}
	s.writeChildConfigs()

	read := func(key string) map[string]any {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, key, "main.json"))
		if err != nil {
			t.Fatalf("读取 %s/main.json 失败: %v", key, err)
		}
		out := map[string]any{}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s/main.json 非法: %v", key, err)
		}
		return out
	}

	ov := read("overview")
	if ov["refresh_interval_s"] != 1.0 || ov["history_points"] != 20.0 || ov["temp_warn_c"] != 88.0 || ov["show_all_plugins"] != true || len(ov) != 4 {
		t.Fatalf("overview 映射错误: %+v", ov)
	}
	fm := read("files")
	if fm["start_path"] != "/tmp" || fm["show_hidden"] != false || fm["max_edit_kb"] != 1024.0 || fm["readonly"] != true || len(fm) != 4 {
		t.Fatalf("files 映射错误: %+v", fm)
	}
	tm := read("terminal")
	if tm["enabled"] != false || tm["default_shell"] != "/bin/ash" || tm["max_sessions"] != 2.0 || tm["idle_timeout_s"] != 60.0 || tm["font_size"] != 16.0 || tm["scrollback"] != 5000.0 || len(tm) != 6 {
		t.Fatalf("terminal 映射错误: %+v", tm)
	}
	jb := read("jobs")
	if jb["enabled"] != false || jb["default_timeout_s"] != 30.0 || jb["backup_dir"] != "/mnt/usb/bk" || len(jb) != 3 {
		t.Fatalf("jobs 映射错误: %+v", jb)
	}
	env := read("env")
	if env["target_dir"] != "/mnt/data/dev-env" || env["mirror"] != "https://mirror.example/releases" || env["system_links"] != false || len(env) != 3 {
		t.Fatalf("env 映射错误: %+v", env)
	}
	sub := read("subsys")
	if sub["lan_if"] != "br-guest" || sub["data_root"] != "/mnt/data/lbx" || sub["mirror"] != "https://mirror.example/lbx" ||
		sub["dhcp_timeout"] != 40.0 || sub["autostart"] != false || len(sub) != 5 {
		t.Fatalf("subsys 映射错误: %+v", sub)
	}
	if _, ok := ov["unknown_key"]; ok {
		t.Fatalf("未知键不应透传")
	}

	// 只保留部分字段时，其余子模块旧的 main.json 应被清除，避免旧值残留。
	if err := os.WriteFile(filepath.Join(dir, "main.json"), []byte(`{"fm_readonly": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s.writeChildConfigs()
	if _, err := os.Stat(filepath.Join(dir, "overview", "main.json")); !os.IsNotExist(err) {
		t.Fatalf("overview/main.json 应被清除")
	}
	if _, err := os.Stat(filepath.Join(dir, "env", "main.json")); !os.IsNotExist(err) {
		t.Fatalf("env/main.json 应被清除（根配置未含运行环境字段时由子模块默认值生效）")
	}
	if _, err := os.Stat(filepath.Join(dir, "subsys", "main.json")); !os.IsNotExist(err) {
		t.Fatalf("subsys/main.json 应被清除（根配置未含子系统字段时由子模块默认值生效）")
	}
	fm = read("files")
	if len(fm) != 1 || fm["readonly"] != true {
		t.Fatalf("files 应仅含 readonly: %+v", fm)
	}

	// 根配置损坏时应忽略并清掉子配置，子模块按默认值启动。
	if err := os.WriteFile(filepath.Join(dir, "main.json"), []byte(`{bad json`), 0o644); err != nil {
		t.Fatal(err)
	}
	s.writeChildConfigs()
	if _, err := os.Stat(filepath.Join(dir, "files", "main.json")); !os.IsNotExist(err) {
		t.Fatalf("根配置损坏时子配置应被清除")
	}
	if _, err := os.Stat(filepath.Join(dir, "env", "main.json")); !os.IsNotExist(err) {
		t.Fatalf("根配置损坏时运行环境子配置也应被清除")
	}
	if _, err := os.Stat(filepath.Join(dir, "subsys", "main.json")); !os.IsNotExist(err) {
		t.Fatalf("根配置损坏时子系统子配置也应被清除")
	}
}

func TestModuleEnvAndDefaults(t *testing.T) {
	t.Setenv("LBX_LISTEN", "")
	t.Setenv("RPKG_DATA_DIR", "/data/root")
	t.Setenv("RPKG_USB_DATA_DIR", "/usb/root")
	t.Setenv("RPKG_VERSION", "")
	t.Setenv("RPKG_ADMIN_PORT", "19999")

	cfg := loadConfig()
	if cfg.Listen != "127.0.0.1:19999" {
		t.Fatalf("RPKG_ADMIN_PORT 应生效: %q", cfg.Listen)
	}
	if cfg.PluginVer != buildVersion {
		t.Fatalf("RPKG_VERSION 为空应回退 buildVersion: %q", cfg.PluginVer)
	}

	t.Setenv("LBX_LISTEN", "127.0.0.1:19998")
	if got := loadConfig().Listen; got != "127.0.0.1:19998" {
		t.Fatalf("LBX_LISTEN 应覆盖监听地址: %q", got)
	}

	s := NewSuite(Config{
		ConfigDir:   "/cfg",
		DataDir:     "/data/root",
		RuntimeDir:  "/run/root",
		USBDataDir:  "/usb/root",
		PluginVer:   "1.0.0",
		HostVersion: "2.9.1",
		LANIP:       "192.168.1.1",
	})
	m := s.byKey["jobs"]
	m.port = 19199
	envMap := s.moduleEnvMap(m)
	if envMap["LBX_LISTEN"] != "127.0.0.1:19199" {
		t.Fatalf("LBX_LISTEN 应为子模块端口: %q", envMap["LBX_LISTEN"])
	}
	if envMap["RPKG_ADMIN_PORT"] != "19199" {
		t.Fatalf("RPKG_ADMIN_PORT=%q", envMap["RPKG_ADMIN_PORT"])
	}
	if envMap["RPKG_CONFIG_DIR"] != filepath.Join("/cfg", "jobs") {
		t.Fatalf("RPKG_CONFIG_DIR=%q", envMap["RPKG_CONFIG_DIR"])
	}
	if envMap["RPKG_DATA_DIR"] != filepath.Join("/data/root", "jobs") {
		t.Fatalf("RPKG_DATA_DIR=%q", envMap["RPKG_DATA_DIR"])
	}
	if envMap["RPKG_USB_DATA_DIR"] != filepath.Join("/usb/root", "jobs") {
		t.Fatalf("RPKG_USB_DATA_DIR=%q", envMap["RPKG_USB_DATA_DIR"])
	}
	if envMap["RPKG_VERSION"] != "1.0.0" || envMap["RPKG_HOST_VERSION"] != "2.9.1" || envMap["RPKG_LAN_IP"] != "192.168.1.1" {
		t.Fatalf("宿主环境透传异常: %v", envMap)
	}

	// 模块 getenv 优先取覆盖表（即使进程环境有同名变量），未覆盖的键回落到进程环境。
	t.Setenv("LBX_LISTEN", "127.0.0.1:1")
	t.Setenv("LBX_FALLBACK_TEST", "fallback")
	t.Setenv("LBX_DATA_DIR", "/override/jobs")
	getenv := s.moduleEnv(m)
	if got := getenv("LBX_LISTEN"); got != "127.0.0.1:19199" {
		t.Fatalf("覆盖表应优先于进程环境: %q", got)
	}
	if got := getenv("LBX_FALLBACK_TEST"); got != "fallback" {
		t.Fatalf("未覆盖的键应回落到进程环境: %q", got)
	}
	if got := getenv("LBX_DATA_DIR"); got != "/override/jobs" {
		t.Fatalf("模块本地调试变量应透传进程环境: %q", got)
	}

	// 六个模块在进程内都有入口，且子模块配置目录相互隔离。
	if len(defaultModuleRunners) != len(moduleDefs) {
		t.Fatalf("模块入口数量应与模块定义一致: %d != %d", len(defaultModuleRunners), len(moduleDefs))
	}
	for _, d := range moduleDefs {
		if defaultModuleRunners[d.Key] == nil {
			t.Fatalf("模块 %s 缺少进程内入口", d.Key)
		}
		mm := s.byKey[d.Key]
		mm.port = 20000
		dirs := map[string]bool{}
		for _, k := range []string{"overview", "files", "terminal", "jobs", "env", "subsys"} {
			dirs[s.moduleEnvMap(s.byKey[k])["RPKG_CONFIG_DIR"]] = true
		}
		if len(dirs) != 6 {
			t.Fatalf("各模块配置目录应相互隔离: %v", dirs)
		}
	}

	// subDir 空基目录
	if got := subDir("", "jobs"); got != "" {
		t.Fatalf("空基目录应返回空串: %q", got)
	}
}

// TestWatchRestartsAndRecovers 验证进程内看护：模块 panic / 返回错误后按退避重启并恢复就绪，
// 恢复后子模块状态报告的 PID 为主进程 PID，Stop 后回到非就绪。
func TestWatchRestartsAndRecovers(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
		writeErr(w, 404, "not_found", "x")
	}))
	defer hs.Close()
	u, _ := url.Parse(hs.URL)
	port, _ := strconv.Atoi(u.Port())

	s := NewSuite(Config{})
	m := s.byKey["jobs"]
	m.port = port
	var calls atomic.Int32
	for _, d := range moduleDefs {
		if d.Key == "jobs" {
			continue
		}
		s.runners[d.Key] = func(ctx context.Context, getenv func(string) string) error {
			<-ctx.Done()
			return nil
		}
	}
	s.runners["jobs"] = func(ctx context.Context, getenv func(string) string) error {
		switch calls.Add(1) {
		case 1:
			panic("boom")
		case 2:
			return errors.New("boom-err")
		}
		<-ctx.Done()
		return nil
	}
	s.Run(context.Background())

	deadline := time.Now().Add(8 * time.Second)
	var st moduleStatus
	for time.Now().Before(deadline) {
		st = m.moduleStatus()
		if st.Ready && st.Restarts >= 2 && calls.Load() >= 3 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !st.Ready || st.Restarts < 2 || calls.Load() < 3 {
		t.Fatalf("模块 panic/报错后应自动重启并恢复就绪: status=%+v calls=%d", st, calls.Load())
	}
	if st.PID != os.Getpid() {
		t.Fatalf("单进程下子模块 PID 应为主进程 PID: %d != %d", st.PID, os.Getpid())
	}
	s.Stop()
	st = m.moduleStatus()
	if st.Ready || st.PID != 0 {
		t.Fatalf("Stop 后模块应非就绪且 PID 归零: %+v", st)
	}
}

func TestFreeLoopbackPort(t *testing.T) {
	seen := map[int]bool{}
	for i := 0; i < 4; i++ {
		p, err := freeLoopbackPort()
		if err != nil || p <= 0 || p > 65535 {
			t.Fatalf("端口分配失败: %d %v", p, err)
		}
		if seen[p] {
			t.Fatalf("端口重复（已关闭的端口理论上可复用，但此处不应立刻重复）: %d", p)
		}
		seen[p] = true
	}
}

func TestHealthAndMetaMethodNotAllowed(t *testing.T) {
	s := NewSuite(Config{})
	h := s.Handler()
	for _, p := range []string{"/api/health", "/api/meta"} {
		rec := doReq(t, h, "POST", p, nil)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
			t.Fatalf("POST %s 应 405 + Allow GET，实际 %d %q", p, rec.Code, rec.Header().Get("Allow"))
		}
		if body, _ := io.ReadAll(rec.Body); !strings.Contains(string(body), "method_not_allowed") {
			t.Fatalf("POST %s 响应体错误: %s", p, body)
		}
	}
}

// TestEnvChildConfigOnlyBool 验证根配置只含运行环境开关时映射到子模块 system_links，其余字段缺省由子模块自行回退。
func TestEnvChildConfigOnlyBool(t *testing.T) {
	dir := t.TempDir()
	s := NewSuite(Config{ConfigDir: dir})
	for _, m := range s.mods {
		_ = os.MkdirAll(filepath.Join(dir, m.def.Key), 0o755)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.json"), []byte(`{"env_system_links": false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s.writeChildConfigs()
	raw, err := os.ReadFile(filepath.Join(dir, "env", "main.json"))
	if err != nil {
		t.Fatalf("读取 env/main.json 失败: %v", err)
	}
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("env/main.json 非法: %v", err)
	}
	if len(env) != 1 || env["system_links"] != false {
		t.Fatalf("env 仅应含 system_links=false: %+v", env)
	}
	if _, ok := env["target_dir"]; ok {
		t.Fatalf("未设置的 target_dir 不应写入子配置")
	}
	for _, key := range []string{"overview", "files", "terminal", "jobs", "subsys"} {
		if _, err := os.Stat(filepath.Join(dir, key, "main.json")); !os.IsNotExist(err) {
			t.Fatalf("%s/main.json 不应存在", key)
		}
	}
	if len(moduleConfigMap["env"]) != 3 || moduleConfigMap["env"]["env_target_dir"] != "target_dir" ||
		moduleConfigMap["env"]["env_mirror"] != "mirror" || moduleConfigMap["env"]["env_system_links"] != "system_links" {
		t.Fatalf("env 字段映射表异常: %+v", moduleConfigMap["env"])
	}
	sm := moduleConfigMap["subsys"]
	if len(sm) != 5 || sm["subsys_lan_if"] != "lan_if" || sm["subsys_data_root"] != "data_root" ||
		sm["subsys_mirror"] != "mirror" || sm["subsys_dhcp_timeout"] != "dhcp_timeout" || sm["subsys_autostart"] != "autostart" {
		t.Fatalf("subsys 字段映射表异常: %+v", sm)
	}
}
