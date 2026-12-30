package terminal

import (
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	pluginID     = "linuxbox-terminal"
	defaultPort  = 19140
	pluginAuthor = "HWYWL"
)

// 终端相关参数的默认值与合法区间（与 ui-schema.json 保持一致，服务端再次夹紧）。
const (
	defaultMaxSessions = 3
	minMaxSessions     = 1
	maxMaxSessions     = 8

	defaultFontSize = 14
	minFontSize     = 12
	maxFontSize     = 20

	defaultScrollback = 2000
	minScrollback     = 200
	maxScrollback     = 10000

	minIdleTimeoutS = 5
	maxIdleTimeoutS = 86400

	defaultCols = 100
	defaultRows = 30
	minCols     = 2
	maxCols     = 500
	minRows     = 1
	maxRows     = 200
)

// Config 汇总进程运行所需的环境变量与 ui-schema 表单配置。
type Config struct {
	Listen       string // 回环监听地址，例如 127.0.0.1:19140
	PkgDir       string // RPKG_PKG_DIR，插件包目录
	ConfigDir    string // RPKG_CONFIG_DIR，ui-schema 配置目录
	RuntimeDir   string // RPKG_RUNTIME_DIR，tmpfs 运行期目录
	LANIP        string // RPKG_LAN_IP
	HWTier       string // RPKG_HW_TIER
	StorageTier  string // RPKG_STORAGE_TIER
	HostVersion  string // RPKG_HOST_VERSION
	PluginVer    string // RPKG_VERSION（ZTEPlus 注入）
	Enabled      bool   // 是否允许建立新的终端会话
	DefaultShell string // 默认 Shell 绝对路径（空 = 自动选择）
	MaxSessions  int    // 最大并发会话数（1–8）
	IdleTimeoutS int    // 无输入空闲自动断开秒数（0 = 不自动断开）
	FontSize     int    // 终端默认字号（12–20）
	Scrollback   int    // 终端回滚行数（200–10000）
}

// mainJSON 对应 ui-schema.json 保存到 ${RPKG_CONFIG_DIR}/main.json 的字段。
type mainJSON struct {
	Enabled      *bool   `json:"enabled"`
	DefaultShell *string `json:"default_shell"`
	MaxSessions  *int    `json:"max_sessions"`
	IdleTimeoutS *int    `json:"idle_timeout_s"`
	FontSize     *int    `json:"font_size"`
	Scrollback   *int    `json:"scrollback"`
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func loadConfig() (Config, error) { return loadConfigFrom(os.Getenv) }

// loadConfigFrom 与 loadConfig 相同，但从传入的 getenv 读取环境变量（单进程合并模式下按模块隔离宿主环境）。
func loadConfigFrom(getenv func(string) string) (Config, error) {
	envTrim := func(k string) string { return strings.TrimSpace(getenv(k)) }
	cfg := Config{
		PkgDir:       envTrim("RPKG_PKG_DIR"),
		ConfigDir:    envTrim("RPKG_CONFIG_DIR"),
		RuntimeDir:   envTrim("RPKG_RUNTIME_DIR"),
		LANIP:        envTrim("RPKG_LAN_IP"),
		HWTier:       envTrim("RPKG_HW_TIER"),
		StorageTier:  envTrim("RPKG_STORAGE_TIER"),
		HostVersion:  envTrim("RPKG_HOST_VERSION"),
		PluginVer:    firstNonEmpty(envTrim("RPKG_VERSION"), buildVersion),
		Enabled:      true,
		MaxSessions:  defaultMaxSessions,
		IdleTimeoutS: 0,
		FontSize:     defaultFontSize,
		Scrollback:   defaultScrollback,
	}

	// 宿主经 web_ui.auto_port 注入 RPKG_ADMIN_PORT；本地调试可用 LBX_LISTEN 覆盖。
	if p := envTrim("RPKG_ADMIN_PORT"); p != "" {
		cfg.Listen = net.JoinHostPort("127.0.0.1", p)
	}
	if v := envTrim("LBX_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if cfg.Listen == "" {
		cfg.Listen = net.JoinHostPort("127.0.0.1", strconv.Itoa(defaultPort))
	}

	if cfg.ConfigDir != "" {
		path := filepath.Join(cfg.ConfigDir, "main.json")
		if raw, err := os.ReadFile(path); err == nil {
			var mj mainJSON
			if err := json.Unmarshal(raw, &mj); err != nil {
				log.Printf("忽略无法解析的 %s: %v", path, err)
			} else {
				if mj.Enabled != nil {
					cfg.Enabled = *mj.Enabled
				}
				if mj.DefaultShell != nil {
					cfg.DefaultShell = strings.TrimSpace(*mj.DefaultShell)
				}
				if mj.MaxSessions != nil && *mj.MaxSessions > 0 {
					cfg.MaxSessions = *mj.MaxSessions
				}
				if mj.IdleTimeoutS != nil && *mj.IdleTimeoutS >= 0 {
					cfg.IdleTimeoutS = *mj.IdleTimeoutS
				}
				if mj.FontSize != nil && *mj.FontSize > 0 {
					cfg.FontSize = *mj.FontSize
				}
				if mj.Scrollback != nil && *mj.Scrollback > 0 {
					cfg.Scrollback = *mj.Scrollback
				}
			}
		}
	}

	// 本地联调覆盖（生产环境不设置即可；优先级高于 main.json，便于测试与排查）。
	if v := envTrim("LBX_IDLE_TIMEOUT_S"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.IdleTimeoutS = n
		} else {
			log.Printf("忽略无法解析的 LBX_IDLE_TIMEOUT_S=%q", v)
		}
	}

	cfg.MaxSessions = clampInt(cfg.MaxSessions, minMaxSessions, maxMaxSessions)
	cfg.FontSize = clampInt(cfg.FontSize, minFontSize, maxFontSize)
	cfg.Scrollback = clampInt(cfg.Scrollback, minScrollback, maxScrollback)
	if cfg.IdleTimeoutS < 0 {
		cfg.IdleTimeoutS = 0
	}
	if cfg.IdleTimeoutS > 0 && cfg.IdleTimeoutS < minIdleTimeoutS {
		cfg.IdleTimeoutS = minIdleTimeoutS
	}
	if cfg.IdleTimeoutS > maxIdleTimeoutS {
		cfg.IdleTimeoutS = maxIdleTimeoutS
	}

	if cfg.DefaultShell != "" {
		if !executableFile(cfg.DefaultShell) {
			log.Printf("忽略不可执行的 default_shell=%q，改用自动选择", cfg.DefaultShell)
			cfg.DefaultShell = ""
		} else {
			cfg.DefaultShell = filepath.Clean(cfg.DefaultShell)
		}
	}
	return cfg, nil
}

// candidateShells 自动探测顺序：优先 bash，其次 POSIX sh，再补充常见交互 Shell。
var candidateShells = []string{
	"/bin/bash",
	"/bin/sh",
	"/usr/bin/bash",
	"/bin/ash",
	"/usr/bin/sh",
	"/usr/bin/zsh",
	"/bin/zsh",
	"/usr/bin/dash",
	"/bin/dash",
	"/usr/bin/fish",
}

func executableFile(p string) bool {
	if p == "" || !filepath.IsAbs(p) {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

// availableShells 返回设备上实际可执行的候选 Shell 绝对路径（去重，保持优先级）。
func availableShells() []string {
	seen := map[string]bool{}
	out := make([]string, 0, 4)
	for _, p := range candidateShells {
		if seen[p] || !executableFile(p) {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// matchShell 在允许列表中按绝对路径或 basename 匹配客户端请求的 Shell。
func matchShell(req string, shells []string) (string, bool) {
	req = strings.TrimSpace(req)
	if req == "" {
		return "", false
	}
	for _, p := range shells {
		if req == p || req == filepath.Base(p) {
			return p, true
		}
	}
	return "", false
}

// buildShellList 合并候选 Shell 与配置的 default_shell（若不在候选表则追加到末尾）。
func buildShellList(cfg Config) []string {
	shells := availableShells()
	if cfg.DefaultShell != "" && executableFile(cfg.DefaultShell) {
		found := false
		for _, p := range shells {
			if p == cfg.DefaultShell {
				found = true
				break
			}
		}
		if !found {
			shells = append(shells, cfg.DefaultShell)
		}
	}
	return shells
}

// defaultShellPath 决定未指定 shell 时使用的 Shell：配置优先，其次候选表第一项（bash → sh）。
func defaultShellPath(cfg Config, shells []string) string {
	if cfg.DefaultShell != "" && executableFile(cfg.DefaultShell) {
		return cfg.DefaultShell
	}
	if len(shells) > 0 {
		return shells[0]
	}
	return ""
}
