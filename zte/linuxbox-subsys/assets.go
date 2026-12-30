package subsys

import _ "embed"

//go:embed assets/udhcpc.script
var udhcpcScript string

//go:embed assets/icon.svg
var iconSVG []byte

// 宿主修复用的 musl 动态加载器（与运行环境共用同一份 Alpine musl 构建）。
// 宿主为 glibc（如中兴原厂固件）时缺少 /lib/ld-musl-<arch>.so.1，iproute2 等 musl 二进制
// 通过「加载器 --library-path <lib> <bin>」的包装脚本在宿主上运行，无需写只读根目录。
//
//go:embed assets/ld-musl-aarch64.so.1.gz
var muslLoaderAarch64Gz []byte

//go:embed assets/ld-musl-x86_64.so.1.gz
var muslLoaderX8664Gz []byte

// muslLoaderAsset 返回对应架构的 gzip 压缩 musl 加载器字节。
func muslLoaderAsset(arch string) []byte {
	if arch == "x86_64" {
		return muslLoaderX8664Gz
	}
	return muslLoaderAarch64Gz
}
