package dashboard

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// ---------- 对外快照结构（前端 /api/overview 直接消费） ----------

// CPUStat 为 CPU 总体使用率、负载与核心数。
type CPUStat struct {
	UsagePct float64 `json:"usagePct"` // 0–100
	Cores    int     `json:"cores"`
	Load1    float64 `json:"load1"`
	Load5    float64 `json:"load5"`
	Load15   float64 `json:"load15"`
}

// MemStat 为物理内存与交换分区使用情况（字节）。
type MemStat struct {
	TotalBytes     uint64  `json:"totalBytes"`
	UsedBytes      uint64  `json:"usedBytes"`
	AvailBytes     uint64  `json:"availBytes"`
	FreeBytes      uint64  `json:"freeBytes"`
	BuffersBytes   uint64  `json:"buffersBytes"`
	CachedBytes    uint64  `json:"cachedBytes"`
	SwapTotalBytes uint64  `json:"swapTotalBytes"`
	SwapUsedBytes  uint64  `json:"swapUsedBytes"`
	UsedPct        float64 `json:"usedPct"`
	SwapPct        float64 `json:"swapPct"`
}

// DiskStat 为一个挂载点的容量使用情况。
type DiskStat struct {
	Mount       string  `json:"mount"`
	FSType      string  `json:"fsType"`
	Device      string  `json:"device"`
	TotalBytes  uint64  `json:"totalBytes"`
	UsedBytes   uint64  `json:"usedBytes"`
	AvailBytes  uint64  `json:"availBytes"`
	UsedPct     float64 `json:"usedPct"`
	ReadOnly    bool    `json:"readOnly"`
	Formattable bool    `json:"formattable,omitempty"` // 可通过本插件格式化为 ext4 的 USB 外接存储
}

// IfaceStat 为单个网络接口的累计字节与当前速率（字节/秒）。
type IfaceStat struct {
	Name    string  `json:"name"`
	RxBytes uint64  `json:"rxBytes"`
	TxBytes uint64  `json:"txBytes"`
	RxBps   float64 `json:"rxBps"`
	TxBps   float64 `json:"txBps"`
}

// NetStat 为除 lo 之外所有接口的汇总网络状态。
type NetStat struct {
	RxBps   float64     `json:"rxBps"`
	TxBps   float64     `json:"txBps"`
	RxBytes uint64      `json:"rxBytes"`
	TxBytes uint64      `json:"txBytes"`
	Ifaces  []IfaceStat `json:"ifaces"`
}

// TempSensor 为单个温度传感器读数（摄氏度）。
type TempSensor struct {
	Name   string  `json:"name"`
	Source string  `json:"source"` // thermal / hwmon
	TempC  float64 `json:"tempC"`
}

// TempStat 为温度汇总：取全部传感器中的最高值。
type TempStat struct {
	MaxC    float64      `json:"maxC"`
	Sensor  string       `json:"sensor"`
	Sensors []TempSensor `json:"sensors"`
}

// ProcItem 为进程 Top 列表的一项。
type ProcItem struct {
	PID      int     `json:"pid"`
	Name     string  `json:"name"`
	CPUPct   float64 `json:"cpuPct"` // 相对单核，可超过 100
	RSSBytes uint64  `json:"rssBytes"`
}

// Snapshot 是一次采样得到的完整指标快照。
type Snapshot struct {
	Time         int64      `json:"time"` // 毫秒时间戳
	CPU          CPUStat    `json:"cpu"`
	Mem          MemStat    `json:"mem"`
	Disks        []DiskStat `json:"disks"`
	Net          NetStat    `json:"net"`
	Temp         TempStat   `json:"temp"`
	TopProcs     []ProcItem `json:"topProcs"`
	ProcessCount int        `json:"processCount"`
	UptimeS      uint64     `json:"uptimeS"`
}

// HistoryPoint 为趋势图的一个点（每采样间隔一个）。
type HistoryPoint struct {
	T    int64   `json:"t"`
	CPU  float64 `json:"cpu"`
	Mem  float64 `json:"mem"`
	Temp float64 `json:"temp"` // 无传感器时为 0
	Rx   float64 `json:"rx"`   // 字节/秒
	Tx   float64 `json:"tx"`   // 字节/秒
}

// StaticInfo 为进程启动后基本不变的设备/系统信息。
type StaticInfo struct {
	Hostname string `json:"hostname"`
	Model    string `json:"model"`
	Kernel   string `json:"kernel"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	CPUModel string `json:"cpuModel"`
	Cores    int    `json:"cores"`
}

// ---------- 纯解析函数（可单测，不依赖 Linux） ----------

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// clampPct 将百分比夹紧到 0–100 并保留 1 位小数。
func clampPct(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return round1(v)
}

// parseCPUStatLine 解析 /proc/stat 的 `cpu ` 汇总行，返回总 jiffies 与空闲（idle+iowait）。
func parseCPUStatLine(line string) (total, idle uint64, ok bool) {
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return 0, 0, false
	}
	// user nice system idle iowait irq softirq steal（guest/guest_nice 不计入总量）
	for i := 1; i <= 8 && i < len(f); i++ {
		v, err := strconv.ParseUint(f[i], 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total += v
		if i == 4 || i == 5 { // idle、iowait
			idle += v
		}
	}
	if total == 0 {
		return 0, 0, false
	}
	return total, idle, true
}

// cpuUsagePct 由两次采样的累计值计算区间 CPU 使用率（0–100，1 位小数）。
func cpuUsagePct(prevTotal, prevIdle, curTotal, curIdle uint64) float64 {
	if curTotal <= prevTotal || curIdle < prevIdle && curIdle > 0 {
		return 0
	}
	dTotal := curTotal - prevTotal
	var dIdle uint64
	if curIdle > prevIdle {
		dIdle = curIdle - prevIdle
	}
	if dIdle > dTotal {
		dIdle = dTotal
	}
	return clampPct(float64(dTotal-dIdle) * 100 / float64(dTotal))
}

// parseMeminfoBytes 解析 /proc/meminfo，值由 kB 转成字节。
func parseMeminfoBytes(text string) map[string]uint64 {
	out := make(map[string]uint64, 16)
	for _, line := range strings.Split(text, "\n") {
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		fields := strings.Fields(line[idx+1:])
		if key == "" || len(fields) == 0 {
			continue
		}
		v, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		if len(fields) > 1 && strings.EqualFold(fields[1], "kB") {
			v *= 1024
		}
		out[key] = v
	}
	return out
}

// buildMemStat 由 /proc/meminfo 的字节值计算内存与交换使用情况。
func buildMemStat(m map[string]uint64) MemStat {
	total := m["MemTotal"]
	free := m["MemFree"]
	buffers := m["Buffers"]
	cached := m["Cached"]
	shmem := m["Shmem"]
	srecl := m["SReclaimable"]

	avail, hasAvail := m["MemAvailable"]
	if !hasAvail {
		// 老内核（< 3.14）没有 MemAvailable：按 free + buffers + cached 估算
		avail = free + buffers + cached
		if srecl > shmem {
			avail += srecl - shmem
		}
	}
	if avail > total {
		avail = total
	}
	used := uint64(0)
	if total > avail {
		used = total - avail
	}
	cacheBytes := uint64(0)
	if cached > shmem {
		cacheBytes = cached - shmem
	}
	cacheBytes += srecl
	cacheBytes += buffers

	swapTotal := m["SwapTotal"]
	swapFree := m["SwapFree"]
	swapUsed := uint64(0)
	if swapTotal > swapFree {
		swapUsed = swapTotal - swapFree
	}
	st := MemStat{
		TotalBytes:     total,
		UsedBytes:      used,
		AvailBytes:     avail,
		FreeBytes:      free,
		BuffersBytes:   buffers,
		CachedBytes:    cacheBytes,
		SwapTotalBytes: swapTotal,
		SwapUsedBytes:  swapUsed,
	}
	if total > 0 {
		st.UsedPct = clampPct(float64(used) * 100 / float64(total))
	}
	if swapTotal > 0 {
		st.SwapPct = clampPct(float64(swapUsed) * 100 / float64(swapTotal))
	}
	return st
}

// parseLoadavg 解析 /proc/loadavg，返回 1/5/15 分钟负载。
func parseLoadavg(text string) (l1, l5, l15 float64) {
	f := strings.Fields(text)
	if len(f) < 3 {
		return 0, 0, 0
	}
	l1, _ = strconv.ParseFloat(f[0], 64)
	l5, _ = strconv.ParseFloat(f[1], 64)
	l15, _ = strconv.ParseFloat(f[2], 64)
	return round2(l1), round2(l5), round2(l15)
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// parseProcUptime 解析 /proc/uptime 的第一列（秒）。
func parseProcUptime(text string) uint64 {
	f := strings.Fields(text)
	if len(f) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil || v < 0 {
		return 0
	}
	return uint64(v)
}

type netCounters struct {
	rx uint64
	tx uint64
}

// parseProcNetDev 解析 /proc/net/dev，返回每个接口的累计收发字节（含 lo）。
func parseProcNetDev(text string) map[string]netCounters {
	out := make(map[string]netCounters)
	for _, line := range strings.Split(text, "\n") {
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		if name == "" || strings.ContainsAny(name, "|") {
			continue
		}
		f := strings.Fields(line[idx+1:])
		if len(f) < 9 {
			continue
		}
		rx, err1 := strconv.ParseUint(f[0], 10, 64)
		tx, err2 := strconv.ParseUint(f[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out[name] = netCounters{rx: rx, tx: tx}
	}
	return out
}

type mountEntry struct {
	Device   string
	Mount    string
	FSType   string
	ReadOnly bool
}

// unescapeMountPath 还原 /proc/mounts 中的八进制转义（空格等）。
func unescapeMountPath(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parseMounts 解析 /proc/mounts，按挂载点索引。
func parseMounts(text string) map[string]mountEntry {
	out := make(map[string]mountEntry)
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		mnt := unescapeMountPath(f[1])
		opts := "," + f[3] + ","
		out[mnt] = mountEntry{
			Device:   unescapeMountPath(f[0]),
			Mount:    mnt,
			FSType:   f[2],
			ReadOnly: strings.Contains(opts, ",ro,"),
		}
	}
	return out
}

// diskCandidates 为概览页展示的固定挂载点（按顺序；仅保留实际挂载点，/ 始终保留）。
var diskCandidates = []string{"/", "/tmp", "/overlay", "/mnt", "/opt", "/data", "/boot"}

// pseudoFSTypes 为 /mnt 下不展示的伪文件系统类型。
var pseudoFSTypes = map[string]bool{
	"proc": true, "sysfs": true, "devtmpfs": true, "devpts": true, "tmpfs": true,
	"debugfs": true, "tracefs": true, "securityfs": true, "cgroup": true, "cgroup2": true,
	"pstore": true, "bpf": true, "autofs": true, "mqueue": true, "hugetlbfs": true,
	"configfs": true, "fusectl": true, "nsfs": true, "overlay": true, "squashfs": true,
	"rpc_pipefs": true, "binfmt_misc": true, "efivarfs": true,
}

// diskMountList 从挂载表中挑出要展示的存储挂载点：
//   - / 始终保留；
//   - 真实块设备上的本地文件系统（如闪存 /Plugin、/usercfg、/defcfg，或 eMMC 数据分区）全部展示；
//   - 固定候选中的内存挂载（/tmp 等）按需保留；
//   - 补充 /mnt 下一层的真实外置存储挂载，跳过嵌套挂载与伪文件系统。
func diskMountList(mounts map[string]mountEntry) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(mnt string) {
		if !seen[mnt] {
			seen[mnt] = true
			out = append(out, mnt)
		}
	}
	add("/")
	// 真实块设备挂载（闪存分区、eMMC 数据分区等）；/mnt/* 外置存储稍后追加。
	blocks := []string{}
	for mnt, me := range mounts {
		if mnt == "/" || seen[mnt] {
			continue
		}
		if !strings.HasPrefix(me.Device, "/dev/") {
			continue
		}
		if pseudoFSTypes[strings.ToLower(me.FSType)] {
			continue
		}
		if strings.HasPrefix(mnt, "/mnt/") {
			continue
		}
		blocks = append(blocks, mnt)
	}
	sort.Strings(blocks)
	for _, mnt := range blocks {
		add(mnt)
	}
	// 固定候选（/tmp 等内存挂载）。
	for _, mnt := range diskCandidates {
		if mnt == "/" {
			continue
		}
		if _, ok := mounts[mnt]; ok {
			add(mnt)
		}
	}
	// /mnt 下一层的外置存储挂载（如 /mnt/usb1_1）。
	extra := []string{}
	for mnt, me := range mounts {
		if seen[mnt] || !strings.HasPrefix(mnt, "/mnt/") {
			continue
		}
		if rest := strings.TrimPrefix(mnt, "/mnt/"); rest == "" || strings.Contains(rest, "/") {
			continue
		}
		if pseudoFSTypes[strings.ToLower(me.FSType)] {
			continue
		}
		extra = append(extra, mnt)
	}
	sort.Strings(extra)
	for _, mnt := range extra {
		add(mnt)
	}
	return out
}

// parseProcStat 解析 /proc/<pid>/stat（含含空格或括号的 comm）。
// 返回进程名、utime+stime（jiffies）、starttime（jiffies）、RSS 页数。
func parseProcStat(text string) (comm string, ticks, start uint64, rssPages int64, ok bool) {
	lp := strings.IndexByte(text, '(')
	rp := strings.LastIndexByte(text, ')')
	if lp < 0 || rp <= lp {
		return "", 0, 0, 0, false
	}
	comm = text[lp+1 : rp]
	rest := strings.Fields(text[rp+1:])
	// rest[0]=state [1]=ppid [2]=pgrp [3]=session ... [11]=utime [12]=stime ... [19]=starttime [21]=rss
	if len(rest) < 22 {
		return "", 0, 0, 0, false
	}
	ut, err1 := strconv.ParseUint(rest[11], 10, 64)
	st, err2 := strconv.ParseUint(rest[12], 10, 64)
	start, err3 := strconv.ParseUint(rest[19], 10, 64)
	rss, err4 := strconv.ParseInt(rest[21], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return "", 0, 0, 0, false
	}
	return comm, ut + st, start, rss, true
}

// parseTempRaw 把温度传感器的原始读数换算成摄氏度。
// 常见为毫摄氏度（如 52300 → 52.3），已为摄氏度的读数（如 52）原样保留。
func parseTempRaw(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	if math.Abs(v) >= 1000 {
		v /= 1000
	}
	if v < -50 || v > 200 { // 明显异常读数直接丢弃
		return 0, false
	}
	return round1(v), true
}

// parseProcTempSensor 从中兴原厂 /proc/tempsensor 文本中解析 SoC 温度。
// 真机样例（ZX279133）："power:on ... temper value: 59\ntemper dout: 470 (0x1d6) ..."，
// 仅接受 "temper value" / "temperature" / "temp" 键，避免把 "temper dout" 误当温度。
func parseProcTempSensor(text string) (float64, bool) {
	for _, line := range strings.Split(text, "\n") {
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		if key != "temper value" && key != "temperature" && key != "temp" {
			continue
		}
		val := strings.TrimSpace(line[idx+1:])
		if f := strings.Fields(val); len(f) > 0 {
			val = strings.TrimRight(f[0], "°Cc")
		}
		if v, ok := parseTempRaw(val); ok {
			return v, true
		}
	}
	return 0, false
}

// sortSensors 按温度从高到低排序（同温按名称），保证输出稳定。
func sortSensors(list []TempSensor) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].TempC != list[j].TempC {
			return list[i].TempC > list[j].TempC
		}
		return list[i].Name < list[j].Name
	})
}

// sortIfaces 按接口名排序。
func sortIfaces(list []IfaceStat) {
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
}

// parseOSRelease 从 /etc/os-release 提取 PRETTY_NAME（去除引号）。
func parseOSRelease(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "PRETTY_NAME=") {
			continue
		}
		v := strings.TrimSpace(strings.TrimPrefix(line, "PRETTY_NAME="))
		v = strings.Trim(v, `"'`)
		if v != "" {
			return v
		}
	}
	return ""
}

// parseCPUModel 从 /proc/cpuinfo 提取处理器型号（ARM 常见 Hardware/Processor，x86 为 model name）与逻辑核数。
func parseCPUModel(text string) (model string, cores int) {
	for _, line := range strings.Split(text, "\n") {
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if key == "processor" && val != "" {
			cores++
		}
		if model == "" && val != "" {
			switch key {
			case "model name", "Hardware", "Processor", "cpu model", "Model":
				model = val
			}
		}
	}
	return model, cores
}
