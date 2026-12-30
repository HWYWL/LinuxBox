//go:build linux

package subsys

import (
	"path/filepath"
	"strings"
	"syscall"
)

// fsSpaceKB 返回路径所在文件系统的总容量与可用空间（KB）。
func fsSpaceKB(p string) (totalKB, freeKB int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return 0, 0
	}
	bs := int64(st.Bsize)
	return int64(st.Blocks) * bs / 1024, int64(st.Bavail) * bs / 1024
}

// fsAvailKB 返回路径所在文件系统（或其最近存在的上级目录）的可用空间（KB），
// ok=false 表示无法获取（路径为空或所有上级都无法 statfs）。
func fsAvailKB(p string) (int64, bool) {
	probe := strings.TrimSpace(p)
	if probe == "" {
		return 0, false
	}
	probe = filepath.Clean(probe)
	for {
		var st syscall.Statfs_t
		if err := syscall.Statfs(probe, &st); err == nil {
			bs := int64(st.Bsize)
			if bs <= 0 {
				return 0, false
			}
			return int64(st.Bavail) * bs / 1024, true
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return 0, false
		}
		probe = parent
	}
}
