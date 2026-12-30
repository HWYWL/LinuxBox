package runtimeenv

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBusyboxCatalog(t *testing.T) {
	c := newCatalog()
	bb := c.Get("busybox")
	if bb == nil {
		t.Fatal("目录缺少 busybox 组件")
	}
	if bb.Title != "BusyBox" || bb.Dir != "busybox" || !bb.Sel || bb.DefaultKey != "138" {
		t.Fatalf("busybox 元数据异常: %+v", bb)
	}
	if got := c.Names(); got[len(got)-1] != "busybox" {
		t.Fatalf("busybox 应在清单末尾: %v", got)
	}
	// 仍受维护的版本（最新 / 上一版 / 稳定分支），按新到旧排列
	wantVers := []string{"1.38.0", "1.37.0", "1.36.1"}
	if len(bb.Options) != len(wantVers) {
		t.Fatalf("busybox 版本数=%d want %d", len(bb.Options), len(wantVers))
	}
	for i, o := range bb.Options {
		if o.Ver != wantVers[i] {
			t.Errorf("busybox[%d].Ver=%q want %q", i, o.Ver, wantVers[i])
		}
		if o.SizeMB <= 0 || o.SHA.Aarch64 == "" || o.SHA.X86_64 == "" {
			t.Errorf("busybox %s 缺少体积或 SHA256: %+v", o.Ver, o)
		}
		if !strings.Contains(o.URL.Aarch64, "busybox-static-"+o.Ver+"-r") || !strings.Contains(o.URL.X86_64, "busybox-static-"+o.Ver+"-r") {
			t.Errorf("busybox %s 固定地址异常: %+v", o.Ver, o.URL)
		}
		if len(busyboxAlpineBranches[o.Ver]) == 0 || bb.Option(o.Key) == nil {
			t.Errorf("busybox %s 缺少 Alpine 分支映射", o.Ver)
		}
	}
	if got := bb.Pick("nope"); got == nil || got.Key != "138" {
		t.Errorf("非法版本键应回退默认 138: %+v", got)
	}
	if got := bb.Pick("137"); got == nil || got.Ver != "1.37.0" {
		t.Errorf("选择 137 应得到 1.37.0: %+v", got)
	}
	if d := bb.DisplayFor(bb.Pick("138")); d != "1.38.0" {
		t.Errorf("display=%q", d)
	}
	if !strings.Contains(bb.Desc, "PATH 末尾") || !strings.Contains(bb.Desc, "head") {
		t.Errorf("desc 应说明追加 PATH 末尾并补齐命令: %q", bb.Desc)
	}
}

func TestBusyboxSourceURLs(t *testing.T) {
	e := newEngine(Config{StateDir: t.TempDir(), SystemLinks: true})
	bb := e.catalog.Get("busybox")
	mirror := "https://mirror.example.com/lbx/"
	for _, arch := range []string{"aarch64", "x86_64"} {
		opt := bb.Pick("138")
		urls := e.sourceURLs("busybox", opt, mirror, arch)
		file := "busybox-static-1.38.0-r13.apk"
		want := []string{
			mirror + file,
			"https://mirrors.aliyun.com/alpine/v3.25/main/" + arch + "/" + file,
			"https://mirrors.tuna.tsinghua.edu.cn/alpine/v3.25/main/" + arch + "/" + file,
			"https://dl-cdn.alpinelinux.org/alpine/v3.25/main/" + arch + "/" + file,
		}
		if len(urls) != len(want) {
			t.Fatalf("%s 候选数=%d want %d: %v", arch, len(urls), len(want), urls)
		}
		for i := range want {
			if urls[i] != want[i] {
				t.Errorf("%s [%d]=%q want %q", arch, i, urls[i], want[i])
			}
		}
	}
	// 无镜像时不再插入镜像前缀
	if urls := e.sourceURLs("busybox", bb.Pick("136"), "", "aarch64"); len(urls) != 3 || !strings.HasSuffix(urls[0], "/v3.20/main/aarch64/busybox-static-1.36.1-r31.apk") {
		t.Errorf("1.36.1 无镜像 urls=%v", urls)
	}
}

func TestPickBusyboxAPKName(t *testing.T) {
	html := `<a href="busybox-static-1.38.0-r9.apk">x</a>
<a href="busybox-static-1.38.0-r12.apk">x</a>
<a href="busybox-static-1.38.0-r13.apk">x</a>
<a href="busybox-static-1.37.0-r99.apk">x</a>
<a href="busybox-static-1.38.0-r7.apk.sha1">x</a>`
	if got := pickBusyboxAPKName(html, "1.38.0"); got != "busybox-static-1.38.0-r13.apk" {
		t.Fatalf("应选修订号最大且版本匹配的包: %q", got)
	}
	if got := pickBusyboxAPKName(html, "1.37.0"); got != "busybox-static-1.37.0-r99.apk" {
		t.Fatalf("1.37.0 选取异常: %q", got)
	}
	if got := pickBusyboxAPKName(html, "1.36.1"); got != "" {
		t.Fatalf("不存在的版本应返回空: %q", got)
	}
	if got := pickBusyboxAPKName("<html>没有包</html>", "1.38.0"); got != "" {
		t.Fatalf("无匹配应返回空: %q", got)
	}
}

// makeAPK 模拟 Alpine v3 apk：签名 tar.gz + 控制 tar.gz + 数据 tar.gz 串联，
// 数据流里放 bin/busybox.static。
func makeAPK(t *testing.T, busybox []byte, withTarget bool) string {
	t.Helper()
	tarGz := func(write func(tw *tar.Writer)) []byte {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		write(tw)
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	addFile := func(tw *tar.Writer, name, body string) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	sig := tarGz(func(tw *tar.Writer) {
		addFile(tw, ".SIGN.RSA.alpine-devel@lists.alpinelinux.org-616ae350.rsa.pub", "sig")
	})
	ctrl := tarGz(func(tw *tar.Writer) {
		addFile(tw, ".PKGINFO", "pkgname = busybox-static\npkgver = 1.38.0-r13\n")
		addFile(tw, "bin", "")
	})
	data := tarGz(func(tw *tar.Writer) {
		_ = tw.WriteHeader(&tar.Header{Name: "bin/busybox.static", Mode: 0o755, Size: int64(len(busybox)), Typeflag: tar.TypeReg})
		if _, err := tw.Write(busybox); err != nil {
			t.Fatal(err)
		}
		if withTarget {
			addFile(tw, "etc/busybox.conf", "x")
		}
	})
	all := append(append(append([]byte{}, sig...), ctrl...), data...)
	p := filepath.Join(t.TempDir(), "busybox.apk")
	if err := os.WriteFile(p, all, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractBusyboxAPK(t *testing.T) {
	body := []byte("\x7fELF-some-busybox-binary-payload")
	apk := makeAPK(t, body, true)
	out := filepath.Join(t.TempDir(), "out", "busybox.bin")
	if err := extractBusyboxAPK(apk, out); err != nil {
		t.Fatalf("extractBusyboxAPK: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("提取内容不一致: %q", got)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(out); err != nil || fi.Mode()&0o111 == 0 {
			t.Errorf("提取出的二进制应可执行: %v", fi.Mode())
		}
	}
	// 没有目标文件时应报错
	apk2 := makeAPK(t, nil, false)
	if err := extractBusyboxAPK(apk2, filepath.Join(t.TempDir(), "x")); err == nil {
		t.Error("缺少 bin/busybox.static 应报错")
	}
	if err := extractBusyboxAPK(filepath.Join(t.TempDir(), "nope.apk"), filepath.Join(t.TempDir(), "y")); err == nil {
		t.Error("不存在的文件应报错")
	}
}

// makeStaticELF 构造只有 ELF64 头、无程序头的静态 ELF（machine: 183=aarch64 / 62=x86_64）。
func makeStaticELF(machine uint16, withInterp bool) []byte {
	const ehdrSize, phdrSize = 64, 56
	buf := make([]byte, ehdrSize)
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4] = 2
	buf[5] = 1
	buf[6] = 1
	binary.LittleEndian.PutUint16(buf[16:], 2) // ET_EXEC
	binary.LittleEndian.PutUint16(buf[18:], machine)
	binary.LittleEndian.PutUint32(buf[20:], 1)
	binary.LittleEndian.PutUint16(buf[52:], ehdrSize)
	binary.LittleEndian.PutUint16(buf[54:], phdrSize)
	if withInterp {
		binary.LittleEndian.PutUint64(buf[32:], ehdrSize)
		binary.LittleEndian.PutUint16(buf[56:], 1)
		ph := make([]byte, phdrSize)
		binary.LittleEndian.PutUint32(ph[0:], 3) // PT_INTERP
		buf = append(buf, ph...)
	}
	return buf
}

func TestVerifyBusyboxStaticELF(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// 注意：debug/elf 需要合理的段数据才可打开；仅有头与空程序头通常可解析。
	if err := verifyBusyboxStaticELF(write("a64", makeStaticELF(183, false)), "aarch64"); err != nil {
		t.Errorf("合法 aarch64 静态 ELF 应通过: %v", err)
	}
	if err := verifyBusyboxStaticELF(write("x64", makeStaticELF(62, false)), "x86_64"); err != nil {
		t.Errorf("合法 x86_64 静态 ELF 应通过: %v", err)
	}
	if err := verifyBusyboxStaticELF(write("a64-int", makeStaticELF(183, true)), "aarch64"); err == nil {
		t.Error("带 PT_INTERP 的动态 ELF 应被拒绝")
	}
	if err := verifyBusyboxStaticELF(write("a64-as-x64", makeStaticELF(183, false)), "x86_64"); err == nil {
		t.Error("架构不匹配应被拒绝")
	}
	if err := verifyBusyboxStaticELF(write("txt", []byte("#!/bin/sh\n")), "aarch64"); err == nil {
		t.Error("非 ELF 应被拒绝")
	}
}

func TestParseBusyboxAppletListAndLinks(t *testing.T) {
	out := "[\n[[\nash\nbusybox\ncat\n\n  head  \ndd\ndd\n../evil\nfoo/bar\nod\nenv\n"
	got := parseBusyboxAppletList(out)
	want := []string{"[", "[[", "ash", "cat", "head", "dd", "od", "env"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("applet 列表=%v want %v", got, want)
	}
	dir := filepath.Join(t.TempDir(), "applets")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// Windows 上普通用户可能无权创建符号链接，仅校验列表解析
		return
	}
	n := installBusyboxApplets(dir, "../bin/busybox", got)
	if n != len(got) {
		t.Fatalf("建立软链数=%d want %d", n, len(got))
	}
	if n2 := installBusyboxApplets(dir, "../bin/busybox", got); n2 != 0 {
		t.Fatalf("重复调用不应再新建: %d", n2)
	}
	for _, a := range got {
		target, err := os.Readlink(filepath.Join(dir, a))
		if err != nil || target != "../bin/busybox" {
			t.Errorf("applet %s 软链目标=%q err=%v", a, target, err)
		}
	}
}

func TestBusyboxVersionMatches(t *testing.T) {
	out := "BusyBox v1.38.0 (2026-05-13 12:00:00 UTC) multi-call binary.\nUsage: busybox ..."
	if !busyboxVersionMatches(out, "1.38.0") {
		t.Error("版本输出应匹配")
	}
	if busyboxVersionMatches(out, "1.37.0") || busyboxVersionMatches("", "1.38.0") {
		t.Error("不匹配的版本不应通过")
	}
}
