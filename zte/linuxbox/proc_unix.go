//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// prepareProc 让子模块运行在独立进程组中，便于异常退出时整组清理。
func prepareProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// terminateProc 发送 SIGTERM，让子模块走优雅退出（终端关闭 PTY、任务落盘）。
func terminateProc(p *os.Process) error {
	if p == nil {
		return nil
	}
	return p.Signal(syscall.SIGTERM)
}

// forceKillProc 在宽限期后强杀整个子进程组。
func forceKillProc(p *os.Process) {
	if p == nil {
		return
	}
	_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
	_ = p.Kill()
}
