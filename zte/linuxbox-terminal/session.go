package terminal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

var errTooManySessions = errors.New("too_many")

// shellExitGrace 是 Shell 进程退出后等待 PTY 输出排空的时间：交互式 Shell 退出后，
// 遗留的后台作业可能仍持有从端使 master 读取不返回 EOF，因此不能只等 EOF。
const shellExitGrace = 300 * time.Millisecond

type sessionView struct {
	ID           string    `json:"id"`
	Seq          int64     `json:"seq"`
	Shell        string    `json:"shell"`
	Pid          int       `json:"pid"`
	Cols         int       `json:"cols"`
	Rows         int       `json:"rows"`
	CreatedAt    time.Time `json:"createdAt"`
	LastActiveAt time.Time `json:"lastActiveAt"`
}

// Manager 管理所有活跃的终端会话（每个会话 = 一条 WebSocket + 一个 PTY + 一个 Shell 进程）。
type Manager struct {
	cfg      Config
	mu       sync.Mutex
	sessions map[string]*Session
	seq      int64
}

func NewManager(cfg Config) *Manager {
	return &Manager{cfg: cfg, sessions: make(map[string]*Session)}
}

func newSessionID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%08x", uint32(time.Now().UnixNano()))
	}
	return hex.EncodeToString(b[:])
}

// baseEnv 构造不包含运行环境文件覆盖的基础环境：继承插件进程环境，覆盖终端相关项并注入会话标识。
func baseEnv(id string) []string {
	drop := map[string]bool{
		"TERM": true, "COLORTERM": true, "LBX_TERM_SESSION": true, "LBX_TERM_PLUGIN": true,
	}
	langVal := ""
	out := make([]string, 0, len(os.Environ())+6)
	for _, kv := range os.Environ() {
		k := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			k = kv[:i]
		}
		if drop[k] {
			continue
		}
		if k == "LANG" {
			langVal = strings.TrimSpace(kv[5:])
			continue
		}
		out = append(out, kv)
	}
	out = append(out,
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"LBX_TERM_SESSION="+id,
		"LBX_TERM_PLUGIN="+pluginID,
	)
	if langVal != "" {
		out = append(out, "LANG="+langVal)
	} else {
		out = append(out, "LANG=C.UTF-8")
	}
	return out
}

// buildEnv 在基础环境上合入运行环境模块写入的 env.sh（PATH 等），
// 让已安装的 python3 / node 等在本终端直接可用。
func buildEnv(id string) []string {
	return applyRuntimeEnvFiles(baseEnv(id), runtimeEnvFilesHook())
}

// homeDir 选择 Shell 的初始工作目录：$HOME（存在时）否则 /。
func homeDir() string {
	if h := strings.TrimSpace(os.Getenv("HOME")); h != "" {
		if fi, err := os.Stat(h); err == nil && fi.IsDir() {
			return h
		}
	}
	if fi, err := os.Stat("/root"); err == nil && fi.IsDir() {
		return "/root"
	}
	return "/"
}

// Create 在并发上限内注册会话并启动 PTY；失败时返回 errTooManySessions 或 PTY 启动错误。
func (m *Manager) Create(ws *wsConn, shell string, cols, rows int) (*Session, error) {
	cols = clampInt(cols, minCols, maxCols)
	rows = clampInt(rows, minRows, maxRows)
	now := time.Now()

	m.mu.Lock()
	if len(m.sessions) >= m.cfg.MaxSessions {
		m.mu.Unlock()
		return nil, errTooManySessions
	}
	id := newSessionID()
	for m.sessions[id] != nil {
		id = newSessionID()
	}
	m.seq++
	s := &Session{
		id:         id,
		seq:        m.seq,
		mgr:        m,
		ws:         ws,
		shell:      shell,
		cols:       cols,
		rows:       rows,
		createdAt:  now,
		lastActive: now,
		waitDone:   make(chan struct{}),
		done:       make(chan struct{}),
	}
	m.sessions[id] = s
	m.mu.Unlock()

	base := baseEnv(id)
	files := runtimeEnvFilesHook()
	h, err := startPTY(shell, applyRuntimeEnvFiles(base, files), homeDir(), cols, rows)
	if err != nil {
		m.remove(id)
		s.exitErr = err
		close(s.waitDone)
		close(s.done)
		return nil, err
	}
	hookReady := false
	s.mu.Lock()
	s.pty = h
	if runtimeEnvHookSupported() {
		if perr := prepareRuntimeEnvSyncDir(); perr != nil {
			log.Printf("会话 %s 准备运行环境热更新目录失败（新装运行时需新开会话）: %v", id, perr)
		} else {
			s.env = newRuntimeEnvTracker(base, files)
			s.envReady = true
			hookReady = true
		}
	}
	s.mu.Unlock()
	// 补偿启动窗口内的环境变化：若环境文件在读取 files 之后又被改写，立即排队更新。
	if hookReady {
		s.queueRuntimeEnv(runtimeEnvFilesHook())
	}
	return s, nil
}

// queueRuntimeEnv 根据最新环境文件计算会话所需的环境覆盖项，并写入热更新脚本。
// 实际注入由 tryApplyRuntimeEnv 在 Shell 空闲于提示符时完成。
func (s *Session) queueRuntimeEnv(files []string) {
	s.envOpMu.Lock()
	defer s.envOpMu.Unlock()
	s.mu.Lock()
	if s.closing || s.env == nil || !s.envReady {
		s.mu.Unlock()
		return
	}
	next, script, changed, cancel := s.env.preview(files)
	if cancel {
		s.env.discardPending()
		s.mu.Unlock()
		return
	}
	if !changed {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	if err := writeRuntimeEnvUpdateFile(s.id, script); err != nil {
		log.Printf("会话 %s 写入运行环境更新脚本失败: %v", s.id, err)
		return
	}
	s.mu.Lock()
	s.env.commit(next)
	s.mu.Unlock()
}

// tryApplyRuntimeEnv 在 Shell 正停在提示符且静置时，把环境热更新脚本注入 PTY 执行。
// 判定条件（全部满足才注入）：
//   - 有排队中的环境更新；
//   - 最近一次用户输入早于最近一次输出（提示符之后没有正在输入的内容）；
//   - 最近输出与最近输入都已静置至少 envInjectQuiet；
//   - 当前前台进程组就是 Shell 自身（没有 vim/top/sleep 等前台子进程）。
func (s *Session) tryApplyRuntimeEnv(now time.Time) {
	s.mu.Lock()
	if s.closing || s.env == nil || !s.envReady || !s.env.stale {
		s.mu.Unlock()
		return
	}
	p := s.pty
	lastIn, lastOut := s.lastActive, s.lastOutput
	s.mu.Unlock()
	if p == nil || p.Pid() <= 0 {
		return
	}
	if lastIn.After(lastOut) {
		return
	}
	if now.Sub(lastOut) < envInjectQuiet || now.Sub(lastIn) < envInjectQuiet {
		return
	}
	if p.ForegroundPgrp() != p.Pid() {
		return
	}
	if err := s.writePTY([]byte(". '" + runtimeEnvFilePath(s.id) + "'\r")); err != nil {
		return
	}
	s.mu.Lock()
	s.env.markApplied()
	s.mu.Unlock()
	log.Printf("会话 %s 运行环境已自动生效（无需退出重登）", s.id)
}

// writePTY 串行写入 PTY，避免自动注入与用户输入互相穿插。
func (s *Session) writePTY(b []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	p := s.pty
	s.mu.Unlock()
	if p == nil {
		return errors.New("会话未启动")
	}
	_, err := p.Write(b)
	return err
}

func (m *Manager) remove(id string) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}

func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

func (m *Manager) Get(id string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

func (m *Manager) snapshot() []*Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	return out
}

// List 返回按创建顺序排列的会话视图列表。
func (m *Manager) List() []sessionView {
	sessions := m.snapshot()
	out := make([]sessionView, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, s.view())
	}
	return out
}

// CloseAll 关闭全部会话（插件退出时调用），带总超时保护。
func (m *Manager) CloseAll(reason, message string) {
	sessions := m.snapshot()
	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Add(1)
		go func(s *Session) {
			defer wg.Done()
			s.shutdown(reason, message)
		}(s)
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
	}
}

const (
	// envSyncInterval 轮询运行环境文件变化的间隔。
	envSyncInterval = 400 * time.Millisecond
	// envInjectQuiet 自动注入环境更新前要求的静置时间：提示符输出后且用户无输入达到该时长才注入，
	// 避免打断用户正在输入的命令。
	envInjectQuiet = 250 * time.Millisecond
)

// RunEnvSync 轮询运行环境文件（env.sh、/tmp/linuxbox-runtime.env 等）变化，
// 将新的环境覆盖项写入 /tmp 脚本，并在各会话 Shell 空闲于提示符时自动注入生效，
// 使「运行环境」页新装/卸载运行时后，已打开的终端无需退出重登即可使用。
func (m *Manager) RunEnvSync(ctx context.Context) {
	if !runtimeEnvHookSupported() {
		<-ctx.Done()
		return
	}
	t := time.NewTicker(envSyncInterval)
	defer t.Stop()
	lastSig := envFilesSignature(runtimeEnvFilesHook())
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			files := runtimeEnvFilesHook()
			if sig := envFilesSignature(files); sig != lastSig {
				lastSig = sig
				for _, s := range m.snapshot() {
					s.queueRuntimeEnv(files)
				}
			}
			for _, s := range m.snapshot() {
				s.tryApplyRuntimeEnv(now)
			}
		}
	}
}

// RunJanitor 每秒检查一次空闲会话，超过 idle_timeout_s 无键盘输入则断开。
func (m *Manager) RunJanitor(ctx context.Context) {
	if m.cfg.IdleTimeoutS <= 0 {
		<-ctx.Done()
		return
	}
	idle := time.Duration(m.cfg.IdleTimeoutS) * time.Second
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			now := time.Now()
			for _, s := range m.snapshot() {
				if s.isClosing() {
					continue
				}
				if s.idleFor(now) >= idle {
					go s.shutdown("idle", "空闲超时，已断开连接")
				}
			}
		}
	}
}

// Session 表示一个终端会话；字段 pty/ws/shell 仅在 Run 之前赋值，其余由 mu 保护。
type Session struct {
	id    string
	seq   int64
	mgr   *Manager
	ws    *wsConn
	pty   *ptyHandle
	shell string

	mu          sync.Mutex
	cols, rows  int
	createdAt   time.Time
	lastActive  time.Time // 用户最近一次键盘输入
	lastOutput  time.Time // PTY 最近一次输出（提示符/命令输出）
	closing     bool
	closeReason string
	exitErr     error

	env      *runtimeEnvTracker // 运行环境覆盖项跟踪（nil 表示未启用热更新）
	envReady bool
	envOpMu  sync.Mutex // 串行化环境更新脚本的写入与状态提交
	writeMu  sync.Mutex // 串行化用户输入与自动注入对 PTY 的写入

	waitDone  chan struct{} // waitLoop 写入退出状态后关闭
	done      chan struct{} // shutdown 完成所有收尾后关闭
	closeOnce sync.Once
	exitOnce  sync.Once // 保证 exit 事件只发送一次（PTY EOF 与 Shell 退出两条路径竞争）
}

func (s *Session) view() sessionView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sessionView{
		ID: s.id, Seq: s.seq, Shell: s.shell, Pid: s.pty.Pid(),
		Cols: s.cols, Rows: s.rows, CreatedAt: s.createdAt, LastActiveAt: s.lastActive,
	}
}

func (s *Session) touch() {
	s.mu.Lock()
	s.lastActive = time.Now()
	s.mu.Unlock()
}

func (s *Session) idleFor(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Sub(s.lastActive)
}

func (s *Session) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

func (s *Session) exitStatus() (int, string) {
	s.mu.Lock()
	err := s.exitErr
	s.mu.Unlock()
	return decodeExit(err)
}

// Run 启动会话的三个协程并进入 PTY 输出循环；返回时会话已完成收尾。
func (s *Session) Run() {
	go s.waitLoop()
	go s.wsReadLoop()
	go s.keepaliveLoop()

	s.mu.Lock()
	cols, rows := s.cols, s.rows
	s.mu.Unlock()
	_ = s.ws.WriteJSON(map[string]any{
		"type": "session", "id": s.id, "seq": s.seq, "shell": s.shell,
		"pid": s.pty.Pid(), "cols": cols, "rows": rows,
	})
	log.Printf("会话 %s 已创建 shell=%s pid=%d size=%dx%d", s.id, s.shell, s.pty.Pid(), cols, rows)
	s.ptyLoop()
	<-s.done
}

func (s *Session) waitLoop() {
	err := s.pty.Wait()
	s.mu.Lock()
	s.exitErr = err
	s.mu.Unlock()
	close(s.waitDone)
	// Shell 进程已退出：若 PTY 输出短暂无后续，则主动收尾（清理后台作业并关闭连接）。
	go func() {
		select {
		case <-s.done:
			return
		case <-time.After(shellExitGrace):
		}
		if !s.isClosing() {
			s.finishExited()
		}
	}()
}

// finishExited 发送 exit 事件并结束会话；exit 事件由 exitOnce 保护，重复调用安全。
func (s *Session) finishExited() {
	s.exitOnce.Do(func() {
		code, sig := s.exitStatus()
		_ = s.ws.WriteJSON(map[string]any{"type": "exit", "code": code, "signal": sig})
		log.Printf("会话 %s 结束 shell=%s pid=%d code=%d signal=%q", s.id, s.shell, s.pty.Pid(), code, sig)
	})
	s.shutdown("exited", "")
}

func (s *Session) ptyLoop() {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.lastOutput = time.Now()
			s.mu.Unlock()
			if werr := s.ws.WriteBinary(buf[:n]); werr != nil {
				s.shutdown("gone", "")
				return
			}
		}
		if err != nil {
			break
		}
	}
	if s.isClosing() {
		return
	}
	// 子进程退出（exit / 被信号终止 / 收到 SIGHUP）：等待退出状态后通知前端。
	select {
	case <-s.waitDone:
	case <-time.After(time.Second):
	}
	s.finishExited()
}

type ctrlMsg struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
	T    int64  `json:"t"`
}

func (s *Session) wsReadLoop() {
	for {
		op, data, err := s.ws.ReadMessage()
		if err != nil {
			s.shutdown("client", "")
			return
		}
		switch op {
		case wsOpBinary:
			if len(data) == 0 {
				continue
			}
			s.touch()
			if werr := s.writePTY(data); werr != nil {
				s.shutdown("io", "")
				return
			}
		case wsOpText:
			s.handleControl(data)
		}
	}
}

func (s *Session) handleControl(data []byte) {
	var m ctrlMsg
	if err := json.Unmarshal(data, &m); err != nil {
		return
	}
	switch m.Type {
	case "resize":
		cols := clampInt(m.Cols, minCols, maxCols)
		rows := clampInt(m.Rows, minRows, maxRows)
		s.mu.Lock()
		s.cols, s.rows = cols, rows
		s.mu.Unlock()
		_ = s.pty.Resize(cols, rows)
	case "ping":
		_ = s.ws.WriteJSON(map[string]any{"type": "pong", "t": m.T})
	}
}

func (s *Session) keepaliveLoop() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			if err := s.ws.writePing(); err != nil {
				s.shutdown("gone", "")
				return
			}
		}
	}
}

// shutdown 幂等收尾：通知前端（可选）→ 挂断 PTY（SIGHUP）→ 超时则 SIGKILL 进程组 → 关闭 WS → 注销会话。
func (s *Session) shutdown(reason, message string) {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closing = true
		s.closeReason = reason
		s.mu.Unlock()

		if message != "" {
			_ = s.ws.WriteJSON(map[string]any{"type": "closed", "reason": reason, "message": message})
		}
		_ = s.pty.Hangup()
		select {
		case <-s.waitDone:
		case <-time.After(1500 * time.Millisecond):
		}
		// 清理残留：shell 进程组 + 同一会话的后台作业（对已退出进程为空操作）
		s.pty.KillGroup()
		select {
		case <-s.waitDone:
		case <-time.After(800 * time.Millisecond):
		}
		code := uint16(1000)
		switch reason {
		case "idle":
			code = 4001
		case "killed":
			code = 4002
		case "shutdown":
			code = 1001
		}
		s.ws.CloseWith(code, reason)
		s.mgr.remove(s.id)
		cleanupRuntimeEnvSync(s.id)
		close(s.done)
		if reason != "exited" {
			log.Printf("会话 %s 关闭 reason=%s", s.id, reason)
		}
	})
}
