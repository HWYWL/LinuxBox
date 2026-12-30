package subsys

import (
	"fmt"
	"path/filepath"
	"strings"
)

// minStorageKB 是安装子系统所需的最小可用存储空间（1 GiB）。
const minStorageKB int64 = 1 << 20

// storageTooSmallError 表示目标存储可用空间小于 1G 的拒绝安装错误。
// Unwrap 返回 errBadRequest，使接口层按 400 返回且 message 保持下面这段可读文案。
type storageTooSmallError struct {
	availKB int64
}

func (e *storageTooSmallError) Error() string {
	availKB := e.availKB
	if availKB < 0 {
		availKB = 0
	}
	return fmt.Sprintf("存储空间小于 1G，不能安装（当前可用 %d MB）。请插入 U 盘等存储介质扩容，或更换安装位置后重试。", availKB/1024)
}

func (e *storageTooSmallError) Unwrap() error { return errBadRequest }

// checkMinStorage 判断可用空间（KB）是否达到 1G；known=false 表示无法获取空间信息（如非 Linux），直接放行。
func checkMinStorage(availKB int64, known bool) error {
	if !known || availKB >= minStorageKB {
		return nil
	}
	return &storageTooSmallError{availKB: availKB}
}

// diskAvailKB 估算磁盘可用于安装的空间（KB）：
// 已挂载/内置盘优先取挂载点实时剩余空间，未挂载分区无法读取剩余空间时退回总容量。
func diskAvailKB(d *Disk) (int64, bool) {
	if d == nil {
		return 0, false
	}
	if d.Kind == "unmounted" {
		if d.SizeKB > 0 {
			return d.SizeKB, true
		}
		return 0, false
	}
	if d.Mount != "" {
		if kb, ok := fsAvailKB(d.Mount); ok {
			return kb, true
		}
	}
	if d.FreeKB > 0 {
		return d.FreeKB, true
	}
	if d.SizeKB > 0 {
		return d.SizeKB, true
	}
	return 0, false
}

// targetAvailKB 估算本次安装目标位置的可用空间（KB）；ok=false 表示无法判断。
// 与 resolveTarget 的选择规则保持一致，但不会触发挂载/建目录等副作用。
func (e *Engine) targetAvailKB(req InstallRequest, sub *Sub) (int64, bool) {
	if e.cfg.DataRoot != "" {
		return fsAvailKB(dataDirForDisk(e.cfg, nil, sub.ID))
	}
	if d := strings.TrimSpace(req.Disk); d != "" {
		disks := scanDisks(sub.DataDir)
		return diskAvailKB(diskByID(disks, d))
	}
	if sub.DiskDev != "" && sub.DiskMnt != "" && sub.DiskMnt != "/" {
		return fsAvailKB(sub.DataDir)
	}
	if sub.ID != defaultSubID && sub.DataDir != "" &&
		filepath.Clean(sub.DataDir) != filepath.Clean(defaultDataDir(e.cfg, sub.ID)) {
		return fsAvailKB(sub.DataDir)
	}
	disks := scanDisks(sub.DataDir)
	return diskAvailKB(bestDisk(disks, sub.DataDir))
}
