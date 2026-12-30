//go:build !linux

package terminal

import "errors"

// ptyHandle 在非 Linux 平台（本地 Windows/macOS 调试）不可用：接口保留以通过编译。
type ptyHandle struct{}

func ptySupported() bool { return false }

func startPTY(shell string, env []string, cwd string, cols, rows int) (*ptyHandle, error) {
	return nil, errors.New("当前平台不支持 PTY（仅 Linux 设备可用）")
}

func (p *ptyHandle) Pid() int                    { return 0 }
func (p *ptyHandle) Read(b []byte) (int, error)  { return 0, errors.New("unsupported") }
func (p *ptyHandle) Write(b []byte) (int, error) { return 0, errors.New("unsupported") }
func (p *ptyHandle) Wait() error                 { return nil }
func (p *ptyHandle) Resize(cols, rows int) error { return errors.New("unsupported") }
func (p *ptyHandle) Hangup() error               { return nil }
func (p *ptyHandle) KillGroup()                  {}
func (p *ptyHandle) ForegroundPgrp() int         { return -1 }
