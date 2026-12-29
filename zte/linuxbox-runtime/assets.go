package main

import "embed"

// embeddedAssets 内嵌内置运行时资源：glibc 兼容层、LuaJIT 二进制与 x86_64 的 libgcc_s。
//
//go:embed assets lib
var embeddedAssets embed.FS
