package subsys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// runCmd 执行宿主命令并返回合并输出（带超时；超时/取消时杀掉整个进程组）。
func runCmd(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	return runCmdStream(ctx, timeout, nil, name, args...)
}

// runCmdStream 执行宿主命令，输出写入 out（可为 nil），返回合并文本（有上限）。
func runCmdStream(ctx context.Context, timeout time.Duration, out io.Writer, name string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	setProcGroup(cmd)
	var buf bytes.Buffer
	writers := []io.Writer{&limitedBuffer{buf: &buf, max: 4 << 20}}
	if out != nil {
		writers = append(writers, out)
	}
	mw := io.MultiWriter(writers...)
	cmd.Stdout = mw
	cmd.Stderr = mw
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
			return buf.String(), fmt.Errorf("%s 执行超时", name)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return buf.String(), ctx.Err()
		}
		return buf.String(), fmt.Errorf("%s: %v: %s", name, err, lastLine(buf.String()))
	}
	return buf.String(), nil
}

// limitedBuffer 防止个别命令输出过大撑爆内存。
type limitedBuffer struct {
	buf *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len() < l.max {
		remain := l.max - l.buf.Len()
		if len(p) > remain {
			p = p[:remain]
		}
		_, _ = l.buf.Write(p)
	}
	return len(p), nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

// netnsExists 判断网络命名空间是否存在。
func netnsExists(ns string) bool {
	out, err := runCmd(context.Background(), 5*time.Second, "ip", "netns", "list")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && f[0] == ns {
			return true
		}
	}
	return false
}

func linkExists(name string) bool {
	_, err := runCmd(context.Background(), 5*time.Second, "ip", "link", "show", "dev", name)
	return err == nil
}

// ipFullOK 判断宿主 ip 是否为支持 netns 的 iproute2（对应原版 ip_ok）。
func ipFullOK() bool {
	out, err := runCmd(context.Background(), 5*time.Second, "ip", "-V")
	if err != nil || !strings.Contains(out, "iproute2") {
		return false
	}
	_, err = runCmd(context.Background(), 5*time.Second, "ip", "netns", "list")
	return err == nil
}

// vethOK 检测内核是否支持 veth（必要时 modprobe）。
// 探测使用带 pid 的临时网卡名并在成功后删除，避免与遗留的 lbchk0/lbchk1 等探测网卡重名。
func vethOK() bool {
	pid := os.Getpid() % 100000
	a := fmt.Sprintf("lbck%d0", pid)
	b := fmt.Sprintf("lbck%d1", pid)
	add := func() bool {
		if _, err := runCmd(context.Background(), 5*time.Second, "ip", "link", "add", a, "type", "veth", "peer", "name", b); err == nil {
			return true
		}
		// 同名残留（极少见）时先清理再重试一次
		_, _ = runCmd(context.Background(), 5*time.Second, "ip", "link", "del", a)
		_, _ = runCmd(context.Background(), 5*time.Second, "ip", "link", "del", b)
		_, err := runCmd(context.Background(), 5*time.Second, "ip", "link", "add", a, "type", "veth", "peer", "name", b)
		return err == nil
	}
	ok := add()
	if !ok {
		_, _ = runCmd(context.Background(), 5*time.Second, "modprobe", "veth")
		ok = add()
	}
	if ok {
		_, _ = runCmd(context.Background(), 5*time.Second, "ip", "link", "del", a)
	}
	return ok
}

// deriveMAC 由网桥 MAC 派生稳定的子系统 MAC（默认子系统 02:4c:42:xx:xx:xx；其余按命名空间哈希第三段）。
func deriveMAC(ns, id, lanIf string) string {
	base := readTrim("/sys/class/net/" + lanIf + "/address")
	suffix := "01:00:01"
	if parts := strings.Split(base, ":"); len(parts) == 6 {
		suffix = parts[0] + ":" + parts[1] + ":" + parts[2]
	}
	if id == defaultSubID || ns == "" || ns == "linuxbox" || ns == "lb-linux" {
		return "02:4c:42:" + suffix
	}
	first := fmt.Sprintf("%02x", crc32.ChecksumIEEE([]byte(ns))%62+1)
	return "02:4c:" + first + ":" + suffix
}

// ensureMAC 在子系统未配置 MAC 时派生并写回配置。
func (e *Engine) ensureMAC(s *Sub) string {
	if s.MAC != "" {
		return s.MAC
	}
	s.MAC = deriveMAC(s.Namespace, s.ID, e.cfg.LanIf)
	return s.MAC
}

// isValidIPv4 校验点分十进制 IPv4。
func isValidIPv4(s string) bool {
	if s == "" || strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") || strings.Contains(s, "..") {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for i, p := range parts {
		if p == "" {
			return false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return false
		}
		if i == 0 && n < 1 {
			return false
		}
	}
	return true
}

// validDNSList 校验逗号/空格分隔的 IPv4 DNS 列表，返回规范化后的值。
func validDNSList(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	var out []string
	for _, d := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		if !isValidIPv4(d) {
			return "", fmt.Errorf("DNS 格式错误: %s", d)
		}
		out = append(out, d)
	}
	return strings.Join(out, ","), nil
}

// parseStaticIP 解析 "a.b.c.d" 或 "a.b.c.d/nn"，返回 IP、前缀与是否合法。
func parseStaticIP(s string) (ip string, prefix int, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", 0, false
	}
	ip, prefix = s, 24
	if i := strings.IndexByte(s, '/'); i >= 0 {
		ip = s[:i]
		p, err := strconv.Atoi(s[i+1:])
		if err != nil || p < 1 || p > 32 {
			return "", 0, false
		}
		prefix = p
	}
	if !isValidIPv4(ip) {
		return "", 0, false
	}
	return ip, prefix, true
}

// procCmdlines 返回 /proc/<pid>/cmdline 的 argv 列表（仅 Linux；其他平台返回空）。
func procArgv(pid int) []string {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil || len(b) == 0 {
		return nil
	}
	raw := bytes.Split(bytes.TrimRight(b, "\x00"), []byte{0})
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		out = append(out, string(x))
	}
	return out
}

func findPids(match func(argv []string) bool) []int {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []int
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		argv := procArgv(pid)
		if len(argv) > 0 && match(argv) {
			out = append(out, pid)
		}
	}
	return out
}

// killNsProcs 结束网络命名空间内全部进程（先 TERM，最多等 5 秒，再 KILL）。
func (e *Engine) killNsProcs(s *Sub) {
	if !netnsExists(s.Namespace) {
		return
	}
	out, err := runCmd(context.Background(), 5*time.Second, "ip", "netns", "pids", s.Namespace)
	if err != nil {
		return
	}
	pids := parsePidList(out)
	if len(pids) == 0 {
		return
	}
	for _, p := range pids {
		termPid(p)
	}
	for i := 0; i < 5; i++ {
		time.Sleep(time.Second)
		o, _ := runCmd(context.Background(), 5*time.Second, "ip", "netns", "pids", s.Namespace)
		if len(parsePidList(o)) == 0 {
			return
		}
	}
	for _, p := range parsePidList(out) {
		killPid(p)
	}
	time.Sleep(time.Second)
}

func parsePidList(out string) []int {
	var pids []int
	for _, f := range strings.Fields(out) {
		if n, err := strconv.Atoi(f); err == nil && n > 0 {
			pids = append(pids, n)
		}
	}
	return pids
}

// cleanupNet 清理某子系统的虚拟网络：netns 进程、udhcpc、host veth、netns 与租约。
func (e *Engine) cleanupNet(s *Sub) {
	e.killNsProcs(s)
	guest := guestIfOf(s)
	for _, pid := range findPids(func(argv []string) bool {
		if len(argv) == 0 || filepath.Base(argv[0]) != "udhcpc" {
			return false
		}
		for i, a := range argv {
			if a == "-i" && i+1 < len(argv) && argv[i+1] == guest {
				return true
			}
		}
		return false
	}) {
		termPid(pid)
	}
	runDir := e.store.subRunDir(s.ID)
	if b, err := os.ReadFile(filepath.Join(runDir, "udhcpc.pid")); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 1 {
			// 只结束命令行确实是 udhcpc 的进程，避免 PID 复用时误杀
			argv := procArgv(pid)
			if len(argv) > 0 && strings.Contains(filepath.Base(argv[0]), "udhcpc") {
				termPid(pid)
			}
		}
	}
	_, _ = runCmd(context.Background(), 5*time.Second, "ip", "link", "del", "dev", hostIfOf(s))
	_, _ = runCmd(context.Background(), 5*time.Second, "ip", "netns", "del", s.Namespace)
	_ = os.Remove("/var/run/netns/" + s.Namespace)
	for _, f := range []string{"udhcpc.pid", "sshd.pid", "lease"} {
		_ = os.Remove(filepath.Join(runDir, f))
	}
}

// writeResolvConf 写入子系统 /etc/resolv.conf（644，保证 apt 沙箱用户可读）。
func writeResolvConf(rootfs, dns string) {
	etc := filepath.Join(rootfs, "etc")
	if st, err := os.Stat(etc); err != nil || !st.IsDir() {
		return
	}
	var b strings.Builder
	for _, d := range strings.FieldsFunc(dns, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		b.WriteString("nameserver " + d + "\n")
	}
	tmp := filepath.Join(etc, "resolv.conf.tmp")
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return
	}
	_ = os.Chmod(tmp, 0o644)
	_ = os.Rename(tmp, filepath.Join(etc, "resolv.conf"))
}

// applyStaticLease 应用静态 IP / 仅覆盖网关模式（对应原版 apply_lease_ip）。
func (e *Engine) applyStaticLease(s *Sub) bool {
	if s.StaticIP == "" && !s.GatewayOnly {
		return false
	}
	if !netnsExists(s.Namespace) {
		return false
	}
	guest := guestIfOf(s)
	curIP, curPrefix := e.store.leaseGet(s.ID, "IP"), atoiDefault(e.store.leaseGet(s.ID, "PREFIX"), 24)
	gw, dns := s.StaticGW, s.StaticDNS
	if s.StaticIP != "" {
		ip, prefix, ok := parseStaticIP(s.StaticIP)
		if !ok {
			logf("applyStaticLease: bad ip %s", s.StaticIP)
			return false
		}
		curIP, curPrefix = ip, prefix
		if gw != "" && !isValidIPv4(gw) {
			gw = ""
		}
		_, _ = runCmd(context.Background(), 5*time.Second, "ip", "netns", "exec", s.Namespace, "ip", "addr", "flush", "dev", guest)
		if _, err := runCmd(context.Background(), 5*time.Second, "ip", "netns", "exec", s.Namespace, "ip", "addr", "add", fmt.Sprintf("%s/%d", curIP, curPrefix), "dev", guest); err != nil {
			logf("applyStaticLease: ip addr add failed: %v", err)
			return false
		}
	}
	if gw != "" {
		_, _ = runCmd(context.Background(), 5*time.Second, "ip", "netns", "exec", s.Namespace, "ip", "route", "replace", "default", "via", gw, "dev", guest)
	} else {
		gw = e.store.leaseGet(s.ID, "ROUTER")
	}
	if dns == "" {
		dns = e.store.leaseGet(s.ID, "DNS")
	}
	mac := e.store.leaseGet(s.ID, "MAC")
	if mac == "" {
		mac = s.MAC
	}
	kv := map[string]string{
		"IP": curIP, "PREFIX": strconv.Itoa(curPrefix), "ROUTER": gw, "DNS": dns,
		"SUBNET": "", "MAC": mac, "TIME": strconv.FormatInt(time.Now().Unix(), 10),
	}
	_ = writeKVFile(filepath.Join(e.store.subRunDir(s.ID), "lease"), kv, 0o644)
	writeResolvConf(filepath.Join(s.DataDir, "rootfs"), dns)
	logf("network override applied: ip=%s/%d gw=%s dns=%s", curIP, curPrefix, gw, dns)
	return true
}

// syncGuestHostname 把子系统主机名写入 etc/hostname 与 etc/hosts（127.0.1.1）。
func (e *Engine) syncGuestHostname(s *Sub) {
	etc := filepath.Join(s.DataDir, "rootfs", "etc")
	if st, err := os.Stat(etc); err != nil || !st.IsDir() {
		return
	}
	if err := os.WriteFile(filepath.Join(etc, "hostname"), []byte(s.Hostname+"\n"), 0o644); err == nil {
		_ = os.Chmod(filepath.Join(etc, "hostname"), 0o644)
	}
	hp := filepath.Join(etc, "hosts")
	raw, err := os.ReadFile(hp)
	var lines []string
	if err == nil {
		lines = strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	}
	found := false
	for i, ln := range lines {
		if strings.HasPrefix(ln, "127.0.1.1 ") || ln == "127.0.1.1" {
			lines[i] = "127.0.1.1 " + s.Hostname
			found = true
		}
	}
	if !found {
		lines = append(lines, "127.0.1.1 "+s.Hostname)
	}
	_ = os.WriteFile(hp, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

// isRunning 判断子系统是否在运行（命名空间存在 + host 侧 veth 在 + 有租约 IP）。
func (e *Engine) isRunning(s *Sub) bool {
	return netnsExists(s.Namespace) && linkExists(hostIfOf(s)) && e.store.leaseGet(s.ID, "IP") != ""
}

func isExecutable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// mountRootfs 挂载子系统根文件系统（自 bind + proc/sys/dev/devpts；每次启动重建）。
func (e *Engine) mountRootfs(s *Sub) error {
	e.unmountRootfs(s)
	rootfs := filepath.Join(s.DataDir, "rootfs")
	runDir := e.store.subRunDir(s.ID)
	for _, d := range []string{"proc", "sys", "dev", "dev/pts", "dev/shm", "run", "tmp"} {
		if err := os.MkdirAll(filepath.Join(rootfs, d), 0o755); err != nil {
			return err
		}
	}
	ctx := context.Background()
	if _, err := runCmd(ctx, 15*time.Second, "mount", "--bind", rootfs, rootfs); err == nil {
		_ = os.WriteFile(filepath.Join(runDir, "rootfs.bind"), []byte("1\n"), 0o644)
	} else {
		_ = os.Remove(filepath.Join(runDir, "rootfs.bind"))
	}
	if _, err := runCmd(ctx, 15*time.Second, "mount", "-t", "proc", "proc", filepath.Join(rootfs, "proc")); err != nil {
		return err
	}
	if _, err := runCmd(ctx, 15*time.Second, "mount", "-t", "sysfs", "sysfs", filepath.Join(rootfs, "sys")); err != nil {
		return err
	}
	if _, err := runCmd(ctx, 15*time.Second, "mount", "-t", "tmpfs", "-o", "mode=755,size=16m", "tmpfs", filepath.Join(rootfs, "dev")); err != nil {
		return err
	}
	_ = os.MkdirAll(filepath.Join(rootfs, "dev/pts"), 0o755)
	_ = os.MkdirAll(filepath.Join(rootfs, "dev/shm"), 0o755)
	type node struct {
		name string
		ma   uint32
		mi   uint32
		mode os.FileMode
	}
	for _, n := range []node{
		{"null", 1, 3, 0o666}, {"zero", 1, 5, 0o666}, {"full", 1, 7, 0o666},
		{"random", 1, 8, 0o666}, {"urandom", 1, 9, 0o666}, {"tty", 5, 0, 0o666}, {"console", 5, 1, 0o600},
	} {
		_ = mkChar(filepath.Join(rootfs, "dev", n.name), n.mode, n.ma, n.mi)
	}
	for link, target := range map[string]string{
		"fd": "/proc/self/fd", "stdin": "/proc/self/fd/0", "stdout": "/proc/self/fd/1",
		"stderr": "/proc/self/fd/2", "ptmx": "pts/ptmx",
	} {
		p := filepath.Join(rootfs, "dev", link)
		_ = os.Remove(p)
		_ = os.Symlink(target, p)
	}
	if _, err := runCmd(ctx, 15*time.Second, "mount", "--bind", "/dev/pts", filepath.Join(rootfs, "dev/pts")); err != nil {
		e.unmountRootfs(s)
		return err
	}
	// 挂载自检：设备节点可见、/proc 可读、/sys 已挂
	okDev := func(name string) bool {
		st, err := os.Stat(filepath.Join(rootfs, "dev", name))
		return err == nil && st.Mode()&os.ModeDevice != 0
	}
	if !okDev("null") || !okDev("urandom") {
		e.unmountRootfs(s)
		return errors.New("dev 设备节点未生效")
	}
	if _, err := os.Stat(filepath.Join(rootfs, "proc/self/mounts")); err != nil {
		e.unmountRootfs(s)
		return errors.New("proc 未挂载")
	}
	if st, err := os.Stat(filepath.Join(rootfs, "sys/class")); err != nil || !st.IsDir() {
		e.unmountRootfs(s)
		return errors.New("sys 未挂载")
	}
	return nil
}

// umountPath 尽力卸载挂载点（含重复挂载），最多 8 次。
func umountPath(mp string) bool {
	if !mountedAt(mp) {
		return true
	}
	for i := 0; i < 8; i++ {
		if !mountedAt(mp) {
			return true
		}
		if _, err := runCmd(context.Background(), 10*time.Second, "umount", mp); err != nil {
			if _, err2 := runCmd(context.Background(), 10*time.Second, "umount", "-l", mp); err2 != nil {
				return false
			}
		}
	}
	return !mountedAt(mp)
}

// unmountRootfs 卸载子系统根文件系统下的虚拟文件系统与自 bind。
func (e *Engine) unmountRootfs(s *Sub) {
	rootfs := filepath.Join(s.DataDir, "rootfs")
	for _, d := range []string{"dev/pts", "dev", "proc", "sys"} {
		umountPath(filepath.Join(rootfs, d))
	}
	runDir := e.store.subRunDir(s.ID)
	if _, err := os.Stat(filepath.Join(runDir, "rootfs.bind")); err == nil {
		umountPath(rootfs)
		_ = os.Remove(filepath.Join(runDir, "rootfs.bind"))
	}
}

// psInfo 查询进程可执行文件名（sshd 存活检查用）。
func sshdRunning(s *Sub) bool {
	b, err := os.ReadFile(filepath.Join(s.DataDir, "rootfs", "run", "sshd.pid"))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return false
	}
	return pidAlive(pid)
}

// nsUtsCommand 构造在子系统内执行的命令（netns + chroot [+ 独立 UTS + 主机名]）。
func (e *Engine) nsUtsCommand(s *Sub, cmdPath string, args ...string) (string, []string) {
	rootfs := filepath.Join(s.DataDir, "rootfs")
	u := ""
	for _, cand := range []string{"/usr/bin/unshare", "/bin/unshare"} {
		if isExecutable(filepath.Join(rootfs, cand)) {
			u = cand
			break
		}
	}
	h := ""
	for _, cand := range []string{"/bin/hostname", "/usr/bin/hostname"} {
		if isExecutable(filepath.Join(rootfs, cand)) {
			h = cand
			break
		}
	}
	base := []string{"netns", "exec", s.Namespace, "chroot", rootfs}
	if u == "" {
		return "ip", append(base, append([]string{cmdPath}, args...)...)
	}
	if h != "" {
		script := fmt.Sprintf("%s '%s' 2>/dev/null; exec \"$@\"", h, s.Hostname)
		a := append(base, u, "-u", "/bin/sh", "-c", script, "--", cmdPath)
		return "ip", append(a, args...)
	}
	a := append(base, u, "-u", cmdPath)
	return "ip", append(a, args...)
}

// nsUtsRun 在子系统内执行命令并返回输出（capture）。
func (e *Engine) nsUtsRun(ctx context.Context, s *Sub, timeout time.Duration, out io.Writer, cmdPath string, args ...string) (string, error) {
	name, argv := e.nsUtsCommand(s, cmdPath, args...)
	return runCmdStream(ctx, timeout, out, name, argv...)
}

const subEnvPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// subShell 在子系统内用登录环境执行 shell 命令（UTS 隔离）。
func (e *Engine) subShell(ctx context.Context, s *Sub, timeout time.Duration, out io.Writer, script string) (string, error) {
	return e.nsUtsRun(ctx, s, timeout, out, "/usr/bin/env", "-i", "HOME=/root", "PATH="+subEnvPath, "/bin/sh", "-c", script)
}

// startSshd 启动子系统 sshd（成功返回 true）。
func (e *Engine) startSshd(s *Sub) bool {
	rootfs := filepath.Join(s.DataDir, "rootfs")
	if !isExecutable(filepath.Join(rootfs, "usr/sbin/sshd")) {
		return false
	}
	_ = os.MkdirAll(filepath.Join(rootfs, "run/sshd"), 0o755)
	_ = os.Chmod(filepath.Join(rootfs, "run/sshd"), 0o755)
	if _, err := os.Stat(filepath.Join(rootfs, "etc/ssh/ssh_host_ed25519_key")); err != nil {
		_, _ = e.nsUtsRun(context.Background(), s, 30*time.Second, nil, "/usr/bin/ssh-keygen", "-A")
	}
	_ = os.Remove(filepath.Join(rootfs, "run/sshd.pid"))
	args := []string{"-o", "PidFile=/run/sshd.pid", "-o", "PermitRootLogin=yes", "-o", "PasswordAuthentication=yes"}
	if _, err := e.nsUtsRun(context.Background(), s, 15*time.Second, nil, "/usr/sbin/sshd", args...); err == nil {
		logf("sshd started (%s)", s.ID)
		return true
	}
	ipArgs := append([]string{"netns", "exec", s.Namespace, "chroot", rootfs, "/usr/sbin/sshd"}, args...)
	if _, err := runCmd(context.Background(), 15*time.Second, "ip", ipArgs...); err == nil {
		logf("sshd started (%s, fallback)", s.ID)
		return true
	}
	logf("sshd failed to start (%s)", s.ID)
	return false
}

// startSub 启动子系统：创建 netns+veth、DHCP 拿独立 IP、挂载 rootfs、启动 sshd、写 state。
func (e *Engine) startSub(ctx context.Context, s *Sub) error {
	if err := ensureDataMount(s); err != nil {
		return err
	}
	rootfs := filepath.Join(s.DataDir, "rootfs")
	if !isExecutable(filepath.Join(rootfs, "bin", "sh")) {
		return fmt.Errorf("未安装根文件系统（%s），请先安装系统", rootfs)
	}
	if !linkExists(e.cfg.LanIf) {
		return fmt.Errorf("找不到网桥 %s，无法接入局域网", e.cfg.LanIf)
	}
	if e.isRunning(s) {
		return nil
	}
	if !ipFullOK() {
		return errors.New("需要 ip-full（当前 ip 不支持网络命名空间）")
	}
	runDir := e.store.subRunDir(s.ID)
	_ = os.MkdirAll(runDir, 0o755)
	_ = os.MkdirAll(s.DataDir, 0o755)
	e.cleanupNet(s)
	e.unmountRootfs(s)
	mac := e.ensureMAC(s)
	if err := e.persistSub(s); err != nil {
		return err
	}
	ns, host, guest := s.Namespace, hostIfOf(s), guestIfOf(s)
	bg := context.Background()
	if _, err := runCmd(bg, 10*time.Second, "ip", "netns", "add", ns); err != nil {
		return errors.New("创建网络命名空间失败")
	}
	cleanup := true
	defer func() {
		if cleanup {
			e.cleanupNet(s)
		}
	}()
	if _, err := runCmd(bg, 10*time.Second, "ip", "link", "add", host, "type", "veth", "peer", "name", guest); err != nil {
		return errors.New("创建 veth 对失败（是否缺少 kmod-veth？）")
	}
	if _, err := runCmd(bg, 10*time.Second, "ip", "link", "set", guest, "netns", ns); err != nil {
		return errors.New("无法将 veth 移入命名空间")
	}
	if _, err := runCmd(bg, 10*time.Second, "ip", "link", "set", host, "master", e.cfg.LanIf, "up"); err != nil {
		return fmt.Errorf("无法把 %s 加入 %s", host, e.cfg.LanIf)
	}
	_, _ = runCmd(bg, 10*time.Second, "ip", "netns", "exec", ns, "ip", "link", "set", "lo", "up")
	if _, err := runCmd(bg, 10*time.Second, "ip", "netns", "exec", ns, "ip", "link", "set", "dev", guest, "address", mac); err != nil {
		return errors.New("设置 MAC 失败")
	}
	_, _ = runCmd(bg, 10*time.Second, "ip", "netns", "exec", ns, "ip", "link", "set", "dev", guest, "up")

	_ = os.Remove(filepath.Join(runDir, "lease"))
	_ = os.Remove(filepath.Join(runDir, "leasefail"))
	script := filepath.Join(runDir, "udhcpc.script")
	if err := os.WriteFile(script, []byte(udhcpcScript), 0o755); err != nil {
		return fmt.Errorf("写入 DHCP 脚本失败: %v", err)
	}
	ud := exec.Command("ip", "netns", "exec", ns, "udhcpc", "-i", guest, "-s", script,
		"-x", "hostname:"+s.Hostname, "-p", filepath.Join(runDir, "udhcpc.pid"), "-b", "-t", "6", "-T", "2", "-A", "3")
	ud.Env = append(os.Environ(), "LINUXBOX_ROOTFS="+rootfs, "LINUXBOX_STATE_DIR="+runDir)
	sysDetach(ud)
	devnull, _ := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if devnull != nil {
		ud.Stdin, ud.Stdout, ud.Stderr = devnull, devnull, devnull
	}
	if err := ud.Start(); err != nil {
		if devnull != nil {
			devnull.Close()
		}
		return fmt.Errorf("启动 udhcpc 失败: %v", err)
	}
	go func() {
		_ = ud.Wait()
		if devnull != nil {
			devnull.Close()
		}
	}()

	timeout := time.Duration(e.cfg.DHCPTimeout) * time.Second
	deadline := time.Now().Add(timeout)
	for {
		if e.store.leaseGet(s.ID, "IP") != "" {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("DHCP 获取地址超时（%d 秒），已清理虚拟网卡", e.cfg.DHCPTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	if err := e.mountRootfs(s); err != nil {
		return fmt.Errorf("挂载根文件系统失败: %v", err)
	}
	_ = e.applyStaticLease(s)
	e.syncGuestHostname(s)
	e.startSshd(s)
	ip := e.store.leaseGet(s.ID, "IP")
	kv := map[string]string{
		"STARTED_AT": strconv.FormatInt(time.Now().Unix(), 10),
		"IP":         ip,
		"GATEWAY":    e.store.leaseGet(s.ID, "ROUTER"),
		"DNS":        e.store.leaseGet(s.ID, "DNS"),
		"MAC":        e.store.leaseGet(s.ID, "MAC"),
	}
	if kv["MAC"] == "" {
		kv["MAC"] = mac
	}
	_ = writeKVFile(filepath.Join(runDir, "state"), kv, 0o644)
	e.applyLimits(s)
	logf("started sub=%s ip=%s gw=%s if=%s ns=%s", s.ID, ip, kv["GATEWAY"], guest, ns)
	cleanup = false
	return nil
}

// stopSub 停止子系统：杀 netns 进程、卸载 rootfs、清理虚拟网络。
func (e *Engine) stopSub(s *Sub) {
	e.killNsProcs(s)
	e.unmountRootfs(s)
	e.cleanupNet(s)
	runDir := e.store.subRunDir(s.ID)
	_ = os.Remove(filepath.Join(runDir, "state"))
	_ = os.Remove(filepath.Join(runDir, "leasefail"))
	logf("stopped sub=%s", s.ID)
}

// restartSub 重启子系统。
func (e *Engine) restartSub(ctx context.Context, s *Sub) error {
	e.stopSub(s)
	return e.startSub(ctx, s)
}

// logf 写模块日志（log 包由 main 配置前缀）。
func logf(format string, args ...any) {
	log.Printf(format, args...)
}
