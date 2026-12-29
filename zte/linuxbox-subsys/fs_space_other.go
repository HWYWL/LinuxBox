//go:build !linux

package main

// fsSpaceKB 在非 Linux 平台（仅本地编译/单测）返回 0。
func fsSpaceKB(p string) (totalKB, freeKB int64) { return 0, 0 }
