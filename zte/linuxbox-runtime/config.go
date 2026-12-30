package runtimeenv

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
	pluginID    = "linuxbox-runtime"
	pluginName  = "LinuxBox 运行环境"
	defaultPort = 19160
)

// Config 汇总运行所需环境变量与 main.json 配置。
type Config struct {
	Listen      string // 回环监听地址
	PkgDir      string // RPKG_PKG_DIR
	ConfigDir   string // RPKG_CONFIG_DIR
	DataDir     string // RPKG_DATA_DIR（状态与日志落在这里）
	RuntimeDir  string // RPKG_RUNTIME_DIR
	USBDir      string // RPKG_USB_DIR
	USBDataDir  string // RPKG_USB_DATA_DIR
	LANIP       string // RPKG_LAN_IP
	HWTier      string // RPKG_HW_TIER
	StorageTier string // RPKG_STORAGE_TIER
	HostVersion string // RPKG_HOST_VERSION
	PluginVer   string // RPKG_VERSION
	StateDir    string // 状态文件目录覆盖（测试用；默认 RPKG_DATA_DIR）

	TargetDir   string `json:"target_dir"`   // 自定义安装目录（留空自动探测数据盘）
	Mirror      string `json:"mirror"`       // 默认下载镜像根地址
	SystemLinks bool   `json:"system_links"` // 将命令接入 /usr/bin 与 /etc/profile.d
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func loadConfig() Config { return loadConfigFrom(os.Getenv) }

// loadConfigFrom 与 loadConfig 相同，但从传入的 getenv 读取环境变量（单进程合并模式下按模块隔离宿主环境）。
func loadConfigFrom(getenv func(string) string) Config {
	envTrim := func(k string) string { return strings.TrimSpace(getenv(k)) }
	cfg := Config{
		PkgDir:      envTrim("RPKG_PKG_DIR"),
		ConfigDir:   envTrim("RPKG_CONFIG_DIR"),
		DataDir:     envTrim("RPKG_DATA_DIR"),
		RuntimeDir:  envTrim("RPKG_RUNTIME_DIR"),
		USBDir:      envTrim("RPKG_USB_DIR"),
		USBDataDir:  envTrim("RPKG_USB_DATA_DIR"),
		LANIP:       envTrim("RPKG_LAN_IP"),
		HWTier:      envTrim("RPKG_HW_TIER"),
		StorageTier: envTrim("RPKG_STORAGE_TIER"),
		HostVersion: envTrim("RPKG_HOST_VERSION"),
		PluginVer:   firstNonEmpty(envTrim("RPKG_VERSION"), buildVersion),
		StateDir:    envTrim("LBX_RUNTIME_STATE_DIR"),
		TargetDir:   envTrim("LBX_RUNTIME_TARGET"), // 本地联调覆盖
		Mirror:      envTrim("LBX_RUNTIME_MIRROR"),
		SystemLinks: true,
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
			next := cfg
			if err := json.Unmarshal(raw, &next); err != nil {
				log.Printf("忽略无法解析的 %s: %v", path, err)
			} else {
				cfg = next
			}
		}
	}
	cfg.TargetDir = strings.TrimSpace(cfg.TargetDir)
	cfg.Mirror = strings.TrimRight(strings.TrimSpace(cfg.Mirror), "/")
	if cfg.PluginVer == "" {
		cfg.PluginVer = buildVersion
	}
	if cfg.StateDir == "" {
		if cfg.DataDir != "" {
			cfg.StateDir = cfg.DataDir
		} else {
			cfg.StateDir = filepath.Join(os.TempDir(), "linuxbox-runtime")
		}
	}
	return cfg
}
