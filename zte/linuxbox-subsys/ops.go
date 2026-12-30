package subsys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func badReq(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errBadRequest, fmt.Sprintf(format, args...))
}

// ---------- 子系统启停 ----------

// StartSubsystem 启动指定子系统并异步执行其自启项。
func (e *Engine) StartSubsystem(id string) (string, error) {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	s, err := e.getSub(id)
	if err != nil {
		return "", err
	}
	if e.isRunning(s) {
		return fmt.Sprintf("子系统「%s」已在运行", s.Name), nil
	}
	if err := e.startSub(context.Background(), s); err != nil {
		return "", err
	}
	e.triggerAutostart(s.ID)
	return fmt.Sprintf("已启动「%s」，IP：%s", s.Name, e.store.leaseGet(s.ID, "IP")), nil
}

// StopSubsystem 停止指定子系统（结束 netns 进程、卸载 rootfs、清理虚拟网络）。
func (e *Engine) StopSubsystem(id string) (string, error) {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	s, err := e.getSub(id)
	if err != nil {
		return "", err
	}
	e.signalKeepaliveStop(s.ID)
	e.stopSub(s)
	return fmt.Sprintf("已停止「%s」", s.Name), nil
}

// RestartSubsystem 重启指定子系统。
func (e *Engine) RestartSubsystem(id string) (string, error) {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	s, err := e.getSub(id)
	if err != nil {
		return "", err
	}
	e.signalKeepaliveStop(s.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := e.restartSub(ctx, s); err != nil {
		return "", err
	}
	e.triggerAutostart(s.ID)
	return fmt.Sprintf("已重启「%s」，IP：%s", s.Name, e.store.leaseGet(s.ID, "IP")), nil
}

// ---------- 多子系统管理 ----------

// AddSubsystem 新建一个空子系统配置（尚未安装系统，需再对其执行安装）。
func (e *Engine) AddSubsystem(rawName string) (*Sub, error) {
	name := strings.TrimSpace(rawName)
	if err := validSubName(name); err != nil {
		return nil, badReq("%s", err.Error())
	}
	e.regMu.Lock()
	defer e.regMu.Unlock()
	for _, s := range e.reg.Subsystems {
		if s.Name == name {
			return nil, badReq("子系统名称已存在：%s", name)
		}
	}
	base := slugID(name)
	id := base
	for n := 2; ; n++ {
		if findSub(e.reg, id) == nil && !(e.cfg.DataRoot == "" && id != defaultSubID && dirExists("/opt/linuxbox/"+id)) {
			break
		}
		if n > 40 {
			return nil, badReq("子系统数量已达上限")
		}
		id = fmt.Sprintf("%s%d", base, n)
	}
	used := map[string]bool{}
	for _, s := range e.reg.Subsystems {
		used[s.Namespace] = true
	}
	ns := normalizeNamespace("", id, used)
	dd := defaultDataDir(e.cfg, id)
	s := &Sub{
		ID: id, Name: name, DataDir: dd, Namespace: ns,
		Hostname: defaultHostname(name, id), Enabled: true,
	}
	if err := os.MkdirAll(dd, 0o755); err != nil {
		logf("创建数据目录 %s 失败: %v", dd, err)
	}
	e.reg.Subsystems = append(e.reg.Subsystems, s)
	if err := e.store.saveLocked(e.reg); err != nil {
		e.reg.Subsystems = e.reg.Subsystems[:len(e.reg.Subsystems)-1]
		return nil, err
	}
	logf("add subsystem: %s id=%s ns=%s dir=%s", name, id, ns, dd)
	return cloneSub(s), nil
}

// RenameSubsystem 修改子系统显示名称（若主机名仍跟随旧名称则一并更新）。
func (e *Engine) RenameSubsystem(id, rawName string) (*Sub, error) {
	name := strings.TrimSpace(rawName)
	if err := validSubName(name); err != nil {
		return nil, badReq("%s", err.Error())
	}
	e.opMu.Lock()
	defer e.opMu.Unlock()
	var oldName, oldHost string
	e.regMu.Lock()
	s := findSub(e.reg, id)
	if s == nil {
		e.regMu.Unlock()
		return nil, fmt.Errorf("%w: 找不到子系统 %s", errNotFound, id)
	}
	for _, x := range e.reg.Subsystems {
		if x.ID != id && x.Name == name {
			e.regMu.Unlock()
			return nil, badReq("子系统名称已存在：%s", name)
		}
	}
	oldName, oldHost = s.Name, s.Hostname
	s.Name = name
	if oldHost == oldName || oldHost == defaultHostname(oldName, s.ID) {
		s.Hostname = defaultHostname(name, s.ID)
	}
	if err := e.store.saveLocked(e.reg); err != nil {
		s.Name, s.Hostname = oldName, oldHost
		e.regMu.Unlock()
		return nil, err
	}
	out := cloneSub(s)
	e.regMu.Unlock()
	logf("rename subsystem: %s -> %s", oldName, name)
	if out.Hostname != oldHost {
		e.syncGuestHostname(out)
	}
	return out, nil
}

// safeRemoveDataDir 保守判断数据目录是否可被递归删除（防止误删系统目录）。
func safeRemoveDataDir(cfg Config, dd string) bool {
	c := path.Clean(strings.TrimSpace(dd))
	if !strings.HasPrefix(c, "/") || c == "/" {
		return false
	}
	switch c {
	case "/opt", "/opt/linuxbox", "/mnt", "/tmp", "/root", "/home", "/var", "/usr", "/etc", "/boot":
		return false
	}
	if cfg.DataRoot != "" && c != cfg.DataRoot && strings.HasPrefix(c, cfg.DataRoot+"/") {
		return true
	}
	if strings.HasPrefix(c, "/opt/linuxbox/") {
		return true
	}
	return strings.Contains(c, "/linuxbox/")
}

// RemoveSubsystem 删除子系统（唯一子系统不可删；运行中需先停止；data 可按 keepData 保留）。
func (e *Engine) RemoveSubsystem(id string, keepData bool) (string, error) {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	e.regMu.Lock()
	if len(e.reg.Subsystems) <= 1 {
		e.regMu.Unlock()
		return "", badReq("这是唯一的子系统，不能删除")
	}
	s := findSub(e.reg, id)
	if s == nil {
		e.regMu.Unlock()
		return "", fmt.Errorf("%w: 找不到子系统 %s", errNotFound, id)
	}
	snap := cloneSub(s)
	e.regMu.Unlock()

	if e.isRunning(snap) {
		return "", badReq("子系统「%s」正在运行：请先停止再删除", snap.Name)
	}
	e.signalKeepaliveStop(snap.ID)
	e.cleanupNet(snap)
	e.unmountRootfs(snap)
	removedData := false
	if !keepData {
		if safeRemoveDataDir(e.cfg, snap.DataDir) {
			if err := os.RemoveAll(snap.DataDir); err == nil {
				removedData = true
			} else {
				logf("删除数据目录 %s 失败: %v", snap.DataDir, err)
			}
		}
	}

	e.regMu.Lock()
	out := e.reg.Subsystems[:0]
	for _, x := range e.reg.Subsystems {
		if x.ID != snap.ID {
			out = append(out, x)
		}
	}
	e.reg.Subsystems = out
	err := e.store.saveLocked(e.reg)
	e.regMu.Unlock()
	if err != nil {
		return "", err
	}
	if snap.ID != defaultSubID {
		_ = os.RemoveAll(e.store.subRunDir(snap.ID))
	}
	e.dropSizeCache(snap.ID)
	e.signalKeepaliveStop(snap.ID)
	logf("remove subsystem: %s keepData=%v removedData=%v", snap.Name, keepData, removedData)
	if keepData {
		return fmt.Sprintf("已删除子系统「%s」的配置（保留数据目录 %s）", snap.Name, snap.DataDir), nil
	}
	if !removedData && dirExists(snap.DataDir) {
		return fmt.Sprintf("已删除子系统「%s」的配置（数据目录 %s 不在可清理范围，已保留）", snap.Name, snap.DataDir), nil
	}
	return fmt.Sprintf("已删除子系统「%s」及数据目录 %s", snap.Name, snap.DataDir), nil
}

// ---------- 网络模式 ----------

// SetNetwork 设置子系统网络模式：dhcp（清空覆盖）/ static / gateway；运行中立即生效。
func (e *Engine) SetNetwork(id, mode, ip, gw, dns string) (string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	switch mode {
	case "dhcp", "static", "gateway":
	default:
		return "", badReq("未知网络模式：%s（支持 dhcp / static / gateway）", mode)
	}
	e.opMu.Lock()
	defer e.opMu.Unlock()
	if _, err := e.getSub(id); err != nil {
		return "", err
	}
	switch mode {
	case "dhcp":
		s2, err := e.mutateSub(id, func(x *Sub) error {
			x.StaticIP, x.StaticGW, x.StaticDNS = "", "", ""
			x.GatewayOnly = false
			return nil
		})
		if err != nil {
			return "", err
		}
		if e.isRunning(s2) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(e.cfg.DHCPTimeout+15)*time.Second)
			defer cancel()
			if err := e.restartSub(ctx, s2); err != nil {
				return "", fmt.Errorf("已保存为 DHCP，但重新获取地址失败：%v", err)
			}
			e.triggerAutostart(s2.ID)
			return fmt.Sprintf("已切换为 DHCP，当前地址：%s", e.store.leaseGet(s2.ID, "IP")), nil
		}
		return "已切换为 DHCP（下次启动生效）", nil
	case "static":
		ipOnly, prefix, ok := parseStaticIP(ip)
		if !ok {
			return "", badReq("IP 地址格式错误：%s（如 192.168.1.100 或 192.168.1.100/24）", strings.TrimSpace(ip))
		}
		gw = strings.TrimSpace(gw)
		if gw != "" && !isValidIPv4(gw) {
			return "", badReq("网关格式错误：%s", gw)
		}
		dnsNorm, derr := validDNSList(dns)
		if derr != nil {
			return "", badReq("%s", derr.Error())
		}
		sip := fmt.Sprintf("%s/%d", ipOnly, prefix)
		s2, err := e.mutateSub(id, func(x *Sub) error {
			x.StaticIP, x.StaticGW, x.StaticDNS, x.GatewayOnly = sip, gw, dnsNorm, false
			return nil
		})
		if err != nil {
			return "", err
		}
		if e.isRunning(s2) {
			if !e.applyStaticLease(s2) {
				return "", fmt.Errorf("已保存静态地址 %s，但立即应用失败（将在下次启动生效）", sip)
			}
			return "静态地址已生效：" + sip, nil
		}
		return "已保存静态地址：" + sip + "（下次启动生效）", nil
	default: // gateway
		gw = strings.TrimSpace(gw)
		if !isValidIPv4(gw) {
			return "", badReq("网关格式错误：%s", gw)
		}
		dnsNorm, derr := validDNSList(dns)
		if derr != nil {
			return "", badReq("%s", derr.Error())
		}
		s2, err := e.mutateSub(id, func(x *Sub) error {
			x.StaticIP, x.StaticGW, x.StaticDNS, x.GatewayOnly = "", gw, dnsNorm, true
			return nil
		})
		if err != nil {
			return "", err
		}
		if e.isRunning(s2) {
			if !e.applyStaticLease(s2) {
				return "", fmt.Errorf("已保存网关 %s，但立即应用失败（将在下次启动生效）", gw)
			}
			return "仅网关模式已生效：网关 " + gw, nil
		}
		return "已保存仅网关模式：网关 " + gw + "（下次启动生效）", nil
	}
}

// ---------- 资源限制 ----------

// SetLimits 设置子系统内存（MB）与 CPU（%）上限，0 表示不限；运行中立即写入 cgroup。
func (e *Engine) SetLimits(id string, memMB, cpuPct int) (LimitsInfo, error) {
	if memMB < 0 || memMB > 65536 {
		return LimitsInfo{}, badReq("内存上限必须在 0–65536 MB 之间（0 表示不限）")
	}
	if cpuPct < 0 || cpuPct > 800 {
		return LimitsInfo{}, badReq("CPU 上限必须在 0–800%% 之间（0 表示不限）")
	}
	e.opMu.Lock()
	defer e.opMu.Unlock()
	s, err := e.mutateSub(id, func(x *Sub) error {
		x.MemLimitMB, x.CPULimitPct = memMB, cpuPct
		return nil
	})
	if err != nil {
		return LimitsInfo{}, err
	}
	if e.isRunning(s) {
		e.applyLimits(s)
	}
	return limitsInfo(s), nil
}

// ---------- 主机名 / root 密码 ----------

// SetHostname 修改子系统主机名（写入 etc/hostname 与 etc/hosts；运行中重启 sshd 应用）。
func (e *Engine) SetHostname(id, host string) (string, error) {
	h := strings.TrimSpace(host)
	if h == "" {
		return "", badReq("主机名不能为空")
	}
	if len(h) > 63 {
		return "", badReq("主机名最多 63 个字符")
	}
	if !validHostname(h) {
		return "", badReq("主机名只能包含字母、数字、点、短横线和下划线，且不能以 - 或 . 开头")
	}
	e.opMu.Lock()
	defer e.opMu.Unlock()
	s, err := e.mutateSub(id, func(x *Sub) error {
		x.Hostname = h
		return nil
	})
	if err != nil {
		return "", err
	}
	e.syncGuestHostname(s)
	if e.isRunning(s) && isExecutable(filepath.Join(s.DataDir, "rootfs", "usr/sbin", "sshd")) {
		rootfs := filepath.Join(s.DataDir, "rootfs")
		if pid := atoiDefault(readTrim(filepath.Join(rootfs, "run", "sshd.pid")), 0); pid > 1 {
			termPid(pid)
			time.Sleep(700 * time.Millisecond)
			killPid(pid)
		}
		_ = os.Remove(filepath.Join(rootfs, "run", "sshd.pid"))
		if e.startSshd(s) {
			e.applyLimits(s)
		}
	}
	return "主机名已更新为：" + h, nil
}

// setGuestPassword 通过子系统内的 chpasswd 设置 root 密码（不在宿主留下明文）。
func setGuestPassword(rootfs, pw string) bool {
	if _, err := os.Stat(filepath.Join(rootfs, "etc", "shadow")); err != nil {
		return false
	}
	cp := ""
	for _, c := range []string{"/usr/sbin/chpasswd", "/usr/bin/chpasswd"} {
		if isExecutable(filepath.Join(rootfs, c)) {
			cp = c
			break
		}
	}
	if cp == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "chroot", rootfs, cp)
	cmd.Stdin = strings.NewReader("root:" + pw + "\n")
	if _, err := cmd.CombinedOutput(); err != nil {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(rootfs, "etc", "shadow"))
	if err != nil {
		return false
	}
	for _, ln := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(ln, "root:") {
			rest := ln[len("root:"):]
			return rest != "" && rest[0] != '!' && rest[0] != '*'
		}
	}
	return false
}

// SetPassword 修改子系统 root 密码并标记为自定义密码。
func (e *Engine) SetPassword(id, pw string) (string, error) {
	if len(pw) < 4 {
		return "", badReq("密码至少 4 位")
	}
	if len(pw) > 64 {
		return "", badReq("密码最长 64 位")
	}
	if strings.ContainsAny(pw, ":\n\r") {
		return "", badReq("密码不能包含冒号或换行")
	}
	e.opMu.Lock()
	defer e.opMu.Unlock()
	s, err := e.getSub(id)
	if err != nil {
		return "", err
	}
	rootfs := filepath.Join(s.DataDir, "rootfs")
	if !isExecutable(filepath.Join(rootfs, "bin", "sh")) {
		return "", badReq("子系统尚未安装系统，无法设置密码")
	}
	if !setGuestPassword(rootfs, pw) {
		return "", errors.New("设置 root 密码失败（密码可能包含不支持的字符）")
	}
	if _, err := e.mutateSub(id, func(x *Sub) error {
		x.CustomPassword = true
		return nil
	}); err != nil {
		return "", err
	}
	msg := "root 密码已更新"
	if e.isRunning(s) {
		if ip := e.store.leaseGet(s.ID, "IP"); ip != "" {
			msg += "，SSH 登录：ssh root@" + ip
		}
	}
	return msg, nil
}

// ---------- 子系统日志 ----------

// LogSource 是可查看的日志源。
type LogSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func isTextFile(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 1024)
	n, _ := f.Read(buf)
	if n == 0 {
		return true
	}
	return !bytes.Contains(buf[:n], []byte{0})
}

// tailText 返回最后 n 行（带行尾换行；与原版 tail -n 一致）。
func tailText(s string, n int) string {
	if s == "" {
		return ""
	}
	if n <= 0 {
		n = 200
	}
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	var b strings.Builder
	for _, ln := range lines {
		b.WriteString(strings.TrimRight(ln, "\r"))
		b.WriteByte('\n')
	}
	return b.String()
}

// ListLogSources 列出某子系统可查看的日志源。
func (e *Engine) ListLogSources(id string) ([]LogSource, error) {
	s, err := e.getSub(id)
	if err != nil {
		return nil, err
	}
	out := []LogSource{
		{ID: "linuxbox", Name: "LinuxBox 宿主日志（启动 / SSH / 网络）"},
		{ID: "kernel", Name: "内核日志（dmesg）"},
	}
	logDir := filepath.Join(s.DataDir, "rootfs", "var", "log")
	ents, err := os.ReadDir(logDir)
	if err != nil {
		return out, nil
	}
	var names []string
	for _, de := range ents {
		n := de.Name()
		if de.IsDir() {
			continue
		}
		low := strings.ToLower(n)
		if low == "readme" || low == "btmp" || low == "wtmp" || low == "lastlog" ||
			strings.HasSuffix(low, ".gz") || strings.HasSuffix(low, ".xz") || strings.HasSuffix(low, ".bz2") {
			continue
		}
		if !isTextFile(filepath.Join(logDir, n)) {
			continue
		}
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, LogSource{ID: n, Name: "/var/log/" + n})
	}
	return out, nil
}

// ReadLog 读取某日志源末尾 lines 行。
func (e *Engine) ReadLog(id, src string, lines int) (string, error) {
	s, err := e.getSub(id)
	if err != nil {
		return "", err
	}
	if lines <= 0 {
		lines = 200
	}
	if lines > 2000 {
		lines = 2000
	}
	src = strings.TrimSpace(src)
	if src == "" {
		return "", badReq("缺少日志源")
	}
	switch src {
	case "linuxbox":
		if !hasCmd("logread") {
			return "", nil
		}
		out, _ := runCmd(context.Background(), 10*time.Second, "logread", "-e", "linuxbox")
		return tailText(out, lines), nil
	case "kernel":
		out, _ := runCmd(context.Background(), 10*time.Second, "dmesg")
		return tailText(out, lines), nil
	}
	if strings.Contains(src, "..") || strings.ContainsAny(src, "\x00") {
		return "", badReq("非法日志文件名")
	}
	rootfs := filepath.Join(s.DataDir, "rootfs")
	var full string
	if strings.HasPrefix(src, "/") {
		clean := path.Clean(src)
		full = filepath.Join(rootfs, filepath.FromSlash(clean))
	} else {
		if strings.ContainsAny(src, `/\`) {
			return "", badReq("非法日志文件名")
		}
		full = filepath.Join(rootfs, "var", "log", src)
	}
	base := filepath.Clean(rootfs)
	if full != base && !strings.HasPrefix(full, base+string(os.PathSeparator)) {
		return "", badReq("非法日志文件名")
	}
	if !fileExists(full) {
		return "", badReq("日志不存在：%s", src)
	}
	if !isTextFile(full) {
		return "", badReq("该文件不是文本日志：%s", src)
	}
	const maxRead = 4 << 20
	st, err := os.Stat(full)
	if err != nil {
		return "", err
	}
	f, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st.Size() > maxRead {
		_, _ = f.Seek(st.Size()-maxRead, 0)
	}
	buf := make([]byte, maxRead+1)
	n, _ := f.Read(buf)
	return tailText(string(buf[:n]), lines), nil
}

// ---------- 快照备份 / 恢复 ----------

// BackupItem 是一条备份记录。
type BackupItem struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	MTime   string `json:"mtime"`
	ModTime int64  `json:"mod_ts"`
}

var backupExcludes = []string{
	"./proc", "./sys", "./dev", "./run", "./tmp", "./var/cache",
	"./var/lib/apt/lists", "./var/lib/dnf", "./var/lib/pacman/sync",
}

func backupsDirOf(s *Sub) string { return filepath.Join(s.DataDir, "backups") }

func validBackupName(n string, forNew bool) error {
	if n == "" || n == "." || n == ".." || len(n) > 128 || strings.ContainsAny(n, `/\`) || strings.Contains(n, "..") {
		return badReq("非法备份文件名")
	}
	if forNew {
		for _, r := range n {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' || r == ' ') {
				return badReq("备份文件名只能包含字母、数字、. _ - 和空格：%s", n)
			}
		}
	}
	if !strings.HasSuffix(n, ".tar.gz") && !strings.HasSuffix(n, ".tgz") {
		return badReq("备份文件名必须以 .tar.gz 结尾：%s", n)
	}
	return nil
}

// ListBackups 列出某子系统数据目录下的备份文件（按修改时间倒序）。
func (e *Engine) ListBackups(id string) ([]BackupItem, error) {
	s, err := e.getSub(id)
	if err != nil {
		return nil, err
	}
	out := []BackupItem{}
	ents, err := os.ReadDir(backupsDirOf(s))
	if err != nil {
		return out, nil
	}
	for _, de := range ents {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".tar.gz") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		out = append(out, BackupItem{
			Name: de.Name(), Size: info.Size(),
			MTime: info.ModTime().Format("2006-01-02 15:04"), ModTime: info.ModTime().Unix(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime > out[j].ModTime })
	return out, nil
}

// runTar 在指定工作目录执行宿主 tar 命令（bounded 超时，输出合并）。
func runTar(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tar", args...)
	cmd.Dir = dir
	setProcGroup(cmd)
	var buf bytes.Buffer
	cmd.Stdout = &limitedBuffer{buf: &buf, max: 1 << 20}
	cmd.Stderr = &limitedBuffer{buf: &buf, max: 1 << 20}
	cmd.Cancel = func() error {
		termGroup(cmd)
		go func() {
			time.Sleep(1500 * time.Millisecond)
			killGroup(cmd)
		}()
		return nil
	}
	cmd.WaitDelay = 4 * time.Second
	err := cmd.Run()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return buf.String(), fmt.Errorf("tar 执行超时")
		}
		return buf.String(), fmt.Errorf("%v: %s", err, lastLine(buf.String()))
	}
	return buf.String(), nil
}

// CreateBackup 把子系统 rootfs 打包为 dataDir/backups/<name>.tar.gz（需子系统正在运行）。
func (e *Engine) CreateBackup(id, rawName string) (BackupItem, error) {
	name := strings.TrimSpace(rawName)
	if name == "" {
		name = "backup-" + time.Now().Format("20060102-150405") + ".tar.gz"
	} else if !strings.HasSuffix(name, ".tar.gz") && !strings.HasSuffix(name, ".tgz") {
		name += ".tar.gz"
	}
	if err := validBackupName(name, true); err != nil {
		return BackupItem{}, err
	}
	e.opMu.Lock()
	defer e.opMu.Unlock()
	s, err := e.getSub(id)
	if err != nil {
		return BackupItem{}, err
	}
	rootfs := filepath.Join(s.DataDir, "rootfs")
	if !isExecutable(filepath.Join(rootfs, "bin", "sh")) {
		return BackupItem{}, badReq("未安装子系统，请先安装再备份")
	}
	if !e.isRunning(s) {
		return BackupItem{}, badReq("子系统未运行，请先启动再备份（避免文件读写不一致）")
	}
	bdir := backupsDirOf(s)
	if err := os.MkdirAll(bdir, 0o755); err != nil {
		return BackupItem{}, fmt.Errorf("无法创建备份目录：%v", err)
	}
	out := filepath.Join(bdir, name)
	if fileExists(out) {
		return BackupItem{}, badReq("目标备份已存在：%s", name)
	}
	runDir := e.store.subRunDir(s.ID)
	_ = os.MkdirAll(runDir, 0o755)
	exc := filepath.Join(runDir, "backup.exclude")
	if err := os.WriteFile(exc, []byte(strings.Join(backupExcludes, "\n")+"\n"), 0o644); err != nil {
		return BackupItem{}, err
	}
	defer os.Remove(exc)
	tmp := out + ".part"
	ctx := context.Background()
	if _, err := runTar(ctx, rootfs, 20*time.Minute, "-czf", tmp, "-X", exc, "./"); err != nil {
		_ = os.Remove(tmp)
		return BackupItem{}, fmt.Errorf("备份失败：%v", err)
	}
	if err := os.Rename(tmp, out); err != nil {
		_ = os.Remove(tmp)
		return BackupItem{}, fmt.Errorf("无法写入备份文件：%v", err)
	}
	_ = os.Chmod(out, 0o600)
	st, _ := os.Stat(out)
	item := BackupItem{Name: name, MTime: time.Now().Format("2006-01-02 15:04"), ModTime: time.Now().Unix()}
	if st != nil {
		item.Size = st.Size()
		item.ModTime = st.ModTime().Unix()
		item.MTime = st.ModTime().Format("2006-01-02 15:04")
	}
	logf("backup created: %s (%d B)", name, item.Size)
	return item, nil
}

// RestoreBackup 从备份恢复 rootfs（先解包到临时目录并校验 /bin/sh，再原子替换，失败回滚）。
func (e *Engine) RestoreBackup(id, name string, force bool) (string, error) {
	name = strings.TrimSpace(name)
	if err := validBackupName(name, false); err != nil {
		return "", err
	}
	e.opMu.Lock()
	defer e.opMu.Unlock()
	s, err := e.getSub(id)
	if err != nil {
		return "", err
	}
	rootfs := filepath.Join(s.DataDir, "rootfs")
	if !isExecutable(filepath.Join(rootfs, "bin", "sh")) {
		return "", badReq("未安装子系统，请先安装再恢复")
	}
	file := filepath.Join(backupsDirOf(s), name)
	if !fileExists(file) {
		return "", fmt.Errorf("%w: 备份文件不存在：%s", errNotFound, name)
	}
	ctx := context.Background()
	if _, err := runTar(ctx, "", 3*time.Minute, "-tzf", file); err != nil {
		return "", badReq("不是有效的 tar.gz 备份文件：%s", name)
	}
	wasRunning := e.isRunning(s)
	if wasRunning {
		if !force {
			return "", badReq("子系统正在运行：请先停止（或选择自动停止后恢复）")
		}
		e.signalKeepaliveStop(s.ID)
		e.stopSub(s)
	} else {
		e.signalKeepaliveStop(s.ID)
		e.unmountRootfs(s)
	}
	newDir := rootfs + ".lbxnew"
	oldDir := rootfs + ".lbxold"
	_ = os.RemoveAll(newDir)
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		return "", fmt.Errorf("无法创建恢复目录：%v", err)
	}
	if _, err := runTar(ctx, "", 20*time.Minute, "-xzf", file, "-C", newDir); err != nil {
		_ = os.RemoveAll(newDir)
		return "", fmt.Errorf("解包失败：%v", err)
	}
	if !isExecutable(filepath.Join(newDir, "bin", "sh")) {
		_ = os.RemoveAll(newDir)
		return "", badReq("备份文件中没有可用的 /bin/sh，拒绝恢复")
	}
	_ = os.RemoveAll(oldDir)
	if err := os.Rename(rootfs, oldDir); err != nil {
		_ = os.RemoveAll(newDir)
		return "", fmt.Errorf("恢复失败：无法切换根目录：%v", err)
	}
	if err := os.Rename(newDir, rootfs); err != nil {
		_ = os.Rename(oldDir, rootfs)
		_ = os.RemoveAll(newDir)
		return "", errors.New("恢复失败：无法替换根文件系统，已回滚")
	}
	_ = os.RemoveAll(oldDir)
	e.dropSizeCache(s.ID)

	// 按恢复后的 rootfs 重新识别系统信息
	inst := detectInstalled(rootfs, s.Family)
	if inst.Installed {
		_, _ = e.mutateSub(s.ID, func(x *Sub) error {
			if inst.OS != "" {
				x.OS = inst.OS
			}
			if inst.Ver != "" {
				x.Ver = inst.Ver
			}
			return nil
		})
	}
	logf("restored from %s", name)
	msg := "已从备份恢复：" + name
	if wasRunning {
		ctx2, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		if err := e.startSub(ctx2, s); err != nil {
			return "", fmt.Errorf("已恢复备份，但重新启动子系统失败：%v", err)
		}
		e.triggerAutostart(s.ID)
		msg += "（子系统已重新启动）"
	}
	return msg, nil
}

// DeleteBackups 删除指定备份文件（仅允许 backups/ 下的 .tar.gz 文件名）。
func (e *Engine) DeleteBackups(id string, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, badReq("缺少备份文件名")
	}
	e.opMu.Lock()
	defer e.opMu.Unlock()
	s, err := e.getSub(id)
	if err != nil {
		return nil, err
	}
	var done []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		if err := validBackupName(n, false); err != nil {
			return done, err
		}
		p := filepath.Join(backupsDirOf(s), n)
		if !fileExists(p) {
			return done, fmt.Errorf("%w: 备份不存在：%s", errNotFound, n)
		}
		if err := os.Remove(p); err != nil {
			return done, fmt.Errorf("删除失败：%s（%v）", n, err)
		}
		done = append(done, n)
	}
	return done, nil
}

// RenameBackup 重命名备份文件（不覆盖已有备份）。
func (e *Engine) RenameBackup(id, oldName, newName string) (string, error) {
	oldName, newName = strings.TrimSpace(oldName), strings.TrimSpace(newName)
	if err := validBackupName(oldName, false); err != nil {
		return "", err
	}
	if err := validBackupName(newName, true); err != nil {
		return "", err
	}
	e.opMu.Lock()
	defer e.opMu.Unlock()
	s, err := e.getSub(id)
	if err != nil {
		return "", err
	}
	bdir := backupsDirOf(s)
	if !fileExists(filepath.Join(bdir, oldName)) {
		return "", fmt.Errorf("%w: 备份不存在：%s", errNotFound, oldName)
	}
	if oldName == newName {
		return "OK " + newName, nil
	}
	if fileExists(filepath.Join(bdir, newName)) {
		return "", badReq("目标备份已存在：%s", newName)
	}
	if err := os.Rename(filepath.Join(bdir, oldName), filepath.Join(bdir, newName)); err != nil {
		return "", fmt.Errorf("重命名失败：%s -> %s", oldName, newName)
	}
	return fmt.Sprintf("已重命名：%s → %s", oldName, newName), nil
}
