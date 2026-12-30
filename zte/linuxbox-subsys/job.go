package subsys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	errBadRequest     = errors.New("bad_request")
	errNotFound       = errors.New("not_found")
	errAlreadyRunning = errors.New("already_running")
	errJobNotRunning  = errors.New("not_running")
	errBusy           = errors.New("busy")
)

// JobState 是安装任务的对外状态（同时持久化到 ${StateDir}/job.json）。
type JobState struct {
	ID        string `json:"id"`
	OS        string `json:"os"`
	Ver       string `json:"ver"`
	Name      string `json:"name,omitempty"`
	Running   bool   `json:"running"`
	Done      bool   `json:"done"`
	OK        bool   `json:"ok"`
	Phase     string `json:"phase"`
	Percent   int    `json:"percent"`
	Message   string `json:"message"`
	StartedAt int64  `json:"started_at"`
	UpdatedAt int64  `json:"updated_at"`
	PID       int    `json:"pid"`
}

// Job 是当前（或最近一次）安装任务的内存态。
type Job struct {
	mu sync.Mutex
	JobState
	cancel context.CancelFunc
	cmd    interface{} // *exec.Cmd（当前子进程，可为 nil）
	logDir string
	done   chan struct{}
	closed bool
}

func (j *Job) logPath() string { return filepath.Join(j.logDir, "job.log") }

// snapshot 返回当前任务状态副本。
func (j *Job) snapshot() JobState {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.JobState
}

// setPhase 更新阶段/进度并写一行日志 "[N%] 消息"。
func (j *Job) setPhase(phase string, pct int, msg string) {
	j.mu.Lock()
	j.Phase = phase
	j.Percent = clampPercent(pct)
	if msg != "" {
		j.Message = msg
	}
	j.UpdatedAt = time.Now().Unix()
	st := j.JobState
	j.mu.Unlock()
	if msg != "" {
		j.writeLog(fmt.Sprintf("[%d%%] %s\n", clampPercent(pct), msg))
	}
	j.persist(st)
}

// setPhaseQuiet 仅更新阶段/进度，不写日志（用于下载进度等高频刷新）。
func (j *Job) setPhaseQuiet(phase string, pct int, msg string) {
	j.mu.Lock()
	j.Phase = phase
	j.Percent = clampPercent(pct)
	if msg != "" {
		j.Message = msg
	}
	j.UpdatedAt = time.Now().Unix()
	st := j.JobState
	j.mu.Unlock()
	j.persist(st)
}

// writeLog 追加原始文本到任务日志。
func (j *Job) writeLog(s string) {
	if s == "" {
		return
	}
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	f, err := os.OpenFile(j.logPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		_, _ = f.WriteString(s)
		_ = f.Close()
	}
}

// logf 追加一行格式化日志（命令输出用）。
func (j *Job) logf(format string, args ...any) {
	j.writeLog(fmt.Sprintf(format, args...))
}

// logWriter 把命令输出实时写入任务日志。
type jobLogWriter struct{ j *Job }

func (w jobLogWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		f, err := os.OpenFile(w.j.logPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			_, _ = f.Write(p)
			_ = f.Close()
		}
	}
	return len(p), nil
}

// persist 把任务状态原子写入 job.json。
func (j *Job) persist(st JobState) {
	dir := filepath.Dir(filepath.Join(j.logDir, "job.json"))
	p := filepath.Join(dir, "job.json")
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

// finish 标记任务结束。
func (j *Job) finish() {
	j.mu.Lock()
	if !j.closed {
		j.closed = true
		close(j.done)
	}
	j.mu.Unlock()
}

// JobLog 返回任务日志尾部（最多 max 行；max<=0 默认 200）。
func (e *Engine) JobLog(subID string, lines int) string {
	if lines <= 0 {
		lines = 200
	}
	if lines > 5000 {
		lines = 5000
	}
	path := filepath.Join(e.store.dir, "job.log")
	if subID != "" {
		// 兼容按子系统查询：当前实现为全局单任务，日志相同
		_ = subID
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	all := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}

// jobJSON 是 job.json 的持久化路径。
func (e *Engine) jobJSONPath() string { return filepath.Join(e.store.dir, "job.json") }

// loadJob 在引擎启动时恢复上次任务状态；上次运行中的任务按失败收尾。
func (e *Engine) loadJob() {
	raw, err := os.ReadFile(e.jobJSONPath())
	if err != nil {
		return
	}
	var st JobState
	if json.Unmarshal(raw, &st) != nil {
		return
	}
	if st.Running {
		st.Running = false
		st.Done = true
		st.OK = false
		st.Phase = "fail"
		st.Message = "安装进程异常退出，请查看日志"
		st.UpdatedAt = time.Now().Unix()
	}
	j := &Job{JobState: st, logDir: e.store.dir, done: make(chan struct{})}
	if st.Done {
		j.closed = true
		close(j.done)
	}
	e.job = j
	j.persist(st)
}

// running 返回当前是否有安装任务在运行。
func (e *Engine) running() bool {
	e.jobMu.Lock()
	j := e.job
	e.jobMu.Unlock()
	if j == nil {
		return false
	}
	st := j.snapshot()
	return st.Running
}

// StopJob 取消正在运行的安装任务（不等待其收尾完成）。
func (e *Engine) StopJob() (string, error) {
	e.jobMu.Lock()
	j := e.job
	e.jobMu.Unlock()
	if j == nil {
		return "", fmt.Errorf("%w: 当前没有正在运行的安装任务", errJobNotRunning)
	}
	j.mu.Lock()
	if !j.Running {
		j.mu.Unlock()
		return "", fmt.Errorf("%w: 当前没有正在运行的安装任务", errJobNotRunning)
	}
	cancel := j.cancel
	j.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return "正在停止安装任务，已完成的步骤不受影响", nil
}

func (e *Engine) currentJobState() *JobState {
	e.jobMu.Lock()
	j := e.job
	e.jobMu.Unlock()
	if j == nil {
		return nil
	}
	st := j.snapshot()
	return &st
}
