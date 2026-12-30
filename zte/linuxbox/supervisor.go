package main

import (
	"context"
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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HWYWL/LinuxBox/zte/linuxbox-dashboard"
	"github.com/HWYWL/LinuxBox/zte/linuxbox-filemgr"
	"github.com/HWYWL/LinuxBox/zte/linuxbox-jobs"
	"github.com/HWYWL/LinuxBox/zte/linuxbox-runtime"
	"github.com/HWYWL/LinuxBox/zte/linuxbox-subsys"
	"github.com/HWYWL/LinuxBox/zte/linuxbox-terminal"
)

// moduleDef 描述一个内嵌子模块：URL 前缀即 Key（/overview/、/files/、/terminal/、/jobs/、/env/、/subsys/）。
type moduleDef struct {
	Key   string
	ID    string
	Label string
}

// moduleDefs 顺序即顶部导航顺序。
var moduleDefs = []moduleDef{
	{Key: "overview", ID: "linuxbox-dashboard", Label: "概览"},
	{Key: "files", ID: "linuxbox-filemgr", Label: "文件管理"},
	{Key: "terminal", ID: "linuxbox-terminal", Label: "终端"},
	{Key: "jobs", ID: "linuxbox-jobs", Label: "定时任务"},
	{Key: "env", ID: "linuxbox-runtime", Label: "运行环境"},
	{Key: "subsys", ID: "linuxbox-subsys", Label: "子系统"},
}

// moduleRunner 是子模块进程内入口：读取按模块隔离的环境、启动 HTTP 服务并阻塞到 ctx 取消。
type moduleRunner func(ctx context.Context, getenv func(string) string) error

// defaultModuleRunners 把六个子模块的 Serve 链接进主进程，单进程内直接调用（不再派生可执行文件）。
var defaultModuleRunners = map[string]moduleRunner{
	"overview": dashboard.Serve,
	"files":    filemgr.Serve,
	"terminal": terminal.Serve,
	"jobs":     jobs.Serve,
	"env":      runtimeenv.Serve,
	"subsys":   subsys.Serve,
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

// moduleState 保存单个子模块的回环端口、就绪状态与反代。
type moduleState struct {
	def moduleDef

	mu       sync.RWMutex
	port     int
	ready    bool
	restarts int
	lastErr  string
	proxy    *httputil.ReverseProxy
	cancel   context.CancelFunc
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
	pid := 0
	if m.ready {
		// 单进程合并后六个子模块与主进程共享同一个 PID。
		pid = os.Getpid()
	}
	return moduleStatus{
		Key:      m.def.Key,
		ID:       m.def.ID,
		Label:    m.def.Label,
		Prefix:   "/" + m.def.Key + "/",
		Ready:    m.ready,
		PID:      pid,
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

// Suite 是 linuxbox 主进程：六个子模块以独立 HTTP 服务运行在同一进程内，
// 由 Suite 负责分发配置、分配回环端口、看护各自的生命周期、聚合健康状态并做同源反代。
type Suite struct {
	cfg      Config
	started  time.Time
	mods     []*moduleState
	byKey    map[string]*moduleState
	runners  map[string]moduleRunner
	gateWait time.Duration
	quitting atomic.Bool

	mu        sync.Mutex
	cancelRun context.CancelFunc
	wg        sync.WaitGroup
}

// NewSuite 构造主进程对象（尚未启动子模块）。
func NewSuite(cfg Config) *Suite {
	s := &Suite{
		cfg:     cfg,
		byKey:   map[string]*moduleState{},
		runners: map[string]moduleRunner{},
	}
	for k, r := range defaultModuleRunners {
		s.runners[k] = r
	}
	for _, d := range moduleDefs {
		m := &moduleState{def: d}
		s.mods = append(s.mods, m)
		s.byKey[d.Key] = m
	}
	return s
}

// Prepare 拆分配置、分配回环端口与反代。必须在 Run 与 Handler 之前调用。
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

	for _, m := range s.mods {
		port, err := freeLoopbackPort()
		if err != nil {
			return fmt.Errorf("分配子模块端口失败: %w", err)
		}
		m.port = port
		m.proxy = newModuleProxy(port)
	}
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

// moduleEnvMap 构造子模块的宿主环境覆盖表：独立子目录、指定回环端口并透传宿主环境。
// 单进程模式下各模块共用进程环境，因此由该表按模块隔离 RPKG_* 与监听地址。
func (s *Suite) moduleEnvMap(m *moduleState) map[string]string {
	return map[string]string{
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
	}
}

// moduleEnv 返回供子模块读取环境的 getenv：优先取模块覆盖表，其余回落到进程环境。
func (s *Suite) moduleEnv(m *moduleState) func(string) string {
	overlay := s.moduleEnvMap(m)
	return func(k string) string {
		if v, ok := overlay[k]; ok {
			return v
		}
		return os.Getenv(k)
	}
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

// Run 在进程内启动并看护所有子模块，直到 ctx 取消或 Stop 被调用。
func (s *Suite) Run(ctx context.Context) {
	runCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.cancelRun = cancel
	s.mu.Unlock()
	for _, m := range s.mods {
		m := m
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.watch(runCtx, m)
		}()
	}
}

// watch 看护单个子模块：调用其 Serve，服务异常退出或 panic 后按退避自动重启，并在回到就绪时更新状态。
func (s *Suite) watch(ctx context.Context, m *moduleState) {
	runner := s.runners[m.def.Key]
	backoff := 500 * time.Millisecond
	attempt := 0
	for {
		if ctx.Err() != nil || s.quitting.Load() {
			return
		}
		if runner == nil {
			m.mu.Lock()
			m.lastErr = "未注册模块入口"
			m.mu.Unlock()
			return
		}
		if attempt > 0 {
			m.mu.Lock()
			m.restarts++
			m.mu.Unlock()
		}
		attempt++

		runCtx, cancel := context.WithCancel(ctx)
		m.mu.Lock()
		m.ready = false
		m.lastErr = ""
		m.cancel = cancel
		m.mu.Unlock()

		errCh := make(chan error, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			var err error
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("模块 panic: %v", r)
				}
				errCh <- err
			}()
			err = runner(runCtx, s.moduleEnv(m))
		}()

		if s.waitReady(runCtx, m, done) {
			backoff = 500 * time.Millisecond
			attempt = 1
			log.Printf("子模块 %s 已就绪 pid=%d port=%d", m.def.Key, os.Getpid(), m.port)
		}

		var runErr error
		select {
		case <-done:
			runErr = <-errCh
		case <-ctx.Done():
			cancel()
			select {
			case <-done:
				runErr = <-errCh
			case <-time.After(6 * time.Second):
				runErr = fmt.Errorf("停止超时")
			}
		}
		cancel()

		m.mu.Lock()
		m.ready = false
		m.cancel = nil
		if runErr != nil {
			m.lastErr = runErr.Error()
		} else if ctx.Err() == nil && !s.quitting.Load() {
			m.lastErr = "模块已退出"
		}
		m.mu.Unlock()

		if ctx.Err() != nil || s.quitting.Load() {
			return
		}
		if runErr != nil {
			log.Printf("子模块 %s 已退出: %v", m.def.Key, runErr)
		} else {
			log.Printf("子模块 %s 已退出", m.def.Key)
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

// waitReady 轮询子模块 /api/health，直到就绪、超时或模块退出。
func (s *Suite) waitReady(ctx context.Context, m *moduleState, done <-chan struct{}) bool {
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
		case <-done:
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
		case <-done:
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Stop 通知所有子模块优雅退出并等待其收尾（各模块 HTTP 服务与后台任务在 Serve 返回前完成清理）。
func (s *Suite) Stop() {
	s.quitting.Store(true)
	s.mu.Lock()
	cancel := s.cancelRun
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	waited := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(waited)
	}()
	select {
	case <-waited:
	case <-time.After(8 * time.Second):
		log.Printf("等待子模块停止超时")
	}
}
