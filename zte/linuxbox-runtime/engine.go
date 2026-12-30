package runtimeenv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	logFileName      = "install.log"
	progressFileName = "progress.json"
	settingsFileName = "settings.json"
	doneMarker       = "__RTENV_DONE__"
	profileSystem    = "/etc/profile.d/runtime-installer.sh"

	// runtimeEnvRegistry 记录当前生效的环境文件路径（每行一个），供终端模块启动时加载。
	runtimeEnvRegistry = "/tmp/linuxbox-runtime.env"
)

var (
	errAlreadyRunning = errors.New("已有安装任务正在运行")
	errNotRunning     = errors.New("没有正在运行的安装任务")
	errStopped        = errors.New("安装任务已停止")
)

// Settings 是界面持久化的选择（对应原版写入 uci runtime_installer 的字段）。
type Settings struct {
	PythonVer  string  `json:"python_ver,omitempty"`
	NodeVer    string  `json:"node_ver,omitempty"`
	JavaVer    string  `json:"java_ver,omitempty"`
	DenoVer    string  `json:"deno_ver,omitempty"`
	BunVer     string  `json:"bun_ver,omitempty"`
	LuajitVer  string  `json:"luajit_ver,omitempty"`
	PhpVer     string  `json:"php_ver,omitempty"`
	BusyboxVer string  `json:"busybox_ver,omitempty"`
	Mirror     *string `json:"mirror,omitempty"`
	Mode       string  `json:"mode,omitempty"`
	LastTarget string  `json:"last_target,omitempty"`
}

func (s *Settings) field(comp string) *string {
	switch comp {
	case "python":
		return &s.PythonVer
	case "nodejs":
		return &s.NodeVer
	case "java":
		return &s.JavaVer
	case "deno":
		return &s.DenoVer
	case "bun":
		return &s.BunVer
	case "luajit":
		return &s.LuajitVer
	case "php":
		return &s.PhpVer
	case "busybox":
		return &s.BusyboxVer
	}
	return nil
}

// selectedKey 返回某组件当前选中的版本键（无持久值或非法时回退默认版本）。
func (s *Settings) selectedKey(comp *Component) string {
	if f := s.field(comp.Name); f != nil && *f != "" {
		if comp.Option(*f) != nil {
			return *f
		}
	}
	return comp.DefaultKey
}

func (s *Settings) setSelected(comp *Component, key string) bool {
	f := s.field(comp.Name)
	if f == nil || comp.Option(key) == nil {
		return false
	}
	*f = key
	return true
}

func (s *Settings) clone() Settings {
	out := *s
	if s.Mirror != nil {
		v := *s.Mirror
		out.Mirror = &v
	}
	return out
}

type jobState struct {
	done      chan struct{}
	started   chan struct{}
	startOnce sync.Once
	cancel    context.CancelFunc
	stopped   atomic.Bool
	target    string
	comps     []string
	mode      string
}

func (j *jobState) markStarted() { j.startOnce.Do(func() { close(j.started) }) }

// Engine 负责运行环境安装任务、设置持久化、检测与状态计算。
type Engine struct {
	cfg      Config
	arch     string // aarch64 / x86_64
	stateDir string
	catalog  *Catalog
	client   *http.Client

	mu       sync.Mutex
	settings Settings
	job      *jobState
}

func archName(goarch string) string {
	switch goarch {
	case "arm64", "aarch64":
		return "aarch64"
	case "amd64", "x86_64":
		return "x86_64"
	}
	return goarch
}

func newHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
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
		cfg:      cfg,
		arch:     archName(runtime.GOARCH),
		stateDir: cfg.StateDir,
		catalog:  newCatalog(),
		client:   newHTTPClient(),
	}
	if e.stateDir == "" {
		e.stateDir = filepath.Join(os.TempDir(), "linuxbox-runtime")
	}
	_ = os.MkdirAll(e.stateDir, 0o755)
	e.loadSettings()
	return e
}

func (e *Engine) loadSettings() {
	path := filepath.Join(e.stateDir, settingsFileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var s Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		log.Printf("忽略无法解析的 %s: %v", path, err)
		return
	}
	e.settings = s
}

func (e *Engine) saveSettingsLocked() error {
	data, err := json.MarshalIndent(e.settings, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(e.stateDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(e.stateDir, settingsFileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (e *Engine) settingsSnapshot() Settings {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.settings.clone()
}

// effectiveMirror 返回当前镜像根地址（界面保存值优先，其次 main.json 配置）。
func (e *Engine) effectiveMirror(s Settings) string {
	if s.Mirror != nil {
		return strings.TrimRight(strings.TrimSpace(*s.Mirror), "/")
	}
	return strings.TrimRight(strings.TrimSpace(e.cfg.Mirror), "/")
}

func (e *Engine) effectiveMode(s Settings) string {
	if s.Mode == "overwrite" {
		return "overwrite"
	}
	return "skip"
}

// ---------- 检测 ----------

type detectResponse struct {
	Ok            bool       `json:"ok"`
	Default       string     `json:"default"`
	Current       string     `json:"current"`
	TargetDefault string     `json:"target_default"`
	Disks         []diskInfo `json:"disks"`
}

func rawStat(path string) (totalB, availB uint64, isDir, writable bool) {
	total, avail, ok := statFS(path)
	if !ok {
		return 0, 0, false, false
	}
	fi, err := os.Stat(path)
	return total, avail, err == nil && fi.IsDir(), isWritable(path)
}

func (e *Engine) detectData() detectResponse {
	// 已有安装的运行时（如升级插件前装的 Python）在 glibc 宿主上先做一次幂等修复，使其可直接执行。
	if !e.running() {
		e.repairMuslTargets()
	}
	s := e.settingsSnapshot()
	mounts := readProcMounts()
	disks := probeDisks()
	disks = applyCustomTarget(disks, e.cfg.TargetDir, mounts, rawStat)
	resp := detectResponse{Ok: true, Disks: disks}
	if resp.Disks == nil {
		resp.Disks = []diskInfo{}
	}
	if len(disks) == 0 {
		return resp
	}
	var def *diskInfo
	if custom := strings.TrimSpace(e.cfg.TargetDir); custom != "" {
		for i := range disks {
			if path.Clean(disks[i].Target) == path.Clean(custom) {
				def = &disks[i]
				break
			}
		}
	}
	if def == nil {
		def = &disks[0]
	}
	cur := def
	if s.LastTarget != "" {
		for i := range disks {
			if path.Clean(disks[i].Target) == path.Clean(s.LastTarget) {
				cur = &disks[i]
				break
			}
		}
	}
	resp.Default = def.Path
	resp.Current = cur.Path
	resp.TargetDefault = cur.Target
	return resp
}

func freeMBAtPath(path string) int64 {
	probe := filepath.Clean(path)
	for {
		if _, avail, ok := statFS(probe); ok {
			return int64(avail / 1024 / 1024)
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return 0
		}
		probe = parent
	}
}

// ---------- 状态 ----------

type compStatus struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	Desc      string `json:"desc"`
	BaseDesc  string `json:"base_desc"`
	Display   string `json:"display"`
	Sel       string `json:"sel,omitempty"`
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
	Latest    string `json:"latest"`
	Match     bool   `json:"match"`
	Size      string `json:"size"`
	SizeMB    int    `json:"size_mb"`
	Dir       string `json:"dir"`
}

type selOpt struct {
	V    string `json:"v"`
	Ver  string `json:"ver"`
	Size int    `json:"size"`
	Vnd  string `json:"vnd,omitempty"`
}

type selInfo struct {
	Def    string   `json:"def"`
	Sel    string   `json:"sel"`
	Prefix string   `json:"prefix"`
	Opts   []selOpt `json:"opts"`
}

type linksInfo struct {
	Enabled         bool   `json:"enabled"`
	Writable        bool   `json:"writable"`
	ProfileWritable bool   `json:"profile_writable"`
	Profile         string `json:"profile"`
	EnvSh           string `json:"env_sh"`
}

type statusResponse struct {
	Ok     bool               `json:"ok"`
	Arch   string             `json:"arch"`
	Base   string             `json:"base"`
	Target string             `json:"target"`
	FreeMB int64              `json:"free_mb"`
	Mirror string             `json:"mirror"`
	Mode   string             `json:"mode"`
	Comps  []compStatus       `json:"comps"`
	Sel    map[string]selInfo `json:"sel"`
	Links  linksInfo          `json:"links"`
}

func readMarker(dir string) (string, bool) {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".rtenv-version"))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(raw)), true
}

// humanKB 把 KB 数值格式化为人类可读（4.5M / 1.2G），与原版 rt_human 一致。
func humanKB(k int64) string {
	if k >= 1048576 {
		return strconv.FormatFloat(float64(k)/1048576, 'f', 1, 64) + "G"
	}
	if k >= 1024 {
		return strconv.FormatFloat(float64(k)/1024, 'f', 1, 64) + "M"
	}
	return strconv.FormatInt(k, 10) + "K"
}

func dirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func (e *Engine) statusData() statusResponse {
	s := e.settingsSnapshot()
	det := e.detectData()
	target := ""
	for _, d := range det.Disks {
		if d.Path == det.Current {
			target = d.Target
			break
		}
	}
	if target == "" {
		target = det.TargetDefault
	}
	base := ""
	if target != "" {
		base = path.Dir(target)
	}
	resp := statusResponse{
		Ok:     true,
		Arch:   e.arch,
		Base:   base,
		Target: target,
		FreeMB: freeMBAtPath(target),
		Mirror: e.effectiveMirror(s),
		Mode:   e.effectiveMode(s),
		Sel:    map[string]selInfo{},
		Links: linksInfo{
			Enabled:         e.cfg.SystemLinks,
			Writable:        isWritable("/usr/bin"),
			ProfileWritable: isWritable("/etc"),
			Profile:         profileSystem,
			EnvSh:           filepath.Join(target, "env.sh"),
		},
	}
	for _, comp := range e.catalog.List() {
		opt := comp.Pick(s.selectedKey(comp))
		if opt == nil {
			continue
		}
		dir := filepath.Join(target, comp.Dir)
		ver, installed := readMarker(dir)
		size := "0"
		if installed {
			kb := dirSizeKB(dir)
			if comp.Name == "rust" {
				if extra := filepath.Join(target, "rustup"); dirExists(extra) {
					kb += dirSizeKB(extra)
				}
			}
			size = humanKB(kb)
		}
		cs := compStatus{
			Name:      comp.Name,
			Title:     comp.Title,
			Desc:      comp.DescFor(opt),
			BaseDesc:  comp.Desc,
			Display:   comp.DisplayFor(opt),
			Installed: installed,
			Version:   ver,
			Latest:    opt.Latest,
			Size:      size,
			SizeMB:    opt.SizeMB,
			Dir:       dir,
		}
		if comp.Sel {
			cs.Sel = comp.Name
		}
		if installed && (opt.Latest == "" || ver == opt.Latest) {
			cs.Match = true
		}
		resp.Comps = append(resp.Comps, cs)
		if comp.Sel {
			si := selInfo{Def: comp.DefaultKey, Sel: opt.Key}
			for i := range comp.Options {
				o := &comp.Options[i]
				si.Opts = append(si.Opts, selOpt{V: o.Key, Ver: o.Ver, Size: o.SizeMB, Vnd: o.Vendor})
			}
			resp.Sel[comp.Name] = si
		}
	}
	return resp
}

// ---------- 任务日志与进度 ----------

type Progress struct {
	Running int    `json:"running"`
	Comp    string `json:"comp"`
	Stage   string `json:"stage"`
	Pct     int    `json:"pct"`
	Bytes   int64  `json:"bytes"`
	Detail  string `json:"detail"`
	Idx     int    `json:"idx"`
	Total   int    `json:"total"`
	Overall int    `json:"overall"`
	Done    string `json:"done"`
	Failed  string `json:"failed"`
	List    string `json:"list"`
}

type logResponse struct {
	Ok       bool      `json:"ok"`
	Running  bool      `json:"running"`
	Done     bool      `json:"done"`
	Size     int64     `json:"size"`
	Text     string    `json:"text"`
	Progress *Progress `json:"progress"`
}

// task 是一次安装任务的运行上下文。
type task struct {
	eng      *Engine
	ctx      context.Context
	target   string
	arch     string
	tmpDir   string
	stateDir string
	mode     string
	force    bool

	versions map[string]string
	mirror   string
	links    bool

	comp     string
	idx      int
	total    int
	expectMB int
	list     []string
	doneList []string
	failed   []string

	logFile *os.File
	logMu   sync.Mutex

	last Progress

	warned map[string]bool

	// 非 musl 宿主（如 glibc 原厂固件）的加载器兼容层：短路径软链与初始化状态。
	muslLink      string
	muslLinkReady bool
}

func sanitizeDetail(s string) string {
	s = strings.ReplaceAll(s, "\"", "")
	s = strings.ReplaceAll(s, "\\", "")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return s
}

func (t *task) writeLogLine(line string) {
	t.logMu.Lock()
	defer t.logMu.Unlock()
	if t.logFile != nil {
		_, _ = t.logFile.WriteString(line)
	}
}

func (t *task) logf(format string, args ...any) {
	t.writeLogLine(time.Now().Format("15:04:05") + " " + fmt.Sprintf(format, args...) + "\n")
}

func (t *task) warnf(format string, args ...any) {
	t.writeLogLine(time.Now().Format("15:04:05") + " [警告] " + fmt.Sprintf(format, args...) + "\n")
}

func (t *task) errf(format string, args ...any) {
	t.writeLogLine(time.Now().Format("15:04:05") + " [错误] " + fmt.Sprintf(format, args...) + "\n")
}

func (t *task) step(format string, args ...any) {
	t.writeLogLine("\n" + time.Now().Format("15:04:05") + " ==== " + fmt.Sprintf(format, args...) + " ====\n")
}

// die 记录错误日志并返回 error（调用方不需要再重复打印）。
func (t *task) die(format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	t.errf("%s", msg)
	return errors.New(msg)
}

func (t *task) warnOnce(key, format string, args ...any) {
	if t.warned == nil {
		t.warned = map[string]bool{}
	}
	if t.warned[key] {
		return
	}
	t.warned[key] = true
	t.warnf(format, args...)
}

func (t *task) progressPath() string { return filepath.Join(t.stateDir, progressFileName) }

func (t *task) writeProgress(p Progress) {
	p.Detail = sanitizeDetail(p.Detail)
	if p.Pct < 0 {
		p.Pct = 0
	}
	if p.Pct > 100 {
		p.Pct = 100
	}
	if p.Bytes < 0 {
		p.Bytes = 0
	}
	data, err := json.Marshal(p)
	if err != nil {
		return
	}
	path := t.progressPath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err == nil {
		_ = os.Rename(tmp, path)
	}
	t.last = p
}

// prog 写入安装进度（running=1），字段含义同原版 progress.json。
func (t *task) prog(stage string, pct int, detail string, nbytes int64) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	overall := 0
	if t.total > 0 {
		v := ((float64(t.idx-1) + float64(pct)/100) / float64(t.total)) * 100
		if v < 0 {
			v = 0
		}
		if v > 100 {
			v = 100
		}
		overall = int(v)
	}
	t.writeProgress(Progress{
		Running: 1,
		Comp:    t.comp,
		Stage:   stage,
		Pct:     pct,
		Bytes:   nbytes,
		Detail:  detail,
		Idx:     t.idx,
		Total:   t.total,
		Overall: overall,
		Done:    strings.Join(t.doneList, ","),
		Failed:  strings.Join(t.failed, ","),
		List:    strings.Join(t.list, " "),
	})
}

// progFinal 写入收尾进度（running=0）。
func (t *task) progFinal(stage string, pct int, detail string, comp string) {
	t.prog(stage, pct, detail, 0)
	p := t.last
	p.Running = 0
	p.Comp = comp
	t.writeProgress(p)
}

func (t *task) writeDoneMarker(rc int) {
	t.writeLogLine(fmt.Sprintf("%s rc=%d\n", doneMarker, rc))
}

// running 返回任务当前是否在运行。
func (e *Engine) running() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.job != nil
}

// StartJob 启动后台安装任务。成功返回给界面的提示文案。
func (e *Engine) StartJob(target string, comps []string, mode string) (string, error) {
	target = strings.TrimSpace(target)
	if err := validTarget(target); err != nil {
		return "", err
	}
	compsNorm, bad := e.catalog.Normalize(comps)
	if bad != "" {
		return "", errors.New("未知组件：" + bad)
	}
	if len(compsNorm) == 0 {
		return "", errors.New("未选择运行时")
	}
	if mode != "overwrite" {
		mode = "skip"
	}
	e.mu.Lock()
	if e.job != nil {
		e.mu.Unlock()
		return "", errAlreadyRunning
	}
	// 安装前先确认目标位置所在存储介质可用空间大于 1G，不足则直接拒绝并提示扩容。
	if availKB, ok := availKBAtPath(target); ok {
		if err := checkMinStorage(target, availKB, true); err != nil {
			e.mu.Unlock()
			return "", err
		}
	}
	// 目标文件系统必须允许执行程序：exfat 等以 noexec / fmask=0111 挂载时，装好的运行时无法运行。
	if ok, reason := execCapableAt(target); !ok {
		e.mu.Unlock()
		return "", execUnsupportedError(target, reason)
	}
	// glibc 宿主（如原厂固件）需要先准备内置 musl 加载器兼容层，否则装好的 musl 程序无法执行。
	if currentHostNeedsMuslCompat(e.arch) {
		if _, err := ensureMuslCompat(target, e.arch); err != nil {
			e.mu.Unlock()
			return "", fmt.Errorf("初始化 musl 加载器兼容层失败：%w", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &jobState{
		done:    make(chan struct{}),
		started: make(chan struct{}),
		cancel:  cancel,
		target:  target,
		comps:   compsNorm,
		mode:    mode,
	}
	e.job = j
	s := e.settings.clone()
	next := s
	next.Mode = mode
	next.LastTarget = target
	versions := map[string]string{}
	for _, comp := range e.catalog.List() {
		if comp.Sel {
			versions[comp.Name] = s.selectedKey(comp)
		}
	}
	old := e.settings
	e.settings = next
	if err := e.saveSettingsLocked(); err != nil {
		e.settings = old
		log.Printf("保存设置失败: %v", err)
	}
	mirror := e.effectiveMirror(next)
	e.mu.Unlock()

	t := &task{
		eng:      e,
		ctx:      ctx,
		target:   filepath.Clean(target),
		arch:     e.arch,
		stateDir: e.stateDir,
		mode:     mode,
		force:    mode == "overwrite",
		versions: versions,
		mirror:   mirror,
		links:    e.cfg.SystemLinks,
		list:     compsNorm,
		total:    len(compsNorm),
		warned:   map[string]bool{},
	}
	go e.runJob(ctx, j, t)

	<-j.started
	if mode == "overwrite" {
		return "安装任务已启动（覆盖重装）", nil
	}
	return "安装任务已启动（跳过已安装）", nil
}

// StopJob 取消当前安装任务并等待其收尾（清理子进程与临时文件）。
func (e *Engine) StopJob() (string, error) {
	e.mu.Lock()
	j := e.job
	if j == nil {
		e.mu.Unlock()
		return "", errNotRunning
	}
	j.stopped.Store(true)
	cancel := j.cancel
	done := j.done
	e.mu.Unlock()
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
	return "已停止安装任务，已完成的组件保留", nil
}

// JobLog 读取日志与进度（供界面 1.5s 轮询）。
func (e *Engine) JobLog() logResponse {
	running := e.running()
	resp := logResponse{Ok: true, Running: running}
	path := filepath.Join(e.stateDir, logFileName)
	var data []byte
	if raw, err := os.ReadFile(path); err == nil {
		resp.Size = int64(len(raw))
		data = raw
	}
	resp.Done = strings.Contains(string(data), doneMarker)
	resp.Text = tailLines(string(data), 120)
	resp.Progress = e.readProgress()
	return resp
}

func (e *Engine) readProgress() *Progress {
	raw, err := os.ReadFile(filepath.Join(e.stateDir, progressFileName))
	if err != nil {
		return nil
	}
	s := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil
	}
	var p Progress
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return nil
	}
	return &p
}

// tailLines 返回最后 n 行，每行以 \n 结尾（与原版 log.sh 的 tail -n 120 输出一致）。
func tailLines(s string, n int) string {
	if s == "" {
		return ""
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(strings.TrimSuffix(line, "\r"))
		b.WriteByte('\n')
	}
	return b.String()
}

// runJob 是安装任务入口：准备日志文件并调用 install 主流程。
func (e *Engine) runJob(ctx context.Context, j *jobState, t *task) {
	defer func() {
		if t.logFile != nil {
			_ = t.logFile.Close()
		}
		e.mu.Lock()
		if e.job == j {
			e.job = nil
		}
		e.mu.Unlock()
		j.markStarted()
		close(j.done)
	}()
	_ = os.MkdirAll(e.stateDir, 0o755)
	logPath := filepath.Join(e.stateDir, logFileName)
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err == nil {
		t.logFile = lf
	} else {
		log.Printf("打开安装日志失败: %v", err)
	}
	_ = os.Remove(filepath.Join(e.stateDir, progressFileName))
	t.prog("prep", 0, "准备安装到 "+t.target, 0)
	j.markStarted()
	t.run()
}

func (t *task) run() {
	t.logf("==============================================")
	t.logf(" 运行环境安装器 一键安装开始")
	t.logf("==============================================")

	if t.ctx.Err() != nil {
		t.finalizeStop()
		return
	}
	// 存储空间小于 1G 时不能安装（如安装位置刚被写满或挂载了更小的分区），提示扩容方式后直接结束。
	if availKB, ok := availKBAtPath(t.target); ok {
		if err := checkMinStorage(t.target, availKB, true); err != nil {
			t.finalizeFatal(err.Error())
			return
		}
	}
	if err := os.MkdirAll(t.target, 0o755); err != nil {
		t.finalizeFatal("无法创建目录：" + t.target + " (" + err.Error() + ")")
		return
	}
	t.tmpDir = filepath.Join(t.target, ".rtdl")
	_ = os.RemoveAll(t.tmpDir)
	if err := os.MkdirAll(t.tmpDir, 0o755); err != nil {
		t.finalizeFatal("无法创建目录：" + t.tmpDir + " (" + err.Error() + ")")
		return
	}

	t.ensureXZ()

	need := 0
	for _, name := range t.list {
		if comp := t.eng.catalog.Get(name); comp != nil {
			if opt := t.pickOption(comp); opt != nil {
				need += opt.SizeMB
			}
		}
	}
	free := freeMBAtPath(t.target)
	t.logf("安装基准目录：%s", t.target)
	t.logf("CPU 架构：%s    可用空间：%d MB    预计需要：%d MB", t.arch, free, need)
	if t.force {
		t.logf("已安装组件处理：覆盖重装（先删除旧目录）")
	} else {
		t.logf("已安装组件处理：跳过（保留现有安装）")
	}
	if free < int64(need) {
		t.finalizeFatal(fmt.Sprintf("空间不足：需要 %d MB，%s 仅剩 %d MB", need, t.target, free))
		return
	}

	for i, name := range t.list {
		if t.ctx.Err() != nil {
			t.finalizeStop()
			return
		}
		comp := t.eng.catalog.Get(name)
		if comp == nil {
			continue
		}
		opt := t.pickOption(comp)
		t.idx = i + 1
		t.comp = name
		t.expectMB = 0
		if opt != nil {
			t.expectMB = opt.SizeMB
		}
		t.prog("prep", 0, fmt.Sprintf("准备安装 %s（%d / %d）", name, t.idx, t.total), 0)
		err := t.installComponent(comp, opt)
		if err != nil {
			if t.ctx.Err() != nil || errors.Is(err, errStopped) {
				t.finalizeStop()
				return
			}
			t.warnf("组件 %s 安装失败，继续其余组件", name)
			t.failed = append(t.failed, name)
			t.prog("fail", 0, name+" 安装失败，继续其余组件", 0)
			continue
		}
		t.doneList = append(t.doneList, name)
		t.prog("prep", 100, fmt.Sprintf("%s 处理结束（%d / %d）", name, t.idx, t.total), 0)
	}
	if t.ctx.Err() != nil {
		t.finalizeStop()
		return
	}

	t.ensureLinks()
	if t.ctx.Err() != nil {
		t.finalizeStop()
		return
	}
	t.finalizeMuslCompat()
	profile := t.syncProfile()

	t.step("全部完成")
	t.logf("安装位置：%s", t.target)
	for _, name := range t.list {
		comp := t.eng.catalog.Get(name)
		if comp == nil {
			continue
		}
		dir := filepath.Join(t.target, comp.Dir)
		if ver, ok := readMarker(dir); ok {
			t.logf("  %s -> %s", name, ver)
		} else {
			t.logf("  %s -> 未完成", name)
		}
	}
	t.logf("插件终端会自动加载该环境；SSH 中重新登录或执行 . %s 即可生效", profile)

	if len(t.failed) > 0 {
		t.comp = ""
		t.progFinal("fail", 100, "部分组件未完成："+strings.Join(t.failed, " "), "")
		t.warnf("以下组件未能完成：%s（已完成的可直接使用，重新点安装会跳过它们重试失败的）", strings.Join(t.failed, " "))
		t.writeDoneMarker(1)
	} else {
		t.comp = ""
		t.idx = t.total
		t.prog("done", 100, "全部完成，安装位置 "+t.target, 0)
		p := t.last
		p.Running = 0
		t.writeProgress(p)
		t.writeDoneMarker(0)
	}
	_ = os.RemoveAll(t.tmpDir)
}

func (t *task) finalizeFatal(msg string) {
	t.errf("%s", msg)
	t.comp = ""
	p := t.last
	p.Running = 0
	p.Stage = "fail"
	p.Pct = 0
	p.Detail = msg
	t.writeProgress(p)
	t.writeDoneMarker(1)
	if t.tmpDir != "" {
		_ = os.RemoveAll(t.tmpDir)
	}
}

func (t *task) finalizeStop() {
	t.logf("任务已手动停止（rc=130），已完成的组件保留，未完成的重新开始安装即可续装")
	t.writeDoneMarker(130)
	p := t.last
	p.Running = 0
	p.Stage = "stop"
	p.Detail = "安装已被手动停止"
	t.writeProgress(p)
	if t.tmpDir != "" {
		_ = os.RemoveAll(t.tmpDir)
	}
}

func (t *task) pickOption(comp *Component) *optionData {
	if comp == nil {
		return nil
	}
	if comp.Sel {
		return comp.Pick(t.versions[comp.Name])
	}
	return comp.Pick("")
}

// Uninstall 卸载单个运行时（同原版 uninstall.sh）。
func (e *Engine) Uninstall(comp string) error {
	c := e.catalog.Get(comp)
	if c == nil {
		return errors.New("未知组件：" + comp)
	}
	if e.running() {
		return errors.New("安装任务正在运行，请稍后再卸载")
	}
	det := e.detectData()
	target := det.TargetDefault
	for _, d := range det.Disks {
		if d.Path == det.Current {
			target = d.Target
			break
		}
	}
	if target == "" {
		return errors.New("未检测到可用安装目录")
	}
	s := e.settingsSnapshot()
	t := &task{
		eng:      e,
		ctx:      context.Background(),
		target:   filepath.Clean(target),
		arch:     e.arch,
		stateDir: e.stateDir,
		mirror:   e.effectiveMirror(s),
		links:    e.cfg.SystemLinks,
		warned:   map[string]bool{},
	}
	return t.uninstallComponent(c)
}
