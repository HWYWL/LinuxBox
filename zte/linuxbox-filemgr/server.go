package filemgr

import (
	"bytes"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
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

// Server 承载插件的全部 HTTP 接口与内嵌前端。
type Server struct {
	cfg     Config
	web     fs.FS
	started time.Time
	extra   []string // 额外受保护路径：插件包目录等
}

func NewServer(cfg Config) *Server {
	sub, err := fs.Sub(webAssets, "web")
	if err != nil {
		panic(err)
	}
	return &Server{
		cfg:     cfg,
		web:     sub,
		started: time.Now(),
		extra:   extraBlockedPaths(cfg),
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /api/list", s.handleList)
	mux.HandleFunc("GET /api/search", s.handleSearch)
	mux.HandleFunc("GET /api/read", s.handleRead)
	mux.HandleFunc("GET /api/preview", s.handlePreview)
	mux.HandleFunc("GET /api/download", s.handleDownload)
	mux.HandleFunc("POST /api/write", s.handleWrite)
	mux.HandleFunc("POST /api/chmod", s.handleChmod)
	mux.HandleFunc("POST /api/mkdir", s.handleMkdir)
	mux.HandleFunc("POST /api/rename", s.handleRename)
	mux.HandleFunc("POST /api/delete", s.handleDelete)
	mux.HandleFunc("POST /api/upload", s.handleUpload)
	mux.HandleFunc("POST /api/archive", s.handleArchive)
	mux.HandleFunc("POST /api/extract", s.handleExtract)
	mux.HandleFunc("POST /api/download-archive", s.handleDownloadArchive)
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

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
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

// ---------- JSON / 路径工具 ----------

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

// normPath 把请求中的路径规范化为本地路径与用于展示/校验的 slash 绝对路径。
func normPath(p string) (local, disp string, ok bool) {
	if strings.ContainsRune(p, 0) {
		return "", "", false
	}
	if p == "" {
		p = "/"
	}
	if runtime.GOOS == "windows" {
		// 以 / 开头的路径保留为 Unix 语义（便于在 Windows 上验证 /etc、/proc 等保护规则）
		if strings.HasPrefix(p, "/") {
			disp = pathpkg.Clean(p)
			return filepath.FromSlash(disp), disp, true
		}
		local = filepath.Clean(p)
		if !filepath.IsAbs(local) {
			return "", "", false
		}
	} else {
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		local = filepath.Clean(p)
	}
	return local, filepath.ToSlash(local), true
}

func parentOf(disp string) string {
	if disp == "/" {
		return ""
	}
	parent := pathpkg.Dir(disp)
	if parent == disp {
		return ""
	}
	return parent
}

// osRenameForce 在目标为文件时允许覆盖（Windows 的 os.Rename 不会覆盖已存在文件）。
func osRenameForce(oldPath, newPath string) error {
	if runtime.GOOS == "windows" {
		if fi, err := os.Lstat(newPath); err == nil && !fi.IsDir() {
			_ = os.Remove(newPath)
		}
	}
	return os.Rename(oldPath, newPath)
}

// writeFileAtomic 通过同目录临时文件 + rename 原子写入，已有文件保留原权限位。
func writeFileAtomic(local string, data []byte, defaultMode os.FileMode) (os.FileInfo, error) {
	dir := filepath.Dir(local)
	mode := defaultMode
	if fi, err := os.Stat(local); err == nil {
		if fi.IsDir() {
			return nil, errors.New("目标是一个目录")
		}
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".lbx-fm-*.tmp")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return nil, err
	}
	_ = tmp.Chmod(mode)
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := osRenameForce(tmpName, local); err != nil {
		return nil, err
	}
	cleanup = false
	return os.Stat(local)
}

func (s *Server) fsError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		writeErr(w, http.StatusNotFound, "not_found", "文件或目录不存在")
	case errors.Is(err, os.ErrPermission):
		writeErr(w, http.StatusForbidden, "permission", "权限不足")
	default:
		writeErr(w, http.StatusInternalServerError, "io_error", "操作失败："+err.Error())
	}
}

// ---------- 只读接口 ----------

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
	type rootItem struct {
		Label string `json:"label"`
		Path  string `json:"path"`
	}
	candidates := []rootItem{
		{"根目录", "/"},
		{"临时", "/tmp"},
		{"配置", "/etc"},
		{"外挂", "/mnt"},
		{"插件数据", s.cfg.DataDir},
		{"USB 数据", s.cfg.USBDataDir},
		{"USB 存储", s.cfg.USBDir},
	}
	seen := map[string]bool{}
	roots := make([]rootItem, 0, len(candidates))
	addRoot := func(label, p string) {
		if p == "" {
			return
		}
		p = filepath.ToSlash(filepath.Clean(p))
		if seen[p] {
			return
		}
		fi, err := os.Stat(p)
		if err != nil || !fi.IsDir() {
			return
		}
		seen[p] = true
		roots = append(roots, rootItem{Label: label, Path: p})
	}
	startDisp := filepath.ToSlash(s.cfg.StartPath)
	addRoot("起始目录", startDisp)
	for _, c := range candidates {
		addRoot(c.Label, c.Path)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            pluginID,
		"version":       buildVersion,
		"pluginVersion": s.cfg.PluginVer,
		"arch":          runtime.GOARCH,
		"goos":          runtime.GOOS,
		"startPath":     startDisp,
		"roots":         roots,
		"config": map[string]any{
			"showHidden": s.cfg.ShowHidden,
			"maxEditKB":  s.cfg.MaxEditKB,
			"readonly":   s.cfg.ReadOnly,
		},
		"usb": map[string]any{
			"dir":     filepath.ToSlash(s.cfg.USBDir),
			"dataDir": filepath.ToSlash(s.cfg.USBDataDir),
			"active":  s.cfg.USBDataDir != "",
		},
		"env": map[string]any{
			"pkgDir":      filepath.ToSlash(s.cfg.PkgDir),
			"dataDir":     filepath.ToSlash(s.cfg.DataDir),
			"configDir":   filepath.ToSlash(s.cfg.ConfigDir),
			"runtimeDir":  filepath.ToSlash(s.cfg.RuntimeDir),
			"lanIP":       s.cfg.LANIP,
			"hwTier":      s.cfg.HWTier,
			"storageTier": s.cfg.StorageTier,
			"hostVersion": s.cfg.HostVersion,
		},
	})
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	raw := q.Get("path")
	if raw == "" {
		raw = s.cfg.StartPath
	}
	local, disp, ok := normPath(raw)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_path", "非法路径")
		return
	}
	fi, err := os.Stat(local)
	if err != nil {
		s.fsError(w, err)
		return
	}
	if !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "not_dir", "目标不是目录")
		return
	}

	showHidden := s.cfg.ShowHidden
	if v := q.Get("show_hidden"); v != "" {
		showHidden = v == "1" || v == "true"
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	limit := clampLimit(0)
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = clampLimit(n)
		}
	}

	entries, total, err := listDir(local, showHidden, offset, limit)
	if err != nil {
		s.fsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"path":     disp,
		"parent":   parentOf(disp),
		"entries":  entries,
		"total":    total,
		"offset":   offset,
		"limit":    limit,
		"disk":     diskInfo(local),
		"readonly": s.cfg.ReadOnly,
	})
}

func (s *Server) handleRead(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("path")
	if raw == "" {
		writeErr(w, http.StatusBadRequest, "bad_path", "缺少 path 参数")
		return
	}
	local, disp, ok := normPath(raw)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_path", "非法路径")
		return
	}
	fi, err := os.Stat(local)
	if err != nil {
		s.fsError(w, err)
		return
	}
	if fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "is_dir", "目录无法作为文本读取")
		return
	}
	maxBytes := s.cfg.MaxEditKB * 1024
	if fi.Size() > maxBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"ok": false, "error": "too_large",
			"message": fmt.Sprintf("文件 %s，超过在线编辑上限 %d KiB", humanSize(fi.Size()), s.cfg.MaxEditKB),
			"size":    fi.Size(), "limit": maxBytes,
		})
		return
	}
	data, err := os.ReadFile(local)
	if err != nil {
		s.fsError(w, err)
		return
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{
			"ok": false, "error": "binary",
			"message": "非文本文件，无法在线编辑，请下载后查看",
			"size":    len(data),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"path":    disp,
		"size":    len(data),
		"mtime":   fi.ModTime().Unix(),
		"mode":    fi.Mode().String(),
		"content": string(data),
	})
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("path")
	if raw == "" {
		writeErr(w, http.StatusBadRequest, "bad_path", "缺少 path 参数")
		return
	}
	local, _, ok := normPath(raw)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_path", "非法路径")
		return
	}
	f, err := os.Open(local)
	if err != nil {
		s.fsError(w, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.fsError(w, err)
		return
	}
	if fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "is_dir", "目录无法下载")
		return
	}
	name := fi.Name()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": name}); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// ---------- 写接口 ----------

func (s *Server) handleWrite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path     string `json:"path"`
		Content  string `json:"content"`
		Encoding string `json:"encoding"` // "" 或 "base64"
	}
	maxBytes := s.cfg.MaxEditKB * 1024
	if err := decodeJSON(w, r, &req, maxBytes*6+64*1024); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "提交内容超过在线编辑上限")
			return
		}
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法 JSON")
		return
	}
	local, disp, ok := normPath(req.Path)
	if !ok || req.Path == "" {
		writeErr(w, http.StatusBadRequest, "bad_path", "非法路径")
		return
	}
	if reason := checkMutation("write", disp, s.extra, s.cfg.ReadOnly); reason != "" {
		writeErr(w, http.StatusForbidden, "forbidden", reason)
		return
	}
	data := []byte(req.Content)
	if req.Encoding == "base64" {
		decoded, err := base64.StdEncoding.DecodeString(req.Content)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "bad_base64", "内容不是合法 base64")
			return
		}
		data = decoded
	}
	if int64(len(data)) > maxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("内容 %s，超过在线编辑上限 %d KiB", humanSize(int64(len(data))), s.cfg.MaxEditKB))
		return
	}
	if fi, err := os.Stat(local); err == nil && fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "is_dir", "目标是一个目录")
		return
	}
	if pfi, err := os.Stat(filepath.Dir(local)); err != nil || !pfi.IsDir() {
		writeErr(w, http.StatusNotFound, "parent_not_found", "父目录不存在")
		return
	}
	info, err := writeFileAtomic(local, data, 0o644)
	if err != nil {
		s.fsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "path": disp, "size": info.Size(),
		"mtime": info.ModTime().Unix(), "mode": info.Mode().String(),
	})
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(w, r, &req, 64*1024); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法 JSON")
		return
	}
	local, disp, ok := normPath(req.Path)
	if !ok || req.Path == "" {
		writeErr(w, http.StatusBadRequest, "bad_path", "非法路径")
		return
	}
	if reason := checkMutation("mkdir", disp, s.extra, s.cfg.ReadOnly); reason != "" {
		writeErr(w, http.StatusForbidden, "forbidden", reason)
		return
	}
	if _, err := os.Lstat(local); err == nil {
		writeErr(w, http.StatusConflict, "exists", "同名文件或目录已存在")
		return
	}
	if pfi, err := os.Stat(filepath.Dir(local)); err != nil || !pfi.IsDir() {
		writeErr(w, http.StatusNotFound, "parent_not_found", "父目录不存在")
		return
	}
	if err := os.Mkdir(local, 0o755); err != nil {
		s.fsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": disp})
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From      string `json:"from"`
		To        string `json:"to"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := decodeJSON(w, r, &req, 64*1024); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法 JSON")
		return
	}
	localFrom, dispFrom, ok1 := normPath(req.From)
	localTo, dispTo, ok2 := normPath(req.To)
	if !ok1 || !ok2 || req.From == "" || req.To == "" {
		writeErr(w, http.StatusBadRequest, "bad_path", "非法路径")
		return
	}
	if reason := checkMutation("rename", dispFrom, s.extra, s.cfg.ReadOnly); reason != "" {
		writeErr(w, http.StatusForbidden, "forbidden", reason)
		return
	}
	if reason := checkMutation("rename", dispTo, s.extra, s.cfg.ReadOnly); reason != "" {
		writeErr(w, http.StatusForbidden, "forbidden", reason)
		return
	}
	if dispFrom == dispTo {
		writeErr(w, http.StatusBadRequest, "same_path", "源路径与目标路径相同")
		return
	}
	fi, err := os.Lstat(localFrom)
	if err != nil {
		s.fsError(w, err)
		return
	}
	if fi.IsDir() && strings.HasPrefix(dispTo, dispFrom+"/") {
		writeErr(w, http.StatusBadRequest, "invalid_target", "不能把目录移动到自身内部")
		return
	}
	if pfi, err := os.Stat(filepath.Dir(localTo)); err != nil || !pfi.IsDir() {
		writeErr(w, http.StatusNotFound, "parent_not_found", "目标父目录不存在")
		return
	}
	if tfi, err := os.Lstat(localTo); err == nil {
		if !req.Overwrite {
			writeErr(w, http.StatusConflict, "exists", "目标已存在")
			return
		}
		// 仅允许用文件覆盖文件；目录不自动覆盖，避免误删整棵子树。
		if tfi.IsDir() || fi.IsDir() {
			writeErr(w, http.StatusConflict, "exists", "目标已存在，目录不自动覆盖")
			return
		}
		if err := os.Remove(localTo); err != nil {
			s.fsError(w, err)
			return
		}
	}
	if err := os.Rename(localFrom, localTo); err != nil {
		s.fsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "from": dispFrom, "to": dispTo})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := decodeJSON(w, r, &req, 1<<20); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法 JSON")
		return
	}
	if len(req.Paths) == 0 {
		writeErr(w, http.StatusBadRequest, "bad_request", "paths 不能为空")
		return
	}
	if len(req.Paths) > 2000 {
		writeErr(w, http.StatusBadRequest, "too_many", "单次最多删除 2000 项")
		return
	}
	type result struct {
		Path    string `json:"path"`
		OK      bool   `json:"ok"`
		Error   string `json:"error,omitempty"`
		Message string `json:"message,omitempty"`
	}
	results := make([]result, 0, len(req.Paths))
	allOK := true
	for _, p := range req.Paths {
		local, disp, ok := normPath(p)
		if !ok {
			allOK = false
			results = append(results, result{Path: p, Error: "bad_path", Message: "非法路径"})
			continue
		}
		if reason := checkMutation("delete", disp, s.extra, s.cfg.ReadOnly); reason != "" {
			allOK = false
			results = append(results, result{Path: disp, Error: "forbidden", Message: reason})
			continue
		}
		if _, err := os.Lstat(local); err != nil {
			allOK = false
			code, msg := "io_error", "删除失败："+err.Error()
			if errors.Is(err, os.ErrNotExist) {
				code, msg = "not_found", "不存在（可能已被删除）"
			}
			results = append(results, result{Path: disp, Error: code, Message: msg})
			continue
		}
		if err := os.RemoveAll(local); err != nil {
			allOK = false
			results = append(results, result{Path: disp, Error: "io_error", Message: "删除失败：" + err.Error()})
			continue
		}
		results = append(results, result{Path: disp, OK: true})
	}
	status := http.StatusOK
	if !allOK {
		status = http.StatusMultiStatus // 207：部分失败时也返回逐项结果
	}
	writeJSON(w, status, map[string]any{"ok": allOK, "results": results})
}

func sanitizeUploadName(raw string) string {
	name := strings.ReplaceAll(raw, "\\", "/")
	name = strings.TrimRight(name, "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || len(name) > 255 || strings.ContainsRune(name, 0) {
		return ""
	}
	return name
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rawDir := q.Get("path")
	if rawDir == "" {
		rawDir = s.cfg.StartPath
	}
	overwrite := q.Get("overwrite") == "1" || q.Get("overwrite") == "true"
	localDir, dispDir, ok := normPath(rawDir)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_path", "非法路径")
		return
	}
	if reason := checkMutation("upload", dispDir, s.extra, s.cfg.ReadOnly); reason != "" {
		writeErr(w, http.StatusForbidden, "forbidden", reason)
		return
	}
	fi, err := os.Stat(localDir)
	if err != nil {
		s.fsError(w, err)
		return
	}
	if !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "not_dir", "上传目标不是目录")
		return
	}

	const maxUpload = int64(1) << 30 // 单请求 1 GiB 上限
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "需要 multipart/form-data 请求")
		return
	}

	type upItem struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	type failItem struct {
		Name    string `json:"name"`
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	uploaded := make([]upItem, 0, 4)
	failed := make([]failItem, 0)

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			failed = append(failed, failItem{Error: "bad_part", Message: "读取上传内容失败：" + err.Error()})
			break
		}
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}
		rawName := part.FileName()
		name := sanitizeUploadName(rawName)
		if name == "" {
			failed = append(failed, failItem{Name: rawName, Error: "bad_name", Message: "非法文件名"})
			_ = part.Close()
			continue
		}
		dst := filepath.Join(localDir, name)
		if _, err := os.Lstat(dst); err == nil && !overwrite {
			failed = append(failed, failItem{Name: name, Error: "exists", Message: "同名文件已存在"})
			_ = part.Close()
			continue
		}

		tmp, err := os.CreateTemp(localDir, ".lbx-up-*.tmp")
		if err != nil {
			failed = append(failed, failItem{Name: name, Error: "io_error", Message: "无法创建临时文件：" + err.Error()})
			_ = part.Close()
			continue
		}
		tmpName := tmp.Name()
		n, cerr := io.Copy(tmp, io.LimitReader(part, maxUpload+1))
		cclose := tmp.Close()
		_ = part.Close()
		if cerr != nil || cclose != nil || n > maxUpload {
			_ = os.Remove(tmpName)
			code, msg := "io_error", "写入失败"
			if n > maxUpload {
				code, msg = "too_large", "超过单文件 1 GiB 上限"
			}
			failed = append(failed, failItem{Name: name, Error: code, Message: msg})
			continue
		}
		_ = os.Chmod(tmpName, 0o644)
		if err := osRenameForce(tmpName, dst); err != nil {
			_ = os.Remove(tmpName)
			failed = append(failed, failItem{Name: name, Error: "io_error", Message: "保存失败：" + err.Error()})
			continue
		}
		uploaded = append(uploaded, upItem{Name: name, Path: filepath.ToSlash(dst), Size: n})
	}

	status := http.StatusOK
	if len(failed) > 0 {
		status = http.StatusMultiStatus // 207：部分失败
	}
	writeJSON(w, status, map[string]any{
		"ok":       len(failed) == 0,
		"path":     dispDir,
		"uploaded": uploaded,
		"failed":   failed,
	})
}

// ---------- 静态前端 ----------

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

func humanSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	v := float64(n)
	i := -1
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
