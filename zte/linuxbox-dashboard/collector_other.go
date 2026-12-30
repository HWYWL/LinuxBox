//go:build !linux

package dashboard

import (
	"os"
	"runtime"
)

func metricsSupported() bool { return false }

func staticInfo() StaticInfo {
	hostname, _ := os.Hostname()
	return StaticInfo{
		Hostname: hostname,
		Model:    runtime.GOOS,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Cores:    runtime.NumCPU(),
	}
}

// readRaw 在非 Linux 平台返回空指标（仅用于本地开发调试与单元测试；/proc 与 /sys 不存在）。
func readRaw() rawSample {
	return rawSample{
		mem:   map[string]uint64{},
		net:   map[string]netCounters{},
		disks: []DiskStat{},
		temps: []TempSensor{},
		procs: []rawProc{},
	}
}
