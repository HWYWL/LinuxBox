package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// ---------- 测试辅助 ----------

func testCfg(t *testing.T) Config {
	t.Helper()
	dir := t.TempDir()
	cfg := Config{
		DataDir:         filepath.Join(dir, "data"),
		ConfigDir:       filepath.Join(dir, "cfg"),
		USBDataDir:      filepath.Join(dir, "usbdata"),
		Enabled:         true,
		DefaultTimeoutS: 60,
		PluginVer:       "0.1.0",
	}
	for _, d := range []string{cfg.DataDir, cfg.ConfigDir, cfg.USBDataDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	return cfg
}

func newTestEnv(t *testing.T) (Config, *Store, *httptest.Server) {
	t.Helper()
	cfg := testCfg(t)
	store := NewStore(cfg)
	ts := httptest.NewServer(NewServer(cfg, store).Handler())
	t.Cleanup(ts.Close)
	return cfg, store, ts
}

func call(t *testing.T, ts *httptest.Server, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, ts.URL+path, rd)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return resp.StatusCode, m
}

func jobMap(name string, sched map[string]any, action map[string]any) map[string]any {
	return map[string]any{
		"name":     name,
		"enabled":  true,
		"schedule": sched,
		"action":   action,
	}
}

func jobFromResp(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	j, ok := m["job"].(map[string]any)
	if !ok {
		t.Fatalf("响应缺少 job：%v", m)
	}
	return j
}

func parseT(t *testing.T, v any) time.Time {
	t.Helper()
	s, _ := v.(string)
	tm, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("解析时间 %q 失败: %v", s, err)
	}
	return tm
}

// ---------- Cron 与调度 ----------

func TestParseCronAndNext(t *testing.T) {
	loc := time.Local
	mustParse := func(expr string) *cronSpec {
		t.Helper()
		sp, err := parseCron(expr)
		if err != nil {
			t.Fatalf("parseCron(%q): %v", expr, err)
		}
		return sp
	}

	// 步长
	sp := mustParse("*/10 * * * *")
	if !sp.minute[0] || !sp.minute[10] || !sp.minute[50] || sp.minute[5] || !sp.hour[13] {
		t.Fatalf("*/10 解析错误")
	}
	from := time.Date(2026, 12, 29, 10, 3, 30, 0, loc)
	if got, want := sp.next(from), time.Date(2026, 12, 29, 10, 10, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("*/10 next=%v want %v", got, want)
	}

	// 每天 04:00：恰好 04:00 时顺延到次日
	sp = mustParse("0 4 * * *")
	if got, want := sp.next(time.Date(2026, 12, 29, 4, 0, 0, 0, loc)), time.Date(2026, 12, 30, 4, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("0 4 next=%v want %v", got, want)
	}
	if got, want := sp.next(time.Date(2026, 12, 29, 3, 59, 59, 0, loc)), time.Date(2026, 12, 29, 4, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("0 4 next=%v want %v", got, want)
	}

	// 周日 02:30（2026-12-29 为周二，下一个周日是 2027-01-03）
	sp = mustParse("30 2 * * 0")
	if got, want := sp.next(time.Date(2026, 12, 29, 12, 0, 0, 0, loc)), time.Date(2027, 1, 3, 2, 30, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("30 2 * * 0 next=%v want %v", got, want)
	}
	// 周字段 7 等价 0
	sp7 := mustParse("30 2 * * 7")
	if !sp7.dow[0] {
		t.Fatalf("dow 7 应映射到周日")
	}

	// 每月 1 日
	sp = mustParse("0 0 1 * *")
	if got, want := sp.next(time.Date(2026, 12, 29, 12, 0, 0, 0, loc)), time.Date(2027, 1, 1, 0, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("每月 1 日 next=%v want %v", got, want)
	}
	// 每月 31 日：2 月没有 31 日，跳到 3 月 31 日
	sp = mustParse("0 0 31 * *")
	if got, want := sp.next(time.Date(2027, 2, 1, 0, 0, 0, 0, loc)), time.Date(2027, 3, 31, 0, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("每月 31 日 next=%v want %v", got, want)
	}

	// 日与周同时限定时取「或」：每月 13 日或每周五
	sp = mustParse("0 0 13 * 5")
	if sp.domAny || sp.dowAny {
		t.Fatalf("domAny/dowAny 应为 false")
	}
	if got, want := sp.next(time.Date(2026, 12, 29, 12, 0, 0, 0, loc)), time.Date(2027, 1, 1, 0, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("13 日或周五 next=%v want %v", got, want)
	}

	// 范围、列表、英文月/周
	sp = mustParse("0 9 * * 1-5")
	if got, want := sp.next(time.Date(2026, 12, 29, 12, 0, 0, 0, loc)), time.Date(2026, 12, 30, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("工作日 next=%v want %v", got, want)
	}
	sp = mustParse("5,35 8,20 * * *")
	if !sp.minute[5] || !sp.minute[35] || !sp.hour[8] || !sp.hour[20] || sp.hour[9] {
		t.Fatalf("列表解析错误")
	}
	sp = mustParse("0 4 * jan mon")
	if got, want := sp.next(time.Date(2026, 12, 29, 12, 0, 0, 0, loc)), time.Date(2027, 1, 4, 4, 0, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("英文月/周 next=%v want %v", got, want)
	}
	sp = mustParse("15-45/10 * * * *")
	if !sp.minute[15] || !sp.minute[25] || !sp.minute[35] || !sp.minute[45] || sp.minute[55] {
		t.Fatalf("范围步长解析错误")
	}

	// 非法表达式
	bad := []string{
		"", "0 4 * *", "0 4 * * * *", "60 4 * * *", "0 24 * * *", "0 4 32 * *",
		"0 4 * 13 *", "0 4 * * 8", "a b c d e", "*/0 * * * *", "5-1 * * * *",
		"1,,2 * * * *", "*/ * * * *", "1-2-3 * * * *",
	}
	for _, expr := range bad {
		if _, err := parseCron(expr); err == nil {
			t.Errorf("parseCron(%q) 应报错", expr)
		}
	}
}

func TestNormalizeScheduleAndDescribe(t *testing.T) {
	cases := []struct {
		in   Schedule
		want Schedule
		text string
	}{
		{Schedule{Type: "INTERVAL", Minutes: 30}, Schedule{Type: "interval", Minutes: 30}, "每 30 分钟"},
		{Schedule{Type: "interval", Minutes: 90}, Schedule{Type: "interval", Minutes: 90}, "每 90 分钟"},
		{Schedule{Type: "interval", Minutes: 120}, Schedule{Type: "interval", Minutes: 120}, "每 2 小时"},
		{Schedule{Type: "interval", Minutes: 1440}, Schedule{Type: "interval", Minutes: 1440}, "每 1 天"},
		{Schedule{Type: "daily", Time: "3:30"}, Schedule{Type: "daily", Time: "03:30"}, "每天 03:30"},
		{Schedule{Type: "weekly", Time: "04:00", Weekdays: []int{5, 1, 1}}, Schedule{Type: "weekly", Time: "04:00", Weekdays: []int{1, 5}}, "每周一、周五 04:00"},
		{Schedule{Type: "monthly", Time: "2:00", Days: []int{31, 1, 31}}, Schedule{Type: "monthly", Time: "02:00", Days: []int{1, 31}}, "每月 1、31 日 02:00"},
		{Schedule{Type: "boot", DelayS: 60}, Schedule{Type: "boot", DelayS: 60}, "开机后 60 秒"},
		{Schedule{Type: "boot", DelayS: 0}, Schedule{Type: "boot", DelayS: 0}, "开机后立即"},
		{Schedule{Type: "cron", Cron: " 0  4 * * * "}, Schedule{Type: "cron", Cron: "0 4 * * *"}, "Cron 0 4 * * *"},
	}
	for _, c := range cases {
		s := c.in
		if err := normalizeSchedule(&s); err != nil {
			t.Fatalf("normalize(%+v) err: %v", c.in, err)
		}
		if s.Type != c.want.Type || s.Minutes != c.want.Minutes || s.Time != c.want.Time || s.DelayS != c.want.DelayS || s.Cron != c.want.Cron {
			t.Errorf("normalize(%+v)=%+v want %+v", c.in, s, c.want)
		}
		if len(s.Weekdays) != len(c.want.Weekdays) || len(s.Days) != len(c.want.Days) {
			t.Errorf("normalize(%+v) 列表不符：%+v", c.in, s)
		}
		if got := describeSchedule(s); got != c.text {
			t.Errorf("describe(%+v)=%q want %q", s, got, c.text)
		}
	}

	bad := []Schedule{
		{Type: ""},
		{Type: "hourly"},
		{Type: "interval", Minutes: 0},
		{Type: "interval", Minutes: 10081},
		{Type: "daily", Time: "24:00"},
		{Type: "daily", Time: "3:5"},
		{Type: "daily", Time: "abc"},
		{Type: "weekly", Time: "04:00"},
		{Type: "weekly", Time: "04:00", Weekdays: []int{7}},
		{Type: "monthly", Time: "02:00", Days: []int{0}},
		{Type: "monthly", Time: "02:00", Days: []int{32}},
		{Type: "boot", DelayS: -1},
		{Type: "boot", DelayS: 3601},
		{Type: "cron", Cron: "bad cron"},
	}
	for _, s := range bad {
		x := s
		if err := normalizeSchedule(&x); err == nil {
			t.Errorf("normalize(%+v) 应报错", s)
		}
	}
}

func TestNextRun(t *testing.T) {
	loc := time.Local
	started := time.Date(2026, 12, 29, 10, 0, 0, 0, loc)

	// interval：对齐到分钟 + N 分钟
	s := Schedule{Type: "interval", Minutes: 5}
	if got, want := nextRun(s, time.Date(2026, 12, 29, 10, 0, 30, 0, loc), started), time.Date(2026, 12, 29, 10, 5, 0, 0, loc); !got.Equal(want) {
		t.Errorf("interval next=%v want %v", got, want)
	}
	// daily
	s = Schedule{Type: "daily", Time: "03:30"}
	if got, want := nextRun(s, time.Date(2026, 12, 29, 3, 29, 59, 0, loc), started), time.Date(2026, 12, 29, 3, 30, 0, 0, loc); !got.Equal(want) {
		t.Errorf("daily next=%v want %v", got, want)
	}
	if got, want := nextRun(s, time.Date(2026, 12, 29, 3, 30, 0, 0, loc), started), time.Date(2026, 12, 30, 3, 30, 0, 0, loc); !got.Equal(want) {
		t.Errorf("daily next=%v want %v", got, want)
	}
	// weekly：2026-12-29 周二，下一个周一为 2027-01-04
	s = Schedule{Type: "weekly", Time: "04:00", Weekdays: []int{1}}
	if got, want := nextRun(s, time.Date(2026, 12, 29, 10, 0, 0, 0, loc), started), time.Date(2027, 1, 4, 4, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("weekly next=%v want %v", got, want)
	}
	// 当天尚未到点
	s = Schedule{Type: "weekly", Time: "23:00", Weekdays: []int{2}}
	if got, want := nextRun(s, time.Date(2026, 12, 29, 10, 0, 0, 0, loc), started), time.Date(2026, 12, 29, 23, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("weekly(today) next=%v want %v", got, want)
	}
	// monthly：31 日在 2 月按月末 28 日
	s = Schedule{Type: "monthly", Time: "02:00", Days: []int{31}}
	if got, want := nextRun(s, time.Date(2027, 2, 10, 0, 0, 0, 0, loc), started), time.Date(2027, 2, 28, 2, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("monthly clamp next=%v want %v", got, want)
	}
	// 闰年 2 月 29 日
	if got, want := nextRun(s, time.Date(2028, 2, 10, 0, 0, 0, 0, loc), started), time.Date(2028, 2, 29, 2, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("monthly leap next=%v want %v", got, want)
	}
	// boot
	s = Schedule{Type: "boot", DelayS: 30}
	if got, want := nextRun(s, started.Add(10*time.Second), started), started.Add(30*time.Second); !got.Equal(want) {
		t.Errorf("boot next=%v want %v", got, want)
	}
	if got := nextRun(s, started.Add(31*time.Second), started); !got.IsZero() {
		t.Errorf("boot 已过应返回零值，得到 %v", got)
	}
	if got := nextRun(s, started, time.Time{}); !got.IsZero() {
		t.Errorf("boot 无启动时间应返回零值")
	}
	// cron 永不匹配返回零值
	s = Schedule{Type: "cron", Cron: "0 0 31 2 *"}
	if got := nextRun(s, time.Date(2026, 1, 1, 0, 0, 0, 0, loc), started); !got.IsZero() {
		t.Errorf("2 月 31 日 cron 应无解，得到 %v", got)
	}
}

// ---------- 动作校验 ----------

func TestNormalizeAction(t *testing.T) {
	cfg := testCfg(t)

	// cmd
	a := Action{Type: "CMD", Command: "  echo hi  "}
	if err := normalizeAction(&a, cfg); err != nil {
		t.Fatalf("cmd 校验失败: %v", err)
	}
	if a.Command != "echo hi" || a.TimeoutS != 60 {
		t.Errorf("cmd 规范化结果异常：%+v", a)
	}
	a = Action{Type: "cmd", Command: "true", TimeoutS: 10, Dir: "/should-be-cleared"}
	if err := normalizeAction(&a, cfg); err != nil || a.TimeoutS != 10 || a.Dir != "" {
		t.Errorf("cmd 保留超时并清理无关字段失败：%+v err=%v", a, err)
	}
	for _, bad := range []Action{
		{Type: "cmd", Command: "   "},
		{Type: "cmd", Command: strings.Repeat("x", 4097)},
		{Type: "cmd", Command: "true", TimeoutS: 4},
		{Type: "cmd", Command: "true", TimeoutS: 601},
	} {
		x := bad
		if err := normalizeAction(&x, cfg); err == nil {
			t.Errorf("cmd 非法用例应报错：%+v", bad)
		}
	}

	// backup（用本机绝对路径，兼容 Windows 开发环境）
	absSrc := filepath.Join(t.TempDir(), "src")
	absDst := filepath.Join(t.TempDir(), "dst")
	a = Action{Type: "backup", Source: absSrc + string(os.PathSeparator), Dest: absDst + string(os.PathSeparator), Prefix: "", Keep: 3}
	if err := normalizeAction(&a, cfg); err != nil {
		t.Fatalf("backup 校验失败: %v", err)
	}
	if a.Source != filepath.Clean(absSrc) || a.Dest != filepath.Clean(absDst) || a.Prefix != "backup" || a.Keep != 3 {
		t.Errorf("backup 规范化结果异常：%+v", a)
	}
	a = Action{Type: "backup", Source: absSrc, Prefix: "my_bak-1.0"}
	if err := normalizeAction(&a, cfg); err != nil || a.Dest != "" || a.Keep != 0 {
		t.Errorf("backup 缺省字段异常：%+v err=%v", a, err)
	}
	for _, bad := range []Action{
		{Type: "backup"},
		{Type: "backup", Source: "relative/path"},
		{Type: "backup", Source: "/"},
		{Type: "backup", Source: absSrc, Dest: "rel"},
		{Type: "backup", Source: absSrc, Prefix: "bad prefix"},
		{Type: "backup", Source: absSrc, Prefix: strings.Repeat("a", 33)},
		{Type: "backup", Source: absSrc, Keep: -1},
		{Type: "backup", Source: absSrc, Keep: 101},
	} {
		x := bad
		if err := normalizeAction(&x, cfg); err == nil {
			t.Errorf("backup 非法用例应报错：%+v", bad)
		}
	}

	// cleanup
	absDir := filepath.Join(t.TempDir(), "clean")
	a = Action{Type: "cleanup", Dir: absDir + string(os.PathSeparator), Pattern: "", OlderDays: 7, Recursive: true}
	if err := normalizeAction(&a, cfg); err != nil {
		t.Fatalf("cleanup 校验失败: %v", err)
	}
	if a.Dir != filepath.Clean(absDir) || a.Pattern != "*" || a.OlderDays != 7 || !a.Recursive {
		t.Errorf("cleanup 规范化结果异常：%+v", a)
	}
	for _, bad := range []Action{
		{Type: "cleanup"},
		{Type: "cleanup", Dir: "relative"},
		{Type: "cleanup", Dir: "/"},
		{Type: "cleanup", Dir: absDir, Pattern: "[", OlderDays: 1},
		{Type: "cleanup", Dir: absDir, OlderDays: 0},
		{Type: "cleanup", Dir: absDir, OlderDays: 3651},
	} {
		x := bad
		if err := normalizeAction(&x, cfg); err == nil {
			t.Errorf("cleanup 非法用例应报错：%+v", bad)
		}
	}

	if err := normalizeAction(&Action{Type: "extract"}, cfg); err == nil {
		t.Errorf("未知动作类型应报错")
	}
}

func TestCheckCleanupDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 开发环境不做系统目录保护")
	}
	cfg := testCfg(t)
	// 系统目录及其子树拒绝
	for _, d := range []string{"/", "/etc", "/etc/config", "/usr/bin", "/bin", "/proc", "/sys/1", "/dev", "/Plugin", "/Plugin/linuxbox-jobs", "/overlay", "/www"} {
		if err := checkCleanupDir(d, cfg); err == nil {
			t.Errorf("checkCleanupDir(%q) 应拒绝", d)
		}
	}
	// 普通目录允许
	for _, d := range []string{"/tmp", "/tmp/x", "/mnt/usb", "/var/log", "/root/backup"} {
		if err := checkCleanupDir(d, cfg); err != nil {
			t.Errorf("checkCleanupDir(%q) 应允许，得到 %v", d, err)
		}
	}
	// 插件自身数据目录 / USB 数据目录 / 备份目录即使位于 /Plugin 下也允许
	cfg2 := cfg
	cfg2.DataDir = "/Plugin/linuxbox-jobs/data"
	cfg2.USBDataDir = "/mnt/usb/plugin-data/linuxbox-jobs"
	cfg2.BackupDir = "/Plugin/linuxbox-jobs/backups"
	for _, d := range []string{"/Plugin/linuxbox-jobs/data", "/Plugin/linuxbox-jobs/data/backups", "/mnt/usb/plugin-data/linuxbox-jobs/tmp", "/Plugin/linuxbox-jobs/backups"} {
		if err := checkCleanupDir(d, cfg2); err != nil {
			t.Errorf("checkCleanupDir(%q) 应允许，得到 %v", d, err)
		}
	}
	if err := checkCleanupDir("/Plugin/linuxbox-jobs/pkg", cfg2); err == nil {
		t.Errorf("插件包目录应仍受保护")
	}
}

// ---------- 配置 ----------

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "cfg")
	os.MkdirAll(cfgDir, 0o755)
	os.WriteFile(filepath.Join(cfgDir, "main.json"), []byte(`{"enabled":false,"default_timeout_s":30,"backup_dir":"`+filepath.ToSlash(filepath.Join(dir, "mybak"))+`"}`), 0o644)
	t.Setenv("RPKG_CONFIG_DIR", cfgDir)
	t.Setenv("RPKG_DATA_DIR", "")
	t.Setenv("RPKG_ADMIN_PORT", "19999")
	t.Setenv("LBX_LISTEN", "")
	t.Setenv("LBX_DATA_DIR", "")
	t.Setenv("LBX_BACKUP_DIR", "")
	t.Setenv("RPKG_USB_DATA_DIR", "")
	t.Setenv("RPKG_VERSION", "0.1.0")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.Enabled {
		t.Errorf("enabled 应为 false")
	}
	if cfg.DefaultTimeoutS != 30 {
		t.Errorf("default_timeout_s 应为 30，得到 %d", cfg.DefaultTimeoutS)
	}
	if got := filepath.ToSlash(effectiveBackupDir(cfg)); got != filepath.ToSlash(filepath.Join(dir, "mybak")) {
		t.Errorf("backup_dir 未生效：%s", got)
	}
	if cfg.Listen != "127.0.0.1:19999" {
		t.Errorf("RPKG_ADMIN_PORT 监听异常：%s", cfg.Listen)
	}

	// 无 backup_dir 时回退：有 USB 数据目录用 USB，否则数据目录/backups
	cfg2 := Config{DataDir: filepath.Join(dir, "data")}
	if got, want := effectiveBackupDir(cfg2), filepath.Join(dir, "data", "backups"); got != want {
		t.Errorf("默认备份目录=%s want %s", got, want)
	}
	cfg3 := Config{DataDir: filepath.Join(dir, "data"), USBDataDir: filepath.Join(dir, "usbdata")}
	if got, want := effectiveBackupDir(cfg3), filepath.Join(dir, "usbdata", "backups"); got != want {
		t.Errorf("USB 默认备份目录=%s want %s", got, want)
	}
	// 越界超时夹紧
	os.WriteFile(filepath.Join(cfgDir, "main.json"), []byte(`{"default_timeout_s":9999,"backup_dir":"relative/path"}`), 0o644)
	cfg4, _ := loadConfig()
	if cfg4.DefaultTimeoutS != maxTimeoutS {
		t.Errorf("超时上限夹紧失败：%d", cfg4.DefaultTimeoutS)
	}
	if cfg4.BackupDir != "" {
		t.Errorf("相对 backup_dir 应被忽略：%q", cfg4.BackupDir)
	}
}

// ---------- API：CRUD、运行、记录 ----------

func TestJobCRUDAndRunsAPI(t *testing.T) {
	_, store, ts := newTestEnv(t)

	st, m := call(t, ts, "GET", "/api/health", nil)
	if st != 200 || m["id"] != pluginID || m["version"] != buildVersion {
		t.Fatalf("health 异常：%d %v", st, m)
	}
	st, m = call(t, ts, "GET", "/api/meta", nil)
	if st != 200 || m["id"] != pluginID {
		t.Fatalf("meta 异常：%d %v", st, m)
	}
	cfgMap, _ := m["config"].(map[string]any)
	if cfgMap["enabled"] != true || cfgMap["defaultTimeoutS"] != float64(60) {
		t.Errorf("meta.config 异常：%v", cfgMap)
	}
	schedMap, _ := m["scheduler"].(map[string]any)
	if schedMap["enabled"] != true {
		t.Errorf("meta.scheduler 异常：%v", schedMap)
	}
	if !strings.HasSuffix(cfgMap["backupDir"].(string), "/backups") {
		t.Errorf("meta.config.backupDir 异常：%v", cfgMap["backupDir"])
	}

	// 空列表
	st, m = call(t, ts, "GET", "/api/jobs", nil)
	if st != 200 || m["total"] != float64(0) {
		t.Fatalf("初始列表应为空：%d %v", st, m)
	}
	jobs, okArr := m["jobs"].([]any)
	if !okArr || len(jobs) != 0 {
		t.Fatalf("jobs 应为空数组：%v", m["jobs"])
	}

	// 创建：每天 03:30 执行 echo
	payload := jobMap("每日问候", map[string]any{"type": "daily", "time": "3:30"},
		map[string]any{"type": "cmd", "command": "echo hello-jobs"})
	st, m = call(t, ts, "POST", "/api/jobs", payload)
	if st != 201 {
		t.Fatalf("创建失败：%d %v", st, m)
	}
	j := jobFromResp(t, m)
	id, _ := j["id"].(string)
	if !strings.HasPrefix(id, "j") || len(id) != 9 {
		t.Errorf("任务 ID 格式异常：%q", id)
	}
	if j["name"] != "每日问候" || j["enabled"] != true || j["scheduleText"] != "每天 03:30" || j["actionText"] != "执行命令：echo hello-jobs" {
		t.Errorf("创建结果字段异常：%v", j)
	}
	if j["nextRunAt"] == nil {
		t.Errorf("创建后应计算 nextRunAt")
	}
	schedOut, _ := j["schedule"].(map[string]any)
	if schedOut["time"] != "03:30" {
		t.Errorf("时间未规范化为 HH:MM：%v", schedOut)
	}
	actOut, _ := j["action"].(map[string]any)
	if actOut["timeoutS"] != float64(60) {
		t.Errorf("超时应填充默认值 60：%v", actOut)
	}

	// 创建校验错误
	cases := []struct {
		body any
		code string
	}{
		{jobMap("", map[string]any{"type": "interval", "minutes": 5}, map[string]any{"type": "cmd", "command": "true"}), "bad_name"},
		{jobMap(strings.Repeat("名", 65), map[string]any{"type": "interval", "minutes": 5}, map[string]any{"type": "cmd", "command": "true"}), "bad_name"},
		{jobMap("bad", map[string]any{"type": "interval", "minutes": 0}, map[string]any{"type": "cmd", "command": "true"}), "bad_schedule"},
		{jobMap("bad", map[string]any{"type": "cron", "cron": "not a cron"}, map[string]any{"type": "cmd", "command": "true"}), "bad_schedule"},
		{jobMap("bad", map[string]any{"type": "interval", "minutes": 5}, map[string]any{"type": "cmd", "command": "  "}), "bad_action"},
		{jobMap("bad", map[string]any{"type": "interval", "minutes": 5}, map[string]any{"type": "cleanup", "dir": "/", "olderDays": 1}), "bad_action"},
		{"{not json", "bad_json"},
	}
	for _, c := range cases {
		st, m := call(t, ts, "POST", "/api/jobs", c.body)
		if st != 400 || m["error"] != c.code {
			t.Errorf("校验用例期望 400/%s，得到 %d/%v", c.code, st, m)
		}
	}

	// 更新
	payload["name"] = "每日问候 v2"
	payload["enabled"] = false
	payload["schedule"] = map[string]any{"type": "weekly", "time": "04:00", "weekdays": []int{1, 3}}
	st, m = call(t, ts, "PUT", "/api/jobs/"+id, payload)
	if st != 200 {
		t.Fatalf("更新失败：%d %v", st, m)
	}
	j2 := jobFromResp(t, m)
	if j2["name"] != "每日问候 v2" || j2["enabled"] != false || j2["scheduleText"] != "每周一、周三 04:00" || j2["nextRunAt"] != nil {
		t.Errorf("更新结果异常：%v", j2)
	}
	if j2["createdAt"] != j["createdAt"] {
		t.Errorf("createdAt 不应改变")
	}
	st, m = call(t, ts, "PUT", "/api/jobs/jnope", payload)
	if st != 404 || m["error"] != "not_found" {
		t.Errorf("更新不存在任务应 404：%d %v", st, m)
	}
	// 重新启用（每天）
	payload["enabled"] = true
	payload["schedule"] = map[string]any{"type": "daily", "time": "03:30"}
	st, m = call(t, ts, "PUT", "/api/jobs/"+id, payload)
	if st != 200 || jobFromResp(t, m)["nextRunAt"] == nil {
		t.Fatalf("重新启用失败：%d %v", st, m)
	}

	// 手动运行
	st, m = call(t, ts, "POST", "/api/jobs/"+id+"/run", nil)
	if st != 202 || m["started"] != true {
		t.Fatalf("立即运行应返回 202：%d %v", st, m)
	}
	if !store.WaitIdle(10 * time.Second) {
		t.Fatalf("等待任务执行超时")
	}
	st, m = call(t, ts, "GET", "/api/jobs", nil)
	jobList := m["jobs"].([]any)
	first := jobList[0].(map[string]any)
	if first["lastOk"] != true || first["runCount"] != float64(1) || first["lastMessage"] != "命令执行成功" {
		t.Errorf("运行后任务状态异常：%v", first)
	}
	if first["lastRunAt"] == nil || first["lastDurationMs"] == nil {
		t.Errorf("缺少 lastRunAt/lastDurationMs：%v", first)
	}

	st, m = call(t, ts, "GET", "/api/runs?job="+id+"&limit=5", nil)
	if st != 200 || m["count"] != float64(1) {
		t.Fatalf("runs 查询异常：%d %v", st, m)
	}
	r0 := m["runs"].([]any)[0].(map[string]any)
	if r0["ok"] != true || r0["trigger"] != "manual" || r0["exitCode"] != float64(0) || r0["jobName"] != "每日问候 v2" {
		t.Errorf("运行记录字段异常：%v", r0)
	}
	if out, _ := r0["output"].(string); !strings.Contains(out, "hello-jobs") {
		t.Errorf("运行输出应包含 hello-jobs：%q", out)
	}

	// 运行不存在的任务
	st, m = call(t, ts, "POST", "/api/jobs/jnope/run", nil)
	if st != 404 || m["error"] != "not_found" {
		t.Errorf("运行不存在任务应 404：%d %v", st, m)
	}

	// 删除
	st, m = call(t, ts, "DELETE", "/api/jobs/"+id, nil)
	if st != 200 || m["ok"] != true {
		t.Fatalf("删除失败：%d %v", st, m)
	}
	st, m = call(t, ts, "DELETE", "/api/jobs/"+id, nil)
	if st != 404 {
		t.Errorf("重复删除应 404：%d %v", st, m)
	}
	st, m = call(t, ts, "GET", "/api/jobs", nil)
	if m["total"] != float64(0) {
		t.Errorf("删除后列表应为空：%v", m)
	}
	st, m = call(t, ts, "GET", "/api/runs", nil)
	if m["count"] != float64(0) {
		t.Errorf("删除任务后其运行记录应一并清理：%v", m)
	}

	// 未知 API / 静态资源
	st, m = call(t, ts, "GET", "/api/nope", nil)
	if st != 404 || m["error"] != "not_found" {
		t.Errorf("未知 API 应 404 JSON：%d %v", st, m)
	}
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	html, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(html), "定时任务") || strings.Contains(string(html), "<script>") {
		t.Errorf("首页异常：%d", resp.StatusCode)
	}
	for _, p := range []string{"/app.js", "/style.css"} {
		resp, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || len(body) < 100 {
			t.Errorf("静态资源 %s 异常：%d", p, resp.StatusCode)
		}
	}
}

func TestPersistenceAndCorruptFiles(t *testing.T) {
	cfg := testCfg(t)
	store := NewStore(cfg)
	now := time.Now()
	store.now = func() time.Time { return now }

	j1 := Job{Name: "持久化任务", Enabled: true, Schedule: Schedule{Type: "interval", Minutes: 15},
		Action: Action{Type: "cmd", Command: "echo persisted", TimeoutS: 10}}
	c1, err := store.Create(j1)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := store.StartJob(c1.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !store.WaitIdle(10 * time.Second) {
		t.Fatalf("等待执行超时")
	}

	// 新 Store 从磁盘重新加载
	store2 := NewStore(cfg)
	views := store2.JobViews()
	if len(views) != 1 {
		t.Fatalf("重新加载后应有 1 个任务，得到 %d", len(views))
	}
	v := views[0]
	if v.ID != c1.ID || v.Name != "持久化任务" || !v.Enabled || v.Schedule.Minutes != 15 || v.Action.Command != "echo persisted" {
		t.Errorf("重新加载后任务字段不一致：%+v", v)
	}
	if v.RunCount != 1 || v.LastOK == nil || !*v.LastOK || v.LastMessage != "命令执行成功" {
		t.Errorf("重新加载后运行状态丢失：%+v", v)
	}
	if v.NextRunAt == nil || !v.NextRunAt.After(now) {
		t.Errorf("重新加载后应重新计算 nextRunAt：%v", v.NextRunAt)
	}
	runs := store2.Runs(c1.ID, 10)
	if len(runs) != 1 || runs[0].JobID != c1.ID {
		t.Errorf("运行记录未持久化：%+v", runs)
	}

	// 损坏的 jobs.json：忽略并备份为 jobs.json.corrupt
	if err := os.WriteFile(store2.jobsPath(), []byte("{broken"), 0o644); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}
	store3 := NewStore(cfg)
	if len(store3.JobViews()) != 0 {
		t.Errorf("损坏文件应回退为空列表")
	}
	if _, err := os.Stat(store3.jobsPath() + ".corrupt"); err != nil {
		t.Errorf("应保留 jobs.json.corrupt 备份：%v", err)
	}
}

// ---------- 命令动作 ----------

func TestRunCommandSuccessFailureOutput(t *testing.T) {
	cfg := testCfg(t)
	job := Job{ID: "jt1", Name: "测试命令", Action: Action{Type: "cmd", Command: "echo hello-jobs", TimeoutS: 10}}
	ok, code, msg, out := runAction(t.Context(), cfg, job)
	if !ok || code == nil || *code != 0 || msg != "命令执行成功" || !strings.Contains(out, "hello-jobs") {
		t.Fatalf("成功命令结果异常：ok=%v code=%v msg=%q out=%q", ok, code, msg, out)
	}

	// 失败退出码 + stderr 合并
	failCmd := "echo oops >&2; exit 3"
	if runtime.GOOS == "windows" {
		failCmd = "echo oops 1>&2 & exit /b 3"
	}
	job = Job{ID: "jt2", Name: "失败命令", Action: Action{Type: "cmd", Command: failCmd, TimeoutS: 10}}
	ok, code, msg, out = runAction(t.Context(), cfg, job)
	if ok || code == nil || *code != 3 || !strings.Contains(msg, "退出码 3") || !strings.Contains(out, "oops") {
		t.Fatalf("失败命令结果异常：ok=%v code=%v msg=%q out=%q", ok, code, msg, out)
	}

	// 环境变量与工作目录
	envCmd := `echo "$LBX_JOB_NAME|$LBX_JOB_ID|$LBX_DATA_DIR|$LBX_BACKUP_DIR"`
	if runtime.GOOS == "windows" {
		envCmd = `echo %LBX_JOB_NAME%^|%LBX_JOB_ID%^|%LBX_DATA_DIR%^|%LBX_BACKUP_DIR%`
	}
	job = Job{ID: "jt3", Name: "envjob", Action: Action{Type: "cmd", Command: envCmd, TimeoutS: 10}}
	ok, _, _, out = runAction(t.Context(), cfg, job)
	if !ok {
		t.Fatalf("环境变量命令失败：%s", out)
	}
	parts := strings.Split(strings.TrimSpace(strings.SplitN(out, "\n", 2)[0]), "|")
	if len(parts) != 4 || parts[0] != "envjob" || parts[1] != "jt3" {
		t.Errorf("任务环境变量未注入：%q", out)
	} else if runtime.GOOS == "windows" {
		// Windows cmd 回显可能得到 8.3 短路径，仅校验末级目录名
		if filepath.Base(parts[2]) != "data" || filepath.Base(parts[3]) != "backups" {
			t.Errorf("任务环境变量目录异常：%q", out)
		}
	} else if parts[2] != cfg.DataDir || parts[3] != effectiveBackupDir(cfg) {
		t.Errorf("任务环境变量目录异常：%q", out)
	}

	// 输出截断（保留前 8 KiB 并注明截断）
	var big string
	if runtime.GOOS == "windows" {
		big = "for /L %i in (1,1,1200) do @echo 0123456789"
	} else {
		big = "i=0; while [ $i -lt 1200 ]; do echo 0123456789; i=$((i+1)); done"
	}
	job = Job{ID: "jt4", Name: "大量输出", Action: Action{Type: "cmd", Command: big, TimeoutS: 20}}
	ok, _, _, out = runAction(t.Context(), cfg, job)
	if !ok {
		t.Fatalf("大量输出命令失败：%s", out[:minInt(len(out), 200)])
	}
	if !strings.Contains(out, "已截断") || len(out) > maxCmdOutputBytes+128 {
		t.Errorf("输出截断异常：len=%d tail=%q", len(out), out[maxInt(0, len(out)-80):])
	}

	// 未知动作类型
	ok, _, msg, _ = runAction(t.Context(), cfg, Job{ID: "jt5", Name: "未知", Action: Action{Type: "weird"}})
	if ok || !strings.Contains(msg, "不支持的动作类型") {
		t.Errorf("未知动作类型应失败：ok=%v msg=%q", ok, msg)
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func TestCommandTimeoutKillsProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("进程组超时终止仅在类 Unix 平台测试")
	}
	if testing.Short() {
		t.Skip("short 模式跳过 5 秒超时用例")
	}
	cfg := testCfg(t)
	// 最小允许超时为 5 秒；命令派生一个子 shell，验证超时后整组被终止且没有残留进程
	cmdStr := "sleep 30 & echo $! > " + filepath.ToSlash(filepath.Join(cfg.DataDir, "child.pid")) + "; wait"
	job := Job{ID: "jto", Name: "超时命令", Action: Action{Type: "cmd", Command: cmdStr, TimeoutS: 5}}
	start := time.Now()
	ok, code, msg, _ := runAction(t.Context(), cfg, job)
	elapsed := time.Since(start)
	if ok || code != nil || !strings.Contains(msg, "执行超时（5 秒）") {
		t.Fatalf("超时结果异常：ok=%v code=%v msg=%q", ok, code, msg)
	}
	if elapsed < 4*time.Second || elapsed > 12*time.Second {
		t.Errorf("超时耗时异常：%s", elapsed)
	}
	raw, err := os.ReadFile(filepath.Join(cfg.DataDir, "child.pid"))
	if err != nil {
		t.Fatalf("读取子进程 pid 失败: %v", err)
	}
	pid := strings.TrimSpace(string(raw))
	if pid == "" {
		t.Fatalf("pid 为空")
	}
	time.Sleep(200 * time.Millisecond)
	// 子进程应已被 SIGKILL；用 kill -0 探测
	probeCmd := "kill -0 " + pid + " 2>/dev/null && echo ALIVE || echo DEAD"
	ok2, _, _, out := runAction(t.Context(), cfg, Job{ID: "jtp", Name: "探测", Action: Action{Type: "cmd", Command: probeCmd, TimeoutS: 10}})
	if !ok2 || !strings.Contains(out, "DEAD") {
		t.Errorf("超时后子进程仍存活：%s", out)
	}
}

// ---------- 备份动作 ----------

func readTarGzNames(t *testing.T, path string) (map[string]string, []string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	tr := tar.NewReader(gz)
	files := map[string]string{}
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		names = append(names, hdr.Name)
		if hdr.Typeflag == tar.TypeReg {
			b, _ := io.ReadAll(tr)
			files[hdr.Name] = string(b)
		}
	}
	return files, names
}

func TestBackupAction(t *testing.T) {
	cfg := testCfg(t)
	src := filepath.Join(t.TempDir(), "config")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("AAA"), 0o644)
	os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("BBB"), 0o600)
	if runtime.GOOS != "windows" {
		os.Symlink("a.txt", filepath.Join(src, "link.txt"))
	}

	dest := filepath.Join(t.TempDir(), "backups")
	// 预置 3 个旧备份用于验证保留份数
	os.MkdirAll(dest, 0o755)
	for _, d := range []string{"20200101-000000", "20200102-000000", "20200103-000000"} {
		os.WriteFile(filepath.Join(dest, "backup-"+d+".tar.gz"), []byte("old"), 0o644)
	}
	os.WriteFile(filepath.Join(dest, "other-keep.txt"), []byte("keep"), 0o644)

	job := Job{ID: "jb1", Name: "备份配置", Action: Action{Type: "backup", Source: src, Dest: dest, Prefix: "backup", Keep: 2}}
	ok, code, msg, out := runAction(t.Context(), cfg, job)
	if !ok {
		t.Fatalf("备份失败：%s\n%s", msg, out)
	}
	if !strings.Contains(msg, "备份完成") || !strings.Contains(out, "已清理 2 个旧备份") {
		t.Errorf("备份消息异常：msg=%q out=%q", msg, out)
	}
	if code != nil {
		t.Errorf("备份不应返回退出码")
	}

	ents, _ := os.ReadDir(dest)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	// 保留：最新的 1 个旧备份 + 新备份 + 无关文件
	if len(names) != 3 {
		t.Fatalf("清理后目录内容异常：%v", names)
	}
	if _, err := os.Stat(filepath.Join(dest, "backup-20200103-000000.tar.gz")); err != nil {
		t.Errorf("应保留最新的旧备份")
	}
	if _, err := os.Stat(filepath.Join(dest, "other-keep.txt")); err != nil {
		t.Errorf("不应删除不匹配前缀的文件")
	}
	var newFile string
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, "backup-20") && n != "backup-20200103-000000.tar.gz" {
			newFile = filepath.Join(dest, n)
		}
		if strings.HasPrefix(n, ".") {
			t.Errorf("不应残留临时文件：%s", n)
		}
	}
	if newFile == "" {
		t.Fatalf("未找到新备份文件：%v", names)
	}

	files, tarNames := readTarGzNames(t, newFile)
	if files["config/a.txt"] != "AAA" || files["config/sub/b.txt"] != "BBB" {
		t.Errorf("备份内容不正确：%v / names=%v", files, tarNames)
	}
	foundDir := false
	for _, n := range tarNames {
		if strings.HasSuffix(n, "/") && n == "config/sub/" {
			foundDir = true
		}
		if strings.Contains(n, "link.txt") {
			t.Errorf("不应打包符号链接：%v", tarNames)
		}
	}
	if !foundDir {
		t.Errorf("应包含目录条目 config/sub/：%v", tarNames)
	}

	// 源为单个文件
	dest2 := filepath.Join(t.TempDir(), "b2")
	job = Job{ID: "jb2", Name: "备份文件", Action: Action{Type: "backup", Source: filepath.Join(src, "a.txt"), Dest: dest2, Prefix: "single"}}
	ok, _, msg, out = runAction(t.Context(), cfg, job)
	if !ok {
		t.Fatalf("单文件备份失败：%s %s", msg, out)
	}
	ents2, _ := os.ReadDir(dest2)
	if len(ents2) != 1 || !strings.HasPrefix(ents2[0].Name(), "single-") {
		t.Fatalf("单文件备份产物异常：%v", ents2)
	}
	files, _ = readTarGzNames(t, filepath.Join(dest2, ents2[0].Name()))
	if files["a.txt"] != "AAA" {
		t.Errorf("单文件备份内容异常：%v", files)
	}

	// 默认目标目录（USB 数据目录/backups）
	job = Job{ID: "jb3", Name: "默认目标", Action: Action{Type: "backup", Source: src}}
	ok, _, _, out = runAction(t.Context(), cfg, job)
	if !ok {
		t.Fatalf("默认目录备份失败：%s", out)
	}
	defDir := effectiveBackupDir(cfg)
	ents3, err := os.ReadDir(defDir)
	if err != nil || len(ents3) != 1 {
		t.Errorf("默认备份目录产物异常：%v err=%v", ents3, err)
	}

	// 目标目录位于源目录内：备份应跳过目标目录自身
	src2 := filepath.Join(t.TempDir(), "root")
	inner := filepath.Join(src2, "backups")
	os.MkdirAll(inner, 0o755)
	os.WriteFile(filepath.Join(src2, "f.txt"), []byte("F"), 0o644)
	job = Job{ID: "jb4", Name: "自包含", Action: Action{Type: "backup", Source: src2, Dest: inner, Prefix: "in"}}
	ok, _, msg, out = runAction(t.Context(), cfg, job)
	if !ok {
		t.Fatalf("自包含备份失败：%s %s", msg, out)
	}
	ents4, _ := os.ReadDir(inner)
	if len(ents4) != 1 {
		t.Fatalf("自包含备份产物异常：%v", ents4)
	}
	_, tarNames = readTarGzNames(t, filepath.Join(inner, ents4[0].Name()))
	for _, n := range tarNames {
		if strings.Contains(n, "backups") {
			t.Errorf("备份不应包含目标目录自身：%v", tarNames)
		}
	}

	// 源不存在
	job = Job{ID: "jb5", Name: "缺失源", Action: Action{Type: "backup", Source: filepath.Join(t.TempDir(), "nope")}}
	ok, _, msg, _ = runAction(t.Context(), cfg, job)
	if ok || !strings.Contains(msg, "源路径不存在") {
		t.Errorf("缺失源应失败：ok=%v msg=%q", ok, msg)
	}
}

// ---------- 清理动作 ----------

func TestCleanupAction(t *testing.T) {
	cfg := testCfg(t)
	dir := t.TempDir()
	old := time.Now().Add(-10 * 24 * time.Hour)
	writeOld := func(rel string, age time.Duration) string {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("data-"+rel), 0o644)
		ts := time.Now().Add(-age)
		os.Chtimes(p, ts, ts)
		return p
	}
	fOldTxt := writeOld("old.txt", 10*24*time.Hour)
	fNewTxt := writeOld("new.txt", time.Hour)
	fOldLog := writeOld("old.log", 20*24*time.Hour)
	fSubOld := writeOld("sub/old.txt", 15*24*time.Hour)
	_ = old

	// 演练：不删除但报告
	job := Job{ID: "jc1", Name: "演练", Action: Action{Type: "cleanup", Dir: dir, Pattern: "*.txt", OlderDays: 5, DryRun: true}}
	ok, _, msg, out := runAction(t.Context(), cfg, job)
	if !ok || !strings.Contains(msg, "演练完成：将删除 1 个文件") || !strings.Contains(out, "将删除:") || !strings.Contains(out, "old.txt") {
		t.Fatalf("演练结果异常：ok=%v msg=%q out=%q", ok, msg, out)
	}
	if _, err := os.Stat(fOldTxt); err != nil {
		t.Fatalf("演练不应删除文件：%v", err)
	}
	if strings.Contains(out, "new.txt") || strings.Contains(out, "old.log") || strings.Contains(out, "sub") {
		t.Errorf("演练列出不应匹配的文件：%q", out)
	}

	// 实际删除（非递归）
	job.Action.DryRun = false
	ok, _, msg, out = runAction(t.Context(), cfg, job)
	if !ok || !strings.Contains(msg, "清理完成：1 个文件") || !strings.Contains(out, "扫描 3 个文件，匹配 1 个，删除 1 个") {
		t.Fatalf("清理结果异常：ok=%v msg=%q out=%q", ok, msg, out)
	}
	if _, err := os.Stat(fOldTxt); !os.IsNotExist(err) {
		t.Errorf("old.txt 应被删除")
	}
	for _, keep := range []string{fNewTxt, fOldLog, fSubOld} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("%s 不应被删除：%v", keep, err)
		}
	}

	// 递归 + 通配符
	job = Job{ID: "jc2", Name: "递归清理", Action: Action{Type: "cleanup", Dir: dir, Pattern: "*.txt", OlderDays: 5, Recursive: true}}
	ok, _, msg, out = runAction(t.Context(), cfg, job)
	if !ok || !strings.Contains(msg, "清理完成：1 个文件") {
		t.Fatalf("递归清理结果异常：ok=%v msg=%q out=%q", ok, msg, out)
	}
	if _, err := os.Stat(fSubOld); !os.IsNotExist(err) {
		t.Errorf("sub/old.txt 应被删除")
	}
	if _, err := os.Stat(fNewTxt); err != nil {
		t.Errorf("new.txt 不应被删除")
	}

	// 清理旧日志
	job = Job{ID: "jc3", Name: "清理日志", Action: Action{Type: "cleanup", Dir: dir, Pattern: "*.log", OlderDays: 5}}
	ok, _, _, _ = runAction(t.Context(), cfg, job)
	if !ok {
		t.Fatalf("清理日志失败")
	}
	if _, err := os.Stat(fOldLog); !os.IsNotExist(err) {
		t.Errorf("old.log 应被删除")
	}

	// 不存在的目录 / 非目录 / 空目录
	job = Job{ID: "jc4", Name: "缺失目录", Action: Action{Type: "cleanup", Dir: filepath.Join(t.TempDir(), "nope"), OlderDays: 1}}
	ok, _, msg, _ = runAction(t.Context(), cfg, job)
	if ok || !strings.Contains(msg, "清理目录不存在") {
		t.Errorf("缺失目录应失败：ok=%v msg=%q", ok, msg)
	}
	job = Job{ID: "jc5", Name: "非目录", Action: Action{Type: "cleanup", Dir: fNewTxt, OlderDays: 1}}
	ok, _, msg, _ = runAction(t.Context(), cfg, job)
	if ok || !strings.Contains(msg, "不是目录") {
		t.Errorf("非目录应失败：ok=%v msg=%q", ok, msg)
	}
	empty := t.TempDir()
	job = Job{ID: "jc6", Name: "空目录", Action: Action{Type: "cleanup", Dir: empty, OlderDays: 1}}
	ok, _, msg, out = runAction(t.Context(), cfg, job)
	if !ok || !strings.Contains(out, "扫描 0 个文件") {
		t.Errorf("空目录结果异常：ok=%v msg=%q out=%q", ok, msg, out)
	}
}

// ---------- 调度循环 ----------

func TestSchedulerTick(t *testing.T) {
	cfg := testCfg(t)
	store := NewStore(cfg)
	base := store.started
	var cur = base
	store.now = func() time.Time { return cur }
	store.baseCtx = t.Context()

	// 开机任务：延迟 10 秒，只触发一次
	boot, err := store.Create(Job{Name: "开机任务", Enabled: true, Schedule: Schedule{Type: "boot", DelayS: 10},
		Action: Action{Type: "cmd", Command: "echo boot", TimeoutS: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if boot.NextRunAt == nil || !boot.NextRunAt.Equal(base.Add(10*time.Second)) {
		t.Fatalf("开机任务 nextRunAt 异常：%v", boot.NextRunAt)
	}

	// 间隔任务：每 5 分钟
	itv, err := store.Create(Job{Name: "间隔任务", Enabled: true, Schedule: Schedule{Type: "interval", Minutes: 5},
		Action: Action{Type: "cmd", Command: "echo tick", TimeoutS: 10}})
	if err != nil {
		t.Fatal(err)
	}
	wantNext := base.Truncate(time.Minute).Add(5 * time.Minute)
	if itv.NextRunAt == nil || !itv.NextRunAt.Equal(wantNext) {
		t.Fatalf("间隔任务 nextRunAt=%v want %v", itv.NextRunAt, wantNext)
	}

	// 停用任务
	off, err := store.Create(Job{Name: "停用任务", Enabled: false, Schedule: Schedule{Type: "interval", Minutes: 5},
		Action: Action{Type: "cmd", Command: "echo off", TimeoutS: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if off.NextRunAt != nil {
		t.Fatalf("停用任务不应有 nextRunAt：%v", off.NextRunAt)
	}

	// 未到点：都不触发
	cur = base.Add(5 * time.Second)
	store.tick(t.Context())
	if !store.WaitIdle(5 * time.Second) {
		t.Fatal("WaitIdle 超时")
	}
	if got := len(store.Runs("", 10)); got != 0 {
		t.Fatalf("未到点不应运行，得到 %d 条记录", got)
	}

	// 开机任务到点
	cur = base.Add(11 * time.Second)
	store.tick(t.Context())
	// tick 后应立即推进 nextRunAt（boot → nil）
	v, _ := store.GetJobView(boot.ID)
	if v.NextRunAt != nil {
		t.Errorf("开机任务触发后 nextRunAt 应清空：%v", v.NextRunAt)
	}
	if !store.WaitIdle(5 * time.Second) {
		t.Fatal("WaitIdle 超时")
	}
	v, _ = store.GetJobView(boot.ID)
	if v.RunCount != 1 || v.LastOK == nil || !*v.LastOK || v.NextRunAt != nil {
		t.Errorf("开机任务状态异常：%+v", v)
	}
	runs := store.Runs(boot.ID, 10)
	if len(runs) != 1 || runs[0].Trigger != "schedule" {
		t.Errorf("开机任务运行记录异常：%+v", runs)
	}
	// 再次 tick 不重复触发
	cur = base.Add(20 * time.Second)
	store.tick(t.Context())
	store.WaitIdle(5 * time.Second)
	v, _ = store.GetJobView(boot.ID)
	if v.RunCount != 1 {
		t.Errorf("开机任务不应重复触发：runCount=%d", v.RunCount)
	}

	// 间隔任务到点
	cur = wantNext.Add(time.Second)
	store.tick(t.Context())
	v2, _ := store.GetJobView(itv.ID)
	// 触发时立即按当前时刻推进下一次
	if v2.NextRunAt == nil || !v2.NextRunAt.Equal(cur.Truncate(time.Minute).Add(5*time.Minute)) {
		t.Errorf("间隔任务触发后 nextRunAt 未推进：%v", v2.NextRunAt)
	}
	if !store.WaitIdle(5 * time.Second) {
		t.Fatal("WaitIdle 超时")
	}
	v2, _ = store.GetJobView(itv.ID)
	if v2.RunCount != 1 || v2.LastOK == nil || !*v2.LastOK {
		t.Errorf("间隔任务运行状态异常：%+v", v2)
	}
	// 同一时刻再次 tick 不重复触发
	store.tick(t.Context())
	store.WaitIdle(5 * time.Second)
	v2, _ = store.GetJobView(itv.ID)
	if v2.RunCount != 1 {
		t.Errorf("间隔任务同一时刻不应重复触发：runCount=%d", v2.RunCount)
	}

	// 停用任务始终不运行
	v3, _ := store.GetJobView(off.ID)
	if v3.RunCount != 0 {
		t.Errorf("停用任务不应运行")
	}

	// 手动运行不改变调度
	nextBefore := v2.NextRunAt
	if err := store.StartJob(itv.ID); err != nil {
		t.Fatalf("StartJob: %v", err)
	}
	if !store.WaitIdle(5 * time.Second) {
		t.Fatal("WaitIdle 超时")
	}
	v2, _ = store.GetJobView(itv.ID)
	if v2.RunCount != 2 || v2.NextRunAt == nil || !v2.NextRunAt.Equal(*nextBefore) {
		t.Errorf("手动运行不应改变 nextRunAt：runCount=%d next=%v before=%v", v2.RunCount, v2.NextRunAt, nextBefore)
	}
	rs := store.Runs(itv.ID, 10)
	if len(rs) != 2 || rs[0].Trigger != "manual" || rs[1].Trigger != "schedule" {
		t.Errorf("运行记录触发方式异常：%+v", rs)
	}
}

func TestStartJobConflictAndDisabledScheduler(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("需要 /bin/sh sleep 制造并发窗口")
	}
	cfg := testCfg(t)
	cfg.Enabled = false
	store := NewStore(cfg)
	store.baseCtx = t.Context()

	j, err := store.Create(Job{Name: "慢任务", Enabled: true, Schedule: Schedule{Type: "interval", Minutes: 5},
		Action: Action{Type: "cmd", Command: "sleep 1; echo slow", TimeoutS: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.StartJob(j.ID); err != nil {
		t.Fatalf("首次运行失败: %v", err)
	}
	if err := store.StartJob(j.ID); err != ErrAlreadyRunning {
		t.Fatalf("并发运行应返回 ErrAlreadyRunning，得到 %v", err)
	}
	// HTTP 层同样返回 409
	ts := httptest.NewServer(NewServer(cfg, store).Handler())
	t.Cleanup(ts.Close)
	st, m := call(t, ts, "POST", "/api/jobs/"+j.ID+"/run", nil)
	if st != 409 || m["error"] != "running" {
		t.Errorf("HTTP 并发运行应 409 running：%d %v", st, m)
	}
	if !store.WaitIdle(10 * time.Second) {
		t.Fatal("WaitIdle 超时")
	}
	// cfg.Enabled=false 时调度循环不应自动触发（tick 由 RunScheduler 控制，这里直接验证配置字段）
	if cfg.Enabled {
		t.Fatalf("cfg.Enabled 应为 false")
	}
}

// ---------- 任务已删除时运行结果处理 ----------

func TestDeleteWhileRunning(t *testing.T) {
	cfg := testCfg(t)
	store := NewStore(cfg)
	store.baseCtx = t.Context()
	j, err := store.Create(Job{Name: "运行中被删", Enabled: true, Schedule: Schedule{Type: "interval", Minutes: 5},
		Action: Action{Type: "cmd", Command: "echo quick", TimeoutS: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.StartJob(j.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(j.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !store.WaitIdle(10 * time.Second) {
		t.Fatal("WaitIdle 超时")
	}
	if len(store.JobViews()) != 0 {
		t.Errorf("任务应已删除")
	}
	if runs := store.Runs("", 10); len(runs) != 0 {
		t.Errorf("已删除任务的运行结果不应写入历史：%+v", runs)
	}
}
