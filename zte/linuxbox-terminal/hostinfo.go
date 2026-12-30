package terminal

import "os"

// 平台无关的小包装，便于测试替换（当前直接调用 os 包）。
func osHostname() (string, error) { return os.Hostname() }

func osGetpid() int { return os.Getpid() }

func osGetuid() int { return os.Getuid() }
