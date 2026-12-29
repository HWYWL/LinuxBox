package main

import (
	"compress/gzip"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed embed/*
var embeddedFiles embed.FS

// moduleDef 描述一个内嵌子模块：URL 前缀即 Key（/overview/、/files/、/terminal/、/jobs/、/env/、/subsys/）。
type moduleDef struct {
	Key     string
	ID      string
	Label   string
	BinName string
}

// moduleDefs 顺序即顶部导航顺序。
var moduleDefs = []moduleDef{
	{Key: "overview", ID: "linuxbox-dashboard", Label: "概览", BinName: "linuxbox-dashboard"},
	{Key: "files", ID: "linuxbox-filemgr", Label: "文件管理", BinName: "linuxbox-filemgr"},
	{Key: "terminal", ID: "linuxbox-terminal", Label: "终端", BinName: "linuxbox-terminal"},
	{Key: "jobs", ID: "linuxbox-jobs", Label: "定时任务", BinName: "linuxbox-jobs"},
	{Key: "env", ID: "linuxbox-runtime", Label: "运行环境", BinName: "linuxbox-runtime"},
	{Key: "subsys", ID: "linuxbox-subsys", Label: "子系统", BinName: "linuxbox-subsys"},
}

// moduleConfigMap 把根 main.json 的带前缀字段映射到各子模块原生的 main.json 字段。
var moduleConfigMap = map[string]map[string]string{
	"overview": {
		"overview_refresh_interval_s": "refresh_interval_s",
		"overview_history_points":     "history_points",
		"overview_temp_warn_c":        "temp_warn_c",
		"overview_show_all_plugins":   "show_all_plugins",
	},
	"files": {
		"fm_start_path":  "start_path",
		"fm_show_hidden": "show_hidden",
		"fm_max_edit_kb": "max_edit_kb",
		"fm_readonly":    "readonly",
	},
	"terminal": {
		"term_enabled":        "enabled",
		"term_default_shell":  "default_shell",
		"term_max_sessions":   "max_sessions",
		"term_idle_timeout_s": "idle_timeout_s",
		"term_font_size":      "font_size",
		"term_scrollback":     "scrollback",
	},
	"jobs": {
		"jobs_enabled":           "enabled",
		"jobs_default_timeout_s": "default_timeout_s",
		"jobs_backup_dir":        "backup_dir",
	},
	"env": {
		"env_target_dir":   "target_dir",
		"env_mirror":       "mirror",
		"env_system_links": "system_links",
	},
	"subsys": {
		"subsys_lan_if":       "lan_if",
		"subsys_data_root":    "data_root",
		"subsys_mirror":       "mirror",
		"subsys_dhcp_timeout": "dhcp_timeout",
		"subsys_autostart":    "autostart",
	},
}

// moduleState 保存单个子模块的端口、进程与健康状态。
type moduleState struct {
	def moduleDef

	mu       sync.RWMutex
	port     int
	pid      int
	proc     *os.Process
	ready    bool
	restarts int
	lastErr  string
	proxy    *httputil.ReverseProxy
}

func (m *moduleState) setReady(ready bool) {
	m.mu.Lock()
	m.ready = ready
	m.mu.Unlock()
}

func (m *moduleState) isReady() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.ready
}

func (m *moduleState) moduleStatus() moduleStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return moduleStatus{
		Key:      m.def.Key,
		ID:       m.def.ID,
		Label:    m.def.Label,
		Prefix:   "/" + m.def.Key + "/",
		Ready:    m.ready,
		PID:      m.pid,
		Restarts: m.restarts,
		LastErr:  m.lastErr,
	}
}

type moduleStatus struct {
	Key      string `json:"key"`
	ID       string `json:"id"`
	Label    string `json:"label"`
	Prefix   string `json:"prefix"`
	Ready    bool   `json:"ready"`
	PID      int    `json:"pid"`
	Restarts int    `json:"restarts"`
	LastErr  string `json:"lastError"`
}

// Suite 是 linuxbox 主进程：负责解包并守护四个子模块、分发配置、聚合健康状态并做同源反代。
type Suite struct {
	cfg      Config
	started  time.Time
	binDir   string
	mods     []*moduleState
	byKey    map[string]*moduleState
	gateWait time.Duration
	quitting atomic.Bool
}

// NewSuite 构造主进程对象（尚未启动子模块）。
func NewSuite(cfg Config) *Suite {
	s := &Suite{cfg: cfg, byKey: map[string]*moduleState{}}
	for _, d := range moduleDefs {
		m := &moduleState{def: d}
		s.mods = append(s.mods, m)
		s.byKey[d.Key] = m
	}
	return s
}

// Prepare 拆分配置、解包子模块二进制并分配回环端口与反代。必须在 Run 与 Handler 之前调用。
func (s *Suite) Prepare() error {
	s.started = time.Now()

	if s.cfg.ConfigDir != "" {
		for _, m := range s.mods {
			if err := os.MkdirAll(filepath.Join(s.cfg.ConfigDir, m.def.Key), 0o755); err != nil {
				return fmt.Errorf("创建配置目录失败: %w", err)
			}
		}
		s.writeChildConfigs()
	}
	if s.cfg.DataDir != "" {
		for _, m := range s.mods {
			if err := os.MkdirAll(filepath.Join(s.cfg.DataDir, m.def.Key), 0o755); err != nil {
				return fmt.Errorf("创建数据目录失败: %w", err)
			}
		}
	}

	binDir := s.cfg.BinDir
	if binDir == "" {
		base := s.cfg.RuntimeDir
		if base == "" {
			base = filepath.Join(os.TempDir(), "linuxbox-suite")
		}
		binDir = filepath.Join(base, "bin")
		if err := os.MkdirAll(binDir, 0o700); err != nil {
			return fmt.Errorf("创建运行目录失败: %w", err)
		}
		for _, m := range s.mods {
			if err := extractEmbedded(m.def.ID, filepath.Join(binDir, m.def.BinName)); err != nil {
				return err
			}
		}
	} else {
		for _, m := range s.mods {
			p := filepath.Join(binDir, m.def.BinName)
			fi, err := os.Stat(p)
			if err != nil || fi.IsDir() {
				return fmt.Errorf("子模块二进制不存在: %s", p)
			}
		}
	}
	s.binDir = binDir

	for _, m := range s.mods {
		port, err := freeLoopbackPort()
		if err != nil {
			return fmt.Errorf("分配子模块端口失败: %w", err)
		}
		m.port = port
		m.proxy = newModuleProxy(port)
	}
	// 解包完成后立刻回收临时堆内存，降低主进程常驻内存。
	runtime.GC()
	return nil
}

func freeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// writeChildConfigs 读取根 main.json，按 moduleConfigMap 写出各子模块的 main.json。
func (s *Suite) writeChildConfigs() {
	rootPath := filepath.Join(s.cfg.ConfigDir, "main.json")
	root := map[string]json.RawMessage{}
	if raw, err := os.ReadFile(rootPath); err == nil {
		if err := json.Unmarshal(raw, &root); err != nil {
			log.Printf("忽略无法解析的 %s: %v", rootPath, err)
			root = map[string]json.RawMessage{}
		}
	}
	for _, m := range s.mods {
		mapping := moduleConfigMap[m.def.Key]
		child := map[string]json.RawMessage{}
		for rootKey, childKey := range mapping {
			raw, ok := root[rootKey]
			if !ok {
				continue
			}
			trimmed := strings.TrimSpace(string(raw))
			if trimmed == "" || trimmed == "null" {
				continue
			}
			child[childKey] = raw
		}
		dir := filepath.Join(s.cfg.ConfigDir, m.def.Key)
		dst := filepath.Join(dir, "main.json")
		if len(child) == 0 {
			// 根配置没有该模块字段：清掉上次遗留的子配置，避免旧值残留。
			_ = os.Remove(dst)
			continue
		}
		data, err := json.MarshalIndent(child, "", "  ")
		if err != nil {
			continue
		}
		tmp := dst + ".tmp"
		if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
			log.Printf("写出子模块配置 %s 失败: %v", dst, err)
			continue
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			log.Printf("写出子模块配置 %s 失败: %v", dst, err)
		}
	}
}

// mergeEnv 用 overrides 覆盖（或追加）进程环境变量。
func mergeEnv(base []string, overrides map[string]string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	seen := make(map[string]bool, len(overrides))
	for _, kv := range base {
		k := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			k = kv[:i]
		}
		if v, ok := overrides[k]; ok {
			seen[k] = true
			if v != "" {
				out = append(out, k+"="+v)
			}
			continue
		}
		out = append(out, kv)
	}
	for k, v := range overrides {
		if seen[k] || v == "" {
			continue
		}
		out = append(out, k+"="+v)
	}
	return out
}

// childEnv 构造子模块环境变量：独立子目录、指定回环端口并透传宿主环境。
func (s *Suite) childEnv(m *moduleState) []string {
	return mergeEnv(os.Environ(), map[string]string{
		"LBX_LISTEN":        net.JoinHostPort("127.0.0.1", strconv.Itoa(m.port)),
		"RPKG_ADMIN_PORT":   strconv.Itoa(m.port),
		"RPKG_PKG_DIR":      s.cfg.PkgDir,
		"RPKG_CONFIG_DIR":   subDir(s.cfg.ConfigDir, m.def.Key),
		"RPKG_DATA_DIR":     subDir(s.cfg.DataDir, m.def.Key),
		"RPKG_RUNTIME_DIR":  subDir(s.cfg.RuntimeDir, m.def.Key),
		"RPKG_USB_DIR":      s.cfg.USBDir,
		"RPKG_USB_DATA_DIR": subDir(s.cfg.USBDataDir, m.def.Key),
		"RPKG_LAN_IP":       s.cfg.LANIP,
		"RPKG_HW_TIER":      s.cfg.HWTier,
		"RPKG_STORAGE_TIER": s.cfg.StorageTier,
		"RPKG_HOST_VERSION": s.cfg.HostVersion,
		"RPKG_VERSION":      s.cfg.PluginVer,
	})
}

// newModuleProxy 构造到子模块回环端口的反代，模拟 ZTEPlus 宿主：重写 Host 与 Origin，支持 WebSocket。
func newModuleProxy(port int) *httputil.ReverseProxy {
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}
	proxy := httputil.NewSingleHostReverseProxy(target)
	orig := proxy.Director
	proxy.Director = func(req *http.Request) {
		orig(req)
		req.Host = target.Host
		if req.Header.Get("Origin") != "" {
			req.Header.Set("Origin", target.Scheme+"://"+target.Host)
		}
		if ref := req.Header.Get("Referer"); ref != "" {
			if u, err := url.Parse(ref); err == nil {
				u.Scheme = target.Scheme
				u.Host = target.Host
				req.Header.Set("Referer", u.String())
			}
		}
	}
	proxy.FlushInterval = -1
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		if !errors.Is(err, context.Canceled) {
			log.Printf("反代 %s %s 失败: %v", r.Method, r.URL.Path, err)
		}
		writeErr(w, http.StatusBadGateway, "module_unavailable", "模块暂时不可用，请稍后重试")
	}
	return proxy
}

// Run 并发守护所有子模块，直到 ctx 取消。
func (s *Suite) Run(ctx context.Context) {
	for _, m := range s.mods {
		go s.watch(ctx, m)
	}
}

func (s *Suite) watch(ctx context.Context, m *moduleState) {
	bin := filepath.Join(s.binDir, m.def.BinName)
	backoff := 500 * time.Millisecond
	attempt := 0
	for {
		if ctx.Err() != nil || s.quitting.Load() {
			return
		}
		if attempt > 0 {
			m.mu.Lock()
			m.restarts++
			m.mu.Unlock()
		}
		attempt++

		cmd := exec.Command(bin)
		cmd.Env = s.childEnv(m)
		cmd.Stdout = &lineLogger{prefix: "[linuxbox:" + m.def.Key + "] "}
		cmd.Stderr = &lineLogger{prefix: "[linuxbox:" + m.def.Key + "] "}
		prepareProc(cmd)
		if err := cmd.Start(); err != nil {
			m.mu.Lock()
			m.ready = false
			m.pid = 0
			m.proc = nil
			m.lastErr = "启动失败: " + err.Error()
			m.mu.Unlock()
			log.Printf("启动子模块 %s 失败: %v", m.def.Key, err)
			if !sleepCtx(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}

		exited := make(chan struct{})
		m.mu.Lock()
		m.pid = cmd.Process.Pid
		m.proc = cmd.Process
		m.ready = false
		m.lastErr = ""
		m.mu.Unlock()

		go func(c *exec.Cmd, ch chan struct{}) {
			err := c.Wait()
			m.mu.Lock()
			m.ready = false
			m.pid = 0
			m.proc = nil
			if err != nil {
				m.lastErr = err.Error()
			}
			m.mu.Unlock()
			close(ch)
			if err != nil && !s.quitting.Load() {
				log.Printf("子模块 %s 已退出: %v", m.def.Key, err)
			}
		}(cmd, exited)

		if s.waitReady(ctx, m, exited) {
			backoff = 500 * time.Millisecond
			attempt = 1
			log.Printf("子模块 %s 已就绪 pid=%d port=%d", m.def.Key, cmd.Process.Pid, m.port)
		}

		select {
		case <-exited:
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil || s.quitting.Load() {
			return
		}
		log.Printf("子模块 %s 即将重启（%s 后）", m.def.Key, backoff)
		if !sleepCtx(ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff)
	}
}

func nextBackoff(d time.Duration) time.Duration {
	d *= 2
	if d > 5*time.Second {
		return 5 * time.Second
	}
	return d
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// waitReady 轮询子模块 /api/health，直到就绪、超时或进程退出。
func (s *Suite) waitReady(ctx context.Context, m *moduleState, exited <-chan struct{}) bool {
	client := &http.Client{
		Timeout:   800 * time.Millisecond,
		Transport: &http.Transport{Proxy: nil},
	}
	healthURL := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(m.port)) + "/api/health"
	deadline := time.Now().Add(15 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return false
		case <-exited:
			return false
		default:
		}
		resp, err := client.Get(healthURL)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				m.setReady(true)
				return true
			}
		}
		if time.Now().After(deadline) {
			m.mu.Lock()
			m.lastErr = "健康检查超时"
			m.mu.Unlock()
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-exited:
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Stop 向所有子模块发送终止信号，超时后强杀整个子进程组。
func (s *Suite) Stop() {
	s.quitting.Store(true)
	for _, m := range s.mods {
		m.mu.RLock()
		p := m.proc
		m.mu.RUnlock()
		_ = terminateProc(p)
	}
	deadline := time.Now().Add(4 * time.Second)
	for _, m := range s.mods {
		for time.Now().Before(deadline) {
			m.mu.RLock()
			alive := m.proc != nil
			m.mu.RUnlock()
			if !alive {
				break
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	for _, m := range s.mods {
		m.mu.RLock()
		p := m.proc
		m.mu.RUnlock()
		if p != nil {
			forceKillProc(p)
		}
	}
	// 给 Wait 收尾一点时间
	time.Sleep(80 * time.Millisecond)
}

// lineLogger 把子进程输出按行加上前缀写到主日志。
type lineLogger struct {
	prefix string
	buf    []byte
	mu     sync.Mutex
}

func (l *lineLogger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	for {
		idx := -1
		for i, b := range l.buf {
			if b == '\n' {
				idx = i
				break
			}
		}
		if idx < 0 {
			break
		}
		line := strings.TrimRight(string(l.buf[:idx]), "\r")
		l.buf = l.buf[idx+1:]
		if strings.TrimSpace(line) != "" {
			log.Print(l.prefix + line)
		}
	}
	if len(l.buf) > 8192 {
		l.buf = l.buf[len(l.buf)-2048:]
	}
	return len(p), nil
}

// extractEmbedded 把内嵌的 gzip 子模块二进制流式解压到目标路径（避免整块读入内存）。
func extractEmbedded(moduleID, dst string) error {
	src, err := embeddedFiles.Open("embed/" + moduleID + ".bin.gz")
	if err != nil {
		return fmt.Errorf("缺少内嵌子模块 %s 的二进制（请使用 build.py 构建）: %w", moduleID, err)
	}
	defer src.Close()
	zr, err := gzip.NewReader(src)
	if err != nil {
		return fmt.Errorf("内嵌子模块 %s 压缩数据损坏: %w", moduleID, err)
	}
	defer zr.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return fmt.Errorf("解包子模块 %s 失败: %w", moduleID, err)
	}
	n, copyErr := io.Copy(out, zr)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return fmt.Errorf("解包子模块 %s 失败: %w", moduleID, copyErr)
		}
		return fmt.Errorf("解包子模块 %s 失败: %w", moduleID, closeErr)
	}
	if n == 0 {
		_ = os.Remove(tmp)
		return fmt.Errorf("内嵌子模块 %s 二进制为空", moduleID)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("解包子模块 %s 失败: %w", moduleID, err)
	}
	return nil
}
