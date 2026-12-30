package runtimeenv

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// makeFakeELF 生成一个只含 ELF64 头 + 一个 PT_INTERP 程序头的最小 ELF 文件。
func makeFakeELF(t *testing.T, interp string, slot int) []byte {
	t.Helper()
	if slot < len(interp)+1 {
		t.Fatalf("slot %d 小于解释器长度 %d+1", slot, len(interp))
	}
	const ehdrSize, phdrSize = 64, 56
	interpOff := uint64(ehdrSize + phdrSize)
	buf := make([]byte, interpOff+uint64(slot))
	// ELF64 header (little endian)
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4] = 2                                        // ELFCLASS64
	buf[5] = 1                                        // ELFDATA2LSB
	buf[6] = 1                                        // EV_CURRENT
	binary.LittleEndian.PutUint16(buf[16:], 2)        // ET_EXEC
	binary.LittleEndian.PutUint16(buf[18:], 183)      // EM_AARCH64
	binary.LittleEndian.PutUint32(buf[20:], 1)        // EV_CURRENT
	binary.LittleEndian.PutUint64(buf[32:], ehdrSize) // e_phoff
	binary.LittleEndian.PutUint16(buf[52:], ehdrSize) // e_ehsize
	binary.LittleEndian.PutUint16(buf[54:], phdrSize) // e_phentsize
	binary.LittleEndian.PutUint16(buf[56:], 1)        // e_phnum
	// Program header: PT_INTERP
	ph := buf[64:120]
	binary.LittleEndian.PutUint32(ph[0:], 3) // PT_INTERP
	binary.LittleEndian.PutUint32(ph[4:], 4) // PF_R
	binary.LittleEndian.PutUint64(ph[8:], interpOff)
	binary.LittleEndian.PutUint64(ph[16:], 0)
	binary.LittleEndian.PutUint64(ph[24:], 0)
	binary.LittleEndian.PutUint64(ph[32:], uint64(slot))
	binary.LittleEndian.PutUint64(ph[40:], uint64(slot))
	binary.LittleEndian.PutUint64(ph[48:], 1)
	copy(buf[interpOff:], interp)
	return buf
}

func TestHostNeedsMuslCompat(t *testing.T) {
	if !hostNeedsMuslCompat("linux", "aarch64", func(p string) bool { return false }) {
		t.Fatal("缺少 /lib/ld-musl-aarch64.so.1 的 Linux 宿主应判定需要兼容层")
	}
	if hostNeedsMuslCompat("linux", "aarch64", func(p string) bool { return p == "/lib/ld-musl-aarch64.so.1" }) {
		t.Fatal("已有 musl 加载器的宿主不应需要兼容层")
	}
	if !hostNeedsMuslCompat("linux", "x86_64", func(p string) bool { return false }) {
		t.Fatal("x86_64 缺失加载器应判定需要兼容层")
	}
	if hostNeedsMuslCompat("windows", "aarch64", func(p string) bool { return false }) {
		t.Fatal("非 Linux 不应启用兼容层")
	}
	if hostNeedsMuslCompat("linux", "mips", func(p string) bool { return false }) {
		t.Fatal("非支持架构不应启用兼容层")
	}
	if got := maxInterpPathLen("aarch64"); got != 25 {
		t.Fatalf("aarch64 解释器槽位上限=%d want 25", got)
	}
	if got := maxInterpPathLen("x86_64"); got != 24 {
		t.Fatalf("x86_64 解释器槽位上限=%d want 24", got)
	}
}

func TestPatchMuslInterp(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "python3.13")
	orig := makeFakeELF(t, "/lib/ld-musl-aarch64.so.1", 26)
	if err := os.WriteFile(file, orig, 0o755); err != nil {
		t.Fatal(err)
	}
	link := "/mnt/usb1_1/dev-env/m"
	ok, err := patchMuslInterp(file, link)
	if err != nil || !ok {
		t.Fatalf("首次改写应成功：ok=%v err=%v", ok, err)
	}
	got, _ := os.ReadFile(file)
	// 原解释器槽位在 120（64+56），长度 26
	slot := got[120 : 120+26]
	if string(bytes.TrimRight(slot, "\x00")) != link {
		t.Fatalf("改写后解释器=%q want %q", bytes.TrimRight(slot, "\x00"), link)
	}
	if !bytes.HasPrefix(got[:120], orig[:120]) {
		t.Fatal("改写不应影响 ELF 头与程序头")
	}
	// 已改写后再次调用为幂等
	if ok, err := patchMuslInterp(file, link); err != nil || ok {
		t.Fatalf("重复改写应跳过：ok=%v err=%v", ok, err)
	}
}

func TestPatchMuslInterpSkipsNonMusl(t *testing.T) {
	dir := t.TempDir()
	// glibc 解释器的二进制不应被改写
	glibcFile := filepath.Join(dir, "deno.bin")
	orig := makeFakeELF(t, "/lib/ld-linux-aarch64.so.1", 27)
	if err := os.WriteFile(glibcFile, orig, 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, err := patchMuslInterp(glibcFile, "/mnt/usb1_1/dev-env/m"); err != nil || ok {
		t.Fatalf("glibc 解释器不应被改写：ok=%v err=%v", ok, err)
	}
	after, _ := os.ReadFile(glibcFile)
	if !bytes.Equal(after, orig) {
		t.Fatal("glibc 解释器文件内容被意外修改")
	}
	// 非 ELF（shell 脚本）应直接跳过
	script := filepath.Join(dir, "pip")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, err := patchMuslInterp(script, "/mnt/usb1_1/dev-env/m"); err != nil || ok {
		t.Fatalf("脚本不应被改写：ok=%v err=%v", ok, err)
	}
	// 解释器槽位放不下短路径时应报错且不破坏原文件
	small := filepath.Join(dir, "small")
	smallOrig := makeFakeELF(t, "/lib/ld-musl-aarch64.so.1", 26)
	if err := os.WriteFile(small, smallOrig, 0o755); err != nil {
		t.Fatal(err)
	}
	longLink := "/mnt/very_long_usb_mount_name/dev-env/m"
	if ok, err := patchMuslInterp(small, longLink); err == nil || ok {
		t.Fatalf("过长短路径应报错：ok=%v err=%v", ok, err)
	}
	if after, _ := os.ReadFile(small); !bytes.Equal(after, smallOrig) {
		t.Fatal("槽位不足时不应改动文件")
	}
}

func TestWriteMuslLoader(t *testing.T) {
	dir := t.TempDir()
	for _, arch := range []string{"aarch64", "x86_64"} {
		dst := filepath.Join(dir, "ld-musl-"+arch+".so.1")
		if err := writeMuslLoader(dst, arch); err != nil {
			t.Fatalf("解出 %s 加载器失败：%v", arch, err)
		}
		raw, err := os.ReadFile(dst)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) < 500*1024 || !bytes.HasPrefix(raw, []byte{0x7f, 'E', 'L', 'F'}) {
			t.Fatalf("%s 加载器内容异常：%d 字节", arch, len(raw))
		}
		if _, err := os.Stat(dst + ".tmp"); !os.IsNotExist(err) {
			t.Fatalf("临时文件未清理：%v", err)
		}
	}
	// 缺少资源的架构应报错
	if err := writeMuslLoader(filepath.Join(dir, "bad"), "mips"); err == nil || !strings.Contains(err.Error(), "musl") {
		t.Fatalf("未知架构应报缺少资源：%v", err)
	}
}

func TestPatchMuslTree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上 chmod 无法保留执行位")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "bin", "tool")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, makeFakeELF(t, "/lib/ld-musl-aarch64.so.1", 26), 0o755); err != nil {
		t.Fatal(err)
	}
	glibc := filepath.Join(dir, "bin", "other")
	if err := os.WriteFile(glibc, makeFakeELF(t, "/lib/ld-linux-aarch64.so.1", 27), 0o755); err != nil {
		t.Fatal(err)
	}
	notExec := filepath.Join(dir, "bin", "data")
	if err := os.WriteFile(notExec, makeFakeELF(t, "/lib/ld-musl-aarch64.so.1", 26), 0o644); err != nil {
		t.Fatal(err)
	}
	link := "/mnt/usb1_1/dev-env/m"
	n, failed := patchMuslTree(dir, link)
	if n != 1 || failed != 0 {
		t.Fatalf("patchMuslTree n=%d failed=%d want 1/0", n, failed)
	}
	got, _ := os.ReadFile(exe)
	if !strings.Contains(string(got[120:146]), link) {
		t.Fatal("可执行文件解释器未改写")
	}
	// 无执行位的数据文件不改写
	if raw, _ := os.ReadFile(notExec); bytes.Contains(raw[120:146], []byte(link)) {
		t.Fatal("非可执行文件不应被改写")
	}
	// 再次扫描不再改写
	if n2, _ := patchMuslTree(dir, link); n2 != 0 {
		t.Fatalf("重复扫描应改写 0 个，实际 %d", n2)
	}
}
