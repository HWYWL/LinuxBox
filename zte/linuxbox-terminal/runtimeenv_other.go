//go:build !linux

package terminal

import "errors"

// runtimeEnvFiles 在非 Linux 平台没有运行环境模块的挂载/env.sh 约定，直接返回空。
func runtimeEnvFiles() []string { return nil }

// runtimeEnvHookSupported 非 Linux 平台不支持已打开会话的运行环境热更新。
func runtimeEnvHookSupported() bool { return false }

func prepareRuntimeEnvSyncDir() error { return errors.New("unsupported") }

func runtimeEnvFilePath(id string) string { return "" }

func writeRuntimeEnvUpdateFile(id, script string) error { return errors.New("unsupported") }

func cleanupRuntimeEnvSync(id string) {}
