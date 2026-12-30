package dashboard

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
	pluginID     = "linuxbox-dashboard"
	defaultPort  = 19150
	pluginAuthor = "HWYWL"
)

// 概览页可调参数（与 ui-schema.json 保持一致，服务端再次夹紧）。
const (
	defaultRefreshIntervalS = 2
	minRefreshIntervalS     = 1
	maxRefreshIntervalS     = 10

	defaultHistoryPoints = 60
	minHistoryPoints     = 20
	maxHistoryPoints     = 180

	defaultTempWarnC = 75
	minTempWarnC     = 50
	maxTempWarnC     = 110
)

// Config 汇总进程运行所需的环境变量与 ui-schema 表单配置。
type Config struct {
	Listen           string // 回环监听地址，例如 127.0.0.1:19150
	PkgDir           string // RPKG_PKG_DIR，插件包目录
	ConfigDir        string // RPKG_CONFIG_DIR，ui-schema 配置目录
	RuntimeDir       string // RPKG_RUNTIME_DIR，tmpfs 运行期目录
	LANIP            string // RPKG_LAN_IP
	HWTier           string // RPKG_HW_TIER
	StorageTier      string // RPKG_STORAGE_TIER
	HostVersion      string // RPKG_HOST_VERSION
	PluginVer        string // RPKG_VERSION（ZTEPlus 注入）
	RefreshIntervalS int    // 采样/自动刷新间隔（1–10 秒）
	HistoryPoints    int    // 趋势历史点数（20–180）
	TempWarnC        int    // 温度告警阈值（50–110 °C）
	ShowAllPlugins   bool   // 插件卡片是否显示全部插件（false 仅 LinuxBox 套件）
}

// mainJSON 对应 ui-schema.json 保存到 ${RPKG_CONFIG_DIR}/main.json 的字段。
type mainJSON struct {
	RefreshIntervalS *int  `json:"refresh_interval_s"`
	HistoryPoints    *int  `json:"history_points"`
	TempWarnC        *int  `json:"temp_warn_c"`
	ShowAllPlugins   *bool `json:"show_all_plugins"`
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
		PkgDir:           envTrim("RPKG_PKG_DIR"),
		ConfigDir:        envTrim("RPKG_CONFIG_DIR"),
		RuntimeDir:       envTrim("RPKG_RUNTIME_DIR"),
		LANIP:            envTrim("RPKG_LAN_IP"),
		HWTier:           envTrim("RPKG_HW_TIER"),
		StorageTier:      envTrim("RPKG_STORAGE_TIER"),
		HostVersion:      envTrim("RPKG_HOST_VERSION"),
		PluginVer:        firstNonEmpty(envTrim("RPKG_VERSION"), buildVersion),
		RefreshIntervalS: defaultRefreshIntervalS,
		HistoryPoints:    defaultHistoryPoints,
		TempWarnC:        defaultTempWarnC,
		ShowAllPlugins:   false,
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
				if mj.RefreshIntervalS != nil && *mj.RefreshIntervalS > 0 {
					cfg.RefreshIntervalS = *mj.RefreshIntervalS
				}
				if mj.HistoryPoints != nil && *mj.HistoryPoints > 0 {
					cfg.HistoryPoints = *mj.HistoryPoints
				}
				if mj.TempWarnC != nil && *mj.TempWarnC > 0 {
					cfg.TempWarnC = *mj.TempWarnC
				}
				if mj.ShowAllPlugins != nil {
					cfg.ShowAllPlugins = *mj.ShowAllPlugins
				}
			}
		}
	}

	cfg.RefreshIntervalS = clampInt(cfg.RefreshIntervalS, minRefreshIntervalS, maxRefreshIntervalS)
	cfg.HistoryPoints = clampInt(cfg.HistoryPoints, minHistoryPoints, maxHistoryPoints)
	cfg.TempWarnC = clampInt(cfg.TempWarnC, minTempWarnC, maxTempWarnC)
	return cfg, nil
}
