#!/bin/sh
# LinuxBox - 自解压安装器（OpenWrt / iStoreOS）
# 支持 OpenWrt 24.x（opkg）与 25.x（apk）；x86_64 / aarch64 / armv7 / armv6 / x86 32位
set -e

VER=0.2.8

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
  sh linuxbox-$VER.run                          升级/修复当前系统；全新设备默认安装 Ubuntu 26.04.1 LTS
  sh linuxbox-$VER.run --os openeuler --ver 24.03  安装或切换到 openEuler 24.03 LTS SP4
  sh linuxbox-$VER.run --os anolis --ver 23.5      安装或切换到 Anolis OS 23.5
  sh linuxbox-$VER.run --os opensuse --ver 16.0    安装或切换到 openSUSE Leap 16.0 LTS
  sh linuxbox-$VER.run --os arch --ver rolling     安装或切换到 Arch Linux（滚动版）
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

echo "正在解包..."
tail -n +"$N" "$0" | tar -xzf - -C / || { echo "错误：解包失败"; exit 1; }

chmod 755 /usr/sbin/linuxbox /etc/init.d/linuxbox /usr/libexec/linuxbox/*.sh /usr/libexec/linuxbox/udhcpc.script 2>/dev/null || true
chmod 644 /usr/libexec/linuxbox/config.default /usr/share/luci/menu.d/luci-app-linuxbox.json /usr/share/rpcd/acl.d/luci-app-linuxbox.json 2>/dev/null || true
chown -R root:root /usr/sbin/linuxbox /etc/init.d/linuxbox /usr/libexec/linuxbox 2>/dev/null || true
chown -R root:root /usr/share/luci/menu.d/luci-app-linuxbox.json /usr/share/rpcd/acl.d/luci-app-linuxbox.json /www/luci-static/resources/view/linuxbox /www/luci-static/resources/app-icons/linuxbox.svg 2>/dev/null || true

# iStore 应用卡片：iStore「已安装」就是扫描 meta 目录里的 <name>.json，24.x（opkg）读
# /usr/lib/opkg/meta，25.x（apk）读 /lib/apk/meta；两处各有一份，不分包、自动识别
META_DIR=/usr/lib/opkg
if [ -s /etc/apk/arch ]; then META_DIR=/lib/apk; fi
for f in /usr/lib/opkg/meta/linuxbox.json /lib/apk/meta/linuxbox.json; do
	[ -f "$f" ] || continue
	sed -i 's/"version": *"[^"]*"/"version": "'"$VER"'"/' "$f" 2>/dev/null || true
	chmod 644 "$f" 2>/dev/null || true
	chown root:root "$f" 2>/dev/null || true
done
chmod 644 /www/luci-static/resources/app-icons/linuxbox.png 2>/dev/null || true
chown root:root /www/luci-static/resources/app-icons/linuxbox.png 2>/dev/null || true
[ -d "$META_DIR/meta" ] || mkdir -p "$META_DIR/meta" 2>/dev/null || true
mkdir -p /tmp/run 2>/dev/null || true
rm -f /tmp/run/istore-meta 2>/dev/null || true
ln -sf "$META_DIR" /tmp/run/istore-meta 2>/dev/null || true
rm -f /tmp/cache/istore/installed.json 2>/dev/null || true

# 让 LuCI 重新加载菜单与 ACL（旧会话需重新登录后生效）
rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache 2>/dev/null || true
if [ -x /etc/init.d/rpcd ]; then
	/etc/init.d/rpcd reload >/dev/null 2>&1 || /etc/init.d/rpcd restart >/dev/null 2>&1 || true
fi

/usr/libexec/linuxbox/install.sh "$@"
exit $?
__PAYLOAD_BELOW__
