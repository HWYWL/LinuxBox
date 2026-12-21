#!/bin/sh
# LinuxBox 安装 / 切换系统 / 重装脚本（可重复执行）
#
# 用法：
#   install.sh                                  升级/修复当前系统；无系统时只安装程序与 LuCI 页面（不自动下载系统）
#   install.sh --os alpine --ver 3.22.8         全新安装或切换到指定系统
#   install.sh --os ubuntu --ver 24.04.5 --reinstall   清空 rootfs 重装当前系统
#   install.sh ... --password-file <路径>        安装后同时设置 root 密码
#
# 所有进度写入 /tmp/run/linuxbox/job 与 job.log，供 LuCI 页面实时读取。

VERSION=0.5.11
# 从 LuCI(rpcd) 启动时可能继承 umask 077，统一为 022，避免 rootfs 内文件（resolv.conf 等）只有 root 可读
umask 022
PKG_DIR=/usr/libexec/linuxbox
CATALOG=$PKG_DIR/catalog.sh
# 网页终端 CGI 软链 + uhttpd cgi_prefix（未安装任何系统时也要生效，所以在此处执行）
ensure_term_cgi() {
	[ -f /www/linuxbox-term-cgi ] && chmod 755 /www/linuxbox-term-cgi 2>/dev/null || true
	mkdir -p /www/cgi-bin 2>/dev/null || true
	ln -sf ../linuxbox-term-cgi /www/cgi-bin/lbx-term 2>/dev/null || true
	[ -f "$STATUS_CLI" ] && [ -x "$STATUS_CLI" ] && "$STATUS_CLI" term-setup-cgi >/dev/null 2>&1 || true
}
ensure_term_cgi
DISKS_SH=$PKG_DIR/disks.sh
STATUS_CLI=/usr/sbin/linuxbox
# 多子系统：子段（SUB_CFG=sub_N）独立读写、独立状态目录 / 独立数据目录；默认子系统 SUB_CFG=main
SUB_CFG="${LINUXBOX_CFG:-main}"
STATE_DIR="${LINUXBOX_STATE:-/tmp/run/linuxbox}"
# 后续 start/stop/exec 等命令都指向当前子系统（默认子系统不带参数，保持旧行为）
SUBARG=""
[ "$SUB_CFG" = "main" ] || [ -z "$SUB_CFG" ] || SUBARG="-n ${LINUXBOX_ID:-}"
# 当前配置的数据目录 / 根文件系统（旧系统所在位置）
if [ "${LINUXBOX_ID:-linuxbox}" = "linuxbox" ] || [ "$SUB_CFG" = "main" ]; then
	OLD_DATA_DIR="${LINUXBOX_DATA_DIR:-$(uci -q get linuxbox.main.data_dir 2>/dev/null || true)}"
	[ -n "$OLD_DATA_DIR" ] || OLD_DATA_DIR=/opt/linuxbox
else
	OLD_DATA_DIR="${LINUXBOX_DATA_DIR:-$(uci -q get "linuxbox.$SUB_CFG.data_dir" 2>/dev/null || true)}"
	[ -n "$OLD_DATA_DIR" ] || OLD_DATA_DIR="/opt/linuxbox/${LINUXBOX_ID:-s1}"
fi
OLD_ROOTFS="$OLD_DATA_DIR/rootfs"
# 本次安装目标（默认与旧位置相同；--disk 可切换到其他硬盘）
DATA_DIR="$OLD_DATA_DIR"
ROOTFS="$DATA_DIR/rootfs"
JOB="$STATE_DIR/job"
LOG="$STATE_DIR/job.log"

OS=""; VER=""; FORCE=0; PW_FILE=""; TARGET_DISK=""
while [ "$#" -gt 0 ]; do
	case "$1" in
		--os) OS="$2"; shift 2 ;;
		--ver) VER="$2"; shift 2 ;;
		--reinstall) FORCE=1; shift ;;
		--password-file) PW_FILE="$2"; shift 2 ;;
		--disk) TARGET_DISK="$2"; shift 2 ;;
		*) shift ;;
	esac
done

say() { echo "[linuxbox] $*"; }
warn() { echo "[linuxbox] 警告: $*" >&2; }
fail() { echo "[linuxbox] 错误: $*" >&2; exit 1; }
log() { logger -t linuxbox-install "$*" 2>/dev/null || true; }

[ "$(id -u)" = "0" ] || fail "请以 root 运行"
[ -f "$CATALOG" ] || fail "缺少镜像目录 $CATALOG"
. "$CATALOG"
[ -f "$DISKS_SH" ] && . "$DISKS_SH"

# ---------- 旧磁盘信息（切换硬盘成功后用于清理） ----------
OLD_DISK_MNT=$(uci -q get "linuxbox.$SUB_CFG.disk_mnt" 2>/dev/null || true)
OLD_DISK_MANAGED=$(uci -q get "linuxbox.$SUB_CFG.disk_managed" 2>/dev/null || true)
[ -n "$OLD_DISK_MANAGED" ] || OLD_DISK_MANAGED=0
OLD_HAS_ROOTFS=0
[ -x "$OLD_ROOTFS/bin/sh" ] && OLD_HAS_ROOTFS=1

# ---------- 解析本次目标硬盘 ----------
TARGET_KIND=""; TARGET_DEV=""; TARGET_MNT=""; TARGET_FS=""; TARGET_UUID=""
TARGET_NEED_MOUNT=0; TARGET_MOUNTED_BY_US=0; SWITCHED=0; CONFIG_SWITCHED=0; DISK_CHANGED=0
if [ -n "$TARGET_DISK" ]; then
	[ -f "$DISKS_SH" ] || fail "缺少硬盘识别脚本 $DISKS_SH"
	lbx_disk_resolve "$TARGET_DISK" || fail "找不到所选硬盘：$TARGET_DISK（硬盘可能已拔出）"
	[ "$DSK_SELECTABLE" = "1" ] || fail "所选硬盘不可用：${DSK_REASON:-不支持的文件系统}"
	TARGET_KIND="$DSK_KIND"; TARGET_DEV="$DSK_DEV"; TARGET_MNT="$DSK_MOUNT"; TARGET_FS="$DSK_FS"; TARGET_UUID="$DSK_UUID"
	[ "$DSK_KIND" = "unmounted" ] && TARGET_NEED_MOUNT=1
	DATA_DIR="$DSK_DATA_DIR"
	# 多子系统：外置盘按子系统分目录（<mnt>/linuxbox/<id>），默认子系统沿用 <mnt>/linuxbox
	if [ "${LINUXBOX_ID:-linuxbox}" != "linuxbox" ] && [ "$SUB_CFG" != "main" ]; then
		DATA_DIR="${DSK_DATA_DIR%/}/$LINUXBOX_ID"
	fi
else
	DATA_DIR="$OLD_DATA_DIR"
fi
[ -n "$DATA_DIR" ] || fail "数据目录为空"
[ "$DATA_DIR" = "/" ] && fail "数据目录不能是根目录"
ROOTFS="$DATA_DIR/rootfs"
[ "$DATA_DIR" != "$OLD_DATA_DIR" ] && DISK_CHANGED=1

# ---------- 日志与进度 ----------
J_RUNNING=0
J_DONE=0
J_OK=0
J_PHASE="prep"
J_PERCENT=0
J_MSG=""
J_STARTED=$(date +%s)

job_flush() {
	mkdir -p "$STATE_DIR" 2>/dev/null || true
	{
		echo "RUNNING=$J_RUNNING"
		echo "PID=$$"
		echo "OS=$OS"
		echo "VER=$VER"
		echo "FORCE=$FORCE"
		echo "PHASE=$J_PHASE"
		echo "PERCENT=$J_PERCENT"
		echo "MESSAGE=$J_MSG"
		echo "STARTED_AT=$J_STARTED"
		echo "UPDATED_AT=$(date +%s)"
		echo "DONE=$J_DONE"
		echo "OK=$J_OK"
	} > "$JOB.tmp.$$" 2>/dev/null && mv -f "$JOB.tmp.$$" "$JOB"
}

job_log() {
	printf '%s\n' "$*" >> "$LOG" 2>/dev/null
	printf '%s\n' "$*"
}

job_set() {
	J_PHASE="$1"; J_PERCENT="$2"; J_MSG="$3"
	job_flush
	job_log "[$J_PERCENT%] $3"
}

# 安装尚未切换配置前，卸载本次临时挂载的目标数据盘（失败/取消时恢复原状）
release_target_disk() {
	if [ "$TARGET_MOUNTED_BY_US" = "1" ] && [ "$CONFIG_SWITCHED" != "1" ] && [ -n "$TARGET_MNT" ] && [ "$TARGET_MNT" != "/" ]; then
		umount "$TARGET_MNT" 2>/dev/null || true
		rmdir "$TARGET_MNT" 2>/dev/null || true
		TARGET_MOUNTED_BY_US=0
	fi
}

job_fail() {
	J_RUNNING=0; J_DONE=1; J_OK=0; J_PHASE="fail"; J_MSG="$1"
	job_flush
	job_log "[错误] $1"
	log "install failed: $1"
	rm -f "$DATA_DIR"/*.part "$STATE_DIR/pw.tmp" 2>/dev/null || true
	rm -rf "$ROOTFS.oci" "$ROOTFS.docker" 2>/dev/null || true
	release_target_disk
	exit 1
}

job_cancel() {
	J_RUNNING=0; J_DONE=1; J_OK=0; J_PHASE="cancelled"; J_MSG="已取消安装"
	job_flush
	job_log "[已取消] 安装被中止"
	rm -f "$DATA_DIR"/*.part "$STATE_DIR/pw.tmp" 2>/dev/null || true
	# 切换前的取消：清掉目标盘上的半成品 rootfs.new；旧位置 rootfs 完全未被改动
	rm -rf "$ROOTFS.new" "$ROOTFS.oci" "$ROOTFS.docker" 2>/dev/null || true
	release_target_disk
	exit 143
}

trap 'job_cancel' TERM INT HUP

# ---------- 防并发：已有安装进程在跑则退出 ----------
if [ -f "$JOB" ]; then
	old_pid=$(sed -n 's/^PID=//p' "$JOB" 2>/dev/null | head -1)
	old_run=$(sed -n 's/^RUNNING=//p' "$JOB" 2>/dev/null | head -1)
	if [ "$old_run" = "1" ] && [ -n "$old_pid" ] && [ "$old_pid" != "$$" ] && kill -0 "$old_pid" 2>/dev/null; then
		echo "已有安装任务正在进行（PID $old_pid）" >&2
		exit 1
	fi
fi

# ---------- 读取密码（读完立即删除临时文件） ----------
PW=""
if [ -n "$PW_FILE" ] && [ -f "$PW_FILE" ]; then
	IFS= read -r PW < "$PW_FILE" || true
	rm -f "$PW_FILE"
	case "$PW" in
		*:*) PW=""; warn "密码包含冒号，已忽略，改用默认密码" ;;
	esac
fi

lbx_arch || fail "暂不支持当前架构 $(uname -m)（支持 x86_64 / aarch64 / armv7 / armv6 / 32位 x86）"

# 宿主 OpenWrt 版本与包管理器：24.x 使用 opkg，25.x（25.12+）使用 apk
is_apk() {
	[ -s /etc/apk/arch ] && return 0
	command -v apk >/dev/null 2>&1 && ! command -v opkg >/dev/null 2>&1
}
HOST_NAME=$(sed -n "s/^DISTRIB_DESCRIPTION=\(.*\)$/\1/p" /etc/openwrt_release 2>/dev/null | tr -d "'\"" | head -1)
[ -n "$HOST_NAME" ] || HOST_NAME="OpenWrt"
HOST_PM="opkg"; is_apk && HOST_PM="apk"
HOST_DESC="$HOST_NAME · $HOST_PM · $(uname -m)"

# ---------- 确定目标系统：无参数时升级/修复现有系统 ----------
NEED_INSTALL=0
HAVE_ROOTFS=0
[ -x "$ROOTFS/bin/sh" ] && HAVE_ROOTFS=1
if [ -z "$OS" ] && [ -z "$VER" ]; then
	if [ "$HAVE_ROOTFS" = 1 ] && lbx_infer_installed "$ROOTFS"; then
		OS=$INF_OS; VER=$INF_VER
		NEED_INSTALL=0
	else
		# 未指定系统且尚无系统：只装程序与 LuCI 页面，不自动下载系统，
		# 由用户在页面选择系统/版本/硬盘后再安装，避免默认落到空间不足的硬盘
		if [ ! -f /etc/config/linuxbox ] && [ -f "$PKG_DIR/config.default" ]; then
			cp "$PKG_DIR/config.default" /etc/config/linuxbox
			chmod 644 /etc/config/linuxbox
		fi
		if [ -x /etc/init.d/linuxbox ]; then
			/etc/init.d/linuxbox enable >/dev/null 2>&1 || true
		fi
		rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache 2>/dev/null || true
		if [ -x /etc/init.d/rpcd ]; then
			/etc/init.d/rpcd reload >/dev/null 2>&1 || true
		fi
		say "LinuxBox v$VERSION 程序与 LuCI 页面已安装。"
		say "尚未安装 Linux 系统：请打开 LuCI → 服务 → LinuxBox 子系统（或 iStore 中的 LinuxBox 卡片），"
		say "选择系统、版本与安装硬盘后点击“开始安装”。"
		exit 0
	fi
else
	[ -n "$OS" ] && [ -n "$VER" ] || fail "请同时指定 --os 与 --ver"
	if [ "$DISK_CHANGED" = 1 ]; then
		# 切换硬盘：目标盘上无论之前有什么都在此全新部署
		NEED_INSTALL=1
	elif [ "$HAVE_ROOTFS" = 1 ] && lbx_infer_installed "$ROOTFS"; then
		if [ "$FORCE" = 1 ] || [ "$INF_OS" != "$OS" ] || [ "$INF_VER" != "$VER" ]; then
			NEED_INSTALL=1
		fi
	else
		NEED_INSTALL=1
	fi
fi
img_lookup "$OS" "$VER" || fail "不支持的系统/版本: $OS $VER"

# 保留系统的自定义密码状态（仅在不动 rootfs 时沿用）
CUSTOM_PW=$(uci -q get "linuxbox.$SUB_CFG.custom_password" 2>/dev/null || true)
[ -n "$CUSTOM_PW" ] || CUSTOM_PW=0

mkdir -p "$STATE_DIR" || fail "无法创建 $STATE_DIR"
: > "$LOG" 2>/dev/null || true
J_RUNNING=1; J_DONE=0; J_OK=0; J_PHASE="prep"; J_PERCENT=1; J_MSG="准备安装环境"
job_flush
trap 'job_cancel' TERM INT HUP

job_set prep 3 "目标系统：$IMG_PRETTY（$LBX_LABEL）"
job_log "宿主：$HOST_DESC"
say "宿主环境: $HOST_DESC"
if [ -n "$TARGET_DEV" ]; then
	job_log "安装硬盘：$TARGET_DEV（$TARGET_KIND · $TARGET_FS）→ $DATA_DIR"
else
	job_log "安装位置：$DATA_DIR（沿用当前数据目录）"
fi
[ "$NEED_INSTALL" = 1 ] && job_log "安装方式：全新写入 rootfs（替换现有系统）" || job_log "安装方式：保留现有 rootfs，仅修复配置与服务"
say "LinuxBox v$VERSION 安装程序"
say "目标系统: $IMG_PRETTY  数据目录: $DATA_DIR"

# ---------- 配置默认项 ----------
if [ ! -f /etc/config/linuxbox ] && [ -f "$PKG_DIR/config.default" ]; then
	cp "$PKG_DIR/config.default" /etc/config/linuxbox
	chmod 644 /etc/config/linuxbox
fi

# ---------- 依赖 ----------
job_set deps 6 "检查依赖（ip-full / kmod-veth / curl）..."
pkg_install() {
	if is_apk; then
		apk add "$@" >>"$LOG" 2>&1 || { apk update >>"$LOG" 2>&1 && apk add "$@" >>"$LOG" 2>&1; }
	else
		opkg install "$@" >>"$LOG" 2>&1 || { opkg update >>"$LOG" 2>&1 && opkg install "$@" >>"$LOG" 2>&1; }
	fi
}

ip_ok() { ip -V 2>&1 | grep -q iproute2 && ip netns list >/dev/null 2>&1; }
if ! ip_ok; then
	job_log "安装 ip-full ..."
	# OpenWrt 25.12（apk）：ip-full 与 ip-tiny 冲突，需先移除 ip-tiny
	if is_apk; then apk del ip-tiny >>"$LOG" 2>&1 || true; fi
	if ! pkg_install ip-full; then
		if is_apk; then pkg_install ip-tiny >>"$LOG" 2>&1 || true; fi
		job_fail "ip-full 安装失败（请检查 opkg/apk 源）"
	fi
fi
ip_ok || job_fail "ip-full 安装后仍不可用（需要 iproute2 与 ip netns）"
if [ ! -s "$ROOTFS/bin/sh" ] || ! ip link add lbchk0 type veth peer name lbchk1 2>/dev/null; then
	ip link del lbchk0 2>/dev/null || true
	command -v curl >/dev/null 2>&1 || job_log "安装 curl ..."
	command -v curl >/dev/null 2>&1 || pkg_install curl || true
	if ! ip link add lbchk0 type veth peer name lbchk1 2>/dev/null; then
		ip link del lbchk0 2>/dev/null || true
		job_log "安装 kmod-veth ..."
		pkg_install kmod-veth || true
		modprobe veth 2>/dev/null || true
		if ip link add lbchk0 type veth peer name lbchk1 2>/dev/null; then
			ip link del lbchk0 2>/dev/null || true
		else
			job_fail "内核不支持 veth（缺少 kmod-veth），无法创建虚拟网卡"
		fi
	else
		ip link del lbchk0 2>/dev/null || true
	fi
fi
if ! command -v curl >/dev/null 2>&1; then
	pkg_install curl || true
fi
command -v curl >/dev/null 2>&1 || job_fail "curl 不可用，无法下载根文件系统"
# HTTPS 镜像依赖 CA 证书；缺失时补齐（25.12/apk 同时有 ca-bundle 与 ca-certificates）
if ! curl -fsI --connect-timeout 8 https://mirrors.tuna.tsinghua.edu.cn/ >/dev/null 2>&1; then
	job_log "补齐 CA 证书（ca-bundle / ca-certificates）..."
	pkg_install ca-bundle || true
	if is_apk; then pkg_install ca-certificates || true; fi
fi
command -v udhcpc >/dev/null 2>&1 || job_fail "缺少 udhcpc（busybox 默认应自带）"
command -v sha256sum >/dev/null 2>&1 || job_fail "缺少 sha256sum"
# Debian / Fedora / Rocky / openEuler 镜像为 xz 压缩，解压需要 xz
if [ "$IMG_FMT" = "tar.xz" ] || [ "$IMG_FMT" = "oci" ] || [ "$IMG_FMT" = "docker" ]; then
	if ! command -v xz >/dev/null 2>&1; then
		job_log "安装 xz（解压 xz 镜像需要）..."
		pkg_install xz-utils || pkg_install xz || true
	fi
	command -v xz >/dev/null 2>&1 || job_fail "缺少 xz 解压工具（请先安装 xz / xz-utils 后重试）"
fi

# ---------- 挂载目标硬盘（仅选中的未挂载分区需要） ----------
mount_target_disk() {
	[ "$TARGET_NEED_MOUNT" = 1 ] || return 0
	[ -n "$TARGET_DEV" ] && [ -n "$TARGET_MNT" ] || return 1
	if grep -qs " $TARGET_MNT " /proc/mounts; then
		TARGET_NEED_MOUNT=0
		return 0
	fi
	mkdir -p "$TARGET_MNT" || return 1
	if mount -t "$TARGET_FS" -o rw,noatime "$TARGET_DEV" "$TARGET_MNT" >>"$LOG" 2>&1; then
		TARGET_MOUNTED_BY_US=1; TARGET_NEED_MOUNT=0
		return 0
	fi
	# 缺少文件系统内核模块时补装后再试一次
	case "$TARGET_FS" in
		ext4) pkg_install kmod-fs-ext4 ;;
		f2fs) pkg_install kmod-fs-f2fs ;;
		xfs) pkg_install kmod-fs-xfs ;;
		btrfs) pkg_install kmod-fs-btrfs ;;
	esac
	if mount -t "$TARGET_FS" -o rw,noatime "$TARGET_DEV" "$TARGET_MNT" >>"$LOG" 2>&1; then
		TARGET_MOUNTED_BY_US=1; TARGET_NEED_MOUNT=0
		return 0
	fi
	return 1
}
if ! mount_target_disk; then
	job_fail "无法挂载所选硬盘 $TARGET_DEV 到 $TARGET_MNT（请检查分区文件系统与内核模块）"
fi
mkdir -p "$DATA_DIR" || job_fail "无法创建数据目录 $DATA_DIR"

# ---------- 磁盘空间检查 ----------
free_kb=$(df -Pk "$DATA_DIR" 2>/dev/null | awk 'NR==2{print $4}')
[ -n "$free_kb" ] || free_kb=0
old_mb=0
if [ "$NEED_INSTALL" = 1 ] && [ -d "$ROOTFS" ]; then
	old_mb=$(du -sm "$ROOTFS" 2>/dev/null | awk '{print $1}')
	[ -n "$old_mb" ] || old_mb=0
fi
# 切换硬盘：若旧系统与新位置在同一文件系统上，峰值还要加上旧系统占用（成功后才删除）
other_mb=0
if [ "$NEED_INSTALL" = 1 ] && [ "$DISK_CHANGED" = 1 ] && [ -d "$OLD_ROOTFS" ]; then
	_new_fs=$(df -Pk "$DATA_DIR" 2>/dev/null | awk 'NR==2{print $1"|"$6}')
	_old_fs=$(df -Pk "$OLD_DATA_DIR" 2>/dev/null | awk 'NR==2{print $1"|"$6}')
	if [ -n "$_new_fs" ] && [ "$_new_fs" = "$_old_fs" ]; then
		other_mb=$(du -sm "$OLD_ROOTFS" 2>/dev/null | awk '{print $1}')
		[ -n "$other_mb" ] || other_mb=0
	fi
fi
# 新系统先解压到 rootfs.new，再替换旧系统，因此峰值占用 = 目标盘旧 rootfs + 新系统 + 同一文件系统上的旧系统 + 余量
need_mb=$((IMG_INSTALLED_MB + old_mb + other_mb + 120))
if [ "$NEED_INSTALL" = 1 ] && [ "$free_kb" -lt $((need_mb * 1024)) ]; then
	job_fail "磁盘空间不足：至少需要 ${need_mb} MB 可用，当前仅 $((free_kb / 1024)) MB"
fi
[ "$NEED_INSTALL" = 1 ] && job_log "可用空间 $((free_kb / 1024)) MB，预计需要 ${need_mb} MB"

# LXC 镜像：从镜像目录解析最新时间戳并读取 SHA256SUMS
lbx_resolve_lxc() {
	_dir="$1"
	_html=$(curl -fsSL --connect-timeout 15 --max-time 40 "$_dir/" 2>/dev/null) || return 1
	_ts=$(printf '%s\n' "$_html" | grep -oE 'href="20[0-9]{6}_[0-9]{2}(%3A|:)[0-9]{2}/"' | sed 's/^href="//;s/"$//' | sort | tail -1)
	[ -n "$_ts" ] || return 1
	_sum=$(curl -fsSL --connect-timeout 15 --max-time 40 "$_dir/$_ts/SHA256SUMS" 2>/dev/null) || return 1
	_sha=$(printf '%s\n' "$_sum" | awk '$2 == "rootfs.tar.xz" || $2 == "*rootfs.tar.xz" { print $1; exit }')
	case "$_sha" in
		""|*[!0-9a-f]*) return 1 ;;
	esac
	[ ${#_sha} -eq 64 ] || return 1
	RES_URL="$_dir/$_ts/rootfs.tar.xz"
	RES_SHA="$_sha"
	RES_TS="$_ts"
	return 0
}

# 解压 OCI 镜像布局中的 rootfs 层（单个最大 blob；按魔数识别 gzip/xz/zstd）
extract_oci() {
	_arch="$1"
	rm -rf "$ROOTFS.oci"
	mkdir -p "$ROOTFS.oci" "$_arch" || return 1
	if ! xz -dc "$tmp" | tar -xf - -C "$ROOTFS.oci" >>"$LOG" 2>&1; then
		rm -rf "$ROOTFS.oci"
		return 1
	fi
	_layer=""; _lmax=0
	for _f in "$ROOTFS.oci"/blobs/sha256/*; do
		[ -f "$_f" ] || continue
		_ls=$(wc -c < "$_f" 2>/dev/null || echo 0)
		[ "${_ls:-0}" -gt "$_lmax" ] && { _layer="$_f"; _lmax=$_ls; }
	done
	if [ -z "$_layer" ]; then
		rm -rf "$ROOTFS.oci"
		return 1
	fi
	_magic=$(dd if="$_layer" bs=1 count=4 2>/dev/null | hexdump -v -e '1/1 "%02x"' 2>/dev/null)
	case "$_magic" in
		1f8b*) gzip -dc "$_layer" | tar -xf - -C "$_arch" >>"$LOG" 2>&1 ;;
		fd377a585a00*) xz -dc "$_layer" | tar -xf - -C "$_arch" >>"$LOG" 2>&1 ;;
		28b52ffd*) zstd -dc "$_layer" | tar -xf - -C "$_arch" >>"$LOG" 2>&1 ;;
		*) tar -xf "$_layer" -C "$_arch" >>"$LOG" 2>&1 ;;
	esac
	_rc=$?
	rm -rf "$ROOTFS.oci"
	return $_rc
}

# 解压 docker save 归档（openEuler docker_img 外层 xz；Anolis OS 8.10 为未压缩 tar）
extract_docker() {
	_arch="$1"
	rm -rf "$ROOTFS.docker"
	mkdir -p "$ROOTFS.docker" "$_arch" || return 1
	_magic=$(dd if="$tmp" bs=1 count=6 2>/dev/null | hexdump -v -e '1/1 "%02x"' 2>/dev/null)
	case "$_magic" in
		fd377a585a00*) xz -dc "$tmp" | tar -xf - -C "$ROOTFS.docker" >>"$LOG" 2>&1 ;;
		1f8b*) gzip -dc "$tmp" | tar -xf - -C "$ROOTFS.docker" >>"$LOG" 2>&1 ;;
		*) tar -xf "$tmp" -C "$ROOTFS.docker" >>"$LOG" 2>&1 ;;
	esac
	if [ $? -ne 0 ] || [ ! -f "$ROOTFS.docker/manifest.json" ]; then
		rm -rf "$ROOTFS.docker"
		return 1
	fi
	# 只取 .tar 文件名，避免把 "Layers" 键名本身当成一层
	_layers=$(grep -o '"Layers":\[[^]]*\]' "$ROOTFS.docker/manifest.json" 2>/dev/null | grep -o '"[^"]*\.tar"' | tr -d '"')
	if [ -z "$_layers" ]; then
		# 无 manifest 时退回：按顺序解压根目录下所有 .tar
		_layers=""
		for _f in "$ROOTFS.docker"/*.tar; do
			[ -f "$_f" ] || continue
			_layers="$_layers $(basename "$_f")"
		done
	fi
	if [ -z "$_layers" ]; then
		rm -rf "$ROOTFS.docker"
		return 1
	fi
	for _l in $_layers; do
		if [ ! -f "$ROOTFS.docker/$_l" ] || ! tar -xf "$ROOTFS.docker/$_l" -C "$_arch" >>"$LOG" 2>&1; then
			rm -rf "$ROOTFS.docker"
			return 1
		fi
	done
	rm -rf "$ROOTFS.docker"
	return 0
}

# ---------- 下载并解压新 rootfs（此阶段不动现有系统，失败/取消时旧系统保持可用） ----------
if [ "$NEED_INSTALL" = 1 ]; then
	job_set prep 4 "准备下载环境 ..."
	rm -rf "$ROOTFS.new" "$ROOTFS.oci" "$DATA_DIR"/*.part

	tmp="$DATA_DIR/$IMG_FILE.part"
	ok=0
	for base in $IMG_MIRRORS; do
		want_sha="$IMG_SHA"
		if [ "$IMG_LXC" = 1 ]; then
			job_set prep 5 "解析镜像目录 ..."
			if ! lbx_resolve_lxc "$base"; then
				job_log "镜像目录不可用或结构异常：$base"
				continue
			fi
			url="$RES_URL"
			want_sha="$RES_SHA"
			job_log "LXC 镜像：$RES_TS/$IMG_FILE"
		else
			url="$base/$IMG_FILE"
		fi
		rm -f "$tmp"
		job_set download 8 "下载 $IMG_FILE ..."
		job_log "镜像源: $base"
		# 速度过低（<2KB/s 持续 30 秒）自动中断并换下一个镜像源，避免卡死
		curl -fsSL --connect-timeout 20 --speed-limit 2048 --speed-time 30 --retry 2 --retry-delay 2 -o "$tmp" "$url" >>"$LOG" 2>&1 &
		cpid=$!
		lastp=-1
		while kill -0 "$cpid" 2>/dev/null; do
			sz=$( (wc -c < "$tmp") 2>/dev/null || echo 0)
			sz=${sz:-0}
			if [ "$IMG_SIZE" -gt 1024 ]; then
				# 以 KB 为单位计算，避免大镜像（>300MB）在 32 位宿主上乘法溢出
				pct=$((8 + (sz / 1024) * 46 / (IMG_SIZE / 1024)))
				[ "$pct" -gt 54 ] && pct=54
				if [ "$pct" != "$lastp" ]; then
					J_PHASE="download"; J_PERCENT=$pct
					J_MSG="下载 $IMG_FILE  $((sz / 1024)) KB / $((IMG_SIZE / 1024)) KB"
					job_flush
					lastp=$pct
				fi
			fi
			sleep 1
		done
		wait "$cpid"
		rc=$?
		if [ "$rc" = 0 ] && [ -s "$tmp" ]; then
			J_PHASE="verify"; J_PERCENT=56; J_MSG="校验 SHA256 ..."; job_flush
			sum=$(sha256sum "$tmp" | awk '{print $1}')
			if [ -n "$want_sha" ] && [ "$sum" = "$want_sha" ]; then
				ok=1
				break
			fi
			job_log "SHA256 不匹配（$sum），换下一个源"
		else
			job_log "下载失败（rc=$rc）：$url"
		fi
		rm -f "$tmp"
	done
	[ "$ok" = 1 ] || job_fail "镜像下载或校验失败，请检查网络后重试"
	job_log "下载并校验通过：$IMG_FILE"

	job_set extract 62 "解压 $IMG_PRETTY 根文件系统 ..."
	mkdir -p "$ROOTFS.new"
	case "$IMG_FMT" in
		tar.gz) gzip -dc "$tmp" | tar -xf - -C "$ROOTFS.new" >>"$LOG" 2>&1 ;;
		tar.xz) xz -dc "$tmp" | tar -xf - -C "$ROOTFS.new" >>"$LOG" 2>&1 ;;
		tar) tar -xf "$tmp" -C "$ROOTFS.new" >>"$LOG" 2>&1 ;;
		oci) extract_oci "$ROOTFS.new" ;;
		docker) extract_docker "$ROOTFS.new" ;;
		*) false ;;
	esac
	if [ $? -ne 0 ] || [ ! -x "$ROOTFS.new/bin/sh" ]; then
		rm -rf "$ROOTFS.new" "$ROOTFS.oci" "$ROOTFS.docker"
		job_fail "解压 rootfs 失败（镜像可能损坏或内容异常）"
	fi
	printf 'os=%s\nver=%s\nfile=%s\n' "$OS" "$VER" "$IMG_FILE" > "$ROOTFS.new/.linuxbox-image"
	rm -f "$tmp"
	job_log "新 rootfs 已解压就绪：$ROOTFS.new"
fi

# ---------- 停止旧实例 ----------
[ "$NEED_INSTALL" = 1 ] && job_set switch 65 "停止旧系统并切换 rootfs ..." || job_log "停止现有实例 ..."
if [ -x "$STATUS_CLI" ]; then
	"$STATUS_CLI" stop $SUBARG >>"$LOG" 2>&1 || true
fi
# 保证旧挂载点已卸载，避免误删挂载内容（同一挂载点可能被重复挂载，循环卸载至干净）
still_mounted() {
	_m="$1"
	[ "$(df -P "$_m" 2>/dev/null | awk 'NR==2{print $1}')" != "$(df -P "${_m%/*}" 2>/dev/null | awk 'NR==2{print $1}')" ]
}
for _base in "$ROOTFS" "$OLD_ROOTFS"; do
	[ -n "$_base" ] || continue
	for d in dev/pts dev proc sys; do
		mnt="$_base/$d"
		i=0
		while [ "$i" -lt 8 ] && grep -qs " $mnt " /proc/mounts; do
			umount "$mnt" 2>/dev/null || umount -l "$mnt" 2>/dev/null || break
			i=$((i + 1))
		done
		# 目标 rootfs 还不存在时 still_mounted 的 df 会退回到父目录，判断无意义；改为直接看 /proc/mounts
		if grep -qs " $mnt " /proc/mounts; then
			[ "$NEED_INSTALL" = 1 ] && [ -d "$ROOTFS.new" ] && rm -rf "$ROOTFS.new"
			job_fail "无法卸载旧根文件系统挂载点（$mnt），请重启后再试"
		fi
	done
done

# ---------- 原子替换 rootfs ----------
if [ "$NEED_INSTALL" = 1 ]; then
	rm -rf "$ROOTFS"
	if ! mv "$ROOTFS.new" "$ROOTFS"; then
		job_fail "切换根文件系统失败（新系统保留在 $ROOTFS.new，可重启后重试）"
	fi
	SWITCHED=1
	job_log "rootfs 已就位：$ROOTFS"
fi

# ---------- 写入安装位置配置（切换硬盘时原子指向新数据目录） ----------
if [ -n "$TARGET_DISK" ] || [ "$DATA_DIR" != "$(uci -q get "linuxbox.$SUB_CFG.data_dir" 2>/dev/null || true)" ]; then
	uci set "linuxbox.$SUB_CFG.data_dir=$DATA_DIR" 2>/dev/null || true
	if [ "$TARGET_KIND" = "internal" ] || [ -z "$TARGET_KIND" ]; then
		uci set linuxbox.$SUB_CFG.disk_dev="" 2>/dev/null || true
		uci set linuxbox.$SUB_CFG.disk_mnt="" 2>/dev/null || true
		uci set linuxbox.$SUB_CFG.disk_fs="" 2>/dev/null || true
		uci set linuxbox.$SUB_CFG.disk_uuid="" 2>/dev/null || true
		uci set linuxbox.$SUB_CFG.disk_managed=0 2>/dev/null || true
	else
		uci set "linuxbox.$SUB_CFG.disk_dev=$TARGET_DEV" 2>/dev/null || true
		uci set "linuxbox.$SUB_CFG.disk_mnt=$TARGET_MNT" 2>/dev/null || true
		uci set "linuxbox.$SUB_CFG.disk_fs=$TARGET_FS" 2>/dev/null || true
		uci set "linuxbox.$SUB_CFG.disk_uuid=$TARGET_UUID" 2>/dev/null || true
		# 挂载点由 LinuxBox 自建（/mnt/lbx-*）时由我们负责卸载；用户自己的挂载点（如 /mnt/sdb1）保持不动
		case "$TARGET_MNT" in
			/mnt/lbx-*) _managed=1 ;;
			*) _managed=$TARGET_MOUNTED_BY_US ;;
		esac
		uci set "linuxbox.$SUB_CFG.disk_managed=$_managed" 2>/dev/null || true
	fi
	CONFIG_SWITCHED=1
	job_log "数据目录已切换为：$DATA_DIR"
fi

# ---------- 子系统基础配置 ----------
configure_base() {
	_lbx_host=$(uci -q get "linuxbox.$SUB_CFG.hostname" 2>/dev/null)
	case "$_lbx_host" in ''|*[!A-Za-z0-9._-]*|*[.-]|.*) _lbx_host=linuxbox ;; esac
	[ "${#_lbx_host}" -le 63 ] || _lbx_host=linuxbox
	echo "$_lbx_host" > "$ROOTFS/etc/hostname"
	if grep -qs '^127.0.1.1[[:space:]]' "$ROOTFS/etc/hosts"; then
		awk -v h="$_lbx_host" 'BEGIN{FS=OFS=" "} /^127.0.1.1([[:space:]]|$)/{ $0="127.0.1.1 " h } {print}' "$ROOTFS/etc/hosts" > "$ROOTFS/etc/hosts.lbtmp" 2>/dev/null && mv -f "$ROOTFS/etc/hosts.lbtmp" "$ROOTFS/etc/hosts" 2>/dev/null || true
	else
		printf '127.0.1.1 %s\n' "$_lbx_host" >> "$ROOTFS/etc/hosts" 2>/dev/null || true
	fi
	# 阻止维护脚本尝试启动服务（子系统不用 systemd/openrc）
	cat > "$ROOTFS/usr/sbin/policy-rc.d" <<'EOF'
#!/bin/sh
exit 101
EOF
	chmod 755 "$ROOTFS/usr/sbin/policy-rc.d"

	case "$IMG_FAMILY" in
		alpine)
			mkdir -p "$ROOTFS/etc/apk"
			# 软件源路径必须带 v 前缀（v3.22），写成 alpine/3.22 会被镜像站 404，
			# apk 会把 HTTP 404 映射成 ENOENT（"No such file or directory"），排查时极具迷惑性
			cat > "$ROOTFS/etc/apk/repositories" <<EOF
https://mirrors.aliyun.com/alpine/v${IMG_BRANCH}/main
https://mirrors.aliyun.com/alpine/v${IMG_BRANCH}/community
EOF
			;;
		ubuntu)
			for f in "$ROOTFS/etc/apt/sources.list.d/ubuntu.sources" "$ROOTFS/etc/apt/sources.list"; do
				[ -f "$f" ] || continue
				# ubuntu-base 精简根文件系统不含 ca-certificates，先走 HTTP 源（apt 仍有 GPG 校验）安装组件，成功后再升级为 HTTPS
				sed -i -E \
					-e 's#https?://(archive|security)\.ubuntu\.com/ubuntu/#http://mirrors.ustc.edu.cn/ubuntu/#g' \
					-e 's#https?://ports\.ubuntu\.com/ubuntu-ports/#http://mirrors.ustc.edu.cn/ubuntu-ports/#g' \
					"$f"
			done
			;;
		debian)
			for f in "$ROOTFS"/etc/apt/sources.list "$ROOTFS"/etc/apt/sources.list.d/*.list "$ROOTFS"/etc/apt/sources.list.d/*.sources; do
				[ -f "$f" ] || continue
				sed -i \
					-e 's|http://deb.debian.org/|https://mirrors.tuna.tsinghua.edu.cn/|g' \
					-e 's|https://deb.debian.org/|https://mirrors.tuna.tsinghua.edu.cn/|g' \
					-e 's|http://security.debian.org/|https://mirrors.tuna.tsinghua.edu.cn/|g' \
					-e 's|https://security.debian.org/|https://mirrors.tuna.tsinghua.edu.cn/|g' \
					"$f"
			done
			;;
		fedora|rocky)
			# 容器基础镜像不带仓库配置（或指向境外 mirrorlist），改写成国内镜像站
			mkdir -p "$ROOTFS/etc/yum.repos.d"
			rm -f "$ROOTFS"/etc/yum.repos.d/*.repo
			_gpg="gpgcheck=0"
			if [ "$IMG_FAMILY" = "fedora" ]; then
				for k in "/etc/pki/rpm-gpg/RPM-GPG-KEY-fedora-${IMG_VER}-${LBX_TAG}" "/usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-${IMG_VER}-${LBX_TAG}"; do
					if [ -f "$ROOTFS$k" ]; then _gpg="gpgcheck=1
gpgkey=file://$k"; break; fi
				done
				cat > "$ROOTFS/etc/yum.repos.d/linuxbox-fedora.repo" <<EOF
[fedora]
name=Fedora ${IMG_VER} - \$basearch
baseurl=https://mirrors.tuna.tsinghua.edu.cn/fedora/releases/${IMG_VER}/Everything/\$basearch/os/
enabled=1
$_gpg

[fedora-updates]
name=Fedora ${IMG_VER} - Updates
baseurl=https://mirrors.tuna.tsinghua.edu.cn/fedora/updates/${IMG_VER}/Everything/\$basearch/
enabled=1
$_gpg
EOF
			else
				for k in "/etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-${IMG_VER}" "/usr/share/pki/rpm-gpg/RPM-GPG-KEY-Rocky-${IMG_VER}" "/etc/pki/rpm-gpg/RPM-GPG-KEY-rockyofficial" "/etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky" "/usr/share/pki/rpm-gpg/RPM-GPG-KEY-rockyofficial"; do
					if [ -f "$ROOTFS$k" ]; then _gpg="gpgcheck=1
gpgkey=file://$k"; break; fi
				done
				cat > "$ROOTFS/etc/yum.repos.d/linuxbox-rocky.repo" <<EOF
[baseos]
name=Rocky Linux ${IMG_VER} - BaseOS
baseurl=https://mirrors.aliyun.com/rockylinux/${IMG_VER}/BaseOS/\$basearch/os/
enabled=1
$_gpg

[appstream]
name=Rocky Linux ${IMG_VER} - AppStream
baseurl=https://mirrors.aliyun.com/rockylinux/${IMG_VER}/AppStream/\$basearch/os/
enabled=1
$_gpg
EOF
			fi
			;;
		openeuler)
			# 官方镜像仓库指向 repo.openeuler.org 且带 metalink，改写为国内镜像（gpgkey 用镜像内自带 key）
			# 仓库根由 catalog.sh 的 IMG_REPO 指定（24.03/22.03/25.09 为阿里云；26.09 阿里云尚未同步，为清华）
			_oebase="${IMG_REPO:-https://mirrors.aliyun.com/openeuler}"
			mkdir -p "$ROOTFS/etc/yum.repos.d"
			rm -f "$ROOTFS"/etc/yum.repos.d/*.repo
			_gpg="gpgcheck=0"
			if [ -f "$ROOTFS/etc/pki/rpm-gpg/RPM-GPG-KEY-openEuler" ]; then
				_gpg="gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-openEuler"
			fi
			cat > "$ROOTFS/etc/yum.repos.d/linuxbox-openeuler.repo" <<EOF
[os]
name=openEuler ${IMG_VER} - OS
baseurl=${_oebase}/${IMG_BRANCH}/OS/\$basearch/
enabled=1
$_gpg

[everything]
name=openEuler ${IMG_VER} - Everything
baseurl=${_oebase}/${IMG_BRANCH}/everything/\$basearch/
enabled=1
$_gpg
EOF
			;;
		anolis)
			# 官方镜像仓库指向 mirrors.openanolis.cn；阿里云镜像同结构
			# 8.x（RHEL 8 兼容）为 BaseOS/AppStream；23.x 为 os/<arch>/os、updates/<arch>/os
			mkdir -p "$ROOTFS/etc/yum.repos.d"
			rm -f "$ROOTFS"/etc/yum.repos.d/*.repo
			_gpg="gpgcheck=0"
			for k in "/etc/pki/rpm-gpg/RPM-GPG-KEY-ANOLIS" "/etc/pki/rpm-gpg/RPM-GPG-KEY-ANOLIS-8"; do
				if [ -f "$ROOTFS$k" ]; then _gpg="gpgcheck=1
gpgkey=file://$k"; break; fi
			done
			if [ "$IMG_VER" = "8.10" ]; then
				cat > "$ROOTFS/etc/yum.repos.d/linuxbox-anolis.repo" <<EOF
[baseos]
name=Anolis OS ${IMG_VER} - BaseOS
baseurl=https://mirrors.aliyun.com/anolis/${IMG_VER}/BaseOS/\$basearch/os/
enabled=1
$_gpg

[appstream]
name=Anolis OS ${IMG_VER} - AppStream
baseurl=https://mirrors.aliyun.com/anolis/${IMG_VER}/AppStream/\$basearch/os/
enabled=1
$_gpg
EOF
			else
				cat > "$ROOTFS/etc/yum.repos.d/linuxbox-anolis.repo" <<EOF
[os]
name=Anolis OS ${IMG_VER} - OS
baseurl=https://mirrors.aliyun.com/anolis/${IMG_VER}/os/\$basearch/os/
enabled=1
$_gpg

[updates]
name=Anolis OS ${IMG_VER} - Updates
baseurl=https://mirrors.aliyun.com/anolis/${IMG_VER}/updates/\$basearch/os/
enabled=1
$_gpg
EOF
			fi
			;;
		opensuse)
			# LXC 镜像自带 openSUSE 的 libzypp 服务（service=openSUSE），刷新时会从 cdn.opensuse.org
			# 重新拉取仓库配置并覆盖手工修改，必须删除；改为指向国内镜像的固定仓库
			rm -rf "$ROOTFS/etc/zypp/services.d"
			mkdir -p "$ROOTFS/etc/zypp/repos.d"
			rm -f "$ROOTFS"/etc/zypp/repos.d/*.repo
			if [ "$IMG_VER" = "tumbleweed" ]; then
				# Tumbleweed 的 repo/oss 元数据在仓库根目录（不带 $basearch）
				cat > "$ROOTFS/etc/zypp/repos.d/linuxbox-opensuse.repo" <<EOF
[repo-oss]
name=openSUSE Tumbleweed - OSS
enabled=1
autorefresh=1
baseurl=https://mirrors.tuna.tsinghua.edu.cn/opensuse/tumbleweed/repo/oss/
gpgcheck=0
EOF
			else
				# Leap 16.x 只有 repo/oss（维护更新合并发布在该仓库中）
				cat > "$ROOTFS/etc/zypp/repos.d/linuxbox-opensuse.repo" <<EOF
[repo-oss]
name=openSUSE Leap ${IMG_VER} - OSS
enabled=1
autorefresh=1
baseurl=https://mirrors.tuna.tsinghua.edu.cn/opensuse/distribution/leap/${IMG_VER}/repo/oss/\$basearch
gpgcheck=0
EOF
			fi
			;;
		arch)
			# Arch 使用 pacman，镜像列表默认指向境外源，改为清华 / 阿里云
			# arm64 镜像实际为 Arch Linux ARM（ID=archarm），仓库结构与官方 x86_64 不同
			mkdir -p "$ROOTFS/etc/pacman.d"
			if [ "$LBX_ARCH" = "arm64" ]; then
				cat > "$ROOTFS/etc/pacman.d/mirrorlist" <<'EOF'
Server = https://mirrors.tuna.tsinghua.edu.cn/archlinuxarm/$arch/$repo
Server = https://mirrors.aliyun.com/archlinuxarm/$arch/$repo
EOF
			else
				cat > "$ROOTFS/etc/pacman.d/mirrorlist" <<'EOF'
Server = https://mirrors.tuna.tsinghua.edu.cn/archlinux/$repo/os/$arch
Server = https://mirrors.aliyun.com/archlinux/$repo/os/$arch
EOF
			fi
			# pacman 7 默认启用 Landlock 沙箱并切换 alpm 用户下载，OpenWrt 内核通常未开启
			# Landlock，且 chroot 内切换沙箱用户会失败，需关闭沙箱（否则 pacman -Sy 报错退出）
			if [ -f "$ROOTFS/etc/pacman.conf" ]; then
				sed -i \
					-e 's/^#DisableSandboxFilesystem/DisableSandboxFilesystem/' \
					-e 's/^#DisableSandboxSyscalls/DisableSandboxSyscalls/' \
					-e 's/^CheckSpace/#CheckSpace/' \
					"$ROOTFS/etc/pacman.conf"
			fi
			;;
		void)
			# xbps 默认指向境外 repo-default.voidlinux.org；/etc/xbps.d 里同名文件覆盖 /usr/share/xbps.d
			# x86_64 仓库在 current 根目录，aarch64 在 current/aarch64 子目录
			mkdir -p "$ROOTFS/etc/xbps.d"
			case "$LBX_TAG" in
				x86_64) _void_repo="https://mirrors.tuna.tsinghua.edu.cn/voidlinux/current" ;;
				*) _void_repo="https://mirrors.tuna.tsinghua.edu.cn/voidlinux/current/$LBX_TAG" ;;
			esac
			echo "repository=$_void_repo" > "$ROOTFS/etc/xbps.d/00-repository-main.conf"
			;;
		gentoo)
			# stage3 自带 portage 的 repos.conf（sync-uri 默认 rsync://rsync.gentoo.org）；改清华镜像，
			# 安装时用 portage 快照（portage-latest.tar.xz）直接解压到 /var/db/repos/gentoo，免去 rsync/emerge --sync
			mkdir -p "$ROOTFS/etc/portage/repos.conf"
			_repo_dir=$(sed -n 's/^location[[:space:]]*=[[:space:]]*//p' "$ROOTFS/etc/portage/repos.conf/gentoo.conf" 2>/dev/null | head -1)
			[ -n "$_repo_dir" ] || _repo_dir="/var/db/repos/gentoo"
			cat > "$ROOTFS/etc/portage/repos.conf/gentoo.conf" <<EOF
[DEFAULT]
main-repo = gentoo

[gentoo]
location = $_repo_dir
sync-type = rsync
sync-uri = rsync://mirrors.tuna.tsinghua.edu.cn/gentoo-portage
auto-sync = no
EOF
			mkdir -p "$ROOTFS/etc/portage/make.conf.d" 2>/dev/null || true
			if ! grep -qs '^GENTOO_MIRRORS=' "$ROOTFS/etc/portage/make.conf" 2>/dev/null; then
				printf '\nGENTOO_MIRRORS="https://mirrors.tuna.tsinghua.edu.cn/gentoo"\nMAKEOPTS="-j%d"\n' "$(nproc 2>/dev/null || echo 4)" >> "$ROOTFS/etc/portage/make.conf"
			fi
			;;
	esac
}
configure_base

# 记住当前系统（配置目录）
uci set "linuxbox.$SUB_CFG.os=$OS" 2>/dev/null || true
uci set "linuxbox.$SUB_CFG.ver=$VER" 2>/dev/null || true
uci set "linuxbox.$SUB_CFG.family=$IMG_FAMILY" 2>/dev/null || true
uci commit linuxbox 2>/dev/null || true

# ---------- 启动虚拟网络（DHCP 独立 IP） ----------
job_set net 68 "创建独立 IP 网络（DHCP）..."
if ! "$STATUS_CLI" start $SUBARG >>"$LOG" 2>&1; then
	job_fail "虚拟网络启动失败：未能通过 DHCP 获取独立 IP，请检查 OpenWrt 网络后重试"
fi
job_log "独立网络已就绪，IP: $("$STATUS_CLI" ip $SUBARG 2>/dev/null)"

# ---------- 安装 SSH 与基础工具 ----------
# 刚获取 DHCP 租约时 DNS 可能尚未就绪，包管理命令失败时重试最多 3 次
run_pm() {
	pm_desc="$1"; pm_cmd="$2"; pm_i=1
	while [ "$pm_i" -le 3 ]; do
		"$STATUS_CLI" exec $SUBARG "$pm_cmd" >>"$LOG" 2>&1 && return 0
		if [ "$pm_i" -lt 3 ]; then
			job_log "$pm_desc失败，3 秒后重试（第 $((pm_i + 1)) 次）..."
			sleep 3
		fi
		pm_i=$((pm_i + 1))
	done
	return 1
}
if [ "$IMG_FAMILY" = "alpine" ]; then
	job_set packages 72 "apk update ..."
	run_pm "apk update " "apk update" || job_fail "apk update 失败，请检查网络与镜像源"
	job_set packages 80 "安装 openssh-server / iproute2 / curl ..."
	run_pm "apk 安装" "apk add --no-cache openssh-server iproute2 curl ca-certificates" \
		|| job_fail "apk 安装 openssh-server 等组件失败"
elif [ "$IMG_FAMILY" = "ubuntu" ] || [ "$IMG_FAMILY" = "debian" ]; then
	# ubuntu-base / debian 精简 rootfs 不含 ca-certificates，直接走 HTTPS 会证书校验失败，
	# 而清华源对 HTTP 的 apt 请求又可能触发 WAF 403；所以先用 HTTP 镜像轮换安装（apt 仍有 GPG 校验），
	# 组件装好（含 ca-certificates）后再把软件源升级为 HTTPS
	if [ "$IMG_FAMILY" = "ubuntu" ]; then
		APT_MIRRORS="http://mirrors.ustc.edu.cn http://mirrors.aliyun.com http://mirrors.nju.edu.cn http://mirrors.tuna.tsinghua.edu.cn"
	else
		APT_MIRRORS="http://mirrors.ustc.edu.cn http://mirrors.aliyun.com https://mirrors.tuna.tsinghua.edu.cn https://mirrors.bfsu.edu.cn"
	fi
	apt_set_mirror() {
		_m="$1"
		for _f in "$ROOTFS"/etc/apt/sources.list "$ROOTFS"/etc/apt/sources.list.d/*.list "$ROOTFS"/etc/apt/sources.list.d/*.sources; do
			[ -f "$_f" ] || continue
			sed -i -E "s#https?://[^/[:space:]]+/(ubuntu-ports|ubuntu|debian-security|debian)#${_m}/\1#g" "$_f"
		done
	}
	# apt-get update 在 DNS 解析失败时退出码仍为 0（仅打印警告），
	# 因此每次都先 update 再 install，以 install 成功作为该源可用判据
	apt_ok=0; apt_n=0
	apt_all="$APT_MIRRORS"
	for _m in $apt_all; do
		apt_n=$((apt_n + 1))
		apt_set_mirror "$_m"
		job_set packages 72 "apt-get update（第 $apt_n 个源 $_m）..."
		"$STATUS_CLI" exec $SUBARG "DEBIAN_FRONTEND=noninteractive apt-get update" >>"$LOG" 2>&1
		job_set packages 80 "安装 openssh-server / iproute2 / curl（第 $apt_n 个源，约 1 分钟）..."
		if "$STATUS_CLI" exec $SUBARG "DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends openssh-client openssh-server iproute2 curl ca-certificates iputils-ping" >>"$LOG" 2>&1; then
			apt_ok=1
			job_log "组件安装成功（软件源：$_m）"
			break
		fi
		job_log "软件源 $_m 不可用，切换下一个镜像源重试..."
		sleep 2
	done
	[ "$apt_ok" = 1 ] || job_fail "apt 安装 openssh-server 等组件失败（请检查网络与镜像源）"
	if [ "$apt_ok" = 1 ] && [ -f "$ROOTFS/etc/ssl/certs/ca-certificates.crt" ]; then
		case "$_m" in
		http://*)
			_https="https://${_m#http://}"
			apt_set_mirror "$_https"
			if "$STATUS_CLI" exec $SUBARG "DEBIAN_FRONTEND=noninteractive apt-get update" >>"$LOG" 2>&1; then
				job_log "软件源已切换为 HTTPS：$_https"
			else
				apt_set_mirror "$_m"
				job_log "HTTPS 源不可用，保留 HTTP 源：$_m"
			fi
			;;
		esac
	fi
fi
if [ "$IMG_FAMILY" = "fedora" ] || [ "$IMG_FAMILY" = "rocky" ] || [ "$IMG_FAMILY" = "openeuler" ] || [ "$IMG_FAMILY" = "anolis" ]; then
	RPM_PM="dnf"
	if [ ! -x "$ROOTFS/usr/bin/dnf" ]; then
		if [ -x "$ROOTFS/usr/bin/dnf5" ]; then RPM_PM="dnf5"; else RPM_PM="microdnf"; fi
	fi
	job_set packages 72 "$RPM_PM 刷新软件源元数据 ..."
	run_pm "$RPM_PM makecache " "$RPM_PM -y makecache" \
		|| job_fail "$RPM_PM 刷新软件源失败，请检查网络与镜像源"
	job_set packages 80 "安装 openssh-server / iproute / curl（约 1–2 分钟）..."
	# 基础镜像可能自带 curl-minimal（提供 /usr/bin/curl 且与 curl 包冲突），此时不再显式安装 curl
	_rpm_pkgs="openssh-server iproute ca-certificates iputils procps-ng hostname"
	[ -x "$ROOTFS/usr/bin/curl" ] || _rpm_pkgs="$_rpm_pkgs curl"
	run_pm "$RPM_PM 安装" "$RPM_PM install -y $_rpm_pkgs" \
		|| job_fail "$RPM_PM 安装 openssh-server 等组件失败"
fi
if [ "$IMG_FAMILY" = "opensuse" ]; then
	job_set packages 72 "zypper 刷新软件源元数据 ..."
	run_pm "zypper refresh " "zypper --non-interactive --no-gpg-checks refresh" \
		|| job_fail "zypper 刷新软件源失败，请检查网络与镜像源"
	job_set packages 80 "安装 openssh-server / iproute2（约 1 分钟）..."
	run_pm "zypper 安装" "zypper --non-interactive --no-gpg-checks install openssh-server iproute2" \
		|| job_fail "zypper 安装 openssh-server 等组件失败"
fi
if [ "$IMG_FAMILY" = "arch" ]; then
	# LXC 镜像未初始化 pacman 密钥环，先初始化并导入官方签名密钥，否则无法校验软件包
	job_set packages 72 "初始化 pacman 密钥环 ..."
	_keyrings="archlinux"
	[ "$LBX_ARCH" = "arm64" ] && _keyrings="archlinux archlinuxarm"
	run_pm "pacman-key 初始化" "pacman-key --init && pacman-key --populate $_keyrings" \
		|| job_fail "pacman 密钥环初始化失败"
	job_set packages 76 "pacman 同步软件源 ..."
	run_pm "pacman 同步软件源" "pacman -Sy --noconfirm" \
		|| job_fail "pacman 同步软件源失败，请检查网络与镜像源"
	job_set packages 80 "安装 openssh / iproute2（约 1 分钟）..."
	run_pm "pacman 安装" "pacman -S --noconfirm --needed openssh iproute2" \
		|| job_fail "pacman 安装 openssh 等组件失败"
fi
if [ "$IMG_FAMILY" = "void" ]; then
	# Void rootfs 自带 openssh / iproute2 / xbps（版本很老），xbps 会要求先自我更新
	# （"The 'xbps' package must be updated, please run xbps-install -u xbps"），再装其它包
	job_set packages 72 "xbps 自我更新 ..."
	run_pm "xbps 更新" "xbps-install -Sy xbps" || true
	if [ -x "$ROOTFS/usr/bin/xbps-install" ]; then
		run_pm "xbps update" "xbps-install -y xbps" || true
	fi
	job_set packages 80 "安装 openssh / iproute2 / curl ..."
	if [ -x "$ROOTFS/usr/bin/sshd" ] || [ -x "$ROOTFS/usr/sbin/sshd" ]; then
		run_pm "xbps 安装" "xbps-install -Sy curl ca-certificates iproute2" || true
	else
		run_pm "xbps 安装" "xbps-install -Sy openssh curl ca-certificates iproute2" \
			|| job_fail "xbps 安装 openssh 等组件失败"
	fi
fi
if [ "$IMG_FAMILY" = "gentoo" ]; then
	# stage3 是极简 portage 环境：先解压 portage 快照到 /var/db/repos/gentoo（免 emerge --sync），
	# 再 emerge net-misc/openssh。清华镜像快照：snapshots/portage-latest.tar.xz
	job_set packages 72 "下载 portage 快照（约 50 MB）..."
	_px="$ROOTFS/var/db/repos/gentoo"
	mkdir -p "$_px" 2>/dev/null || true
	_pshot="/tmp/portage-latest.tar.xz"
	if curl -fsSL --connect-timeout 20 --max-time 600 -o "$_pshot" "https://mirrors.tuna.tsinghua.edu.cn/gentoo/snapshots/portage-latest.tar.xz" >>"$LOG" 2>&1; then
		tar -xJf "$_pshot" -C "$_px" --strip-components=1 >>"$LOG" 2>&1 || true
		rm -f "$_pshot"
	fi
	if [ ! -d "$_px/net-misc/openssh" ]; then
		job_log "portage 快照解压失败，改用 emerge --sync"
		run_pm "emerge --sync" "emerge --sync --quiet" || job_fail "portage 同步失败"
	fi
	job_set packages 78 "emerge net-misc/openssh（源码编译，约 2–5 分钟）..."
	run_pm "emerge openssh" "emerge --ask=n --quiet net-misc/openssh" \
		|| job_fail "emerge net-misc/openssh 失败"
fi
[ -x "$ROOTFS/usr/sbin/sshd" ] || job_fail "openssh-server 未安装成功（请查看日志）"

# ---------- SSH 配置 ----------
job_set config 90 "配置 SSH 服务 ..."
mkdir -p "$ROOTFS/etc/ssh/sshd_config.d" "$ROOTFS/run/sshd" "$ROOTFS/var/empty/sshd"
chmod 755 "$ROOTFS/run/sshd"
chmod 711 "$ROOTFS/var/empty/sshd"
cat > "$ROOTFS/etc/ssh/sshd_config.d/10-linuxbox.conf" <<'EOF'
PermitRootLogin yes
PasswordAuthentication yes
PubkeyAuthentication yes
UseDNS no
EOF
if [ -f "$ROOTFS/etc/ssh/sshd_config" ]; then
	if ! grep -qs '^[[:space:]]*Include[[:space:]]\+/etc/ssh/sshd_config.d' "$ROOTFS/etc/ssh/sshd_config"; then
		{ printf 'Include /etc/ssh/sshd_config.d/*.conf\n'; cat "$ROOTFS/etc/ssh/sshd_config"; } > "$ROOTFS/etc/ssh/sshd_config.tmp"
		mv -f "$ROOTFS/etc/ssh/sshd_config.tmp" "$ROOTFS/etc/ssh/sshd_config"
	fi
else
	printf 'Include /etc/ssh/sshd_config.d/*.conf\n' > "$ROOTFS/etc/ssh/sshd_config"
fi
"$STATUS_CLI" exec $SUBARG "ssh-keygen -A" >>"$LOG" 2>&1 || true

# ---------- root 密码 ----------
set_guest_password() {
	[ -f "$ROOTFS/etc/shadow" ] || return 1
	_cp=""
	[ -x "$ROOTFS/usr/sbin/chpasswd" ] && _cp=/usr/sbin/chpasswd
	[ -z "$_cp" ] && [ -x "$ROOTFS/usr/bin/chpasswd" ] && _cp=/usr/bin/chpasswd
	[ -n "$_cp" ] || return 1
	printf 'root:%s\n' "$1" | chroot "$ROOTFS" "$_cp" >/dev/null 2>&1 || return 1
	grep -qs '^root:[^!*]' "$ROOTFS/etc/shadow" || return 1
	return 0
}

sync_root_password() {
	hash=$(awk -F: '$1=="root"{print $2}' /etc/shadow 2>/dev/null)
	[ -n "$hash" ] || return 0
	case "$hash" in
		'$1$'*|'$5$'*|'$6$'*|'$y$'*|'$2a$'*|'$2b$'*|'$2y$'*) ;;
		*) return 0 ;;
	esac
	[ -f "$ROOTFS/etc/shadow" ] || return 0
	if awk -v h="$hash" 'BEGIN{FS=OFS=":"} $1=="root" && NF>=2 { $2=h } { print }' \
		"$ROOTFS/etc/shadow" > "$ROOTFS/etc/shadow.lbtmp" 2>/dev/null; then
		chmod 640 "$ROOTFS/etc/shadow.lbtmp"
		chown 0:0 "$ROOTFS/etc/shadow.lbtmp" 2>/dev/null || true
		mv -f "$ROOTFS/etc/shadow.lbtmp" "$ROOTFS/etc/shadow"
		return 0
	fi
	rm -f "$ROOTFS/etc/shadow.lbtmp"
	return 1
}

job_set password 94 "设置 root 密码 ..."
if [ -n "$PW" ]; then
	if set_guest_password "$PW"; then
		CUSTOM_PW=1
		uci set "linuxbox.$SUB_CFG.custom_password=1" 2>/dev/null || true
		job_log "已设置自定义 root 密码"
	else
		job_fail "设置 root 密码失败（密码可能包含不支持的字符）"
	fi
elif [ "$NEED_INSTALL" = 1 ]; then
	if sync_root_password; then
		CUSTOM_PW=0
		uci set "linuxbox.$SUB_CFG.custom_password=0" 2>/dev/null || true
		job_log "root 密码已同步为 OpenWrt root 密码"
	fi
fi
uci commit linuxbox 2>/dev/null || true

# ---------- 重启并启用开机自启 ----------
job_set config 97 "启动子系统与 SSH 服务 ..."
if ! "$STATUS_CLI" restart $SUBARG >>"$LOG" 2>&1; then
	job_fail "子系统启动失败（请查看日志）"
fi
sleep 1
if [ ! -f "$ROOTFS/run/sshd.pid" ] || ! kill -0 "$(cat "$ROOTFS/run/sshd.pid" 2>/dev/null)" 2>/dev/null; then
	job_log "警告：sshd 未在预期时间内启动，可在页面点击重启或查看日志"
fi
if [ -x /etc/init.d/linuxbox ]; then
	/etc/init.d/linuxbox enable >/dev/null 2>&1 || true
fi

# ---------- 切换硬盘成功：清理原位置的旧系统 ----------
if [ "$DISK_CHANGED" = 1 ] && [ -n "$OLD_DATA_DIR" ] && [ "$OLD_DATA_DIR" != "$DATA_DIR" ]; then
	_clean_old=1
	[ "$OLD_DATA_DIR" = "/" ] && _clean_old=0
	# 防止误删新目录的上级/下级（正常不会出现，仅作保护）
	case "$DATA_DIR" in "$OLD_DATA_DIR"/*) _clean_old=0 ;; esac
	case "$OLD_DATA_DIR" in "$DATA_DIR"/*) _clean_old=0 ;; esac
	if [ "$_clean_old" = 1 ]; then
		rm -rf "$OLD_DATA_DIR" >>"$LOG" 2>&1 || true
		job_log "已清理原位置的旧系统：$OLD_DATA_DIR"
		if [ "$OLD_DISK_MANAGED" = "1" ] && [ -n "$OLD_DISK_MNT" ] && [ "$OLD_DISK_MNT" != "/" ]; then
			umount "$OLD_DISK_MNT" 2>/dev/null || true
			rmdir "$OLD_DISK_MNT" 2>/dev/null || true
		fi
	fi
fi

# ---------- 完成 ----------
IP=$("$STATUS_CLI" ip $SUBARG 2>/dev/null)
J_RUNNING=0; J_DONE=1; J_OK=1; J_PHASE="done"; J_PERCENT=100
J_MSG="安装完成，IP: ${IP:-未知}"
job_flush
job_log "[100%] 安装完成：$IMG_PRETTY，IP: ${IP:-未知}"
[ -x "$ROOTFS/usr/sbin/sshd" ] && job_log "SSH：ssh root@${IP:-<IP>}"
log "install ok os=$OS ver=$VER ip=$IP custom_pw=$CUSTOM_PW"
echo
say "安装完成"
say "  系统    : $IMG_PRETTY"
[ -n "$IP" ] && say "  独立 IP : $IP"
[ -n "$IP" ] && say "  SSH 登录: ssh root@$IP"
say "  日志    : $LOG"
exit 0
