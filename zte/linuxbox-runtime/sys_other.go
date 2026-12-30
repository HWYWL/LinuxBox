//go:build !linux

package runtimeenv

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
)

// 非 Linux 平台仅用于本地开发编译与纯逻辑测试：不做真实磁盘探测与信号组控制。
func statFS(string) (uint64, uint64, bool) { return 0, 0, false }

func isWritable(string) bool { return false }

func readProcMounts() []mountEntry { return nil }

func rootfsFallback([]mountEntry, statRawFunc) (diskInfo, bool) { return diskInfo{}, false }

func dirSizeKB(dir string) int64 {
	var bytes int64
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, e := d.Info(); e == nil {
			bytes += info.Size()
		}
		return nil
	})
	return (bytes + 1023) / 1024
}

func prepareProc(*exec.Cmd) {}

func killProc(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func pathExistsNoFollow(path string) (string, bool) {
	target, err := os.Readlink(path)
	if err != nil {
		return "", false
	}
	return target, true
}
