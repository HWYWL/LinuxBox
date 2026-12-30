package dashboard

import (
	"embed"
	"encoding/json"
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

// Server 承载概览页的 HTTP 接口与内嵌前端。
type Server struct {
	cfg       Config
	col       *Collector
	web       fs.FS
	started   time.Time
	formatter *formatManager
}

func NewServer(cfg Config, col *Collector) *Server {
	sub, err := fs.Sub(webAssets, "web")
	if err != nil {
		panic(err)
	}
	return &Server{cfg: cfg, col: col, web: sub, started: time.Now(), formatter: newFormatManager()}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/overview", s.handleOverview)
	mux.HandleFunc("POST /api/refresh", s.handleRefresh)
	mux.HandleFunc("GET /api/refresh", s.handleRefreshMethodNotAllowed)
	mux.HandleFunc("POST /api/format", s.handleFormat)
	mux.HandleFunc("GET /api/format", methodNotAllowedFormat)
	mux.HandleFunc("GET /api/format/status", s.handleFormatStatus)
	mux.HandleFunc("GET /", s.handleStatic)
	return s.withLogging(mux)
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

// ---------- JSON 工具 ----------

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

// ---------- 接口 ----------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            pluginID,
		"version":       buildVersion,
		"pluginVersion": s.cfg.PluginVer,
		"arch":          runtime.GOARCH,
		"uptimeS":       int64(time.Since(s.started).Seconds()),
		"supported":     s.col.Supported(),
	})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	info := s.col.Info()
	hostname := info.Hostname
	if hostname == "" {
		hostname, _ = os.Hostname()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"id":             pluginID,
		"version":        buildVersion,
		"pluginVersion":  s.cfg.PluginVer,
		"goos":           runtime.GOOS,
		"goarch":         runtime.GOARCH,
		"hostname":       hostname,
		"pid":            os.Getpid(),
		"uid":            os.Getuid(),
		"root":           os.Getuid() == 0,
		"supported":      s.col.Supported(),
		"uptimeS":        int64(time.Since(s.started).Seconds()),
		"intervalS":      s.cfg.RefreshIntervalS,
		"historyPoints":  s.cfg.HistoryPoints,
		"tempWarnC":      s.cfg.TempWarnC,
		"showAllPlugins": s.cfg.ShowAllPlugins,
		"lanIP":          s.cfg.LANIP,
		"hostVersion":    s.cfg.HostVersion,
		"hwTier":         s.cfg.HWTier,
		"storageTier":    s.cfg.StorageTier,
		"static":         info,
		"thresholds": map[string]any{
			"cpuWarnPct":  90,
			"memWarnPct":  85,
			"diskWarnPct": 90,
			"tempWarnC":   s.cfg.TempWarnC,
		},
	})
}

// pointsQuery 解析 ?points=，缺省/非法时返回 0（由 Collector 取配置上限）。
func pointsQuery(r *http.Request) int {
	v := strings.TrimSpace(r.URL.Query().Get("points"))
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func (s *Server) writeOverview(w http.ResponseWriter, points int) {
	snap, hist := s.col.Overview(points)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"time":          time.Now().UnixMilli(),
		"pluginVersion": s.cfg.PluginVer,
		"intervalS":     s.cfg.RefreshIntervalS,
		"historyMax":    s.cfg.HistoryPoints,
		"snapshot":      snap,
		"history":       hist,
	})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	s.writeOverview(w, pointsQuery(r))
}

func (s *Server) handleRefreshMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "POST")
	writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "请使用 POST /api/refresh")
}

// handleRefresh 立即采样一次并返回最新概览。
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	s.col.Sample()
	s.writeOverview(w, pointsQuery(r))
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

func methodNotAllowedFormat(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "POST")
	writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "请使用 POST /api/format")
}
