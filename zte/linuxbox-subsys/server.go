package subsys

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"time"
)

//go:embed web
var webAssets embed.FS

// Server 承载子系统管理模块的 HTTP 接口与内嵌前端。
type Server struct {
	cfg     Config
	eng     *Engine
	web     fs.FS
	started time.Time
}

func NewServer(cfg Config, eng *Engine) *Server {
	sub, err := fs.Sub(webAssets, "web")
	if err != nil {
		panic(err)
	}
	return &Server{cfg: cfg, eng: eng, web: sub, started: time.Now()}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// ---- GET ----
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/catalog", s.handleCatalog)
	mux.HandleFunc("GET /api/disks", s.handleDisks)
	mux.HandleFunc("GET /api/list", s.handleList)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/job", s.handleJob)
	mux.HandleFunc("GET /api/log", s.handleLog)
	mux.HandleFunc("GET /api/logs", s.handleLogs)
	mux.HandleFunc("GET /api/logfile", s.handleLogFile)
	mux.HandleFunc("GET /api/backups", s.handleBackups)
	mux.HandleFunc("GET /api/autostart-log", s.handleAutostartLog)

	// ---- POST ----
	posts := []struct {
		path string
		fn   http.HandlerFunc
	}{
		{"/api/install", s.handleInstall},
		{"/api/stop", s.handleStopJob},
		{"/api/start", s.handleStart},
		{"/api/stop-sub", s.handleStopSub},
		{"/api/restart", s.handleRestart},
		{"/api/sub", s.handleSubAdd},
		{"/api/sub-rename", s.handleSubRename},
		{"/api/sub-remove", s.handleSubRemove},
		{"/api/network", s.handleNetwork},
		{"/api/limits", s.handleLimits},
		{"/api/autostart", s.handleAutostartAdd},
		{"/api/autostart-del", s.handleAutostartDel},
		{"/api/autostart-cfg", s.handleAutostartCfg},
		{"/api/autostart-run", s.handleAutostartRun},
		{"/api/autostart-log-clear", s.handleAutostartLogClear},
		{"/api/passwd", s.handlePasswd},
		{"/api/hostname", s.handleHostname},
		{"/api/backup", s.handleBackupCreate},
		{"/api/backup-restore", s.handleBackupRestore},
		{"/api/backup-delete", s.handleBackupDelete},
		{"/api/backup-rename", s.handleBackupRename},
	}
	for _, p := range posts {
		mux.HandleFunc("POST "+p.path, p.fn)
		mux.HandleFunc("GET "+p.path, methodNotAllowed("POST"))
	}
	// 宿主环境修复：GET 查状态、POST 启动修复，路径同时支持两种方法。
	mux.HandleFunc("GET /api/hostfix", s.handleHostFix)
	mux.HandleFunc("POST /api/hostfix", s.handleHostFixStart)

	mux.HandleFunc("GET /", s.handleStatic)
	return s.withLogging(mux)
}

func methodNotAllowed(allow string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", allow)
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "请使用 "+allow+" 方法")
	}
}

// statusWriter 记录响应码（供访问日志使用）。
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		t0 := time.Now()
		next.ServeHTTP(sw, r)
		log.Printf("%s %s -> %d (%s)", r.Method, r.URL.Path, sw.status, time.Since(t0).Round(time.Millisecond))
	})
}

// ---------- JSON / 错误工具 ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": code, "message": msg})
}

func decodeJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("请求体不是合法 JSON：%v", err)
	}
	return nil
}

// writeEngineErr 把引擎错误映射为稳定的 HTTP 状态码与错误码。
func writeEngineErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errBadRequest):
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
	case errors.Is(err, errNotFound):
		writeErr(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, errAlreadyRunning):
		writeErr(w, http.StatusConflict, "already_running", err.Error())
	case errors.Is(err, errJobNotRunning):
		writeErr(w, http.StatusConflict, "not_running", err.Error())
	case errors.Is(err, errBusy):
		writeErr(w, http.StatusConflict, "busy", err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

// normSub 把空子系统参数归一为默认子系统。
func normSub(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return defaultSubID
	}
	return id
}

func queryInt(r *http.Request, key string, def, min, max int) int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	if n < min {
		n = min
	}
	if n > max {
		n = max
	}
	return n
}

// ---------- 基础信息 ----------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            pluginID,
		"name":          pluginName,
		"version":       buildVersion,
		"pluginVersion": s.cfg.PluginVer,
		"arch":          runtime.GOARCH,
		"uptimeS":       int64(time.Since(s.started).Seconds()),
		"running":       s.eng.running(),
	})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	archLabel := s.eng.arch
	if s.eng.cat != nil {
		archLabel = s.eng.cat.ArchLabel
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            pluginID,
		"name":          pluginName,
		"version":       buildVersion,
		"pluginVersion": s.cfg.PluginVer,
		"goos":          runtime.GOOS,
		"goarch":        runtime.GOARCH,
		"arch":          s.eng.arch,
		"arch_label":    archLabel,
		"pid":           os.Getpid(),
		"uid":           os.Getuid(),
		"root":          os.Getuid() == 0,
		"uptimeS":       int64(time.Since(s.started).Seconds()),
		"stateDir":      s.eng.cfg.StateDir,
		"lanIf":         s.cfg.LanIf,
		"dataRoot":      s.cfg.DataRoot,
		"mirror":        s.cfg.Mirror,
		"dhcpTimeout":   s.cfg.DHCPTimeout,
		"autostart":     s.cfg.Autostart,
		"configDir":     s.cfg.ConfigDir,
		"dataDir":       s.cfg.DataDir,
		"pkgDir":        s.cfg.PkgDir,
		"lanIP":         s.cfg.LANIP,
		"hostVersion":   s.cfg.HostVersion,
		"hwTier":        s.cfg.HWTier,
		"storageTier":   s.cfg.StorageTier,
	})
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	m, err := s.eng.catalogJSON()
	if err != nil {
		writeEngineErr(w, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleDisks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.disksData())
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.listData())
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.statusData())
}

// ---------- 宿主环境修复 ----------

func (s *Server) handleHostFix(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hostfix": s.eng.hostFixInfo()})
}

func (s *Server) handleHostFixStart(w http.ResponseWriter, r *http.Request) {
	msg, err := s.eng.startHostFix()
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg, "hostfix": s.eng.hostFixInfo()})
}

// ---------- 详情 / 任务 / 日志 ----------

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	id := normSub(r.URL.Query().Get("sub"))
	m, err := s.eng.infoData(id)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	lines := queryInt(r, "lines", 200, 0, 5000)
	job := s.eng.currentJobState()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"running": s.eng.running(),
		"job":     job,
		"log":     s.eng.JobLog("", lines),
	})
}

func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	sub := strings.TrimSpace(r.URL.Query().Get("sub"))
	lines := queryInt(r, "lines", 200, 0, 5000)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"sub": sub,
		"log": s.eng.JobLog(sub, lines),
	})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	id := normSub(r.URL.Query().Get("sub"))
	srcs, err := s.eng.ListLogSources(id)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	if srcs == nil {
		srcs = []LogSource{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": id, "sources": srcs})
}

func (s *Server) handleLogFile(w http.ResponseWriter, r *http.Request) {
	id := normSub(r.URL.Query().Get("sub"))
	src := strings.TrimSpace(r.URL.Query().Get("src"))
	lines := queryInt(r, "lines", 200, 0, 2000)
	text, err := s.eng.ReadLog(id, src, lines)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": id, "src": src, "content": text})
}

func (s *Server) handleAutostartLog(w http.ResponseWriter, r *http.Request) {
	id := normSub(r.URL.Query().Get("sub"))
	lines := queryInt(r, "lines", 200, 0, 2000)
	if _, err := s.eng.getSub(id); err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": id, "log": s.eng.AutostartLog(id, lines)})
}

// ---------- 安装任务 ----------

func (s *Server) handleInstall(w http.ResponseWriter, r *http.Request) {
	var req InstallRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.StartInstall(req)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg, "running": s.eng.running()})
}

func (s *Server) handleStopJob(w http.ResponseWriter, r *http.Request) {
	msg, err := s.eng.StopJob()
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg, "running": s.eng.running()})
}

// ---------- 子系统启停 ----------

type subIDRequest struct {
	Sub string `json:"sub"`
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	var req subIDRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.StartSubsystem(normSub(req.Sub))
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": msg})
}

func (s *Server) handleStopSub(w http.ResponseWriter, r *http.Request) {
	var req subIDRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.StopSubsystem(normSub(req.Sub))
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": msg})
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	var req subIDRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.RestartSubsystem(normSub(req.Sub))
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": msg})
}

// ---------- 子系统增删改 ----------

type subAddRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleSubAdd(w http.ResponseWriter, r *http.Request) {
	var req subAddRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	sub, err := s.eng.AddSubsystem(req.Name)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "sub": sub, "id": sub.ID,
		"message": "已添加子系统「" + sub.Name + "」",
	})
}

type subRenameRequest struct {
	Sub  string `json:"sub"`
	Name string `json:"name"`
}

func (s *Server) handleSubRename(w http.ResponseWriter, r *http.Request) {
	var req subRenameRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	sub, err := s.eng.RenameSubsystem(normSub(req.Sub), req.Name)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "sub": sub, "id": sub.ID,
		"message": "已重命名为「" + sub.Name + "」",
	})
}

type subRemoveRequest struct {
	Sub      string `json:"sub"`
	KeepData bool   `json:"keep_data"`
}

func (s *Server) handleSubRemove(w http.ResponseWriter, r *http.Request) {
	var req subRemoveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.RemoveSubsystem(normSub(req.Sub), req.KeepData)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

// ---------- 网络 / 限制 / 主机名 / 密码 ----------

type networkRequest struct {
	Sub  string `json:"sub"`
	Mode string `json:"mode"`
	IP   string `json:"ip"`
	GW   string `json:"gw"`
	DNS  string `json:"dns"`
}

func (s *Server) handleNetwork(w http.ResponseWriter, r *http.Request) {
	var req networkRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.SetNetwork(normSub(req.Sub), req.Mode, req.IP, req.GW, req.DNS)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": msg})
}

type limitsRequest struct {
	Sub    string `json:"sub"`
	MemMB  int    `json:"mem_mb"`
	CPUPct int    `json:"cpu_pct"`
}

func (s *Server) handleLimits(w http.ResponseWriter, r *http.Request) {
	var req limitsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	info, err := s.eng.SetLimits(normSub(req.Sub), req.MemMB, req.CPUPct)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "sub": normSub(req.Sub), "limits": info,
		"message": fmt.Sprintf("资源限制已保存：内存 %s，CPU %s", fmtLimitMem(info.MemMB), fmtLimitCPU(info.CPUPct)),
	})
}

func fmtLimitMem(mb int) string {
	if mb <= 0 {
		return "不限"
	}
	return strconv.Itoa(mb) + " MB"
}

func fmtLimitCPU(pct int) string {
	if pct <= 0 {
		return "不限"
	}
	return strconv.Itoa(pct) + "%"
}

type hostnameRequest struct {
	Sub      string `json:"sub"`
	Hostname string `json:"hostname"`
}

func (s *Server) handleHostname(w http.ResponseWriter, r *http.Request) {
	var req hostnameRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.SetHostname(normSub(req.Sub), req.Hostname)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": msg})
}

type passwdRequest struct {
	Sub      string `json:"sub"`
	Password string `json:"password"`
}

func (s *Server) handlePasswd(w http.ResponseWriter, r *http.Request) {
	var req passwdRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.SetPassword(normSub(req.Sub), req.Password)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": msg})
}

// ---------- 自启项 ----------

type autostartAddRequest struct {
	Sub       string `json:"sub"`
	Name      string `json:"name"`
	Cmd       string `json:"cmd"`
	Net       string `json:"net"`
	Port      string `json:"port"`
	Keepalive bool   `json:"keepalive"`
}

func (s *Server) handleAutostartAdd(w http.ResponseWriter, r *http.Request) {
	var req autostartAddRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	it, err := s.eng.AutostartAdd(normSub(req.Sub), AutostartItem{
		Name: req.Name, Cmd: req.Cmd, Net: req.Net, Port: req.Port, Keepalive: req.Keepalive,
	})
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "sub": normSub(req.Sub), "item": it,
		"message": "已添加自启项「" + it.Name + "」",
	})
}

type autostartDelRequest struct {
	Sub  string `json:"sub"`
	Name string `json:"name"`
}

func (s *Server) handleAutostartDel(w http.ResponseWriter, r *http.Request) {
	var req autostartDelRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.eng.AutostartDel(normSub(req.Sub), req.Name); err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": "已删除自启项「" + strings.TrimSpace(req.Name) + "」"})
}

type autostartCfgRequest struct {
	Sub        string `json:"sub"`
	TimeoutS   int    `json:"timeout_s"`
	MaxRestart int    `json:"max_restart"`
}

func (s *Server) handleAutostartCfg(w http.ResponseWriter, r *http.Request) {
	var req autostartCfgRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.SetAutostartCfg(normSub(req.Sub), req.TimeoutS, req.MaxRestart)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": msg})
}

type autostartRunRequest struct {
	Sub  string `json:"sub"`
	Name string `json:"name"`
}

func (s *Server) handleAutostartRun(w http.ResponseWriter, r *http.Request) {
	var req autostartRunRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.RunAutostart(normSub(req.Sub), strings.TrimSpace(req.Name))
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": msg})
}

func (s *Server) handleAutostartLogClear(w http.ResponseWriter, r *http.Request) {
	var req subIDRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.eng.AutostartLogClear(normSub(req.Sub)); err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": "已清空自启日志"})
}

// ---------- 备份 ----------

func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	id := normSub(r.URL.Query().Get("sub"))
	list, err := s.eng.ListBackups(id)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	if list == nil {
		list = []BackupItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": id, "backups": list})
}

type backupRequest struct {
	Sub  string `json:"sub"`
	Name string `json:"name"`
}

func (s *Server) handleBackupCreate(w http.ResponseWriter, r *http.Request) {
	var req backupRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	it, err := s.eng.CreateBackup(normSub(req.Sub), req.Name)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "sub": normSub(req.Sub), "backup": it,
		"message": "已创建备份 " + it.Name,
	})
}

type backupRestoreRequest struct {
	Sub   string `json:"sub"`
	Name  string `json:"name"`
	Force bool   `json:"force"`
}

func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	var req backupRestoreRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg, err := s.eng.RestoreBackup(normSub(req.Sub), req.Name, req.Force)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": msg})
}

type backupDeleteRequest struct {
	Sub   string   `json:"sub"`
	Names []string `json:"names"`
}

func (s *Server) handleBackupDelete(w http.ResponseWriter, r *http.Request) {
	var req backupDeleteRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	deleted, err := s.eng.DeleteBackups(normSub(req.Sub), req.Names)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "sub": normSub(req.Sub), "deleted": deleted,
		"message": fmt.Sprintf("已删除 %d 个备份", len(deleted)),
	})
}

type backupRenameRequest struct {
	Sub  string `json:"sub"`
	Old  string `json:"old"`
	New  string `json:"new"`
	Name string `json:"name"`
}

func (s *Server) handleBackupRename(w http.ResponseWriter, r *http.Request) {
	var req backupRenameRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	oldName := strings.TrimSpace(req.Old)
	if oldName == "" {
		oldName = strings.TrimSpace(req.Name)
	}
	msg, err := s.eng.RenameBackup(normSub(req.Sub), oldName, req.New)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": normSub(req.Sub), "message": msg})
}

// ---------- 静态资源 ----------

var staticContentTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "application/javascript; charset=utf-8",
	".svg":  "image/svg+xml",
	".txt":  "text/plain; charset=utf-8",
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeErr(w, http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	p := path.Clean("/" + r.URL.Path)
	if p == "/" {
		p = "/index.html"
	}
	name := strings.TrimPrefix(p, "/")
	data, err := fs.ReadFile(s.web, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ext := strings.ToLower(path.Ext(name))
	ctype, ok := staticContentTypes[ext]
	if !ok {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ext == ".html" || ext == ".js" || ext == ".css" || ext == ".svg" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	_, _ = w.Write(data)
}
