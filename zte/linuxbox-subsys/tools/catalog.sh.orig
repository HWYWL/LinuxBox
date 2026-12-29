#!/bin/sh
# LinuxBox 镜像目录（供 linuxbox 命令与 install.sh 共用）
# 只包含镜像元数据与查询函数，不做任何写操作。
#
# 支持的系统与版本：
#   Ubuntu 26.04.1 / 24.04.5 / 22.04.5  (ubuntu-base, apt)      amd64 / arm64 / armhf
#   Debian 13 (trixie) / 12 (bookworm)  (LXC rootfs, apt)       amd64 / arm64 / armhf
#   Alpine 3.22.8 / 3.20.9              (minirootfs, apk)       x86_64 / aarch64 / armv7 / armhf / x86
#   Fedora 45                           (Container Minimal, dnf) x86_64 / aarch64
#   Rocky Linux 10 / 9 / 8              (Container Minimal/Base, dnf) x86_64 / aarch64
#   openEuler 24.03 LTS SP4 / 22.03 LTS SP4 / 26.09 / 25.09 (docker_img, dnf) x86_64 / aarch64
#   Anolis OS 23.5 (rootfs tar) / 8.10 (docker save) (dnf)  amd64 / arm64 / x86_64 / aarch64
#   openSUSE Leap 16.0 / 16.1 / Tumbleweed (LXC rootfs, zypper)  amd64 / arm64
#   Arch Linux rolling                  (LXC rootfs, pacman)      amd64 / arm64
#
# 镜像格式：IMG_FMT=tar.gz | tar.xz | tar（纯 rootfs tar）| oci（OCI 镜像布局，内含单层 rootfs 压缩包）
#   | docker（docker save 归档：manifest.json + 若干层 tar，外层 xz）
# LXC 镜像（IMG_LXC=1）：镜像目录每日更新，IMG_MIRRORS 为目录地址，安装时解析最新时间戳
#   并从该目录 SHA256SUMS 获取校验和；其余镜像为固定文件，SHA256 内置于本文件。

# 识别宿主架构：设置 LBX_ARCH（apt 发行版架构）/ LBX_TAG（Alpine/Fedora/Rocky/openEuler 架构名）/ LBX_LXC
# （LXC 镜像目录名）/ LBX_LABEL；LBX_UBUNTU_SUPPORTED=1 表示支持 apt 系发行版（amd64/arm64/armhf）；
# LBX_BIG_ARCH=1 表示 64 位架构（额外支持 Fedora / Rocky / openEuler / Anolis / openSUSE / Arch）
lbx_arch() {
	LBX_ARCH=""; LBX_TAG=""; LBX_LXC=""; LBX_LABEL=""; LBX_UBUNTU_SUPPORTED=0; LBX_BIG_ARCH=0
	case "$(uname -m)" in
		x86_64|amd64) LBX_ARCH=amd64; LBX_TAG=x86_64; LBX_LXC=amd64; LBX_LABEL="x86_64"; LBX_UBUNTU_SUPPORTED=1; LBX_BIG_ARCH=1 ;;
		aarch64|arm64) LBX_ARCH=arm64; LBX_TAG=aarch64; LBX_LXC=arm64; LBX_LABEL="aarch64 (ARM64)"; LBX_UBUNTU_SUPPORTED=1; LBX_BIG_ARCH=1 ;;
		armv7l|armv7|armv7-a|armv7b|armv8l) LBX_ARCH=armhf; LBX_TAG=armv7; LBX_LXC=armhf; LBX_LABEL="armv7 (32位 ARM)"; LBX_UBUNTU_SUPPORTED=1; LBX_BIG_ARCH=0 ;;
		armv6l|armv6) LBX_ARCH=armhf; LBX_TAG=armhf; LBX_LXC=armhf; LBX_LABEL="armv6 (32位 ARM)"; LBX_UBUNTU_SUPPORTED=0; LBX_BIG_ARCH=0 ;;
		i386|i486|i586|i686|x86) LBX_ARCH=i386; LBX_TAG=x86; LBX_LXC=""; LBX_LABEL="x86 (32位)"; LBX_UBUNTU_SUPPORTED=0; LBX_BIG_ARCH=0 ;;
		*) return 1 ;;
	esac
	return 0
}

# img_lookup <os> <ver>：成功返回 0，并设置 IMG_* 变量
img_lookup() {
	_os="$1"; _ver="$2"
	lbx_arch || return 1
	IMG_OS="$_os"; IMG_VER="$_ver"; IMG_FAMILY=""; IMG_BRANCH=""
	IMG_LABEL=""; IMG_PRETTY=""; IMG_FILE=""; IMG_MIRRORS=""
	IMG_SHA=""; IMG_SIZE=0; IMG_INSTALLED_MB=0; IMG_REPO="https://mirrors.aliyun.com/openeuler"
	IMG_FMT="tar.gz"; IMG_LXC=0
	case "${_os}:${_ver}" in
		ubuntu:*)
			[ "$LBX_UBUNTU_SUPPORTED" = 1 ] || return 1
			IMG_FAMILY="ubuntu"
			case "$_ver" in
				26.04.1)
					IMG_LABEL="26.04 LTS"; IMG_PRETTY="Ubuntu 26.04.1 LTS"
					IMG_FILE="ubuntu-base-26.04.1-base-$LBX_ARCH.tar.gz"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/ubuntu-cdimage/ubuntu-base/releases/26.04/release https://cdimage.ubuntu.com/ubuntu-base/releases/26.04/release"
					case "$LBX_ARCH" in
						amd64) IMG_SHA="a496a960472ce474a59590b8987d3a1135d3cbef1991f3b1abe8cacfea8bf85a"; IMG_SIZE=34931253 ;;
						arm64) IMG_SHA="5a1906794ced63a71a8119c3f211ef5f0bbe0a243001b4bbd41fdf80c5b219fd"; IMG_SIZE=35092106 ;;
						armhf) IMG_SHA="a40848e9c4ed72c22bdcb6a7bc9832e1ca8a30e5a3e2a0543dc56ed14e2e38b7"; IMG_SIZE=33351763 ;;
					esac
					IMG_INSTALLED_MB=450
					;;
				24.04.5)
					IMG_LABEL="24.04 LTS"; IMG_PRETTY="Ubuntu 24.04.5 LTS"
					IMG_FILE="ubuntu-base-24.04.5-base-$LBX_ARCH.tar.gz"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/ubuntu-cdimage/ubuntu-base/releases/24.04/release https://cdimage.ubuntu.com/ubuntu-base/releases/24.04/release"
					case "$LBX_ARCH" in
						amd64) IMG_SHA="e77b6f10c2590cef872b33ee9f635a0e3fd1f57fb074c0e52b5c7f56147a0c86"; IMG_SIZE=30028293 ;;
						arm64) IMG_SHA="a91d5a93010193712d346d761372b7c9db6dfcf093893161c64ca107f05914f2"; IMG_SIZE=29936675 ;;
						armhf) IMG_SHA="4fcee4d278f1c5232e085a021a85e4c6cef3853557a88d98ff380b5e5d5841bb"; IMG_SIZE=27120839 ;;
					esac
					IMG_INSTALLED_MB=430
					;;
				22.04.5)
					IMG_LABEL="22.04 LTS"; IMG_PRETTY="Ubuntu 22.04.5 LTS"
					IMG_FILE="ubuntu-base-22.04.5-base-$LBX_ARCH.tar.gz"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/ubuntu-cdimage/ubuntu-base/releases/22.04/release https://cdimage.ubuntu.com/ubuntu-base/releases/22.04/release"
					case "$LBX_ARCH" in
						amd64) IMG_SHA="242cd8898b33ea806ef5f13b1076ed7c76f9f989d18384452f7166692438ff1a"; IMG_SIZE=29832285 ;;
						arm64) IMG_SHA="075d4abd2817a5023ab0a82f5cb314c5ec0aa64a9c0b40fd3154ca3bfdae979f"; IMG_SIZE=27671306 ;;
						armhf) IMG_SHA="fd77cb0659326b75c08ce06b6b8649d2e13ef9a704a8e9212fec32cb97d42add"; IMG_SIZE=26885935 ;;
					esac
					IMG_INSTALLED_MB=360
					;;
				*) return 1 ;;
			esac
			;;
		debian:*)
			[ "$LBX_UBUNTU_SUPPORTED" = 1 ] || return 1
			IMG_FAMILY="debian"; IMG_FMT="tar.xz"; IMG_LXC=1; IMG_FILE="rootfs.tar.xz"
			case "$_ver" in
				13)
					IMG_BRANCH="trixie"; IMG_LABEL="13 稳定版"; IMG_PRETTY="Debian GNU/Linux 13 (trixie)"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/lxc-images/images/debian/trixie/$LBX_LXC/default https://mirrors.bfsu.edu.cn/lxc-images/images/debian/trixie/$LBX_LXC/default https://images.linuxcontainers.org/images/debian/trixie/$LBX_LXC/default"
					case "$LBX_LXC" in
						amd64) IMG_SIZE=93282684 ;;
						arm64) IMG_SIZE=90375912 ;;
						armhf) IMG_SIZE=83710936 ;;
					esac
					IMG_INSTALLED_MB=470
					;;
				12)
					IMG_BRANCH="bookworm"; IMG_LABEL="12 长期支持"; IMG_PRETTY="Debian GNU/Linux 12 (bookworm)"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/lxc-images/images/debian/bookworm/$LBX_LXC/default https://mirrors.bfsu.edu.cn/lxc-images/images/debian/bookworm/$LBX_LXC/default https://images.linuxcontainers.org/images/debian/bookworm/$LBX_LXC/default"
					case "$LBX_LXC" in
						amd64) IMG_SIZE=98750392 ;;
						arm64) IMG_SIZE=94956220 ;;
						armhf) IMG_SIZE=79474996 ;;
					esac
					IMG_INSTALLED_MB=470
					;;
				*) return 1 ;;
			esac
			;;
		alpine:3.22.8|alpine:3.20.9)
			IMG_FAMILY="alpine"
			if [ "$_ver" = "3.22.8" ]; then
				IMG_BRANCH="3.22"; IMG_LABEL="3.22 稳定版"; IMG_PRETTY="Alpine Linux 3.22.8"; IMG_INSTALLED_MB=30
			else
				IMG_BRANCH="3.20"; IMG_LABEL="3.20 长期支持"; IMG_PRETTY="Alpine Linux 3.20.9"; IMG_INSTALLED_MB=28
			fi
			IMG_FILE="alpine-minirootfs-$_ver-$LBX_TAG.tar.gz"
			IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/alpine/v${IMG_BRANCH}/releases/$LBX_TAG https://mirrors.aliyun.com/alpine/v${IMG_BRANCH}/releases/$LBX_TAG https://dl-cdn.alpinelinux.org/alpine/v${IMG_BRANCH}/releases/$LBX_TAG"
			if [ "$_ver" = "3.22.8" ]; then
				case "$LBX_TAG" in
					x86_64) IMG_SHA="2d7f46af9b7e86ad64ebeba3fe9b75b62dd5b259e708afb2ab21268f627696e5"; IMG_SIZE=3647469 ;;
					aarch64) IMG_SHA="36091efacd083c1cf5a8c837272530bff4fc72db1fbfdef559f52de0d890bca4"; IMG_SIZE=3971704 ;;
					armv7) IMG_SHA="a641f002abf617db94379110ffa798e0ed9903dbcec2bb1caa79df1fc7af8e8c"; IMG_SIZE=3130793 ;;
					armhf) IMG_SHA="1eba584655d74b4705ad2b3260aea0265644b1cc1acee10a0cba1b5d7aa8196b"; IMG_SIZE=3378398 ;;
					x86) IMG_SHA="8e30123124a53fde96125d4c45818f1c20adfcc32c7de7bfb0e3bc7c1b4d8f6e"; IMG_SIZE=3482553 ;;
				esac
			else
				case "$LBX_TAG" in
					x86_64) IMG_SHA="ad094d86f5ae5189d4236524e8ebe042c42b3d4d8555825664cea34e103886ff"; IMG_SIZE=3492459 ;;
					aarch64) IMG_SHA="7e8b4adbf33b1363b90b50e614bbe7bf3d2c8863f9f1718cbc65a883b27c2f43"; IMG_SIZE=3949657 ;;
					armv7) IMG_SHA="717bb0fab85b7db95e0b856bd3582db2e7acfef963843c1d5d623153e265a122"; IMG_SIZE=3017760 ;;
					armhf) IMG_SHA="a1c8d9ee2da3c3fd38b5ed640f8f29907c77cef310487309b77a5726a19fd4a6"; IMG_SIZE=3258224 ;;
					x86) IMG_SHA="80f170036c4c546fd7e69482e526fd929033480f182f97f87a1f03405bb85f99"; IMG_SIZE=3351041 ;;
				esac
			fi
			;;
		fedora:45)
			[ "$LBX_BIG_ARCH" = 1 ] || return 1
			IMG_FAMILY="fedora"; IMG_FMT="oci"; IMG_LABEL="45 最新版"; IMG_PRETTY="Fedora Linux 45"
			IMG_FILE="Fedora-Container-Base-Generic-Minimal-45-1.4.$LBX_TAG.oci.tar.xz"
			IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/fedora/releases/45/Container/$LBX_TAG/images https://download.fedoraproject.org/pub/fedora/linux/releases/45/Container/$LBX_TAG/images"
			case "$LBX_TAG" in
				x86_64) IMG_SHA="6cb5046c15bb3cada2a5ed76f86d8ee273b42bc99dbcd74d88c837788788a95d"; IMG_SIZE=57833936 ;;
				aarch64) IMG_SHA="d0f15f18bd42d94f50a5fcde3bf3acbae70e872453df3c391b28ae6bfbbfef75"; IMG_SIZE=54198196 ;;
				*) return 1 ;;
			esac
			IMG_INSTALLED_MB=230
			;;
		rocky:10|rocky:9|rocky:8)
			[ "$LBX_BIG_ARCH" = 1 ] || return 1
			IMG_FAMILY="rocky"
			case "$_ver" in
				10)
					IMG_FMT="oci"; IMG_LABEL="10 长期支持"; IMG_PRETTY="Rocky Linux 10"
					IMG_FILE="Rocky-10-Container-Minimal-10.3-20261112.0.$LBX_TAG.oci.tar.xz"
					IMG_MIRRORS="https://mirrors.aliyun.com/rockylinux/10/images/$LBX_TAG https://mirrors.nju.edu.cn/rocky/10/images/$LBX_TAG https://dl.rockylinux.org/pub/rocky/10/images/$LBX_TAG"
					case "$LBX_TAG" in
						x86_64) IMG_SHA="37a9b6c32364d9c1311f219f848d5da3c45e55c47806ef256ed4a29abe672e84"; IMG_SIZE=43958928 ;;
						aarch64) IMG_SHA="b2a53d4ed6f92c70f74c3021d6b3b95d85d57231774ec56aad037ab9652c476d"; IMG_SIZE=42167860 ;;
						*) return 1 ;;
					esac
					IMG_INSTALLED_MB=230
					;;
				9)
					IMG_FMT="oci"; IMG_LABEL="9 长期支持"; IMG_PRETTY="Rocky Linux 9"
					IMG_FILE="Rocky-9-Container-Base-9.9-20261112.0.$LBX_TAG.oci.tar.xz"
					IMG_MIRRORS="https://mirrors.aliyun.com/rockylinux/9/images/$LBX_TAG https://mirrors.nju.edu.cn/rocky/9/images/$LBX_TAG https://dl.rockylinux.org/pub/rocky/9/images/$LBX_TAG"
					case "$LBX_TAG" in
						x86_64) IMG_SHA="ff6bfc89dfbaf123cfcfd063f60ecd6b961d98d60e65e349fd2be44e6249369b"; IMG_SIZE=67655284 ;;
						aarch64) IMG_SHA="db077e440c8808e4f94a500d96490758c0112fb79eec53f17f1669e61a38a1b2"; IMG_SIZE=66164672 ;;
						*) return 1 ;;
					esac
					IMG_INSTALLED_MB=300
					;;
				8)
					IMG_FMT="tar.xz"; IMG_LABEL="8 长期支持"; IMG_PRETTY="Rocky Linux 8"
					IMG_FILE="Rocky-8-Container-Base-8.10-20240528.0.$LBX_TAG.tar.xz"
					IMG_MIRRORS="https://mirrors.aliyun.com/rockylinux/8/images/$LBX_TAG https://mirrors.nju.edu.cn/rocky/8/images/$LBX_TAG https://mirrors.sjtug.sjtu.edu.cn/rocky/8/images/$LBX_TAG https://dl.rockylinux.org/pub/rocky/8/images/$LBX_TAG"
					case "$LBX_TAG" in
						x86_64) IMG_SHA="2894ffbf4dfceade24ed3378666ee98949f91488d17e9f8f5d1491b2ef931865"; IMG_SIZE=46277096 ;;
						aarch64) IMG_SHA="35aae39c49fcfd41c6543ca815c5136198085a1e3e5ba81b7db1005a12234efb"; IMG_SIZE=42740244 ;;
						*) return 1 ;;
					esac
					IMG_INSTALLED_MB=500
					;;
				*) return 1 ;;
			esac
			;;
		openeuler:24.03|openeuler:22.03|openeuler:26.09|openeuler:25.09)
			[ "$LBX_BIG_ARCH" = 1 ] || return 1
			IMG_FAMILY="openeuler"; IMG_FMT="docker"
			IMG_FILE="openEuler-docker.$LBX_TAG.tar.xz"
			case "$_ver" in
				24.03)
					IMG_BRANCH="openEuler-24.03-LTS-SP4"; IMG_LABEL="24.03 LTS SP4"; IMG_PRETTY="openEuler 24.03 LTS SP4"
					IMG_MIRRORS="https://mirrors.aliyun.com/openeuler/$IMG_BRANCH/docker_img/$LBX_TAG https://mirrors.tuna.tsinghua.edu.cn/openeuler/$IMG_BRANCH/docker_img/$LBX_TAG"
					case "$LBX_TAG" in
						x86_64) IMG_SHA="4ef566402b9da32bf156b18bfc95f8ac14eb956bc940237fcc9d46aaf4955c34"; IMG_SIZE=45817428 ;;
						aarch64) IMG_SHA="d503890430ad45e5c1b405e0ae988b5650dd717d5916c40e79d83de5e7478da0"; IMG_SIZE=43099564 ;;
						*) return 1 ;;
					esac
					;;
				22.03)
					IMG_BRANCH="openEuler-22.03-LTS-SP4"; IMG_LABEL="22.03 LTS SP4"; IMG_PRETTY="openEuler 22.03 LTS SP4"
					IMG_MIRRORS="https://mirrors.aliyun.com/openeuler/$IMG_BRANCH/docker_img/$LBX_TAG https://mirrors.tuna.tsinghua.edu.cn/openeuler/$IMG_BRANCH/docker_img/$LBX_TAG"
					case "$LBX_TAG" in
						x86_64) IMG_SHA="61364f64e8caf707efb6b85830208da0cfe6ad3cde878573aef6d3b2ff1ca0be"; IMG_SIZE=42668860 ;;
						aarch64) IMG_SHA="c0c4a0bf93a30b9856da139808e465b62443a935dc6daae293d0955d6b9dcb63"; IMG_SIZE=40120576 ;;
						*) return 1 ;;
					esac
					;;
				26.09)
					IMG_BRANCH="openEuler-26.09"; IMG_LABEL="26.09 创新版"; IMG_PRETTY="openEuler 26.09"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/openeuler/$IMG_BRANCH/docker_img/$LBX_TAG https://repo.huaweicloud.com/openeuler/$IMG_BRANCH/docker_img/$LBX_TAG https://mirrors.nju.edu.cn/openeuler/$IMG_BRANCH/docker_img/$LBX_TAG"
					IMG_REPO="https://mirrors.tuna.tsinghua.edu.cn/openeuler"
					case "$LBX_TAG" in
						x86_64) IMG_SHA="875c691f749c2a7d6f08b0b90285196212bd8fe0694a7f0f401249945ee7d0ea"; IMG_SIZE=48326032 ;;
						aarch64) IMG_SHA="818f51218e547f88e884b1cd4a6a90a378c427e15f202655470a6230928852c6"; IMG_SIZE=45310480 ;;
						*) return 1 ;;
					esac
					;;
				25.09)
					IMG_BRANCH="openEuler-25.09"; IMG_LABEL="25.09 创新版"; IMG_PRETTY="openEuler 25.09"
					IMG_MIRRORS="https://mirrors.aliyun.com/openeuler/$IMG_BRANCH/docker_img/$LBX_TAG https://mirrors.tuna.tsinghua.edu.cn/openeuler/$IMG_BRANCH/docker_img/$LBX_TAG"
					case "$LBX_TAG" in
						x86_64) IMG_SHA="859de95b79f6d59a2652623066923d4d9d08d49714251f0480372b190e24bbe5"; IMG_SIZE=50273544 ;;
						aarch64) IMG_SHA="475d9f8c43af9423a55bd99533722bf0eabe7de493d86bce88abff3f16157c7d"; IMG_SIZE=46428256 ;;
						*) return 1 ;;
					esac
					;;
				*) return 1 ;;
			esac
			IMG_INSTALLED_MB=350
			;;
		anolis:23.5|anolis:8.10)
			[ "$LBX_BIG_ARCH" = 1 ] || return 1
			IMG_FAMILY="anolis"
			case "$_ver" in
				23.5)
					IMG_FMT="tar"; IMG_LABEL="23.5 稳定版"; IMG_PRETTY="Anolis OS 23.5"
					IMG_FILE="AnolisOS-23.5-docker-$LBX_ARCH.tar"
					IMG_MIRRORS="https://cr-images-pub.oss-cn-hangzhou.aliyuncs.com/root/base"
					case "$LBX_ARCH" in
						amd64) IMG_SHA="a04dcdc7cac600ac296aa895b454adbbfe72e642d28b17af3517bce7276f1dd8"; IMG_SIZE=332339200 ;;
						arm64) IMG_SHA="fd8009aa180b6b8302100422ff757cb2e50a2e218e5ebff21d5cd2aa9d3a9d09"; IMG_SIZE=426987520 ;;
						*) return 1 ;;
					esac
					IMG_INSTALLED_MB=480
					;;
				8.10)
					IMG_FMT="docker"; IMG_LABEL="8.10 长期支持"; IMG_PRETTY="Anolis OS 8.10"
					IMG_FILE="AnolisOS-8.10-$LBX_TAG-docker.tar"
					IMG_MIRRORS="https://mirrors.aliyun.com/anolis/8.10/isos/GA/$LBX_TAG https://mirrors.nju.edu.cn/anolis/8.10/isos/GA/$LBX_TAG https://mirrors.openanolis.cn/anolis/8.10/isos/GA/$LBX_TAG"
					case "$LBX_TAG" in
						x86_64) IMG_SHA="2351fa94407663a1c76837237f632ae07cf69abd79c5669dd5660ddcf985680b"; IMG_SIZE=220841472 ;;
						aarch64) IMG_SHA="9fbf6c62a7114418f6191000962f8dbd29b3418e67923500d013a44b71bed8a2"; IMG_SIZE=248212992 ;;
						*) return 1 ;;
					esac
					IMG_INSTALLED_MB=400
					;;
				*) return 1 ;;
			esac
			;;
		opensuse:16.0|opensuse:16.1|opensuse:tumbleweed)
			[ "$LBX_BIG_ARCH" = 1 ] || return 1
			IMG_FAMILY="opensuse"; IMG_FMT="tar.xz"; IMG_LXC=1; IMG_FILE="rootfs.tar.xz"
			case "$_ver" in
				16.0)
					IMG_BRANCH="16.0"; IMG_LABEL="16.0 长期支持"; IMG_PRETTY="openSUSE Leap 16.0"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/lxc-images/images/opensuse/16.0/$LBX_LXC/default https://mirrors.bfsu.edu.cn/lxc-images/images/opensuse/16.0/$LBX_LXC/default https://images.linuxcontainers.org/images/opensuse/16.0/$LBX_LXC/default"
					case "$LBX_LXC" in
						amd64) IMG_SIZE=44423224 ;;
						arm64) IMG_SIZE=39072472 ;;
					esac
					IMG_INSTALLED_MB=380
					;;
				16.1)
					IMG_BRANCH="16.1"; IMG_LABEL="16.1 最新稳定"; IMG_PRETTY="openSUSE Leap 16.1"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/lxc-images/images/opensuse/16.1/$LBX_LXC/default https://mirrors.bfsu.edu.cn/lxc-images/images/opensuse/16.1/$LBX_LXC/default https://images.linuxcontainers.org/images/opensuse/16.1/$LBX_LXC/default"
					case "$LBX_LXC" in
						amd64) IMG_SIZE=41351156 ;;
						arm64) IMG_SIZE=38650776 ;;
					esac
					IMG_INSTALLED_MB=380
					;;
				tumbleweed)
					IMG_BRANCH="tumbleweed"; IMG_LABEL="Tumbleweed 滚动版"; IMG_PRETTY="openSUSE Tumbleweed"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/lxc-images/images/opensuse/tumbleweed/$LBX_LXC/default https://mirrors.bfsu.edu.cn/lxc-images/images/opensuse/tumbleweed/$LBX_LXC/default https://images.linuxcontainers.org/images/opensuse/tumbleweed/$LBX_LXC/default"
					case "$LBX_LXC" in
						amd64) IMG_SIZE=48044796 ;;
						arm64) IMG_SIZE=43412752 ;;
					esac
					IMG_INSTALLED_MB=380
					;;
				*) return 1 ;;
			esac
			;;
		arch:rolling)
			[ "$LBX_BIG_ARCH" = 1 ] || return 1
			IMG_FAMILY="arch"; IMG_FMT="tar.xz"; IMG_LXC=1; IMG_FILE="rootfs.tar.xz"
			IMG_BRANCH="rolling"; IMG_LABEL="滚动更新"; IMG_PRETTY="Arch Linux"
			IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/lxc-images/images/archlinux/current/$LBX_LXC/default https://mirrors.bfsu.edu.cn/lxc-images/images/archlinux/current/$LBX_LXC/default https://images.linuxcontainers.org/images/archlinux/current/$LBX_LXC/default"
			case "$LBX_LXC" in
				amd64) IMG_SIZE=187785584 ;;
				arm64) IMG_SIZE=179782624 ;;
				*) return 1 ;;
			esac
			IMG_INSTALLED_MB=850
			;;
		void:rolling)
			[ "$LBX_BIG_ARCH" = 1 ] || return 1
			IMG_FAMILY="void"; IMG_FMT="tar.xz"; IMG_LABEL="滚动更新"; IMG_PRETTY="Void Linux"
			IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/voidlinux/live/current https://repo-fastly.voidlinux.org/live/current https://repo-default.voidlinux.org/live/current"
			case "$LBX_TAG" in
				x86_64)
					IMG_FILE="void-x86_64-ROOTFS-20250202.tar.xz"
					IMG_SHA="3f48e6673ac5907a897d913c97eb96edbfb230162731b4016562c51b3b8f1876"; IMG_SIZE=48895416 ;;
				aarch64)
					IMG_FILE="void-aarch64-ROOTFS-20250202.tar.xz"
					IMG_SHA="01a30f17ae06d4d5b322cd579ca971bc479e02cc284ec1e5a4255bea6bac3ce6"; IMG_SIZE=45789416 ;;
				*) return 1 ;;
			esac
			IMG_INSTALLED_MB=330
			;;
		gentoo:rolling)
			[ "$LBX_BIG_ARCH" = 1 ] || return 1
			IMG_FAMILY="gentoo"; IMG_FMT="tar.xz"; IMG_LABEL="滚动更新"; IMG_PRETTY="Gentoo Linux"
			case "$LBX_TAG" in
				x86_64)
					IMG_FILE="stage3-amd64-openrc-20261217T134558Z.tar.xz"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/gentoo/releases/amd64/autobuilds/20261217T134558Z https://gentoo.osuosl.org/releases/amd64/autobuilds/20261217T134558Z"
					IMG_SHA="ba54f1dd515effee931447f3b995f1bcfb935b64bf6ef07e531d9e32b5e2a7ff"; IMG_SIZE=278025716 ;;
				aarch64)
					IMG_FILE="stage3-arm64-openrc-20261213T224835Z.tar.xz"
					IMG_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/gentoo/releases/arm64/autobuilds/20261213T224835Z https://gentoo.osuosl.org/releases/arm64/autobuilds/20261213T224835Z"
					IMG_SHA="e01df9e7e050e3c78a50f1c99337f33269ea395f09380fc56987e33446942718"; IMG_SIZE=246693036 ;;
				*) return 1 ;;
			esac
			IMG_INSTALLED_MB=1200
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
		if [ -z "$_os" ]; then
			_id=$(sed -n 's/^ID=//p' "$_r/etc/os-release" | tr -d '"' | head -1)
			case "$_id" in
				alpine|ubuntu|debian|fedora|arch|void|gentoo) _os="$_id" ;;
				archarm) _os="arch" ;;
				rocky|rockylinux) _os="rocky" ;;
				openEuler|openeuler) _os="openeuler" ;;
				anolis) _os="anolis" ;;
				opensuse-leap|opensuse-tumbleweed|opensuse) _os="opensuse" ;;
				*) _os="ubuntu" ;;
			esac
		fi
		if [ -z "$_ver" ]; then
			_ver=$(sed -n 's/^VERSION_ID=//p' "$_r/etc/os-release" | tr -d '"' | head -1)
			# Rocky 目录按大版本管理（10.x -> 10）
			[ "$_os" = "rocky" ] && _ver=$(printf '%s' "$_ver" | cut -d. -f1)
			# Tumbleweed 为滚动版，VERSION_ID 是快照日期（如 20261130），统一映射为 tumbleweed
			[ "$_os" = "opensuse" ] && [ "$_id" = "opensuse-tumbleweed" ] && _ver="tumbleweed"
			# Arch 为滚动版，os-release 没有 VERSION_ID（只有 BUILD_ID=rolling）
			[ "$_os" = "arch" ] && _ver="rolling"
			# Void / Gentoo 为滚动版，VERSION_ID 不是版本号，统一映射为 rolling
			[ "$_os" = "void" ] && _ver="rolling"
			[ "$_os" = "gentoo" ] && _ver="rolling"
		fi
	fi
	[ -n "$_os" ] && [ -n "$_ver" ] || return 1
	INF_OS="$_os"; INF_VER="$_ver"
	return 0
}

# 列表追加（不使用子 shell，避免变量丢失）
_cur_vers=""
_ver_add() {
	if [ -z "$_cur_vers" ]; then _cur_vers="$1"; else _cur_vers="$_cur_vers,
$1"; fi
}
_cur_systems=""
_sys_add() {
	if [ -z "$_cur_systems" ]; then _cur_systems="$1"; else _cur_systems="$_cur_systems,
$1"; fi
}

_ver_json() {
	# ver label codename size_mb installed_mb lts recommended note
	printf '{ "ver": "%s", "label": "%s", "codename": "%s", "size_mb": "%s", "installed_mb": "%s", "lts": %s, "recommended": %s, "note": "%s" }' \
		"$1" "$2" "$3" "$4" "$5" "$6" "$7" "$8"
}

# 输出目录 JSON（给 LuCI 页面与 CLI 使用）
catalog_json() {
	lbx_arch || { printf '%s\n' '{"ok":false,"error":"unsupported arch"}'; return 1; }
	_cur_systems=""; _cur_vers=""; _j=""; _def_os=""; _def_ver=""

	# Ubuntu
	_cur_vers=""
	if img_lookup ubuntu 26.04.1; then _ver_add "$(_ver_json "26.04.1" "26.04 LTS" "Resolute Raccoon" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true true "最新 LTS")"; fi
	if img_lookup ubuntu 24.04.5; then _ver_add "$(_ver_json "24.04.5" "24.04 LTS" "Noble Numbat" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true false "成熟稳定")"; fi
	if img_lookup ubuntu 22.04.5; then _ver_add "$(_ver_json "22.04.5" "22.04 LTS" "Jammy Jellyfish" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true false "更省资源")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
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
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
		if img_lookup ubuntu 26.04.1; then _def_os=ubuntu; _def_ver=26.04.1; fi
	fi

	# Debian
	_cur_vers=""
	if img_lookup debian 13; then _ver_add "$(_ver_json "13" "13 稳定版" "Trixie" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true true "稳定版")"; fi
	if img_lookup debian 12; then _ver_add "$(_ver_json "12" "12 长期支持" "Bookworm" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true false "LTS 至 2028")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
    {
      "id": "debian",
      "name": "Debian",
      "tagline": "稳定可靠 · apt 生态",
      "desc": "社区维护的经典发行版，软件包丰富且版本稳定，适合长期运行的服务与学习 Linux 的系统环境。",
      "color": "#A80030",
      "color2": "#D70A53",
      "family": "debian",
      "tags": ["apt", "deb", "超稳定"],
      "versions": [
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
	fi

	# Alpine
	_cur_vers=""
	if img_lookup alpine 3.22.8; then _ver_add "$(_ver_json "3.22.8" "3.22 稳定版" "latest stable" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" false true "约 30 秒装完")"; fi
	if img_lookup alpine 3.20.9; then _ver_add "$(_ver_json "3.20.9" "3.20 长期支持" "LTS" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true false "LTS")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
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
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
		[ -z "$_def_os" ] && { _def_os=alpine; _def_ver=3.22.8; }
	fi

	# Fedora
	_cur_vers=""
	if img_lookup fedora 45; then _ver_add "$(_ver_json "45" "45 最新版" "Fedora Linux 45" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" false true "最新软件")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
    {
      "id": "fedora",
      "name": "Fedora",
      "tagline": "最新技术 · dnf 生态",
      "desc": "红帽上游社区发行版，内核与软件版本最新，适合体验新特性、容器与开发工具链。",
      "color": "#294172",
      "color2": "#3C6EB4",
      "family": "fedora",
      "tags": ["dnf", "rpm", "最新内核"],
      "versions": [
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
	fi

	# Rocky Linux
	_cur_vers=""
	if img_lookup rocky 10; then _ver_add "$(_ver_json "10" "10 长期支持" "Red Quartz" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true true "支持至 2035")"; fi
	if img_lookup rocky 9; then _ver_add "$(_ver_json "9" "9 长期支持" "Blue Onyx" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true false "支持至 2032")"; fi
	if img_lookup rocky 8; then _ver_add "$(_ver_json "8" "8 长期支持" "Green Obsidian" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true false "支持至 2029")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
    {
      "id": "rocky",
      "name": "Rocky Linux",
      "tagline": "RHEL 兼容 · dnf 生态",
      "desc": "与 Red Hat Enterprise Linux 完全兼容的企业级发行版，提供长达 10 年的安全更新，适合生产服务。",
      "color": "#10B981",
      "color2": "#34D399",
      "family": "rocky",
      "tags": ["dnf", "rpm", "企业级"],
      "versions": [
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
	fi

	# openEuler
	_cur_vers=""
	if img_lookup openeuler 24.03; then _ver_add "$(_ver_json "24.03" "24.03 LTS SP4" "LTS-SP4" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true true "国产 · 长期支持")"; fi
	if img_lookup openeuler 22.03; then _ver_add "$(_ver_json "22.03" "22.03 LTS SP4" "LTS-SP4" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true false "经典 LTS · 国产")"; fi
	if img_lookup openeuler 26.09; then _ver_add "$(_ver_json "26.09" "26.09 创新版" "26.09" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" false false "国产 · 创新版")"; fi
	if img_lookup openeuler 25.09; then _ver_add "$(_ver_json "25.09" "25.09 创新版" "25.09" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" false false "国产 · 创新版")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
    {
      "id": "openeuler",
      "name": "openEuler",
      "tagline": "国产开源 · dnf 生态",
      "desc": "开放原子开源基金会孵化的企业级 Linux 发行版，面向服务器、云原生与国产化硬件，提供长期支持版本。",
      "color": "#0047AB",
      "color2": "#2E7CF6",
      "family": "openeuler",
      "tags": ["dnf", "rpm", "国产"],
      "versions": [
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
	fi

	# Anolis OS
	_cur_vers=""
	if img_lookup anolis 8.10; then _ver_add "$(_ver_json "8.10" "8.10 长期支持" "Anolis 8" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true true "LTS · 兼容 RHEL 8")"; fi
	if img_lookup anolis 23.5; then _ver_add "$(_ver_json "23.5" "23.5 稳定版" "Anolis 23" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" false false "国产 · 云原生")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
    {
      "id": "anolis",
      "name": "Anolis OS",
      "tagline": "开放龙蜥 · dnf 生态",
      "desc": "龙蜥社区打造的开源 Linux 发行版，100% 兼容 CentOS 生态，面向云原生、AI 与国产芯片平台。",
      "color": "#7CC142",
      "color2": "#9BE05A",
      "family": "anolis",
      "tags": ["dnf", "rpm", "国产"],
      "versions": [
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
	fi

	# openSUSE
	_cur_vers=""
	if img_lookup opensuse 16.0; then _ver_add "$(_ver_json "16.0" "16.0 长期支持" "Leap 16.0" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" true true "支持至 2034")"; fi
	if img_lookup opensuse 16.1; then _ver_add "$(_ver_json "16.1" "16.1 最新稳定" "Leap 16.1" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" false false "2026-11 发布")"; fi
	if img_lookup opensuse tumbleweed; then _ver_add "$(_ver_json "tumbleweed" "Tumbleweed 滚动版" "滚动更新" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" false false "滚动更新无 LTS")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
    {
      "id": "opensuse",
      "name": "openSUSE",
      "tagline": "企业级稳定 · zypper 生态",
      "desc": "来自 SUSE 的社区发行版：Leap 系列提供长期支持与企业级稳定性，Tumbleweed 持续滚动更新，使用 zypper 与 RPM 生态。",
      "color": "#73BA25",
      "color2": "#9BE05A",
      "family": "opensuse",
      "tags": ["zypper", "rpm", "长期支持"],
      "versions": [
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
	fi

	# Arch Linux
	_cur_vers=""
	if img_lookup arch rolling; then _ver_add "$(_ver_json "rolling" "滚动更新" "无 LTS" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" false true "始终最新 · 无 LTS")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
    {
      "id": "arch",
      "name": "Arch Linux",
      "tagline": "极简追新 · pacman 生态",
      "desc": "轻量、极简的滚动更新发行版，软件包始终为最新版本，使用 pacman 管理软件；适合喜欢折腾与追新的用户。",
      "color": "#1793D1",
      "color2": "#33AADD",
      "family": "arch",
      "tags": ["pacman", "rolling", "最新软件"],
      "versions": [
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
	fi

	# Void Linux
	_cur_vers=""
	if img_lookup void rolling; then _ver_add "$(_ver_json "rolling" "滚动更新" "无 LTS" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" false true "极简 · 独立 init")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
    {
      "id": "void",
      "name": "Void Linux",
      "tagline": "独立实现 · xbps 生态",
      "desc": "独立开发的滚动发行版，使用 xbps 包管理、runit 服务管理，无 systemd；软件包精简且更新快，适合喜欢轻量与折腾的用户。",
      "color": "#478061",
      "color2": "#5AB97E",
      "family": "void",
      "tags": ["xbps", "runit", "滚动"],
      "versions": [
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
	fi

	# Gentoo Linux
	_cur_vers=""
	if img_lookup gentoo rolling; then _ver_add "$(_ver_json "rolling" "滚动更新" "无 LTS" "$IMG_SIZE_MB" "$IMG_INSTALLED_MB" false true "源码编译 · portage")"; fi
	if [ -n "$_cur_vers" ]; then
		_j=$(cat <<EOF
    {
      "id": "gentoo",
      "name": "Gentoo",
      "tagline": "源码编译 · portage 生态",
      "desc": "基于源码编译（portage / emerge）的高度可定制发行版，stage3 极简起步、按需编译；安装耗时较长但可完全掌控每个包。",
      "color": "#54487A",
      "color2": "#8B7BC7",
      "family": "gentoo",
      "tags": ["portage", "emerge", "可定制"],
      "versions": [
$_cur_vers
      ]
    }
EOF
)
		_sys_add "$_j"
	fi

	[ -n "$_cur_systems" ] || { printf '%s\n' '{"ok":false,"error":"no image for arch"}'; return 1; }

	cat <<EOF
{
  "ok": true,
  "arch": "$LBX_ARCH",
  "arch_label": "$LBX_LABEL",
  "arch_raw": "$(uname -m)",
  "ubuntu_supported": $LBX_UBUNTU_SUPPORTED,
  "default": { "os": "$_def_os", "ver": "$_def_ver" },
  "systems": [
$_cur_systems
  ]
}
EOF
}
