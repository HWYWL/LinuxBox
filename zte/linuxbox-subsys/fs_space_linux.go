//go:build linux

package subsys

import "syscall"

// fsSpaceKB 返回路径所在文件系统的总容量与可用空间（KB）。
func fsSpaceKB(p string) (totalKB, freeKB int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return 0, 0
	}
	bs := int64(st.Bsize)
	return int64(st.Blocks) * bs / 1024, int64(st.Bavail) * bs / 1024
}
