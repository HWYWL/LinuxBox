package runtimeenv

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
	"strings"
	"time"
)

//go:embed web
var webAssets embed.FS

// Server 承载运行环境安装器的 HTTP 接口与内嵌前端。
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
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/detect", s.handleDetect)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/log", s.handleLog)
	mux.HandleFunc("POST /api/install", s.handleInstall)
	mux.HandleFunc("GET /api/install", methodNotAllowed("POST"))
	mux.HandleFunc("POST /api/stop", s.handleStop)
	mux.HandleFunc("GET /api/stop", methodNotAllowed("POST"))
	mux.HandleFunc("POST /api/uninstall", s.handleUninstall)
	mux.HandleFunc("GET /api/uninstall", methodNotAllowed("POST"))
	mux.HandleFunc("POST /api/version", s.handleVersion)
	mux.HandleFunc("GET /api/version", methodNotAllowed("POST"))
	mux.HandleFunc("POST /api/mirror", s.handleMirror)
	mux.HandleFunc("GET /api/mirror", methodNotAllowed("POST"))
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

func decodeJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("请求体不是合法 JSON：%v", err)
	}
	return nil
}

// validTarget 校验界面提交的安装基准目录（避免把根目录或系统目录当成安装目录）。
func validTarget(p string) error {
	p = strings.TrimSpace(p)
	if p == "" {
		return errors.New("缺少安装目录")
	}
	if len(p) > 512 {
		return errors.New("安装目录过长")
	}
	if !strings.HasPrefix(p, "/") {
		return errors.New("安装目录必须是绝对路径")
	}
	c := path.Clean(p)
	if c == "/" {
		return errors.New("安装目录不能是根目录")
	}
	segs := strings.Split(strings.TrimPrefix(c, "/"), "/")
	if len(segs) < 2 {
		return errors.New("安装目录需为挂载点下的子目录（如 /mnt/data/dev-env）")
	}
	switch segs[0] {
	case "bin", "sbin", "usr", "etc", "lib", "lib64", "dev", "proc", "sys", "tmp", "var", "root", "boot", "rom", "overlay":
		return errors.New("不能安装到系统目录：" + c)
	}
	return nil
}

// ---------- 接口 ----------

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
	snap := s.eng.settingsSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            pluginID,
		"name":          pluginName,
		"version":       buildVersion,
		"pluginVersion": s.cfg.PluginVer,
		"goos":          runtime.GOOS,
		"goarch":        runtime.GOARCH,
		"arch":          s.eng.arch,
		"pid":           os.Getpid(),
		"uid":           os.Getuid(),
		"root":          os.Getuid() == 0,
		"uptimeS":       int64(time.Since(s.started).Seconds()),
		"stateDir":      s.eng.stateDir,
		"targetDir":     s.cfg.TargetDir,
		"mirror":        s.eng.effectiveMirror(snap),
		"mode":          s.eng.effectiveMode(snap),
		"systemLinks":   s.cfg.SystemLinks,
		"configDir":     s.cfg.ConfigDir,
		"dataDir":       s.cfg.DataDir,
		"lanIP":         s.cfg.LANIP,
		"hostVersion":   s.cfg.HostVersion,
		"hwTier":        s.cfg.HWTier,
		"storageTier":   s.cfg.StorageTier,
	})
}

func (s *Server) handleDetect(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.detectData())
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.statusData())
}

func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.eng.JobLog())
}

type installRequest struct {
	Target string   `json:"target"`
	Comps  []string `json:"comps"`
	Mode   string   `json:"mode"`
}

func (s *Server) handleInstall(w http.ResponseWriter, r *http.Request) {
	var req installRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := validTarget(req.Target); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_target", err.Error())
		return
	}
	msg, err := s.eng.StartJob(strings.TrimSpace(req.Target), req.Comps, req.Mode)
	if err != nil {
		if errors.Is(err, errAlreadyRunning) {
			writeErr(w, http.StatusConflict, "already_running", err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg, "running": s.eng.running()})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	msg, err := s.eng.StopJob()
	if err != nil {
		if errors.Is(err, errNotRunning) {
			writeErr(w, http.StatusConflict, "not_running", err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, "stop_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg, "running": s.eng.running()})
}

type compRequest struct {
	Comp string `json:"comp"`
}

func (s *Server) handleUninstall(w http.ResponseWriter, r *http.Request) {
	var req compRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	req.Comp = strings.TrimSpace(req.Comp)
	if err := s.eng.Uninstall(req.Comp); err != nil {
		if s.eng.running() {
			writeErr(w, http.StatusConflict, "busy", err.Error())
			return
		}
		if strings.HasPrefix(err.Error(), "未知组件") {
			writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, "uninstall_failed", err.Error())
		return
	}
	title := req.Comp
	if c := s.eng.catalog.Get(req.Comp); c != nil {
		title = c.Title
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "已卸载 " + title, "comp": req.Comp})
}

type versionRequest struct {
	Comp string `json:"comp"`
	Key  string `json:"key"`
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	var req versionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	opt, err := s.eng.SetVersion(strings.TrimSpace(req.Comp), strings.TrimSpace(req.Key))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"comp":    req.Comp,
		"v":       opt.Key,
		"ver":     opt.Ver,
		"size":    opt.SizeMB,
		"message": fmt.Sprintf("已选择 %s %s", req.Comp, opt.Ver),
	})
}

type mirrorRequest struct {
	Mirror string `json:"mirror"`
}

func (s *Server) handleMirror(w http.ResponseWriter, r *http.Request) {
	var req mirrorRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	v, err := s.eng.SetMirror(req.Mirror)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	msg := "下载源已保存"
	if v == "" {
		msg = "已清除自定义下载源，使用默认源"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mirror": v, "message": msg})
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
