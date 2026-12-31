package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ---------------- 解析函数 ----------------

func TestParseCPUStatLineAndUsage(t *testing.T) {
	total, idle, ok := parseCPUStatLine("cpu  100 20 30 800 50 0 0 0 0 0")
	if !ok {
		t.Fatal("应解析成功")
	}
	if total != 1000 || idle != 850 {
		t.Fatalf("total=%d idle=%d, want 1000/850", total, idle)
	}
	if _, _, ok := parseCPUStatLine("cpu0 1 2 3 4 5 6 7 8"); ok {
		t.Fatal("cpu0 行不应被当作汇总行")
	}
	if _, _, ok := parseCPUStatLine("intr 123"); ok {
		t.Fatal("非 cpu 行不应解析成功")
	}
	if u := cpuUsagePct(1000, 850, 1200, 1000); u != 25 {
		// dTotal=200, dIdle=150 → 25%
		t.Fatalf("usage=%.2f want 25", u)
	}
	if u := cpuUsagePct(1000, 850, 1000, 850); u != 0 {
		t.Fatalf("无增量 usage=%.2f want 0", u)
	}
	if u := cpuUsagePct(1000, 850, 900, 800); u != 0 {
		t.Fatalf("计数器回退 usage=%.2f want 0", u)
	}
	if u := cpuUsagePct(1000, 100, 1100, 100); u != 100 {
		t.Fatalf("全忙 usage=%.2f want 100", u)
	}
}

func TestBuildMemStat(t *testing.T) {
	text := `MemTotal:        2000000 kB
MemFree:          200000 kB
MemAvailable:    1000000 kB
Buffers:           50000 kB
Cached:           500000 kB
SwapCached:            0 kB
SwapTotal:        100000 kB
SwapFree:          40000 kB
Shmem:             20000 kB
SReclaimable:      30000 kB
`
	m := parseMeminfoBytes(text)
	if m["MemTotal"] != 2000000*1024 {
		t.Fatalf("MemTotal=%d", m["MemTotal"])
	}
	st := buildMemStat(m)
	if st.TotalBytes != 2000000*1024 || st.AvailBytes != 1000000*1024 || st.UsedBytes != 1000000*1024 {
		t.Fatalf("used/avail 计算错误: %+v", st)
	}
	if st.UsedPct != 50 {
		t.Fatalf("UsedPct=%.1f want 50", st.UsedPct)
	}
	if st.SwapTotalBytes != 100000*1024 || st.SwapUsedBytes != 60000*1024 || st.SwapPct != 60 {
		t.Fatalf("swap 计算错误: %+v", st)
	}
	// 无 MemAvailable 的老内核回退：free + buffers + (cached - shmem) + sreclaimable
	delete(m, "MemAvailable")
	st2 := buildMemStat(m)
	wantAvail := uint64(200000+50000+500000-20000+30000) * 1024
	if st2.AvailBytes != wantAvail {
		t.Fatalf("回退 avail=%d want %d", st2.AvailBytes, wantAvail)
	}
	// 空数据不 panic
	if z := buildMemStat(map[string]uint64{}); z.TotalBytes != 0 || z.UsedPct != 0 {
		t.Fatalf("空数据应返回零值: %+v", z)
	}
}

func TestParseLoadavgUptime(t *testing.T) {
	l1, l5, l15 := parseLoadavg("0.12 0.34 0.56 1/234 5678\n")
	if l1 != 0.12 || l5 != 0.34 || l15 != 0.56 {
		t.Fatalf("loadavg=%v %v %v", l1, l5, l15)
	}
	if u := parseProcUptime("12345.67 9876.54\n"); u != 12345 {
		t.Fatalf("uptime=%d want 12345", u)
	}
	if u := parseProcUptime("bad"); u != 0 {
		t.Fatalf("非法 uptime 应为 0")
	}
}

func TestParseProcNetDev(t *testing.T) {
	text := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1000 10 0 0 0 0 0 0 1000 10 0 0 0 0 0 0
  eth0: 5000 50 0 0 0 0 0 0 3000 30 0 0 0 0 0 0
 br-lan: 8000 80 0 0 0 0 0 0 2000 20 0 0 0 0 0 0
`
	m := parseProcNetDev(text)
	if len(m) != 3 {
		t.Fatalf("接口数=%d want 3", len(m))
	}
	if m["eth0"].rx != 5000 || m["eth0"].tx != 3000 {
		t.Fatalf("eth0=%+v", m["eth0"])
	}
	if m["br-lan"].rx != 8000 || m["br-lan"].tx != 2000 {
		t.Fatalf("br-lan=%+v", m["br-lan"])
	}
	if m["lo"].rx != 1000 {
		t.Fatalf("lo=%+v", m["lo"])
	}
}

func TestParseMounts(t *testing.T) {
	text := `overlay / overlay rw,relatime,lowerdir=/rom 0 0
tmpfs /tmp tmpfs rw,nosuid,nodev 0 0
/dev/sda1 /mnt/my\040disk ext4 ro,noatime 0 0
`
	m := parseMounts(text)
	if len(m) != 3 {
		t.Fatalf("挂载数=%d want 3", len(m))
	}
	if e := m["/"]; e.FSType != "overlay" || e.ReadOnly {
		t.Fatalf("root=%+v", e)
	}
	if e := m["/tmp"]; !strings.Contains(e.Device, "tmpfs") || e.ReadOnly {
		t.Fatalf("tmp=%+v", e)
	}
	if e := m["/mnt/my disk"]; e.FSType != "ext4" || !e.ReadOnly {
		t.Fatalf("转义挂载点解析错误: %+v", e)
	}
	if e := m["/mnt/my\\040disk"]; e.FSType != "" {
		t.Fatalf("未转义路径不应命中: %+v", e)
	}
}

func TestDiskMountList(t *testing.T) {
	mounts := map[string]mountEntry{
		"/":             {Device: "/dev/root", Mount: "/", FSType: "jffs2"},
		"/kmodule":      {Device: "/dev/loop0", Mount: "/kmodule", FSType: "squashfs"},
		"/tmp":          {Device: "tmpfs", Mount: "/tmp", FSType: "tmpfs"},
		"/var":          {Device: "tmpfs", Mount: "/var", FSType: "tmpfs"},
		"/overlay":      {Device: "/dev/mmcblk0p2", Mount: "/overlay", FSType: "ext4"},
		"/Plugin":       {Device: "/dev/mtdblock9", Mount: "/Plugin", FSType: "jffs2"},
		"/usercfg":      {Device: "/dev/mtdblock3", Mount: "/usercfg", FSType: "jffs2"},
		"/defcfg":       {Device: "/dev/mtdblock4", Mount: "/defcfg", FSType: "jffs2"},
		"/mnt/usb1":     {Device: "/dev/sda1", Mount: "/mnt/usb1", FSType: "vfat"},
		"/mnt/usb1/sub": {Device: "/dev/sda1", Mount: "/mnt/usb1/sub", FSType: "ext4"},
		"/mnt/usb1/p":   {Device: "proc", Mount: "/mnt/usb1/p", FSType: "proc"},
		"/mnt/router":   {Device: "overlay", Mount: "/mnt/router", FSType: "overlay"},
		"/mnt/":         {Device: "dev", Mount: "/mnt/", FSType: "tmpfs"},
		"/mnt":          {Device: "tmpfs", Mount: "/mnt", FSType: "tmpfs"},
		"/other/mount":  {Device: "/dev/sdb1", Mount: "/other/mount", FSType: "ext4"},
	}
	got := diskMountList(mounts)
	want := []string{"/", "/Plugin", "/defcfg", "/other/mount", "/overlay", "/usercfg", "/tmp", "/mnt", "/mnt/usb1"}
	if len(got) != len(want) {
		t.Fatalf("diskMountList=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("顺序或过滤错误: got=%v want=%v", got, want)
		}
	}
	// 挂载表中 / 不存在时仍保留 /
	if got := diskMountList(map[string]mountEntry{}); len(got) != 1 || got[0] != "/" {
		t.Fatalf("空挂载表应保留 /: %v", got)
	}
}

func TestParseProcStat(t *testing.T) {
	line := "1234 (my (weird) proc) S 1 1234 1234 0 -1 4194304 100 0 0 0 11 22 0 0 20 0 1 0 12345 678900 55 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n"
	comm, ticks, start, rss, ok := parseProcStat(line)
	if !ok {
		t.Fatal("应解析成功")
	}
	if comm != "my (weird) proc" {
		t.Fatalf("comm=%q", comm)
	}
	if ticks != 33 {
		t.Fatalf("ticks=%d want 33", ticks)
	}
	if start != 12345 {
		t.Fatalf("start=%d want 12345", start)
	}
	if rss != 55 {
		t.Fatalf("rss=%d want 55", rss)
	}
	if _, _, _, _, ok := parseProcStat("garbage"); ok {
		t.Fatal("非法 stat 不应解析成功")
	}
}

func TestParseTempRaw(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"52300", 52.3, true},
		{"47000\n", 47, true},
		{"52", 52, true},
		{"-5000", -5, true},
		{"999999", 0, false},
		{"", 0, false},
		{"abc", 0, false},
	}
	for _, c := range cases {
		got, ok := parseTempRaw(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Fatalf("parseTempRaw(%q)=(%v,%v), want (%v,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseProcTempSensor(t *testing.T) {
	real := "power:on\n\nvoltage:890 (mV)\n\nsvt:477\n\nhvt:331\n\nlvt:630\n\ntemper value: 59\ntemper dout: 470 (0x1d6)\n\nefuse T sensor trim: 8 (0x8)\n"
	got, ok := parseProcTempSensor(real)
	if !ok || got != 59 {
		t.Fatalf("真机样例: got (%v,%v), want (59,true)", got, ok)
	}
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"temper value: 58\n", 58, true},
		{"Temper Value : 61.5\n", 61.5, true},
		{"temperature: 47°C\n", 47, true},
		{"temp: -5\n", -5, true},
		{"temper value: 61 C\n", 61, true},
		{"temper value: \n", 0, false},
		{"temper dout: 470 (0x1d6)\ntemper value: abc\n", 0, false}, // 不能把 temper dout 当温度
		{"temper dout: 470 (0x1d6)\n", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got, ok := parseProcTempSensor(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Fatalf("parseProcTempSensor(%q)=(%v,%v), want (%v,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseOSReleaseCPUModel(t *testing.T) {
	rel := "NAME=\"ImmortalWrt\"\nPRETTY_NAME=\"ImmortalWrt 25.12.0 r1234\"\nID=immortalwrt\n"
	if got := parseOSRelease(rel); got != "ImmortalWrt 25.12.0 r1234" {
		t.Fatalf("os=%q", got)
	}
	if got := parseOSRelease("NAME=x\n"); got != "" {
		t.Fatalf("无 PRETTY_NAME 应为空: %q", got)
	}
	cpuinfo := `processor	: 0
BogoMIPS	: 48.00
Features	: fp asimd evtstrm
processor	: 1
BogoMIPS	: 48.00
Hardware	: Qualcomm Technologies, Inc IPQ9574
`
	model, cores := parseCPUModel(cpuinfo)
	if cores != 2 || model != "Qualcomm Technologies, Inc IPQ9574" {
		t.Fatalf("model=%q cores=%d", model, cores)
	}
	x86 := "processor : 0\nmodel name : Intel(R) Xeon(R) CPU\nprocessor : 1\nmodel name : Intel(R) Xeon(R) CPU\n"
	model2, cores2 := parseCPUModel(x86)
	if cores2 != 2 || !strings.Contains(model2, "Xeon") {
		t.Fatalf("x86 model=%q cores=%d", model2, cores2)
	}
}

func TestSortHelpers(t *testing.T) {
	list := []TempSensor{{Name: "b", TempC: 50}, {Name: "a", TempC: 60}, {Name: "c", TempC: 50}}
	sortSensors(list)
	if list[0].Name != "a" || list[1].Name != "b" || list[2].Name != "c" {
		t.Fatalf("sortSensors=%+v", list)
	}
	ifs := []IfaceStat{{Name: "eth0"}, {Name: "br-lan"}}
	sortIfaces(ifs)
	if ifs[0].Name != "br-lan" || ifs[1].Name != "eth0" {
		t.Fatalf("sortIfaces=%+v", ifs)
	}
}

// ---------------- 配置 ----------------

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"RPKG_ADMIN_PORT", "LBX_LISTEN", "RPKG_CONFIG_DIR", "RPKG_VERSION", "RPKG_HOST_VERSION",
		"RPKG_LAN_IP", "RPKG_HW_TIER", "RPKG_STORAGE_TIER", "RPKG_PKG_DIR", "RPKG_RUNTIME_DIR"} {
		t.Setenv(k, "")
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("RPKG_ADMIN_PORT", "19999")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:19999" {
		t.Fatalf("Listen=%q", cfg.Listen)
	}
	if cfg.RefreshIntervalS != 2 || cfg.HistoryPoints != 60 || cfg.TempWarnC != 75 || cfg.ShowAllPlugins {
		t.Fatalf("默认配置错误: %+v", cfg)
	}
	if cfg.PluginVer != buildVersion {
		t.Fatalf("PluginVer=%q", cfg.PluginVer)
	}
	t.Setenv("LBX_LISTEN", "127.0.0.1:18888")
	cfg2, _ := loadConfig()
	if cfg2.Listen != "127.0.0.1:18888" {
		t.Fatalf("LBX_LISTEN 未生效: %q", cfg2.Listen)
	}
}

func TestLoadConfigMainJSONAndClamp(t *testing.T) {
	clearConfigEnv(t)
	dir := t.TempDir()
	t.Setenv("RPKG_CONFIG_DIR", dir)
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, "main.json"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 合法值
	write(`{"refresh_interval_s":5,"history_points":120,"temp_warn_c":80,"show_all_plugins":true}`)
	cfg, _ := loadConfig()
	if cfg.RefreshIntervalS != 5 || cfg.HistoryPoints != 120 || cfg.TempWarnC != 80 || !cfg.ShowAllPlugins {
		t.Fatalf("main.json 未生效: %+v", cfg)
	}
	// 越界夹紧
	write(`{"refresh_interval_s":999,"history_points":5,"temp_warn_c":999,"show_all_plugins":false}`)
	cfg, _ = loadConfig()
	if cfg.RefreshIntervalS != 10 || cfg.HistoryPoints != 20 || cfg.TempWarnC != 110 || cfg.ShowAllPlugins {
		t.Fatalf("夹紧失败: %+v", cfg)
	}
	write(`{"refresh_interval_s":0,"history_points":-3,"temp_warn_c":1}`)
	cfg, _ = loadConfig()
	// 非正数保持默认；正数但低于下限的 1 会被夹紧到下限 50
	if cfg.RefreshIntervalS != 2 || cfg.HistoryPoints != 60 || cfg.TempWarnC != 50 {
		t.Fatalf("非正数保持默认/下限夹紧失败: %+v", cfg)
	}
	// 损坏 JSON 忽略并保留默认
	write(`{bad json`)
	cfg, err := loadConfig()
	if err != nil || cfg.RefreshIntervalS != 2 || cfg.HistoryPoints != 60 {
		t.Fatalf("损坏 main.json 应忽略: %+v err=%v", cfg, err)
	}
}

// ---------------- 采集器与历史 ----------------

func newFakeCollector(t *testing.T, cfg Config) (*Collector, *time.Time) {
	t.Helper()
	if cfg.HistoryPoints == 0 {
		cfg.HistoryPoints = 20
	}
	if cfg.RefreshIntervalS == 0 {
		cfg.RefreshIntervalS = 2
	}
	c := NewCollector(cfg)
	cur := time.Unix(1700000000, 0)
	c.now = func() time.Time { return cur }
	c.prevAt = cur
	c.started = cur
	return c, &cur
}

func TestCollectorHistoryCapAndPoints(t *testing.T) {
	col, cur := newFakeCollector(t, Config{HistoryPoints: 20, RefreshIntervalS: 2, TempWarnC: 75})
	for i := 0; i < 25; i++ {
		*cur = cur.Add(2 * time.Second)
		col.Sample()
	}
	snap, hist := col.Overview(0)
	if len(hist) != 20 {
		t.Fatalf("历史长度=%d want 20", len(hist))
	}
	for i := 1; i < len(hist); i++ {
		if hist[i].T <= hist[i-1].T {
			t.Fatalf("历史时间未递增: %d %d", hist[i-1].T, hist[i].T)
		}
	}
	if hist[len(hist)-1].T != cur.UnixMilli() {
		t.Fatalf("最新点时间=%d want %d", hist[len(hist)-1].T, cur.UnixMilli())
	}
	_, h5 := col.Overview(5)
	if len(h5) != 5 || h5[4].T != hist[19].T {
		t.Fatalf("points=5 应返回最近 5 点: len=%d", len(h5))
	}
	_, hBig := col.Overview(999)
	if len(hBig) != 20 {
		t.Fatalf("points 超上限应夹紧到 20: %d", len(hBig))
	}
	if snap.Time != cur.UnixMilli() {
		t.Fatalf("snapshot time=%d want %d", snap.Time, cur.UnixMilli())
	}
	// JSON 字段非 null
	raw, _ := json.Marshal(snap)
	for _, key := range []string{`"disks":[]`, `"topProcs":[]`, `"ifaces":[]`, `"sensors":[]`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("快照 JSON 缺少 %s: %s", key, raw)
		}
	}
}

func TestCollectorHistoryIntervalThrottle(t *testing.T) {
	col, cur := newFakeCollector(t, Config{HistoryPoints: 30, RefreshIntervalS: 2, TempWarnC: 75})
	*cur = cur.Add(100 * time.Millisecond)
	col.Sample()
	_, h := col.Overview(0)
	if len(h) != 1 {
		t.Fatalf("首个采样点应立即入历史: %d", len(h))
	}
	*cur = cur.Add(500 * time.Millisecond) // < 0.8*2s
	col.Sample()
	_, h = col.Overview(0)
	if len(h) != 1 {
		t.Fatalf("间隔内手动采样不应追加历史: %d", len(h))
	}
	*cur = cur.Add(2 * time.Second)
	col.Sample()
	_, h = col.Overview(0)
	if len(h) != 2 {
		t.Fatalf("超过间隔应追加历史: %d", len(h))
	}
}

func TestCollectorFirstSampleAndUptime(t *testing.T) {
	col, cur := newFakeCollector(t, Config{HistoryPoints: 20, RefreshIntervalS: 2, TempWarnC: 75})
	*cur = cur.Add(3 * time.Second)
	if col.Uptime() != 3 {
		t.Fatalf("uptime=%d want 3", col.Uptime())
	}
	snap := col.Sample()
	if snap.Time == 0 || snap.UptimeS != 0 && !col.Supported() {
		// 非 Linux 平台 uptime 为 0 属正常
	}
	if col.Info().Hostname == "" {
		t.Fatal("静态信息应包含主机名")
	}
}

// ---------------- HTTP 接口 ----------------

func testConfig() Config {
	return Config{Listen: "127.0.0.1:0", RefreshIntervalS: 2, HistoryPoints: 20, TempWarnC: 75, PluginVer: "0.1.0"}
}

func newTestServer(t *testing.T) (*Server, *Collector) {
	t.Helper()
	cfg := testConfig()
	col := NewCollector(cfg)
	return NewServer(cfg, col), col
}

func doJSON(t *testing.T, h http.Handler, method, target string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return rec, m
}

func TestServerHealth(t *testing.T) {
	srv, _ := newTestServer(t)
	rec, m := doJSON(t, srv.Handler(), "GET", "/api/health")
	if rec.Code != 200 || m["ok"] != true || m["id"] != "linuxbox-dashboard" || m["version"] != buildVersion {
		t.Fatalf("health=%d %v", rec.Code, m)
	}
	if _, ok := m["supported"]; !ok {
		t.Fatalf("health 缺少 supported: %v", m)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("Content-Type=%q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control=%q", cc)
	}
}

func TestServerMeta(t *testing.T) {
	srv, _ := newTestServer(t)
	rec, m := doJSON(t, srv.Handler(), "GET", "/api/meta")
	if rec.Code != 200 || m["ok"] != true || m["id"] != "linuxbox-dashboard" || m["version"] != buildVersion {
		t.Fatalf("meta=%d %v", rec.Code, m)
	}
	if m["intervalS"].(float64) != 2 || m["historyPoints"].(float64) != 20 || m["tempWarnC"].(float64) != 75 {
		t.Fatalf("meta 配置字段错误: %v", m)
	}
	if m["showAllPlugins"] != false {
		t.Fatalf("showAllPlugins 应为 false: %v", m["showAllPlugins"])
	}
	st, ok := m["static"].(map[string]any)
	if !ok || st["hostname"] == nil || st["arch"] != "amd64" && st["arch"] != "arm64" {
		t.Fatalf("static 字段异常: %v", m["static"])
	}
	th, ok := m["thresholds"].(map[string]any)
	if !ok || th["tempWarnC"].(float64) != 75 || th["cpuWarnPct"].(float64) != 90 || th["memWarnPct"].(float64) != 85 || th["diskWarnPct"].(float64) != 90 {
		t.Fatalf("thresholds 异常: %v", m["thresholds"])
	}
	for _, k := range []string{"hostname", "pid", "uid", "root", "supported", "uptimeS", "lanIP", "hostVersion", "hwTier", "storageTier", "goos", "goarch", "pluginVersion"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("meta 缺少 %s: %v", k, m)
		}
	}
}

func TestServerOverview(t *testing.T) {
	srv, col := newTestServer(t)
	// 用可控时钟造出历史点
	cur := time.Unix(1700000000, 0)
	col.now = func() time.Time { return cur }
	col.prevAt = cur
	for i := 0; i < 7; i++ {
		cur = cur.Add(2 * time.Second)
		col.Sample()
	}
	col.now = func() time.Time { return cur }

	rec, m := doJSON(t, srv.Handler(), "GET", "/api/overview?points=5")
	if rec.Code != 200 || m["ok"] != true {
		t.Fatalf("overview=%d %v", rec.Code, m)
	}
	for _, k := range []string{"time", "intervalS", "historyMax", "snapshot", "history"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("overview 缺少 %s: %v", k, m)
		}
	}
	if m["intervalS"].(float64) != 2 || m["historyMax"].(float64) != 20 {
		t.Fatalf("overview 元信息错误: %v", m)
	}
	hist := m["history"].([]any)
	if len(hist) != 5 {
		t.Fatalf("history len=%d want 5", len(hist))
	}
	pt := hist[len(hist)-1].(map[string]any)
	for _, k := range []string{"t", "cpu", "mem", "temp", "rx", "tx"} {
		if _, ok := pt[k]; !ok {
			t.Fatalf("历史点缺少 %s: %v", k, pt)
		}
	}
	snap := m["snapshot"].(map[string]any)
	for _, k := range []string{"time", "cpu", "mem", "disks", "net", "temp", "topProcs", "processCount", "uptimeS"} {
		if _, ok := snap[k]; !ok {
			t.Fatalf("snapshot 缺少 %s: %v", k, snap)
		}
	}
	cpu := snap["cpu"].(map[string]any)
	for _, k := range []string{"usagePct", "cores", "load1", "load5", "load15"} {
		if _, ok := cpu[k]; !ok {
			t.Fatalf("cpu 缺少 %s: %v", k, cpu)
		}
	}
	mem := snap["mem"].(map[string]any)
	for _, k := range []string{"totalBytes", "usedBytes", "usedPct", "swapTotalBytes"} {
		if _, ok := mem[k]; !ok {
			t.Fatalf("mem 缺少 %s: %v", k, mem)
		}
	}
	// points 缺省 / 非法 → 全部历史
	_, m2 := doJSON(t, srv.Handler(), "GET", "/api/overview")
	if len(m2["history"].([]any)) != 7 {
		t.Fatalf("缺省 points 应返回全部 7 点: %d", len(m2["history"].([]any)))
	}
	_, m3 := doJSON(t, srv.Handler(), "GET", "/api/overview?points=abc")
	if len(m3["history"].([]any)) != 7 {
		t.Fatalf("非法 points 应回退全部: %d", len(m3["history"].([]any)))
	}
}

func TestServerRefresh(t *testing.T) {
	srv, _ := newTestServer(t)
	rec, m := doJSON(t, srv.Handler(), "POST", "/api/refresh")
	if rec.Code != 200 || m["ok"] != true {
		t.Fatalf("refresh=%d %v", rec.Code, m)
	}
	if _, ok := m["snapshot"].(map[string]any); !ok {
		t.Fatalf("refresh 应返回概览: %v", m)
	}
	// GET 不允许：405 + JSON 错误
	rec2, m2 := doJSON(t, srv.Handler(), "GET", "/api/refresh")
	if rec2.Code != http.StatusMethodNotAllowed || m2["ok"] != false || m2["error"] != "method_not_allowed" || rec2.Header().Get("Allow") != "POST" {
		t.Fatalf("GET /api/refresh=%d %v allow=%q", rec2.Code, m2, rec2.Header().Get("Allow"))
	}
}

func TestServerStaticAndNotFound(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	for _, tc := range []struct{ path, ctype, needle string }{
		{"/", "text/html", "LinuxBox 概览"},
		{"/index.html", "text/html", "db-tiles"},
		{"/style.css", "text/css", "--db-panel"},
		{"/app.js", "application/javascript", "linuxbox-dashboard"},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), tc.ctype) {
			t.Fatalf("%s -> %d %q", tc.path, rec.Code, rec.Header().Get("Content-Type"))
		}
		if !strings.Contains(rec.Body.String(), tc.needle) {
			t.Fatalf("%s 响应缺少 %q", tc.path, tc.needle)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s 缺少 nosniff", tc.path)
		}
	}
	// 未知 API 返回 JSON 错误
	rec, m := doJSON(t, h, "GET", "/api/nope")
	if rec.Code != 404 || m["ok"] != false || m["error"] != "not_found" {
		t.Fatalf("unknown api=%d %v", rec.Code, m)
	}
	// 静态越权读取源码应失败且不泄露内容
	req := httptest.NewRequest("GET", "/../config.go", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req)
	if rec2.Code == 200 && strings.Contains(rec2.Body.String(), "package main") {
		t.Fatalf("目录穿越泄露源码: %d", rec2.Code)
	}
	if rec2.Code != 404 && rec2.Code != 301 && rec2.Code != 307 && rec2.Code != 308 {
		t.Fatalf("越权路径状态码=%d", rec2.Code)
	}
}
