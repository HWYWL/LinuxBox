#!/bin/sh
# 构建 iStore 软件商店安装包（opkg ipk）：
#   dist/istore/luci-app-linuxbox_<ver>-1_all.ipk     主程序包（LuCI 页面 + 后端脚本 + 启动脚本 + 默认配置）
#   dist/istore/app-meta-linuxbox_<ver>-1_all.ipk      iStore 元数据包（应用清单 JSON + 图标，依赖主程序包）
# 用法： sh build-istore.sh
set -e
cd "$(dirname "$0")"

VER=$(sed -n 's/^VER=//p' src/header.sh | head -1)
REL=1
GH_REPO=${GH_REPO:-HWYWL/LinuxBox}
EPOCH=$(date +%s)
OUTDIR=dist/istore
BUILD=.build-istore

rm -rf "$BUILD"
mkdir -p "$BUILD" "$OUTDIR"
rm -f "$OUTDIR"/*.ipk "$OUTDIR"/Packages* "$OUTDIR"/SHA256SUMS

# 统一换行符
sync_payload() {
	_dst="$1"
	rm -rf "$_dst"
	mkdir -p "$_dst"
	cp -a src/payload/. "$_dst/"
	for f in $(grep -rlI "$(printf '\r')" "$_dst" 2>/dev/null); do
		sed -i 's/\r$//' "$f"
	done
	sed -i "s/^VERSION=[0-9.]*$/VERSION=$VER/" "$_dst/usr/sbin/linuxbox" 2>/dev/null || true
	sed -i "s/^VERSION=[0-9.]*$/VERSION=$VER/" "$_dst/usr/libexec/linuxbox/install.sh" 2>/dev/null || true
	# 页面 JS 按版本命名（main_v<ver>.js），menu.d 指向新文件：浏览器/Argon SPA 不会继续命中旧 main.js 缓存
	_viewdir="$_dst/www/luci-static/resources/view/linuxbox"
	_tag=$(printf '%s' "$VER" | tr -cd '0-9')
	if [ -f "$_viewdir/main.js" ]; then
		cp "$_viewdir/main.js" "$_viewdir/main_v${_tag}.js"
		rm -f "$_viewdir/main.js"
		sed -i "s/^var LBX_UI_VERSION = '.*';/var LBX_UI_VERSION = '$VER';/" "$_viewdir/main_v${_tag}.js"
		sed -i "s#\"path\": \"linuxbox/main\"#\"path\": \"linuxbox/main_v${_tag}\"#" "$_dst/usr/share/luci/menu.d/luci-app-linuxbox.json"
	fi
	chmod 755 "$_dst/usr/sbin/linuxbox" \
		"$_dst/etc/init.d/linuxbox" \
		"$_dst/usr/libexec/linuxbox/install.sh" \
		"$_dst/usr/libexec/linuxbox/udhcpc.script" \
		"$_dst/usr/libexec/linuxbox/catalog.sh" \
		"$_dst/usr/libexec/linuxbox/disks.sh" 2>/dev/null || true
	chmod 755 "$_dst/www/linuxbox-term-cgi" "$_dst/www/linuxbox-backup-cgi" "$_dst/www/linuxbox-files-cgi" "$_dst/www/linuxbox-sandbox-cgi" "$_dst/www/linuxbox-storage-cgi" "$_dst/www/linuxbox-jobs-cgi" "$_dst/www/linuxbox-filemgr-cgi" "$_dst/usr/libexec/linuxbox/lbx-term-py.py" "$_dst/usr/libexec/linuxbox/filemgr.py" 2>/dev/null || true
	chmod 755 "$_dst/usr/libexec/runtime-installer/"*.sh 2>/dev/null || true
	chmod 644 "$_dst/usr/libexec/runtime-installer/versions.conf" "$_dst/usr/libexec/runtime-installer/lib/"* "$_dst/usr/libexec/runtime-installer/assets/"* "$_dst/etc/config/runtime_installer" 2>/dev/null || true
	chmod 644 "$_dst/usr/libexec/linuxbox/config.default" \
		"$_dst/usr/share/luci/menu.d/luci-app-linuxbox.json" \
		"$_dst/usr/share/rpcd/acl.d/luci-app-linuxbox.json" \
		"$_viewdir"/main_v*.js \
		"$_dst/www/luci-static/resources/view/linuxbox/xterm.js" \
		"$_dst/www/luci-static/resources/view/linuxbox/xterm.css" \
		"$_dst/www/luci-static/resources/view/linuxbox/addon-fit.js" \
		"$_dst/www/luci-static/resources/app-icons/linuxbox.svg" 2>/dev/null || true
}

# 打包 ipk（外层为 gzip 压缩的 tar：debian-binary + control.tar.gz + data.tar.gz，与 iStore 仓库一致）
pack_ipk() {
	_pkg="$1" _data="$2" _ctrl="$3" _out="$4"
	rm -rf "$BUILD/outer"
	mkdir -p "$BUILD/outer"
	printf '2.0\n' > "$BUILD/outer/debian-binary"
	tar -czf "$BUILD/control.tar.gz" --owner=0 --group=0 --numeric-owner --sort=name -C "$_ctrl" .
	tar -czf "$BUILD/data.tar.gz" --owner=0 --group=0 --numeric-owner --sort=name -C "$_data" .
	cp "$BUILD/control.tar.gz" "$BUILD/data.tar.gz" "$BUILD/outer/"
	tar -czf "$_out" --owner=0 --group=0 --numeric-owner --sort=name -C "$BUILD/outer" ./debian-binary ./control.tar.gz ./data.tar.gz
	chmod 644 "$_out"
}

# ---------- 主程序包 luci-app-linuxbox ----------
DATA="$BUILD/data-main"
CTRL="$BUILD/ctrl-main"
sync_payload "$DATA"
# 首次安装即带默认配置（conffiles 管理，升级/卸载不丢用户设置）
mkdir -p "$DATA/etc/config"
cp "$DATA/usr/libexec/linuxbox/config.default" "$DATA/etc/config/linuxbox"
chmod 644 "$DATA/etc/config/linuxbox"
mkdir -p "$CTRL"
printf '/etc/config/linuxbox\n/etc/config/runtime_installer\n' > "$CTRL/conffiles"
cp src/istore/control/luci-app-linuxbox.postinst "$CTRL/postinst"
cp src/istore/control/luci-app-linuxbox.prerm "$CTRL/prerm"
cp src/istore/control/luci-app-linuxbox.postrm "$CTRL/postrm"
chmod 755 "$CTRL/postinst" "$CTRL/prerm" "$CTRL/postrm"
SIZE=$(find "$DATA" -type f -printf '%s\n' | awk '{s+=$1} END{print s}')
cat > "$CTRL/control" <<EOF
Package: luci-app-linuxbox
Version: ${VER}-${REL}
Depends: luci-base
Source: https://github.com/${GH_REPO}
SourceName: luci-app-linuxbox
License: MIT
Section: luci
SourceDateEpoch: ${EPOCH}
Maintainer: HWYWL <HWYWL@users.noreply.github.com>
Architecture: all
Installed-Size: ${SIZE}
Description: LinuxBox 子系统 - 在 OpenWrt 上运行带独立 IP 的完整 Linux 子系统
 支持 Ubuntu、Debian、Alpine、Fedora、Rocky Linux、openEuler、Anolis OS、openSUSE、Arch Linux，
 网页选择安装硬盘、系统与版本，独立 DHCP IP、端口隔离、root 密码与 SSH 登录。
EOF
chmod 644 "$CTRL/control" "$CTRL/conffiles"
pack_ipk luci-app-linuxbox "$DATA" "$CTRL" "$OUTDIR/luci-app-linuxbox_${VER}-${REL}_all.ipk"

# ---------- iStore 元数据包 app-meta-linuxbox ----------
DATA="$BUILD/data-meta"
CTRL="$BUILD/ctrl-meta"
mkdir -p "$DATA/usr/lib/opkg/meta" "$DATA/www/luci-static/resources/app-icons" "$CTRL"
# 用构建版本号刷新清单中的版本
python - "$VER" "$REL" <<'PY'
import sys, io, json, os
ver, rel = sys.argv[1], int(sys.argv[2])
src = 'src/istore/app-meta-linuxbox/linuxbox.json'
meta = json.load(io.open(src, encoding='utf-8'))
meta['version'] = ver
meta['release'] = rel
dst = '.build-istore/data-meta/usr/lib/opkg/meta/linuxbox.json'
io.open(dst, 'w', encoding='utf-8', newline='\n').write(json.dumps(meta, ensure_ascii=False, indent=2) + '\n')
PY
cp src/istore/app-meta-linuxbox/logo.png "$DATA/www/luci-static/resources/app-icons/linuxbox.png"
chmod 644 "$DATA/usr/lib/opkg/meta/linuxbox.json" "$DATA/www/luci-static/resources/app-icons/linuxbox.png"
cp src/istore/control/app-meta-linuxbox.postinst "$CTRL/postinst"
cp src/istore/control/app-meta-linuxbox.prerm "$CTRL/prerm"
chmod 755 "$CTRL/postinst" "$CTRL/prerm"
META_SIZE=$(find "$DATA" -type f -printf '%s\n' | awk '{s+=$1} END{print s}')
cat > "$CTRL/control" <<EOF
Package: app-meta-linuxbox
Version: ${VER}-${REL}
Depends: libc, luci-app-linuxbox
Provides: app-meta-linuxbox-any
Section: meta
Source: https://github.com/${GH_REPO}
SourceName: app-meta-linuxbox
License: MIT
SourceDateEpoch: ${EPOCH}
Maintainer: HWYWL <HWYWL@users.noreply.github.com>
Architecture: all
Installed-Size: ${META_SIZE}
Description:  Metadata for linuxbox
EOF
chmod 644 "$CTRL/control"
pack_ipk app-meta-linuxbox "$DATA" "$CTRL" "$OUTDIR/app-meta-linuxbox_${VER}-${REL}_all.ipk"

# 校验和
( cd "$OUTDIR" && sha256sum *.ipk | sed 's/ \\*/  /' > SHA256SUMS )
rm -rf "$BUILD"

printf '\n构建完成（iStore）：\n'
ls -l "$OUTDIR"/*.ipk | awk '{printf "  %s  %s 字节\n", $NF, $5}'
printf '  版本    v%s-%s\n' "$VER" "$REL"
printf '  SHA256  %s\n\n' "$(cat "$OUTDIR/SHA256SUMS" | tr '\n' ' ')"
