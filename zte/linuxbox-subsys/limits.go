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

const (
	cgroup2DefaultRoot = "/sys/fs/cgroup"
	// cgroup2UnifiedDir 是宿主修复挂载 cgroup2 的默认位置（原厂固件 /sys/fs/cgroup 下已有 v1 层级）。
	cgroup2UnifiedDir = "/sys/fs/cgroup/unified"
)

// cgroupV1Base 是 cgroup v1 挂载根（测试可覆盖为临时目录）。
var cgroupV1Base = "/sys/fs/cgroup"

// LimitsInfo 是某子系统资源限制的配置值与实际生效值（cgroup v2 或 v1）。
type LimitsInfo struct {
	MemMB     int `json:"mem_mb"`
	CPUPct    int `json:"cpu_pct"`
	MemEffMB  int `json:"mem_eff_mb"`
	CPUEffPct int `json:"cpu_eff_pct"`
	Procs     int `json:"procs"`
}

// cgroup2Root 返回已挂载的 cgroup2 根目录（支持 /sys/fs/cgroup、/sys/fs/cgroup/unified 及任意挂载点），
// 未挂载时返回空串。
func cgroup2Root() string {
	for _, dir := range []string{cgroup2DefaultRoot, cgroup2UnifiedDir} {
		if fi, err := os.Stat(filepath.Join(dir, "cgroup.controllers")); err == nil && !fi.IsDir() {
			return dir
		}
	}
	raw, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		f := strings.Fields(ln)
		if len(f) < 3 || f[2] != "cgroup2" {
			continue
		}
		mp := strings.ReplaceAll(f[1], `\040`, " ")
		if fi, err := os.Stat(filepath.Join(mp, "cgroup.controllers")); err == nil && !fi.IsDir() {
			return mp
		}
	}
	return ""
}

// cgroup2Base 返回 cgroup2 根目录（未挂载时回退默认路径，供路径计算与单测使用）。
func cgroup2Base() string {
	if r := cgroup2Root(); r != "" {
		return r
	}
	return cgroup2DefaultRoot
}

func cgroup2OK() bool { return cgroup2Root() != "" }

// cgroup2LimitsUsable 判断已挂载的 cgroup2 是否同时提供 memory 与 cpu 控制器。
// 原厂固件把这两个控制器绑定在 cgroup v1 上，此时 cgroup2 仅有 pids，需要走 cgroup v1 回退。
func cgroup2LimitsUsable() bool {
	r := cgroup2Root()
	if r == "" {
		return false
	}
	ctrls := filepath.Join(r, "cgroup.controllers")
	return cgHasCtrl(ctrls, "memory") && cgHasCtrl(ctrls, "cpu")
}

// cgroupV1Available 判断宿主是否同时挂载了 cgroup v1 的 memory 与 cpu 控制器。
func cgroupV1Available() bool {
	return fileExists(filepath.Join(cgroupV1Base, "memory", "cgroup.procs")) &&
		fileExists(filepath.Join(cgroupV1Base, "cpu", "cgroup.procs"))
}

// ensureCgroup2Mount 保证宿主挂载了 cgroup2（必要时挂载到 /sys/fs/cgroup/unified），幂等。
func ensureCgroup2Mount() (bool, error) {
	if cgroup2OK() {
		return true, nil
	}
	if err := os.MkdirAll(cgroup2UnifiedDir, 0o755); err != nil {
		return false, fmt.Errorf("创建 %s 失败：%w", cgroup2UnifiedDir, err)
	}
	mountBin := "mount"
	for _, cand := range []string{"/bin/mount", "/sbin/mount", "/usr/bin/mount", "/usr/sbin/mount"} {
		if fileExists(cand) {
			mountBin = cand
			break
		}
	}
	out, err := runCmd(context.Background(), 10*time.Second, mountBin, "-t", "cgroup2", "none", cgroup2UnifiedDir)
	if err != nil {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = err.Error()
		}
		return false, fmt.Errorf("挂载 cgroup2 失败：%s", msg)
	}
	if !cgroup2OK() {
		return false, errors.New("cgroup2 已执行挂载但未找到 cgroup.controllers")
	}
	return true, nil
}

// cgLimitsDir 返回某子系统的 cgroup v2 限值目录（默认子系统沿用 linuxbox/limits）。
func cgLimitsDir(id string) string {
	base := cgroup2Base()
	if id == "" || id == defaultSubID {
		return filepath.Join(base, "linuxbox", "limits")
	}
	return filepath.Join(base, "linuxbox", id, "limits")
}

// cgroupV1Dir 返回某子系统在 cgroup v1 控制器下的分组目录（memory / cpu 各自一棵）。
func cgroupV1Dir(ctrl, id string) string {
	d := filepath.Join(cgroupV1Base, ctrl, "linuxbox")
	if id != "" && id != defaultSubID {
		d = filepath.Join(d, id)
	}
	return d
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
// 默认子系统：<cgroup2>/linuxbox/limits
// 其它子系统：<cgroup2>/linuxbox/<id>/limits
func ensureCgLimits(id string) (string, error) {
	root := cgroup2Root()
	if root == "" {
		return "", errors.New("cgroup v2 不可用")
	}
	ensureCtrls(filepath.Join(root, "cgroup.subtree_control"), []string{"cpu", "memory"})
	lb := filepath.Join(root, "linuxbox")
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

// collectSubPids 收集需要迁入限值分组的进程：netns 内进程 + 该子系统的 udhcpc。
func (e *Engine) collectSubPids(s *Sub) []int {
	seen := map[int]bool{}
	var pids []int
	add := func(pid int) {
		if pid <= 1 || seen[pid] {
			return
		}
		seen[pid] = true
		if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err != nil {
			return
		}
		pids = append(pids, pid)
	}
	if netnsExists(s.Namespace) {
		if out, err := runCmd(context.Background(), 5*time.Second, "ip", "netns", "pids", s.Namespace); err == nil {
			for _, pid := range parsePidList(out) {
				add(pid)
			}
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
		add(pid)
	}
	return pids
}

// migrateToCgroup 把收集到的进程写入各目标 cgroup 的 cgroup.procs。
func (e *Engine) migrateToCgroup(s *Sub, dirs ...string) {
	pids := e.collectSubPids(s)
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		procs := filepath.Join(dir, "cgroup.procs")
		for _, pid := range pids {
			_ = writeCg(procs, strconv.Itoa(pid))
		}
	}
}

// applyLimits 按子系统配置写入 cgroup 限值并迁移进程（尽力而为，不返回错误）。
// 优先 cgroup v2（memory+cpu 均可用）；原厂固件把控制器绑定在 v1 时回退到 cgroup v1。
func (e *Engine) applyLimits(s *Sub) {
	if cgroup2LimitsUsable() {
		if dir, err := ensureCgLimits(s.ID); err == nil {
			e.applyLimitsV2(s, dir)
			return
		} else {
			logf("准备 cgroup v2 分组失败（尝试回退 cgroup v1）: %v", err)
		}
	}
	if cgroupV1Available() {
		e.applyLimitsV1(s)
	}
}

func (e *Engine) applyLimitsV2(s *Sub, dir string) {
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

func (e *Engine) applyLimitsV1(s *Sub) {
	memDir, cpuDir := cgroupV1Dir("memory", s.ID), cgroupV1Dir("cpu", s.ID)
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		logf("创建 cgroup v1 memory 分组失败: %v", err)
	} else {
		val := "-1"
		if s.MemLimitMB > 0 {
			val = strconv.Itoa(s.MemLimitMB * 1048576)
		}
		if err := writeCg(filepath.Join(memDir, "memory.limit_in_bytes"), val); err != nil {
			logf("写入 memory.limit_in_bytes 失败: %v", err)
		}
	}
	if err := os.MkdirAll(cpuDir, 0o755); err != nil {
		logf("创建 cgroup v1 cpu 分组失败: %v", err)
	} else {
		_ = writeCg(filepath.Join(cpuDir, "cpu.cfs_period_us"), "100000")
		val := "-1"
		if s.CPULimitPct > 0 {
			val = strconv.Itoa(s.CPULimitPct * 1000)
		}
		if err := writeCg(filepath.Join(cpuDir, "cpu.cfs_quota_us"), val); err != nil {
			logf("写入 cpu.cfs_quota_us 失败: %v", err)
		}
	}
	e.migrateToCgroup(s, memDir, cpuDir)
}

// limitsInfo 读取配置值与 cgroup 实际生效值（优先 cgroup v2，其次 cgroup v1）。
func limitsInfo(s *Sub) LimitsInfo {
	info := LimitsInfo{MemMB: s.MemLimitMB, CPUPct: s.CPULimitPct}
	if cgroup2LimitsUsable() && dirExists(cgLimitsDir(s.ID)) {
		readLimitsV2(&info, cgLimitsDir(s.ID))
	} else if cgroupV1Available() {
		readLimitsV1(&info, s.ID)
	}
	if info.MemEffMB == 0 {
		info.MemEffMB = s.MemLimitMB
	}
	if info.CPUEffPct == 0 {
		info.CPUEffPct = s.CPULimitPct
	}
	return info
}

func readLimitsV2(info *LimitsInfo, dir string) {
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
	info.Procs = countCgProcs(filepath.Join(dir, "cgroup.procs"))
}

func readLimitsV1(info *LimitsInfo, id string) {
	memDir, cpuDir := cgroupV1Dir("memory", id), cgroupV1Dir("cpu", id)
	if v := readTrim(filepath.Join(memDir, "memory.limit_in_bytes")); v != "" && v != "-1" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 && n < 1<<50 {
			info.MemEffMB = int(n / 1048576)
		}
	}
	if f := strings.Fields(readTrim(filepath.Join(cpuDir, "cpu.cfs_period_us"))); len(f) == 1 {
		if qv := readTrim(filepath.Join(cpuDir, "cpu.cfs_quota_us")); qv != "" && qv != "-1" {
			p, e1 := strconv.Atoi(f[0])
			q, e2 := strconv.Atoi(qv)
			if e1 == nil && e2 == nil && q > 0 && p > 0 {
				info.CPUEffPct = q * 100 / p
			}
		}
	}
	info.Procs = countCgProcs(filepath.Join(memDir, "cgroup.procs"))
}

func countCgProcs(file string) int {
	n := 0
	if b, err := os.ReadFile(file); err == nil {
		for _, ln := range strings.Split(string(b), "\n") {
			if strings.TrimSpace(ln) != "" {
				n++
			}
		}
	}
	return n
}
