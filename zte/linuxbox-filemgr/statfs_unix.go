//go:build !windows

package filemgr

import "syscall"

// diskInfo 通过 statfs 读取目标路径所在文件系统的总容量与可用空间。
func diskInfo(localPath string) DiskInfo {
	var st syscall.Statfs_t
	if err := syscall.Statfs(localPath, &st); err != nil {
		return DiskInfo{}
	}
	return DiskInfo{
		Total: int64(st.Blocks) * int64(st.Bsize),
		Free:  int64(st.Bavail) * int64(st.Bsize),
	}
}
