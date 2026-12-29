//go:build windows

package main

import (
	"os"
	"os/exec"
)

// prepareProc Windows 下不做进程组处理（仅用于本地开发与单测）。
func prepareProc(cmd *exec.Cmd) {}

// terminateProc Windows 不支持 SIGTERM，直接结束进程。
func terminateProc(p *os.Process) error {
	if p == nil {
		return nil
	}
	return p.Kill()
}

// forceKillProc 同 terminateProc。
func forceKillProc(p *os.Process) {
	if p == nil {
		return
	}
	_ = p.Kill()
}
