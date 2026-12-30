package jobs

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	pathpkg "path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed web
var webAssets embed.FS

// Server 承载插件的 HTTP 接口与内嵌前端。
type Server struct {
	cfg     Config
	store   *Store
	web     fs.FS
	started time.Time
}

func NewServer(cfg Config, store *Store) *Server {
	sub, err := fs.Sub(webAssets, "web")
	if err != nil {
		panic(err)
	}
	return &Server{cfg: cfg, store: store, web: sub, started: time.Now()}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/jobs", s.handleJobs)
	mux.HandleFunc("POST /api/jobs", s.handleCreateJob)
	mux.HandleFunc("PUT /api/jobs/{id}", s.handleUpdateJob)
	mux.HandleFunc("DELETE /api/jobs/{id}", s.handleDeleteJob)
	mux.HandleFunc("POST /api/jobs/{id}/run", s.handleRunJob)
	mux.HandleFunc("GET /api/runs", s.handleRuns)
	mux.HandleFunc("GET /", s.handleStatic)
	return s.withLogging(mux)
}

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

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	return json.NewDecoder(r.Body).Decode(dst)
}

// ---------- 任务输入校验 ----------

type jobInput struct {
	Name     string   `json:"name"`
	Enabled  *bool    `json:"enabled"`
	Schedule Schedule `json:"schedule"`
	Action   Action   `json:"action"`
}

type inputError struct {
	code string
	msg  string
}

func (e *inputError) Error() string { return e.msg }

// buildJob 校验并规范化创建/更新任务的输入。
func (s *Server) buildJob(in jobInput) (Job, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Job{}, &inputError{"bad_name", "任务名称不能为空"}
	}
	if utf8.RuneCountInString(name) > maxActionNameLen {
		return Job{}, &inputError{"bad_name", fmt.Sprintf("任务名称最多 %d 个字符", maxActionNameLen)}
	}
	if strings.ContainsAny(name, "\r\n\t") {
		return Job{}, &inputError{"bad_name", "任务名称不能包含换行或制表符"}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	sched := in.Schedule
	if err := normalizeSchedule(&sched); err != nil {
		return Job{}, &inputError{"bad_schedule", err.Error()}
	}
	act := in.Action
	if err := normalizeAction(&act, s.cfg); err != nil {
		return Job{}, &inputError{"bad_action", err.Error()}
	}
	return Job{Name: name, Enabled: enabled, Schedule: sched, Action: act}, nil
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            pluginID,
		"version":       buildVersion,
		"pluginVersion": s.cfg.PluginVer,
		"arch":          runtime.GOARCH,
		"uptimeS":       int64(time.Since(s.started).Seconds()),
	})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	now := s.store.now()
	tzName, tzOff := now.Zone()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            pluginID,
		"version":       buildVersion,
		"pluginVersion": s.cfg.PluginVer,
		"arch":          runtime.GOARCH,
		"goos":          runtime.GOOS,
		"now":           now,
		"timezone": map[string]any{
			"name":   tzName,
			"offset": tzOff,
		},
		"scheduler": map[string]any{
			"enabled":   s.cfg.Enabled,
			"startedAt": s.store.started,
		},
		"config": map[string]any{
			"enabled":         s.cfg.Enabled,
			"defaultTimeoutS": s.cfg.DefaultTimeoutS,
			"backupDir":       filepath.ToSlash(effectiveBackupDir(s.cfg)),
			"backupDirCustom": s.cfg.BackupDir != "",
		},
		"dirs": map[string]any{
			"dataDir":    filepath.ToSlash(effectiveDataDir(s.cfg)),
			"pkgDir":     filepath.ToSlash(s.cfg.PkgDir),
			"configDir":  filepath.ToSlash(s.cfg.ConfigDir),
			"runtimeDir": filepath.ToSlash(s.cfg.RuntimeDir),
			"usbDir":     filepath.ToSlash(s.cfg.USBDir),
			"usbDataDir": filepath.ToSlash(s.cfg.USBDataDir),
		},
		"env": map[string]any{
			"lanIP":       s.cfg.LANIP,
			"hwTier":      s.cfg.HWTier,
			"storageTier": s.cfg.StorageTier,
			"hostVersion": s.cfg.HostVersion,
		},
	})
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	jobs := s.store.JobViews()
	if jobs == nil {
		jobs = []Job{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"now":   s.store.now(),
		"jobs":  jobs,
		"total": len(jobs),
	})
}

func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	var in jobInput
	if err := decodeJSON(w, r, &in, 32<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法的 JSON")
		return
	}
	job, err := s.buildJob(in)
	if err != nil {
		var ie *inputError
		if errors.As(err, &ie) {
			writeErr(w, http.StatusBadRequest, ie.code, ie.msg)
			return
		}
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	created, err := s.store.Create(job)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "save_failed", "保存任务失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "job": created})
}

func (s *Server) handleUpdateJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in jobInput
	if err := decodeJSON(w, r, &in, 32<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法的 JSON")
		return
	}
	job, err := s.buildJob(in)
	if err != nil {
		var ie *inputError
		if errors.As(err, &ie) {
			writeErr(w, http.StatusBadRequest, ie.code, ie.msg)
			return
		}
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	updated, err := s.store.Update(id, job)
	if err != nil {
		if errors.Is(err, ErrJobNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "任务不存在")
			return
		}
		writeErr(w, http.StatusInternalServerError, "save_failed", "保存任务失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job": updated})
}

func (s *Server) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.Delete(id); err != nil {
		if errors.Is(err, ErrJobNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "任务不存在")
			return
		}
		writeErr(w, http.StatusInternalServerError, "delete_failed", "删除任务失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRunJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.StartJob(id); err != nil {
		switch {
		case errors.Is(err, ErrJobNotFound):
			writeErr(w, http.StatusNotFound, "not_found", "任务不存在")
		case errors.Is(err, ErrAlreadyRunning):
			writeErr(w, http.StatusConflict, "running", "任务正在运行中，请等待本次执行结束")
		default:
			writeErr(w, http.StatusInternalServerError, "run_failed", "启动任务失败："+err.Error())
		}
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "started": true, "id": id})
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	jobID := strings.TrimSpace(q.Get("job"))
	limit := 50
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 200 {
		limit = 200
	}
	runs := s.store.Runs(jobID, limit)
	if runs == nil {
		runs = []Run{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"now":   s.store.now(),
		"runs":  runs,
		"count": len(runs),
	})
}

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
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}
