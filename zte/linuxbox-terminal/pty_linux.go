//go:build linux

package terminal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// Linux 伪终端 ioctl 常量（asm-generic，arm64 / amd64 通用；不依赖 cgo / glibc）。
const (
	ioctlTIOCSPTLCK = 0x40045431 // _IOW('T', 0x31, int32)  解锁 /dev/ptmx 对应的从端
	ioctlTIOCGPTN   = 0x80045430 // _IOR('T', 0x30, uint32) 读取从端编号 /dev/pts/N
	ioctlTIOCSWINSZ = 0x5414     // 设置终端窗口大小（内核会向前台进程组发 SIGWINCH）
	ioctlTIOCGPGRP  = 0x540F     // 读取前台进程组 PGID
)

type winsize struct {
	Row, Col, X, Y uint16
}

// ptyHandle 持有一个伪终端主端与运行中的子进程。
type ptyHandle struct {
	master *os.File
	cmd    *exec.Cmd
	pid    int
}

func ptySupported() bool { return true }

func ioctlPtr(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}

// openPTY 通过 /dev/ptmx 分配一对伪终端（主端 + 从端）。
func openPTY() (master *os.File, slave *os.File, err error) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("打开 /dev/ptmx 失败: %w", err)
	}
	var unlock int32
	if err := ioctlPtr(m.Fd(), ioctlTIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		_ = m.Close()
		return nil, nil, fmt.Errorf("解锁伪终端失败: %w", err)
	}
	var n uint32
	if err := ioctlPtr(m.Fd(), ioctlTIOCGPTN, unsafe.Pointer(&n)); err != nil {
		_ = m.Close()
		return nil, nil, fmt.Errorf("读取伪终端编号失败: %w", err)
	}
	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = m.Close()
		return nil, nil, fmt.Errorf("打开 /dev/pts/%d 失败: %w", n, err)
	}
	return m, s, nil
}

func setWinsize(f *os.File, cols, rows int) error {
	cols = clampInt(cols, minCols, maxCols)
	rows = clampInt(rows, minRows, maxRows)
	ws := winsize{Row: uint16(rows), Col: uint16(cols)}
	return ioctlPtr(f.Fd(), ioctlTIOCSWINSZ, unsafe.Pointer(&ws))
}

// startPTY 分配伪终端并以登录 Shell（-l）方式启动子进程；子进程成为新会话首进程，
// 从端作为其控制终端与 fd 0/1/2，因此作业控制、Ctrl-C、SIGWINCH、窗口尺寸查询都正常。
func startPTY(shell string, env []string, cwd string, cols, rows int) (*ptyHandle, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	_ = setWinsize(master, cols, rows)

	cmd := exec.Command(shell, "-l")
	cmd.Env = env
	cmd.Dir = cwd
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, fmt.Errorf("启动 %s 失败: %w", shell, err)
	}
	// 父进程不再需要从端：关闭后，子进程全部退出时主端读取会返回 EOF/EIO。
	_ = slave.Close()
	return &ptyHandle{master: master, cmd: cmd, pid: cmd.Process.Pid}, nil
}

func (p *ptyHandle) Pid() int                    { return p.pid }
func (p *ptyHandle) Read(b []byte) (int, error)  { return p.master.Read(b) }
func (p *ptyHandle) Write(b []byte) (int, error) { return p.master.Write(b) }
func (p *ptyHandle) Wait() error                 { return p.cmd.Wait() }

// ForegroundPgrp 返回伪终端当前前台进程组；等于 Shell 自身 pid 表示 Shell 正停在提示符等待输入
// （前台有子进程运行如 vim/top/sleep 时，前台进程组是子进程的进程组）。失败返回 -1。
func (p *ptyHandle) ForegroundPgrp() int {
	if p.master == nil {
		return -1
	}
	var pgid int32
	if err := ioctlPtr(p.master.Fd(), ioctlTIOCGPGRP, unsafe.Pointer(&pgid)); err != nil {
		return -1
	}
	return int(pgid)
}

func (p *ptyHandle) Resize(cols, rows int) error {
	if p.master == nil {
		return errors.New("伪终端已关闭")
	}
	return setWinsize(p.master, cols, rows)
}

// Hangup 关闭主端：内核会向前台进程组发送 SIGHUP，Shell 随后退出。
func (p *ptyHandle) Hangup() error {
	if p.master == nil {
		return nil
	}
	return p.master.Close()
}

// KillGroup 强制清理会话进程：先杀 shell 所在进程组，再按 /proc/<pid>/stat 的 session 字段
// 清理同一会话内的其余进程（交互式 shell 的后台作业各自成组，仅 kill(-pid) 覆盖不到），
// 避免关闭标签页后遗留后台进程。对已退出的会话为空操作。
func (p *ptyHandle) KillGroup() {
	if p.master != nil {
		_ = p.master.Close()
	}
	if p.pid <= 0 {
		return
	}
	_ = syscall.Kill(-p.pid, syscall.SIGKILL)
	killSessionProcs(p.pid, os.Getpid())
}

// killSessionProcs 向会话号等于 sid 的所有进程发送 SIGKILL（跳过插件自身 self）。
func killSessionProcs(sid, self int) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	for _, ent := range entries {
		name := ent.Name()
		if name == "" || name[0] < '0' || name[0] > '9' {
			continue
		}
		pid, err := strconv.Atoi(name)
		if err != nil || pid == self {
			continue
		}
		raw, err := os.ReadFile("/proc/" + name + "/stat")
		if err != nil {
			continue
		}
		// 格式：pid (comm) state ppid pgrp session ... ；comm 可能含空格与括号，从最后一个 ')' 之后切分
		s := string(raw)
		i := strings.LastIndexByte(s, ')')
		if i < 0 || i+2 >= len(s) {
			continue
		}
		fields := strings.Fields(s[i+1:])
		if len(fields) < 4 {
			continue
		}
		sess, err := strconv.Atoi(fields[3])
		if err != nil || sess != sid {
			continue
		}
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}
