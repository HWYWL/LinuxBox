//go:build windows

package terminal

import (
	"errors"
	"os/exec"
)

// decodeExit 把 cmd.Wait 的错误解析为退出码（Windows 无信号概念）。仅用于本地调试编译。
func decodeExit(err error) (int, string) {
	if err == nil {
		return 0, ""
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), ""
	}
	return 1, ""
}
