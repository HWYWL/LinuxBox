package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxRunsKept     = 100
	maxRunOutputLen = 2048
)

var (
	ErrJobNotFound    = errors.New("job not found")
	ErrAlreadyRunning = errors.New("job already running")
)

// Action 描述任务执行的动作。
// type: cmd（执行命令）| backup（打包备份目录）| cleanup（清理过期文件）
type Action struct {
	Type      string `json:"type"`
	Command   string `json:"command,omitempty"`
	TimeoutS  int    `json:"timeoutS,omitempty"`
	Source    string `json:"source,omitempty"`
	Dest      string `json:"dest,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	Keep      int    `json:"keep,omitempty"`
	Dir       string `json:"dir,omitempty"`
	Pattern   string `json:"pattern,omitempty"`
	OlderDays int    `json:"olderDays,omitempty"`
	Recursive bool   `json:"recursive,omitempty"`
	DryRun    bool   `json:"dryRun,omitempty"`
}

// Job 是一个定时任务的定义与最近一次运行状态。
type Job struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Enabled        bool       `json:"enabled"`
	Schedule       Schedule   `json:"schedule"`
	Action         Action     `json:"action"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	LastRunAt      *time.Time `json:"lastRunAt,omitempty"`
	LastOK         *bool      `json:"lastOk,omitempty"`
	LastExitCode   *int       `json:"lastExitCode,omitempty"`
	LastDurationMs int64      `json:"lastDurationMs,omitempty"`
	LastMessage    string     `json:"lastMessage,omitempty"`
	RunCount       int        `json:"runCount"`
	NextRunAt      *time.Time `json:"nextRunAt,omitempty"`

	// 以下为视图字段，不持久化。
	Running      bool   `json:"running"`
	ScheduleText string `json:"scheduleText,omitempty"`
	ActionText   string `json:"actionText,omitempty"`
}

// Run 是一次执行记录。
type Run struct {
	JobID      string    `json:"jobId"`
	JobName    string    `json:"jobName"`
	ActionType string    `json:"actionType"`
	Trigger    string    `json:"trigger"` // schedule | manual
	StartedAt  time.Time `json:"startedAt"`
	DurationMs int64     `json:"durationMs"`
	OK         bool      `json:"ok"`
	ExitCode   *int      `json:"exitCode,omitempty"`
	Message    string    `json:"message"`
	Output     string    `json:"output,omitempty"`
}

type jobsFile struct {
	Version int   `json:"version"`
	Jobs    []Job `json:"jobs"`
}

type runsFile struct {
	Version int   `json:"version"`
	Runs    []Run `json:"runs"`
}

// Store 负责任务与执行记录的持久化、调度与并发控制。
type Store struct {
	cfg     Config
	dataDir string
	started time.Time

	mu      sync.Mutex
	jobs    []Job
	runs    []Run
	running map[string]bool
	baseCtx context.Context
	wg      sync.WaitGroup

	now func() time.Time // 可注入的时钟（测试用）
}

func NewStore(cfg Config) *Store {
	now := time.Now
	s := &Store{
		cfg:     cfg,
		dataDir: effectiveDataDir(cfg),
		started: now(),
		running: map[string]bool{},
		baseCtx: context.Background(),
		now:     now,
	}
	if err := os.MkdirAll(s.dataDir, 0o755); err != nil {
		log.Printf("创建数据目录 %s 失败: %v", s.dataDir, err)
	}
	s.load()
	return s
}

func (s *Store) jobsPath() string { return filepath.Join(s.dataDir, "jobs.json") }
func (s *Store) runsPath() string { return filepath.Join(s.dataDir, "runs.json") }

func (s *Store) load() {
	raw, err := os.ReadFile(s.jobsPath())
	if err == nil {
		var jf jobsFile
		if err := json.Unmarshal(raw, &jf); err != nil {
			log.Printf("忽略无法解析的 %s: %v", s.jobsPath(), err)
			_ = os.WriteFile(s.jobsPath()+".corrupt", raw, 0o644)
		} else {
			s.jobs = jf.Jobs
		}
	} else if !os.IsNotExist(err) {
		log.Printf("读取 %s 失败: %v", s.jobsPath(), err)
	}

	raw, err = os.ReadFile(s.runsPath())
	if err == nil {
		var rf runsFile
		if err := json.Unmarshal(raw, &rf); err != nil {
			log.Printf("忽略无法解析的 %s: %v", s.runsPath(), err)
		} else {
			s.runs = rf.Runs
			if len(s.runs) > maxRunsKept {
				s.runs = s.runs[:maxRunsKept]
			}
		}
	}

	// 进程启动：重算各任务的下一触发时间（不补跑停机期间错过的任务）。
	now := s.now()
	dirty := false
	for i := range s.jobs {
		j := &s.jobs[i]
		j.Running = false
		next := s.computeNext(j.Schedule, j.Enabled, now)
		if !sameTimePtr(j.NextRunAt, next) {
			j.NextRunAt = next
			dirty = true
		}
	}
	if dirty || len(s.jobs) > 0 {
		s.saveJobsLocked()
	}
}

// computeNext 返回 enabled 任务的下一触发时间；停用时返回 nil。
// boot 类型以本次进程启动时刻为基准，其余以 now 为基准。
func (s *Store) computeNext(sc Schedule, enabled bool, now time.Time) *time.Time {
	if !enabled {
		return nil
	}
	if sc.Type == "boot" {
		t := s.started.Add(time.Duration(sc.DelayS) * time.Second)
		return &t
	}
	t := nextRun(sc, now, s.started)
	if t.IsZero() {
		return nil
	}
	return &t
}

func sameTimePtr(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func writeJSONAtomic(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Store) saveJobsLocked() {
	if err := writeJSONAtomic(s.jobsPath(), jobsFile{Version: 1, Jobs: s.jobs}); err != nil {
		log.Printf("保存 %s 失败: %v", s.jobsPath(), err)
	}
}

func (s *Store) saveRunsLocked() {
	if err := writeJSONAtomic(s.runsPath(), runsFile{Version: 1, Runs: s.runs}); err != nil {
		log.Printf("保存 %s 失败: %v", s.runsPath(), err)
	}
}

// viewLocked 填充视图字段并返回副本。
func (s *Store) viewLocked(j Job) Job {
	j.Running = s.running[j.ID]
	j.ScheduleText = describeSchedule(j.Schedule)
	j.ActionText = describeAction(j.Action, s.cfg)
	return j
}

// JobViews 返回全部任务（按创建时间升序）。
func (s *Store) JobViews() []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Job, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, s.viewLocked(j))
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].CreatedAt.Equal(out[b].CreatedAt) {
			return out[a].Name < out[b].Name
		}
		return out[a].CreatedAt.Before(out[b].CreatedAt)
	})
	return out
}

// GetJobView 返回单个任务视图。
func (s *Store) GetJobView(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.ID == id {
			return s.viewLocked(j), true
		}
	}
	return Job{}, false
}

func newJobID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("j%08x", time.Now().UnixNano()&0xffffffff)
	}
	return "j" + hex.EncodeToString(b[:])
}

// Create 新增任务（调用方已完成校验与规范化）。
func (s *Store) Create(in Job) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	in.ID = newJobID()
	for {
		exists := false
		for _, j := range s.jobs {
			if j.ID == in.ID {
				exists = true
				break
			}
		}
		if !exists {
			break
		}
		in.ID = newJobID()
	}
	in.CreatedAt = now
	in.UpdatedAt = now
	in.LastRunAt = nil
	in.LastOK = nil
	in.LastExitCode = nil
	in.LastDurationMs = 0
	in.LastMessage = ""
	in.RunCount = 0
	in.Running = false
	in.NextRunAt = s.computeNext(in.Schedule, in.Enabled, now)
	s.jobs = append(s.jobs, in)
	s.saveJobsLocked()
	return s.viewLocked(in), nil
}

// Update 更新任务定义；保留最近运行状态，并重算下一触发时间。
func (s *Store) Update(id string, in Job) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.jobs {
		if s.jobs[i].ID != id {
			continue
		}
		old := s.jobs[i]
		in.ID = id
		in.CreatedAt = old.CreatedAt
		in.UpdatedAt = s.now()
		in.LastRunAt = old.LastRunAt
		in.LastOK = old.LastOK
		in.LastExitCode = old.LastExitCode
		in.LastDurationMs = old.LastDurationMs
		in.LastMessage = old.LastMessage
		in.RunCount = old.RunCount
		in.Running = false
		if in.Schedule.Type == "boot" {
			// 已运行过的开机任务在编辑后不重复触发；未运行过的按启动延迟重算。
			if old.LastRunAt != nil {
				in.NextRunAt = nil
			} else {
				t := s.started.Add(time.Duration(in.Schedule.DelayS) * time.Second)
				in.NextRunAt = &t
				if !in.Enabled {
					in.NextRunAt = nil
				}
			}
		} else {
			in.NextRunAt = s.computeNext(in.Schedule, in.Enabled, s.now())
		}
		s.jobs[i] = in
		s.saveJobsLocked()
		return s.viewLocked(in), nil
	}
	return Job{}, ErrJobNotFound
}

// Delete 删除任务及其历史记录。
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrJobNotFound
	}
	s.jobs = append(s.jobs[:idx], s.jobs[idx+1:]...)
	kept := s.runs[:0]
	for _, r := range s.runs {
		if r.JobID != id {
			kept = append(kept, r)
		}
	}
	s.runs = kept
	s.saveJobsLocked()
	s.saveRunsLocked()
	return nil
}

// Runs 返回执行记录（新的在前），jobID 为空表示全部任务。
func (s *Store) Runs(jobID string, limit int) []Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	out := make([]Run, 0, limit)
	for _, r := range s.runs {
		if jobID != "" && r.JobID != jobID {
			continue
		}
		out = append(out, r)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// StartJob 手动立即运行任务（不改变其调度）。
func (s *Store) StartJob(id string) error {
	s.mu.Lock()
	idx := -1
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return ErrJobNotFound
	}
	if s.running[id] {
		s.mu.Unlock()
		return ErrAlreadyRunning
	}
	s.running[id] = true
	s.wg.Add(1)
	ctx := s.baseCtx
	s.mu.Unlock()
	go s.execute(ctx, id, "manual")
	return nil
}

// RunScheduler 运行调度循环，直到 ctx 被取消。
func (s *Store) RunScheduler(ctx context.Context) {
	s.mu.Lock()
	s.baseCtx = ctx
	s.mu.Unlock()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.cfg.Enabled {
				s.tick(ctx)
			}
		}
	}
}

// tick 检查并启动到期的任务。
func (s *Store) tick(ctx context.Context) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for i := range s.jobs {
		j := &s.jobs[i]
		if !j.Enabled || s.running[j.ID] || j.NextRunAt == nil {
			continue
		}
		if j.NextRunAt.After(now) {
			continue
		}
		// 先推进下一次触发时间，再启动执行，避免重复触发。
		if j.Schedule.Type == "boot" {
			j.NextRunAt = nil
		} else {
			next := nextRun(j.Schedule, now, s.started)
			if next.IsZero() {
				j.NextRunAt = nil
			} else {
				j.NextRunAt = &next
			}
		}
		changed = true
		s.running[j.ID] = true
		s.wg.Add(1)
		go s.execute(ctx, j.ID, "schedule")
	}
	if changed {
		s.saveJobsLocked()
	}
}

func (s *Store) execute(ctx context.Context, jobID, trigger string) {
	defer s.wg.Done()
	start := s.now()
	realStart := time.Now()

	var (
		job    Job
		exists bool
	)
	s.mu.Lock()
	for _, j := range s.jobs {
		if j.ID == jobID {
			job = j
			exists = true
			break
		}
	}
	s.mu.Unlock()

	var (
		ok       bool
		exitCode *int
		msg      string
		output   string
	)
	if !exists {
		ok = false
		msg = "任务已被删除"
	} else {
		func() {
			defer func() {
				if r := recover(); r != nil {
					ok = false
					msg = fmt.Sprintf("执行异常: %v", r)
					log.Printf("任务 %s(%s) 执行 panic: %v", job.Name, job.ID, r)
				}
			}()
			ok, exitCode, msg, output = runAction(ctx, s.cfg, job)
		}()
	}
	dur := time.Since(realStart)
	if dur < 0 {
		dur = 0
	}

	run := Run{
		JobID:      jobID,
		JobName:    job.Name,
		ActionType: job.Action.Type,
		Trigger:    trigger,
		StartedAt:  start,
		DurationMs: dur.Milliseconds(),
		OK:         ok,
		ExitCode:   exitCode,
		Message:    msg,
		Output:     truncateRunes(output, maxRunOutputLen),
	}
	log.Printf("任务 %s(%s) %s 完成 ok=%v exit=%v 耗时=%s：%s", job.Name, jobID, trigger, ok, drainInt(exitCode), dur.Round(time.Millisecond), msg)

	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, jobID)
	for i := range s.jobs {
		if s.jobs[i].ID != jobID {
			continue
		}
		j := &s.jobs[i]
		t := start
		j.LastRunAt = &t
		j.LastOK = &ok
		j.LastExitCode = exitCode
		j.LastDurationMs = dur.Milliseconds()
		j.LastMessage = msg
		j.RunCount++
		s.saveJobsLocked()
		break
	}
	if exists {
		s.runs = append([]Run{run}, s.runs...)
		if len(s.runs) > maxRunsKept {
			s.runs = s.runs[:maxRunsKept]
		}
		s.saveRunsLocked()
	}
}

func drainInt(p *int) any {
	if p == nil {
		return "-"
	}
	return *p
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "\n…（已截断）"
}

// WaitIdle 等待所有运行中的任务结束（测试辅助）。
func (s *Store) WaitIdle(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		n := len(s.running)
		s.mu.Unlock()
		if n == 0 {
			time.Sleep(20 * time.Millisecond)
			s.mu.Lock()
			still := len(s.running) == 0
			s.mu.Unlock()
			if still {
				return true
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	return false
}

// WaitShutdown 在 ctx 取消后等待运行中任务退出。
func (s *Store) WaitShutdown(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

// describeAction 生成动作的中文摘要。
func describeAction(a Action, cfg Config) string {
	switch a.Type {
	case "cmd":
		line := strings.TrimSpace(strings.SplitN(strings.ReplaceAll(a.Command, "\r\n", "\n"), "\n", 2)[0])
		line = truncateRunes(line, 48)
		if strings.Contains(strings.TrimSpace(a.Command), "\n") {
			line += " …"
		}
		return "执行命令：" + line
	case "backup":
		dest := a.Dest
		if dest == "" {
			dest = effectiveBackupDir(cfg)
		}
		extra := ""
		if a.Keep > 0 {
			extra = fmt.Sprintf("（保留 %d 份）", a.Keep)
		}
		return "备份 " + a.Source + " → " + dest + extra
	case "cleanup":
		extra := ""
		if a.DryRun {
			extra = "（演练）"
		}
		return fmt.Sprintf("清理 %s 中超过 %d 天的文件%s", a.Dir, a.OlderDays, extra)
	}
	return a.Type
}
