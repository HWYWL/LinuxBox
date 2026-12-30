//go:build !linux

package subsys

// fsSpaceKB 在非 Linux 平台（仅本地编译/单测）返回 0。
func fsSpaceKB(p string) (totalKB, freeKB int64) { return 0, 0 }

// fsAvailKB 在非 Linux 平台无法获取文件系统空间，返回 ok=false（跳过存储空间校验）。
func fsAvailKB(p string) (int64, bool) { return 0, false }
