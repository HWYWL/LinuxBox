package subsys

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// ---------------- 测试辅助 ----------------

func newTestEngine(t *testing.T) (*Engine, *Server, Config) {
	t.Helper()
	dir := t.TempDir()
	cfg := Config{
		Listen:      "127.0.0.1:0",
		StateDir:    filepath.Join(dir, "state"),
		DataRoot:    filepath.Join(dir, "data"),
		LanIf:       "br-lan",
		DHCPTimeout: 5,
		PluginVer:   "0.1.0",
		Autostart:   false,
	}
	if err := os.MkdirAll(cfg.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.DataRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	eng := newEngine(cfg)
	return eng, NewServer(cfg, eng), cfg
}

func doReq(t *testing.T, h http.Handler, method, path string, body any) (int, map[string]any, http.Header) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rd = strings.NewReader(b)
		default:
			raw, err := json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			rd = bytes.NewReader(raw)
		}
	}
	req := httptest.NewRequest(method, path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return rec.Code, m, rec.Header()
}

func writeFileForTest(t *testing.T, p string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, mode); err != nil {
		t.Fatal(err)
	}
}

// ---------------- 目录数据 ----------------

func TestCatalogData(t *testing.T) {
	data, err := loadCatalog()
	if err != nil {
		t.Fatalf("loadCatalog: %v", err)
	}
	for _, arch := range []string{"arm64", "amd64"} {
		ac, err := catalogFor(arch)
		if err != nil {
			t.Fatalf("catalogFor(%s): %v", arch, err)
		}
		if ac.Arch != arch {
			t.Fatalf("%s: arch 字段不匹配: %q", arch, ac.Arch)
		}
		if len(ac.Systems) != 11 {
			t.Fatalf("%s: 发行版数量 = %d，期望 11", arch, len(ac.Systems))
		}
		if len(ac.Images) != 23 {
			t.Fatalf("%s: 镜像数量 = %d，期望 23", arch, len(ac.Images))
		}
		if ac.Image(ac.DefaultOS, ac.DefaultVer) == nil {
			t.Fatalf("%s: 默认系统 %s %s 不在镜像表中", arch, ac.DefaultOS, ac.DefaultVer)
		}
		for key, img := range ac.Images {
			if img.OS == "" || img.Ver == "" || img.File == "" {
				t.Errorf("%s: 镜像 %s 元数据不完整", arch, key)
			}
			if len(img.MirrorList()) == 0 {
				t.Errorf("%s: 镜像 %s 缺少镜像地址", arch, key)
			}
			if img.Arch != "" && img.Arch != arch {
				t.Errorf("%s: 镜像 %s 架构标记为 %s", arch, key, img.Arch)
			}
		}
		for _, d := range ac.Systems {
			if len(d.Versions) == 0 {
				t.Errorf("%s: 发行版 %s 没有版本", arch, d.ID)
			}
			for _, v := range d.Versions {
				if ac.Image(d.ID, v.Ver) == nil {
					t.Errorf("%s: 发行版 %s 的版本 %s 缺少镜像元数据", arch, d.ID, v.Ver)
				}
			}
		}
		if len(ac.OSChoices()) != 11 {
			t.Errorf("%s: OSChoices 数量异常", arch)
		}
	}
	if data.Archs["arm64"] == nil || data.Archs["amd64"] == nil {
		t.Fatal("CatalogData 缺少架构")
	}
	for _, tc := range []struct {
		goarch, want string
	}{
		{"arm64", "arm64"},
		{"amd64", "amd64"},
		{"arm", "armv7"},
		{"386", "386"},
		{"mips64", ""},
	} {
		if got := archKeyFor(tc.goarch); got != tc.want {
			t.Errorf("archKeyFor(%s) = %q 期望 %q", tc.goarch, got, tc.want)
		}
	}
	if _, err := catalogFor("mips64"); err == nil {
		t.Error("不支持的架构应返回错误")
	}
}

// TestDistroLogos 校验每个发行版都有内置 logo（web/logos/<id>.svg）且可经 HTTP 访问。
func TestDistroLogos(t *testing.T) {
	ac, err := catalogFor("arm64")
	if err != nil {
		t.Fatalf("catalogFor: %v", err)
	}
	_, srv, _ := newTestEngine(t)
	h := srv.Handler()
	seen := map[string]bool{}
	for _, d := range ac.Systems {
		if seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		path := "/logos/" + d.ID + ".svg"
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Errorf("%s = %d，期望 200", path, rec.Code)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); ct != "image/svg+xml" {
			t.Errorf("%s Content-Type = %q", path, ct)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "<svg") || len(body) < 300 {
			t.Errorf("%s 不是有效的 SVG（%d 字节）", path, len(body))
		}
	}
	if len(seen) != 11 {
		t.Errorf("已有 logo 的发行版数量 = %d，期望 11", len(seen))
	}
	if code, _, _ := doReq(t, h, "GET", "/logos/not-a-distro.svg", nil); code != 404 {
		t.Errorf("未知发行版 logo = %d，期望 404", code)
	}
}

func TestImageMirrorList(t *testing.T) {
	img := &Image{Mirrors: "https://a/one https://b/two  https://c/three"}
	got := img.MirrorList()
	if len(got) != 3 || got[0] != "https://a/one" || got[2] != "https://c/three" {
		t.Fatalf("MirrorList = %v", got)
	}
	if len((&Image{}).MirrorList()) != 0 {
		t.Fatal("空 Mirrors 应返回空列表")
	}
}

// ---------------- 命名与校验 ----------------

func TestNamingRules(t *testing.T) {
	for _, id := range []string{"linuxbox", "demo_1", "a-b", "A1"} {
		if !validSubID(id) {
			t.Errorf("validSubID(%q) 应为 true", id)
		}
	}
	for _, id := range []string{"", ".", "..", "a b", "a/b", "中文", strings.Repeat("a", 49)} {
		if validSubID(id) {
			t.Errorf("validSubID(%q) 应为 false", id)
		}
	}
	for _, name := range []string{"linuxbox", "我的子系统", "my sub"} {
		if err := validSubName(name); err != nil {
			t.Errorf("validSubName(%q): %v", name, err)
		}
	}
	for _, name := range []string{"", "   ", strings.Repeat("长", 17), "a/b", "a;b", "a`b", "a$b", "a\"b", "a\nb"} {
		if err := validSubName(name); err == nil {
			t.Errorf("validSubName(%q) 应失败", name)
		}
	}
	if defaultHostname("My Box", "id1") != "MyBox" {
		t.Errorf("defaultHostname(My Box) = %q", defaultHostname("My Box", "id1"))
	}
	if defaultHostname("中文名称", "fallback") != "fallback" {
		t.Errorf("defaultHostname 回落失败: %q", defaultHostname("中文名称", "fallback"))
	}
	if defaultHostname("-bad", "id1") != "id1" {
		t.Errorf("以 - 开头应回落 id: %q", defaultHostname("-bad", "id1"))
	}
	if s := slugID("Hello World"); s != "helloworld" {
		t.Errorf("slugID = %q", s)
	}
	if s := slugID("中文名称"); !strings.HasPrefix(s, "sub_") || len(s) != 10 {
		t.Errorf("slugID 中文 = %q", s)
	}
	if s := slugID(strings.Repeat("a", 40)); len(s) != 24 {
		t.Errorf("slugID 截断 = %d", len(s))
	}
	ns := normalizeNamespace("", "linuxbox", nil)
	if ns != "lbs-linuxbox" {
		t.Errorf("normalizeNamespace = %q", ns)
	}
	if ns := normalizeNamespace("bad ns!", "x", nil); !strings.HasPrefix(ns, "lbs-") || len(ns) > 13 {
		t.Errorf("normalizeNamespace 非法输入 = %q", ns)
	}
	used := map[string]bool{"lbs-linuxbox": true}
	if ns := normalizeNamespace("lbs-linuxbox", "linuxbox", used); ns == "lbs-linuxbox" || len(ns) > 13 || !strings.HasPrefix(ns, "lbs-") {
		t.Errorf("normalizeNamespace 冲突 = %q", ns)
	}
	if ns := normalizeNamespace("lbs-abcdefghijkl", "x", nil); len(ns) > 13 {
		t.Errorf("normalizeNamespace 过长 = %q", ns)
	}
	sub := &Sub{Namespace: "lbs-linuxbox"}
	if hostIfOf(sub) != "lbs-linuxbox-h" || guestIfOf(sub) != "lbs-linuxbox-g" {
		t.Errorf("veth 名 = %q / %q", hostIfOf(sub), guestIfOf(sub))
	}
	if len(ifName(strings.Repeat("n", 40), "-h")) != 15 {
		t.Error("ifName 应截断到 15")
	}
	for _, h := range []string{"linuxbox", "my-host_1.local"} {
		if !validHostname(h) {
			t.Errorf("validHostname(%q) 应为 true", h)
		}
	}
	for _, h := range []string{"", "-bad", ".bad", "a b", "中文", strings.Repeat("a", 64)} {
		if validHostname(h) {
			t.Errorf("validHostname(%q) 应为 false", h)
		}
	}
}

func TestNetworkHelpers(t *testing.T) {
	for _, ip := range []string{"192.168.1.1", "10.0.0.1", "255.255.255.255"} {
		if !isValidIPv4(ip) {
			t.Errorf("isValidIPv4(%q) 应为 true", ip)
		}
	}
	for _, ip := range []string{"", "0.1.1.1", "256.1.1.1", "1.2.3", "1.2.3.4.5", "a.b.c.d", "1..2.3"} {
		if isValidIPv4(ip) {
			t.Errorf("isValidIPv4(%q) 应为 false", ip)
		}
	}
	if ip, p, ok := parseStaticIP("192.168.1.50/24"); !ok || ip != "192.168.1.50" || p != 24 {
		t.Errorf("parseStaticIP = %q,%d,%v", ip, p, ok)
	}
	if ip, p, ok := parseStaticIP("192.168.1.50"); !ok || ip != "192.168.1.50" || p != 24 {
		t.Errorf("parseStaticIP 默认前缀 = %q,%d,%v", ip, p, ok)
	}
	for _, s := range []string{"192.168.1.50/0", "192.168.1.50/33", "192.168.1.50/x", "300.1.1.1/24", ""} {
		if _, _, ok := parseStaticIP(s); ok {
			t.Errorf("parseStaticIP(%q) 应失败", s)
		}
	}
	if d, err := validDNSList(" 1.1.1.1, 8.8.8.8 "); err != nil || d != "1.1.1.1,8.8.8.8" {
		t.Errorf("validDNSList = %q,%v", d, err)
	}
	if _, err := validDNSList("1.1.1.1, bad"); err == nil {
		t.Error("非法 DNS 应失败")
	}
	if d, err := validDNSList("  "); err != nil || d != "" {
		t.Errorf("空 DNS = %q,%v", d, err)
	}
	mac := deriveMAC("lbs-linuxbox", "linuxbox", "br-lan-none")
	reMAC := regexp.MustCompile(`^02:4c:[0-9a-f]{2}:[0-9a-f]{2}:[0-9a-f]{2}:[0-9a-f]{2}$`)
	if !reMAC.MatchString(mac) {
		t.Errorf("deriveMAC 格式异常: %q", mac)
	}
	mac2 := deriveMAC("lbs-demo", "demo", "br-lan-none")
	if !strings.HasPrefix(mac2, "02:4c:") || strings.Count(mac2, ":") != 5 {
		t.Errorf("deriveMAC(demo) = %q", mac2)
	}
	if mac2 == deriveMAC("lbs-demo2", "demo2", "br-lan-none") && false {
		t.Log("mac 冲突概率低，忽略")
	}
	rootfs := t.TempDir()
	writeResolvConf(rootfs, "1.1.1.1") // etc 不存在时应静默返回
	if _, err := os.Stat(filepath.Join(rootfs, "etc", "resolv.conf")); err == nil {
		t.Error("etc 不存在时不应写 resolv.conf")
	}
	writeFileForTest(t, filepath.Join(rootfs, "etc", "keep"), []byte("x"), 0o644)
	writeResolvConf(rootfs, "1.1.1.1, 8.8.8.8")
	raw, err := os.ReadFile(filepath.Join(rootfs, "etc", "resolv.conf"))
	if err != nil || string(raw) != "nameserver 1.1.1.1\nnameserver 8.8.8.8\n" {
		t.Errorf("resolv.conf = %q, err=%v", string(raw), err)
	}
}

// ---------------- 注册表与配置 ----------------

func TestStoreRegistry(t *testing.T) {
	dir := t.TempDir()
	st := newStore(dir)
	reg, err := st.load()
	if err != nil || len(reg.Subsystems) != 0 {
		t.Fatalf("空注册表 load = %v, %v", reg, err)
	}
	cfg := Config{DataRoot: filepath.Join(dir, "data")}
	def := ensureDefault(reg, cfg)
	if def.ID != defaultSubID || !strings.HasPrefix(def.DataDir, cfg.DataRoot) || def.Namespace != "lbs-linuxbox" || !def.Enabled {
		t.Fatalf("ensureDefault = %+v", def)
	}
	if err := st.save(reg); err != nil {
		t.Fatal(err)
	}
	reg2, err := st.load()
	if err != nil || len(reg2.Subsystems) != 1 || reg2.Subsystems[0].Name != "linuxbox" {
		t.Fatalf("重新加载失败: %+v, %v", reg2, err)
	}
	// 非法记录清洗
	writeFileForTest(t, st.registryPath(), []byte(`{"subsystems":[
		{"id":"ok1","name":"ok1","namespace":"bad ns","data_dir":"/x"},
		{"id":"bad/id","name":"bad"},
		{"id":"ok1","name":"dup"},
		null
	]}`), 0o644)
	reg3, err := st.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(reg3.Subsystems) != 1 || reg3.Subsystems[0].ID != "ok1" {
		t.Fatalf("清洗结果异常: %+v", reg3.Subsystems)
	}
	if !strings.HasPrefix(reg3.Subsystems[0].Namespace, "lbs-") {
		t.Errorf("命名空间未规范化: %q", reg3.Subsystems[0].Namespace)
	}
	if reg3.Subsystems[0].Hostname == "" {
		t.Error("主机名应补默认值")
	}
	writeFileForTest(t, st.registryPath(), []byte("{bad json"), 0o644)
	if _, err := st.load(); err == nil {
		t.Error("损坏的注册表应报错")
	}
	// KV 文件
	p := filepath.Join(dir, "run", "demo", "lease")
	if err := writeKVFile(p, map[string]string{"IP": "10.0.0.5", "PREFIX": "24"}, 0o644); err != nil {
		t.Fatal(err)
	}
	if st.leaseGet("demo", "IP") != "10.0.0.5" || st.leaseGet("demo", "MISSING") != "" {
		t.Error("leaseGet 异常")
	}
	if st.stateGet("demo", "X") != "" {
		t.Error("stateGet 空文件应返回空")
	}
	// 深拷贝
	orig := &Sub{ID: "a", Name: "a", Autostart: []AutostartItem{{Name: "x", Cmd: "true"}}}
	cp := cloneSub(orig)
	cp.Autostart[0].Cmd = "false"
	cp.Name = "b"
	if orig.Autostart[0].Cmd != "true" || orig.Name != "a" {
		t.Error("cloneSub 未深拷贝")
	}
	if cloneSub(nil) != nil {
		t.Error("cloneSub(nil) 应为 nil")
	}
}

func TestLoadConfig(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("RPKG_ADMIN_PORT", "")
	t.Setenv("LBX_SUBSYS_STATE_DIR", filepath.Join(tmp, "state"))
	t.Setenv("LBX_SUBSYS_DATA_ROOT", "/mnt/data/lbroot/")
	t.Setenv("LBX_SUBSYS_MIRROR", "https://mirror.example.com/")
	t.Setenv("LBX_LISTEN", "127.0.0.1:19991")
	t.Setenv("RPKG_CONFIG_DIR", "")
	cfg := loadConfig()
	if cfg.Listen != "127.0.0.1:19991" {
		t.Errorf("Listen = %q", cfg.Listen)
	}
	if cfg.StateDir != filepath.Join(tmp, "state") {
		t.Errorf("StateDir = %q", cfg.StateDir)
	}
	if cfg.DataRoot == "" || strings.HasSuffix(cfg.DataRoot, "/") {
		t.Errorf("DataRoot = %q", cfg.DataRoot)
	}
	if cfg.Mirror != "https://mirror.example.com" {
		t.Errorf("Mirror = %q", cfg.Mirror)
	}
	if cfg.LanIf != "br-lan" || cfg.DHCPTimeout != 25 || !cfg.Autostart {
		t.Errorf("默认配置异常: %+v", cfg)
	}
	if cfg.PluginVer == "" {
		t.Error("PluginVer 不应为空")
	}

	cfgDir := filepath.Join(tmp, "cfg")
	writeFileForTest(t, filepath.Join(cfgDir, "main.json"), []byte(`{"lan_if":"br-guest","dhcp_timeout":2,"mirror":"https://m2/","autostart":false,"data_root":"/mnt/data/lb","lan_if":"br-guest"}`), 0o644)
	t.Setenv("LBX_SUBSYS_DATA_ROOT", "")
	t.Setenv("LBX_SUBSYS_MIRROR", "")
	t.Setenv("RPKG_CONFIG_DIR", cfgDir)
	cfg2 := loadConfig()
	if cfg2.LanIf != "br-guest" {
		t.Errorf("main.json lan_if = %q", cfg2.LanIf)
	}
	if cfg2.DHCPTimeout != 5 {
		t.Errorf("dhcp_timeout 应被钳制到 5，得到 %d", cfg2.DHCPTimeout)
	}
	if cfg2.Autostart {
		t.Error("autostart=false 未生效")
	}
	if cfg2.Mirror != "https://m2" {
		t.Errorf("Mirror = %q", cfg2.Mirror)
	}
	if cfg2.DataRoot != "/mnt/data/lb" {
		t.Errorf("DataRoot = %q", cfg2.DataRoot)
	}
	// 非法 lan_if 回落
	writeFileForTest(t, filepath.Join(cfgDir, "main.json"), []byte(`{"lan_if":"bad/if","dhcp_timeout":999}`), 0o644)
	cfg3 := loadConfig()
	if cfg3.LanIf != "br-lan" || cfg3.DHCPTimeout != 120 {
		t.Errorf("回落失败: %+v", cfg3)
	}
}

// ---------------- 归档解压 ----------------

type tarEnt struct {
	name string
	typ  byte
	body string
	link string
	mode int64
}

func buildTar(t *testing.T, ents []tarEnt) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range ents {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		mode := e.mode
		if mode == 0 {
			if typ == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: mode, Linkname: e.link, Size: int64(len(e.body))}
		if typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSafeEntryPathAndMode(t *testing.T) {
	dst := t.TempDir()
	if _, rel, err := safeEntryPath(dst, "./a/./b"); err != nil || rel != "a/b" {
		t.Errorf("safeEntryPath 正常路径 = %q, %v", rel, err)
	}
	if target, rel, err := safeEntryPath(dst, "/etc/passwd"); err != nil || rel != "etc/passwd" || !strings.HasSuffix(target, filepath.Join("etc", "passwd")) {
		t.Errorf("绝对路径应被归一化到 dst 下: %q %q %v", target, rel, err)
	}
	if _, _, err := safeEntryPath(dst, "../evil"); err == nil {
		t.Error("越界路径应被拒绝")
	}
	if _, _, err := safeEntryPath(dst, "a/../../evil"); err == nil {
		t.Error("嵌套越界路径应被拒绝")
	}
	if _, rel, err := safeEntryPath(dst, "."); err != nil || rel != "" {
		t.Errorf("根条目应跳过: %q %v", rel, err)
	}
	fm := modeFromTar(0o4755)
	if fm.Perm() != 0o755 || fm&os.ModeSetuid == 0 {
		t.Errorf("modeFromTar(4755) = %v", fm)
	}
	if fm := modeFromTar(0o1777); fm&os.ModeSticky == 0 {
		t.Errorf("modeFromTar(1777) 应含 sticky: %v", fm)
	}
}

func writeArchive(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractTarFileAndSecurity(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	// gzip 压缩的 tar
	raw := buildTar(t, []tarEnt{
		{name: "etc/", typ: tar.TypeDir},
		{name: "etc/motd", body: "hello\n"},
		{name: "bin/", typ: tar.TypeDir},
		{name: "bin/tool", body: "#!/bin/sh\n", mode: 0o755},
	})
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	arc := writeArchive(t, tmp, "root.tar.gz", gz.Bytes())
	dst := filepath.Join(tmp, "dst")
	if err := extractTarFile(ctx, arc, dst, "tar.gz"); err != nil {
		t.Fatalf("extractTarFile: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "etc", "motd")); err != nil || string(b) != "hello\n" {
		t.Errorf("motd = %q, %v", string(b), err)
	}
	if _, err := os.Stat(filepath.Join(dst, "etc")); err != nil {
		t.Errorf("目录未创建: %v", err)
	}

	// 越界条目
	bad := writeArchive(t, tmp, "bad.tar", buildTar(t, []tarEnt{
		{name: "ok.txt", body: "ok"},
		{name: "../../evil.txt", body: "evil"},
	}))
	dst2 := filepath.Join(tmp, "dst2")
	if err := extractTarFile(ctx, bad, dst2, "tar"); err == nil {
		t.Error("包含越界路径的归档应失败")
	}
	if _, err := os.Stat(filepath.Join(tmp, "evil.txt")); err == nil {
		t.Error("越界文件不应被写出")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(tmp), "evil.txt")); err == nil {
		t.Error("越界文件不应被写到上级目录")
	}

	// 符号链接父目录攻击：etc -> /tmp/xxx，再写 etc/x
	outside := filepath.Join(tmp, "outside")
	_ = os.MkdirAll(outside, 0o755)
	evil := writeArchive(t, tmp, "evil.tar", buildTar(t, []tarEnt{
		{name: "etc", typ: tar.TypeSymlink, link: outside},
		{name: "etc/x", body: "pwned"},
	}))
	dst3 := filepath.Join(tmp, "dst3")
	err := extractTarFile(ctx, evil, dst3, "tar")
	if runtime.GOOS != "windows" {
		if err == nil {
			t.Error("父目录为符号链接的条目应被拒绝")
		}
		if _, statErr := os.Stat(filepath.Join(outside, "x")); statErr == nil {
			t.Error("不应通过符号链接写出文件")
		}
	} else if err == nil {
		if _, statErr := os.Stat(filepath.Join(outside, "x")); statErr == nil {
			t.Error("不应通过符号链接写出文件")
		}
	}

	// 魔数识别
	if archiveMagic(mustOpen(t, arc)) != "gzip" {
		t.Error("gzip 魔数识别失败")
	}
	xzPath := writeArchive(t, tmp, "a.xz", []byte{0xfd, '7', 'z', 'X', 'Z', 0x00, 0x01})
	if archiveMagic(mustOpen(t, xzPath)) != "xz" {
		t.Error("xz 魔数识别失败")
	}
	zsPath := writeArchive(t, tmp, "a.zst", []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00})
	if archiveMagic(mustOpen(t, zsPath)) != "zstd" {
		t.Error("zstd 魔数识别失败")
	}
	plain := writeArchive(t, tmp, "a.bin", []byte("plain data"))
	if archiveMagic(mustOpen(t, plain)) != "" {
		t.Error("普通文件不应识别为压缩格式")
	}
}

func mustOpen(t *testing.T, p string) *os.File {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestExtractDockerLayers(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	layer1 := buildTar(t, []tarEnt{
		{name: "etc/", typ: tar.TypeDir},
		{name: "etc/a.conf", body: "A1"},
		{name: "etc/b.conf", body: "B1"},
	})
	layer2 := buildTar(t, []tarEnt{
		{name: "etc/c.conf", body: "C2"},
		{name: "etc/.wh.b.conf"},
		{name: "etc/a.conf", body: "A2"},
	})
	manifest, _ := json.Marshal([]map[string]any{{
		"Config":   "x.json",
		"RepoTags": []string{"test:latest"},
		"Layers":   []string{"l1/layer.tar", "l2/layer.tar"},
	}})
	outer := buildTar(t, []tarEnt{
		{name: "manifest.json", body: string(manifest)},
		{name: "l1/", typ: tar.TypeDir},
		{name: "l1/layer.tar", body: string(layer1)},
		{name: "l2/", typ: tar.TypeDir},
		{name: "l2/layer.tar", body: string(layer2)},
	})
	arc := writeArchive(t, tmp, "image.tar", outer)
	dst := filepath.Join(tmp, "rootfs")
	work := filepath.Join(tmp, "work")
	_ = os.MkdirAll(work, 0o755)
	if err := extractDocker(ctx, arc, dst, work); err != nil {
		t.Fatalf("extractDocker: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "etc", "a.conf")); err != nil || string(b) != "A2" {
		t.Errorf("上层覆盖失败: %q, %v", string(b), err)
	}
	if _, err := os.Stat(filepath.Join(dst, "etc", "b.conf")); !os.IsNotExist(err) {
		t.Error("whiteout 未删除下层文件 b.conf")
	}
	if b, err := os.ReadFile(filepath.Join(dst, "etc", "c.conf")); err != nil || string(b) != "C2" {
		t.Errorf("c.conf 缺失: %q, %v", string(b), err)
	}
	// 空 manifest 时按 *.tar 顺序回退
	outer2 := buildTar(t, []tarEnt{
		{name: "01.tar", body: string(buildTar(t, []tarEnt{{name: "x1", body: "1"}}))},
		{name: "02.tar", body: string(buildTar(t, []tarEnt{{name: "x2", body: "2"}}))},
	})
	arc2 := writeArchive(t, tmp, "image2.tar", outer2)
	dst2 := filepath.Join(tmp, "rootfs2")
	if err := extractDocker(ctx, arc2, dst2, work); err != nil {
		t.Fatalf("extractDocker 回退: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst2, "x2")); err != nil {
		t.Errorf("回退层未解压: %v", err)
	}
}

// ---------------- 安装辅助 ----------------

func TestParseOSReleaseAndDetect(t *testing.T) {
	pretty, id, ver := parseOSReleaseText("# comment\nPRETTY_NAME=\"Alpine Linux v3.22\"\nID=alpine\nVERSION_ID=3.22.8\n")
	if pretty != "Alpine Linux v3.22" || id != "alpine" || ver != "3.22.8" {
		t.Errorf("parseOSReleaseText = %q %q %q", pretty, id, ver)
	}
	pretty, id, ver = parseOSReleaseText("PRETTY_NAME=\"Ubuntu 24.04.5 LTS (Container Image)\"\nID=ubuntu\n")
	if pretty != "Ubuntu 24.04.5 LTS" || id != "ubuntu" || ver != "" {
		t.Errorf("parseOSReleaseText 容器后缀处理 = %q %q %q", pretty, id, ver)
	}
	if runtime.GOOS == "windows" {
		return // Windows 上 os.Stat 不保留可执行位
	}
	rootfs := t.TempDir()
	if detectInstalled(rootfs, "").Installed {
		t.Error("空目录不应视为已安装")
	}
	writeFileForTest(t, filepath.Join(rootfs, "bin", "sh"), []byte("#!/bin/sh\n"), 0o755)
	writeFileForTest(t, filepath.Join(rootfs, "etc", "os-release"), []byte("PRETTY_NAME=\"Alpine Linux v3.22\"\nID=alpine\nVERSION_ID=3.22.8\n"), 0o644)
	writeFileForTest(t, filepath.Join(rootfs, "etc", "alpine-release"), []byte("3.22.8\n"), 0o644)
	info := detectInstalled(rootfs, "")
	if !info.Installed || info.OS != "alpine" || info.Ver != "3.22.8" || info.Family != "alpine" || !strings.Contains(info.Pretty, "Alpine") {
		t.Errorf("detectInstalled = %+v", info)
	}
	writeFileForTest(t, filepath.Join(rootfs, ".linuxbox-image"), []byte("os=debian\nver=12\nfile=debian-12.tar.xz\nfamily=debian\n"), 0o644)
	writeFileForTest(t, filepath.Join(rootfs, "usr", "bin", "apt-get"), []byte("#!/bin/sh\n"), 0o755)
	info2 := detectInstalled(rootfs, "")
	if info2.OS != "debian" || info2.Ver != "12" || info2.ImageFile != "debian-12.tar.xz" || info2.Family != "apt" {
		t.Errorf("detectInstalled(.linuxbox-image) = %+v", info2)
	}
}

func TestConfigureSSHAndAptMirror(t *testing.T) {
	rootfs := t.TempDir()
	writeFileForTest(t, filepath.Join(rootfs, "etc", "ssh", "sshd_config"), []byte("Port 22\nPermitRootLogin prohibit-password\n"), 0o644)
	task := &installTask{rootfs: rootfs}
	if err := task.configureSSH(rootfs); err != nil {
		t.Fatalf("configureSSH: %v", err)
	}
	conf, err := os.ReadFile(filepath.Join(rootfs, "etc", "ssh", "sshd_config.d", "10-linuxbox.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PermitRootLogin yes", "PasswordAuthentication yes", "PubkeyAuthentication yes", "UseDNS no"} {
		if !strings.Contains(string(conf), want) {
			t.Errorf("10-linuxbox.conf 缺少 %q", want)
		}
	}
	mainCfg, _ := os.ReadFile(filepath.Join(rootfs, "etc", "ssh", "sshd_config"))
	if !strings.HasPrefix(string(mainCfg), "Include /etc/ssh/sshd_config.d/*.conf\n") {
		t.Errorf("sshd_config 未前插 Include: %q", string(mainCfg))
	}
	if !strings.Contains(string(mainCfg), "Port 22") {
		t.Error("原有配置被破坏")
	}
	// 再次调用不应重复插入
	if err := task.configureSSH(rootfs); err != nil {
		t.Fatal(err)
	}
	mainCfg2, _ := os.ReadFile(filepath.Join(rootfs, "etc", "ssh", "sshd_config"))
	if strings.Count(string(mainCfg2), "Include /etc/ssh/sshd_config.d") != 1 {
		t.Errorf("Include 被重复插入: %q", string(mainCfg2))
	}
	for _, d := range []string{"run/sshd", "var/empty/sshd"} {
		if fi, err := os.Stat(filepath.Join(rootfs, filepath.FromSlash(d))); err != nil || !fi.IsDir() {
			t.Errorf("目录 %s 未创建", d)
		}
	}
	// 发行版自带 Include 但不在开头（Alpine 的 sshd_config 在第 15 行左右）：移动到首行且不重复
	rootfsMid := t.TempDir()
	writeFileForTest(t, filepath.Join(rootfsMid, "etc", "ssh", "sshd_config"),
		[]byte("# stock\nPort 22\nInclude /etc/ssh/sshd_config.d/*.conf\nPermitRootLogin no\n"), 0o644)
	taskMid := &installTask{rootfs: rootfsMid}
	if err := taskMid.configureSSH(rootfsMid); err != nil {
		t.Fatal(err)
	}
	midCfg, _ := os.ReadFile(filepath.Join(rootfsMid, "etc", "ssh", "sshd_config"))
	if !strings.HasPrefix(string(midCfg), "Include /etc/ssh/sshd_config.d/*.conf\n") {
		t.Errorf("已有 Include 未移动到首行: %q", string(midCfg))
	}
	if strings.Count(string(midCfg), "Include /etc/ssh/sshd_config.d") != 1 {
		t.Errorf("Include 行重复: %q", string(midCfg))
	}
	if !strings.Contains(string(midCfg), "Port 22") || !strings.Contains(string(midCfg), "PermitRootLogin no") {
		t.Errorf("原有配置被破坏: %q", string(midCfg))
	}
	// 无 sshd_config 时新建
	rootfs2 := t.TempDir()
	if err := task.configureSSH(rootfs2); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(rootfs2, "etc", "ssh", "sshd_config")); err != nil || !strings.Contains(string(b), "Include") {
		t.Errorf("新建 sshd_config 异常: %q %v", string(b), err)
	}

	// syncRootPassword：rootfs 缺少 /etc/shadow 时返回 false
	if task.syncRootPassword() {
		t.Error("rootfs 缺少 shadow 时应返回 false")
	}

	// apt 镜像替换
	writeFileForTest(t, filepath.Join(rootfs, "etc", "apt", "sources.list"), []byte("deb http://deb.debian.org/debian trixie main\ndeb http://security.debian.org/debian-security trixie-security main\n"), 0o644)
	writeFileForTest(t, filepath.Join(rootfs, "etc", "apt", "sources.list.d", "x.list"), []byte("deb http://archive.ubuntu.com/ubuntu noble main\n"), 0o644)
	aptSetMirror(rootfs, "http://mirrors.ustc.edu.cn")
	got, _ := os.ReadFile(filepath.Join(rootfs, "etc", "apt", "sources.list"))
	if strings.Contains(string(got), "deb.debian.org") || !strings.Contains(string(got), "http://mirrors.ustc.edu.cn/debian") {
		t.Errorf("aptSetMirror sources.list = %q", string(got))
	}
	got2, _ := os.ReadFile(filepath.Join(rootfs, "etc", "apt", "sources.list.d", "x.list"))
	if !strings.Contains(string(got2), "http://mirrors.ustc.edu.cn/ubuntu") {
		t.Errorf("aptSetMirror 子文件 = %q", string(got2))
	}
}

// ---------------- 存储与杂项纯函数 ----------------

func TestMiscHelpers(t *testing.T) {
	if cgLimitsDir("linuxbox") != filepath.FromSlash("/sys/fs/cgroup/linuxbox/limits") {
		t.Errorf("cgLimitsDir(linuxbox) = %q", cgLimitsDir("linuxbox"))
	}
	if cgLimitsDir("demo") != filepath.FromSlash("/sys/fs/cgroup/linuxbox/demo/limits") {
		t.Errorf("cgLimitsDir(demo) = %q", cgLimitsDir("demo"))
	}
	li := limitsInfo(&Sub{MemLimitMB: 256, CPULimitPct: 75})
	if li.MemMB != 256 || li.CPUPct != 75 {
		t.Errorf("limitsInfo = %+v", li)
	}
	if fmtLimitMem(0) != "不限" || fmtLimitMem(512) != "512 MB" || fmtLimitCPU(0) != "不限" || fmtLimitCPU(150) != "150%" {
		t.Error("限制文案异常")
	}
	if normSub("") != "linuxbox" || normSub("  ") != "linuxbox" || normSub(" demo ") != "demo" {
		t.Error("normSub 异常")
	}
	if h, p := parseHostPort("127.0.0.1:19170"); h != "127.0.0.1" || p != "19170" {
		t.Errorf("parseHostPort = %q %q", h, p)
	}
	// 自启依赖/端口规范化
	if n, p, err := normalizeNetPort(" lan, sshd ,lan", "22, 80 ,22"); err != nil || n != "lan,sshd,lan" || p != "22,80,22" {
		t.Errorf("normalizeNetPort = %q %q %v", n, p, err)
	}
	for _, tc := range [][2]string{{"lan,wan", ""}, {"", "0"}, {"", "70000"}, {"", "abc"}} {
		if _, _, err := normalizeNetPort(tc[0], tc[1]); err == nil {
			t.Errorf("normalizeNetPort(%q,%q) 应失败", tc[0], tc[1])
		}
	}
	if got := tailText("a\nb\nc\n", 2); got != "b\nc\n" {
		t.Errorf("tailText = %q", got)
	}
	if got := tailText("", 5); got != "" {
		t.Errorf("tailText 空 = %q", got)
	}
	// 备份名校验
	for _, n := range []string{"a.tar.gz", "my backup_1.tgz", "b-2.tar.gz"} {
		if err := validBackupName(n, true); err != nil {
			t.Errorf("validBackupName(%q): %v", n, err)
		}
	}
	for _, n := range []string{"", "..", "../a.tar.gz", "a/b.tar.gz", "a.zip", "bad*.tar.gz", strings.Repeat("a", 126) + ".tar.gz"} {
		if err := validBackupName(n, true); err == nil {
			t.Errorf("validBackupName(%q) 应失败", n)
		}
	}
	if err := validBackupName("中文备份.tar.gz", true); err == nil {
		t.Error("新备份名不允许非 ASCII")
	}
	if err := validBackupName("中文备份.tar.gz", false); err != nil {
		t.Errorf("既有备份名校验应只检查后缀/路径: %v", err)
	}
	// 数据目录安全删除判断
	cfg := Config{DataRoot: "/mnt/data/lbx"}
	cases := []struct {
		dd   string
		want bool
	}{
		{"/", false}, {"/opt", false}, {"/opt/linuxbox", false}, {"/mnt", false}, {"", false}, {"relative", false},
		{"/opt/linuxbox/demo", true}, {"/mnt/data/linuxbox/demo", true}, {"/mnt/data/lbx/demo", true},
		{"/mnt/data/lbx", false}, {"/mnt/data/other", false}, {"/tmp/linuxbox/demo", true},
	}
	for _, tc := range cases {
		if got := safeRemoveDataDir(cfg, tc.dd); got != tc.want {
			t.Errorf("safeRemoveDataDir(%q) = %v 期望 %v", tc.dd, got, tc.want)
		}
	}
}

// ---------------- 任务状态 ----------------

func TestJobStateAndLog(t *testing.T) {
	eng, _, cfg := newTestEngine(t)
	if eng.running() {
		t.Error("初始不应有运行中任务")
	}
	if _, err := eng.StopJob(); err == nil || !strings.Contains(err.Error(), "没有正在运行") {
		t.Errorf("StopJob 无任务应报错: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j := &Job{
		JobState: JobState{ID: "1", OS: "alpine", Ver: "3.22.8", Running: true, Phase: "download", Percent: 20, Message: "下载中", StartedAt: time.Now().Unix()},
		logDir:   eng.store.dir,
		done:     make(chan struct{}),
		cancel:   cancel,
	}
	eng.job = j
	if !eng.running() {
		t.Error("应处于运行中")
	}
	if msg, err := eng.StopJob(); err != nil || !strings.Contains(msg, "正在停止") {
		t.Errorf("StopJob = %q, %v", msg, err)
	}
	if ctx.Err() == nil {
		t.Error("StopJob 应调用 cancel")
	}
	j.setPhase("download", 30, "下载进度")
	j.setPhaseQuiet("download", 35, "")
	st := eng.currentJobState()
	if st == nil || st.Percent != 35 || st.Message != "下载进度" {
		t.Errorf("currentJobState = %+v", st)
	}
	j.Running = false
	if _, err := eng.StopJob(); err == nil {
		t.Error("任务结束后 StopJob 应报 not_running")
	}
	j.finish()

	// 日志尾部
	var lines []string
	for i := 0; i < 260; i++ {
		lines = append(lines, "line-"+itoa(i))
	}
	writeFileForTest(t, filepath.Join(cfg.StateDir, "job.log"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	out := eng.JobLog("", 10)
	parts := strings.Split(out, "\n")
	if len(parts) != 10 || parts[9] != "line-259" || parts[0] != "line-250" {
		t.Errorf("JobLog = %d 行, 首 %q 末 %q", len(parts), parts[0], parts[len(parts)-1])
	}
	if eng.JobLog("", 0) == "" || len(strings.Split(eng.JobLog("", 0), "\n")) != 200 {
		t.Error("JobLog 默认应返回 200 行")
	}

	// 重载 Running 的任务按异常退出收尾
	_, _ = eng.StopJob()
	eng.job = &Job{JobState: JobState{ID: "2", Running: true, Percent: 40}, logDir: eng.store.dir, done: make(chan struct{})}
	eng.job.persist(eng.job.snapshot())
	eng2 := newEngine(cfg)
	st2 := eng2.currentJobState()
	if st2 == nil || st2.Running || !st2.Done || st2.OK || st2.Phase != "fail" || !strings.Contains(st2.Message, "异常退出") {
		t.Errorf("loadJob 收尾异常: %+v", st2)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// ---------------- HTTP 接口 ----------------

func TestHTTPBasicEndpoints(t *testing.T) {
	eng, srv, cfg := newTestEngine(t)
	h := srv.Handler()

	code, m, _ := doReq(t, h, "GET", "/api/health", nil)
	if code != 200 || m["ok"] != true || m["id"] != "linuxbox-subsys" || m["version"] != "0.1.0" {
		t.Errorf("health = %d %v", code, m)
	}
	if _, ok := m["running"]; !ok {
		t.Error("health 缺少 running")
	}

	code, m, _ = doReq(t, h, "GET", "/api/meta", nil)
	if code != 200 || m["stateDir"] != cfg.StateDir || m["lanIf"] != "br-lan" {
		t.Errorf("meta = %d %v", code, m)
	}
	if m["root"] != false && runtime.GOOS == "windows" {
		// Windows 上 os.Getuid 返回 -1
		t.Logf("meta root 字段 = %v", m["root"])
	}
	for _, k := range []string{"id", "name", "version", "pluginVersion", "goos", "goarch", "arch", "pid", "stateDir", "dhcpTimeout", "autostart"} {
		if _, ok := m[k]; !ok {
			t.Errorf("meta 缺少字段 %s", k)
		}
	}

	code, m, _ = doReq(t, h, "GET", "/api/catalog", nil)
	if code != 200 || m["ok"] != true {
		t.Fatalf("catalog = %d %v", code, m)
	}
	sys, _ := m["systems"].([]any)
	if len(sys) != 11 {
		t.Errorf("catalog.systems = %d", len(sys))
	}
	def, _ := m["default"].(map[string]any)
	if def == nil || def["os"] == "" || def["ver"] == "" {
		t.Errorf("catalog.default = %v", m["default"])
	}

	code, m, _ = doReq(t, h, "GET", "/api/disks", nil)
	if code != 200 || m["ok"] != true {
		t.Errorf("disks = %d %v", code, m)
	}
	if _, ok := m["disks"].([]any); !ok {
		t.Errorf("disks 字段类型异常: %T", m["disks"])
	}

	code, m, _ = doReq(t, h, "GET", "/api/status", nil)
	if code != 200 || m["ok"] != true {
		t.Fatalf("status = %d %v", code, m)
	}
	subs, _ := m["subsystems"].([]any)
	if len(subs) != 1 {
		t.Fatalf("status.subsystems = %d", len(subs))
	}
	first, _ := subs[0].(map[string]any)
	if first["id"] != "linuxbox" || first["current"] != true || first["installed"] != false || first["running"] != false {
		t.Errorf("默认子系统视图异常: %v", first)
	}
	if _, ok := first["network"]; !ok {
		t.Error("子系统视图缺少 network")
	}

	code, m, _ = doReq(t, h, "GET", "/api/list", nil)
	if code != 200 {
		t.Fatalf("list = %d", code)
	}
	if items, _ := m["items"].([]any); len(items) != 1 {
		t.Errorf("list.items = %d", len(items))
	}

	code, m, _ = doReq(t, h, "GET", "/api/info?sub=linuxbox", nil)
	if code != 200 || m["ok"] != true {
		t.Fatalf("info = %d %v", code, m)
	}
	subMap, _ := m["sub"].(map[string]any)
	if subMap == nil || subMap["id"] != "linuxbox" {
		t.Errorf("info.sub = %v", m["sub"])
	}
	if arr, ok := m["autostart"].([]any); !ok || len(arr) != 0 {
		t.Errorf("info.autostart 应为空数组: %v", m["autostart"])
	}
	cfgMap, _ := m["autostart_cfg"].(map[string]any)
	if cfgMap == nil || cfgMap["timeout_s"].(float64) != 60 {
		t.Errorf("info.autostart_cfg = %v", m["autostart_cfg"])
	}
	if _, ok := m["limits"]; !ok {
		t.Error("info 缺少 limits")
	}
	if n, ok := m["subsystem_count"].(float64); !ok || n != 1 {
		t.Errorf("info.subsystem_count = %v", m["subsystem_count"])
	}

	code, m, _ = doReq(t, h, "GET", "/api/info", nil)
	if code != 200 {
		t.Errorf("默认 sub 的 info = %d", code)
	}
	code, m, _ = doReq(t, h, "GET", "/api/info?sub=nosuch", nil)
	if code != 404 || m["error"] != "not_found" {
		t.Errorf("未知子系统 info = %d %v", code, m)
	}

	// 方法不允许
	code, m, hdr := doReq(t, h, "GET", "/api/install", nil)
	if code != 405 || m["error"] != "method_not_allowed" || hdr.Get("Allow") != "POST" {
		t.Errorf("GET /api/install = %d %v Allow=%q", code, m, hdr.Get("Allow"))
	}
	code, m, hdr = doReq(t, h, "GET", "/api/backup-restore", nil)
	if code != 405 || hdr.Get("Allow") != "POST" {
		t.Errorf("GET /api/backup-restore = %d Allow=%q", code, hdr.Get("Allow"))
	}

	// 未知接口与静态资源
	code, m, _ = doReq(t, h, "GET", "/api/nope", nil)
	if code != 404 || m["error"] != "not_found" {
		t.Errorf("未知 API = %d %v", code, m)
	}
	code, _, _ = doReq(t, h, "GET", "/api/", nil)
	if code != 404 {
		t.Errorf("/api/ = %d", code)
	}

	_, _, hdr = doReq(t, h, "GET", "/", nil)
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("index = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	html := rec.Body.String()
	for _, bad := range []string{"onclick=", "onchange=", "onsubmit=", ` style="`, "<script>"} {
		if strings.Contains(html, bad) {
			t.Errorf("index.html 含不允许的内联片段: %s", bad)
		}
	}
	if strings.Contains(html, "http://") || strings.Contains(html, "https://") {
		// 仅允许作者链接 https://github.com/HWYWL/LinuxBox
		re := regexp.MustCompile(`https?://[^"'\s<]+`)
		for _, u := range re.FindAllString(html, -1) {
			if u != "https://github.com/HWYWL/LinuxBox" {
				t.Errorf("index.html 含外部资源: %s", u)
			}
		}
	}
	for _, must := range []string{"rpkg-sdk/theme.css", "rpkg-sdk/bridge.js", "style.css", "app.js", "sb-os-grid", "sb-subs", "sb-prog-bar"} {
		if !strings.Contains(html, must) {
			t.Errorf("index.html 缺少 %q", must)
		}
	}
	_ = hdr
	req2 := httptest.NewRequest("GET", "/app.js", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != 200 || !strings.HasPrefix(rec2.Header().Get("Content-Type"), "application/javascript") {
		t.Errorf("app.js = %d %q", rec2.Code, rec2.Header().Get("Content-Type"))
	}
	js := rec2.Body.String()
	if strings.Contains(js, "innerHTML") || strings.Contains(js, "insertAdjacentHTML") || strings.Contains(js, "eval(") {
		t.Error("app.js 不应使用 innerHTML/insertAdjacentHTML/eval")
	}
	req3 := httptest.NewRequest("GET", "/missing.txt", nil)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != 404 {
		t.Errorf("缺失静态文件 = %d", rec3.Code)
	}
	_ = eng
}

func TestHTTPSubsystemLifecycle(t *testing.T) {
	_, srv, _ := newTestEngine(t)
	h := srv.Handler()

	// 添加
	code, m, _ := doReq(t, h, "POST", "/api/sub", map[string]any{"name": "测试子"})
	if code != 200 || m["ok"] != true {
		t.Fatalf("新增子系统 = %d %v", code, m)
	}
	id, _ := m["id"].(string)
	if !strings.HasPrefix(id, "sub_") {
		t.Errorf("中文名称 id = %q", id)
	}
	// 同名拒绝
	code, m, _ = doReq(t, h, "POST", "/api/sub", map[string]any{"name": "测试子"})
	if code != 400 || m["error"] != "bad_request" {
		t.Errorf("同名新增 = %d %v", code, m)
	}
	// 非法名称
	code, _, _ = doReq(t, h, "POST", "/api/sub", map[string]any{"name": "a/b"})
	if code != 400 {
		t.Errorf("非法名称 = %d", code)
	}
	// 非法 JSON
	code, m, _ = doReq(t, h, "POST", "/api/sub", "{bad")
	if code != 400 || m["error"] != "bad_request" {
		t.Errorf("非法 JSON = %d %v", code, m)
	}
	// 英文名称 + 重名自动加序号
	code, m, _ = doReq(t, h, "POST", "/api/sub", map[string]any{"name": "demo"})
	if code != 200 || m["id"] != "demo" {
		t.Fatalf("新增 demo = %d %v", code, m)
	}
	// list 数量 3
	code, m, _ = doReq(t, h, "GET", "/api/list", nil)
	if items, _ := m["items"].([]any); code != 200 || len(items) != 3 {
		t.Errorf("list 数量 = %d (%d)", len(items), code)
	}
	_, m, _ = doReq(t, h, "GET", "/api/status", nil)
	if subs, _ := m["subsystems"].([]any); len(subs) != 3 {
		t.Errorf("status 子系统数 = %d", len(subs))
	}

	// 重命名
	code, m, _ = doReq(t, h, "POST", "/api/sub-rename", map[string]any{"sub": "demo", "name": "debian"})
	if code != 200 {
		t.Fatalf("重命名 = %d %v", code, m)
	}
	subMap, _ := m["sub"].(map[string]any)
	if subMap["name"] != "debian" || subMap["hostname"] != "debian" {
		t.Errorf("重命名后 = %v", subMap)
	}
	code, _, _ = doReq(t, h, "POST", "/api/sub-rename", map[string]any{"sub": "demo", "name": "linuxbox"})
	if code != 400 {
		t.Errorf("重命名为已存在名称 = %d", code)
	}
	code, _, _ = doReq(t, h, "POST", "/api/sub-rename", map[string]any{"sub": "nosuch", "name": "x"})
	if code != 404 {
		t.Errorf("重命名不存在子系统 = %d", code)
	}

	// 删除：未知 404
	code, _, _ = doReq(t, h, "POST", "/api/sub-remove", map[string]any{"sub": "nosuch"})
	if code != 404 {
		t.Errorf("删除不存在 = %d", code)
	}
	// 保留数据删除
	code, m, _ = doReq(t, h, "POST", "/api/sub-remove", map[string]any{"sub": id, "keep_data": true})
	if code != 200 || !strings.Contains(m["message"].(string), "保留数据目录") {
		t.Errorf("保留数据删除 = %d %v", code, m)
	}
	// 删除 demo（数据目录可删）
	code, m, _ = doReq(t, h, "POST", "/api/sub-remove", map[string]any{"sub": "demo"})
	if code != 200 {
		t.Errorf("删除 demo = %d %v", code, m)
	}
	// 仅剩默认，拒绝删除
	code, m, _ = doReq(t, h, "POST", "/api/sub-remove", map[string]any{"sub": "linuxbox"})
	if code != 400 || !strings.Contains(m["message"].(string), "唯一") {
		t.Errorf("删除唯一子系统 = %d %v", code, m)
	}
}

func TestHTTPAutostartNetworkLimits(t *testing.T) {
	_, srv, _ := newTestEngine(t)
	h := srv.Handler()

	// ---- 自启项 ----
	code, m, _ := doReq(t, h, "POST", "/api/autostart", map[string]any{
		"sub": "linuxbox", "name": "echo test", "cmd": "echo hi > /tmp/x", "net": "lan, sshd", "port": "22, 80",
	})
	if code != 200 || m["ok"] != true {
		t.Fatalf("添加自启项 = %d %v", code, m)
	}
	it, _ := m["item"].(map[string]any)
	if it["name"] != "echotest" || it["net"] != "lan,sshd" || it["port"] != "22,80" || it["keepalive"] != false {
		t.Errorf("自启项 = %v", it)
	}
	// 同名自动后缀
	code, m, _ = doReq(t, h, "POST", "/api/autostart", map[string]any{"sub": "linuxbox", "name": "echotest", "cmd": "sleep 1", "keepalive": true})
	if code != 200 {
		t.Fatalf("同名自启项 = %d %v", code, m)
	}
	if it2, _ := m["item"].(map[string]any); it2["name"] != "echotest-2" || it2["keepalive"] != true {
		t.Errorf("同名后缀 = %v", it2)
	}
	// 缺省名称
	code, m, _ = doReq(t, h, "POST", "/api/autostart", map[string]any{"sub": "linuxbox", "cmd": "uptime"})
	if code != 200 {
		t.Fatalf("默认名自启项 = %d %v", code, m)
	}
	if it3, _ := m["item"].(map[string]any); it3["name"] != "autostart" {
		t.Errorf("默认名 = %v", it3)
	}
	// 校验失败
	for _, body := range []map[string]any{
		{"sub": "linuxbox", "cmd": ""},
		{"sub": "linuxbox", "cmd": `echo "x"`},
		{"sub": "linuxbox", "cmd": "ls", "net": "wan"},
		{"sub": "linuxbox", "cmd": "ls", "port": "0"},
		{"sub": "nosuch", "cmd": "ls"},
	} {
		code, m, _ = doReq(t, h, "POST", "/api/autostart", body)
		want := 400
		if body["sub"] == "nosuch" {
			want = 404
		}
		if code != want {
			t.Errorf("非法自启项 %v = %d %v（期望 %d）", body, code, m, want)
		}
	}
	// info 中的自启项数量
	_, m, _ = doReq(t, h, "GET", "/api/info?sub=linuxbox", nil)
	if arr, _ := m["autostart"].([]any); len(arr) != 3 {
		t.Errorf("info.autostart 数量 = %d", len(arr))
	}
	// 自启设置
	code, _, _ = doReq(t, h, "POST", "/api/autostart-cfg", map[string]any{"sub": "linuxbox", "timeout_s": 4, "max_restart": 0})
	if code != 400 {
		t.Errorf("超时越界 = %d", code)
	}
	code, _, _ = doReq(t, h, "POST", "/api/autostart-cfg", map[string]any{"sub": "linuxbox", "timeout_s": 30, "max_restart": 101})
	if code != 400 {
		t.Errorf("重启次数越界 = %d", code)
	}
	code, m, _ = doReq(t, h, "POST", "/api/autostart-cfg", map[string]any{"sub": "linuxbox", "timeout_s": 30, "max_restart": 3})
	if code != 200 {
		t.Errorf("保存自启设置 = %d %v", code, m)
	}
	_, m, _ = doReq(t, h, "GET", "/api/info?sub=linuxbox", nil)
	cfgMap, _ := m["autostart_cfg"].(map[string]any)
	if cfgMap["timeout_s"].(float64) != 30 || cfgMap["max_restart"].(float64) != 3 {
		t.Errorf("autostart_cfg = %v", cfgMap)
	}
	// 未运行子系统不允许执行
	code, m, _ = doReq(t, h, "POST", "/api/autostart-run", map[string]any{"sub": "linuxbox", "name": ""})
	if code != 400 || !strings.Contains(m["message"].(string), "未运行") {
		t.Errorf("未运行执行自启 = %d %v", code, m)
	}
	// 日志与清空
	code, m, _ = doReq(t, h, "GET", "/api/autostart-log?sub=linuxbox", nil)
	if code != 200 || m["log"] != "" {
		t.Errorf("autostart-log = %d %v", code, m)
	}
	code, _, _ = doReq(t, h, "GET", "/api/autostart-log?sub=nosuch", nil)
	if code != 404 {
		t.Errorf("未知子系统 autostart-log = %d", code)
	}
	code, _, _ = doReq(t, h, "POST", "/api/autostart-log-clear", map[string]any{"sub": "linuxbox"})
	if code != 200 {
		t.Errorf("清空自启日志 = %d", code)
	}
	// 删除
	code, _, _ = doReq(t, h, "POST", "/api/autostart-del", map[string]any{"sub": "linuxbox", "name": "nosuch"})
	if code != 400 {
		t.Errorf("删除不存在自启项 = %d", code)
	}
	code, _, _ = doReq(t, h, "POST", "/api/autostart-del", map[string]any{"sub": "linuxbox", "name": "echotest"})
	if code != 200 {
		t.Errorf("删除自启项 = %d", code)
	}
	_, m, _ = doReq(t, h, "GET", "/api/info?sub=linuxbox", nil)
	if arr, _ := m["autostart"].([]any); len(arr) != 2 {
		t.Errorf("删除后自启项数量 = %d", len(arr))
	}

	// ---- 网络 ----
	code, _, _ = doReq(t, h, "POST", "/api/network", map[string]any{"sub": "linuxbox", "mode": "bogus"})
	if code != 400 {
		t.Errorf("未知网络模式 = %d", code)
	}
	code, _, _ = doReq(t, h, "POST", "/api/network", map[string]any{"sub": "linuxbox", "mode": "static", "ip": "bad"})
	if code != 400 {
		t.Errorf("静态 IP 非法 = %d", code)
	}
	code, _, _ = doReq(t, h, "POST", "/api/network", map[string]any{"sub": "linuxbox", "mode": "static", "ip": "192.168.1.50/24", "gw": "bad"})
	if code != 400 {
		t.Errorf("网关非法 = %d", code)
	}
	code, _, _ = doReq(t, h, "POST", "/api/network", map[string]any{"sub": "linuxbox", "mode": "static", "ip": "192.168.1.50/24", "dns": "bad"})
	if code != 400 {
		t.Errorf("DNS 非法 = %d", code)
	}
	code, m, _ = doReq(t, h, "POST", "/api/network", map[string]any{
		"sub": "linuxbox", "mode": "static", "ip": "192.168.1.50/24", "gw": "192.168.1.1", "dns": "1.1.1.1, 8.8.8.8",
	})
	if code != 200 {
		t.Fatalf("保存静态网络 = %d %v", code, m)
	}
	_, m, _ = doReq(t, h, "GET", "/api/info?sub=linuxbox", nil)
	netMap, _ := m["network"].(map[string]any)
	if netMap["mode"] != "static" || netMap["static_ip"] != "192.168.1.50/24" || netMap["static_gw"] != "192.168.1.1" || netMap["static_dns"] != "1.1.1.1,8.8.8.8" {
		t.Errorf("network = %v", netMap)
	}
	code, _, _ = doReq(t, h, "POST", "/api/network", map[string]any{"sub": "linuxbox", "mode": "gateway"})
	if code != 400 {
		t.Errorf("仅网关缺少网关应 400，得到 %d", code)
	}
	code, m, _ = doReq(t, h, "POST", "/api/network", map[string]any{"sub": "linuxbox", "mode": "gateway", "gw": "192.168.1.1"})
	if code != 200 {
		t.Fatalf("仅网关 = %d %v", code, m)
	}
	_, m, _ = doReq(t, h, "GET", "/api/info?sub=linuxbox", nil)
	netMap, _ = m["network"].(map[string]any)
	if netMap["mode"] != "gateway" || netMap["static_ip"] != "" {
		t.Errorf("gateway network = %v", netMap)
	}
	code, m, _ = doReq(t, h, "POST", "/api/network", map[string]any{"sub": "linuxbox", "mode": "dhcp"})
	if code != 200 {
		t.Fatalf("DHCP = %d %v", code, m)
	}
	_, m, _ = doReq(t, h, "GET", "/api/info?sub=linuxbox", nil)
	netMap, _ = m["network"].(map[string]any)
	if netMap["mode"] != "dhcp" || netMap["static_ip"] != "" || netMap["static_gw"] != "" {
		t.Errorf("dhcp network = %v", netMap)
	}
	code, _, _ = doReq(t, h, "POST", "/api/network", map[string]any{"sub": "nosuch", "mode": "dhcp"})
	if code != 404 {
		t.Errorf("未知子系统网络 = %d", code)
	}

	// ---- 资源限制 ----
	for _, body := range []map[string]any{
		{"sub": "linuxbox", "mem_mb": -1, "cpu_pct": 0},
		{"sub": "linuxbox", "mem_mb": 70000, "cpu_pct": 0},
		{"sub": "linuxbox", "mem_mb": 0, "cpu_pct": 900},
	} {
		code, _, _ = doReq(t, h, "POST", "/api/limits", body)
		if code != 400 {
			t.Errorf("非法限制 %v = %d", body, code)
		}
	}
	code, m, _ = doReq(t, h, "POST", "/api/limits", map[string]any{"sub": "linuxbox", "mem_mb": 128, "cpu_pct": 50})
	if code != 200 {
		t.Fatalf("保存限制 = %d %v", code, m)
	}
	limMap, _ := m["limits"].(map[string]any)
	if limMap["mem_mb"].(float64) != 128 || limMap["cpu_pct"].(float64) != 50 {
		t.Errorf("limits = %v", limMap)
	}
	_, m, _ = doReq(t, h, "GET", "/api/info?sub=linuxbox", nil)
	limMap, _ = m["limits"].(map[string]any)
	if limMap["mem_mb"].(float64) != 128 || limMap["cpu_pct"].(float64) != 50 {
		t.Errorf("info.limits = %v", limMap)
	}

	// ---- 主机名 / 密码 ----
	code, _, _ = doReq(t, h, "POST", "/api/hostname", map[string]any{"sub": "linuxbox", "hostname": "-bad"})
	if code != 400 {
		t.Errorf("非法主机名 = %d", code)
	}
	code, m, _ = doReq(t, h, "POST", "/api/hostname", map[string]any{"sub": "linuxbox", "hostname": "my-box"})
	if code != 200 || !strings.Contains(m["message"].(string), "my-box") {
		t.Errorf("保存主机名 = %d %v", code, m)
	}
	_, m, _ = doReq(t, h, "GET", "/api/info?sub=linuxbox", nil)
	if subMap, _ := m["sub"].(map[string]any); subMap["hostname"] != "my-box" {
		t.Errorf("hostname 未更新: %v", subMap)
	}
	code, _, _ = doReq(t, h, "POST", "/api/passwd", map[string]any{"sub": "linuxbox", "password": "abc"})
	if code != 400 {
		t.Errorf("密码过短 = %d", code)
	}
	code, _, _ = doReq(t, h, "POST", "/api/passwd", map[string]any{"sub": "linuxbox", "password": "ab:cd"})
	if code != 400 {
		t.Errorf("密码含冒号 = %d", code)
	}
	code, m, _ = doReq(t, h, "POST", "/api/passwd", map[string]any{"sub": "linuxbox", "password": "abcd1234"})
	if code != 400 || !strings.Contains(m["message"].(string), "尚未安装") {
		t.Errorf("未安装时改密 = %d %v", code, m)
	}
	code, _, _ = doReq(t, h, "POST", "/api/passwd", map[string]any{"sub": "nosuch", "password": "abcd1234"})
	if code != 404 {
		t.Errorf("未知子系统改密 = %d", code)
	}
}

func TestHTTPJobBackupLogsInstall(t *testing.T) {
	eng, srv, _ := newTestEngine(t)
	h := srv.Handler()

	// 任务
	code, m, _ := doReq(t, h, "GET", "/api/job", nil)
	if code != 200 || m["job"] != nil || m["running"] != false {
		t.Errorf("初始 job = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "POST", "/api/stop", nil)
	if code != 409 || m["error"] != "not_running" {
		t.Errorf("无任务停止 = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "GET", "/api/log?lines=50", nil)
	if code != 200 || m["log"] != "" {
		t.Errorf("空日志 = %d %v", code, m)
	}

	// 安装参数校验
	code, m, _ = doReq(t, h, "POST", "/api/install", map[string]any{})
	if code != 400 || m["error"] != "bad_request" {
		t.Errorf("空安装参数 = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "POST", "/api/install", map[string]any{"os": "nosuch", "ver": "1"})
	if code != 400 {
		t.Errorf("未知系统安装 = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "POST", "/api/install", map[string]any{"sub": "nosuch", "os": "alpine", "ver": "3.22.8"})
	if code != 404 {
		t.Errorf("未知子系统安装 = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "POST", "/api/install", map[string]any{"os": "alpine", "ver": "3.22.8", "password": "a:b"})
	if code != 400 {
		t.Errorf("密码含冒号安装 = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "POST", "/api/install", map[string]any{"os": "alpine", "ver": "3.22.8", "password": "a"})
	if code != 400 {
		t.Errorf("密码过短安装 = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "POST", "/api/install", map[string]any{"os": "alpine", "ver": "3.22.8", "disk": "dev:/dev/nosuch"})
	if code != 400 && runtime.GOOS != "windows" {
		t.Errorf("未知磁盘安装 = %d %v", code, m)
	}

	// 备份
	code, m, _ = doReq(t, h, "GET", "/api/backups?sub=linuxbox", nil)
	if code != 200 || m["ok"] != true {
		t.Fatalf("backups = %d %v", code, m)
	}
	if arr, ok := m["backups"].([]any); !ok || len(arr) != 0 {
		t.Errorf("初始备份应为空数组: %v", m["backups"])
	}
	code, _, _ = doReq(t, h, "GET", "/api/backups?sub=nosuch", nil)
	if code != 404 {
		t.Errorf("未知子系统备份列表 = %d", code)
	}
	for _, name := range []string{"../evil.tar.gz", "a/b.tar.gz", "note.txt", "bad*.tar.gz"} {
		code, m, _ = doReq(t, h, "POST", "/api/backup", map[string]any{"sub": "linuxbox", "name": name})
		if code != 400 {
			t.Errorf("非法备份名 %q = %d %v", name, code, m)
		}
	}
	code, m, _ = doReq(t, h, "POST", "/api/backup", map[string]any{"sub": "linuxbox", "name": "good.tar.gz"})
	if code != 400 || !strings.Contains(m["message"].(string), "未安装") {
		t.Errorf("未安装创建备份 = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "POST", "/api/backup-restore", map[string]any{"sub": "linuxbox", "name": "good.tar.gz"})
	if code != 400 {
		t.Errorf("恢复不存在备份 = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "POST", "/api/backup-delete", map[string]any{"sub": "linuxbox", "names": []string{"../x.tar.gz"}})
	if code != 400 {
		t.Errorf("删除非法备份名 = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "POST", "/api/backup-delete", map[string]any{"sub": "linuxbox", "names": []string{"missing.tar.gz"}})
	if code != 404 {
		t.Errorf("删除不存在备份 = %d %v", code, m)
	}
	code, m, _ = doReq(t, h, "POST", "/api/backup-rename", map[string]any{"sub": "linuxbox", "old": "missing.tar.gz", "new": "x.tar.gz"})
	if code != 404 {
		t.Errorf("重命名不存在备份 = %d %v", code, m)
	}

	// 日志源与读取
	code, m, _ = doReq(t, h, "GET", "/api/logs?sub=linuxbox", nil)
	if code != 200 {
		t.Fatalf("logs = %d %v", code, m)
	}
	srcs, _ := m["sources"].([]any)
	if len(srcs) < 2 {
		t.Fatalf("日志源数量 = %d", len(srcs))
	}
	code, _, _ = doReq(t, h, "GET", "/api/logfile?sub=linuxbox&src=../etc/passwd", nil)
	if code != 400 {
		t.Errorf("路径穿越日志 = %d", code)
	}
	code, _, _ = doReq(t, h, "GET", "/api/logfile?sub=linuxbox&src=", nil)
	if code != 400 {
		t.Errorf("空日志源 = %d", code)
	}

	// 启停未知子系统
	for _, p := range []string{"/api/start", "/api/stop-sub", "/api/restart"} {
		code, m, _ = doReq(t, h, "POST", p, map[string]any{"sub": "nosuch"})
		if code != 404 || m["error"] != "not_found" {
			t.Errorf("%s 未知子系统 = %d %v", p, code, m)
		}
	}
	// 恢复不存在子系统
	code, m, _ = doReq(t, h, "POST", "/api/backup-restore", map[string]any{"sub": "nosuch", "name": "a.tar.gz"})
	if code != 404 {
		t.Errorf("恢复未知子系统 = %d %v", code, m)
	}
	_ = eng
}

func TestHTTPJobRunningConflict(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("StartInstall 在非 root 环境下会先返回权限错误，仅在 Linux 上验证 409")
	}
	if os.Geteuid() != 0 {
		t.Skip("需要 root 才能走到并发冲突检查")
	}
	eng, srv, _ := newTestEngine(t)
	eng.job = &Job{JobState: JobState{ID: "x", Running: true, Phase: "download"}, logDir: eng.store.dir, done: make(chan struct{})}
	code, m, _ := doReq(t, srv.Handler(), "POST", "/api/install", map[string]any{"os": "alpine", "ver": "3.22.8"})
	if code != 409 || m["error"] != "already_running" {
		t.Errorf("并发安装 = %d %v", code, m)
	}
}

// ---------------- 存储空间下限（1G） ----------------

func TestStorageTooSmallGuard(t *testing.T) {
	err := checkMinStorage(512*1024, true)
	if err == nil {
		t.Fatal("可用空间 512 MB 应被拒绝安装")
	}
	if !errors.Is(err, errBadRequest) {
		t.Errorf("错误应映射为 400 bad_request：%v", err)
	}
	for _, want := range []string{"存储空间小于 1G", "不能安装", "512 MB", "U 盘", "扩容"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("提示文案缺少 %q：%s", want, err.Error())
		}
	}
	if strings.HasPrefix(err.Error(), "bad_request") {
		t.Errorf("展示文案不应带错误码前缀：%s", err.Error())
	}
	if err := checkMinStorage(minStorageKB, true); err != nil {
		t.Errorf("恰好 1G 应放行：%v", err)
	}
	if err := checkMinStorage(minStorageKB*4, true); err != nil {
		t.Errorf("大于 1G 应放行：%v", err)
	}
	if err := checkMinStorage(0, false); err != nil {
		t.Errorf("无法获取空间信息时应放行：%v", err)
	}
	if err := checkMinStorage(0, true); err == nil || !strings.Contains(err.Error(), "0 MB") {
		t.Errorf("0 可用应拒绝并提示 0 MB：%v", err)
	}

	// diskAvailKB：未挂载分区用总容量，已挂载分区优先实时剩余空间（非 Linux 回退 FreeKB），nil 安全
	if _, ok := diskAvailKB(nil); ok {
		t.Error("nil 磁盘不应给出可用空间")
	}
	if kb, ok := diskAvailKB(&Disk{Kind: "unmounted", SizeKB: 300 * 1024, FreeKB: -1}); !ok || kb != 300*1024 {
		t.Errorf("未挂载分区应取总容量：(%d, %v)", kb, ok)
	}
	if kb, ok := diskAvailKB(&Disk{Kind: "mounted", Mount: "/mnt/nonexistent-lbx", FreeKB: 2048 * 1024}); !ok || kb < 2048*1024 {
		t.Errorf("已挂载分区可用空间异常：(%d, %v)", kb, ok)
	}
}

func TestHostRootShadowHash(t *testing.T) {
	dir := t.TempDir()
	pwd := filepath.Join(dir, "passwd")
	shadow := filepath.Join(dir, "shadow")
	writeBoth := func(p, s string) {
		if err := os.WriteFile(pwd, []byte(p), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(shadow, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 原厂固件：root 被改名为 Z500_w9bZ（UID 0），shadow 里没有 root 行
	writeBoth("Z500_w9bZ:x:0:0:root:/root:/bin/sh\nnobody:x:99:99:Nobody:/:/sbin/nologin\n",
		"Z500_w9bZ:$5$qGmabc$hashvalue:19000:0:99999:7:::\nnobody:*:19000:0:99999:7:::\n")
	if got := hostRootShadowHash(pwd, shadow); got != "$5$qGmabc$hashvalue" {
		t.Errorf("UID 0 改名账户：got %q", got)
	}
	// 普通宿主：root 行直接命中，忽略非 UID 0 的 root 名账户
	writeBoth("root:x:0:0:root:/root:/bin/sh\n",
		"root:$6$salt$hash:19000:0:99999:7:::\n")
	if got := hostRootShadowHash(pwd, shadow); got != "$6$salt$hash" {
		t.Errorf("root 行：got %q", got)
	}
	// UID 0 账户无哈希时回退到 root 行
	writeBoth("admin:x:0:0:admin:/:/bin/sh\nroot:x:0:0:root:/root:/bin/sh\n",
		"admin:!:19000::::::\nroot:$1$s$h:19000::::::\n")
	if got := hostRootShadowHash(pwd, shadow); got != "$1$s$h" {
		t.Errorf("回退 root：got %q", got)
	}
	// 都缺失
	writeBoth("nobody:x:99:99:Nobody:/:/sbin/nologin\n", "nobody:*:19000::::::\n")
	if got := hostRootShadowHash(pwd, shadow); got != "" {
		t.Errorf("缺失应返回空，got %q", got)
	}
	if got := hostRootShadowHash(filepath.Join(dir, "nope"), filepath.Join(dir, "nope")); got != "" {
		t.Errorf("文件不存在应返回空，got %q", got)
	}
}
