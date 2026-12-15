#!/bin/sh
# LinuxBox 安装/配置脚本：可重复执行（升级、重装都走这里）
# - 自动安装依赖：ip-full / kmod-veth / curl
# - 下载并校验 Ubuntu Base rootfs（按架构选择 amd64/arm64）
# - 自动创建 netns + veth 接入 br-lan，DHCP 获取独立 IP
# - 在子系统内通过 apt 安装 openssh-server，并同步 OpenWrt root 密码

VERSION=0.1.0
PKG_DIR=/usr/libexec/linuxbox
DATA_DIR="${LINUXBOX_DATA_DIR:-$(uci -q get linuxbox.main.data_dir 2>/dev/null)}"
[ -n "$DATA_DIR" ] || DATA_DIR=/opt/linuxbox
ROOTFS="$DATA_DIR/rootfs"
STATE=/tmp/run/linuxbox
LOG=/tmp/linuxbox-install.log

UBUNTU_VER=24.04.5
SHA_AMD64=e77b6f10c2590cef872b33ee9f635a0e3fd1f57fb074c0e52b5c7f56147a0c86
SHA_ARM64=a91d5a93010193712d346d761372b7c9db6dfcf093893161c64ca107f05914f2
MIRROR_CN=https://mirrors.tuna.tsinghua.edu.cn/ubuntu-cdimage/ubuntu-base/releases/24.04/release
MIRROR_OFFICIAL=https://cdimage.ubuntu.com/ubuntu-base/releases/24.04/release

say() { echo "[linuxbox] $*"; }
warn() { echo "[linuxbox] 警告: $*" >&2; }
fail() { echo "[linuxbox] 错误: $*" >&2; exit 1; }
log() { logger -t linuxbox-install "$*" 2>/dev/null || true; }

[ "$(id -u)" = "0" ] || fail "请以 root 运行"

case "$(uname -m)" in
	x86_64|amd64) ARCH=amd64; ROOTFS_SHA=$SHA_AMD64 ;;
	aarch64|arm64) ARCH=arm64; ROOTFS_SHA=$SHA_ARM64 ;;
	*) fail "暂不支持当前架构 $(uname -m)（仅支持 x86_64 / aarch64）" ;;
esac
ROOTFS_FILE="ubuntu-base-$UBUNTU_VER-base-$ARCH.tar.gz"

say "LinuxBox v$VERSION 安装程序"
say "架构: $(uname -m) ($ARCH)  包管理: $( [ -s /etc/apk/arch ] && echo apk || echo opkg )"
say "数据目录: $DATA_DIR"

is_apk() { [ -s /etc/apk/arch ]; }

pkg_install() {
	if is_apk; then
		apk add "$@" >/dev/null 2>&1 || { apk update >/dev/null 2>&1 && apk add "$@" >/dev/null 2>&1; }
	else
		opkg install "$@" >/dev/null 2>&1 || { opkg update >/dev/null 2>&1 && opkg install "$@" >/dev/null 2>&1; }
	fi
}

# ---------- 1. 基础配置 ----------
if [ ! -f /etc/config/linuxbox ] && [ -f "$PKG_DIR/config.default" ]; then
	cp "$PKG_DIR/config.default" /etc/config/linuxbox
	chmod 644 /etc/config/linuxbox
	say "写入默认配置 /etc/config/linuxbox"
fi

# ---------- 2. 依赖 ----------
if ! ip -V 2>&1 | grep -q iproute2; then
	say "安装 ip-full ..."
	pkg_install ip-full || fail "ip-full 安装失败（请检查 opkg/apk 源）"
fi
ip -V 2>&1 | grep -q iproute2 || fail "ip-full 安装后仍不可用"

ip link del lbchk0 2>/dev/null || true
if ip link add lbchk0 type veth peer name lbchk1 2>/dev/null; then
	ip link del lbchk0 2>/dev/null || true
else
	say "安装 kmod-veth ..."
	pkg_install kmod-veth || true
	modprobe veth 2>/dev/null || true
	if ip link add lbchk0 type veth peer name lbchk1 2>/dev/null; then
		ip link del lbchk0 2>/dev/null || true
	else
		fail "内核不支持 veth（缺少 kmod-veth），无法创建虚拟网卡"
	fi
fi

if ! command -v curl >/dev/null 2>&1; then
	say "安装 curl ..."
	pkg_install curl || true
	is_apk || pkg_install ca-bundle || true
fi
command -v curl >/dev/null 2>&1 || fail "curl 不可用，无法下载根文件系统"

if ! command -v udhcpc >/dev/null 2>&1; then
	fail "缺少 udhcpc（busybox 默认应自带）"
fi

# ---------- 3. 停止旧实例（重装/升级时保留 rootfs） ----------
if [ -x /usr/sbin/linuxbox ]; then
	/usr/sbin/linuxbox stop >/dev/null 2>&1 || true
fi

# ---------- 4. 下载并解压 Ubuntu Base rootfs ----------
if [ ! -x "$ROOTFS/bin/sh" ] || [ ! -f "$ROOTFS/.linuxbox-image" ]; then
	mkdir -p "$DATA_DIR" || fail "无法创建 $DATA_DIR"
	tmp="$DATA_DIR/$ROOTFS_FILE.part"
	ok=0
	for base in "$MIRROR_CN" "$MIRROR_OFFICIAL"; do
		[ -n "${LINUXBOX_ROOTFS_URL:-}" ] && base="$LINUXBOX_ROOTFS_URL"
		say "下载 $ROOTFS_FILE ..."
		if curl -fL --connect-timeout 20 --retry 2 -o "$tmp" "$base/$ROOTFS_FILE"; then
			sum=$(sha256sum "$tmp" | awk '{print $1}')
			if [ "$sum" = "${LINUXBOX_ROOTFS_SHA256:-$ROOTFS_SHA}" ]; then
				ok=1
				break
			fi
			warn "SHA256 校验失败（$sum），换下一个源"
			rm -f "$tmp"
		else
			warn "从 $base 下载失败"
		fi
	done
	[ "$ok" = 1 ] || fail "rootfs 下载失败，请检查网络后重试"
	rm -rf "$ROOTFS.new"
	mkdir -p "$ROOTFS.new"
	if ! tar -xzf "$tmp" -C "$ROOTFS.new" 2>/dev/null; then
		gzip -dc "$tmp" | tar -xf - -C "$ROOTFS.new" || fail "解压 rootfs 失败"
	fi
	[ -x "$ROOTFS.new/bin/sh" ] || fail "rootfs 内容异常（缺少 /bin/sh）"
	rm -rf "$ROOTFS"
	mv "$ROOTFS.new" "$ROOTFS"
	echo "$ROOTFS_FILE" > "$ROOTFS/.linuxbox-image"
	rm -f "$tmp"
	say "rootfs 已解压到 $ROOTFS"
else
	say "检测到已有 rootfs，保留并继续配置"
fi

# ---------- 5. rootfs 基础配置 ----------
# apt 源切换国内镜像（Ubuntu Base 默认 archive/security/ports）
for f in "$ROOTFS/etc/apt/sources.list.d/ubuntu.sources" "$ROOTFS/etc/apt/sources.list"; do
	[ -f "$f" ] || continue
	sed -i \
		-e 's|http://archive.ubuntu.com/ubuntu/|http://mirrors.tuna.tsinghua.edu.cn/ubuntu/|g' \
		-e 's|http://security.ubuntu.com/ubuntu/|http://mirrors.tuna.tsinghua.edu.cn/ubuntu/|g' \
		-e 's|http://ports.ubuntu.com/ubuntu-ports/|http://mirrors.tuna.tsinghua.edu.cn/ubuntu-ports/|g' \
		"$f"
done

echo linuxbox > "$ROOTFS/etc/hostname"
grep -qs '^127.0.1.1[[:space:]]' "$ROOTFS/etc/hosts" || echo '127.0.1.1 linuxbox' >> "$ROOTFS/etc/hosts"

# 阻止 apt 维护脚本尝试启动服务（子系统不用 systemd）
cat > "$ROOTFS/usr/sbin/policy-rc.d" <<'EOF'
#!/bin/sh
exit 101
EOF
chmod 755 "$ROOTFS/usr/sbin/policy-rc.d"

# ---------- 6. 启动虚拟网络（DHCP 独立 IP） ----------
NET_OK=0
say "创建虚拟网络并获取独立 IP ..."
if /usr/sbin/linuxbox start; then
	NET_OK=1
else
	warn "虚拟网络启动失败，跳过 apt 安装；请检查后运行 linuxbox start"
fi

# ---------- 7. 安装 openssh-server 并配置 ----------
if [ "$NET_OK" = 1 ]; then
	say "在 Ubuntu 子系统内安装 openssh-server（首次约 1 分钟）..."
	{
		echo "=== apt-get update ==="
		/usr/sbin/linuxbox exec "DEBIAN_FRONTEND=noninteractive apt-get update"
		echo "=== apt-get install base packages + openssh-server ==="
		/usr/sbin/linuxbox exec "DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends openssh-client openssh-server iproute2 curl ca-certificates iputils-ping"
	} >"$LOG" 2>&1
	if [ -x "$ROOTFS/usr/sbin/sshd" ]; then
		mkdir -p "$ROOTFS/etc/ssh/sshd_config.d" "$ROOTFS/run/sshd"
		chmod 755 "$ROOTFS/run/sshd"
		cat > "$ROOTFS/etc/ssh/sshd_config.d/10-linuxbox.conf" <<'EOF'
PermitRootLogin yes
PasswordAuthentication yes
PubkeyAuthentication yes
UseDNS no
EOF
		if ! grep -qs '^[[:space:]]*Include[[:space:]]*/etc/ssh/sshd_config.d' "$ROOTFS/etc/ssh/sshd_config"; then
			printf 'Include /etc/ssh/sshd_config.d/*.conf\n' > "$ROOTFS/etc/ssh/sshd_config.tmp"
			cat "$ROOTFS/etc/ssh/sshd_config" >> "$ROOTFS/etc/ssh/sshd_config.tmp" 2>/dev/null || true
			mv -f "$ROOTFS/etc/ssh/sshd_config.tmp" "$ROOTFS/etc/ssh/sshd_config"
		fi
		say "openssh-server 安装完成"
	else
		warn "openssh-server 安装失败，详情见 $LOG（不影响 linuxbox shell 使用）"
	fi
fi

# 把 OpenWrt 的 root 密码哈希同步到 Ubuntu，方便直接 ssh 登录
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
		say "已同步 root 密码（与 OpenWrt root 相同）"
	else
		rm -f "$ROOTFS/etc/shadow.lbtmp"
	fi
}
sync_root_password

# ---------- 8. 重启子系统并启用开机自启 ----------
if [ "$NET_OK" = 1 ]; then
	/usr/sbin/linuxbox restart >/dev/null 2>&1 || warn "重启 LinuxBox 失败"
fi

if [ -x /etc/init.d/linuxbox ]; then
	/etc/init.d/linuxbox enable >/dev/null 2>&1 || true
fi

IP=$(/usr/sbin/linuxbox ip 2>/dev/null)
echo
say "安装完成"
if [ -n "$IP" ]; then
	say "  子系统 IP : $IP"
	[ -x "$ROOTFS/usr/sbin/sshd" ] && say "  SSH 登录  : ssh root@$IP  （密码与 OpenWrt root 相同）"
else
	say "  子系统当前未获取到 IP，可运行 linuxbox start 重试"
fi
say "  进入终端  : linuxbox shell"
say "  查看状态  : linuxbox status"
say "  卸载清理  : linuxbox uninstall"
