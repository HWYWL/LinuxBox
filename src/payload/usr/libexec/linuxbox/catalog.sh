#!/bin/sh
# LinuxBox 镜像目录（供 linuxbox 命令与 install.sh 共用）
# 只包含镜像元数据与查询函数，不做任何写操作。
#
# 支持的系统与版本（镜像均来自清华镜像站，官方校验和已内置）：
#   Ubuntu 24.04.5 LTS / 22.04.5 LTS  (ubuntu-base, apt)   x86_64 / aarch64 / armv7
#   Alpine 3.22.8 / 3.20.9            (minirootfs, apk)   x86_64 / aarch64 / armv7 / armv6 / x86

# 识别宿主架构：设置 LBX_ARCH（Ubuntu 架构）/ LBX_TAG（Alpine 镜像标签）/ LBX_LABEL
# LBX_UBUNTU_SUPPORTED=1 表示该架构有可用的 Ubuntu Base 镜像（armv6 / 32位 x86 仅支持 Alpine）
lbx_arch() {
	LBX_ARCH=""; LBX_TAG=""; LBX_LABEL=""; LBX_UBUNTU_SUPPORTED=0
	case "$(uname -m)" in
		x86_64|amd64) LBX_ARCH=amd64; LBX_TAG=x86_64; LBX_LABEL="x86_64"; LBX_UBUNTU_SUPPORTED=1 ;;
		aarch64|arm64) LBX_ARCH=arm64; LBX_TAG=aarch64; LBX_LABEL="aarch64 (ARM64)"; LBX_UBUNTU_SUPPORTED=1 ;;
		armv7l|armv7|armv7-a|armv7b|armv8l) LBX_ARCH=armhf; LBX_TAG=armv7; LBX_LABEL="armv7 (32位 ARM)"; LBX_UBUNTU_SUPPORTED=1 ;;
		armv6l|armv6) LBX_ARCH=armhf; LBX_TAG=armhf; LBX_LABEL="armv6 (32位 ARM)"; LBX_UBUNTU_SUPPORTED=0 ;;
		i386|i486|i586|i686|x86) LBX_ARCH=i386; LBX_TAG=x86; LBX_LABEL="x86 (32位)"; LBX_UBUNTU_SUPPORTED=0 ;;
		*) return 1 ;;
	esac
	return 0
}

# img_lookup <os> <ver>：成功返回 0，并设置 IMG_* 变量
img_lookup() {
	_os="$1"; _ver="$2"
	lbx_arch || return 1
	case "${_os}" in
		ubuntu) [ "$LBX_UBUNTU_SUPPORTED" = 1 ] || return 1 ;;
	esac
	IMG_OS="$_os"; IMG_VER="$_ver"; IMG_FAMILY=""; IMG_BRANCH=""
	IMG_LABEL=""; IMG_PRETTY=""; IMG_FILE=""; IMG_MIRRORS=""
	IMG_SHA=""; IMG_SIZE=0; IMG_INSTALLED_MB=0
	case "${_os}:${_ver}" in
		ubuntu:24.04.5)
			IMG_FAMILY="ubuntu"; IMG_LABEL="24.04 LTS"; IMG_PRETTY="Ubuntu 24.04.5 LTS"
			IMG_FILE="ubuntu-base-24.04.5-base-$LBX_ARCH.tar.gz"
			IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/ubuntu-cdimage/ubuntu-base/releases/24.04/release https://cdimage.ubuntu.com/ubuntu-base/releases/24.04/release"
			case "$LBX_ARCH" in
				amd64) IMG_SHA="e77b6f10c2590cef872b33ee9f635a0e3fd1f57fb074c0e52b5c7f56147a0c86"; IMG_SIZE=30028293 ;;
				arm64) IMG_SHA="a91d5a93010193712d346d761372b7c9db6dfcf093893161c64ca107f05914f2"; IMG_SIZE=29936675 ;;
				armhf) IMG_SHA="4fcee4d278f1c5232e085a021a85e4c6cef3853557a88d98ff380b5e5d5841bb"; IMG_SIZE=27120839 ;;
			esac
			IMG_INSTALLED_MB=430
			;;
		ubuntu:22.04.5)
			IMG_FAMILY="ubuntu"; IMG_LABEL="22.04 LTS"; IMG_PRETTY="Ubuntu 22.04.5 LTS"
			IMG_FILE="ubuntu-base-22.04.5-base-$LBX_ARCH.tar.gz"
			IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/ubuntu-cdimage/ubuntu-base/releases/22.04/release https://cdimage.ubuntu.com/ubuntu-base/releases/22.04/release"
			case "$LBX_ARCH" in
				amd64) IMG_SHA="242cd8898b33ea806ef5f13b1076ed7c76f9f989d18384452f7166692438ff1a"; IMG_SIZE=29832285 ;;
				arm64) IMG_SHA="075d4abd2817a5023ab0a82f5cb314c5ec0aa64a9c0b40fd3154ca3bfdae979f"; IMG_SIZE=27671306 ;;
				armhf) IMG_SHA="fd77cb0659326b75c08ce06b6b8649d2e13ef9a704a8e9212fec32cb97d42add"; IMG_SIZE=26885935 ;;
			esac
			IMG_INSTALLED_MB=360
			;;
		alpine:3.22.8)
			IMG_FAMILY="alpine"; IMG_BRANCH="3.22"; IMG_LABEL="3.22 稳定版"; IMG_PRETTY="Alpine Linux 3.22.8"
			IMG_FILE="alpine-minirootfs-3.22.8-$LBX_TAG.tar.gz"
			IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/alpine/v3.22/releases/$LBX_TAG https://mirrors.aliyun.com/alpine/v3.22/releases/$LBX_TAG https://dl-cdn.alpinelinux.org/alpine/v3.22/releases/$LBX_TAG"
			case "$LBX_TAG" in
				x86_64) IMG_SHA="2d7f46af9b7e86ad64ebeba3fe9b75b62dd5b259e708afb2ab21268f627696e5"; IMG_SIZE=3647469 ;;
				aarch64) IMG_SHA="36091efacd083c1cf5a8c837272530bff4fc72db1fbfdef559f52de0d890bca4"; IMG_SIZE=3971704 ;;
				armv7) IMG_SHA="a641f002abf617db94379110ffa798e0ed9903dbcec2bb1caa79df1fc7af8e8c"; IMG_SIZE=3130793 ;;
				armhf) IMG_SHA="1eba584655d74b4705ad2b3260aea0265644b1cc1acee10a0cba1b5d7aa8196b"; IMG_SIZE=3378398 ;;
				x86) IMG_SHA="8e30123124a53fde96125d4c45818f1c20adfcc32c7de7bfb0e3bc7c1b4d8f6e"; IMG_SIZE=3482553 ;;
			esac
			IMG_INSTALLED_MB=30
			;;
		alpine:3.20.9)
			IMG_FAMILY="alpine"; IMG_BRANCH="3.20"; IMG_LABEL="3.20 长期支持"; IMG_PRETTY="Alpine Linux 3.20.9"
			IMG_FILE="alpine-minirootfs-3.20.9-$LBX_TAG.tar.gz"
			IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/alpine/v3.20/releases/$LBX_TAG https://mirrors.aliyun.com/alpine/v3.20/releases/$LBX_TAG https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/$LBX_TAG"
			case "$LBX_TAG" in
				x86_64) IMG_SHA="ad094d86f5ae5189d4236524e8ebe042c42b3d4d8555825664cea34e103886ff"; IMG_SIZE=3492459 ;;
				aarch64) IMG_SHA="7e8b4adbf33b1363b90b50e614bbe7bf3d2c8863f9f1718cbc65a883b27c2f43"; IMG_SIZE=3949657 ;;
				armv7) IMG_SHA="717bb0fab85b7db95e0b856bd3582db2e7acfef963843c1d5d623153e265a122"; IMG_SIZE=3017760 ;;
				armhf) IMG_SHA="a1c8d9ee2da3c3fd38b5ed640f8f29907c77cef310487309b77a5726a19fd4a6"; IMG_SIZE=3258224 ;;
				x86) IMG_SHA="80f170036c4c546fd7e69482e526fd929033480f182f97f87a1f03405bb85f99"; IMG_SIZE=3351041 ;;
			esac
			IMG_INSTALLED_MB=28
			;;
		*) return 1 ;;
	esac
	IMG_SIZE_MB=$(awk -v b="$IMG_SIZE" 'BEGIN{printf "%.1f", b/1048576}')
	return 0
}

# lbx_infer_installed <rootfs>：从标记/系统信息推断当前已装系统，设置 INF_OS / INF_VER
lbx_infer_installed() {
	_r="$1"
	[ -x "$_r/bin/sh" ] || return 1
	_os=""; _ver=""
	if [ -f "$_r/.linuxbox-image" ]; then
		_m=$(head -n 1 "$_r/.linuxbox-image" 2>/dev/null)
		if grep -q '^os=' "$_r/.linuxbox-image" 2>/dev/null; then
			_os=$(sed -n 's/^os=//p' "$_r/.linuxbox-image" | head -1)
			_ver=$(sed -n 's/^ver=//p' "$_r/.linuxbox-image" | head -1)
		else
			# 0.1.x 旧标记：单行镜像文件名
			case "$_m" in
				ubuntu-base-*)
					_os="ubuntu"
					_ver=$(printf '%s' "$_m" | sed -n 's/^ubuntu-base-\([0-9][0-9.]*\)-base-.*$/\1/p')
					;;
				alpine-minirootfs-*)
					_os="alpine"
					_ver=$(printf '%s' "$_m" | sed -n 's/^alpine-minirootfs-\([0-9][0-9.]*\)-.*$/\1/p')
					;;
			esac
		fi
	fi
	if [ -f "$_r/etc/os-release" ]; then
		[ -n "$_os" ] || {
			if grep -qs '^ID=alpine' "$_r/etc/os-release"; then _os="alpine"; else _os="ubuntu"; fi
		}
		[ -n "$_ver" ] && : || _ver=$(sed -n 's/^VERSION_ID=//p' "$_r/etc/os-release" | tr -d '"' | head -1)
	fi
	[ -n "$_os" ] && [ -n "$_ver" ] || return 1
	INF_OS="$_os"; INF_VER="$_ver"
	return 0
}

# 输出目录 JSON（给 LuCI 页面与 CLI 使用）
# 输出目录 JSON（给 LuCI 页面与 CLI 使用）
catalog_json() {
	lbx_arch || { printf '%s\n' '{"ok":false,"error":"unsupported arch"}'; return 1; }
	local u24_mb="" u24_inst="" u22_mb="" u22_inst=""
	local a322_mb="" a322_inst="" a320_mb="" a320_inst=""
	local j_ubu="" j_alp="" systems="" def_os="alpine" def_ver="3.22.8"

	if img_lookup ubuntu 24.04.5; then
		u24_mb="$IMG_SIZE_MB"; u24_inst="$IMG_INSTALLED_MB"
		if img_lookup ubuntu 22.04.5; then
			u22_mb="$IMG_SIZE_MB"; u22_inst="$IMG_INSTALLED_MB"
		fi
		j_ubu=$(cat <<EOF
    {
      "id": "ubuntu",
      "name": "Ubuntu",
      "tagline": "最流行的通用 Linux · apt 生态",
      "desc": "软件兼容性最好，绝大多数 Linux 教程与一键脚本可直接使用，适合开发、Docker 客户端与自建服务。",
      "color": "#E95420",
      "color2": "#FF8A3D",
      "family": "ubuntu",
      "tags": ["apt", "glibc", "LTS"],
      "versions": [
        { "ver": "24.04.5", "label": "24.04 LTS", "codename": "Noble Numbat", "size_mb": "$u24_mb", "installed_mb": "$u24_inst", "lts": true, "recommended": true, "note": "最新 LTS" },
        { "ver": "22.04.5", "label": "22.04 LTS", "codename": "Jammy Jellyfish", "size_mb": "$u22_mb", "installed_mb": "$u22_inst", "lts": true, "recommended": false, "note": "更省资源" }
      ]
    }
EOF
)
	fi

	if img_lookup alpine 3.22.8; then
		a322_mb="$IMG_SIZE_MB"; a322_inst="$IMG_INSTALLED_MB"
		if img_lookup alpine 3.20.9; then
			a320_mb="$IMG_SIZE_MB"; a320_inst="$IMG_INSTALLED_MB"
		fi
		j_alp=$(cat <<EOF
    {
      "id": "alpine",
      "name": "Alpine",
      "tagline": "超轻量 musl · apk 生态",
      "desc": "极简高安全性的 Linux，镜像仅数 MB，内存占用低，适合路由器等资源有限的设备跑轻量服务。",
      "color": "#0D597F",
      "color2": "#35C2E8",
      "family": "alpine",
      "tags": ["apk", "musl", "极速安装"],
      "versions": [
        { "ver": "3.22.8", "label": "3.22 稳定版", "codename": "latest stable", "size_mb": "$a322_mb", "installed_mb": "$a322_inst", "lts": false, "recommended": true, "note": "约 30 秒装完" },
        { "ver": "3.20.9", "label": "3.20 长期支持", "codename": "LTS", "size_mb": "$a320_mb", "installed_mb": "$a320_inst", "lts": true, "recommended": false, "note": "LTS" }
      ]
    }
EOF
)
	fi

	[ -n "$j_alp" ] || { printf '%s\n' '{"ok":false,"error":"no image for arch"}'; return 1; }
	if [ -n "$j_ubu" ]; then
		def_os="ubuntu"; def_ver="24.04.5"
		systems="$j_ubu,
$j_alp"
	else
		def_os="alpine"; def_ver="3.22.8"
		systems="$j_alp"
	fi

	cat <<EOF
{
  "ok": true,
  "arch": "$LBX_ARCH",
  "arch_label": "$LBX_LABEL",
  "arch_raw": "$(uname -m)",
  "ubuntu_supported": $LBX_UBUNTU_SUPPORTED,
  "default": { "os": "$def_os", "ver": "$def_ver" },
  "systems": [
$systems
  ]
}
EOF
}