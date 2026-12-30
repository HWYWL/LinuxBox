package runtimeenv

import (
	"os"
	"path"
	"sort"
	"strings"
)

type mountEntry struct {
	Dev     string
	Mount   string
	FSType  string
	Options string
}

type diskInfo struct {
	Path        string `json:"path"`
	AvailMB     int64  `json:"avail_mb"`
	TotalMB     int64  `json:"total_mb"`
	FSType      string `json:"fstype"`
	Dev         string `json:"dev"`
	Rootfs      bool   `json:"rootfs"`
	Recommended bool   `json:"recommended"`
	Target      string `json:"target"`
	Custom      bool   `json:"custom,omitempty"`
	Exec        bool   `json:"exec"`
	ExecReason  string `json:"exec_reason,omitempty"`
}

const (
	minDiskAvailMB    = 2048
	rootfsFallbackMB  = 4096
	defaultTargetLeaf = "dev-env"
)

var excludedMountPoints = map[string]bool{
	"/": true, "/rom": true, "/overlay": true, "/tmp": true, "/dev": true,
	"/proc": true, "/sys": true, "/var": true, "/etc": true, "/usr": true,
}

var excludedPathParts = map[string]bool{
	"docker": true, "rootfs": true, "overlayfs": true, "containers": true,
}

// statRawFunc 返回路径所在文件系统的总字节、可用字节、是否目录、是否可写。
type statRawFunc func(path string) (totalB, availB uint64, isDir, writable bool)

// buildDiskList 按原版 detect.sh 的规则筛选可安装磁盘：
// 仅 /dev/* 设备、排除系统挂载点与容器目录、同设备保留首个挂载点、剩余空间 ≥2048 MB 且可写，按可用空间降序。
func buildDiskList(mounts []mountEntry, stat statRawFunc) []diskInfo {
	seen := map[string]bool{}
	var list []diskInfo
	for _, m := range mounts {
		if !strings.HasPrefix(m.Dev, "/dev/") {
			continue
		}
		if excludedMountPoints[m.Mount] || hasExcludedPart(m.Mount) {
			continue
		}
		if seen[m.Dev] {
			continue
		}
		seen[m.Dev] = true
		totalB, availB, isDir, writable := stat(m.Mount)
		if !isDir || !writable {
			continue
		}
		availMB := int64(availB / 1024 / 1024)
		totalMB := int64(totalB / 1024 / 1024)
		if availMB < minDiskAvailMB || totalMB <= 0 {
			continue
		}
		ft := m.FSType
		if ft == "" {
			ft = "unknown"
		}
		list = append(list, diskInfo{
			Path:    m.Mount,
			AvailMB: availMB,
			TotalMB: totalMB,
			FSType:  ft,
			Dev:     m.Dev,
		})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].AvailMB != list[j].AvailMB {
			return list[i].AvailMB > list[j].AvailMB
		}
		return list[i].Path < list[j].Path
	})
	for i := range list {
		ok, reason := checkExecCapable(list[i].Path, mounts)
		list[i].Exec = ok
		list[i].ExecReason = reason
	}
	return list
}

func hasExcludedPart(mount string) bool {
	for _, part := range strings.Split(mount, "/") {
		if excludedPathParts[part] {
			return true
		}
	}
	return false
}

// assignTargets 给每个候选磁盘补上安装目标（<挂载点>/dev-env），并标记剩余空间最多的一项。
func assignTargets(disks []diskInfo) {
	for i := range disks {
		disks[i].Target = path.Join(disks[i].Path, defaultTargetLeaf)
		disks[i].Recommended = i == 0
	}
}

// applyCustomTarget 把配置里的自定义安装目录并入候选列表（不修改原切片）。
func applyCustomTarget(disks []diskInfo, customTarget string, mounts []mountEntry, stat statRawFunc) []diskInfo {
	customTarget = strings.TrimSpace(customTarget)
	if customTarget == "" || !strings.HasPrefix(customTarget, "/") {
		return disks
	}
	customTarget = path.Clean(customTarget)
	base := path.Dir(customTarget)
	out := make([]diskInfo, len(disks))
	copy(out, disks)
	for i := range out {
		if path.Clean(out[i].Path) == base {
			out[i].Target = customTarget
			out[i].Custom = true
			return out
		}
	}
	// 自定义目录不在现有候选中：以它的父目录为基础造一个候选项
	var availMB, totalMB int64
	probe := base
	for {
		if t, a, _, _ := stat(probe); a > 0 || t > 0 || probe == "/" || probe == "." {
			availMB = int64(a / 1024 / 1024)
			totalMB = int64(t / 1024 / 1024)
			break
		}
		parent := path.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	ft := "custom"
	for _, m := range mounts {
		if path.Clean(m.Mount) == base {
			ft = m.FSType
			break
		}
	}
	execOK, execReason := checkExecCapable(customTarget, mounts)
	return append(out, diskInfo{
		Path: base, AvailMB: availMB, TotalMB: totalMB, FSType: ft,
		Dev: "custom", Target: customTarget, Custom: true,
		Exec: execOK, ExecReason: execReason,
	})
}

func fstypeForMount(mounts []mountEntry, mnt string) string {
	mnt = path.Clean(mnt)
	for _, m := range mounts {
		if path.Clean(m.Mount) == mnt {
			if m.FSType != "" {
				return m.FSType
			}
		}
	}
	return "unknown"
}

func unescapeMountPath(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	r := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	return r.Replace(s)
}

func parseProcMounts(data string) []mountEntry {
	var out []mountEntry
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		out = append(out, mountEntry{
			Dev:    unescapeMountPath(fields[0]),
			Mount:  unescapeMountPath(fields[1]),
			FSType: fields[2],
			Options: func() string {
				if len(fields) >= 4 {
					return fields[3]
				}
				return ""
			}(),
		})
	}
	return out
}

// probeDisks 探测可安装磁盘；非 Linux 平台没有 /proc/mounts，返回空列表。
func probeDisks() []diskInfo {
	mounts := readProcMounts()
	stat := func(path string) (uint64, uint64, bool, bool) {
		total, avail, ok := statFS(path)
		if !ok {
			return 0, 0, false, false
		}
		fi, err := os.Stat(path)
		return total, avail, err == nil && fi.IsDir(), isWritable(path)
	}
	disks := buildDiskList(mounts, stat)
	assignTargets(disks)
	if len(disks) == 0 {
		if d, ok := rootfsFallback(mounts, stat); ok {
			disks = append(disks, d)
		}
	}
	return disks
}
