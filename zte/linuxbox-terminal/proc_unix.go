//go:build !windows

package terminal

import (
	"errors"
	"os/exec"
	"syscall"
)

// signalName 返回常见信号的 SIGxxx 名称（syscall.Signal.String() 返回的是 "terminated"/"killed" 等描述词，不适合直接展示）。
func signalName(s syscall.Signal) string {
	switch s {
	case syscall.SIGHUP:
		return "SIGHUP"
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGQUIT:
		return "SIGQUIT"
	case syscall.SIGKILL:
		return "SIGKILL"
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGSEGV:
		return "SIGSEGV"
	case syscall.SIGPIPE:
		return "SIGPIPE"
	case syscall.SIGABRT:
		return "SIGABRT"
	case syscall.SIGALRM:
		return "SIGALRM"
	case syscall.SIGTSTP:
		return "SIGTSTP"
	case syscall.SIGCONT:
		return "SIGCONT"
	default:
		return s.String()
	}
}

// decodeExit 把 cmd.Wait 的错误解析为退出码与终止信号名（如 SIGKILL）。
func decodeExit(err error) (int, string) {
	if err == nil {
		return 0, ""
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if st, ok := ee.Sys().(syscall.WaitStatus); ok {
			if st.Signaled() {
				return 128 + int(st.Signal()), signalName(st.Signal())
			}
			return st.ExitStatus(), ""
		}
		return ee.ExitCode(), ""
	}
	return 1, ""
}
