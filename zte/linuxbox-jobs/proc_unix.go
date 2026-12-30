//go:build !windows

package jobs

import (
	"os/exec"
	"syscall"
	"time"
)

// setProcessGroup 让命令在独立进程组中运行，超时/取消时整组终止，避免遗留子进程。
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
}
