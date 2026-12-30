//go:build linux && amd64

package runtimeenv

import "embed"

// embeddedAssets 内嵌内置运行时资源：仅目标架构（x86_64）的 glibc 兼容层、LuaJIT 与 libgcc_s。
//
//go:embed assets/glibc-x86_64.tar.gz assets/luajit-x86_64.tar.gz assets/ld-musl-x86_64.so.1.gz lib/libgcc_s.so.1.x86_64
var embeddedAssets embed.FS
