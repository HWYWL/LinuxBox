//go:build linux

package runtimeenv

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// statFS 返回文件系统总字节与可用字节。
func statFS(path string) (totalB, availB uint64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}
	bsize := uint64(st.Bsize)
	if bsize == 0 {
		return 0, 0, false
	}
	return uint64(st.Blocks) * bsize, uint64(st.Bavail) * bsize, true
}

func isWritable(path string) bool {
	return syscall.Access(path, 2) == nil
}

func readProcMounts() []mountEntry {
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return nil
	}
	return parseProcMounts(string(data))
}

// rootfsFallback 没有独立数据盘时，若根文件系统可用空间 ≥4 GB 且 /opt 可写，则把 /opt 作为候选（同原版 detect.sh）。
func rootfsFallback(mounts []mountEntry, stat statRawFunc) (diskInfo, bool) {
	totalB, availB, _, _ := stat("/")
	availMB := int64(availB / 1024 / 1024)
	totalMB := int64(totalB / 1024 / 1024)
	if availMB < rootfsFallbackMB || totalMB <= 0 {
		return diskInfo{}, false
	}
	if err := os.MkdirAll("/opt", 0o755); err != nil {
		return diskInfo{}, false
	}
	if !isWritable("/opt") {
		return diskInfo{}, false
	}
	execOK, execReason := checkExecCapable("/", mounts)
	return diskInfo{
		Path:        "/opt",
		AvailMB:     availMB,
		TotalMB:     totalMB,
		FSType:      fstypeForMount(mounts, "/"),
		Dev:         "rootfs",
		Rootfs:      true,
		Recommended: true,
		Target:      filepath.Join("/opt", defaultTargetLeaf),
		Exec:        execOK,
		ExecReason:  execReason,
	}, true
}

// dirSizeKB 按磁盘块占用统计目录体积（等价于 du -sk）。
func dirSizeKB(dir string) int64 {
	var bytes int64
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		var st *syscall.Stat_t
		if sys, ok := info.Sys().(*syscall.Stat_t); ok {
			st = sys
		}
		if st != nil {
			bytes += int64(st.Blocks) * 512
		} else if !d.IsDir() {
			bytes += info.Size()
		}
		return nil
	})
	return (bytes + 1023) / 1024
}

func prepareProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProc(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}

// setProcUser 留给未来按宿主 uid 降权使用；当前保持与宿主插件同权限运行。
func pathExistsNoFollow(path string) (string, bool) {
	target, err := os.Readlink(path)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(target), true
}
