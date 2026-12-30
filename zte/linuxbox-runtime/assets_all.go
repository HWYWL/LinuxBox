//go:build !linux || (!arm64 && !amd64)

package runtimeenv

import "embed"

// embeddedAssets 在非 Linux 开发机构建（Windows/macOS 上跑 go test）或其它架构上内嵌全部资源，
// 便于跨架构用例；Linux 目标构建走按架构裁剪的 assets_linux_<arch>.go。
//
//go:embed assets lib
var embeddedAssets embed.FS
