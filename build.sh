#!/bin/sh
# 构建 LinuxBox 自解压安装包（.run）
# 用法： ./build.sh            或  GH_REPO=HWYWL/openwrt-linuxbox ./build.sh
set -e
cd "$(dirname "$0")"

VER=$(sed -n 's/^VER=//p' src/header.sh | head -1)
GH_REPO=${GH_REPO:-HWYWL/openwrt-linuxbox}

BUILD=.build
rm -rf "$BUILD"
mkdir -p "$BUILD/payload" dist
cp -a src/payload/. "$BUILD/payload/"

# 去掉 Windows 编辑器可能留下的 CRLF
for f in $(grep -rlI "$(printf '\r')" "$BUILD" src/header.sh 2>/dev/null); do
	sed -i 's/\r$//' "$f"
done

# 版本号同步写入脚本
sed -i "s/^VERSION=[0-9.]*$/VERSION=$VER/" "$BUILD/payload/usr/sbin/linuxbox" 2>/dev/null || true
sed -i "s/^VERSION=[0-9.]*$/VERSION=$VER/" "$BUILD/payload/usr/libexec/linuxbox/install.sh" 2>/dev/null || true

chmod 755 "$BUILD/payload/usr/sbin/linuxbox" \
	"$BUILD/payload/etc/init.d/linuxbox" \
	"$BUILD/payload/usr/libexec/linuxbox/install.sh" \
	"$BUILD/payload/usr/libexec/linuxbox/udhcpc.script" \
	"$BUILD/payload/usr/libexec/linuxbox/catalog.sh" \
	"$BUILD/payload/usr/libexec/linuxbox/disks.sh" 2>/dev/null || true
chmod 644 "$BUILD/payload/usr/libexec/linuxbox/config.default" 2>/dev/null || true

# iStore 应用元数据：24.x（opkg）读 /usr/lib/opkg/meta，25.x（apk）读 /lib/apk/meta；
# 同一个 .run 里两处各放一份 linuxbox.json + 应用图标 linuxbox.png，
# 装完 iStore「已安装」即可看到 LinuxBox 卡片，无需按 24/25 分不同包
mkdir -p "$BUILD/payload/usr/lib/opkg/meta" "$BUILD/payload/lib/apk/meta" \
	"$BUILD/payload/www/luci-static/resources/app-icons"
sed -e 's/"version": "[^"]*"/"version": "'"$VER"'"/' \
	-e 's/"release": [0-9]*/"release": 1/' \
	src/istore/app-meta-linuxbox/linuxbox.json > "$BUILD/payload/usr/lib/opkg/meta/linuxbox.json"
cp "$BUILD/payload/usr/lib/opkg/meta/linuxbox.json" "$BUILD/payload/lib/apk/meta/linuxbox.json"
cp src/istore/app-meta-linuxbox/logo.png "$BUILD/payload/www/luci-static/resources/app-icons/linuxbox.png"
chmod 644 "$BUILD/payload/usr/lib/opkg/meta/linuxbox.json" \
	"$BUILD/payload/lib/apk/meta/linuxbox.json" \
	"$BUILD/payload/www/luci-static/resources/app-icons/linuxbox.png"

tar -czf "$BUILD/payload.tgz" --owner=0 --group=0 --numeric-owner --sort=name \
	-C "$BUILD/payload" .

OUT="dist/linuxbox-$VER.run"
cat src/header.sh "$BUILD/payload.tgz" > "$OUT"
chmod 755 "$OUT"
rm -rf "$BUILD"

SZ=$(wc -c < "$OUT" | tr -d ' ')
SHA=$(sha256sum "$OUT" | cut -d' ' -f1)
printf '%s  linuxbox-%s.run\n' "$SHA" "$VER" > "$OUT.sha256"

printf '\n构建完成：%s\n' "$OUT"
printf '  版本    v%s\n' "$VER"
printf '  体积    %s KB\n' "$((SZ / 1024))"
printf '  SHA256  %s\n\n' "$SHA"
