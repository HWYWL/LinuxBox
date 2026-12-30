package jobs

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	maxActionNameLen  = 64
	maxCommandBytes   = 4096
	maxBackupEntries  = 20000
	maxBackupRawBytes = 512 << 20
	maxCmdOutputBytes = 8 << 10
	maxCleanupList    = 50
)

// protectedCleanupRoots 禁止清理动作触碰的系统目录（含子树，除非位于插件自身数据/USB/备份目录内）。
var protectedCleanupRoots = []string{
	"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/lib32",
	"/proc", "/sys", "/dev", "/overlay", "/rom", "/boot", "/www",
	"/Plugin", "/status",
}

// normalizeAction 校验并规范化动作配置；defaultTimeout 为命令默认超时（秒）。
func normalizeAction(a *Action, cfg Config) error {
	a.Type = strings.ToLower(strings.TrimSpace(a.Type))
	switch a.Type {
	case "cmd":
		cmd := strings.TrimSpace(a.Command)
		if cmd == "" {
			return fmt.Errorf("命令内容不能为空")
		}
		if len(cmd) > maxCommandBytes {
			return fmt.Errorf("命令内容过长（最多 %d 字节）", maxCommandBytes)
		}
		timeout := a.TimeoutS
		if timeout == 0 {
			timeout = cfg.DefaultTimeoutS
		}
		if timeout < minTimeoutS || timeout > maxTimeoutS {
			return fmt.Errorf("命令超时必须在 %d–%d 秒之间", minTimeoutS, maxTimeoutS)
		}
		*a = Action{Type: "cmd", Command: cmd, TimeoutS: timeout}
	case "backup":
		src := strings.TrimSpace(a.Source)
		if src == "" {
			return fmt.Errorf("备份源路径不能为空")
		}
		if !filepath.IsAbs(src) {
			return fmt.Errorf("备份源路径必须是绝对路径")
		}
		src = filepath.Clean(src)
		if isRootPath(src) {
			return fmt.Errorf("不支持备份根目录，请指定具体文件或目录")
		}
		dest := strings.TrimSpace(a.Dest)
		if dest != "" {
			if !filepath.IsAbs(dest) {
				return fmt.Errorf("备份目标目录必须是绝对路径")
			}
			dest = filepath.Clean(dest)
		}
		prefix := strings.TrimSpace(a.Prefix)
		if prefix == "" {
			prefix = "backup"
		}
		if !validPrefix(prefix) {
			return fmt.Errorf("备份文件名前缀只能包含字母、数字、点、下划线和短横线（1–32 位）")
		}
		if a.Keep < 0 || a.Keep > 100 {
			return fmt.Errorf("备份保留份数必须在 0–100 之间（0 表示不清理）")
		}
		*a = Action{Type: "backup", Source: src, Dest: dest, Prefix: prefix, Keep: a.Keep}
	case "cleanup":
		dir := strings.TrimSpace(a.Dir)
		if dir == "" {
			return fmt.Errorf("清理目录不能为空")
		}
		if !filepath.IsAbs(dir) {
			return fmt.Errorf("清理目录必须是绝对路径")
		}
		dir = filepath.Clean(dir)
		if err := checkCleanupDir(dir, cfg); err != nil {
			return err
		}
		pattern := strings.TrimSpace(a.Pattern)
		if pattern == "" {
			pattern = "*"
		}
		if _, err := filepath.Match(pattern, "x"); err != nil {
			return fmt.Errorf("文件名通配符无效：%q", pattern)
		}
		if a.OlderDays < 1 || a.OlderDays > 3650 {
			return fmt.Errorf("保留天数必须在 1–3650 之间")
		}
		*a = Action{Type: "cleanup", Dir: dir, Pattern: pattern, OlderDays: a.OlderDays, Recursive: a.Recursive, DryRun: a.DryRun}
	default:
		return fmt.Errorf("不支持的动作类型 %q", a.Type)
	}
	return nil
}

func isRootPath(p string) bool {
	if p == "/" || p == `\` {
		return true
	}
	if runtime.GOOS == "windows" {
		v := filepath.VolumeName(p)
		return v != "" && strings.TrimRight(p, `\/`) == strings.TrimRight(v, `\/`)
	}
	return false
}

func validPrefix(p string) bool {
	if len(p) < 1 || len(p) > 32 {
		return false
	}
	for _, r := range p {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func isWithinPath(p, base string) bool {
	if base == "" || p == "" {
		return false
	}
	p = filepath.Clean(p)
	base = filepath.Clean(base)
	if p == base {
		return true
	}
	return strings.HasPrefix(p, base+string(filepath.Separator))
}

func allowedCleanupDirs(cfg Config) []string {
	list := []string{cfg.DataDir, effectiveDataDir(cfg), cfg.USBDataDir, cfg.USBDir, effectiveBackupDir(cfg)}
	out := make([]string, 0, len(list))
	for _, d := range list {
		if d != "" {
			out = append(out, filepath.Clean(d))
		}
	}
	return out
}

// checkCleanupDir 校验清理目录：插件自身数据/USB/备份目录始终允许，其余不得触碰系统受保护目录。
func checkCleanupDir(dir string, cfg Config) error {
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("清理目录必须是绝对路径")
	}
	if runtime.GOOS == "windows" {
		if isRootPath(dir) {
			return fmt.Errorf("不能清理根目录")
		}
		return nil
	}
	if dir == "/" {
		return fmt.Errorf("不能清理根目录")
	}
	for _, a := range allowedCleanupDirs(cfg) {
		if isWithinPath(dir, a) {
			return nil
		}
	}
	for _, p := range protectedCleanupRoots {
		if dir == p || strings.HasPrefix(dir, p+"/") {
			return fmt.Errorf("系统目录受保护，禁止清理：%s", p)
		}
		// 目录是受保护目录的上级（如 / 已单独处理；此处防御性保留）也拒绝。
		if strings.HasPrefix(p, dir+"/") {
			return fmt.Errorf("不能清理包含系统目录 %s 的上级目录", p)
		}
	}
	return nil
}

// runAction 执行任务动作，返回 (ok, exitCode, 摘要消息, 输出)。
func runAction(ctx context.Context, cfg Config, job Job) (ok bool, exitCode *int, message string, output string) {
	switch job.Action.Type {
	case "cmd":
		return runCmd(ctx, cfg, job)
	case "backup":
		return runBackup(ctx, cfg, job)
	case "cleanup":
		return runCleanup(ctx, cfg, job)
	default:
		return false, nil, "不支持的动作类型：" + job.Action.Type, ""
	}
}

// capWriter 仅保留前 limit 字节，并统计被丢弃的字节数。
type capWriter struct {
	buf     []byte
	limit   int
	dropped int
}

func (w *capWriter) Write(p []byte) (int, error) {
	if len(w.buf) < w.limit {
		n := w.limit - len(w.buf)
		if n > len(p) {
			n = len(p)
		}
		w.buf = append(w.buf, p[:n]...)
		w.dropped += len(p) - n
	} else {
		w.dropped += len(p)
	}
	return len(p), nil
}

func (w *capWriter) String() string {
	s := string(w.buf)
	if w.dropped > 0 {
		s += fmt.Sprintf("\n…（输出过长，已截断 %d 字节）", w.dropped)
	}
	return s
}

func runCmd(ctx context.Context, cfg Config, job Job) (bool, *int, string, string) {
	timeout := job.Action.TimeoutS
	if timeout <= 0 {
		timeout = cfg.DefaultTimeoutS
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(cctx, "cmd", "/C", job.Action.Command)
	} else {
		cmd = exec.CommandContext(cctx, "/bin/sh", "-c", job.Action.Command)
	}
	cmd.Env = append(os.Environ(),
		"LBX_JOB_ID="+job.ID,
		"LBX_JOB_NAME="+job.Name,
		"LBX_DATA_DIR="+effectiveDataDir(cfg),
		"LBX_BACKUP_DIR="+effectiveBackupDir(cfg),
	)
	cmd.Dir = workDir(cfg)
	setProcessGroup(cmd)
	cw := &capWriter{limit: maxCmdOutputBytes}
	cmd.Stdout = cw
	cmd.Stderr = cw

	err := cmd.Run()
	out := cw.String()
	if cctx.Err() == context.DeadlineExceeded {
		return false, nil, fmt.Sprintf("执行超时（%d 秒），进程已终止", timeout), out
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code := ee.ExitCode()
			if code < 0 {
				code = 1
			}
			return false, &code, fmt.Sprintf("命令以退出码 %d 结束", code), out
		}
		if ctx.Err() != nil {
			return false, nil, "插件正在停止，命令已取消", out
		}
		return false, nil, "启动命令失败：" + err.Error(), out
	}
	code := 0
	return true, &code, "命令执行成功", out
}

// runBackup 将源路径打包为 tar.gz 写入备份目录，并按 Keep 清理旧备份。
func runBackup(ctx context.Context, cfg Config, job Job) (bool, *int, string, string) {
	a := job.Action
	src := filepath.Clean(a.Source)
	st, err := os.Stat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil, "备份源路径不存在：" + src, ""
		}
		return false, nil, "无法访问备份源：" + err.Error(), ""
	}
	destDir := a.Dest
	if destDir == "" {
		destDir = effectiveBackupDir(cfg)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return false, nil, "创建备份目录失败：" + err.Error(), ""
	}
	prefix := a.Prefix
	if prefix == "" {
		prefix = "backup"
	}
	name := fmt.Sprintf("%s-%s.tar.gz", prefix, time.Now().Format("20060102-150405"))
	final := filepath.Join(destDir, name)
	tmp := filepath.Join(destDir, "."+name+".tmp")

	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return false, nil, "创建备份文件失败：" + err.Error(), ""
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	entries := 0
	var rawBytes int64

	top := filepath.Base(src)
	destAbs := filepath.Clean(destDir)
	fail := func(msg string) (bool, *int, string, string) {
		_ = tw.Close()
		_ = gz.Close()
		return false, nil, msg, ""
	}

	// 若源是普通文件，则以该文件名作为唯一条目。
	if !st.IsDir() {
		if ctx.Err() != nil {
			return fail("插件正在停止，备份已取消")
		}
		if err := addFileToTar(tw, src, top, st); err != nil {
			return fail("写入备份失败：" + err.Error())
		}
		entries = 1
		rawBytes = st.Size()
	} else {
		addErr := filepath.WalkDir(src, func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// 备份目录位于源目录内时跳过它，避免自我打包。
			if isWithinPath(p, destAbs) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			rel, rerr := filepath.Rel(src, p)
			if rerr != nil {
				return rerr
			}
			arcname := top
			if rel != "." {
				arcname = top + "/" + filepath.ToSlash(rel)
			}
			t := d.Type()
			switch {
			case t&fs.ModeSymlink != 0:
				return nil // 不跟随也不打包符号链接
			case d.IsDir():
				info, ierr := d.Info()
				if ierr != nil {
					return ierr
				}
				hdr, herr := tar.FileInfoHeader(info, "")
				if herr != nil {
					return herr
				}
				hdr.Name = arcname + "/"
				hdr.Uid, hdr.Gid = 0, 0
				hdr.Uname, hdr.Gname = "", ""
				if err := tw.WriteHeader(hdr); err != nil {
					return err
				}
				entries++
				return nil
			case t.IsRegular():
				info, ierr := d.Info()
				if ierr != nil {
					return ierr
				}
				entries++
				if entries > maxBackupEntries {
					return fmt.Errorf("条目数超过上限 %d", maxBackupEntries)
				}
				rawBytes += info.Size()
				if rawBytes > maxBackupRawBytes {
					return fmt.Errorf("原始大小超过上限 %d MiB", maxBackupRawBytes>>20)
				}
				return addFileToTar(tw, p, arcname, info)
			default:
				return nil // 跳过设备、管道等非常规文件
			}
		})
		if addErr != nil {
			if errors.Is(addErr, context.Canceled) || ctx.Err() != nil {
				return fail("插件正在停止，备份已取消")
			}
			return fail("打包备份失败：" + addErr.Error())
		}
	}

	if err := tw.Close(); err != nil {
		return fail("完成备份失败：" + err.Error())
	}
	if err := gz.Close(); err != nil {
		return fail("完成备份失败：" + err.Error())
	}
	if err := f.Close(); err != nil {
		return fail("写入备份失败：" + err.Error())
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		cleanupTmp = false
		return fail("保存备份文件失败：" + err.Error())
	}
	cleanupTmp = false

	var finalSize int64
	if fi, err := os.Stat(final); err == nil {
		finalSize = fi.Size()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "已备份 %s → %s\n条目 %d 个，原始大小 %s，压缩后 %s", src, final, entries, humanSize(rawBytes), humanSize(finalSize))

	// 按保留份数清理旧备份（仅删除匹配 prefix-*.tar.gz 的文件）。
	if a.Keep > 0 {
		removed, keepErr := pruneBackups(destDir, prefix, a.Keep)
		if len(removed) > 0 {
			fmt.Fprintf(&b, "\n已清理 %d 个旧备份：%s", len(removed), strings.Join(removed, ", "))
		}
		if keepErr != nil {
			fmt.Fprintf(&b, "\n清理旧备份时出错：%v", keepErr)
		}
	}
	return true, nil, fmt.Sprintf("备份完成：%d 条目，%s → %s", entries, humanSize(finalSize), name), b.String()
}

func addFileToTar(tw *tar.Writer, path, arcname string, info os.FileInfo) error {
	hdr, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	hdr.Name = arcname
	hdr.Uid, hdr.Gid = 0, 0
	hdr.Uname, hdr.Gname = "", ""
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, f)
	return err
}

// pruneBackups 在 destDir 中保留最新的 keep 份 prefix-*.tar.gz，返回被删除的文件名。
func pruneBackups(destDir, prefix string, keep int) ([]string, error) {
	ents, err := os.ReadDir(destDir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if !strings.HasPrefix(n, prefix+"-") || !strings.HasSuffix(n, ".tar.gz") {
			continue
		}
		names = append(names, n)
	}
	if len(names) <= keep {
		return nil, nil
	}
	// 文件名带时间戳 YYYYMMDD-HHMMSS，字典序即时间序。
	sortStringsAsc(names)
	removed := make([]string, 0, len(names)-keep)
	var firstErr error
	for _, n := range names[:len(names)-keep] {
		if err := os.Remove(filepath.Join(destDir, n)); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed = append(removed, n)
	}
	return removed, firstErr
}

func sortStringsAsc(a []string) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// runCleanup 删除目录中匹配通配符且早于指定天数的普通文件。
func runCleanup(ctx context.Context, cfg Config, job Job) (bool, *int, string, string) {
	a := job.Action
	dir := filepath.Clean(a.Dir)
	if err := checkCleanupDir(dir, cfg); err != nil {
		return false, nil, err.Error(), ""
	}
	pattern := a.Pattern
	if pattern == "" {
		pattern = "*"
	}
	fi, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil, "清理目录不存在：" + dir, ""
		}
		return false, nil, "无法访问清理目录：" + err.Error(), ""
	}
	if !fi.IsDir() {
		return false, nil, "清理路径不是目录：" + dir, ""
	}
	cutoff := time.Now().Add(-time.Duration(a.OlderDays) * 24 * time.Hour)

	var (
		scanned  int
		matched  int
		removed  int
		freed    int64
		listed   []string
		warnings []string
	)
	handle := func(p string, d fs.DirEntry) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		scanned++
		okm, merr := filepath.Match(pattern, d.Name())
		if merr != nil || !okm {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			warnings = append(warnings, fmt.Sprintf("跳过 %s：%v", p, ierr))
			return nil
		}
		if !info.ModTime().Before(cutoff) {
			return nil
		}
		matched++
		if len(listed) < maxCleanupList {
			if a.DryRun {
				listed = append(listed, "将删除: "+p)
			} else {
				listed = append(listed, "已删除: "+p)
			}
		}
		if a.DryRun {
			removed++
			freed += info.Size()
			return nil
		}
		if rerr := os.Remove(p); rerr != nil {
			warnings = append(warnings, fmt.Sprintf("删除失败 %s：%v", p, rerr))
			return nil
		}
		removed++
		freed += info.Size()
		return nil
	}

	if a.Recursive {
		werr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("跳过 %s：%v", p, err))
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if p == dir {
				return nil
			}
			return handle(p, d)
		})
		if werr != nil && ctx.Err() != nil {
			return false, nil, "插件正在停止，清理已取消", strings.Join(listed, "\n")
		}
	} else {
		ents, rerr := os.ReadDir(dir)
		if rerr != nil {
			return false, nil, "读取目录失败：" + rerr.Error(), ""
		}
		for _, d := range ents {
			_ = handle(filepath.Join(dir, d.Name()), d)
		}
	}

	var b strings.Builder
	if len(listed) > 0 {
		b.WriteString(strings.Join(listed, "\n"))
		if matched > len(listed) {
			fmt.Fprintf(&b, "\n… 其余 %d 个未列出", matched-len(listed))
		}
		b.WriteString("\n")
	}
	if len(warnings) > 0 {
		for _, w := range warnings {
			b.WriteString(w + "\n")
		}
	}
	verb, freedLabel := "删除", "释放"
	if a.DryRun {
		verb, freedLabel = "将删除", "可释放"
	}
	fmt.Fprintf(&b, "扫描 %d 个文件，匹配 %d 个，%s %d 个，%s %s", scanned, matched, verb, removed, freedLabel, humanSize(freed))
	msg := fmt.Sprintf("清理完成：%d 个文件，释放 %s", removed, humanSize(freed))
	if a.DryRun {
		msg = fmt.Sprintf("演练完成：将删除 %d 个文件，可释放 %s", removed, humanSize(freed))
	}
	return true, nil, msg, b.String()
}

func humanSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	v := float64(n)
	i := -1
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
