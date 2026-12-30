package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// U 盘 ext4 自动挂载巡检。
//
// 背景：星云 MAX 的原厂固件只对 exFAT/VFAT 做插入与开机自动挂载；U 盘被
// 概览页「格式化为 ext4」后，内核能识别到 /dev/sdXN，但开机自动挂载的
// exFAT 流程会失败且不再重试，/mnt/usbN_P 不会出现。而「运行环境」默认
// 安装在 U 盘上，于是重启后终端/运行环境都看不到它。
//
// 本巡检只在「USB 块设备上的 ext4 分区」且「尚未挂载」时，按原厂命名
// /mnt/usb<盘序号>_<分区号> 挂载；已经由原厂挂载的盘（如 exFAT）不会触碰。
const (
	usbScanInterval = 5 * time.Second
	usbMountRetry   = 30 * time.Second
	usbMountTimeout = 20 * time.Second
)

type procMount struct {
	Device string
	Mount  string
	FS     string
}

type usbMountCandidate struct {
	Disk string // sda
	Part int    // 1
	Dev  string // /dev/sda1
}

type usbMountAction struct {
	usbMountCandidate
	MountPoint string // /mnt/usb1_1
}

// parseProcMounts 解析 /proc/mounts 内容，转义空格/制表符等八进制字段。
func parseProcMounts(data []byte) []procMount {
	out := make([]procMount, 0, 16)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		out = append(out, procMount{
			Device: unescapeMountField(fields[0]),
			Mount:  unescapeMountField(fields[1]),
			FS:     fields[2],
		})
	}
	return out
}

func unescapeMountField(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

// isExt4Superblock 判断从分区偏移 0 读到的缓冲区是否是 ext4 超级块
// （ext2/3/4 共用 0xEF53 魔数，挂载时统一用 -t ext4）。
func isExt4Superblock(buf []byte) bool {
	if len(buf) < 2048 {
		return false
	}
	sb := buf[1024:2048]
	magic := binary.LittleEndian.Uint16(sb[56:58])
	if magic != 0xEF53 {
		return false
	}
	inodes := binary.LittleEndian.Uint32(sb[0:4])
	logBlock := binary.LittleEndian.Uint32(sb[24:28])
	return inodes > 0 && logBlock <= 6 // 1 KiB ~ 64 KiB 块
}

// sdDiskIndex 返回 sdX 的盘序号（sda=1, sdb=2, sdaa=27…）。
func sdDiskIndex(disk string) int {
	if !strings.HasPrefix(disk, "sd") {
		return 1
	}
	n := 0
	for i := 2; i < len(disk); i++ {
		c := disk[i]
		if c < 'a' || c > 'z' {
			break
		}
		n = n*26 + int(c-'a') + 1
	}
	if n <= 0 {
		n = 1
	}
	return n
}

// usbMountPointBase 按原厂命名规则给出首选挂载点：/mnt/usb<盘序号>_<分区号>。
func usbMountPointBase(disk string, part int) string {
	return fmt.Sprintf("/mnt/usb%d_%d", sdDiskIndex(disk), part)
}

// planUSBMounts 决定这一轮需要挂载哪些候选分区。已按设备挂载的跳过；
// 首选挂载点被占用时顺延到下一个空的 usbN_<part>。
func planUSBMounts(cands []usbMountCandidate, mounts []procMount) []usbMountAction {
	mountedDev := make(map[string]bool, len(mounts))
	usedPoint := make(map[string]bool, len(mounts))
	for _, m := range mounts {
		mountedDev[m.Device] = true
		usedPoint[path.Clean(m.Mount)] = true
	}
	out := make([]usbMountAction, 0, len(cands))
	for _, c := range cands {
		if mountedDev[c.Dev] {
			continue
		}
		idx := sdDiskIndex(c.Disk)
		var mp string
		for try := 0; try < 16; try++ {
			mp = fmt.Sprintf("/mnt/usb%d_%d", idx+try, c.Part)
			if !usedPoint[mp] {
				break
			}
			mp = ""
		}
		if mp == "" {
			continue
		}
		usedPoint[mp] = true
		out = append(out, usbMountAction{usbMountCandidate: c, MountPoint: mp})
	}
	return out
}

// blockDiskOf 从设备路径提取磁盘名：/dev/sda1 → sda，/dev/sdaa12 → sdaa。
func blockDiskOf(dev string) string {
	base := path.Base(strings.TrimSpace(dev))
	i := len(base)
	for i > 0 && base[i-1] >= '0' && base[i-1] <= '9' {
		i--
	}
	if i == 0 || i == len(base) {
		return ""
	}
	return base[:i]
}

// staleUSBMounts 找出「设备节点与 sysfs 块设备都已消失」的 /mnt/usb* 挂载
// （U 盘被直接拔出的残留）。不清理的话重新插入后同名的 /dev/sda1 会被
// 误判为已挂载而不再挂载。
func staleUSBMounts(mounts []procMount, devExists, diskExists func(string) bool) []procMount {
	const prefix = "/mnt/usb"
	out := make([]procMount, 0, 1)
	for _, m := range mounts {
		mp := path.Clean(m.Mount)
		if !strings.HasPrefix(mp, prefix) || len(mp) <= len(prefix) || mp[len(prefix)] < '0' || mp[len(prefix)] > '9' {
			continue
		}
		if !strings.HasPrefix(m.Device, "/dev/sd") {
			continue
		}
		if devExists(m.Device) {
			continue
		}
		disk := blockDiskOf(m.Device)
		if disk == "" || diskExists(disk) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// cleanupStaleUSBMounts 清理已拔出 U 盘的残留挂载，返回清理后的挂载表。
func cleanupStaleUSBMounts(ctx context.Context, st *usbMountState, mounts []procMount, now time.Time) []procMount {
	stale := staleUSBMounts(mounts,
		func(d string) bool { _, err := os.Stat(d); return err == nil },
		func(disk string) bool { _, err := os.Stat(filepath.Join("/sys/block", disk)); return err == nil },
	)
	if len(stale) == 0 {
		return mounts
	}
	ubin := findUmountBin()
	if ubin == "" {
		return mounts
	}
	cleaned := false
	for _, m := range stale {
		key := "umount:" + m.Mount
		if !st.canTry(key, now) {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, usbMountTimeout)
		out, err := exec.CommandContext(cctx, ubin, "-l", m.Mount).CombinedOutput()
		cancel()
		if err != nil {
			st.markFail(key, now)
			log.Printf("清理已拔出 U 盘的残留挂载 %s 失败: %v（%s）", m.Mount, err, strings.TrimSpace(string(out)))
			continue
		}
		st.markOK(key)
		cleaned = true
		log.Printf("已清理已拔出 U 盘的残留挂载 %s（%s）", m.Mount, m.Device)
	}
	if !cleaned {
		return mounts
	}
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return mounts
	}
	return parseProcMounts(data)
}

// isUSBBlockPath 判断 sysfs 块设备是否为 USB 外接存储。
func isUSBBlockPath(sysBlock, disk string) bool {
	base := filepath.Join(sysBlock, disk)
	if real, err := filepath.EvalSymlinks(filepath.Join(base, "device")); err == nil {
		if strings.Contains(strings.ToLower(filepath.ToSlash(real)), "/usb") {
			return true
		}
	}
	if b, err := os.ReadFile(filepath.Join(base, "removable")); err == nil && strings.TrimSpace(string(b)) == "1" {
		return true
	}
	return false
}

// partitionIsExt4 打开分区读取超级块判断是否为 ext4。
func partitionIsExt4(devPath string) bool {
	f, err := os.Open(devPath)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 2048)
	if _, err := io.ReadFull(f, buf); err != nil {
		return false
	}
	return isExt4Superblock(buf)
}

// listUSBExt4Candidates 枚举 /sys/block/sd* 下 USB 盘的 ext4 分区。
func listUSBExt4Candidates(sysBlock, devDir string) []usbMountCandidate {
	entries, err := os.ReadDir(sysBlock)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "sd") && !strings.ContainsAny(n[2:], "0123456789") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	out := make([]usbMountCandidate, 0, len(names))
	for _, disk := range names {
		if !isUSBBlockPath(sysBlock, disk) {
			continue
		}
		subs, err := os.ReadDir(filepath.Join(sysBlock, disk))
		if err != nil {
			continue
		}
		parts := make([]int, 0, 4)
		for _, s := range subs {
			n := s.Name()
			if !strings.HasPrefix(n, disk) {
				continue
			}
			suffix := n[len(disk):]
			if suffix == "" {
				continue
			}
			pn, err := strconv.Atoi(suffix)
			if err != nil || pn <= 0 {
				continue
			}
			parts = append(parts, pn)
		}
		sort.Ints(parts)
		for _, pn := range parts {
			dev := filepath.Join(devDir, fmt.Sprintf("%s%d", disk, pn))
			if !partitionIsExt4(dev) {
				continue
			}
			out = append(out, usbMountCandidate{Disk: disk, Part: pn, Dev: dev})
		}
	}
	return out
}

func findMountBin() string {
	for _, p := range []string{"/bin/mount", "/sbin/mount", "/usr/bin/mount", "/usr/sbin/mount", "/kmodule/bin/mount"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0 {
			return p
		}
	}
	if p, err := exec.LookPath("mount"); err == nil {
		return p
	}
	return ""
}

// usbMountState 记录失败设备的上次尝试时间，避免每 5 秒刷失败日志。
type usbMountState struct {
	mu       sync.Mutex
	lastFail map[string]time.Time
}

func (s *usbMountState) canTry(dev string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.lastFail[dev]
	return !ok || now.Sub(t) >= usbMountRetry
}

func (s *usbMountState) markFail(dev string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastFail == nil {
		s.lastFail = map[string]time.Time{}
	}
	s.lastFail[dev] = now
}

func (s *usbMountState) markOK(dev string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.lastFail, dev)
}

var mountBinOnce struct {
	once sync.Once
	bin  string
}

func getMountBin() string {
	mountBinOnce.once.Do(func() { mountBinOnce.bin = findMountBin() })
	return mountBinOnce.bin
}

func findUmountBin() string {
	for _, p := range []string{"/bin/umount", "/sbin/umount", "/usr/bin/umount", "/usr/sbin/umount", "/kmodule/bin/umount"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0 {
			return p
		}
	}
	if p, err := exec.LookPath("umount"); err == nil {
		return p
	}
	return ""
}

var umountBinOnce struct {
	once sync.Once
	bin  string
}

func getUmountBin() string {
	umountBinOnce.once.Do(func() { umountBinOnce.bin = findUmountBin() })
	return umountBinOnce.bin
}

// scanUSBMounts 执行一轮巡检：清理已拔出 U 盘的残留挂载，然后挂载本轮
// 计划中的 ext4 USB 分区。
func scanUSBMounts(ctx context.Context, st *usbMountState) {
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return
	}
	mounts := cleanupStaleUSBMounts(ctx, st, parseProcMounts(data), time.Now())
	cands := listUSBExt4Candidates("/sys/block", "/dev")
	actions := planUSBMounts(cands, mounts)
	if len(actions) == 0 {
		return
	}
	bin := getMountBin()
	if bin == "" {
		log.Printf("U 盘自动挂载跳过：未找到 mount 工具")
		return
	}
	for _, a := range actions {
		now := time.Now()
		if !st.canTry(a.Dev, now) {
			continue
		}
		if err := os.MkdirAll(a.MountPoint, 0o755); err != nil {
			st.markFail(a.Dev, now)
			log.Printf("自动挂载 U 盘失败：创建挂载点 %s 出错: %v", a.MountPoint, err)
			continue
		}
		mctx, cancel := context.WithTimeout(ctx, usbMountTimeout)
		out, err := exec.CommandContext(mctx, bin, "-t", "ext4", "-o", "rw,noatime", a.Dev, a.MountPoint).CombinedOutput()
		cancel()
		if err != nil {
			st.markFail(a.Dev, now)
			log.Printf("自动挂载 U 盘 %s → %s 失败: %v（%s）", a.Dev, a.MountPoint, err, strings.TrimSpace(string(out)))
			continue
		}
		st.markOK(a.Dev)
		log.Printf("已自动挂载 ext4 U 盘 %s → %s", a.Dev, a.MountPoint)
	}
}

// runUSBAutoMount 在插件生命周期内周期巡检 ext4 U 盘并自动挂载。
func runUSBAutoMount(ctx context.Context) {
	if runtime.GOOS != "linux" {
		return
	}
	log.Printf("U 盘 ext4 自动挂载巡检已启动（每 %s 检查一次）", usbScanInterval)
	st := &usbMountState{}
	ticker := time.NewTicker(usbScanInterval)
	defer ticker.Stop()
	for {
		scanUSBMounts(ctx, st)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
