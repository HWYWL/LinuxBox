package dashboard

import (
	"context"
	"os"
	"sort"
	"sync"
	"time"
)

const (
	// topProcLimit 是 Top 进程列表的最大条数。
	topProcLimit = 10
	// userHZ 是 Linux /proc/<pid>/stat 中 utime/stime 的时钟滴答频率（USER_HZ，常见平台固定为 100）。
	userHZ = 100.0
)

// rawProc 是一次 /proc 扫描得到的原始进程信息。
type rawProc struct {
	pid   int
	name  string
	ticks uint64 // utime + stime（jiffies）
	start uint64 // starttime（jiffies），用于识别 PID 复用
	rss   int64  // RSS 页数
}

// rawSample 是一次原始读取结果，尚未计算速率/百分比。
type rawSample struct {
	cpuTotal     uint64
	cpuIdle      uint64
	hasCPU       bool
	mem          map[string]uint64
	load1        float64
	load5        float64
	load15       float64
	uptimeS      uint64
	procs        []rawProc
	processCount int
	disks        []DiskStat
	net          map[string]netCounters
	temps        []TempSensor
}

type procKey struct {
	start uint64
	ticks uint64
}

// Collector 周期采样 /proc 与 /sys，维护最新快照与趋势历史。
type Collector struct {
	mu        sync.Mutex
	cfg       Config
	now       func() time.Time
	info      StaticInfo
	supported bool
	started   time.Time

	prev      rawSample
	prevAt    time.Time
	prevProcs map[int]procKey

	snap       *Snapshot
	lastSample time.Time
	first      chan struct{}
	firstOnce  sync.Once

	history  []HistoryPoint
	lastHist time.Time
}

// NewCollector 构造采集器并记录一份基线（不产生快照），使第一次采样就能算出 CPU/网络速率。
func NewCollector(cfg Config) *Collector {
	c := &Collector{
		cfg:       cfg,
		now:       time.Now,
		info:      staticInfo(),
		supported: metricsSupported(),
		started:   time.Now(),
		first:     make(chan struct{}),
		history:   []HistoryPoint{},
	}
	prime := readRaw()
	c.prev = prime
	c.prevAt = c.now()
	c.prevProcs = procKeyMap(prime.procs)
	return c
}

func procKeyMap(procs []rawProc) map[int]procKey {
	m := make(map[int]procKey, len(procs))
	for _, p := range procs {
		m[p.pid] = procKey{start: p.start, ticks: p.ticks}
	}
	return m
}

// Info 返回静态系统信息。
func (c *Collector) Info() StaticInfo { return c.info }

// Supported 表示当前平台是否支持真实指标采集（仅 Linux）。
func (c *Collector) Supported() bool { return c.supported }

// Uptime 返回插件进程运行时长（秒）。
func (c *Collector) Uptime() int64 { return int64(c.now().Sub(c.started).Seconds()) }

// Run 启动周期采样：先等待 250ms 让第一份快照有真实区间，再按配置间隔采样。
func (c *Collector) Run(ctx context.Context) {
	select {
	case <-time.After(250 * time.Millisecond):
	case <-ctx.Done():
		return
	}
	c.Sample()
	ticker := time.NewTicker(time.Duration(c.cfg.RefreshIntervalS) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.Sample()
		}
	}
}

// Sample 立即执行一次采样，返回最新快照（同时按配置间隔追加历史点）。
func (c *Collector) Sample() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sampleLocked()
}

func (c *Collector) sampleLocked() Snapshot {
	now := c.now()
	raw := readRaw()
	dt := 0.0
	if !c.prevAt.IsZero() {
		dt = now.Sub(c.prevAt).Seconds()
	}
	snap := Snapshot{Time: now.UnixMilli(), UptimeS: raw.uptimeS}

	// CPU 使用率
	snap.CPU.Cores = c.info.Cores
	snap.CPU.Load1 = raw.load1
	snap.CPU.Load5 = raw.load5
	snap.CPU.Load15 = raw.load15
	if raw.hasCPU && c.prev.hasCPU && dt > 0 {
		snap.CPU.UsagePct = cpuUsagePct(c.prev.cpuTotal, c.prev.cpuIdle, raw.cpuTotal, raw.cpuIdle)
	}

	// 内存
	snap.Mem = buildMemStat(raw.mem)

	// 磁盘
	disks := make([]DiskStat, len(raw.disks))
	copy(disks, raw.disks)
	snap.Disks = disks

	// 网络：先汇总 lo 之外的字节，再计算与上次采样的差值速率
	totalRx, totalTx := uint64(0), uint64(0)
	names := make([]string, 0, len(raw.net))
	for name := range raw.net {
		if name == "lo" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	ifaces := make([]IfaceStat, 0, len(names))
	for _, name := range names {
		cur := raw.net[name]
		prev := c.prev.net[name]
		isf := IfaceStat{Name: name, RxBytes: cur.rx, TxBytes: cur.tx}
		if dt > 0 && cur.rx >= prev.rx && cur.tx >= prev.tx {
			isf.RxBps = round1(float64(cur.rx-prev.rx) / dt)
			isf.TxBps = round1(float64(cur.tx-prev.tx) / dt)
		}
		totalRx += cur.rx
		totalTx += cur.tx
		ifaces = append(ifaces, isf)
	}
	snap.Net = NetStat{RxBytes: totalRx, TxBytes: totalTx, Ifaces: ifaces}
	if dt > 0 && totalRx >= c.netTotal(c.prev.net, "rx") && totalTx >= c.netTotal(c.prev.net, "tx") {
		snap.Net.RxBps = round1(float64(totalRx-c.netTotal(c.prev.net, "rx")) / dt)
		snap.Net.TxBps = round1(float64(totalTx-c.netTotal(c.prev.net, "tx")) / dt)
	}

	// 温度：按温度降序，最高者作为主读数
	sensors := make([]TempSensor, len(raw.temps))
	copy(sensors, raw.temps)
	sortSensors(sensors)
	snap.Temp.Sensors = sensors
	if len(sensors) > 0 {
		snap.Temp.MaxC = sensors[0].TempC
		snap.Temp.Sensor = sensors[0].Name
	}

	// 进程：计算区间 CPU%（相对单核）并按 CPU、内存排序取 Top
	nextProcs := make(map[int]procKey, len(raw.procs))
	items := make([]ProcItem, 0, len(raw.procs))
	pageSize := uint64(os.Getpagesize())
	for _, p := range raw.procs {
		nextProcs[p.pid] = procKey{start: p.start, ticks: p.ticks}
		item := ProcItem{PID: p.pid, Name: p.name}
		if p.rss > 0 {
			item.RSSBytes = uint64(p.rss) * pageSize
		}
		if prev, ok := c.prevProcs[p.pid]; ok && prev.start == p.start && p.ticks >= prev.ticks && dt > 0 {
			item.CPUPct = round1(float64(p.ticks-prev.ticks) / (dt * userHZ) * 100)
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CPUPct != items[j].CPUPct {
			return items[i].CPUPct > items[j].CPUPct
		}
		if items[i].RSSBytes != items[j].RSSBytes {
			return items[i].RSSBytes > items[j].RSSBytes
		}
		return items[i].PID < items[j].PID
	})
	if len(items) > topProcLimit {
		items = items[:topProcLimit]
	}
	snap.TopProcs = items
	snap.ProcessCount = raw.processCount

	// 历史点：最多每采样间隔记录一个，避免手动刷新把历史挤密
	if c.lastHist.IsZero() || now.Sub(c.lastHist) >= time.Duration(float64(c.cfg.RefreshIntervalS)*0.8*float64(time.Second)) {
		c.appendHistoryLocked(HistoryPoint{
			T:    now.UnixMilli(),
			CPU:  snap.CPU.UsagePct,
			Mem:  snap.Mem.UsedPct,
			Temp: snap.Temp.MaxC,
			Rx:   snap.Net.RxBps,
			Tx:   snap.Net.TxBps,
		})
		c.lastHist = now
	}

	c.prev = raw
	c.prevAt = now
	c.prevProcs = nextProcs
	c.lastSample = now
	snapCopy := snap
	c.snap = &snapCopy
	c.firstOnce.Do(func() { close(c.first) })
	return snap
}

func (c *Collector) netTotal(m map[string]netCounters, dir string) uint64 {
	var sum uint64
	for name, v := range m {
		if name == "lo" {
			continue
		}
		if dir == "rx" {
			sum += v.rx
		} else {
			sum += v.tx
		}
	}
	return sum
}

func (c *Collector) appendHistoryLocked(pt HistoryPoint) {
	maxPts := c.cfg.HistoryPoints
	if maxPts < 1 {
		maxPts = 1
	}
	c.history = append(c.history, pt)
	if len(c.history) > maxPts {
		// 丢弃最旧的点，保留最近的 maxPts 个
		copy(c.history, c.history[len(c.history)-maxPts:])
		c.history = c.history[:maxPts]
	}
}

// Overview 返回最新快照与最近 points 个历史点；首次请求若尚无快照会等待后台首采（最多 600ms）再兜底采样。
func (c *Collector) Overview(points int) (Snapshot, []HistoryPoint) {
	c.mu.Lock()
	if c.snap == nil {
		c.mu.Unlock()
		select {
		case <-c.first:
		case <-time.After(600 * time.Millisecond):
			c.Sample()
		}
		c.mu.Lock()
	}
	if c.snap == nil {
		c.sampleLocked()
	}
	// 后台采样之外，客户端请求到来时快照过期则补采一次（保证刷新按钮即时生效）
	if c.now().Sub(c.lastSample) >= time.Duration(c.cfg.RefreshIntervalS)*time.Second {
		c.sampleLocked()
	}
	snap := *c.snap
	hist := make([]HistoryPoint, len(c.history))
	copy(hist, c.history)
	maxPts := c.cfg.HistoryPoints
	c.mu.Unlock()

	if points <= 0 || points > maxPts {
		points = maxPts
	}
	if len(hist) > points {
		hist = hist[len(hist)-points:]
	}
	if hist == nil {
		hist = []HistoryPoint{}
	}
	if snap.Disks == nil {
		snap.Disks = []DiskStat{}
	}
	if snap.Temp.Sensors == nil {
		snap.Temp.Sensors = []TempSensor{}
	}
	if snap.Net.Ifaces == nil {
		snap.Net.Ifaces = []IfaceStat{}
	}
	if snap.TopProcs == nil {
		snap.TopProcs = []ProcItem{}
	}
	return snap, hist
}

// ForceSample 强制立即采样（POST /api/refresh）。
func (c *Collector) ForceSample() (Snapshot, []HistoryPoint) {
	c.Sample()
	return c.Overview(0)
}
