package subsys

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// NetInfo 是子系统的网络模式配置（dhcp / static / gateway）。
type NetInfo struct {
	Mode      string `json:"mode"`
	StaticIP  string `json:"static_ip"`
	StaticGW  string `json:"static_gw"`
	StaticDNS string `json:"static_dns"`
}

// SubView 是子系统面向界面的完整状态视图。
type SubView struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	DataDir        string     `json:"data_dir"`
	Namespace      string     `json:"namespace"`
	Hostname       string     `json:"hostname"`
	HostIf         string     `json:"host_if"`
	GuestIf        string     `json:"guest_if"`
	OS             string     `json:"os"`
	Ver            string     `json:"ver"`
	Family         string     `json:"family"`
	PkgFamily      string     `json:"pkg_family"`
	OSName         string     `json:"os_name"`
	ImageFile      string     `json:"image_file,omitempty"`
	Installed      bool       `json:"installed"`
	Running        bool       `json:"running"`
	IP             string     `json:"ip"`
	Prefix         int        `json:"prefix"`
	Gateway        string     `json:"gateway"`
	DNS            string     `json:"dns"`
	MAC            string     `json:"mac"`
	SSHD           bool       `json:"sshd"`
	UptimeS        int64      `json:"uptime_s"`
	RootfsKB       int64      `json:"rootfs_kb"`
	CustomPassword bool       `json:"custom_password"`
	Current        bool       `json:"current"`
	Enabled        bool       `json:"enabled"`
	DiskDev        string     `json:"disk_dev,omitempty"`
	DiskMnt        string     `json:"disk_mnt,omitempty"`
	DiskManaged    bool       `json:"disk_managed,omitempty"`
	Network        NetInfo    `json:"network"`
	Limits         LimitsInfo `json:"limits"`
	AutostartCount int        `json:"autostart_count"`
	AutostartState string     `json:"autostart_state"`
}

// hostInfo 是宿主（OpenWrt / ImmortalWrt）的运行信息。
type hostInfo struct {
	Name       string  `json:"name"`
	PkgMgr     string  `json:"pkgmgr"`
	Kernel     string  `json:"kernel"`
	MemTotalKB int64   `json:"mem_total_kb"`
	MemAvailKB int64   `json:"mem_avail_kb"`
	Cores      int     `json:"cores"`
	Load1      float64 `json:"load1"`
	UptimeS    int64   `json:"uptime_s"`
	Hostname   string  `json:"hostname"`
}

// capsInfo 是宿主机能力探测结果（界面据此提示缺少的依赖）。
type capsInfo struct {
	Root          bool     `json:"root"`
	IPFull        bool     `json:"ip_full"`
	Veth          bool     `json:"veth"`
	Cgroup2       bool     `json:"cgroup2"`
	Udhcpc        bool     `json:"udhcpc"`
	XZ            bool     `json:"xz"`
	Tar           bool     `json:"tar"`
	Gzip          bool     `json:"gzip"`
	CGControllers []string `json:"cg_controllers,omitempty"`
}

// statusResponse 是 GET /api/status 的响应体。
type statusResponse struct {
	Ok            bool        `json:"ok"`
	Version       string      `json:"version"`
	PluginVersion string      `json:"plugin_version"`
	Arch          string      `json:"arch"`
	ArchRaw       string      `json:"arch_raw"`
	ArchLabel     string      `json:"arch_label"`
	Now           int64       `json:"now"`
	Host          hostInfo    `json:"host"`
	Capabilities  capsInfo    `json:"capabilities"`
	LanIf         string      `json:"lan_if"`
	DataRoot      string      `json:"data_root"`
	Mirror        string      `json:"mirror"`
	StateDir      string      `json:"state_dir"`
	Current       string      `json:"current"`
	Running       bool        `json:"running"`
	Job           *JobState   `json:"job"`
	HostFix       hostFixInfo `json:"hostfix"`
	Subsystems    []SubView   `json:"subsystems"`
}

type sizeEntry struct {
	path string
	at   time.Time
	kb   int64
}

// Engine 是子系统模块的核心：注册表、运行控制、安装任务、cgroup、自启与备份。
type Engine struct {
	cfg     Config
	store   *Store
	arch    string // aarch64 / x86_64
	cat     *ArchCatalog
	catErr  error
	client  *http.Client
	started time.Time

	regMu sync.Mutex
	reg   *Registry

	// opMu 串行化子系统的启动/停止/重启/网络切换/重装等重型操作。
	opMu sync.Mutex

	jobMu sync.Mutex
	job   *Job

	capsMu sync.Mutex
	caps   capsInfo
	capsAt time.Time

	hfMu    sync.Mutex
	hfState hostFixState

	sizeMu    sync.Mutex
	sizeCache map[string]sizeEntry

	autoMu  sync.Mutex
	autoRun map[string]bool

	keepMu   sync.Mutex
	keepStop map[string]map[string]chan struct{}
}

func archName(goarch string) string {
	switch goarch {
	case "arm64":
		return "aarch64"
	case "amd64":
		return "x86_64"
	case "arm":
		return "armv7"
	case "386":
		return "i386"
	}
	return goarch
}

func newHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   20 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 45 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{Transport: tr}
}

func newEngine(cfg Config) *Engine {
	e := &Engine{
		cfg:       cfg,
		arch:      archName(runtime.GOARCH),
		client:    newHTTPClient(),
		started:   time.Now(),
		sizeCache: map[string]sizeEntry{},
		autoRun:   map[string]bool{},
		keepStop:  map[string]map[string]chan struct{}{},
	}
	e.store = newStore(cfg.StateDir)
	if err := os.MkdirAll(cfg.StateDir, 0o755); err != nil {
		log.Printf("创建状态目录 %s 失败: %v", cfg.StateDir, err)
	}
	if ac, err := catalogFor(runtime.GOARCH); err != nil {
		e.catErr = err
		log.Printf("镜像目录不可用: %v", err)
	} else {
		e.cat = ac
	}
	reg, err := e.store.load()
	if err != nil {
		log.Printf("读取子系统配置失败（按空配置启动）: %v", err)
		reg = &Registry{}
	}
	hadDefault := findSub(reg, defaultSubID) != nil
	e.reg = reg
	ensureDefault(e.reg, cfg)
	if !hadDefault || len(e.reg.Subsystems) == 1 {
		if err := e.store.save(e.reg); err != nil {
			log.Printf("写入 %s 失败: %v", e.store.registryPath(), err)
		}
	}
	e.loadJob()
	return e
}

// ---------- 注册表访问 ----------

func (e *Engine) subsSnapshot() []*Sub {
	e.regMu.Lock()
	defer e.regMu.Unlock()
	out := make([]*Sub, 0, len(e.reg.Subsystems))
	for _, s := range e.reg.Subsystems {
		out = append(out, cloneSub(s))
	}
	return out
}

func (e *Engine) getSub(id string) (*Sub, error) {
	if id == "" {
		id = defaultSubID
	}
	e.regMu.Lock()
	defer e.regMu.Unlock()
	s := findSub(e.reg, id)
	if s == nil {
		return nil, fmt.Errorf("%w: 找不到子系统 %s", errNotFound, id)
	}
	return cloneSub(s), nil
}

// mutateSub 在锁内修改并持久化某子系统。
func (e *Engine) mutateSub(id string, fn func(s *Sub) error) (*Sub, error) {
	if id == "" {
		id = defaultSubID
	}
	e.regMu.Lock()
	defer e.regMu.Unlock()
	s := findSub(e.reg, id)
	if s == nil {
		return nil, fmt.Errorf("%w: 找不到子系统 %s", errNotFound, id)
	}
	if err := fn(s); err != nil {
		return nil, err
	}
	if err := e.store.saveLocked(e.reg); err != nil {
		return nil, err
	}
	return cloneSub(s), nil
}

func (e *Engine) saveRegistry() error {
	e.regMu.Lock()
	defer e.regMu.Unlock()
	return e.store.saveLocked(e.reg)
}

// persistSub 把快照 s 的变更合并回注册表并持久化。
func (e *Engine) persistSub(s *Sub) error {
	e.regMu.Lock()
	defer e.regMu.Unlock()
	cur := findSub(e.reg, s.ID)
	if cur == nil {
		return fmt.Errorf("%w: 找不到子系统 %s", errNotFound, s.ID)
	}
	*cur = *cloneSub(s)
	return e.store.saveLocked(e.reg)
}

// ---------- 基础工具 ----------

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func hasCmd(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// netnsSet 返回当前已存在的网络命名空间集合。
func netnsSet() map[string]bool {
	m := map[string]bool{}
	out, err := runCmd(context.Background(), 5*time.Second, "ip", "netns", "list")
	if err != nil {
		return m
	}
	for _, ln := range strings.Split(out, "\n") {
		if f := strings.Fields(ln); len(f) > 0 {
			m[f[0]] = true
		}
	}
	return m
}

// ---------- 能力探测与宿主信息 ----------

func (e *Engine) capabilities() capsInfo {
	e.capsMu.Lock()
	defer e.capsMu.Unlock()
	if !e.capsAt.IsZero() && time.Since(e.capsAt) < 30*time.Second {
		return e.caps
	}
	c := capsInfo{
		Root:    os.Geteuid() == 0,
		IPFull:  ipFullOK(),
		Cgroup2: cgroup2OK(),
		Udhcpc:  hasCmd("udhcpc"),
		XZ:      hasCmd("xz"),
		Tar:     hasCmd("tar"),
		Gzip:    hasCmd("gzip"),
	}
	if c.Root {
		c.Veth = vethOK()
	}
	if root := cgroup2Root(); root != "" {
		if b, err := os.ReadFile(filepath.Join(root, "cgroup.controllers")); err == nil {
			c.CGControllers = strings.Fields(string(b))
		}
	}
	e.caps = c
	e.capsAt = time.Now()
	return c
}

func hostReleaseName() string {
	if raw, err := os.ReadFile("/etc/openwrt_release"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			ln = strings.TrimSpace(ln)
			if strings.HasPrefix(ln, "DISTRIB_DESCRIPTION=") {
				v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(ln, "DISTRIB_DESCRIPTION=")), `"'`)
				if v != "" {
					return v
				}
			}
		}
	}
	if raw, err := os.ReadFile("/etc/os-release"); err == nil {
		pretty, _, _ := parseOSReleaseText(string(raw))
		if pretty != "" {
			return pretty
		}
	}
	return runtime.GOOS
}

func hostPkgMgr() string {
	if fileExists("/etc/apk/arch") && hasCmd("apk") {
		return "apk"
	}
	if hasCmd("opkg") {
		return "opkg"
	}
	if hasCmd("apk") {
		return "apk"
	}
	return ""
}

func readHostInfo() hostInfo {
	h := hostInfo{Name: hostReleaseName(), PkgMgr: hostPkgMgr(), Cores: runtime.NumCPU()}
	h.Kernel = readTrim("/proc/sys/kernel/osrelease")
	if hn, err := os.Hostname(); err == nil {
		h.Hostname = hn
	}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, ln := range strings.Split(string(raw), "\n") {
			f := strings.Fields(ln)
			if len(f) < 2 {
				continue
			}
			n, _ := strconv.ParseInt(f[1], 10, 64)
			switch f[0] {
			case "MemTotal:":
				h.MemTotalKB = n
			case "MemAvailable:":
				h.MemAvailKB = n
			}
		}
	}
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		if f := strings.Fields(string(raw)); len(f) > 0 {
			h.Load1, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		if f := strings.Fields(string(raw)); len(f) > 0 {
			if v, err := strconv.ParseFloat(f[0], 64); err == nil {
				h.UptimeS = int64(v)
			}
		}
	}
	return h
}

// ---------- 镜像目录 / 磁盘 ----------

func (e *Engine) catalogJSON() (map[string]any, error) {
	if e.catErr != nil {
		return nil, e.catErr
	}
	if e.cat == nil {
		return nil, errors.New("镜像目录不可用")
	}
	return map[string]any{
		"ok":               true,
		"arch":             e.cat.Arch,
		"arch_label":       e.cat.ArchLabel,
		"arch_raw":         e.cat.Raw,
		"ubuntu_supported": true,
		"default":          map[string]string{"os": e.cat.DefaultOS, "ver": e.cat.DefaultVer},
		"systems":          e.cat.Systems,
		"mirror":           e.cfg.Mirror,
		"version":          buildVersion,
	}, nil
}

func (e *Engine) disksData() map[string]any {
	curData := defaultDataDir(e.cfg, defaultSubID)
	for _, s := range e.subsSnapshot() {
		if s.ID == defaultSubID {
			curData = s.DataDir
		}
	}
	disks := scanDisks(curData)
	if disks == nil {
		disks = []Disk{}
	}
	def := ""
	if e.cfg.DataRoot == "" {
		if d := bestDisk(disks, ""); d != nil {
			def = d.ID
		}
	}
	return map[string]any{
		"ok":        true,
		"data_dir":  curData,
		"data_root": e.cfg.DataRoot,
		"default":   def,
		"disks":     disks,
	}
}

// ---------- 已安装系统识别 ----------

type installedInfo struct {
	Installed bool   `json:"installed"`
	OS        string `json:"os"`
	Ver       string `json:"ver"`
	Family    string `json:"family"` // 包管理器类型：apt/alpine/dnf/zypper/pacman/xbps/portage
	Pretty    string `json:"pretty"`
	ImageFile string `json:"image_file,omitempty"`
}

func parseOSReleaseText(raw string) (pretty, id, ver string) {
	for _, ln := range strings.Split(raw, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		i := strings.IndexByte(ln, '=')
		if i <= 0 {
			continue
		}
		k, v := strings.TrimSpace(ln[:i]), strings.Trim(strings.TrimSpace(ln[i+1:]), `"'`)
		switch k {
		case "PRETTY_NAME":
			pretty = strings.TrimSuffix(v, " (Container Image)")
		case "ID":
			id = strings.ToLower(v)
		case "VERSION_ID":
			ver = v
		}
	}
	return
}

func detectFamilyByBins(rootfs, fallback string) string {
	has := func(rel string) bool { return isExecutable(filepath.Join(rootfs, rel)) }
	switch {
	case fileExists(filepath.Join(rootfs, "etc/alpine-release")):
		return "alpine"
	case has("usr/bin/dnf") || has("usr/bin/dnf5") || has("usr/bin/microdnf"):
		return "dnf"
	case has("usr/bin/apt-get") || has("usr/sbin/apt-get"):
		return "apt"
	case has("usr/bin/zypper"):
		return "zypper"
	case has("usr/bin/pacman"):
		return "pacman"
	case has("usr/bin/xbps-install") || has("usr/bin/xbps-dplane"):
		return "xbps"
	case has("usr/bin/emerge"):
		return "portage"
	}
	return fallback
}

// detectInstalled 按 rootfs 识别已安装系统（优先 .linuxbox-image，其次 /etc/os-release）。
func detectInstalled(rootfs, regFamily string) installedInfo {
	if !isExecutable(filepath.Join(rootfs, "bin", "sh")) {
		return installedInfo{}
	}
	out := installedInfo{Installed: true}
	pretty, id, ver := "", "", ""
	if raw, err := os.ReadFile(filepath.Join(rootfs, "etc/os-release")); err == nil {
		pretty, id, ver = parseOSReleaseText(string(raw))
	}
	meta := readKVFile(filepath.Join(rootfs, ".linuxbox-image"))
	if meta["os"] != "" {
		out.OS = meta["os"]
	} else {
		out.OS = id
	}
	if meta["ver"] != "" {
		out.Ver = meta["ver"]
	} else {
		out.Ver = ver
	}
	out.ImageFile = meta["file"]
	out.Pretty = pretty
	if out.Pretty == "" {
		out.Pretty = strings.TrimSpace(out.OS + " " + out.Ver)
	}
	fam := meta["family"]
	if fam == "" {
		fam = regFamily
	}
	if fam != "" {
		fam = familyPackageManager(fam)
	}
	out.Family = detectFamilyByBins(rootfs, fam)
	if out.Family == "" {
		out.Family = "apt"
	}
	return out
}

// ---------- 状态视图 ----------

func (e *Engine) cachedRootfsKB(id, rootfs string) int64 {
	e.sizeMu.Lock()
	if en, ok := e.sizeCache[id]; ok && en.path == rootfs && time.Since(en.at) < 30*time.Second {
		e.sizeMu.Unlock()
		return en.kb
	}
	e.sizeMu.Unlock()
	kb := dirSizeKB(rootfs)
	e.sizeMu.Lock()
	e.sizeCache[id] = sizeEntry{path: rootfs, at: time.Now(), kb: kb}
	e.sizeMu.Unlock()
	return kb
}

func (e *Engine) dropSizeCache(id string) {
	e.sizeMu.Lock()
	delete(e.sizeCache, id)
	e.sizeMu.Unlock()
}

func (e *Engine) subView(s *Sub, netns map[string]bool, now int64, currentID string) SubView {
	rootfs := filepath.Join(s.DataDir, "rootfs")
	inst := detectInstalled(rootfs, s.Family)
	v := SubView{
		ID: s.ID, Name: s.Name, DataDir: s.DataDir, Namespace: s.Namespace, Hostname: s.Hostname,
		HostIf: hostIfOf(s), GuestIf: guestIfOf(s), Current: s.ID == currentID, Enabled: s.Enabled,
		DiskDev: s.DiskDev, DiskMnt: s.DiskMnt, DiskManaged: s.DiskManaged,
		Installed: inst.Installed, OSName: inst.Pretty, PkgFamily: inst.Family, ImageFile: inst.ImageFile,
		CustomPassword: s.CustomPassword, AutostartCount: len(s.Autostart),
	}
	if inst.OS != "" {
		v.OS = inst.OS
	} else {
		v.OS = s.OS
	}
	if inst.Ver != "" {
		v.Ver = inst.Ver
	} else {
		v.Ver = s.Ver
	}
	v.Family = s.Family
	if v.Family == "" {
		v.Family = inst.Family
	}
	v.Network = NetInfo{Mode: "dhcp", StaticIP: s.StaticIP, StaticGW: s.StaticGW, StaticDNS: s.StaticDNS}
	if s.StaticIP != "" {
		v.Network.Mode = "static"
	} else if s.GatewayOnly {
		v.Network.Mode = "gateway"
	}
	v.Limits = limitsInfo(s)
	v.MAC = s.MAC
	if !inst.Installed {
		return v
	}
	v.AutostartState = readKVFile(filepath.Join(e.store.subRunDir(s.ID), "autostart.state"))["RESULT"]
	if netns[s.Namespace] && linkExists(hostIfOf(s)) {
		if ip := e.store.leaseGet(s.ID, "IP"); ip != "" {
			v.Running = true
			v.IP = ip
			v.Prefix = atoiDefault(e.store.leaseGet(s.ID, "PREFIX"), 24)
			v.Gateway = e.store.leaseGet(s.ID, "ROUTER")
			v.DNS = e.store.leaseGet(s.ID, "DNS")
			if mm := e.store.leaseGet(s.ID, "MAC"); mm != "" {
				v.MAC = mm
			}
			if st := atoiDefault(e.store.stateGet(s.ID, "STARTED_AT"), 0); st > 0 && now > int64(st) {
				v.UptimeS = now - int64(st)
			}
			v.SSHD = sshdRunning(s)
		}
	}
	v.RootfsKB = e.cachedRootfsKB(s.ID, rootfs)
	return v
}

func (e *Engine) statusData() statusResponse {
	snaps := e.subsSnapshot()
	nsSet := netnsSet()
	now := time.Now().Unix()
	current := defaultSubID
	if findSubIn(snaps, defaultSubID) == nil && len(snaps) > 0 {
		current = snaps[0].ID
	}
	resp := statusResponse{
		Ok: true, Version: buildVersion, PluginVersion: e.cfg.PluginVer,
		Arch: e.arch, ArchRaw: e.arch, ArchLabel: e.arch,
		Now: now, Host: readHostInfo(), Capabilities: e.capabilities(),
		LanIf: e.cfg.LanIf, DataRoot: e.cfg.DataRoot, Mirror: e.cfg.Mirror, StateDir: e.cfg.StateDir,
		Current: current,
		HostFix: e.hostFixInfo(),
	}
	if e.cat != nil {
		// 与原版 status 一致：arch 为 uname -m（aarch64 / x86_64），arch_label 为展示名。
		resp.ArchRaw = e.cat.Raw
		resp.ArchLabel = e.cat.ArchLabel
	}
	resp.Job = e.currentJobState()
	resp.Running = resp.Job != nil && resp.Job.Running
	for _, s := range snaps {
		resp.Subsystems = append(resp.Subsystems, e.subView(s, nsSet, now, current))
	}
	if resp.Subsystems == nil {
		resp.Subsystems = []SubView{}
	}
	return resp
}

func findSubIn(list []*Sub, id string) *Sub {
	for _, s := range list {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func (e *Engine) listData() map[string]any {
	snaps := e.subsSnapshot()
	nsSet := netnsSet()
	items := make([]map[string]any, 0, len(snaps))
	for _, s := range snaps {
		runIP := ""
		if nsSet[s.Namespace] && linkExists(hostIfOf(s)) {
			runIP = e.store.leaseGet(s.ID, "IP")
		}
		inst := detectInstalled(filepath.Join(s.DataDir, "rootfs"), s.Family)
		osv, ver := s.OS, s.Ver
		if inst.OS != "" {
			osv, ver = inst.OS, inst.Ver
		}
		items = append(items, map[string]any{
			"id": s.ID, "name": s.Name, "data_dir": s.DataDir, "namespace": s.Namespace,
			"hostname": s.Hostname, "os": osv, "ver": ver, "family": s.Family,
			"running": runIP != "", "ip": runIP, "current": s.ID == defaultSubID,
			"installed": inst.Installed,
		})
	}
	return map[string]any{"ok": true, "items": items}
}

func (e *Engine) infoData(id string) (map[string]any, error) {
	s, err := e.getSub(id)
	if err != nil {
		return nil, err
	}
	snaps := e.subsSnapshot()
	nsSet := netnsSet()
	v := e.subView(s, nsSet, time.Now().Unix(), defaultSubID)
	var job *JobState
	if cur := e.currentJobState(); cur != nil {
		job = cur
	}
	asLog := e.AutostartLog(s.ID, 120)
	return map[string]any{
		"ok":        true,
		"sub":       v,
		"network":   v.Network,
		"limits":    v.Limits,
		"autostart": autostartItems(s),
		"autostart_cfg": map[string]int{
			"timeout_s":   autostartTimeout(s),
			"max_restart": s.AutostartMaxRestart,
		},
		"autostart_log":   asLog,
		"job":             job,
		"subsystem_count": len(snaps),
	}, nil
}

func (e *Engine) infoDataQuiet(id string) map[string]any {
	m, err := e.infoData(id)
	if err != nil {
		return map[string]any{"ok": false, "error": "not_found", "message": err.Error()}
	}
	return m
}

// autostartItems 返回子系统自启项（空切片而非 nil，便于 JSON 序列化）。
func autostartItems(s *Sub) []AutostartItem {
	if len(s.Autostart) == 0 {
		return []AutostartItem{}
	}
	out := make([]AutostartItem, len(s.Autostart))
	copy(out, s.Autostart)
	return out
}

// parseHostPort 解析 "host:port" 监听地址中的端口号（测试与日志用）。
func parseHostPort(addr string) (string, string) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, ""
	}
	return host, port
}
