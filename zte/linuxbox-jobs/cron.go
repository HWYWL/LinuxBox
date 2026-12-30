package jobs

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Schedule 描述任务的触发方式。
// type: interval | daily | weekly | monthly | boot | cron
type Schedule struct {
	Type     string `json:"type"`
	Minutes  int    `json:"minutes,omitempty"`  // interval：间隔分钟（1–10080）
	Time     string `json:"time,omitempty"`     // daily/weekly/monthly："HH:MM"
	Weekdays []int  `json:"weekdays,omitempty"` // weekly：0=周日 … 6=周六
	Days     []int  `json:"days,omitempty"`     // monthly：1–31，超出当月天数按月末
	DelayS   int    `json:"delayS,omitempty"`   // boot：启动后延迟秒数（0–3600）
	Cron     string `json:"cron,omitempty"`     // cron：5 段标准 Cron（分 时 日 月 周）
}

var weekdayNames = [7]string{"日", "一", "二", "三", "四", "五", "六"}

// normalizeSchedule 校验并规范化调度配置，返回的错误为可直接展示的中文说明。
func normalizeSchedule(s *Schedule) error {
	s.Type = strings.ToLower(strings.TrimSpace(s.Type))
	switch s.Type {
	case "interval":
		if s.Minutes < 1 || s.Minutes > 10080 {
			return fmt.Errorf("间隔分钟数必须在 1–10080 之间")
		}
		*s = Schedule{Type: s.Type, Minutes: s.Minutes}
	case "daily":
		t, err := parseHHMM(s.Time)
		if err != nil {
			return err
		}
		*s = Schedule{Type: s.Type, Time: t}
	case "weekly":
		t, err := parseHHMM(s.Time)
		if err != nil {
			return err
		}
		seen := map[int]bool{}
		days := make([]int, 0, len(s.Weekdays))
		for _, d := range s.Weekdays {
			if d < 0 || d > 6 {
				return fmt.Errorf("星期取值必须在 0–6 之间（0=周日）")
			}
			if !seen[d] {
				seen[d] = true
				days = append(days, d)
			}
		}
		if len(days) == 0 {
			return fmt.Errorf("每周调度至少选择一天")
		}
		sort.Ints(days)
		*s = Schedule{Type: s.Type, Time: t, Weekdays: days}
	case "monthly":
		t, err := parseHHMM(s.Time)
		if err != nil {
			return err
		}
		seen := map[int]bool{}
		days := make([]int, 0, len(s.Days))
		for _, d := range s.Days {
			if d < 1 || d > 31 {
				return fmt.Errorf("每月日期必须在 1–31 之间")
			}
			if !seen[d] {
				seen[d] = true
				days = append(days, d)
			}
		}
		if len(days) == 0 {
			return fmt.Errorf("每月调度至少选择一天")
		}
		sort.Ints(days)
		*s = Schedule{Type: s.Type, Time: t, Days: days}
	case "boot":
		if s.DelayS < 0 || s.DelayS > 3600 {
			return fmt.Errorf("启动后延迟秒数必须在 0–3600 之间")
		}
		*s = Schedule{Type: s.Type, DelayS: s.DelayS}
	case "cron":
		expr := strings.Join(strings.Fields(s.Cron), " ")
		if _, err := parseCron(expr); err != nil {
			return err
		}
		*s = Schedule{Type: s.Type, Cron: expr}
	default:
		return fmt.Errorf("不支持的调度类型 %q", s.Type)
	}
	return nil
}

func parseHHMM(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, ":")
	if len(parts) != 2 {
		return "", fmt.Errorf("时间格式应为 HH:MM（例如 03:30）")
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 || len(parts[1]) != 2 {
		return "", fmt.Errorf("时间格式应为 HH:MM（00:00–23:59）")
	}
	return fmt.Sprintf("%02d:%02d", h, m), nil
}

func hhmm(s string) (int, int) {
	parts := strings.Split(s, ":")
	h, _ := strconv.Atoi(parts[0])
	m, _ := strconv.Atoi(parts[1])
	return h, m
}

// ---------- 5 段 Cron 解析 ----------

type cronSpec struct {
	minute  [60]bool
	hour    [24]bool
	dom     [32]bool
	month   [13]bool
	dow     [7]bool
	domAny  bool
	dowAny  bool
	allAny  bool // 五段均为 *，等价于每分钟
	rawText string
}

var monthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}
var dowNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
}

// parseCron 解析标准 5 段 Cron：分 时 日 月 周。支持 * , - / 与英文月/周缩写。
func parseCron(expr string) (*cronSpec, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("Cron 需为 5 段：分 时 日 月 周（例如 0 4 * * *）")
	}
	sp := &cronSpec{rawText: strings.Join(fields, " ")}
	if err := parseCronField(fields[0], 0, 59, sp.minute[:], nil, "分钟"); err != nil {
		return nil, err
	}
	if err := parseCronField(fields[1], 0, 23, sp.hour[:], nil, "小时"); err != nil {
		return nil, err
	}
	if err := parseCronField(fields[2], 1, 31, sp.dom[:], nil, "日"); err != nil {
		return nil, err
	}
	if err := parseCronField(fields[3], 1, 12, sp.month[:], monthNames, "月"); err != nil {
		return nil, err
	}
	// 周字段支持 0–7，7 与 0 都表示周日。
	var dow7 [8]bool
	if err := parseCronField(fields[4], 0, 7, dow7[:], dowNames, "周"); err != nil {
		return nil, err
	}
	for i := 0; i < 7; i++ {
		sp.dow[i] = dow7[i]
	}
	if dow7[7] {
		sp.dow[0] = true
	}
	sp.domAny = isStarField(fields[2])
	sp.dowAny = isStarField(fields[4])
	sp.allAny = true
	for i := range sp.minute {
		if !sp.minute[i] {
			sp.allAny = false
		}
	}
	for i := range sp.hour {
		if !sp.hour[i] {
			sp.allAny = false
		}
	}
	return sp, nil
}

func isStarField(f string) bool {
	return f == "*" || strings.HasPrefix(f, "*/")
}

func parseCronField(field string, min, max int, dst []bool, names map[string]int, label string) error {
	if field == "" {
		return fmt.Errorf("%s字段为空", label)
	}
	items := strings.Split(field, ",")
	for _, it := range items {
		if it == "" {
			return fmt.Errorf("%s字段存在空项：%q", label, field)
		}
		step := 1
		rangePart := it
		if idx := strings.Index(it, "/"); idx >= 0 {
			rangePart = it[:idx]
			stepStr := it[idx+1:]
			n, err := strconv.Atoi(stepStr)
			if err != nil || n < 1 || n > 1000 {
				return fmt.Errorf("%s字段步长无效：%q", label, it)
			}
			step = n
		}
		var from, to int
		switch {
		case rangePart == "*":
			from, to = min, max
		case strings.Contains(rangePart, "-"):
			ps := strings.SplitN(rangePart, "-", 2)
			a, err1 := cronValue(ps[0], names)
			b, err2 := cronValue(ps[1], names)
			if err1 != nil || err2 != nil {
				return fmt.Errorf("%s字段无效：%q", label, it)
			}
			if a < min || a > max || b < min || b > max || a > b {
				return fmt.Errorf("%s字段超出范围 %d–%d：%q", label, min, max, it)
			}
			from, to = a, b
		default:
			a, err := cronValue(rangePart, names)
			if err != nil {
				return fmt.Errorf("%s字段无效：%q", label, it)
			}
			if a < min || a > max {
				return fmt.Errorf("%s字段超出范围 %d–%d：%q", label, min, max, it)
			}
			if strings.Contains(it, "/") {
				from, to = a, max
			} else {
				from, to = a, a
			}
		}
		for v := from; v <= to; v += step {
			if v >= 0 && v < len(dst) {
				dst[v] = true
			}
		}
	}
	return nil
}

func cronValue(tok string, names map[string]int) (int, error) {
	if names != nil {
		if v, ok := names[strings.ToLower(tok)]; ok {
			return v, nil
		}
	}
	return strconv.Atoi(tok)
}

func (sp *cronSpec) matches(t time.Time) bool {
	if !sp.minute[t.Minute()] || !sp.hour[t.Hour()] || !sp.month[int(t.Month())] {
		return false
	}
	domOK := sp.dom[t.Day()]
	dowOK := sp.dow[int(t.Weekday())]
	if !sp.domAny && !sp.dowAny {
		// 日与周都被限定时取「或」，与 Vixie cron 一致。
		return domOK || dowOK
	}
	return domOK && dowOK
}

// next 返回严格晚于 after 的下一次触发时间；4 年内无匹配返回零值。
func (sp *cronSpec) next(after time.Time) time.Time {
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(4, 0, 0)
	for t.Before(limit) {
		if sp.matches(t) {
			return t
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}
}

// ---------- 下一次触发时间 ----------

// nextRun 计算 after 之后的下一次触发时间。类型为 boot 时以进程启动时刻 started 为基准；
// 无后续触发（boot 已过、cron 永不匹配）返回零值。
func nextRun(s Schedule, after time.Time, started time.Time) time.Time {
	switch s.Type {
	case "interval":
		base := after.Truncate(time.Minute)
		return base.Add(time.Duration(s.Minutes) * time.Minute)
	case "daily":
		h, m := hhmm(s.Time)
		cand := time.Date(after.Year(), after.Month(), after.Day(), h, m, 0, 0, after.Location())
		if !cand.After(after) {
			cand = cand.AddDate(0, 0, 1)
		}
		return cand
	case "weekly":
		h, m := hhmm(s.Time)
		set := map[int]bool{}
		for _, d := range s.Weekdays {
			set[d] = true
		}
		day := time.Date(after.Year(), after.Month(), after.Day(), 0, 0, 0, 0, after.Location())
		for i := 0; i < 8; i++ {
			d := day.AddDate(0, 0, i)
			if !set[int(d.Weekday())] {
				continue
			}
			cand := time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, after.Location())
			if cand.After(after) {
				return cand
			}
		}
		return time.Time{}
	case "monthly":
		h, m := hhmm(s.Time)
		base := time.Date(after.Year(), after.Month(), 1, 0, 0, 0, 0, after.Location())
		for i := 0; i < 48; i++ {
			first := base.AddDate(0, i, 0)
			lastDay := first.AddDate(0, 1, -1).Day()
			for _, d := range s.Days {
				day := d
				if day > lastDay {
					day = lastDay
				}
				cand := time.Date(first.Year(), first.Month(), day, h, m, 0, 0, after.Location())
				if cand.After(after) {
					return cand
				}
			}
		}
		return time.Time{}
	case "boot":
		if started.IsZero() {
			return time.Time{}
		}
		t := started.Add(time.Duration(s.DelayS) * time.Second)
		if t.After(after) {
			return t
		}
		return time.Time{}
	case "cron":
		sp, err := parseCron(s.Cron)
		if err != nil {
			return time.Time{}
		}
		return sp.next(after)
	}
	return time.Time{}
}

// describeSchedule 返回人类可读的中文调度描述。
func describeSchedule(s Schedule) string {
	switch s.Type {
	case "interval":
		if s.Minutes%1440 == 0 && s.Minutes >= 1440 {
			return fmt.Sprintf("每 %d 天", s.Minutes/1440)
		}
		if s.Minutes%60 == 0 && s.Minutes >= 60 {
			return fmt.Sprintf("每 %d 小时", s.Minutes/60)
		}
		return fmt.Sprintf("每 %d 分钟", s.Minutes)
	case "daily":
		return "每天 " + s.Time
	case "weekly":
		names := make([]string, 0, len(s.Weekdays))
		for _, d := range s.Weekdays {
			if d >= 0 && d <= 6 {
				names = append(names, "周"+weekdayNames[d])
			}
		}
		return "每" + strings.Join(names, "、") + " " + s.Time
	case "monthly":
		ds := make([]string, 0, len(s.Days))
		for _, d := range s.Days {
			ds = append(ds, strconv.Itoa(d))
		}
		return "每月 " + strings.Join(ds, "、") + " 日 " + s.Time
	case "boot":
		if s.DelayS <= 0 {
			return "开机后立即"
		}
		return fmt.Sprintf("开机后 %d 秒", s.DelayS)
	case "cron":
		return "Cron " + s.Cron
	}
	return "未配置"
}
