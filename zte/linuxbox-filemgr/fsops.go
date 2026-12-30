package filemgr

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Entry 为目录列表中的一项。
type Entry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Kind    string `json:"kind"` // dir / file / symlink / other
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`    // 形如 -rw-r--r-- / drwxr-xr-x
	ModeNum string `json:"modeNum"` // 4 位八进制权限，如 0644 / 4755
	MTime   int64  `json:"mtime"`
	Target  string `json:"target,omitempty"` // 符号链接目标
}

// DiskInfo 为 statfs 结果（字节）。非 Linux/Unix 平台返回零值。
type DiskInfo struct {
	Total int64 `json:"total"`
	Free  int64 `json:"free"`
}

func fileKind(mode os.FileMode) string {
	switch {
	case mode.IsDir():
		return "dir"
	case mode&os.ModeSymlink != 0:
		return "symlink"
	case mode.IsRegular():
		return "file"
	default:
		return "other"
	}
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return 1000
	}
	if limit > 5000 {
		return 5000
	}
	return limit
}

// listDir 返回 localDir 的条目（目录在前，名称不区分大小写升序）与过滤后的总数。
func listDir(localDir string, showHidden bool, offset, limit int) ([]Entry, int, error) {
	des, err := os.ReadDir(localDir)
	if err != nil {
		return nil, 0, err
	}
	type item struct {
		entry Entry
		name  string
		isDir bool
	}
	items := make([]item, 0, len(des))
	for _, de := range des {
		name := de.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(localDir, name)
		fi, err := os.Lstat(full)
		if err != nil {
			continue // 竞态删除或权限问题，跳过该条
		}
		e := Entry{
			Name:    name,
			Path:    filepath.ToSlash(full),
			Kind:    fileKind(fi.Mode()),
			IsDir:   fi.Mode().IsDir(),
			Size:    fi.Size(),
			Mode:    fi.Mode().String(),
			ModeNum: modeOctal(fi.Mode()),
			MTime:   fi.ModTime().Unix(),
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			if t, err := os.Readlink(full); err == nil {
				e.Target = t
			}
			// 指向目录的符号链接按目录对待，便于前端直接进入。
			if st, err := os.Stat(full); err == nil && st.IsDir() {
				e.IsDir = true
			}
		}
		items = append(items, item{e, name, e.IsDir})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].isDir != items[j].isDir {
			return items[i].isDir
		}
		li, lj := strings.ToLower(items[i].name), strings.ToLower(items[j].name)
		if li != lj {
			return li < lj
		}
		return items[i].name < items[j].name
	})
	total := len(items)
	limit = clampLimit(limit)
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	out := make([]Entry, 0, end-offset)
	for _, it := range items[offset:end] {
		out = append(out, it.entry)
	}
	return out, total, nil
}
