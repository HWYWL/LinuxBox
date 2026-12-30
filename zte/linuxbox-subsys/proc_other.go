//go:build !linux

package subsys

import (
	"os"
	"os/exec"
)

func setProcGroup(cmd *exec.Cmd) {}
func termGroup(cmd *exec.Cmd)    {}
func killGroup(cmd *exec.Cmd)    {}
func termPid(pid int)            {}
func killPid(pid int)            {}
func pidAlive(pid int) bool      { return false }
func sysMknod(path string, mode uint32, dev uint32) error {
	return nil
}
func mkChar(path string, perm os.FileMode, major, minor uint32) error { return nil }
func sysChown(path string, uid, gid int) error                        { return nil }
func sysDetach(cmd *exec.Cmd)                                         {}

func mkBlock(path string, perm os.FileMode, major, minor uint32) error { return nil }
func mkFifo(path string, perm os.FileMode) error                       { return nil }

func sameFSDev(a, b string) bool { return false }
