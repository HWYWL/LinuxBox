//go:build windows

package jobs

import "os/exec"

// setProcessGroup 在 Windows 上沿用默认取消行为（直接终止子进程），仅用于本地调试。
func setProcessGroup(cmd *exec.Cmd) {}
