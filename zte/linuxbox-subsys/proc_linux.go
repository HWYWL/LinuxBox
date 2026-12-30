//go:build linux

package subsys

import (
	"os"
	"os/exec"
	"syscall"
)

func setProcGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func termGroup(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
}

func killGroup(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

func termPid(pid int) {
	if pid > 1 {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
}

func killPid(pid int) {
	if pid > 1 {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func sysMknod(path string, mode uint32, dev uint32) error {
	return syscall.Mknod(path, mode, int(dev))
}

// mkChar 在 rootfs/dev 下创建字符设备节点。
func mkChar(path string, perm os.FileMode, major, minor uint32) error {
	dev := ((major & 0xfff) << 8) | (minor & 0xff) | ((minor & 0xfff00) << 12)
	return syscall.Mknod(path, syscall.S_IFCHR|uint32(perm.Perm()), int(dev))
}

func sysChown(path string, uid, gid int) error {
	return syscall.Lchown(path, uid, gid)
}

// sysDetach 让子进程脱离当前会话（udhcpc 等常驻守护进程用）。
func sysDetach(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}

func mkBlock(path string, perm os.FileMode, major, minor uint32) error {
	dev := ((major & 0xfff) << 8) | (minor & 0xff) | ((minor & 0xfff00) << 12)
	return syscall.Mknod(path, syscall.S_IFBLK|uint32(perm.Perm()), int(dev))
}

func mkFifo(path string, perm os.FileMode) error {
	return syscall.Mkfifo(path, uint32(perm.Perm()))
}

// sameFSDev 判断两个路径是否位于同一文件系统（stat st_dev）。
func sameFSDev(a, b string) bool {
	var sa, sb syscall.Stat_t
	if syscall.Stat(a, &sa) != nil || syscall.Stat(b, &sb) != nil {
		return false
	}
	return sa.Dev == sb.Dev
}
