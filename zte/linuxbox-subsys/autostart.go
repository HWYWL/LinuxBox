package subsys

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// AutostartItem 是一条子系统启动后钩子（对应原版 uci 匿名段 autostart）。
type AutostartItem struct {
	Name      string `json:"name"`
	Cmd       string `json:"cmd"`
	Net       string `json:"net,omitempty"`  // 逗号分隔依赖：lan,gateway,sshd
	Port      string `json:"port,omitempty"` // 逗号分隔端口，等待 LISTEN
	Keepalive bool   `json:"keepalive"`
}

func normalizeNetPort(net, port string) (string, string, error) {
	var nets []string
	for _, d := range strings.Split(net, ",") {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if d != "lan" && d != "gateway" && d != "sshd" {
			return "", "", badReq("net 只能是逗号分隔的 lan/gateway/sshd")
		}
		nets = append(nets, d)
	}
	var ports []string
	for _, p := range strings.Split(port, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 || n > 65535 {
			return "", "", badReq("port 只能是数字或逗号分隔的端口（1–65535）")
		}
		ports = append(ports, strconv.Itoa(n))
	}
	return strings.Join(nets, ","), strings.Join(ports, ","), nil
}

func appendFileLine(path, text string) {
	if text == "" {
		return
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(text)
	_ = f.Close()
}

// AutostartAdd 为子系统追加一条自启项（同名自动加 -2/-3 后缀）。
func (e *Engine) AutostartAdd(id string, it AutostartItem) (AutostartItem, error) {
	cmd := strings.TrimSpace(it.Cmd)
	if cmd == "" {
		return AutostartItem{}, badReq("缺少要执行的命令")
	}
	if strings.Contains(cmd, `"`) {
		return AutostartItem{}, badReq("命令中不能包含双引号，请改用单引号或无引号")
	}
	if strings.ContainsRune(cmd, 0) {
		return AutostartItem{}, badReq("命令包含非法字符")
	}
	if len(cmd) > 2048 {
		return AutostartItem{}, badReq("命令过长（最多 2048 字符）")
	}
	nn, pp, err := normalizeNetPort(it.Net, it.Port)
	if err != nil {
		return AutostartItem{}, err
	}
	base := strings.ReplaceAll(strings.TrimSpace(it.Name), " ", "")
	if base == "" {
		base = "autostart"
	}
	if len([]rune(base)) > 32 {
		return AutostartItem{}, badReq("自启项名称最多 32 个字符")
	}
	var added AutostartItem
	_, err = e.mutateSub(id, func(s *Sub) error {
		name := base
		exists := func(nm string) bool {
			for _, x := range s.Autostart {
				if x.Name == nm {
					return true
				}
			}
			return false
		}
		for n := 2; exists(name); n++ {
			if n >= 100 {
				return badReq("同名自启项过多：%s", base)
			}
			name = fmt.Sprintf("%s-%d", base, n)
		}
		added = AutostartItem{Name: name, Cmd: cmd, Net: nn, Port: pp, Keepalive: it.Keepalive}
		s.Autostart = append(s.Autostart, added)
		return nil
	})
	if err != nil {
		return AutostartItem{}, err
	}
	logf("autostart add: sub=%s name=%s", id, added.Name)
	return added, nil
}

// AutostartDel 删除指定名称的自启项。
func (e *Engine) AutostartDel(id, rawName string) error {
	name := strings.ReplaceAll(strings.TrimSpace(rawName), " ", "")
	if name == "" {
		return badReq("缺少自启项名称")
	}
	_, err := e.mutateSub(id, func(s *Sub) error {
		out := s.Autostart[:0]
		found := false
		for _, x := range s.Autostart {
			if x.Name == name {
				found = true
				continue
			}
			out = append(out, x)
		}
		if !found {
			return badReq("找不到自启项：%s", name)
		}
		s.Autostart = out
		return nil
	})
	if err == nil {
		e.stopItemKeepalive(id, name)
		logf("autostart del: sub=%s name=%s", id, name)
	}
	return err
}

// SetAutostartCfg 设置自启项等待依赖超时（5–1800s）与常驻最大重启次数（0=不限）。
func (e *Engine) SetAutostartCfg(id string, timeoutS, maxRestart int) (string, error) {
	if timeoutS < 5 || timeoutS > 1800 {
		return "", badReq("等待依赖超时需在 5–1800 秒之间")
	}
	if maxRestart < 0 || maxRestart > 100 {
		return "", badReq("最大重启次数需在 0–100 之间（0 表示不限）")
	}
	_, err := e.mutateSub(id, func(s *Sub) error {
		s.AutostartTimeoutS = timeoutS
		s.AutostartMaxRestart = maxRestart
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("自启设置已保存：超时 %d 秒，常驻最大重启 %d 次", timeoutS, maxRestart), nil
}

// AutostartLog 读取自启项输出日志尾部。
func (e *Engine) AutostartLog(id string, lines int) string {
	s, err := e.getSub(id)
	if err != nil {
		return ""
	}
	if lines <= 0 {
		lines = 120
	}
	b, err := os.ReadFile(filepath.Join(e.store.subRunDir(s.ID), "autostart.log"))
	if err != nil {
		return ""
	}
	return tailText(string(b), lines)
}

// AutostartLogClear 清空自启输出日志。
func (e *Engine) AutostartLogClear(id string) error {
	s, err := e.getSub(id)
	if err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(e.store.subRunDir(s.ID), "autostart.log"))
	return nil
}

func autostartTimeout(s *Sub) int {
	t := s.AutostartTimeoutS
	if t < 5 || t > 1800 {
		t = 60
	}
	return t
}

func depsToWait(it AutostartItem) (string, string) {
	var nets []string
	for _, d := range strings.Split(it.Net, ",") {
		d = strings.TrimSpace(d)
		if d == "lan" || d == "gateway" || d == "sshd" {
			nets = append(nets, d)
		}
	}
	return strings.Join(nets, ","), it.Port
}

// portListening 在子系统的 netns 内检查是否有 LISTEN 指定端口的套接字。
func portListening(s *Sub, port string) bool {
	p, err := strconv.Atoi(strings.TrimSpace(port))
	if err != nil || p <= 0 || p > 65535 {
		return false
	}
	hp := fmt.Sprintf("%04X", p)
	script := `hp="$1"; for f in /proc/net/tcp /proc/net/tcp6; do [ -r "$f" ] || continue; awk -v hp="$hp" 'NR>1 && $4=="0A" { n=split($2,a,":"); if (a[n]==hp) { found=1; exit } } END { exit !found }' "$f" 2>/dev/null && exit 0; done; exit 1`
	_, err = runCmd(context.Background(), 4*time.Second, "ip", "netns", "exec", s.Namespace, "sh", "-c", script, "_", hp)
	return err == nil
}

// waitAutostartDeps 等待依赖（lan 地址 / 网关 / sshd / 端口 LISTEN），超时返回 false。
func (e *Engine) waitAutostartDeps(s *Sub, netList, portList, name string) bool {
	timeout := autostartTimeout(s)
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		if !e.isRunning(s) {
			return false
		}
		if time.Now().After(deadline) {
			logf("autostart: %s 等待依赖超时（%ds），改为直接执行", name, timeout)
			return false
		}
		ok := true
		for _, dep := range strings.Split(netList, ",") {
			switch strings.TrimSpace(dep) {
			case "lan":
				if e.store.leaseGet(s.ID, "IP") == "" {
					ok = false
				}
			case "gateway":
				if e.store.leaseGet(s.ID, "ROUTER") == "" {
					ok = false
				}
			case "sshd":
				if !sshdRunning(s) {
					ok = false
				}
			}
		}
		if ok && portList != "" {
			for _, p := range strings.Split(portList, ",") {
				p = strings.TrimSpace(p)
				if p == "" {
					continue
				}
				if !portListening(s, p) {
					ok = false
				}
			}
		}
		if ok {
			return true
		}
		select {
		case <-time.After(time.Second):
		}
	}
}

func (e *Engine) autostartItemStopChan(id, name string) chan struct{} {
	e.keepMu.Lock()
	defer e.keepMu.Unlock()
	m := e.keepStop[id]
	if m == nil {
		m = map[string]chan struct{}{}
		e.keepStop[id] = m
	}
	if ch, ok := m[name]; ok {
		return ch
	}
	ch := make(chan struct{})
	m[name] = ch
	return ch
}

// stopItemKeepalive 停止某子系统指定名称自启项的常驻循环（删除自启项时调用）。
func (e *Engine) stopItemKeepalive(id, name string) {
	e.keepMu.Lock()
	if m := e.keepStop[id]; m != nil {
		if ch, ok := m[name]; ok {
			close(ch)
			delete(m, name)
		}
		if len(m) == 0 {
			delete(e.keepStop, id)
		}
	}
	e.keepMu.Unlock()
}

// signalKeepaliveStop 通知该子系统所有常驻自启循环退出。
func (e *Engine) signalKeepaliveStop(id string) {
	e.keepMu.Lock()
	if m := e.keepStop[id]; m != nil {
		for _, ch := range m {
			close(ch)
		}
		delete(e.keepStop, id)
	}
	e.keepMu.Unlock()
}

func (e *Engine) execAutostartOnce(s *Sub, it AutostartItem, logPath string) {
	ts := time.Now().Format("2006-01-02 15:04:05")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	out, err := e.subShell(ctx, s, 300*time.Second, nil, it.Cmd)
	rc := 0
	if err != nil {
		rc = 1
	}
	line := fmt.Sprintf("[%s] %s (rc=%d)\n", ts, it.Name, rc)
	if strings.TrimSpace(out) != "" {
		line += strings.TrimRight(out, "\n") + "\n"
	}
	appendFileLine(logPath, line)
	logf("autostart: %s rc=%d", it.Name, rc)
}

func (e *Engine) keepaliveLoop(s *Sub, it AutostartItem, logPath string, stopCh chan struct{}) {
	maxRestart := s.AutostartMaxRestart
	tries := 0
	for {
		select {
		case <-stopCh:
			return
		default:
		}
		if !e.isRunning(s) {
			return
		}
		ts := time.Now().Format("2006-01-02 15:04:05")
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			select {
			case <-stopCh:
				cancel()
			case <-done:
			}
		}()
		out, err := e.subShell(ctx, s, 0, nil, it.Cmd)
		close(done)
		cancel()
		select {
		case <-stopCh:
			return
		default:
		}
		rc := 0
		if err != nil {
			rc = 1
		}
		line := fmt.Sprintf("[%s] %s (rc=%d)\n", ts, it.Name, rc)
		if strings.TrimSpace(out) != "" {
			line += strings.TrimRight(out, "\n") + "\n"
		}
		appendFileLine(logPath, line)
		if !e.isRunning(s) {
			return
		}
		tries++
		if maxRestart > 0 && tries >= maxRestart {
			appendFileLine(logPath, fmt.Sprintf("[%s] %s 已达最大重启次数 %d，停止守护\n", ts, it.Name, maxRestart))
			return
		}
		select {
		case <-stopCh:
			return
		case <-time.After(3 * time.Second):
		}
	}
}

// runAutostart 按顺序执行子系统自启项（普通项同步执行，常驻项后台循环）；only 非空时只执行指定名称。
func (e *Engine) runAutostart(id, only string) {
	e.autoMu.Lock()
	if e.autoRun[id] {
		e.autoMu.Unlock()
		return
	}
	e.autoRun[id] = true
	e.autoMu.Unlock()
	defer func() {
		e.autoMu.Lock()
		delete(e.autoRun, id)
		e.autoMu.Unlock()
	}()

	s, err := e.getSub(id)
	if err != nil || len(s.Autostart) == 0 || !e.isRunning(s) {
		return
	}
	runDir := e.store.subRunDir(s.ID)
	_ = os.MkdirAll(runDir, 0o755)
	logPath := filepath.Join(runDir, "autostart.log")
	statePath := filepath.Join(runDir, "autostart.state")
	setState := func(res string) {
		_ = writeKVFile(statePath, map[string]string{"RESULT": res, "TIME": strconv.FormatInt(time.Now().Unix(), 10)}, 0o644)
	}
	setState("RUNNING")
	for _, it := range s.Autostart {
		if only != "" && it.Name != only {
			continue
		}
		if !e.isRunning(s) {
			break
		}
		waitNet, waitPort := depsToWait(it)
		if waitNet != "" || waitPort != "" {
			if !e.waitAutostartDeps(s, waitNet, waitPort, it.Name) && !e.isRunning(s) {
				break
			}
		}
		if it.Keepalive {
			appendFileLine(logPath, fmt.Sprintf("[%s] %s 常驻（后台）\n", time.Now().Format("2006-01-02 15:04:05"), it.Name))
			logf("autostart: %s 常驻（后台）", it.Name)
			go e.keepaliveLoop(s, it, logPath, e.autostartItemStopChan(s.ID, it.Name))
		} else {
			e.execAutostartOnce(s, it, logPath)
		}
	}
	setState("OK")
	if cur, err := e.getSub(id); err == nil {
		e.applyLimits(cur)
	}
}

// triggerAutostart 在子系统启动/重启/安装完成后异步执行其自启项。
func (e *Engine) triggerAutostart(id string) {
	s, err := e.getSub(id)
	if err != nil || len(s.Autostart) == 0 {
		return
	}
	go e.runAutostart(id, "")
}

// RunAutostart 手动执行自启项（立即返回，后台执行；输出写入 autostart.log）。
func (e *Engine) RunAutostart(id, only string) (string, error) {
	s, err := e.getSub(id)
	if err != nil {
		return "", err
	}
	if !e.isRunning(s) {
		return "", badReq("子系统未运行，请先启动子系统")
	}
	if len(s.Autostart) == 0 {
		return "", badReq("未配置自启项")
	}
	e.autoMu.Lock()
	busy := e.autoRun[id]
	e.autoMu.Unlock()
	if busy {
		return "", badReq("自启项正在执行中，请稍候")
	}
	go e.runAutostart(id, only)
	if only != "" {
		return "已开始执行自启项：" + only, nil
	}
	return "已开始执行全部自启项", nil
}
