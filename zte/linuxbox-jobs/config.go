package jobs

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
	pluginID        = "linuxbox-jobs"
	defaultPort     = 19130
	defaultTimeoutS = 60
	minTimeoutS     = 5
	maxTimeoutS     = 600
)

// Config 汇总进程运行所需的环境变量与 ui-schema 表单配置。
type Config struct {
	Listen          string // 回环监听地址，例如 127.0.0.1:18000
	PkgDir          string // RPKG_PKG_DIR，插件包目录
	ConfigDir       string // RPKG_CONFIG_DIR，ui-schema 配置目录
	DataDir         string // RPKG_DATA_DIR，插件持久化数据目录
	RuntimeDir      string // RPKG_RUNTIME_DIR，tmpfs 运行期目录
	USBDir          string // RPKG_USB_DIR，已绑定 USB 卷
	USBDataDir      string // RPKG_USB_DATA_DIR，USB 上的插件专属数据目录
	LANIP           string // RPKG_LAN_IP
	HWTier          string // RPKG_HW_TIER
	StorageTier     string // RPKG_STORAGE_TIER
	HostVersion     string // RPKG_HOST_VERSION
	PluginVer       string // RPKG_VERSION（ZTEPlus 注入）
	Enabled         bool   // 是否启用自动调度
	DefaultTimeoutS int    // 命令默认超时（秒）
	BackupDir       string // 表单配置的备份目录（空 = 自动）
}

// mainJSON 对应 ui-schema.json 保存到 ${RPKG_CONFIG_DIR}/main.json 的字段。
type mainJSON struct {
	Enabled         *bool   `json:"enabled"`
	DefaultTimeoutS *int    `json:"default_timeout_s"`
	BackupDir       *string `json:"backup_dir"`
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
		PkgDir:          envTrim("RPKG_PKG_DIR"),
		ConfigDir:       envTrim("RPKG_CONFIG_DIR"),
		DataDir:         envTrim("RPKG_DATA_DIR"),
		RuntimeDir:      envTrim("RPKG_RUNTIME_DIR"),
		USBDir:          envTrim("RPKG_USB_DIR"),
		USBDataDir:      envTrim("RPKG_USB_DATA_DIR"),
		LANIP:           envTrim("RPKG_LAN_IP"),
		HWTier:          envTrim("RPKG_HW_TIER"),
		StorageTier:     envTrim("RPKG_STORAGE_TIER"),
		HostVersion:     envTrim("RPKG_HOST_VERSION"),
		PluginVer:       firstNonEmpty(envTrim("RPKG_VERSION"), buildVersion),
		Enabled:         true,
		DefaultTimeoutS: defaultTimeoutS,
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
	if v := envTrim("LBX_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if v := envTrim("LBX_BACKUP_DIR"); v != "" {
		cfg.BackupDir = v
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
				if mj.DefaultTimeoutS != nil && *mj.DefaultTimeoutS > 0 {
					cfg.DefaultTimeoutS = *mj.DefaultTimeoutS
				}
				if mj.BackupDir != nil && strings.TrimSpace(*mj.BackupDir) != "" {
					cfg.BackupDir = strings.TrimSpace(*mj.BackupDir)
				}
			}
		}
	}

	if cfg.DefaultTimeoutS < minTimeoutS {
		cfg.DefaultTimeoutS = minTimeoutS
	}
	if cfg.DefaultTimeoutS > maxTimeoutS {
		cfg.DefaultTimeoutS = maxTimeoutS
	}
	if cfg.BackupDir != "" && !filepath.IsAbs(cfg.BackupDir) {
		log.Printf("忽略非绝对路径的 backup_dir=%q，改用默认备份目录", cfg.BackupDir)
		cfg.BackupDir = ""
	}
	if cfg.BackupDir != "" {
		cfg.BackupDir = filepath.Clean(cfg.BackupDir)
	}
	return cfg, nil
}

// effectiveDataDir 返回插件持久化目录；未注入时回退系统临时目录，保证本地可调试。
func effectiveDataDir(cfg Config) string {
	if cfg.DataDir != "" {
		return filepath.Clean(cfg.DataDir)
	}
	if cfg.ConfigDir != "" {
		return filepath.Join(cfg.ConfigDir, "data")
	}
	return filepath.Join(os.TempDir(), pluginID+"-data")
}

// effectiveBackupDir 返回备份动作的默认输出目录：表单配置 > USB 数据目录/backups > 数据目录/backups。
func effectiveBackupDir(cfg Config) string {
	if cfg.BackupDir != "" {
		return cfg.BackupDir
	}
	if cfg.USBDataDir != "" {
		return filepath.Join(cfg.USBDataDir, "backups")
	}
	return filepath.Join(effectiveDataDir(cfg), "backups")
}

// workDir 返回命令动作的工作目录。
func workDir(cfg Config) string {
	if d := effectiveDataDir(cfg); dirExists(d) {
		return d
	}
	if runtime.GOOS == "windows" {
		return os.TempDir()
	}
	return "/"
}

func dirExists(p string) bool {
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
