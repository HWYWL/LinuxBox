package filemgr

import (
	"path/filepath"
	"strings"
)

// protectedTop 为禁止删除/重命名的系统顶层目录（仅路径本身，不含子项）。
var protectedTop = map[string]bool{
	"/": true, "/bin": true, "/sbin": true, "/lib": true, "/lib64": true,
	"/usr": true, "/etc": true, "/var": true, "/proc": true, "/sys": true,
	"/dev": true, "/tmp": true, "/mnt": true, "/overlay": true, "/rom": true,
	"/www": true, "/root": true, "/home": true, "/Plugin": true, "/status": true,
}

// blockedPrefixes 整棵子树都禁止改动：内核虚拟文件系统 + ZTEPlus 宿主插件区（由宿主管理）。
// 注意：/etc 下的普通配置文件不在其中，允许编辑（文件管理的核心场景）。
var blockedPrefixes = []string{"/proc", "/sys", "/dev", "/Plugin", "/status"}

// isAbsDisp 判断 slash 路径是否为绝对路径（Unix 以 / 开头；Windows 本地联调允许盘符路径）。
func isAbsDisp(disp string) bool {
	if strings.HasPrefix(disp, "/") {
		return true
	}
	return len(disp) >= 3 && disp[1] == ':' && disp[2] == '/' &&
		((disp[0] >= 'a' && disp[0] <= 'z') || (disp[0] >= 'A' && disp[0] <= 'Z'))
}

// isUnder 判断 slash 归一化路径 disp 是否等于 prefix 或位于其下。
func isUnder(disp, prefix string) bool {
	if prefix == "/" {
		return strings.HasPrefix(disp, "/")
	}
	return disp == prefix || strings.HasPrefix(disp, prefix+"/")
}

// checkMutation 判断对 disp（slash 归一化绝对路径）的写类操作是否被拒绝。
// op 取值为 write / mkdir / upload / rename / delete / archive / extract / chmod；
// 返回空串表示允许，否则为中文拒绝原因。
func checkMutation(op, disp string, extraBlocked []string, readOnly bool) string {
	if readOnly {
		return "插件处于只读模式，已禁止写入"
	}
	if disp == "" || !isAbsDisp(disp) {
		return "非法路径"
	}
	if strings.ContainsRune(disp, 0) {
		return "路径包含非法字符"
	}
	for _, p := range blockedPrefixes {
		if isUnder(disp, p) {
			return "系统区域受保护，禁止修改：" + p
		}
	}
	for _, p := range extraBlocked {
		if p != "" && isUnder(disp, p) {
			return "插件自身目录受保护，禁止修改"
		}
	}
	if (op == "delete" || op == "rename" || op == "chmod") && protectedTop[disp] {
		if op == "chmod" {
			return "系统目录受保护，禁止修改权限：" + disp
		}
		return "系统目录受保护，禁止删除或重命名：" + disp
	}
	return ""
}

// extraBlockedPaths 返回运行期需要额外保护的路径（插件包目录）。
func extraBlockedPaths(cfg Config) []string {
	var out []string
	if cfg.PkgDir != "" {
		if abs, err := filepath.Abs(cfg.PkgDir); err == nil {
			out = append(out, filepath.ToSlash(filepath.Clean(abs)))
		}
	}
	return out
}
