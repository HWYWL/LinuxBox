package subsys

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const cgroup2Root = "/sys/fs/cgroup"

// LimitsInfo 是某子系统资源限制的配置值与实际生效值（cgroup v2）。
type LimitsInfo struct {
	MemMB     int `json:"mem_mb"`
	CPUPct    int `json:"cpu_pct"`
	MemEffMB  int `json:"mem_eff_mb"`
	CPUEffPct int `json:"cpu_eff_pct"`
	Procs     int `json:"procs"`
}

func cgroup2OK() bool {
	st, err := os.Stat(filepath.Join(cgroup2Root, "cgroup.controllers"))
	return err == nil && !st.IsDir()
}

// cgLimitsDir 返回某子系统的 cgroup 限值目录（默认子系统沿用 linuxbox/limits）。
func cgLimitsDir(id string) string {
	if id == "" || id == defaultSubID {
		return filepath.Join(cgroup2Root, "linuxbox", "limits")
	}
	return filepath.Join(cgroup2Root, "linuxbox", id, "limits")
}

// writeCg 写入 cgroup 伪文件（不能用 O_TRUNC）。
func writeCg(path, val string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(val)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

func cgHasCtrl(file, ctrl string) bool {
	b, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	for _, f := range strings.Fields(string(b)) {
		if f == ctrl {
			return true
		}
	}
	return false
}

// ensureCtrls 尽力把指定控制器写入 subtree_control（必须逐个写，部分内核不支持一次写多个）。
func ensureCtrls(file string, ctrls []string) {
	for _, c := range ctrls {
		if cgHasCtrl(file, c) {
			continue
		}
		_ = writeCg(file, "+"+c)
	}
}

// ensureCgLimits 确保 cgroup v2 层级与 limits 分组存在，返回 limits 目录。
// 默认子系统：/sys/fs/cgroup/linuxbox/limits
// 其它子系统：/sys/fs/cgroup/linuxbox/<id>/limits
func ensureCgLimits(id string) (string, error) {
	if !cgroup2OK() {
		return "", errors.New("cgroup v2 不可用")
	}
	ensureCtrls(filepath.Join(cgroup2Root, "cgroup.subtree_control"), []string{"cpu", "memory"})
	lb := filepath.Join(cgroup2Root, "linuxbox")
	if err := os.MkdirAll(lb, 0o755); err != nil {
		return "", err
	}
	if id != "" && id != defaultSubID {
		ensureCtrls(filepath.Join(lb, "cgroup.subtree_control"), []string{"cpu", "memory"})
		base := filepath.Join(lb, id)
		if err := os.MkdirAll(base, 0o755); err != nil {
			return "", err
		}
		ensureCtrls(filepath.Join(base, "cgroup.subtree_control"), []string{"cpu", "memory"})
		dir := filepath.Join(base, "limits")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		return dir, nil
	}
	ensureCtrls(filepath.Join(lb, "cgroup.subtree_control"), []string{"cpu", "memory"})
	dir := filepath.Join(lb, "limits")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// migrateToCgroup 把子系统相关进程迁入 limits 分组：netns 内进程 + 该子系统的 udhcpc。
func (e *Engine) migrateToCgroup(s *Sub, dir string) {
	seen := map[int]bool{}
	var pids []int
	if netnsExists(s.Namespace) {
		if out, err := runCmd(context.Background(), 5*time.Second, "ip", "netns", "pids", s.Namespace); err == nil {
			pids = append(pids, parsePidList(out)...)
		}
	}
	guest := guestIfOf(s)
	for _, pid := range findPids(func(argv []string) bool {
		if len(argv) == 0 || filepath.Base(argv[0]) != "udhcpc" {
			return false
		}
		for i, a := range argv {
			if a == "-i" && i+1 < len(argv) && argv[i+1] == guest {
				return true
			}
		}
		return false
	}) {
		pids = append(pids, pid)
	}
	procs := filepath.Join(dir, "cgroup.procs")
	for _, pid := range pids {
		if pid <= 1 || seen[pid] {
			continue
		}
		seen[pid] = true
		if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err != nil {
			continue
		}
		if cur, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid)); err == nil && strings.Contains(string(cur), "::"+dir) {
			continue
		}
		_ = writeCg(procs, strconv.Itoa(pid))
	}
}

// applyLimits 按子系统配置写入 cgroup v2 限值并迁移进程（尽力而为，不返回错误）。
func (e *Engine) applyLimits(s *Sub) {
	dir, err := ensureCgLimits(s.ID)
	if err != nil {
		return
	}
	// 先放开限值再写新值，避免已在该组的进程被旧限值触发 OOM
	_ = writeCg(filepath.Join(dir, "memory.max"), "max")
	_ = writeCg(filepath.Join(dir, "cpu.max"), "max 100000")
	if s.MemLimitMB > 0 {
		if err := writeCg(filepath.Join(dir, "memory.max"), strconv.Itoa(s.MemLimitMB*1048576)); err != nil {
			logf("写入 memory.max 失败: %v", err)
		}
	}
	if s.CPULimitPct > 0 {
		if err := writeCg(filepath.Join(dir, "cpu.max"), fmt.Sprintf("%d 100000", s.CPULimitPct*1000)); err != nil {
			logf("写入 cpu.max 失败: %v", err)
		}
	}
	e.migrateToCgroup(s, dir)
}

// limitsInfo 读取配置值与 cgroup 实际生效值（对应原版 info 的 limits 字段）。
func limitsInfo(s *Sub) LimitsInfo {
	info := LimitsInfo{MemMB: s.MemLimitMB, CPUPct: s.CPULimitPct}
	dir := cgLimitsDir(s.ID)
	if !dirExists(dir) {
		info.MemEffMB = s.MemLimitMB
		info.CPUEffPct = s.CPULimitPct
		return info
	}
	if v := readTrim(filepath.Join(dir, "memory.max")); v != "" && v != "max" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			info.MemEffMB = int(n / 1048576)
		}
	}
	if f := strings.Fields(readTrim(filepath.Join(dir, "cpu.max"))); len(f) == 2 {
		q, e1 := strconv.Atoi(f[0])
		p, e2 := strconv.Atoi(f[1])
		if e1 == nil && e2 == nil && q > 0 && p > 0 {
			info.CPUEffPct = q * 100 / p
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "cgroup.procs")); err == nil {
		for _, ln := range strings.Split(string(b), "\n") {
			if strings.TrimSpace(ln) != "" {
				info.Procs++
			}
		}
	}
	if info.MemEffMB == 0 {
		info.MemEffMB = s.MemLimitMB
	}
	if info.CPUEffPct == 0 {
		info.CPUEffPct = s.CPULimitPct
	}
	return info
}
