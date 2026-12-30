package runtimeenv

import (
	"fmt"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// minStorageKB 是安装运行环境所需的最小可用存储空间（1 GiB）。
const minStorageKB int64 = 1 << 20

// storageTooSmallError 构造存储空间小于 1G 时的提示文案（界面直接展示，同时写入任务日志）。
func storageTooSmallError(target string, availKB int64) error {
	if availKB < 0 {
		availKB = 0
	}
	return fmt.Errorf("存储空间小于 1G，不能安装（%s 当前可用 %d MB）。请插入 U 盘等存储介质扩容，或更换安装位置后重试。", target, availKB/1024)
}

// checkMinStorage 判断可用空间（KB）是否达到 1G；known=false 表示无法获取空间信息（如非 Linux），直接放行。
func checkMinStorage(target string, availKB int64, known bool) error {
	if !known || availKB >= minStorageKB {
		return nil
	}
	return storageTooSmallError(target, availKB)
}

// execUnsupportedError 构造目标磁盘不支持执行程序时的提示文案（如 exfat 以 noexec / fmask=0111 挂载）。
func execUnsupportedError(target, reason string) error {
	cause := "不支持执行程序"
	switch reason {
	case "noexec":
		cause = "以 noexec 方式挂载"
	case "mask":
		cause = "未保留文件执行权限（如 exfat 的 fmask/umask 屏蔽了执行位）"
	}
	return fmt.Errorf("目标磁盘%s，安装的运行时无法执行，不能安装（%s）。请将数据盘改为允许执行（去掉 noexec，并确保文件有执行权限，或使用 ext4 等支持执行的文件系统）后重试。", cause, target)
}

// checkExecCapable 根据挂载表判断 target 所在文件系统是否允许执行程序。
// 返回 ok=false 时 reason 为 "noexec"（挂载了 noexec）或 "mask"（fmask/umask 屏蔽了执行位）。
func checkExecCapable(target string, mounts []mountEntry) (bool, string) {
	if len(mounts) == 0 {
		return true, ""
	}
	clean := path.Clean(target)
	best := ""
	var hit *mountEntry
	for i := range mounts {
		mp := path.Clean(mounts[i].Mount)
		if mp == "." {
			continue
		}
		if mp == "/" || clean == mp || strings.HasPrefix(clean, mp+"/") {
			if len(mp) > len(best) {
				best = mp
				hit = &mounts[i]
			}
		}
	}
	if hit == nil {
		return true, ""
	}
	for _, opt := range strings.Split(hit.Options, ",") {
		o := strings.ToLower(strings.TrimSpace(opt))
		if o == "noexec" {
			return false, "noexec"
		}
		if strings.HasPrefix(o, "fmask=") || strings.HasPrefix(o, "umask=") {
			v := strings.TrimPrefix(strings.TrimPrefix(o, "fmask="), "umask=")
			if mask, err := strconv.ParseInt(v, 8, 32); err == nil && mask&0o111 != 0 {
				return false, "mask"
			}
		}
	}
	return true, ""
}

// execCapableAt 判断 target 所在文件系统是否允许执行程序；非 Linux 无法读取挂载表时放行。
func execCapableAt(target string) (bool, string) {
	mounts := readProcMounts()
	if len(mounts) == 0 {
		return true, ""
	}
	return checkExecCapable(target, mounts)
}

// availKBAtPath 返回 path 所在文件系统（或其最近存在的上级目录）的可用空间（KB）。
// ok=false 表示当前平台无法获取（如非 Linux 本地单测）。
func availKBAtPath(p string) (int64, bool) {
	probe := filepath.Clean(strings.TrimSpace(p))
	if probe == "" || probe == "." {
		return 0, false
	}
	for {
		if total, avail, ok := statFS(probe); ok && total > 0 {
			return int64(avail / 1024), true
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return 0, false
		}
		probe = parent
	}
}
