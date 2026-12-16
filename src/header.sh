#!/bin/sh
# LinuxBox - 自解压安装器（OpenWrt / iStoreOS）
# 支持 OpenWrt 24.x（opkg）与 25.x（apk）；x86_64 / aarch64 / armv7 / armv6 / x86 32位
set -e

VER=0.2.13

[ "$(id -u)" = "0" ] || { echo "请以 root 运行"; exit 1; }

if [ "$1" = "--uninstall" ]; then
	shift
	if [ -x /usr/sbin/linuxbox ]; then
		exec /usr/sbin/linuxbox uninstall "$@"
	fi
	echo "未安装 LinuxBox"
	exit 1
fi

if [ "$1" = "--help" ] || [ "$1" = "-h" ]; then
	cat <<EOF
LinuxBox v$VER - 在 OpenWrt 上运行带独立 IP 的完整 Linux 子系统
用法:
  sh linuxbox-$VER.run                          仅安装程序与 LuCI 页面（不自动装系统，进入页面再选系统与硬盘）
  sh linuxbox-$VER.run --os openeuler --ver 24.03  安装或切换到 openEuler 24.03 LTS SP4
  sh linuxbox-$VER.run --os anolis --ver 23.5      安装或切换到 Anolis OS 23.5
  sh linuxbox-$VER.run --os opensuse --ver 16.0    安装或切换到 openSUSE Leap 16.0 LTS
  sh linuxbox-$VER.run --os arch --ver rolling     安装或切换到 Arch Linux（滚动版）
  sh linuxbox-$VER.run --os fnos --ver 1.2.1202    安装飞牛 fnOS 1.2（x86_64，需 12GB 可用空间；ARM64 用 1.2.1011）
  sh linuxbox-$VER.run --os alpine --ver 3.22.8 --disk dev:/dev/sdb1  安装到指定硬盘
  sh linuxbox-$VER.run --uninstall              卸载并清理虚拟网络
  linuxbox status|start|stop|shell              命令行管理
  LuCI 页面: 服务 -> LinuxBox 子系统
支持: OpenWrt 24.x (opkg) / 25.x (apk)
架构: x86_64、aarch64 (ARM64)、armv7 (32位 ARM)、armv6 (仅 Alpine)、x86 32位 (仅 Alpine)
EOF
	exit 0
fi

PM=opkg
if [ -s /etc/apk/arch ] && command -v apk >/dev/null 2>&1; then PM=apk; fi
echo "=============================================="
echo " LinuxBox v$VER · OpenWrt 上的完整 Linux 子系统"
echo " 宿主：$(. /etc/openwrt_release 2>/dev/null; echo "$DISTRIB_DESCRIPTION")（$PM）"
echo " 架构：$(uname -m)"
echo "=============================================="

N=$(awk '/^__PAYLOAD_BELOW__$/{print NR+1; exit}' "$0")
[ -n "$N" ] || { echo "错误：找不到载荷标记，安装包可能损坏"; exit 1; }

# 载荷内是标准 ipk/apk 软件包；按宿主包管理器安装（登记进包数据库，iStore 卸载/升级可正常工作）
TMP=/tmp/linuxbox-pkg.$$
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM
mkdir -p "$TMP"
echo "正在解包..."
tail -n +"$N" "$0" | tar -xzf - -C "$TMP" || { echo "错误：解包失败"; exit 1; }

echo "正在安装软件包（$PM）..."
if [ "$PM" = "apk" ]; then
	apk add --allow-untrusted "$TMP/apk/luci-app-linuxbox-$VER-r1.apk" "$TMP/apk/app-meta-linuxbox-$VER-r1.apk" || { echo "错误：apk 安装失败"; exit 1; }
else
	opkg install "$TMP/ipk/luci-app-linuxbox_${VER}-1_all.ipk" "$TMP/ipk/app-meta-linuxbox_${VER}-1_all.ipk" || { echo "错误：opkg 安装失败"; exit 1; }
fi
cleanup
trap - EXIT INT TERM

/usr/libexec/linuxbox/install.sh "$@"
exit $?
__PAYLOAD_BELOW__
