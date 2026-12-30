package subsys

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
	pluginID    = "linuxbox-subsys"
	pluginName  = "LinuxBox 子系统"
	defaultPort = 19170
)

// Config 汇总宿主环境变量与界面配置（${RPKG_CONFIG_DIR}/main.json）。
type Config struct {
	Listen      string // 回环监听地址
	PkgDir      string // RPKG_PKG_DIR
	ConfigDir   string // RPKG_CONFIG_DIR
	DataDir     string // RPKG_DATA_DIR（状态与日志默认落在这里）
	RuntimeDir  string // RPKG_RUNTIME_DIR
	USBDir      string // RPKG_USB_DIR
	USBDataDir  string // RPKG_USB_DATA_DIR
	LANIP       string // RPKG_LAN_IP
	HWTier      string // RPKG_HW_TIER
	StorageTier string // RPKG_STORAGE_TIER
	HostVersion string // RPKG_HOST_VERSION
	PluginVer   string // RPKG_VERSION
	StateDir    string // 状态目录（RPKG_DATA_DIR 或测试覆盖 LBX_SUBSYS_STATE_DIR）

	// 界面配置（ui-schema.json -> main.json）
	LanIf       string `json:"lan_if"`       // 接入的局域网网桥，默认 br-lan
	DataRoot    string `json:"data_root"`    // 自定义数据根目录（留空 = 所选出硬盘下的 linuxbox 目录）
	Mirror      string `json:"mirror"`       // 自定义镜像根地址（优先尝试，失败回退官方源）
	DHCPTimeout int    `json:"dhcp_timeout"` // DHCP 获取地址超时（秒，5–120）
	Autostart   bool   `json:"autostart"`    // 模块启动时自动拉起已启用开机自启的子系统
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
		StateDir:    envTrim("LBX_SUBSYS_STATE_DIR"),
		LanIf:       "br-lan",
		DataRoot:    envTrim("LBX_SUBSYS_DATA_ROOT"), // 本地联调覆盖
		Mirror:      envTrim("LBX_SUBSYS_MIRROR"),
		DHCPTimeout: 25,
		Autostart:   true,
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
	cfg.LanIf = strings.TrimSpace(cfg.LanIf)
	if cfg.LanIf == "" || len(cfg.LanIf) > 15 || strings.ContainsAny(cfg.LanIf, "/ \t\n") {
		cfg.LanIf = "br-lan"
	}
	// 配置的网桥在宿主上不存在时（如中兴原厂固件没有 OpenWrt 的 br-lan，实际为 br0），
	// 优先采用宿主注入的 RPKG_LAN_BRIDGE，其次按 RPKG_LAN_IP 匹配承载 LAN IP 的接口。
	if !hostIfaceExists(cfg.LanIf) {
		envBridge := envTrim("RPKG_LAN_BRIDGE")
		if validIfaceName(envBridge) && hostIfaceExists(envBridge) {
			cfg.LanIf = envBridge
		} else if alt := hostIfaceByIP(cfg.LANIP); alt != "" {
			cfg.LanIf = alt
		}
	}
	cfg.Mirror = strings.TrimRight(strings.TrimSpace(cfg.Mirror), "/")
	cfg.DataRoot = cleanAbsDir(cfg.DataRoot)
	if cfg.DHCPTimeout == 0 {
		cfg.DHCPTimeout = 25
	}
	if cfg.DHCPTimeout < 5 {
		cfg.DHCPTimeout = 5
	}
	if cfg.DHCPTimeout > 120 {
		cfg.DHCPTimeout = 120
	}
	if cfg.PluginVer == "" {
		cfg.PluginVer = buildVersion
	}
	if cfg.StateDir == "" {
		if cfg.DataDir != "" {
			cfg.StateDir = cfg.DataDir
		} else {
			cfg.StateDir = filepath.Join(os.TempDir(), "linuxbox-subsys")
		}
	}
	return cfg
}

// cleanAbsDir 规范化绝对目录路径（去掉尾部斜杠；非法/空返回空串）。
func cleanAbsDir(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || !strings.HasPrefix(p, "/") {
		return ""
	}
	p = filepath.ToSlash(filepath.Clean(p))
	if p == "/" {
		return ""
	}
	return p
}

// validIfaceName 校验网络接口名（Linux IFNAMSIZ 15 字节，禁止空白与斜杠）。
func validIfaceName(name string) bool {
	return name != "" && len(name) <= 15 && !strings.ContainsAny(name, "/ \t\n")
}

// hostIfaceExists 判断宿主上是否存在该网络接口（非 Linux 或接口不存在返回 false）。
func hostIfaceExists(name string) bool {
	if !validIfaceName(name) {
		return false
	}
	_, err := net.InterfaceByName(name)
	return err == nil
}

// hostIfaceByIP 按 IP 地址反查宿主接口名（找不到返回空串）。
func hostIfaceByIP(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ""
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, ifc := range ifaces {
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.String() == ip {
				return ifc.Name
			}
		}
	}
	return ""
}
