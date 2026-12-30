package runtimeenv

import (
	"fmt"
	"path/filepath"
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
