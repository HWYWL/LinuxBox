//go:build !linux

package terminal

// runtimeEnvFiles 在非 Linux 平台没有运行环境模块的挂载/env.sh 约定，直接返回空。
func runtimeEnvFiles() []string { return nil }
