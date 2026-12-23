#!/bin/sh
# 构建 iStore / OpenWrt 25.12+ 的 apk 安装包（未签名，供 iStore 本地“手动安装”使用）：
#   dist/istore/luci-app-linuxbox-<ver>-r1.apk
#   dist/istore/app-meta-linuxbox-<ver>-r1.apk
#
# 需要 Linux（WSL 也可）root 环境 + chroot，使用 Alpine minirootfs 里的 apk-tools 3.x (apk mkpkg)
# 生成 OpenWrt 25.12 的 ADB 容器包；若已有 Linux 机器带 apk-tools 3.x，可设 APK_ROOT 跳过 Alpine 下载。
# 用法（WSL 中）： cd /mnt/e/GitHub/openwrt-linuxbox && sh build-apk.sh
set -e

PROJ=$(cd "$(dirname "$0")" && pwd)
VER=$(sed -n 's/^VER=//p' "$PROJ/src/header.sh" | head -1)
REL=1
GH_REPO=${GH_REPO:-HWYWL/LinuxBox}
APK_VER="${VER}-r${REL}"
OUTDIR="$PROJ/dist/istore"
WORK=${WORK:-/tmp/lbx-apk-build}
ALPINE_URL=${ALPINE_URL:-https://mirrors.tuna.tsinghua.edu.cn/alpine/v3.23/releases/x86_64/alpine-minirootfs-3.23.8-x86_64.tar.gz}

[ "$(id -u)" = 0 ] || { echo "请以 root 运行（需要 chroot 调用 apk mkpkg）" >&2; exit 1; }
mkdir -p "$OUTDIR" "$WORK"
rm -f "$OUTDIR"/*.apk "$OUTDIR"/SHA256SUMS

# ---------- Alpine minirootfs（提供 apk mkpkg） ----------
if [ -z "${APK_ROOT:-}" ]; then
	APK_ROOT="$WORK/alpine"
	if [ ! -x "$APK_ROOT/sbin/apk" ]; then
		[ -f "$WORK/alpine.tar.gz" ] || curl -fsSL -o "$WORK/alpine.tar.gz" "$ALPINE_URL"
		rm -rf "$APK_ROOT"; mkdir -p "$APK_ROOT"
		tar -xzf "$WORK/alpine.tar.gz" -C "$APK_ROOT"
	fi
	APK_CMD="chroot $APK_ROOT /sbin/apk"
	APK_VISIBLE_PREFIX="/work"
	rm -rf "$APK_ROOT/work"; mkdir -p "$APK_ROOT/work/out"
	WORK_IN_CHROOT="$APK_ROOT/work"
else
	# 直接使用系统里的 apk（需 3.x，带 mkpkg）
	APK_CMD="apk"
	APK_VISIBLE_PREFIX="$WORK"
	WORK_IN_CHROOT="$WORK"
fi

# ---------- 准备主程序包 staging ----------
MAIN="$WORK/main"
rm -rf "$MAIN" "$WORK/meta" "$WORK/scripts"
mkdir -p "$MAIN/root" "$WORK/meta/root" "$WORK/scripts"
cp -a "$PROJ/src/payload/." "$MAIN/root/"
# 去掉 CRLF
for f in $(grep -rlI "$(printf '\r')" "$MAIN/root" 2>/dev/null || true); do sed -i 's/\r$//' "$f"; done
sed -i "s/^VERSION=[0-9.]*$/VERSION=$VER/" "$MAIN/root/usr/sbin/linuxbox"
sed -i "s/^VERSION=[0-9.]*$/VERSION=$VER/" "$MAIN/root/usr/libexec/linuxbox/install.sh"
# 页面 JS 按版本命名（main_v<ver>.js），menu.d 指向新文件：浏览器/Argon SPA 不会继续命中旧 main.js 缓存
VIEWDIR="$MAIN/root/www/luci-static/resources/view/linuxbox"
TAG=$(printf '%s' "$VER" | tr -cd '0-9')
if [ -f "$VIEWDIR/main.js" ]; then
	cp "$VIEWDIR/main.js" "$VIEWDIR/main_v${TAG}.js"
	rm -f "$VIEWDIR/main.js"
	sed -i "s/^var LBX_UI_VERSION = '.*';/var LBX_UI_VERSION = '$VER';/" "$VIEWDIR/main_v${TAG}.js"
	sed -i "s#\"path\": \"linuxbox/main\"#\"path\": \"linuxbox/main_v${TAG}\"#" "$MAIN/root/usr/share/luci/menu.d/luci-app-linuxbox.json"
fi
chmod 755 "$MAIN/root/usr/sbin/linuxbox" "$MAIN/root/etc/init.d/linuxbox" \
	"$MAIN/root/usr/libexec/linuxbox/"*.sh "$MAIN/root/usr/libexec/linuxbox/udhcpc.script" \
	"$MAIN/root/usr/libexec/linuxbox/lbx-term-py.py" "$MAIN/root/usr/libexec/linuxbox/filemgr.py" "$MAIN/root/www/linuxbox-term-cgi" "$MAIN/root/www/linuxbox-backup-cgi" "$MAIN/root/www/linuxbox-files-cgi" "$MAIN/root/www/linuxbox-sandbox-cgi" "$MAIN/root/www/linuxbox-storage-cgi" "$MAIN/root/www/linuxbox-jobs-cgi" "$MAIN/root/www/linuxbox-filemgr-cgi"
chmod 755 "$MAIN/root/usr/libexec/runtime-installer/"*.sh
chmod 644 "$MAIN/root/usr/libexec/runtime-installer/versions.conf" "$MAIN/root/usr/libexec/runtime-installer/lib/"* "$MAIN/root/usr/libexec/runtime-installer/assets/"* "$MAIN/root/etc/config/runtime_installer"
chmod 644 "$MAIN/root/usr/libexec/linuxbox/config.default" \
	"$MAIN/root/usr/share/luci/menu.d/luci-app-linuxbox.json" \
	"$MAIN/root/usr/share/rpcd/acl.d/luci-app-linuxbox.json" \
	"$VIEWDIR"/main_v*.js \
	"$MAIN/root/www/luci-static/resources/view/linuxbox/xterm.js" \
	"$MAIN/root/www/luci-static/resources/view/linuxbox/xterm.css" \
	"$MAIN/root/www/luci-static/resources/view/linuxbox/addon-fit.js" \
	"$MAIN/root/www/luci-static/resources/app-icons/linuxbox.svg"
mkdir -p "$MAIN/root/etc/config"
cp "$MAIN/root/usr/libexec/linuxbox/config.default" "$MAIN/root/etc/config/linuxbox"
chmod 644 "$MAIN/root/etc/config/linuxbox"

# apk 包元数据（与 OpenWrt include/package-pack.mk 一致）
mkdir -p "$MAIN/root/lib/apk/packages"
( cd "$MAIN/root" && find . -type f -printf '/%P\n' | grep -v '^/lib/apk/packages/' | sort ) > "$MAIN/root/lib/apk/packages/luci-app-linuxbox.list"
printf '/etc/config/linuxbox\n/etc/config/runtime_installer\n' > "$MAIN/root/lib/apk/packages/luci-app-linuxbox.conffiles"
{ printf '/etc/config/linuxbox %s\n' "$(sha256sum "$MAIN/root/etc/config/linuxbox" | cut -d' ' -f1)"; printf '/etc/config/runtime_installer %s\n' "$(sha256sum "$MAIN/root/etc/config/runtime_installer" | cut -d' ' -f1)"; } > "$MAIN/root/lib/apk/packages/luci-app-linuxbox.conffiles_static"
chmod 644 "$MAIN/root/lib/apk/packages/"*

# ---------- 主程序包脚本 ----------
cat > "$WORK/scripts/main-setup" <<'EOF'
chmod 755 /usr/sbin/linuxbox /etc/init.d/linuxbox /usr/libexec/linuxbox/*.sh /usr/libexec/linuxbox/udhcpc.script 2>/dev/null || true
chmod 755 /usr/libexec/linuxbox/lbx-term-py.py /usr/libexec/linuxbox/filemgr.py /www/linuxbox-term-cgi /www/linuxbox-backup-cgi /www/linuxbox-files-cgi /www/linuxbox-sandbox-cgi /www/linuxbox-storage-cgi /www/linuxbox-jobs-cgi /www/linuxbox-filemgr-cgi 2>/dev/null || true
chmod 644 /etc/config/linuxbox /usr/libexec/linuxbox/config.default /usr/share/luci/menu.d/luci-app-linuxbox.json /usr/share/rpcd/acl.d/luci-app-linuxbox.json 2>/dev/null || true
chmod 755 /usr/libexec/runtime-installer/*.sh 2>/dev/null || true
chmod 644 /usr/libexec/runtime-installer/versions.conf /usr/libexec/runtime-installer/lib/* /usr/libexec/runtime-installer/assets/* /etc/config/runtime_installer 2>/dev/null || true
[ -f /etc/config/runtime_installer ] || { printf "config runtime_installer\n\toption path ''\n\toption target ''\n\toption comps ''\n\toption mode 'skip'\n" > /etc/config/runtime_installer; chmod 644 /etc/config/runtime_installer; }
chmod 644 /www/luci-static/resources/view/linuxbox/xterm.js /www/luci-static/resources/view/linuxbox/xterm.css /www/luci-static/resources/view/linuxbox/addon-fit.js 2>/dev/null || true
[ -x /usr/sbin/linuxbox ] && /usr/sbin/linuxbox term-setup-cgi >/dev/null 2>&1 || true
[ -f /etc/config/linuxbox ] || { [ -f /usr/libexec/linuxbox/config.default ] && cp /usr/libexec/linuxbox/config.default /etc/config/linuxbox; }
[ -x /etc/init.d/linuxbox ] && /etc/init.d/linuxbox enable >/dev/null 2>&1 || true
# 运行环境安装器已集成进 LinuxBox 页面顶部切换栏：清理旧版独立页面/菜单/控制器，避免侧栏出现重复入口和旧缓存页面
rm -f /usr/share/luci/menu.d/luci-app-runtime-installer.json /usr/lib/lua/luci/controller/runtime_installer.lua 2>/dev/null || true
rm -rf /usr/lib/lua/luci/view/runtime-installer /www/luci-static/resources/view/runtime-installer 2>/dev/null || true
# 页面脚本按版本号命名（main_v<ver>.js）：清理旧版 main.js / 其他版本，避免浏览器与 Argon SPA 继续执行旧脚本
_cur=$(sed -n 's#.*linuxbox/\(main[^"]*\)".*#\1#p' /usr/share/luci/menu.d/luci-app-linuxbox.json 2>/dev/null | head -1)
[ -n "$_cur" ] || _cur=main
case "$_cur" in *.js) ;; *) _cur="${_cur}.js" ;; esac
for _f in /www/luci-static/resources/view/linuxbox/main*.js; do
	[ -f "$_f" ] || continue
	[ "$(basename "$_f")" = "$_cur" ] || rm -f "$_f"
done
chmod 644 /www/luci-static/resources/view/linuxbox/"$_cur" 2>/dev/null || true
rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache /tmp/luci-theme-cache 2>/dev/null || true
if [ -x /etc/init.d/rpcd ]; then
	/etc/init.d/rpcd restart >/dev/null 2>&1 || true
fi
EOF
cat > "$WORK/scripts/post-install" <<'EOF'
#!/bin/sh
[ "${IPKG_NO_SCRIPT}" = "1" ] && exit 0
[ -s ${IPKG_INSTROOT}/lib/functions.sh ] || exit 0
. ${IPKG_INSTROOT}/lib/functions.sh
export root="${IPKG_INSTROOT}"
export pkgname="luci-app-linuxbox"
add_group_and_user
default_postinst
[ -n "${IPKG_INSTROOT}" ] && exit 0
EOF
cat "$WORK/scripts/main-setup" >> "$WORK/scripts/post-install"
printf 'exit 0\n' >> "$WORK/scripts/post-install"
cat > "$WORK/scripts/post-upgrade" <<'EOF'
#!/bin/sh
export PKG_UPGRADE=1
[ -n "${IPKG_INSTROOT}" ] && exit 0
EOF
cat "$WORK/scripts/main-setup" >> "$WORK/scripts/post-upgrade"
printf 'exit 0\n' >> "$WORK/scripts/post-upgrade"
cat > "$WORK/scripts/pre-deinstall" <<'EOF'
#!/bin/sh
[ -s ${IPKG_INSTROOT}/lib/functions.sh ] || exit 0
. ${IPKG_INSTROOT}/lib/functions.sh
export root="${IPKG_INSTROOT}"
export pkgname="luci-app-linuxbox"
default_prerm
[ -n "${IPKG_INSTROOT}" ] && exit 0
# 结束安装任务与子系统，清理虚拟网络与数据目录（与页面「卸载」一致）
if [ -x /usr/sbin/linuxbox ]; then
	/usr/sbin/linuxbox install-stop >/dev/null 2>&1 || true
	/usr/sbin/linuxbox stop >/dev/null 2>&1 || true
fi
DATA_DIR=$(uci -q get linuxbox.main.data_dir 2>/dev/null)
[ -n "$DATA_DIR" ] || DATA_DIR=/opt/linuxbox
DISK_MNT=$(uci -q get linuxbox.main.disk_mnt 2>/dev/null)
DISK_MANAGED=$(uci -q get linuxbox.main.disk_managed 2>/dev/null)
[ -n "$DISK_MANAGED" ] || DISK_MANAGED=0
[ "$DATA_DIR" = "/" ] || rm -rf "$DATA_DIR"
if [ "$DISK_MANAGED" = "1" ] && [ -n "$DISK_MNT" ] && [ "$DISK_MNT" != "/" ]; then
	umount "$DISK_MNT" 2>/dev/null || true
	rmdir "$DISK_MNT" 2>/dev/null || true
fi
[ -x /etc/init.d/linuxbox ] && /etc/init.d/linuxbox disable >/dev/null 2>&1 || true
rm -f /etc/rc.d/S*linuxbox /etc/rc.d/K*linuxbox 2>/dev/null || true
exit 0
EOF
cat > "$WORK/scripts/post-deinstall" <<'EOF'
#!/bin/sh
[ -n "${IPKG_INSTROOT}" ] && exit 0
rm -f /etc/config/linuxbox /etc/config/linuxbox-opkg /etc/config/runtime_installer /etc/config/runtime_installer-opkg 2>/dev/null || true
rm -rf /tmp/run/linuxbox /tmp/luci-indexcache* /tmp/luci-modulecache /tmp/cache/istore/installed.json 2>/dev/null || true
rm -f /www/cgi-bin/lbx-term /www/cgi-bin/lbx-backup /www/cgi-bin/lbx-files /www/cgi-bin/lbx-sandbox /www/cgi-bin/lbx-storage /www/cgi-bin/lbx-jobs /www/cgi-bin/lbx-fm 2>/dev/null || true
rmdir /usr/libexec/linuxbox /www/luci-static/resources/view/linuxbox 2>/dev/null || true
[ -x /etc/init.d/rpcd ] && /etc/init.d/rpcd reload >/dev/null 2>&1 || true
exit 0
EOF
chmod 755 "$WORK/scripts/"*

# ---------- 元数据包 staging ----------
META="$WORK/meta"
mkdir -p "$META/root/lib/apk/meta" "$META/root/www/luci-static/resources/app-icons" "$META/root/lib/apk/packages"
python3 - "$PROJ/src/istore/app-meta-linuxbox/linuxbox.json" "$VER" "$REL" "$META/root/lib/apk/meta/linuxbox.json" <<'PY'
import sys, io, json
src, ver, rel, dst = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4]
meta = json.load(io.open(src, encoding='utf-8'))
meta['version'] = ver
meta['release'] = rel
io.open(dst, 'w', encoding='utf-8', newline='\n').write(
    json.dumps(meta, ensure_ascii=False, indent=2) + '\n')
PY
cp "$PROJ/src/istore/app-meta-linuxbox/logo.png" "$META/root/www/luci-static/resources/app-icons/linuxbox.png"
chmod 644 "$META/root/lib/apk/meta/linuxbox.json" "$META/root/www/luci-static/resources/app-icons/linuxbox.png"
( cd "$META/root" && find . -type f -printf '/%P\n' | grep -v '^/lib/apk/packages/' | sort ) > "$META/root/lib/apk/packages/app-meta-linuxbox.list"
chmod 644 "$META/root/lib/apk/packages/"*
cat > "$WORK/scripts/meta-post-install" <<'EOF'
#!/bin/sh
[ "${IPKG_NO_SCRIPT}" = "1" ] && exit 0
[ -s ${IPKG_INSTROOT}/lib/functions.sh ] || exit 0
. ${IPKG_INSTROOT}/lib/functions.sh
export root="${IPKG_INSTROOT}"
export pkgname="app-meta-linuxbox"
default_postinst
[ -n "${IPKG_INSTROOT}" ] && exit 0
# iStore「已安装」扫描 /tmp/run/istore-meta/meta；apk 宿主指向 /lib/apk
rm -f /tmp/run/istore-meta 2>/dev/null || true
mkdir -p /tmp/run 2>/dev/null || true
ln -sf /lib/apk /tmp/run/istore-meta 2>/dev/null || true
rm -f /tmp/cache/istore/installed.json 2>/dev/null || true
rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache 2>/dev/null || true
[ -x /etc/init.d/rpcd ] && { /etc/init.d/rpcd reload >/dev/null 2>&1 || true; }
exit 0
EOF
cat > "$WORK/scripts/meta-pre-deinstall" <<'EOF'
#!/bin/sh
[ -s ${IPKG_INSTROOT}/lib/functions.sh ] || exit 0
. ${IPKG_INSTROOT}/lib/functions.sh
export root="${IPKG_INSTROOT}"
export pkgname="app-meta-linuxbox"
default_prerm
exit 0
EOF
chmod 755 "$WORK/scripts/meta-"*

# 把 staging 同步到 chroot 可见路径
if [ "$WORK_IN_CHROOT" != "$WORK" ]; then
	rm -rf "$WORK_IN_CHROOT/root-main" "$WORK_IN_CHROOT/root-meta" "$WORK_IN_CHROOT/scripts"
	cp -a "$MAIN/root" "$WORK_IN_CHROOT/root-main"
	cp -a "$META/root" "$WORK_IN_CHROOT/root-meta"
	cp -a "$WORK/scripts" "$WORK_IN_CHROOT/scripts"
	R_MAIN="$APK_VISIBLE_PREFIX/root-main"
	R_META="$APK_VISIBLE_PREFIX/root-meta"
	S_DIR="$APK_VISIBLE_PREFIX/scripts"
	O_DIR="$APK_VISIBLE_PREFIX/out"
	HOST_O_DIR="$WORK_IN_CHROOT/out"
else
	R_MAIN="$MAIN/root"; R_META="$META/root"; S_DIR="$WORK/scripts"; O_DIR="$WORK/out"
	HOST_O_DIR="$WORK/out"
	mkdir -p "$O_DIR"
fi

# ---------- apk mkpkg ----------
$APK_CMD mkpkg \
	--info "name:luci-app-linuxbox" --info "version:$APK_VER" \
	--info "description:LinuxBox - run a full Linux subsystem with its own IP on OpenWrt (9 distros, 21 versions)" \
	--info "arch:noarch" --info "license:MIT" --info "origin:linuxbox" \
	--info "url:https://github.com/$GH_REPO" \
	--info "maintainer:HWYWL <HWYWL@users.noreply.github.com>" \
	--info "depends:luci-base" \
	--script "post-install:$S_DIR/post-install" \
	--script "post-upgrade:$S_DIR/post-upgrade" \
	--script "pre-deinstall:$S_DIR/pre-deinstall" \
	--script "post-deinstall:$S_DIR/post-deinstall" \
	--files "$R_MAIN" --output "$O_DIR/luci-app-linuxbox-$APK_VER.apk"

$APK_CMD mkpkg \
	--info "name:app-meta-linuxbox" --info "version:$APK_VER" \
	--info "description:Metadata for linuxbox" \
	--info "arch:noarch" --info "license:MIT" --info "origin:linuxbox" \
	--info "url:https://github.com/$GH_REPO" \
	--info "maintainer:HWYWL <HWYWL@users.noreply.github.com>" \
	--info "depends:luci-app-linuxbox" \
	--script "post-install:$S_DIR/meta-post-install" \
	--script "pre-deinstall:$S_DIR/meta-pre-deinstall" \
	--files "$R_META" --output "$O_DIR/app-meta-linuxbox-$APK_VER.apk"

cp "$HOST_O_DIR/luci-app-linuxbox-$APK_VER.apk" "$HOST_O_DIR/app-meta-linuxbox-$APK_VER.apk" "$OUTDIR/"
chmod 644 "$OUTDIR/luci-app-linuxbox-$APK_VER.apk" "$OUTDIR/app-meta-linuxbox-$APK_VER.apk"

# 刷新校验和（ipk + apk）
( cd "$OUTDIR" && sha256sum *.ipk *.apk 2>/dev/null | sed 's/ \*/  /' | awk '{gsub(/^\*/,"",$2); print $1"  "$2}' > SHA256SUMS )

printf '\n构建完成（iStore apk，未签名，适用于 OpenWrt 25.12+ / apk 版 iStore 本地安装）：\n'
ls -l "$OUTDIR"/*.apk | awk '{printf "  %s  %s 字节\n", $NF, $5}'
printf '  版本    v%s\n\n' "$APK_VER"
