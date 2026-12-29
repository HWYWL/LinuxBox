package main

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path"
	"runtime"
	"strings"
	"time"
)

//go:embed web
var webAssets embed.FS

func (s *Suite) uptimeS() int64 {
	if s.started.IsZero() {
		return 0
	}
	return int64(time.Since(s.started).Seconds())
}

func (s *Suite) moduleStatuses() []moduleStatus {
	out := make([]moduleStatus, 0, len(s.mods))
	for _, m := range s.mods {
		out = append(out, m.moduleStatus())
	}
	return out
}

func (s *Suite) allReady() bool {
	for _, m := range s.mods {
		if !m.isReady() {
			return false
		}
	}
	return true
}

// Handler 返回主进程的 HTTP 路由：壳页静态资源、/api/* 与各子模块反代前缀。
func (s *Suite) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/meta", s.handleMeta)
	for _, m := range s.mods {
		mod := m
		prefix := "/" + mod.def.Key + "/"
		mux.Handle(prefix, http.StripPrefix("/"+mod.def.Key, s.moduleHandler(mod)))
		mux.HandleFunc("/"+mod.def.Key, func(w http.ResponseWriter, r *http.Request) {
			// 相对跳转，兼容宿主反代前缀与独立运行
			target := mod.def.Key + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			// 手写 Location，保证是相对跳转（http.Redirect 会拼成绝对路径，宿主反代下会丢前缀）。
			w.Header().Set("Location", target)
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusMovedPermanently)
		})
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "not_found", "接口不存在")
	})
	mux.HandleFunc("/", s.handleShellStatic)
	return mux
}

func (s *Suite) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET")
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "请使用 GET /api/health")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            pluginID,
		"name":          pluginName,
		"version":       buildVersion,
		"pluginVersion": s.cfg.PluginVer,
		"arch":          runtime.GOARCH,
		"uptimeS":       s.uptimeS(),
		"ready":         s.allReady(),
		"modules":       s.moduleStatuses(),
	})
}

func (s *Suite) handleMeta(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET")
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "请使用 GET /api/meta")
		return
	}
	hostname, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            pluginID,
		"name":          pluginName,
		"version":       buildVersion,
		"pluginVersion": s.cfg.PluginVer,
		"goos":          runtime.GOOS,
		"goarch":        runtime.GOARCH,
		"hostname":      hostname,
		"pid":           os.Getpid(),
		"uptimeS":       s.uptimeS(),
		"lanIP":         s.cfg.LANIP,
		"hostVersion":   s.cfg.HostVersion,
		"hwTier":        s.cfg.HWTier,
		"storageTier":   s.cfg.StorageTier,
		"modules":       s.moduleStatuses(),
	})
}

// moduleHandler 在子模块未就绪时短暂等待（启动阶段），超时返回 503。
func (s *Suite) moduleHandler(m *moduleState) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.isReady() {
			wait := s.gateWait
			if wait <= 0 {
				wait = 12 * time.Second
			}
			deadline := time.Now().Add(wait)
			for !m.isReady() && time.Now().Before(deadline) && r.Context().Err() == nil && !s.quitting.Load() {
				time.Sleep(50 * time.Millisecond)
			}
		}
		if !m.isReady() {
			writeErr(w, http.StatusServiceUnavailable, "module_unavailable", "模块正在启动或暂时不可用，请稍后重试")
			return
		}
		m.proxy.ServeHTTP(w, r)
	})
}

func (s *Suite) handleShellStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET")
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "静态资源仅支持 GET")
		return
	}
	raw := r.URL.Path
	if raw == "" || raw == "/" {
		raw = "/index.html"
	}
	if strings.Contains(raw, "..") {
		writeErr(w, http.StatusNotFound, "not_found", "资源不存在")
		return
	}
	clean := path.Clean("/" + raw)
	name := strings.TrimPrefix(clean, "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	sub, err := fs.Sub(webAssets, "web")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "静态资源不可用")
		return
	}
	f, err := sub.Open(name)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "资源不存在")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		writeErr(w, http.StatusNotFound, "not_found", "资源不存在")
		return
	}
	data, err := fs.ReadFile(sub, name)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "资源不存在")
		return
	}
	ct := "application/octet-stream"
	switch path.Ext(name) {
	case ".html":
		ct = "text/html; charset=utf-8"
	case ".js":
		ct = "text/javascript; charset=utf-8"
	case ".css":
		ct = "text/css; charset=utf-8"
	case ".svg":
		ct = "image/svg+xml"
	case ".json":
		ct = "application/json; charset=utf-8"
	case ".txt":
		ct = "text/plain; charset=utf-8"
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("X-Content-Type-Options", "nosniff")
	switch path.Ext(name) {
	case ".html", ".js", ".css", ".svg":
		h.Set("Cache-Control", "no-cache")
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"ok":false,"error":"internal","message":"encode_failed"}`, http.StatusInternalServerError)
		return
	}
	writeJSONBytes(w, status, data)
}

func writeJSONBytes(w http.ResponseWriter, status int, data []byte) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeErr(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": code, "message": message})
}
