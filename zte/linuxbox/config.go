package main

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	pluginID    = "linuxbox"
	pluginName  = "LinuxBox"
	defaultPort = 19100
)

// Config 汇总主进程运行所需的环境变量。子模块的配置由根 main.json 拆分后写入各自配置目录。
type Config struct {
	Listen      string // 回环监听地址
	PkgDir      string // RPKG_PKG_DIR
	ConfigDir   string // RPKG_CONFIG_DIR，根 main.json + 各子模块子目录
	DataDir     string // RPKG_DATA_DIR，子模块数据子目录
	RuntimeDir  string // RPKG_RUNTIME_DIR，子模块二进制解包与运行期目录
	USBDir      string // RPKG_USB_DIR
	USBDataDir  string // RPKG_USB_DATA_DIR
	LANIP       string // RPKG_LAN_IP
	HWTier      string // RPKG_HW_TIER
	StorageTier string // RPKG_STORAGE_TIER
	HostVersion string // RPKG_HOST_VERSION
	PluginVer   string // RPKG_VERSION（ZTEPlus 注入）
	BinDir      string // LBX_SUITE_BIN_DIR：本地联调覆盖，直接使用该目录下的子模块二进制
}

func envTrim(k string) string { return strings.TrimSpace(os.Getenv(k)) }

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func loadConfig() Config {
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
		BinDir:      envTrim("LBX_SUITE_BIN_DIR"),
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
	if cfg.PluginVer == "" {
		cfg.PluginVer = buildVersion
	}
	return cfg
}

// subDir 返回某子模块在基础目录下的独立子目录；基础目录为空时返回空串。
func subDir(base, key string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		return ""
	}
	return filepath.Join(base, key)
}
