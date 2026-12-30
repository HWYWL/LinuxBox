package filemgr

import (
	"mime"
	"net/http"
	"os"
	pathpkg "path"
	"strings"
)

// maxPreviewBytes 为图片内联预览的大小上限。
const maxPreviewBytes = int64(64) << 20

// previewImageTypes 为允许内联预览的扩展名与 Content-Type（仅按扩展名判定，不嗅探内容）。
var previewImageTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".bmp":  "image/bmp",
	".svg":  "image/svg+xml",
	".ico":  "image/x-icon",
	".avif": "image/avif",
}

func previewImageType(name string) (string, bool) {
	ct, ok := previewImageTypes[strings.ToLower(pathpkg.Ext(name))]
	return ct, ok
}

// handlePreview 以内联方式返回图片内容（供前端 <img> 预览）。
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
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
		writeErr(w, http.StatusBadRequest, "is_dir", "目录无法预览")
		return
	}
	ctype, ok := previewImageType(disp)
	if !ok {
		writeErr(w, http.StatusUnsupportedMediaType, "unsupported", "该文件不是支持的图片格式")
		return
	}
	if fi.Size() > maxPreviewBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"ok":      false,
			"error":   "too_large",
			"message": "图片超过预览上限 64 MiB",
			"size":    fi.Size(),
			"limit":   maxPreviewBytes,
		})
		return
	}
	f, err := os.Open(local)
	if err != nil {
		s.fsError(w, err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; sandbox")
	h.Set("Cache-Control", "no-store")
	if cd := mime.FormatMediaType("inline", map[string]string{"filename": fi.Name()}); cd != "" {
		h.Set("Content-Disposition", cd)
	}
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
}
