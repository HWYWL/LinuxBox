package terminal

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	pathpkg "path"
	"runtime"
	"strconv"
	"strings"
	"time"
)

//go:embed web
var webAssets embed.FS

// Server 承载插件的 HTTP 接口、WebSocket 终端与内嵌前端。
type Server struct {
	cfg          Config
	mgr          *Manager
	web          fs.FS
	shells       []string
	defaultShell string
	started      time.Time
}

func NewServer(cfg Config, mgr *Manager) *Server {
	sub, err := fs.Sub(webAssets, "web")
	if err != nil {
		panic(err)
	}
	shells := buildShellList(cfg)
	return &Server{
		cfg:          cfg,
		mgr:          mgr,
		web:          sub,
		shells:       shells,
		defaultShell: defaultShellPath(cfg, shells),
		started:      time.Now(),
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/sessions", s.handleSessions)
	mux.HandleFunc("DELETE /api/sessions/{id}", s.handleKillSession)
	mux.HandleFunc("GET /api/ws", s.handleWS)
	mux.HandleFunc("GET /", s.handleStatic)
	return s.withLogging(mux)
}

// statusWriter 记录响应码；WebSocket 路由跳过包装以保留 http.Hijacker 能力。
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
		if r.URL.Path == "/api/health" || r.URL.Path == "/api/ws" {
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
		"ok":             true,
		"id":             pluginID,
		"version":        buildVersion,
		"pluginVersion":  s.cfg.PluginVer,
		"arch":           runtime.GOARCH,
		"uptimeS":        int64(time.Since(s.started).Seconds()),
		"enabled":        s.cfg.Enabled,
		"activeSessions": s.mgr.Count(),
		"maxSessions":    s.cfg.MaxSessions,
	})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	hostname, _ := osHostname()
	uid := osGetuid()
	sessions := s.mgr.List()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            pluginID,
		"version":       buildVersion,
		"pluginVersion": s.cfg.PluginVer,
		"goos":          runtime.GOOS,
		"goarch":        runtime.GOARCH,
		"hostname":      hostname,
		"pid":           osGetpid(),
		"uid":           uid,
		"root":          uid == 0,
		"pty":           ptySupported(),
		"enabled":       s.cfg.Enabled,
		"shells":        s.shells,
		"defaultShell":  s.defaultShell,
		"maxSessions":   s.cfg.MaxSessions,
		"idleTimeoutS":  s.cfg.IdleTimeoutS,
		"fontSize":      s.cfg.FontSize,
		"scrollback":    s.cfg.Scrollback,
		"sessions":      sessions,
		"uptimeS":       int64(time.Since(s.started).Seconds()),
		"hostVersion":   s.cfg.HostVersion,
		"hwTier":        s.cfg.HWTier,
		"storageTier":   s.cfg.StorageTier,
		"lanIP":         s.cfg.LANIP,
	})
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"enabled":      s.cfg.Enabled,
		"maxSessions":  s.cfg.MaxSessions,
		"idleTimeoutS": s.cfg.IdleTimeoutS,
		"count":        s.mgr.Count(),
		"sessions":     s.mgr.List(),
	})
}

func (s *Server) handleKillSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess := s.mgr.Get(id)
	if sess == nil {
		writeErr(w, http.StatusNotFound, "not_found", "会话不存在或已结束")
		return
	}
	sess.shutdown("killed", "会话已被管理员终止")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Enabled {
		writeErr(w, http.StatusServiceUnavailable, "disabled", "Web 终端已在插件设置中停用")
		return
	}
	if !originAllowed(r) {
		writeErr(w, http.StatusForbidden, "bad_origin", "请求来源不匹配")
		return
	}
	if !ptySupported() {
		writeErr(w, http.StatusNotImplemented, "unsupported", "当前平台不支持 PTY（仅 Linux 设备可用）")
		return
	}
	shellPath := s.defaultShell
	if req := strings.TrimSpace(r.URL.Query().Get("shell")); req != "" {
		p, ok := matchShell(req, s.shells)
		if !ok {
			writeErr(w, http.StatusBadRequest, "bad_shell", "不支持的 Shell："+req)
			return
		}
		shellPath = p
	}
	if shellPath == "" {
		writeErr(w, http.StatusServiceUnavailable, "no_shell", "未找到可用的 Shell")
		return
	}
	if s.mgr.Count() >= s.cfg.MaxSessions {
		writeErr(w, http.StatusTooManyRequests, "too_many", fmt.Sprintf("并发终端会话已达上限（%d），请先关闭空闲标签页", s.cfg.MaxSessions))
		return
	}
	cols, rows := querySize(r)

	ws, err := upgradeWS(w, r)
	if err != nil {
		log.Printf("WebSocket 升级失败 path=%s: %v", r.URL.Path, err)
		return
	}
	sess, err := s.mgr.Create(ws, shellPath, cols, rows)
	if err != nil {
		code, msg := "spawn_failed", "启动终端会话失败："+err.Error()
		if errors.Is(err, errTooManySessions) {
			code = "too_many"
			msg = fmt.Sprintf("并发终端会话已达上限（%d），请先关闭空闲标签页", s.cfg.MaxSessions)
		}
		log.Printf("创建终端会话失败: %v", err)
		_ = ws.WriteJSON(map[string]any{"type": "error", "code": code, "message": msg})
		ws.CloseWith(1013, code)
		return
	}
	sess.Run()
}

// originAllowed 校验浏览器来源：ZTEPlus 反代会把 Origin 重写为后端自身地址（与 Host 一致），
// 因此同源页面正常通过，跨站页面（Origin 主机不匹配）被拒绝；无 Origin 的非浏览器客户端放行。
func originAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func querySize(r *http.Request) (int, int) {
	q := r.URL.Query()
	cols, rows := defaultCols, defaultRows
	if v, err := strconv.Atoi(q.Get("cols")); err == nil && v > 0 {
		cols = clampInt(v, minCols, maxCols)
	}
	if v, err := strconv.Atoi(q.Get("rows")); err == nil && v > 0 {
		rows = clampInt(v, minRows, maxRows)
	}
	return cols, rows
}

// ---------- 静态资源 ----------

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeErr(w, http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	name := strings.TrimPrefix(pathpkg.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	data, err := fs.ReadFile(s.web, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(name, ".html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
	case strings.HasSuffix(name, ".svg"):
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "no-cache")
	case strings.HasSuffix(name, ".txt"):
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}
