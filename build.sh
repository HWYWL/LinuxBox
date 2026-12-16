#!/bin/sh
# 构建 LinuxBox 自解压安装包（.run）
# .run 载荷内嵌标准 ipk 与 apk 软件包：安装时按宿主包管理器（opkg/apk）安装，
# 因此会登记到软件包数据库，iStore / opkg / apk 的卸载与升级均可正常工作。
#
# 构建顺序（版本号来自 src/header.sh）：
#   1) sh build-istore.sh                 # 生成 dist/istore/*.ipk
#   2) sh build-apk.sh                    # 生成 dist/istore/*.apk（需 Linux/WSL root）
#   3) sh build.sh                        # 打包 dist/linuxbox-<ver>.run
# 若 ipk 缺失，build.sh 会自动运行 build-istore.sh；apk 缺失时会给出提示。
set -e
cd "$(dirname "$0")"

VER=$(sed -n 's/^VER=//p' src/header.sh | head -1)
OUTDIR=dist/istore
MAIN_IPK="$OUTDIR/luci-app-linuxbox_${VER}-1_all.ipk"
META_IPK="$OUTDIR/app-meta-linuxbox_${VER}-1_all.ipk"
MAIN_APK="$OUTDIR/luci-app-linuxbox-${VER}-r1.apk"
META_APK="$OUTDIR/app-meta-linuxbox-${VER}-r1.apk"

if [ ! -f "$MAIN_IPK" ] || [ ! -f "$META_IPK" ]; then
	echo "未找到 v$VER 的 ipk 软件包，先运行 build-istore.sh ..."
	sh build-istore.sh
fi
if [ ! -f "$MAIN_APK" ] || [ ! -f "$META_APK" ]; then
	echo "错误：未找到 v$VER 的 apk 软件包：" >&2
	echo "  $MAIN_APK" >&2
	echo "  $META_APK" >&2
	echo "请先在 Linux（或 WSL）root 环境运行 sh build-apk.sh 生成，再执行 sh build.sh。" >&2
	exit 1
fi

BUILD=.build
rm -rf "$BUILD"
mkdir -p "$BUILD/payload/ipk" "$BUILD/payload/apk" dist
cp "$MAIN_IPK" "$META_IPK" "$BUILD/payload/ipk/"
cp "$MAIN_APK" "$META_APK" "$BUILD/payload/apk/"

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
printf '  内含    ipk: luci-app-linuxbox + app-meta-linuxbox（opkg / iStoreOS）\n'
printf '          apk: luci-app-linuxbox + app-meta-linuxbox（OpenWrt 25.12+）\n'
printf '  SHA256  %s\n\n' "$SHA"
