package filemgr

import (
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	pluginID     = "linuxbox-filemgr"
	defaultPort  = 19120
	defaultMaxKB = int64(512)
	maxMaxKB     = int64(4096)
	defaultStart = "/"
)

// Config 汇总进程运行所需的环境变量与 ui-schema 表单配置。
type Config struct {
	Listen      string // 回环监听地址，例如 127.0.0.1:18000
	PkgDir      string // RPKG_PKG_DIR，插件包目录（只读保护）
	ConfigDir   string // RPKG_CONFIG_DIR，ui-schema 配置目录
	DataDir     string // RPKG_DATA_DIR，插件持久化数据目录
	RuntimeDir  string // RPKG_RUNTIME_DIR，tmpfs 运行期目录
	USBDir      string // RPKG_USB_DIR，已绑定 USB 卷
	USBDataDir  string // RPKG_USB_DATA_DIR，USB 上的插件专属数据目录
	LANIP       string // RPKG_LAN_IP
	HWTier      string // RPKG_HW_TIER
	StorageTier string // RPKG_STORAGE_TIER
	HostVersion string // RPKG_HOST_VERSION
	PluginVer   string // RPKG_VERSION（ZTEPlus 注入）
	StartPath   string // 默认打开目录
	ShowHidden  bool   // 是否显示隐藏文件
	MaxEditKB   int64  // 在线文本编辑上限（KiB）
	ReadOnly    bool   // 只读模式：禁止一切写操作
}

// mainJSON 对应 ui-schema.json 保存到 ${RPKG_CONFIG_DIR}/main.json 的字段。
type mainJSON struct {
	StartPath  *string `json:"start_path"`
	ShowHidden *bool   `json:"show_hidden"`
	MaxEditKB  *int64  `json:"max_edit_kb"`
	ReadOnly   *bool   `json:"readonly"`
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func loadConfig() (Config, error) { return loadConfigFrom(os.Getenv) }

// loadConfigFrom 与 loadConfig 相同，但从传入的 getenv 读取环境变量（单进程合并模式下按模块隔离宿主环境）。
func loadConfigFrom(getenv func(string) string) (Config, error) {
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
		StartPath:   defaultStart,
		ShowHidden:  true,
		MaxEditKB:   defaultMaxKB,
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

	// 本地联调覆盖（生产环境不设置即可）。
	if v := envTrim("LBX_START_PATH"); v != "" {
		cfg.StartPath = v
	}
	if v := envTrim("LBX_MAX_EDIT_KB"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.MaxEditKB = n
		}
	}

	if cfg.ConfigDir != "" {
		path := filepath.Join(cfg.ConfigDir, "main.json")
		if raw, err := os.ReadFile(path); err == nil {
			var mj mainJSON
			if err := json.Unmarshal(raw, &mj); err != nil {
				log.Printf("忽略无法解析的 %s: %v", path, err)
			} else {
				if mj.StartPath != nil && strings.TrimSpace(*mj.StartPath) != "" {
					cfg.StartPath = strings.TrimSpace(*mj.StartPath)
				}
				if mj.ShowHidden != nil {
					cfg.ShowHidden = *mj.ShowHidden
				}
				if mj.MaxEditKB != nil && *mj.MaxEditKB > 0 {
					cfg.MaxEditKB = *mj.MaxEditKB
				}
				if mj.ReadOnly != nil {
					cfg.ReadOnly = *mj.ReadOnly
				}
			}
		}
	}

	if cfg.MaxEditKB > maxMaxKB {
		cfg.MaxEditKB = maxMaxKB
	}
	if !filepath.IsAbs(cfg.StartPath) {
		cfg.StartPath = defaultStart
	}
	cfg.StartPath = filepath.Clean(cfg.StartPath)

	if fi, err := os.Stat(cfg.StartPath); err != nil || !fi.IsDir() {
		fallback := defaultStart
		if runtime.GOOS == "windows" {
			fallback = firstNonEmpty(cfg.DataDir, os.TempDir())
		}
		log.Printf("起始目录 %q 不可用，回退 %q", cfg.StartPath, fallback)
		cfg.StartPath = fallback
	}
	return cfg, nil
}
