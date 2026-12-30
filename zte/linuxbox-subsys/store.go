package subsys

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const defaultSubID = "linuxbox"

// Sub 是一个子系统的持久化配置（替代原版 uci linuxbox.main / linuxbox.sub_<id>）。
type Sub struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	DataDir   string `json:"data_dir"`
	Namespace string `json:"namespace"`
	Hostname  string `json:"hostname"`
	Enabled   bool   `json:"enabled"`
	OS        string `json:"os"`
	Ver       string `json:"ver"`
	Family    string `json:"family"`
	MAC       string `json:"mac,omitempty"`

	DiskDev     string `json:"disk_dev,omitempty"`
	DiskMnt     string `json:"disk_mnt,omitempty"`
	DiskFS      string `json:"disk_fs,omitempty"`
	DiskUUID    string `json:"disk_uuid,omitempty"`
	DiskManaged bool   `json:"disk_managed,omitempty"`

	CustomPassword bool `json:"custom_password,omitempty"`

	StaticIP    string `json:"static_ip,omitempty"`
	StaticGW    string `json:"static_gw,omitempty"`
	StaticDNS   string `json:"static_dns,omitempty"`
	GatewayOnly bool   `json:"gateway_only,omitempty"`

	MemLimitMB  int `json:"mem_limit_mb,omitempty"`
	CPULimitPct int `json:"cpu_limit_pct,omitempty"`

	Autostart           []AutostartItem `json:"autostart,omitempty"`
	AutostartTimeoutS   int             `json:"autostart_timeout_s,omitempty"`
	AutostartMaxRestart int             `json:"autostart_maxrestart,omitempty"`
}

// cloneSub 返回深度副本，避免跨 goroutine/HTTP 读取时与安装任务并发修改冲突。
func cloneSub(s *Sub) *Sub {
	if s == nil {
		return nil
	}
	c := *s
	if s.Autostart != nil {
		c.Autostart = make([]AutostartItem, len(s.Autostart))
		copy(c.Autostart, s.Autostart)
	}
	return &c
}

// Registry 是所有子系统的持久化集合。
type Registry struct {
	Subsystems []*Sub `json:"subsystems"`
}

// Store 管理 subsystems.json 与每子系统运行状态文件。
type Store struct {
	mu  sync.Mutex
	dir string
}

func newStore(stateDir string) *Store { return &Store{dir: stateDir} }

func (st *Store) registryPath() string { return filepath.Join(st.dir, "subsystems.json") }

// load 读取注册表；文件不存在时返回空注册表（调用方随后 ensureDefault）。
func (st *Store) load() (*Registry, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.loadLocked()
}

func (st *Store) loadLocked() (*Registry, error) {
	reg := &Registry{}
	raw, err := os.ReadFile(st.registryPath())
	if err != nil {
		if os.IsNotExist(err) {
			return reg, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(raw, reg); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %v", st.registryPath(), err)
	}
	// 清洗非法记录
	out := reg.Subsystems[:0]
	seenID := map[string]bool{}
	seenNS := map[string]bool{}
	for _, s := range reg.Subsystems {
		if s == nil || !validSubID(s.ID) || seenID[s.ID] {
			continue
		}
		if s.Name == "" {
			s.Name = s.ID
		}
		s.Namespace = normalizeNamespace(s.Namespace, s.ID, seenNS)
		if s.Hostname == "" {
			s.Hostname = defaultHostname(s.Name, s.ID)
		}
		if s.DataDir == "" {
			s.DataDir = "/opt/linuxbox"
			if s.ID != defaultSubID {
				s.DataDir = "/opt/linuxbox/" + s.ID
			}
		}
		seenID[s.ID] = true
		seenNS[s.Namespace] = true
		out = append(out, s)
	}
	reg.Subsystems = out
	return reg, nil
}

func (st *Store) save(reg *Registry) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.saveLocked(reg)
}

func (st *Store) saveLocked(reg *Registry) error {
	if err := os.MkdirAll(st.dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return err
	}
	tmp := st.registryPath() + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, st.registryPath())
}

// validSubID：对外 ID 仅允许字母数字下划线连字符。
func validSubID(id string) bool {
	if id == "" || id == "." || id == ".." || len(id) > 48 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// validSubName 校验子系统名称：1–16 个字符，禁止路径分隔符、引号与控制字符（允许中文与空格）。
func validSubName(name string) error {
	if name == "" {
		return errors.New("名称不能为空")
	}
	if len([]rune(name)) > 16 {
		return errors.New("子系统名称最多 16 个字符")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return errors.New("名称不能包含控制字符")
		}
		if strings.ContainsRune(`/\'"$`+"`"+`;|&<>`, r) {
			return errors.New("名称不能包含 / \\ 引号 $ ` ; | & < > 等字符")
		}
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("名称不能为空")
	}
	return nil
}

func validHostname(h string) bool {
	if h == "" || len(h) > 63 {
		return false
	}
	if h[0] == '-' || h[0] == '.' {
		return false
	}
	for _, c := range h {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// defaultHostname：取名称中的合法 ASCII 字符，没有则用 id（与原版 cmd_add 一致）。
func defaultHostname(name, id string) string {
	var b strings.Builder
	for _, c := range name {
		if c == ' ' {
			continue
		}
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-' {
			b.WriteRune(c)
		}
	}
	h := b.String()
	if h != "" && validHostname(h) && len(h) <= 63 {
		return h
	}
	if id != "" && validHostname(id) {
		return id
	}
	return "linuxbox"
}

// slugID 把名称转成安全 ID（仅 [a-z0-9_-]，最多 24 字符；为空则用 sub_<md5 前 6>）。
func slugID(name string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(name) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			b.WriteRune(c)
		}
	}
	s := b.String()
	if s == "" {
		sum := md5.Sum([]byte(name))
		s = "sub_" + hex.EncodeToString(sum[:])[:6]
	}
	if len(s) > 24 {
		s = s[:24]
	}
	return s
}

// normalizeNamespace 生成/校验命名空间：固定以 lbs- 开头，长度 ≤13 保证 veth 接口名 ≤15。
func normalizeNamespace(ns, id string, used map[string]bool) string {
	ns = strings.TrimSpace(ns)
	ok := ns != "" && len(ns) <= 13
	if ok {
		for _, c := range ns {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				ok = false
				break
			}
		}
	}
	if !ok {
		base := slugID(id)
		if len(base) > 9 {
			sum := crc32.ChecksumIEEE([]byte(id))
			base = base[:4] + "-" + fmt.Sprintf("%04x", sum&0xffff)
		}
		ns = "lbs-" + base
		if len(ns) > 13 {
			ns = ns[:13]
		}
	}
	// 去冲突
	if used != nil && used[ns] {
		for i := 2; i < 100; i++ {
			suf := fmt.Sprintf("-%d", i)
			cand := ns
			if len(cand)+len(suf) > 13 {
				cand = cand[:13-len(suf)]
			}
			cand += suf
			if !used[cand] {
				ns = cand
				break
			}
		}
	}
	return ns
}

// ifName 生成 veth 接口名：命名空间（截断到 13 字节）+ 2 字节后缀，总长 ≤15（kernel IFNAMSIZ）。
func ifName(namespace, suffix string) string {
	if len(namespace) > 13 {
		namespace = namespace[:13]
	}
	return namespace + suffix
}

func hostIfOf(s *Sub) string  { return ifName(s.Namespace, "-h") }
func guestIfOf(s *Sub) string { return ifName(s.Namespace, "-g") }

// subRunDir 是某子系统的运行时状态目录（state/lease/udhcpc.pid/job...）。
func (st *Store) subRunDir(id string) string { return filepath.Join(st.dir, "run", id) }

func (st *Store) jobLogPath() string { return filepath.Join(st.dir, "job.log") }
func (st *Store) jobStatePath() string {
	return filepath.Join(st.dir, "job.json")
}

func writeKVFile(p string, kv map[string]string, mode os.FileMode) error {
	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		if strings.ContainsAny(k, "=\n") || strings.ContainsAny(kv[k], "\n") {
			continue
		}
		b.WriteString(k + "=" + kv[k] + "\n")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func readKVFile(p string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(p)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		i := strings.IndexByte(line, '=')
		if i <= 0 {
			continue
		}
		out[line[:i]] = line[i+1:]
	}
	return out
}

// leaseGet 读取租约/状态文件中的字段。
func (st *Store) leaseGet(id, key string) string {
	return readKVFile(filepath.Join(st.subRunDir(id), "lease"))[key]
}

func (st *Store) stateGet(id, key string) string {
	return readKVFile(filepath.Join(st.subRunDir(id), "state"))[key]
}

// defaultDataDir 计算默认数据目录（未安装时的初值）。
func defaultDataDir(cfg Config, id string) string {
	root := "/opt/linuxbox"
	if cfg.DataRoot != "" {
		root = cfg.DataRoot
	}
	if id == "" || id == defaultSubID {
		return root
	}
	return path.Join(root, id)
}

// dataDirForDisk 计算安装到指定磁盘/数据根后的数据目录。
func dataDirForDisk(cfg Config, d *Disk, id string) string {
	if cfg.DataRoot != "" {
		if id == "" || id == defaultSubID {
			return cfg.DataRoot
		}
		return path.Join(cfg.DataRoot, id)
	}
	base := "/opt/linuxbox"
	if d != nil && d.DataDir != "" {
		base = d.DataDir
	}
	if id == "" || id == defaultSubID {
		return base
	}
	return path.Join(base, id)
}

// ensureDefault 保证注册表至少包含默认子系统 linuxbox。
func ensureDefault(reg *Registry, cfg Config) *Sub {
	for _, s := range reg.Subsystems {
		if s.ID == defaultSubID {
			return s
		}
	}
	s := &Sub{
		ID:        defaultSubID,
		Name:      "linuxbox",
		DataDir:   defaultDataDir(cfg, defaultSubID),
		Namespace: "lbs-linuxbox",
		Hostname:  "linuxbox",
		Enabled:   true,
	}
	used := map[string]bool{}
	for _, x := range reg.Subsystems {
		used[x.Namespace] = true
	}
	if used[s.Namespace] {
		s.Namespace = normalizeNamespace("", s.ID, used)
	}
	reg.Subsystems = append([]*Sub{s}, reg.Subsystems...)
	return s
}

func findSub(reg *Registry, id string) *Sub {
	for _, s := range reg.Subsystems {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// clampPercent 把 0..100 的值规范化，用于进度上报。
func clampPercent(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// atoiDefault 解析十进制整数，失败返回默认值。
func atoiDefault(s string, def int) int {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return v
}
