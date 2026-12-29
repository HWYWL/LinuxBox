//go:build windows

package main

// diskInfo 在 Windows 上仅用于本地界面联调，不做容量检测。
func diskInfo(string) DiskInfo { return DiskInfo{} }
