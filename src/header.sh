#!/bin/sh
# LinuxBox - 自解压安装器（OpenWrt / iStoreOS）
# 支持 OpenWrt 24.10+（opkg）与 25.x（apk）
set -e

VER=0.1.0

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
LinuxBox v$VER - 在 OpenWrt 上运行完整 Ubuntu（独立 IP）
用法:
  sh linuxbox-$VER.run              安装 / 升级
  sh linuxbox-$VER.run --uninstall  卸载并清理虚拟网络
  linuxbox status|start|stop|shell  日常管理
EOF
	exit 0
fi

echo "=============================================="
echo " LinuxBox v$VER · OpenWrt 上的完整 Linux 子系统"
echo " 目标系统：$(. /etc/openwrt_release 2>/dev/null; echo "$DISTRIB_DESCRIPTION")"
echo " 架构：$(uname -m)"
echo "=============================================="

N=$(awk '/^__PAYLOAD_BELOW__$/{print NR+1; exit}' "$0")
[ -n "$N" ] || { echo "错误：找不到载荷标记，安装包可能损坏"; exit 1; }

echo "正在解包..."
tail -n +"$N" "$0" | tar -xzf - -C / || { echo "错误：解包失败"; exit 1; }

chmod 755 /usr/sbin/linuxbox /etc/init.d/linuxbox /usr/libexec/linuxbox/*.sh /usr/libexec/linuxbox/udhcpc.script 2>/dev/null || true
chown -R root:root /usr/sbin/linuxbox /etc/init.d/linuxbox /usr/libexec/linuxbox 2>/dev/null || true

/usr/libexec/linuxbox/install.sh
exit $?
__PAYLOAD_BELOW__
