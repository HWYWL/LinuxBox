//go:build linux && arm64

package runtimeenv

import "embed"

// embeddedAssets 内嵌内置运行时资源：仅目标架构（aarch64）的 glibc 兼容层与 LuaJIT。
// x86_64 的 glibc/LuaJIT/libgcc_s 与 arm64 包无关，按构建标签排除以缩小包体（约 2 MB）。
//
//go:embed assets/glibc-aarch64.tar.gz assets/luajit-aarch64.tar.gz assets/ld-musl-aarch64.so.1.gz
var embeddedAssets embed.FS
