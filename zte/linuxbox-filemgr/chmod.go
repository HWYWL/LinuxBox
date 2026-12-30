package filemgr

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
)

const maxUnixMode = 0o7777

// parseModeValue 解析 chmod 请求里的 mode：接受 JSON 字符串（"644" / "0644" / "4755"）
// 或 JSON 数字（644），统一按八进制数字串解释，范围 0000–7777。
func parseModeValue(raw json.RawMessage) (uint32, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, false
	}
	if s[0] == '"' {
		var str string
		if err := json.Unmarshal(raw, &str); err != nil {
			return 0, false
		}
		s = str
	}
	s = strings.TrimSpace(s)
	if len(s) == 0 || len(s) > 4 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '7' {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil || v > maxUnixMode {
		return 0, false
	}
	return uint32(v), true
}

// unixToFileMode 把 POSIX 权限位（含 setuid/setgid/sticky）转换为 os.FileMode。
func unixToFileMode(mode uint32) os.FileMode {
	fm := os.FileMode(mode & 0o777)
	if mode&0o4000 != 0 {
		fm |= os.ModeSetuid
	}
	if mode&0o2000 != 0 {
		fm |= os.ModeSetgid
	}
	if mode&0o1000 != 0 {
		fm |= os.ModeSticky
	}
	return fm
}

// modeOctal 返回 4 位八进制权限串（如 0644、4755）。
func modeOctal(m os.FileMode) string {
	v := uint32(m.Perm())
	if m&os.ModeSetuid != 0 {
		v |= 0o4000
	}
	if m&os.ModeSetgid != 0 {
		v |= 0o2000
	}
	if m&os.ModeSticky != 0 {
		v |= 0o1000
	}
	return fmt.Sprintf("%04o", v)
}

func (s *Server) handleChmod(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string          `json:"path"`
		Mode json.RawMessage `json:"mode"`
	}
	if err := decodeJSON(w, r, &req, 16*1024); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "请求体不是合法 JSON")
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		writeErr(w, http.StatusBadRequest, "bad_path", "缺少 path 参数")
		return
	}
	local, disp, ok := normPath(req.Path)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_path", "非法路径")
		return
	}
	mode, okMode := parseModeValue(req.Mode)
	if !okMode {
		writeErr(w, http.StatusBadRequest, "bad_mode", "权限必须是 3–4 位八进制数字（如 644、0755）")
		return
	}
	if reason := checkMutation("chmod", disp, s.extra, s.cfg.ReadOnly); reason != "" {
		writeErr(w, http.StatusForbidden, "forbidden", reason)
		return
	}
	fi, err := os.Lstat(local)
	if err != nil {
		s.fsError(w, err)
		return
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		writeErr(w, http.StatusBadRequest, "unsupported", "不支持修改符号链接的权限")
		return
	}
	if err := os.Chmod(local, unixToFileMode(mode)); err != nil {
		s.fsError(w, err)
		return
	}
	// 回读实际权限：Windows 仅支持只读位，结果可能与请求不同。
	newFi, err := os.Lstat(local)
	if err != nil {
		s.fsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"path":  disp,
		"mode":  newFi.Mode().String(),
		"octal": modeOctal(newFi.Mode()),
	})
}
