package subsys

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Disk 描述一个可用于安装子系统的存储位置（移植自原版 disks.sh 的三类扫描）。
type Disk struct {
	ID         string `json:"id"`   // internal | mnt:<挂载点> | dev:/dev/<分区>
	Kind       string `json:"kind"` // internal | mounted | unmounted
	Dev        string `json:"dev"`
	FS         string `json:"fs"`
	Model      string `json:"model"`
	SizeKB     int64  `json:"size_kb"`
	FreeKB     int64  `json:"free_kb"` // 未挂载为 -1
	Mount      string `json:"mount"`
	DataDir    string `json:"data_dir"`
	Internal   bool   `json:"internal"`
	Selectable bool   `json:"selectable"`
	Reason     string `json:"reason"`
	Removable  bool   `json:"removable"`
	UUID       string `json:"uuid"`
}

// MountEntry 是 /proc/self/mountinfo 的一行。
type MountEntry struct {
	ID         int
	Parent     int
	MajMin     string
	Root       string
	MountPoint string
	Options    string
	FSType     string
	Source     string
	SuperOpts  string
}

// parseMountInfo 解析 mountinfo 文本。
func parseMountInfo(data string) []MountEntry {
	var out []MountEntry
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " - ", 2)
		if len(parts) != 2 {
			continue
		}
		lf := strings.Fields(parts[0])
		rf := strings.Fields(parts[1])
		if len(lf) < 6 || len(rf) < 2 {
			continue
		}
		id, _ := strconv.Atoi(lf[0])
		parent, _ := strconv.Atoi(lf[1])
		out = append(out, MountEntry{
			ID: id, Parent: parent, MajMin: lf[2], Root: lf[3], MountPoint: lf[4],
			Options: lf[5], FSType: rf[0], Source: rf[1],
		})
		if len(rf) > 2 {
			out[len(out)-1].SuperOpts = strings.Join(rf[2:], " ")
		}
	}
	return out
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// mountInfoCur 返回当前挂载表。
func mountInfoCur() []MountEntry {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	return parseMountInfo(string(b))
}

func mountAt(entries []MountEntry, mp string) *MountEntry {
	for i := range entries {
		if entries[i].MountPoint == mp {
			return &entries[i]
		}
	}
	return nil
}

// blockNameOf 由 maj:min 查块设备名（如 179:6 → mmcblk0p6）。
func blockNameOf(majmin string) string {
	if majmin == "" {
		return ""
	}
	target, err := os.Readlink(path.Join("/sys/dev/block", majmin))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

func diskNameOf(name string) string {
	if name == "" {
		return ""
	}
	if _, err := os.Stat(path.Join("/sys/class/block", name, "partition")); err == nil {
		target, err := os.Readlink(path.Join("/sys/class/block", name))
		if err == nil {
			return filepath.Base(filepath.Dir(target))
		}
	}
	return name
}

func diskModelOf(name string) string {
	d := diskNameOf(name)
	if d == "" {
		return ""
	}
	for _, f := range []string{"device/model", "device/name"} {
		if v := readTrim(path.Join("/sys/block", d, f)); v != "" {
			return cleanDiskField(v)
		}
	}
	return ""
}

func cleanDiskField(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '|' || r < 0x20 {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

func diskRemovable(name string) bool {
	d := diskNameOf(name)
	return d != "" && readTrim(path.Join("/sys/block", d, "removable")) == "1"
}

// fsOKName 统一文件系统显示名（ext2/3/4 均按 ext4）。
func fsOKName(fs string) string {
	switch fs {
	case "ext2", "ext3", "ext4":
		return "ext4"
	}
	return fs
}

func fsSupported(fs string) bool {
	switch fs {
	case "ext2", "ext3", "ext4", "f2fs", "btrfs", "xfs":
		return true
	}
	return false
}

func readAtBytes(file string, off int64, n int) ([]byte, bool) {
	f, err := os.Open(file)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, off); err != nil {
		return nil, false
	}
	return buf, true
}

// sniffFS 通过魔数识别块设备上的文件系统（不依赖 blkid）。
func sniffFS(dev string) string {
	st, err := os.Stat(dev)
	if err != nil || st.IsDir() {
		return ""
	}
	if b, ok := readAtBytes(dev, 0, 4); ok && hex.EncodeToString(b) == "58465342" {
		return "xfs"
	}
	if b, ok := readAtBytes(dev, 3, 8); ok {
		h := hex.EncodeToString(b)
		if h == "4558464154202020" {
			return "exfat"
		}
		if h == "4e54465320202020" {
			return "ntfs"
		}
	}
	if b, ok := readAtBytes(dev, 54, 5); ok {
		switch hex.EncodeToString(b) {
		case "4641543132", "4641543136", "4641542020":
			return "vfat"
		}
	}
	if b, ok := readAtBytes(dev, 82, 5); ok && hex.EncodeToString(b) == "4641543332" {
		return "vfat"
	}
	if b, ok := readAtBytes(dev, 1080, 2); ok && hex.EncodeToString(b) == "53ef" {
		return "ext4"
	}
	if b, ok := readAtBytes(dev, 1024, 4); ok && hex.EncodeToString(b) == "1020f5f2" {
		return "f2fs"
	}
	if b, ok := readAtBytes(dev, 64*1024+64, 8); ok && hex.EncodeToString(b) == "5f42485266535f4d" {
		return "btrfs"
	}
	if b, ok := readAtBytes(dev, 4086, 10); ok && hex.EncodeToString(b) == "53574150535041434532" {
		return "swap"
	}
	return ""
}

// extUUID 读取 ext2/3/4 分区的 UUID（全零视为无）。
func extUUID(dev string) string {
	if b, ok := readAtBytes(dev, 1080, 2); !ok || hex.EncodeToString(b) != "53ef" {
		return ""
	}
	b, ok := readAtBytes(dev, 1128, 16)
	if !ok || len(b) != 16 {
		return ""
	}
	allZero := true
	for _, c := range b {
		if c != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return ""
	}
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// findExtUUID 在所有块设备中按 UUID 找当前设备名（盘符漂移时用）。
func findExtUUID(uuid string) string {
	if uuid == "" {
		return ""
	}
	ents, err := os.ReadDir("/sys/class/block")
	if err != nil {
		return ""
	}
	for _, e := range ents {
		n := e.Name()
		if skipBlockName(n) {
			continue
		}
		if _, err := os.Stat("/dev/" + n); err != nil {
			continue
		}
		if extUUID("/dev/"+n) == uuid {
			return n
		}
	}
	return ""
}

func skipBlockName(n string) bool {
	for _, p := range []string{"loop", "ram", "zram", "nbd", "dm-", "md", "mtdblock", "sr", "fd"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func mountSkipPoint(mp string) bool {
	if mp == "" || mp == "/" {
		return true
	}
	skip := []string{"/boot", "/rom", "/overlay", "/tmp", "/dev", "/proc", "/sys", "/run", "/usr", "/var", "/opt/linuxbox"}
	for _, p := range skip {
		if mp == p || strings.HasPrefix(mp, p+"/") {
			return true
		}
	}
	if strings.HasSuffix(mp, "/rootfs") || strings.Contains(mp, "/rootfs/") {
		return true
	}
	return false
}

// parseRemoteMounts 解析 mountinfo 得到"已挂载外置分区"列表（排除系统/虚拟/子系统自身挂载），便于单测。
func scanMountedFrom(entries []MountEntry, dataDir string, space func(string) (int64, int64), devExists func(string) bool) []Disk {
	var out []Disk
	for _, e := range entries {
		if e.MajMin == "" || strings.HasPrefix(e.MajMin, "0:") {
			continue
		}
		mp := e.MountPoint
		if mountSkipPoint(mp) {
			continue
		}
		if dataDir != "" && (mp == dataDir || strings.HasPrefix(mp, dataDir+"/")) {
			continue
		}
		name := blockNameOf(e.MajMin)
		if name == "" || !devExists("/dev/"+name) {
			continue
		}
		if readTrim(path.Join("/sys/class/block", name, "ro")) == "1" {
			continue
		}
		fsName := fsOKName(e.FSType)
		d := Disk{
			ID: "mnt:" + mp, Kind: "mounted", Dev: "/dev/" + name, FS: fsName,
			Model: diskModelOf(name), Mount: mp, DataDir: strings.TrimRight(mp, "/") + "/linuxbox",
			Selectable: true, Removable: diskRemovable(name),
		}
		if space != nil {
			d.SizeKB, d.FreeKB = space(mp)
		}
		if !fsSupported(fsName) {
			d.Selectable = false
			d.Reason = "不支持 " + fsName + " 文件系统（需 ext4 / f2fs）"
		}
		if strings.HasPrefix(fsName, "fuse") {
			d.Selectable = false
			d.Reason = "不支持 FUSE 文件系统（需内核 ext4 / f2fs）"
		}
		if fsName == "ext4" {
			d.UUID = extUUID("/dev/" + name)
		}
		out = append(out, d)
	}
	return out
}

func scanInternal(dataDir string, entries []MountEntry) []Disk {
	probe := "/opt"
	if _, err := os.Stat(probe); err != nil {
		probe = "/"
	}
	tot, free := fsSpaceKB(probe)
	mp := probe
	if me := mountAt(entries, probe); me == nil && probe != "/" {
		// /opt 可能只是根分区的子目录，mountinfo 里没有单独挂载点：退回到 / 所在挂载
		mp = "/"
	}
	me := mountAt(entries, mp)
	if me == nil {
		me = mountAt(entries, "/")
	}
	fsName := "unknown"
	majmin := ""
	if me != nil {
		fsName = me.FSType
		majmin = me.MajMin
	}
	if fsName == "overlay" {
		if ov := mountAt(entries, "/overlay"); ov != nil {
			fsName, majmin = ov.FSType, ov.MajMin
		}
	}
	dev := "overlay"
	if majmin != "" && !strings.HasPrefix(majmin, "0:") {
		if n := blockNameOf(majmin); n != "" {
			dev = n
		}
	}
	d := Disk{
		ID: "internal", Kind: "internal", Dev: "/dev/" + dev, FS: fsName,
		Model: diskModelOf(dev), SizeKB: tot, FreeKB: free, Mount: mp,
		DataDir: "/opt/linuxbox", Internal: true, Selectable: true,
	}
	switch fsName {
	case "squashfs", "iso9660", "udf", "tmpfs":
		d.Selectable = false
		d.Reason = "不支持的文件系统 " + fsName
	}
	if fsName == "ext4" && dev != "overlay" {
		d.UUID = extUUID("/dev/" + dev)
	}
	return []Disk{d}
}

func scanUnmounted(entries []MountEntry, devExists func(string) bool) []Disk {
	mounted := map[string]bool{}
	for _, e := range entries {
		mounted[e.MajMin] = true
	}
	var out []Disk
	ents, err := os.ReadDir("/sys/block")
	if err != nil {
		return nil
	}
	for _, e := range ents {
		dn := e.Name()
		if skipBlockName(dn) {
			continue
		}
		var cands []string
		sub, err := os.ReadDir(path.Join("/sys/block", dn))
		if err == nil {
			for _, s := range sub {
				if _, err := os.Stat(path.Join("/sys/block", dn, s.Name(), "partition")); err == nil {
					cands = append(cands, s.Name())
				}
			}
		}
		if len(cands) == 0 {
			cands = []string{dn}
		}
		for _, n := range cands {
			if !devExists("/dev/" + n) {
				continue
			}
			if readTrim(path.Join("/sys/class/block", n, "ro")) == "1" {
				continue
			}
			mm := readTrim(path.Join("/sys/class/block", n, "dev"))
			if mm == "" || mounted[mm] {
				continue
			}
			szRaw := readTrim(path.Join("/sys/class/block", n, "size"))
			sz, _ := strconv.ParseInt(szRaw, 10, 64)
			kb := sz * 512 / 1024
			if kb < 32768 {
				continue
			}
			fsRaw := sniffFS("/dev/" + n)
			if fsRaw == "swap" {
				continue
			}
			mnt := "/mnt/lbx-" + n
			d := Disk{
				ID: "dev:/dev/" + n, Kind: "unmounted", Dev: "/dev/" + n, FS: fsRaw,
				Model: diskModelOf(n), SizeKB: kb, FreeKB: -1, Mount: mnt,
				DataDir: mnt + "/linuxbox", Selectable: true, Removable: diskRemovable(n),
			}
			if fsRaw == "" {
				d.FS = "未格式化"
				d.Selectable = false
				d.Reason = "未识别到文件系统，需先格式化为 ext4 / f2fs"
			} else {
				d.FS = fsOKName(fsRaw)
				if fsSupported(d.FS) {
					if d.FS == "ext4" {
						d.UUID = extUUID("/dev/" + n)
					}
				} else {
					d.Selectable = false
					d.Reason = "不支持 " + d.FS + " 文件系统（需格式化为 ext4 / f2fs）"
				}
			}
			out = append(out, d)
		}
	}
	return out
}

// scanDisks 扫描全部可用磁盘：内置存储 → 已挂载外置分区 → 未挂载分区。
func scanDisks(dataDir string) []Disk {
	entries := mountInfoCur()
	exists := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}
	out := scanInternal(dataDir, entries)
	out = append(out, scanMountedFrom(entries, dataDir, fsSpaceKB, exists)...)
	out = append(out, scanUnmounted(entries, exists)...)
	return out
}

// diskByID 按 id 查磁盘。
func diskByID(disks []Disk, id string) *Disk {
	for i := range disks {
		if disks[i].ID == id {
			return &disks[i]
		}
	}
	return nil
}

// bestDisk 返回推荐磁盘（不考虑内置：可用空间中剩余最多的外置盘；否则内置）。
func bestDisk(disks []Disk, dataDir string) *Disk {
	var sel []Disk
	for _, d := range disks {
		if !d.Selectable || d.Internal {
			continue
		}
		if dataDir != "" && samePathPrefix(d.Mount, dataDir) {
			continue
		}
		if d.Kind == "unmounted" {
			continue
		}
		sel = append(sel, d)
	}
	sort.SliceStable(sel, func(i, j int) bool { return sel[i].FreeKB > sel[j].FreeKB })
	if len(sel) > 0 {
		return &sel[0]
	}
	for i := range disks {
		if disks[i].ID == "internal" {
			return &disks[i]
		}
	}
	return nil
}

func samePathPrefix(prefix, p string) bool {
	prefix = strings.TrimRight(prefix, "/")
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

// mountedAt 判断 mountpoint 是否已挂载（读 /proc/mounts）。
func mountedAt(mp string) bool {
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && strings.ReplaceAll(f[1], "\\040", " ") == mp {
			return true
		}
	}
	return false
}

// mountDisk 挂载未挂载的目标分区（必要时尝试 modprobe 文件系统模块）。
func mountDisk(d *Disk) error {
	if d.Kind != "unmounted" {
		return nil
	}
	if mountedAt(d.Mount) {
		return nil
	}
	if err := os.MkdirAll(d.Mount, 0o755); err != nil {
		return fmt.Errorf("创建挂载点 %s 失败: %v", d.Mount, err)
	}
	fs := d.FS
	if fs == "" || fs == "未格式化" {
		return fmt.Errorf("分区 %s 未识别到文件系统", d.Dev)
	}
	try := func() error {
		cmd := exec.Command("mount", "-t", fs, "-o", "rw,noatime", d.Dev, d.Mount)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	err := try()
	if err == nil {
		return nil
	}
	mod := map[string]string{"ext4": "ext4", "f2fs": "f2fs", "xfs": "xfs", "btrfs": "btrfs"}[fs]
	if mod != "" {
		_ = exec.Command("modprobe", mod).Run()
		if err2 := try(); err2 == nil {
			return nil
		}
	}
	return fmt.Errorf("无法挂载所选硬盘 %s 到 %s（请检查分区文件系统与内核模块）", d.Dev, d.Mount)
}

// ensureDataMount 开机/重启后若数据目录所在分区未挂载，按配置自动挂载（按 UUID 找回漂移的盘符）。
func ensureDataMount(s *Sub) error {
	if s.DiskDev == "" || s.DiskMnt == "" || s.DiskMnt == "/" {
		return nil
	}
	if mountedAt(s.DiskMnt) {
		return nil
	}
	dev := s.DiskDev
	uuid := s.DiskUUID
	if uuid != "" {
		cur := ""
		if extUUID(dev) != "" {
			cur = extUUID(dev)
		}
		if cur != uuid {
			if n := findExtUUID(uuid); n != "" {
				dev = "/dev/" + n
			}
		}
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		if st, err := os.Stat(dev); err == nil && !st.IsDir() {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("找不到数据盘 %s（需要挂载到 %s）", s.DiskDev, s.DiskMnt)
		}
		time.Sleep(time.Second)
	}
	if err := os.MkdirAll(s.DiskMnt, 0o755); err != nil {
		return err
	}
	fs := s.DiskFS
	if fs == "" {
		fs = "auto"
	}
	cmd := exec.Command("mount", "-t", fs, "-o", "rw,noatime", dev, s.DiskMnt)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("挂载数据盘 %s -> %s 失败: %v %s", dev, s.DiskMnt, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// dirSizeKB 统计目录占用（KB；不跨挂载点，跳过伪文件系统目录），用于 rootfs 占用展示/空间检查。
func dirSizeKB(root string) int64 {
	if _, err := os.Stat(root); err != nil {
		return 0
	}
	var total int64
	skip := map[string]bool{"proc": true, "sys": true, "dev": true, "run": true, "tmp": true}
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if p != root {
			rel, err := filepath.Rel(root, p)
			if err == nil && !strings.Contains(rel, string(os.PathSeparator)) && info.IsDir() && skip[rel] {
				return filepath.SkipDir
			}
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		} else if info.Mode()&os.ModeSymlink != 0 {
			total += int64(len(info.Name()))
		}
		return nil
	})
	// 块占用按 1KB 向上取整，近似 du -sk
	return (total + 1023) / 1024
}

var errNoDisk = errors.New("没有可用磁盘")
