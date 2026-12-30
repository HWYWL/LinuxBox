package main

import (
	"encoding/binary"
	"testing"
	"time"
)

func ext4TestSuperblock(magic uint16, inodes, logBlock uint32) []byte {
	buf := make([]byte, 2048)
	sb := buf[1024:]
	binary.LittleEndian.PutUint32(sb[0:4], inodes)
	binary.LittleEndian.PutUint32(sb[24:28], logBlock)
	binary.LittleEndian.PutUint16(sb[56:58], magic)
	return buf
}

func TestParseProcMounts(t *testing.T) {
	data := []byte(`/dev/sda1 /mnt/usb1_1 ext4 rw,noatime 0 0
/dev/sdb1 /mnt/my\040disk vfat rw 0 0
tmpfs /mnt tmpfs rw,size=16k 0 0
bad line
`)
	ms := parseProcMounts(data)
	if len(ms) != 3 {
		t.Fatalf("len=%d want 3 (%+v)", len(ms), ms)
	}
	if ms[0].Device != "/dev/sda1" || ms[0].Mount != "/mnt/usb1_1" || ms[0].FS != "ext4" {
		t.Fatalf("entry0=%+v", ms[0])
	}
	if ms[1].Mount != "/mnt/my disk" || ms[1].FS != "vfat" {
		t.Fatalf("escaped entry=%+v", ms[1])
	}
	if ms[2].Device != "tmpfs" || ms[2].Mount != "/mnt" {
		t.Fatalf("entry2=%+v", ms[2])
	}
}

func TestIsExt4Superblock(t *testing.T) {
	if !isExt4Superblock(ext4TestSuperblock(0xEF53, 100, 2)) {
		t.Fatal("valid ext4 superblock rejected")
	}
	if isExt4Superblock(ext4TestSuperblock(0xEF53, 0, 2)) {
		t.Fatal("zero inode count should be rejected")
	}
	if isExt4Superblock(ext4TestSuperblock(0xEF53, 100, 7)) {
		t.Fatal("invalid log block size should be rejected")
	}
	if isExt4Superblock(ext4TestSuperblock(0x1234, 100, 2)) {
		t.Fatal("wrong magic should be rejected")
	}
	if isExt4Superblock(make([]byte, 512)) {
		t.Fatal("short buffer should be rejected")
	}
}

func TestSDDiskIndexAndMountPoint(t *testing.T) {
	cases := []struct {
		disk string
		idx  int
		mp   string
	}{
		{"sda", 1, "/mnt/usb1_1"},
		{"sdb", 2, "/mnt/usb2_3"},
		{"sdz", 26, "/mnt/usb26_1"},
		{"sdaa", 27, "/mnt/usb27_1"},
		{"sd", 1, "/mnt/usb1_1"},
		{"mmcblk0", 1, "/mnt/usb1_1"},
	}
	for _, c := range cases {
		if got := sdDiskIndex(c.disk); got != c.idx {
			t.Errorf("sdDiskIndex(%q)=%d want %d", c.disk, got, c.idx)
		}
		part := 1
		if c.disk == "sdb" {
			part = 3
		}
		if got := usbMountPointBase(c.disk, part); got != c.mp {
			t.Errorf("usbMountPointBase(%q,%d)=%q want %q", c.disk, part, got, c.mp)
		}
	}
}

func TestPlanUSBMounts(t *testing.T) {
	// 1) 单盘未挂载 → /mnt/usb1_1
	cands := []usbMountCandidate{{Disk: "sda", Part: 1, Dev: "/dev/sda1"}}
	acts := planUSBMounts(cands, nil)
	if len(acts) != 1 || acts[0].MountPoint != "/mnt/usb1_1" {
		t.Fatalf("planned=%+v", acts)
	}

	// 2) 该设备已经挂载（任意挂载点）→ 跳过
	ms := []procMount{{Device: "/dev/sda1", Mount: "/mnt/usb1_1", FS: "ext4"}}
	if acts := planUSBMounts(cands, ms); len(acts) != 0 {
		t.Fatalf("mounted device should be skipped: %+v", acts)
	}

	// 3) /mnt/usb1_1 被别的设备占用 → 顺延到 /mnt/usb2_1
	ms = []procMount{{Device: "/dev/sda2", Mount: "/mnt/usb1_1", FS: "vfat"}}
	acts = planUSBMounts(cands, ms)
	if len(acts) != 1 || acts[0].MountPoint != "/mnt/usb2_1" {
		t.Fatalf("occupied mountpoint should shift: %+v", acts)
	}

	// 4) 两个盘：原厂已把 sda(exfat) 挂到 usb1_1，sdb ext4 未挂 → usb2_1
	cands = []usbMountCandidate{
		{Disk: "sda", Part: 1, Dev: "/dev/sda1"},
		{Disk: "sdb", Part: 1, Dev: "/dev/sdb1"},
	}
	ms = []procMount{{Device: "/dev/sda1", Mount: "/mnt/usb1_1", FS: "exfat"}}
	acts = planUSBMounts(cands, ms)
	if len(acts) != 1 || acts[0].Dev != "/dev/sdb1" || acts[0].MountPoint != "/mnt/usb2_1" {
		t.Fatalf("two-disk plan: %+v", acts)
	}

	// 5) 同一盘多个 ext4 分区
	cands = []usbMountCandidate{
		{Disk: "sdb", Part: 1, Dev: "/dev/sdb1"},
		{Disk: "sdb", Part: 2, Dev: "/dev/sdb2"},
	}
	acts = planUSBMounts(cands, nil)
	if len(acts) != 2 || acts[0].MountPoint != "/mnt/usb2_1" || acts[1].MountPoint != "/mnt/usb2_2" {
		t.Fatalf("multi-partition plan: %+v", acts)
	}
}

func TestBlockDiskOfAndStaleUSBMounts(t *testing.T) {
	if got := blockDiskOf("/dev/sda1"); got != "sda" {
		t.Fatalf("blockDiskOf(sda1)=%q", got)
	}
	if got := blockDiskOf("/dev/sdaa12"); got != "sdaa" {
		t.Fatalf("blockDiskOf(sdaa12)=%q", got)
	}
	if got := blockDiskOf("/dev/sda"); got != "" {
		t.Fatalf("blockDiskOf(sda)=%q want empty (whole disk)", got)
	}

	mounts := []procMount{
		{Device: "/dev/sda1", Mount: "/mnt/usb1_1", FS: "ext4"},   // 拔出：dev 与 sys 都不在 → stale
		{Device: "/dev/sdb1", Mount: "/mnt/usb2_1", FS: "ext4"},   // 设备节点在 → 有效
		{Device: "/dev/sdc1", Mount: "/mnt/usb3_1", FS: "ext4"},   // dev 不在但 sys 块还在（枚举中）→ 保留
		{Device: "/dev/sdd1", Mount: "/mnt/data", FS: "ext4"},     // 非 usb 挂载点不碰
		{Device: "/dev/sde1", Mount: "/mnt/usbother", FS: "ext4"}, // 非 /mnt/usb<数字> 不碰
	}
	devOK := func(d string) bool { return d == "/dev/sdb1" || d == "/dev/sdd1" || d == "/dev/sde1" }
	diskOK := func(disk string) bool { return disk == "sdc" || disk == "sdd" || disk == "sde" }
	stale := staleUSBMounts(mounts, devOK, diskOK)
	if len(stale) != 1 || stale[0].Mount != "/mnt/usb1_1" {
		t.Fatalf("stale=%+v", stale)
	}
	// 全部有效时无 stale
	if got := staleUSBMounts(mounts, func(string) bool { return true }, func(string) bool { return true }); len(got) != 0 {
		t.Fatalf("no stale expected: %+v", got)
	}
}

func TestUSBMountStateRetry(t *testing.T) {
	st := &usbMountState{}
	t0 := time.Unix(1700000000, 0)
	if !st.canTry("/dev/sda1", t0) {
		t.Fatal("first attempt should be allowed")
	}
	st.markFail("/dev/sda1", t0)
	if st.canTry("/dev/sda1", t0.Add(usbMountRetry-time.Second)) {
		t.Fatal("should wait before retrying a failed device")
	}
	if !st.canTry("/dev/sda1", t0.Add(usbMountRetry)) {
		t.Fatal("retry should be allowed after backoff")
	}
	if !st.canTry("/dev/sdb1", t0) {
		t.Fatal("other devices are independent")
	}
	st.markOK("/dev/sda1")
	if !st.canTry("/dev/sda1", t0) {
		t.Fatal("success should clear the failure record")
	}
}
