package filemgr

import (
	"context"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	searchDefaultLimit = 200
	searchMaxLimit     = 1000
	searchMaxScan      = 50000
	searchMaxDepth     = 16
	searchTimeout      = 8 * time.Second
)

// virtualPrefixes 为不参与搜索遍历的虚拟文件系统（避免挂死 / 无限膨胀）。
var virtualPrefixes = []string{"/proc", "/sys", "/dev"}

func isVirtualPath(disp string) bool {
	for _, p := range virtualPrefixes {
		if isUnder(disp, p) {
			return true
		}
	}
	return false
}

// SearchEntry 在普通目录项基础上附带相对搜索起点的路径。
type SearchEntry struct {
	Entry
	Rel string `json:"rel"`
}

func joinDisp(dir, name string) string {
	if dir == "/" || strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// searchMatch 默认不区分大小写的子串匹配；关键词含 * ? [ 时按通配符匹配（同样忽略大小写）。
func searchMatch(name, query string) bool {
	ln := strings.ToLower(name)
	ql := strings.ToLower(query)
	if strings.ContainsAny(ql, "*?[") {
		ok, err := path.Match(ql, ln)
		return err == nil && ok
	}
	return strings.Contains(ln, ql)
}

type searchOutcome struct {
	Entries   []SearchEntry
	Scanned   int
	Truncated bool
	TimedOut  bool
}

// searchTree 在 rootDisp（对应本地 rootLocal）下递归按文件名搜索。
// 不跟随符号链接目录，不进入虚拟文件系统；受扫描条数、结果条数、深度与超时限制。
func searchTree(ctx context.Context, rootLocal, rootDisp, query string, showHidden bool, limit int) searchOutcome {
	out := searchOutcome{Entries: make([]SearchEntry, 0, 32)}
	var walk func(localDir, dispDir, relDir string, depth int)
	walk = func(localDir, dispDir, relDir string, depth int) {
		if out.Truncated || depth > searchMaxDepth || ctx.Err() != nil {
			if ctx.Err() != nil && !out.Truncated {
				out.Truncated = true
				out.TimedOut = true
			}
			return
		}
		des, err := os.ReadDir(localDir)
		if err != nil {
			return
		}
		for _, de := range des {
			if ctx.Err() != nil {
				out.Truncated = true
				out.TimedOut = true
				return
			}
			if out.Scanned >= searchMaxScan || len(out.Entries) >= limit {
				out.Truncated = true
				return
			}
			name := de.Name()
			if !showHidden && strings.HasPrefix(name, ".") {
				continue
			}
			fullLocal := filepath.Join(localDir, name)
			fullDisp := joinDisp(dispDir, name)
			rel := name
			if relDir != "" {
				rel = relDir + "/" + name
			}
			fi, err := os.Lstat(fullLocal)
			if err != nil {
				continue
			}
			out.Scanned++
			isSymlink := fi.Mode()&os.ModeSymlink != 0
			e := Entry{
				Name:  name,
				Path:  fullDisp,
				Kind:  fileKind(fi.Mode()),
				IsDir: fi.Mode().IsDir(),
				Size:  fi.Size(),
				Mode:  fi.Mode().String(),
				MTime: fi.ModTime().Unix(),
			}
			if isSymlink {
				if t, err := os.Readlink(fullLocal); err == nil {
					e.Target = t
				}
				if st, err := os.Stat(fullLocal); err == nil && st.IsDir() {
					e.IsDir = true
				}
			}
			if searchMatch(name, query) {
				out.Entries = append(out.Entries, SearchEntry{Entry: e, Rel: rel})
				if len(out.Entries) >= limit {
					out.Truncated = true
					return
				}
			}
			if e.IsDir && !isSymlink && !isVirtualPath(fullDisp) {
				walk(fullLocal, fullDisp, rel, depth+1)
			}
		}
	}
	walk(rootLocal, rootDisp, "", 0)
	return out
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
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
		writeErr(w, http.StatusBadRequest, "not_dir", "搜索起点必须是目录")
		return
	}
	query := strings.TrimSpace(q.Get("q"))
	if query == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "缺少搜索关键词 q")
		return
	}
	if utf8.RuneCountInString(query) > 128 {
		writeErr(w, http.StatusBadRequest, "bad_request", "搜索关键词过长（最多 128 个字符）")
		return
	}
	showHidden := s.cfg.ShowHidden
	if v := q.Get("show_hidden"); v != "" {
		showHidden = v == "1" || v == "true"
	}
	limit := searchDefaultLimit
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > searchMaxLimit {
		limit = searchMaxLimit
	}
	ctx, cancel := context.WithTimeout(r.Context(), searchTimeout)
	defer cancel()
	out := searchTree(ctx, local, disp, query, showHidden, limit)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"root":      disp,
		"q":         query,
		"entries":   out.Entries,
		"total":     len(out.Entries),
		"scanned":   out.Scanned,
		"truncated": out.Truncated,
		"timedOut":  out.TimedOut,
		"limit":     limit,
	})
}
