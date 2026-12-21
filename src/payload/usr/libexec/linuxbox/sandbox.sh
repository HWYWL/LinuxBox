#!/bin/sh
# LinuxBox 沙箱（sandbox）后端：一次性隔离运行脚本 / 二进制
# 由 /usr/sbin/linuxbox source（提供 `linuxbox sandbox ...` 与内部 `sandbox-worker` 命令）。
#
# 能力（全部基于 LinuxBox 既有底层：netns / veth / chroot / cgroup v2 / rootfs 下载与 SHA256 校验）：
#   - 基础环境：Alpine minirootfs（按宿主架构取 catalog.sh 的镜像与校验和，下载校验后缓存于 /tmp/run/linuxbox/sandbox/base）
#   - 每次运行：复制一份 rootfs 到工作目录，chroot 执行；退出后销毁 rootfs / 网络 / 挂载 / cgroup（可选 --keep 暂存）
#   - 网络模式：none=仅 lo 完全断网；net=可出网但 nft 规则阻断访问局域网/宿主；lan=接入 br-lan 可访问局域网
#   - 资源限制：cgroup v2 memory.max / cpu.max / swap=0 / oom.group；超时由 worker 计时并 cgroup.kill
#   - 记录：实时状态 JSON（$STATE_DIR/sandbox-<id>.json）、输出日志（$STATE_DIR/sandbox-<id>.log）、
#           网络连接记录（采样 netns 内 /proc/net/nf_conntrack）、文件变更（对比基础 rootfs 的文件大小/mtime）
#   - 保留为子系统：`sandbox keep <id>` 把沙箱 rootfs 复制为新子系统（关闭开机自启，写入 alpine/版本）

SBX_STATE=/tmp/run/linuxbox
SBX_DIR="$SBX_STATE/sandbox"
SBX_BASE="$SBX_DIR/base"
SBX_VER=3.22.8
SBX_MAX_PAYLOAD=12582912
SBX_LOG_MAX=262144
SBX_CONN_MAX=60
SBX_FILE_MAX=60
SBX_ACTIVE_MAX=4

sbx_usage() {
	cat <<'EOF'
  sandbox run [--net none|net|lan] [--mem 256] [--cpu 50] [--timeout 30]
              [--name 名称] [--kind auto|sh|exec] [--keep] [--url URL]
                                从标准输入读取脚本/二进制并后台运行（或从 URL 下载）
  sandbox list [file]           列出全部沙箱及实时状态（JSON；同时写入 sandbox.json）
  sandbox stop <id>             停止运行中的沙箱（清理进程、网络与挂载）
  sandbox keep <id> [名称]      把沙箱环境保留为新的子系统（需环境尚未销毁）
  sandbox rm <id>               删除沙箱记录、日志与保留的 rootfs
EOF
}

sbx_num() {
	case "$1" in
		''|*[!0-9]*) echo "${2:-0}" ;;
		*) echo "$1" ;;
	esac
}

sbx_bool() {
	if [ "$1" = "1" ]; then printf 'true'; else printf 'false'; fi
}

sbx_json_fail() {
	printf '{"ok":false,"error":%s}\n' "$(jstr "$1")"
}

sbx_valid_id() {
	case "$1" in
		''|*[!a-z0-9-]*) return 1 ;;
	esac
	[ "${#1}" -ge 4 ] && [ "${#1}" -le 24 ]
}

sbx_log_path() { echo "$SBX_STATE/sandbox-$1.log"; }
sbx_json_path() { echo "$SBX_STATE/sandbox-$1.json"; }
sbx_ns_name() { echo "sbx-$1"; }

sbx_count_lines() {
	if [ -n "$1" ]; then
		printf '%s\n' "$1" | grep -c .
	else
		echo 0
	fi
}

# 换行分隔字符串 -> JSON 字符串数组
sbx_arr() {
	printf '['
	if [ -n "$1" ]; then
		printf '%s\n' "$1" | while IFS= read -r _sbx_l; do
			[ -n "$_sbx_l" ] || continue
			if [ "${_sbx_first:-1}" = "1" ]; then _sbx_first=0; else printf ','; fi
			jstr "$_sbx_l"
		done
	fi
	printf ']'
}

sbx_gen_id() {
	local h n
	n=0
	while [ "$n" -lt 12 ]; do
		h=$( (date +%s 2>/dev/null; echo "$$"; cat /proc/sys/kernel/random/uuid 2>/dev/null || date +%s 2>/dev/null; echo "$n") | md5sum 2>/dev/null | cut -c1-6 )
		h=$(printf '%s' "$h" | tr -cd 'a-z0-9')
		if [ "${#h}" = "6" ] && [ ! -e "$SBX_DIR/sb$h" ] && [ ! -e "$SBX_STATE/sandbox-sb$h.json" ]; then
			echo "sb$h"
			return 0
		fi
		n=$((n + 1))
	done
	echo "sb$(date +%s | tail -c 7)"
}

sbx_active_count() {
	local d p n=0
	for d in "$SBX_DIR"/sb*; do
		[ -d "$d" ] || continue
		[ -f "$d/.done" ] && continue
		p=$(cat "$d/worker.pid" 2>/dev/null)
		[ -n "$p" ] && [ -d "/proc/$p" ] && n=$((n + 1))
	done
	echo "$n"
}

sbx_pid_alive() {
	[ -n "$1" ] || return 1
	[ -d "/proc/$1" ] || return 1
	grep -qs '^State:[[:space:]]*Z' "/proc/$1/status" && return 1
	return 0
}

# ---------- 状态 JSON ----------
sbx_status_write() {
	local wd="$1" hasroot=0 ka="" conv=0 j
	[ -d "$wd/rootfs" ] && hasroot=1
	if [ -f "$wd/kept_as" ]; then
		ka=$(head -1 "$wd/kept_as" 2>/dev/null)
		[ -n "$ka" ] && conv=1
	fi
	j="$SBX_STATE/sandbox-$S_ID.json"
	{
		printf '{"ok":true,"id":%s,"name":%s,"state":%s,"status":%s,"phase":%s,"error":%s,' \
			"$(jstr "$S_ID")" "$(jstr "$S_NAME")" "$(jstr "$S_STATE")" "$(jstr "$S_STATUS")" "$(jstr "$S_PHASE")" "$(jstr "$S_ERROR")"
		printf '"net_mode":%s,"mem_mb":%s,"cpu_pct":%s,"timeout_sec":%s,"keep":%s,' \
			"$(jstr "$S_MODE")" "$S_MEM" "$S_CPU" "$S_TIMEOUT" "$(sbx_bool "$S_KEEP")"
		printf '"timed_out":%s,"oom":%s,"stopped":%s,"converted":%s,"kept_as":%s,"has_rootfs":%s,' \
			"$(sbx_bool "$S_TIMEDOUT")" "$(sbx_bool "$S_OOM")" "$(sbx_bool "$S_STOPPED")" "$(sbx_bool "$conv")" "$(jstr "$ka")" "$(sbx_bool "$hasroot")"
		printf '"exit_code":%s,"signal":%s,"created_at":%s,"started_at":%s,"ended_at":%s,"duration_ms":%s,' \
			"$S_EXIT" "$S_SIGNAL" "$S_CREATED" "$S_STARTED" "$S_ENDED" "$S_DUR_MS"
		printf '"mem_kb":%s,"peak_kb":%s,"cpu_ms":%s,"net_rx":%s,"net_tx":%s,' \
			"$S_MEM_KB" "$S_PEAK_KB" "$S_CPU_MS" "$S_NET_RX" "$S_NET_TX"
		printf '"ip":%s,"ns":%s,"pid":%s,' "$(jstr "$S_IP")" "$(jstr "$S_NS")" "$(jstr "$S_PID")"
		printf '"conns":%s,"conns_total":%s,' "$(sbx_arr "$S_CONNS")" "$S_CONNS_N"
		printf '"files":{"added":%s,"modified":%s,"deleted":%s,"added_total":%s,"modified_total":%s,"deleted_total":%s},' \
			"$(sbx_arr "$S_ADD")" "$(sbx_arr "$S_MOD")" "$(sbx_arr "$S_DEL")" "$S_ADD_N" "$S_MOD_N" "$S_DEL_N"
		printf '"log":%s,"log_path":%s}\n' "$(jstr "/tmp/run/linuxbox/sandbox-$S_ID.log")" "$(jstr "$(sbx_log_path "$S_ID")")"
	} > "$j.tmp.$$" 2>/dev/null && mv -f "$j.tmp.$$" "$j" 2>/dev/null || rm -f "$j.tmp.$$" 2>/dev/null
}

# ---------- 基础 rootfs（Alpine minirootfs，下载 + SHA256 校验 + 缓存） ----------
sbx_ensure_base() {
	local bv lock i ok sum m url
	bv="$SBX_BASE/alpine-$SBX_VER"
	if [ -x "$bv/rootfs/bin/sh" ] && [ -f "$bv/ready" ]; then
		echo "$bv/rootfs"
		return 0
	fi
	mkdir -p "$SBX_BASE" 2>/dev/null || { echo ""; return 1; }
	lock="$SBX_BASE/.lock"
	i=0
	while ! mkdir "$lock" 2>/dev/null; do
		if [ -x "$bv/rootfs/bin/sh" ] && [ -f "$bv/ready" ]; then
			echo "$bv/rootfs"
			return 0
		fi
		i=$((i + 1))
		if [ "$i" -ge 90 ]; then
			rm -rf "$lock" 2>/dev/null
			mkdir "$lock" 2>/dev/null || { echo ""; return 1; }
			break
		fi
		sleep 1
	done
	if [ -x "$bv/rootfs/bin/sh" ] && [ -f "$bv/ready" ]; then
		rmdir "$lock" 2>/dev/null || true
		echo "$bv/rootfs"
		return 0
	fi
	lbx_arch >/dev/null 2>&1
	if ! img_lookup alpine "$SBX_VER" 2>/dev/null || [ -z "$IMG_FILE" ] || [ -z "$IMG_SHA" ]; then
		rmdir "$lock" 2>/dev/null || true
		echo ""
		return 1
	fi
	mkdir -p "$bv" 2>/dev/null || { rmdir "$lock" 2>/dev/null || true; echo ""; return 1; }
	ok=0
	for m in $IMG_MIRRORS; do
		url="$m/$IMG_FILE"
		rm -f "$bv/dl.tar.gz"
		if curl -fsSL --connect-timeout 10 --max-time 180 -o "$bv/dl.tar.gz" "$url" 2>/dev/null; then
			sum=$(sha256sum "$bv/dl.tar.gz" 2>/dev/null | awk '{print $1}')
			if [ "$sum" = "$IMG_SHA" ]; then
				ok=1
				break
			fi
		fi
	done
	if [ "$ok" != "1" ]; then
		rm -f "$bv/dl.tar.gz" 2>/dev/null
		rmdir "$lock" 2>/dev/null || true
		echo ""
		return 1
	fi
	rm -rf "$bv/rootfs.new"
	mkdir -p "$bv/rootfs.new" 2>/dev/null
	if ! ( gzip -dc "$bv/dl.tar.gz" 2>/dev/null | tar -xf - -C "$bv/rootfs.new" 2>/dev/null ) || [ ! -x "$bv/rootfs.new/bin/sh" ]; then
		rm -rf "$bv/rootfs.new" "$bv/dl.tar.gz" 2>/dev/null
		rmdir "$lock" 2>/dev/null || true
		echo ""
		return 1
	fi
	rm -rf "$bv/rootfs" 2>/dev/null
	mv "$bv/rootfs.new" "$bv/rootfs" 2>/dev/null
	touch "$bv/ready" 2>/dev/null || true
	rm -f "$bv/dl.tar.gz" 2>/dev/null
	rmdir "$lock" 2>/dev/null || true
	echo "$bv/rootfs"
	return 0
}

# ---------- rootfs 挂载（与子系统相同的自 bind + 伪文件系统挂载） ----------
sbx_mount_rootfs() {
	local r="$1" wd="$2"
	mkdir -p "$r/proc" "$r/sys" "$r/dev" "$r/dev/pts" "$r/dev/shm" "$r/run" "$r/tmp" 2>/dev/null || true
	if mount --bind "$r" "$r" 2>/dev/null; then
		: > "$wd/rootfs.bind" 2>/dev/null
	else
		rm -f "$wd/rootfs.bind" 2>/dev/null
	fi
	mount -t proc proc "$r/proc" || { sbx_umount_rootfs "$r" "$wd"; return 1; }
	mount -t sysfs sysfs "$r/sys" || { sbx_umount_rootfs "$r" "$wd"; return 1; }
	mount -t tmpfs -o mode=755,size=16m tmpfs "$r/dev" || { sbx_umount_rootfs "$r" "$wd"; return 1; }
	mkdir -p "$r/dev/pts" "$r/dev/shm" 2>/dev/null || true
	mknod -m 666 "$r/dev/null" c 1 3 2>/dev/null || true
	mknod -m 666 "$r/dev/zero" c 1 5 2>/dev/null || true
	mknod -m 666 "$r/dev/full" c 1 7 2>/dev/null || true
	mknod -m 666 "$r/dev/random" c 1 8 2>/dev/null || true
	mknod -m 666 "$r/dev/urandom" c 1 9 2>/dev/null || true
	mknod -m 666 "$r/dev/tty" c 5 0 2>/dev/null || true
	mknod -m 600 "$r/dev/console" c 5 1 2>/dev/null || true
	ln -sf /proc/self/fd "$r/dev/fd" 2>/dev/null || true
	ln -sf /proc/self/fd/0 "$r/dev/stdin" 2>/dev/null || true
	ln -sf /proc/self/fd/1 "$r/dev/stdout" 2>/dev/null || true
	ln -sf /proc/self/fd/2 "$r/dev/stderr" 2>/dev/null || true
	ln -sf pts/ptmx "$r/dev/ptmx" 2>/dev/null || true
	mount --bind /dev/pts "$r/dev/pts" || { sbx_umount_rootfs "$r" "$wd"; return 1; }
	if [ ! -c "$r/dev/null" ] || [ ! -c "$r/dev/urandom" ] || [ ! -r "$r/proc/self/mounts" ] || [ ! -d "$r/sys/class" ]; then
		sbx_umount_rootfs "$r" "$wd"
		return 1
	fi
	return 0
}

sbx_umount_rootfs() {
	local r="$1" wd="$2" d
	for d in dev/pts dev proc sys; do
		umount_path "$r/$d" >/dev/null 2>&1 || true
	done
	if [ -f "$wd/rootfs.bind" ]; then
		umount_path "$r" >/dev/null 2>&1 || true
		rm -f "$wd/rootfs.bind" 2>/dev/null || true
	fi
	return 0
}

# ---------- cgroup v2 ----------
sbx_cg_setup() {
	local root=/sys/fs/cgroup p s d
	SBX_CG=""
	[ -f "$root/cgroup.controllers" ] || return 1
	if [ -f "$root/cgroup.subtree_control" ] && ! grep -q memory "$root/cgroup.subtree_control" 2>/dev/null; then
		echo "+cpu +memory" > "$root/cgroup.subtree_control" 2>/dev/null || true
	fi
	p="$root/linuxbox"
	mkdir -p "$p" 2>/dev/null || return 1
	if [ -f "$p/cgroup.subtree_control" ] && ! grep -q memory "$p/cgroup.subtree_control" 2>/dev/null; then
		echo "+cpu +memory" > "$p/cgroup.subtree_control" 2>/dev/null || true
	fi
	s="$p/sandbox"
	mkdir -p "$s" 2>/dev/null || return 1
	if [ -f "$s/cgroup.subtree_control" ] && ! grep -q memory "$s/cgroup.subtree_control" 2>/dev/null; then
		echo "+cpu +memory" > "$s/cgroup.subtree_control" 2>/dev/null || true
	fi
	d="$s/$S_ID"
	mkdir -p "$d" 2>/dev/null || return 1
	[ -f "$d/memory.max" ] || return 1
	echo $((S_MEM * 1048576)) > "$d/memory.max" 2>/dev/null || true
	echo 0 > "$d/memory.swap.max" 2>/dev/null || true
	echo 1 > "$d/memory.oom.group" 2>/dev/null || true
	echo "$((S_CPU * 1000)) 100000" > "$d/cpu.max" 2>/dev/null || true
	SBX_CG="$d"
	return 0
}

sbx_cg_kill() {
	if [ -n "$SBX_CG" ] && [ -d "$SBX_CG" ]; then
		echo 1 > "$SBX_CG/cgroup.kill" 2>/dev/null || true
	fi
	[ -n "$S_PID" ] && kill -KILL "$S_PID" 2>/dev/null || true
}

# ---------- 网络（netns + veth + DHCP；net 模式用 nft 限制仅可出网） ----------
sbx_setup_net() {
	local ns gif hif mac ip ok i cidr gw rules
	ns=$(sbx_ns_name "$S_ID")
	S_NS="$ns"
	S_GIF=$(lbx_ifname "$ns" "-g")
	S_HIF=$(lbx_ifname "$ns" "-h")
	ip netns del "$ns" 2>/dev/null || true
	ip link del dev "$S_HIF" 2>/dev/null || true
	rm -f "/var/run/netns/$ns" 2>/dev/null || true
	if ! ip netns add "$ns" 2>/dev/null; then
		S_ERROR="创建网络命名空间失败"
		S_NS=""
		return 1
	fi
	ip netns exec "$ns" ip link set lo up 2>/dev/null || true
	# 禁用 IPv6，避免绕过 IPv4 出网规则
	ip netns exec "$ns" sh -c 'echo 1 > /proc/sys/net/ipv6/conf/all/disable_ipv6 2>/dev/null; echo 1 > /proc/sys/net/ipv6/conf/default/disable_ipv6 2>/dev/null' 2>/dev/null || true
	if [ "$S_MODE" = "none" ]; then
		return 0
	fi
	if ! ip link show dev "$LAN_IF" >/dev/null 2>&1; then
		S_ERROR="找不到网桥 $LAN_IF，无法接入网络"
		return 1
	fi
	mac=$( (date +%s 2>/dev/null; echo "$$"; head -c 8 /dev/urandom 2>/dev/null) | md5sum 2>/dev/null | cut -c1-8 )
	mac=$(printf '%s' "$mac" | tr -cd '0-9a-f')
	[ "${#mac}" = "8" ] || mac="53a1b2c3"
	mac="02:53:$(printf '%s' "$mac" | cut -c1-2):$(printf '%s' "$mac" | cut -c3-4):$(printf '%s' "$mac" | cut -c5-6):$(printf '%s' "$mac" | cut -c7-8)"
	if ! ip link add "$S_HIF" type veth peer name "$S_GIF" 2>/dev/null; then
		S_ERROR="创建 veth 失败（缺少 kmod-veth？）"
		return 1
	fi
	if ! ip link set "$S_GIF" netns "$ns" 2>/dev/null; then
		S_ERROR="无法将 veth 移入沙箱命名空间"
		return 1
	fi
	if ! ip link set "$S_HIF" master "$LAN_IF" up 2>/dev/null; then
		S_ERROR="无法将沙箱网卡接入 $LAN_IF"
		return 1
	fi
	ip netns exec "$ns" ip link set dev "$S_GIF" address "$mac" 2>/dev/null || true
	if ! ip netns exec "$ns" ip link set dev "$S_GIF" up 2>/dev/null; then
		S_ERROR="无法启用沙箱网卡"
		return 1
	fi
	mkdir -p "$WD/net" 2>/dev/null || true
	rm -f "$WD/net/lease"
	LINUXBOX_STATE_DIR="$WD/net" LINUXBOX_ROOTFS="$WD/rootfs" ip netns exec "$ns" udhcpc -i "$S_GIF" \
		-s /usr/libexec/linuxbox/udhcpc.script -x "hostname:sbx-$S_ID" -p "$WD/udhcpc.pid" -b -t 5 -T 2 -A 3 \
		>/dev/null 2>&1 &
	i=0
	while [ "$i" -lt 20 ]; do
		ip=$(sed -n 's/^IP=//p' "$WD/net/lease" 2>/dev/null | head -1)
		[ -n "$ip" ] && break
		sleep 1
		i=$((i + 1))
	done
	ip=$(sed -n 's/^IP=//p' "$WD/net/lease" 2>/dev/null | head -1)
	if [ -z "$ip" ]; then
		S_ERROR="DHCP 获取地址失败（$LAN_IF 无法分配地址）"
		return 1
	fi
	S_IP="$ip"
	if [ "$S_MODE" = "net" ]; then
		cidr=$(ip -4 route show dev "$LAN_IF" 2>/dev/null | awk '$1 ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+\/[0-9]+$/ {print $1; exit}')
		gw=$(sed -n 's/^ROUTER=//p' "$WD/net/lease" 2>/dev/null | head -1 | awk '{print $1}')
		rules="$WD/net/rules.nft"
		{
			echo "table inet sbx {"
			echo "  chain out {"
			echo "    type filter hook output priority 10; policy accept;"
			# ct state 规则本身用于触发该 netns 的 conntrack 跟踪（记录网络访问），不影响语义
			echo "    ct state established,related accept"
			echo "    oifname \"lo\" accept"
			echo "    udp dport 67 accept"
			if [ -n "$cidr" ] && [ -n "$gw" ]; then
				echo "    ip daddr $gw udp dport 53 accept"
				echo "    ip daddr $gw tcp dport 53 accept"
			fi
			if [ -n "$cidr" ]; then
				echo "    ip daddr $cidr drop"
			fi
			echo "    ip daddr 169.254.0.0/16 drop"
			echo "    ip daddr 100.64.0.0/10 drop"
			echo "    ip daddr 224.0.0.0/4 drop"
			echo "    ip daddr 240.0.0.0/4 drop"
			echo "    ip6 daddr fe80::/10 drop"
			echo "    ip6 daddr fc00::/7 drop"
			echo "    ip6 daddr ff00::/8 drop"
			echo "  }"
			echo "}"
		} > "$rules" 2>/dev/null
		if ! ip netns exec "$ns" nft -f "$rules" 2>"$WD/net/nft.err"; then
			# 回退 iptables（老固件无 nft 时）
			ip netns exec "$ns" iptables -A OUTPUT -o lo -j ACCEPT 2>/dev/null || true
			ip netns exec "$ns" iptables -A OUTPUT -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT 2>/dev/null || true
			ip netns exec "$ns" iptables -A OUTPUT -p udp --dport 67 -j ACCEPT 2>/dev/null || true
			if [ -n "$cidr" ] && [ -n "$gw" ]; then
				ip netns exec "$ns" iptables -A OUTPUT -d "$gw" -p udp --dport 53 -j ACCEPT 2>/dev/null || true
				ip netns exec "$ns" iptables -A OUTPUT -d "$gw" -p tcp --dport 53 -j ACCEPT 2>/dev/null || true
			fi
			if [ -n "$cidr" ]; then
				ip netns exec "$ns" iptables -A OUTPUT -d "$cidr" -j DROP 2>/dev/null || true
			fi
			ip netns exec "$ns" iptables -A OUTPUT -d 169.254.0.0/16 -j DROP 2>/dev/null || true
			ip netns exec "$ns" iptables -A OUTPUT -d 224.0.0.0/4 -j DROP 2>/dev/null || true
			ip netns exec "$ns" iptables -A OUTPUT -d 240.0.0.0/4 -j DROP 2>/dev/null || true
		fi
	else
		# lan 模式也挂一条 ct 规则：让 netns 启用 conntrack 以采样网络访问记录
		rules="$WD/net/rules.nft"
		{
			echo "table inet sbx {"
			echo "  chain out {"
			echo "    type filter hook output priority 10; policy accept;"
			echo "    ct state established,related accept"
			echo "  }"
			echo "}"
		} > "$rules" 2>/dev/null
		ip netns exec "$ns" nft -f "$rules" 2>/dev/null || ip netns exec "$ns" iptables -A OUTPUT -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT 2>/dev/null || true
	fi
	return 0
}

# ---------- 文件快照 / 差异 ----------
sbx_snapshot() {
	local r="$1"
	[ -d "$r" ] || return 0
	( cd "$r" 2>/dev/null || exit 0
	  find . \( -path './proc' -o -path './sys' -o -path './dev' -o -path './run' -o -path './tmp' \) -prune -o \( -type f -o -type l \) -print0 2>/dev/null \
	    | xargs -0 stat -c '%s|%Y|%n' 2>/dev/null )
}

sbx_diff() {
	awk -F'|' '
		NR == FNR { b[$3] = $1 "|" $2; next }
		{ c[$3] = $1 "|" $2; if (!($3 in b)) print "A\t" $3; else if (b[$3] != $1 "|" $2) print "M\t" $3 }
		END { for (p in b) if (!(p in c)) print "D\t" p }
	' "$1" "$2"
}

# ---------- worker 辅助 ----------
sbx_sample_cg() {
	local mem peakb cpu_u
	[ -n "$SBX_CG" ] || return 0
	mem=$(cat "$SBX_CG/memory.current" 2>/dev/null)
	mem=$(sbx_num "$mem" 0)
	S_MEM_KB=$((mem / 1024))
	peakb=$(cat "$SBX_CG/memory.peak" 2>/dev/null)
	peakb=$(sbx_num "$peakb" 0)
	if [ $((peakb / 1024)) -gt "$S_PEAK_KB" ]; then
		S_PEAK_KB=$((peakb / 1024))
	fi
	cpu_u=$(awk '$1 == "usage_usec" {print $2; exit}' "$SBX_CG/cpu.stat" 2>/dev/null)
	cpu_u=$(sbx_num "$cpu_u" "$S_CPU_MS")
	S_CPU_MS=$((cpu_u / 1000))
}

sbx_sample_net() {
	local f rx tx
	if [ "$S_MODE" = "none" ] || [ -z "$S_NS" ]; then
		return 0
	fi
	f=$(ip netns exec "$S_NS" cat /proc/net/dev 2>/dev/null) || return 0
	rx=$(printf '%s\n' "$f" | awk -v d="$S_GIF:" '$1 == d { sub(/^[^:]*:/, ""); print $1; exit }')
	tx=$(printf '%s\n' "$f" | awk -v d="$S_GIF:" '$1 == d { sub(/^[^:]*:/, ""); print $9; exit }')
	if [ -n "$rx" ]; then S_NET_RX=$(sbx_num "$rx" "$S_NET_RX"); fi
	if [ -n "$tx" ]; then S_NET_TX=$(sbx_num "$tx" "$S_NET_TX"); fi
}

sbx_sample_conns() {
	local cur line
	if [ "$S_MODE" = "none" ] || [ -z "$S_NS" ]; then
		return 0
	fi
	[ -e "/var/run/netns/$S_NS" ] || return 0
	cur="$WD/conns.cur"
	ip netns exec "$S_NS" cat /proc/net/nf_conntrack 2>/dev/null \
		| awk '
			{
				dst = ""; dp = "";
				for (i = 1; i <= NF; i++) {
					if (dst == "" && $i ~ /^dst=/) { dst = $i; sub(/^dst=/, "", dst) }
					else if (dp == "" && $i ~ /^dport=/) { dp = $i; sub(/^dport=/, "", dp); break }
				}
				if (dst != "") print $3 " " dst ":" dp
			}
		' | sort -u > "$cur" 2>/dev/null || true
	[ -f "$cur" ] || return 0
	while IFS= read -r line; do
		[ -n "$line" ] || continue
		if [ -z "$S_CONNS" ]; then
			S_CONNS="$line"
		elif ! printf '%s\n' "$S_CONNS" | grep -Fxq "$line"; then
			S_CONNS="$S_CONNS
$line"
		fi
	done < "$cur"
	S_CONNS_N=$(sbx_count_lines "$S_CONNS")
	if [ "$S_CONNS_N" -gt "$SBX_CONN_MAX" ]; then
		S_CONNS=$(printf '%s\n' "$S_CONNS" | head -n "$SBX_CONN_MAX")
		S_CONNS_N=$SBX_CONN_MAX
	fi
	rm -f "$cur" 2>/dev/null || true
}

sbx_cap_log() {
	local logf sz
	logf="$SBX_STATE/sandbox-$S_ID.log"
	sz=$(wc -c < "$logf" 2>/dev/null | tr -d ' ')
	sz=$(sbx_num "$sz" 0)
	if [ "$sz" -gt $((SBX_LOG_MAX + 65536)) ]; then
		if tail -c "$SBX_LOG_MAX" "$logf" > "$WD/log.tail" 2>/dev/null; then
			cat "$WD/log.tail" > "$logf" 2>/dev/null || true
		fi
		rm -f "$WD/log.tail" 2>/dev/null || true
		S_LOG_TRUNC=1
	fi
}

sbx_worker_cleanup() {
	if [ -n "$S_NS" ]; then
		if [ -f "$WD/udhcpc.pid" ]; then
			kill "$(cat "$WD/udhcpc.pid" 2>/dev/null)" 2>/dev/null || true
			rm -f "$WD/udhcpc.pid" 2>/dev/null || true
		fi
		if [ -n "$S_HIF" ]; then
			ip link del dev "$S_HIF" 2>/dev/null || true
		fi
		ip netns del "$S_NS" 2>/dev/null || true
		rm -f "/var/run/netns/$S_NS" 2>/dev/null || true
		S_NS=""
	fi
	if [ -d "$WD/rootfs" ]; then
		sbx_umount_rootfs "$WD/rootfs" "$WD"
	fi
	if [ -n "$SBX_CG" ]; then
		if [ -d "$SBX_CG" ]; then
			echo 1 > "$SBX_CG/cgroup.kill" 2>/dev/null || true
			rmdir "$SBX_CG" 2>/dev/null || {
				sleep 1
				rmdir "$SBX_CG" 2>/dev/null || true
			}
		fi
		SBX_CG=""
	fi
}

sbxw_fail() {
	S_ERROR="$1"
	S_STATE=done
	S_STATUS=failed
	S_PHASE="失败"
	[ "$S_STARTED" -gt 0 ] 2>/dev/null || S_STARTED=$(date +%s)
	S_ENDED=$(date +%s)
	S_DUR_MS=$(( (S_ENDED - S_STARTED) * 1000 ))
	[ "$S_DUR_MS" -ge 0 ] 2>/dev/null || S_DUR_MS=0
	sbx_worker_cleanup
	rm -rf "$WD/rootfs" "$WD/payload" "$WD/net" "$WD/base.list" "$WD/final.list" "$WD/diff.tsv" 2>/dev/null || true
	rm -f "$WD/worker.pid" 2>/dev/null || true
	touch "$WD/.done" 2>/dev/null || true
	sbx_status_write "$WD"
	exit 0
}

# ---------- 后台 worker ----------
cmd_sandbox_worker() {
	require_root
	local id="$1" base exe exarg interp sb line f cidr gw rules logf _ip
	local i now start_sz
	sbx_valid_id "$id" || exit 1
	WD="$SBX_DIR/$id"
	[ -d "$WD" ] || exit 1
	mkdir -p "$SBX_STATE" 2>/dev/null || true
	exec >>"$SBX_STATE/sandbox-$id.worker.log" 2>&1
	S_ID="$id"
	S_NAME=$(sed -n 's/^NAME=//p' "$WD/meta" 2>/dev/null | head -1)
	S_MODE=$(sed -n 's/^MODE=//p' "$WD/meta" 2>/dev/null | head -1)
	S_MEM=$(sbx_num "$(sed -n 's/^MEM=//p' "$WD/meta" 2>/dev/null | head -1)" 256)
	S_CPU=$(sbx_num "$(sed -n 's/^CPU=//p' "$WD/meta" 2>/dev/null | head -1)" 50)
	S_TIMEOUT=$(sbx_num "$(sed -n 's/^TIMEOUT=//p' "$WD/meta" 2>/dev/null | head -1)" 30)
	S_KEEP=$(sbx_num "$(sed -n 's/^KEEP=//p' "$WD/meta" 2>/dev/null | head -1)" 0)
	S_KIND=$(sed -n 's/^KIND=//p' "$WD/meta" 2>/dev/null | head -1)
	S_ISELF=$(sbx_num "$(sed -n 's/^ISELF=//p' "$WD/meta" 2>/dev/null | head -1)" 0)
	S_CREATED=$(sbx_num "$(sed -n 's/^CREATED=//p' "$WD/meta" 2>/dev/null | head -1)" "$(date +%s)")
	S_STATE=preparing
	S_STATUS=running
	S_PHASE="准备沙箱环境"
	S_ERROR=""
	S_EXIT=-1
	S_SIGNAL=0
	S_TIMEDOUT=0
	S_OOM=0
	S_STOPPED=0
	S_STARTED=0
	S_ENDED=0
	S_DUR_MS=0
	S_MEM_KB=0
	S_PEAK_KB=0
	S_CPU_MS=0
	S_NET_RX=0
	S_NET_TX=0
	S_IP=""
	S_PID=""
	S_NS=""
	S_HIF=""
	S_GIF=""
	S_CONNS=""
	S_CONNS_N=0
	S_ADD=""
	S_ADD_N=0
	S_MOD=""
	S_MOD_N=0
	S_DEL=""
	S_DEL_N=0
	S_LOG_TRUNC=0
	SBX_CG=""
	echo $$ > "$WD/worker.pid" 2>/dev/null || true
	trap 'S_STOPPED=1; [ -n "$S_PID" ] && kill -KILL "$S_PID" 2>/dev/null; [ -n "$SBX_CG" ] && echo 1 > "$SBX_CG/cgroup.kill" 2>/dev/null; true' TERM INT HUP
	sbx_status_write "$WD"

	# 1. 基础 rootfs
	S_PHASE="准备基础系统（Alpine minirootfs）"
	sbx_status_write "$WD"
	base=$(sbx_ensure_base)
	if [ -z "$base" ] || [ ! -x "$base/bin/sh" ]; then
		sbxw_fail "基础系统（Alpine minirootfs）下载或校验失败，请检查网络与镜像源"
	fi
	# 2. 复制 rootfs + 记录基线
	S_PHASE="准备工作目录"
	sbx_status_write "$WD"
	rm -rf "$WD/rootfs" 2>/dev/null
	if ! cp -a "$base" "$WD/rootfs" 2>/dev/null; then
		sbxw_fail "复制基础 rootfs 失败（/tmp 空间不足？）"
	fi
	[ -x "$WD/rootfs/bin/sh" ] || sbxw_fail "基础 rootfs 不完整（缺少 /bin/sh）"
	mkdir -p "$WD/net" 2>/dev/null || true
	sbx_snapshot "$WD/rootfs" > "$WD/base.list" 2>/dev/null
	mkdir -p "$WD/rootfs/sandbox" 2>/dev/null || true
	if ! cp "$WD/payload" "$WD/rootfs/sandbox/payload" 2>/dev/null; then
		sbxw_fail "写入待运行文件失败"
	fi
	chmod 755 "$WD/rootfs/sandbox/payload" 2>/dev/null || true
	rm -f "$WD/payload" 2>/dev/null || true
	: > "$WD/rootfs/etc/resolv.conf" 2>/dev/null || true
	chmod 644 "$WD/rootfs/etc/resolv.conf" 2>/dev/null || true

	# 3. 决定执行方式
	exe=""
	exarg=""
	if [ "$S_KIND" = "sh" ]; then
		exe=/bin/sh
		exarg=/sandbox/payload
	elif [ "$S_KIND" = "exec" ] || [ "$S_ISELF" = "1" ]; then
		exe=/sandbox/payload
		exarg=""
	else
		sb=$(sed -n '1p' "$WD/rootfs/sandbox/payload" 2>/dev/null | tr -d '\r')
		case "$sb" in
			'#!'*)
				interp=$(printf '%s\n' "$sb" | sed -n 's/^#![[:space:]]*//p' | awk '{print $1}')
				if [ -z "$interp" ]; then
					exe=/bin/sh
					exarg=/sandbox/payload
				elif [ "$interp" = "/usr/bin/env" ]; then
					if [ -x "$WD/rootfs/usr/bin/env" ]; then
						exe=/sandbox/payload
					else
						exe=/bin/sh
						exarg=/sandbox/payload
					fi
				elif [ -x "$WD/rootfs$interp" ]; then
					exe=/sandbox/payload
				else
					sbxw_fail "脚本解释器 $interp 在沙箱基础系统（Alpine minirootfs）中不存在；请改用 #!/bin/sh 或上传静态编译的二进制"
				fi
				;;
			*)
				exe=/bin/sh
				exarg=/sandbox/payload
				;;
		esac
	fi

	# 4. 网络
	if [ "$S_MODE" = "none" ]; then
		S_PHASE="创建完全断网的命名空间"
	else
		S_PHASE="建立沙箱网络（$S_MODE）"
	fi
	sbx_status_write "$WD"
	if ! sbx_setup_net; then
		[ -n "$S_ERROR" ] || S_ERROR="沙箱网络初始化失败"
		sbxw_fail "$S_ERROR"
	fi

	# 5. 挂载
	S_PHASE="挂载沙箱根文件系统"
	sbx_status_write "$WD"
	if ! sbx_mount_rootfs "$WD/rootfs" "$WD"; then
		sbxw_fail "挂载沙箱 rootfs 失败"
	fi

	# 6. cgroup 限值
	S_PHASE="应用资源限制"
	sbx_status_write "$WD"
	sbx_cg_setup || true

	# 7. 启动
	S_STARTED=$(date +%s)
	S_RC=0
	logf="$SBX_STATE/sandbox-$S_ID.log"
	: > "$logf" 2>/dev/null || true
	_ip=$(command -v ip 2>/dev/null || echo /sbin/ip)
	[ -f "$WD/stop" ] && S_STOPPED=1
	if [ "$S_STOPPED" != "1" ]; then
		S_STATE=running
		S_PHASE="运行中"
		S_PID=""
		if [ -n "$SBX_CG" ]; then
			sh -c 'echo $$ > "$1/cgroup.procs" 2>/dev/null; shift; exec "$@"' sbxwrap "$SBX_CG" \
				"$_ip" netns exec "$S_NS" chroot "$WD/rootfs" /bin/sh -c 'cd /sandbox 2>/dev/null || cd /; if [ -x /usr/bin/env ]; then exec /usr/bin/env -i HOME=/root PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin TERM=dumb SHELL=/bin/sh "$@"; else exec "$@"; fi' sbxrun "$exe" ${exarg:+"$exarg"} >> "$logf" 2>&1 &
		else
			sh -c 'shift; exec "$@"' sbxwrap \
				"$_ip" netns exec "$S_NS" chroot "$WD/rootfs" /bin/sh -c 'cd /sandbox 2>/dev/null || cd /; if [ -x /usr/bin/env ]; then exec /usr/bin/env -i HOME=/root PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin TERM=dumb SHELL=/bin/sh "$@"; else exec "$@"; fi' sbxrun "$exe" ${exarg:+"$exarg"} >> "$logf" 2>&1 &
		fi
		S_PID=$!
		echo "$S_PID" > "$WD/run.pid" 2>/dev/null || true
		sbx_status_write "$WD"
		# 8. 监控循环
		i=0
		while :; do
			sleep 1
			if ! sbx_pid_alive "$S_PID"; then
				break
			fi
			now=$(date +%s)
			if [ -f "$WD/stop" ]; then
				S_STOPPED=1
				sbx_cg_kill
			fi
			if [ "$S_TIMEDOUT" != "1" ] && [ "$S_STOPPED" != "1" ] && [ $((now - S_STARTED)) -ge "$S_TIMEOUT" ]; then
				S_TIMEDOUT=1
				sbx_cg_kill
			fi
			sbx_sample_cg
			sbx_sample_net
			sbx_sample_conns
			sbx_cap_log
			S_ENDED="$now"
			S_DUR_MS=$(( (now - S_STARTED) * 1000 ))
			[ "$S_DUR_MS" -ge 0 ] 2>/dev/null || S_DUR_MS=0
			sbx_status_write "$WD"
			i=$((i + 1))
		done
		[ -f "$WD/stop" ] && S_STOPPED=1
		if sbx_pid_alive "$S_PID"; then
			sbx_cg_kill
		fi
		wait "$S_PID" 2>/dev/null
		S_RC=$?
		# 结束剩余同组进程（脱离后台的守护进程等），等其退出后采集最终值
		sbx_cg_kill
		sleep 1
		sbx_sample_cg
		sbx_sample_net
		sbx_sample_conns
	fi

	# 9. 判定结果
	if [ "$S_STOPPED" = "1" ]; then
		S_STATUS=stopped
		S_PHASE="已手动停止"
	elif [ "$S_TIMEDOUT" = "1" ]; then
		S_STATUS=timeout
		S_PHASE="超时（${S_TIMEOUT} 秒）已终止"
	elif [ -n "$SBX_CG" ] && grep -qs '^oom_kill [1-9]' "$SBX_CG/memory.events" && [ "$S_RC" != "0" ]; then
		S_OOM=1
		S_STATUS=oom
		S_PHASE="内存超限被终止（上限 ${S_MEM} MB）"
	elif [ "$S_RC" = "0" ]; then
		S_STATUS=ok
		S_PHASE="执行完成"
	elif [ "$S_RC" -gt 128 ] 2>/dev/null; then
		S_SIGNAL=$((S_RC - 128))
		S_STATUS=error
		S_PHASE="被信号 $S_SIGNAL 终止"
	else
		S_STATUS=error
		S_PHASE="执行失败（退出码 $S_RC）"
	fi
	S_EXIT=$S_RC

	# 10. 文件变更（卸载伪文件系统后对比基线）
	S_RES_PHASE="$S_PHASE"
	S_PHASE="整理结果"
	sbx_status_write "$WD"
	sbx_umount_rootfs "$WD/rootfs" "$WD"
	if [ -f "$WD/base.list" ]; then
		sbx_snapshot "$WD/rootfs" > "$WD/final.list" 2>/dev/null
		sbx_diff "$WD/base.list" "$WD/final.list" > "$WD/diff.tsv" 2>/dev/null
		S_ADD=$(awk -F'\t' '$1 == "A" && $2 != "./sandbox/payload" && $2 != "./etc/resolv.conf" { sub(/^\.\//, "", $2); print $2 }' "$WD/diff.tsv" 2>/dev/null | head -n "$SBX_FILE_MAX")
		S_ADD_N=$(awk -F'\t' '$1 == "A" && $2 != "./sandbox/payload" && $2 != "./etc/resolv.conf" { n++ } END { print n + 0 }' "$WD/diff.tsv" 2>/dev/null)
		S_MOD=$(awk -F'\t' '$1 == "M" && $2 != "./sandbox/payload" && $2 != "./etc/resolv.conf" { sub(/^\.\//, "", $2); print $2 }' "$WD/diff.tsv" 2>/dev/null | head -n "$SBX_FILE_MAX")
		S_MOD_N=$(awk -F'\t' '$1 == "M" && $2 != "./sandbox/payload" && $2 != "./etc/resolv.conf" { n++ } END { print n + 0 }' "$WD/diff.tsv" 2>/dev/null)
		S_DEL=$(awk -F'\t' '$1 == "D" && $2 != "./sandbox/payload" && $2 != "./etc/resolv.conf" { sub(/^\.\//, "", $2); print $2 }' "$WD/diff.tsv" 2>/dev/null | head -n "$SBX_FILE_MAX")
		S_DEL_N=$(awk -F'\t' '$1 == "D" && $2 != "./sandbox/payload" && $2 != "./etc/resolv.conf" { n++ } END { print n + 0 }' "$WD/diff.tsv" 2>/dev/null)
	fi

	# 11. 清理网络 / 挂载 / cgroup；默认销毁 rootfs
	S_PHASE="$S_RES_PHASE"
	S_ENDED=$(date +%s)
	S_DUR_MS=$(( (S_ENDED - S_STARTED) * 1000 ))
	[ "$S_DUR_MS" -ge 0 ] 2>/dev/null || S_DUR_MS=0
	sbx_worker_cleanup
	if [ "$S_KEEP" != "1" ] || [ -f "$WD/kept_as" ]; then
		rm -rf "$WD/rootfs" "$WD/payload" "$WD/net" "$WD/base.list" "$WD/final.list" "$WD/diff.tsv" 2>/dev/null || true
	fi
	rm -f "$WD/stop" "$WD/run.pid" "$WD/worker.pid" 2>/dev/null || true
	S_STATE=done
	touch "$WD/.done" 2>/dev/null || true
	sbx_status_write "$WD"
	exit 0
}

# ---------- worker 强制清理（worker 异常时的兜底） ----------
sbx_force_cleanup() {
	local id="$1" wd ns hif cg
	wd="$SBX_DIR/$id"
	ns=$(sbx_ns_name "$id")
	hif=$(lbx_ifname "$ns" "-h")
	if [ -f "$wd/udhcpc.pid" ]; then
		kill "$(cat "$wd/udhcpc.pid" 2>/dev/null)" 2>/dev/null || true
	fi
	ip link del dev "$hif" 2>/dev/null || true
	ip netns del "$ns" 2>/dev/null || true
	rm -f "/var/run/netns/$ns" 2>/dev/null || true
	cg="/sys/fs/cgroup/linuxbox/sandbox/$id"
	if [ -d "$cg" ]; then
		echo 1 > "$cg/cgroup.kill" 2>/dev/null || true
		sleep 1
		rmdir "$cg" 2>/dev/null || true
	fi
	if [ -d "$wd/rootfs" ] && [ -f "$wd/rootfs.bind" ]; then
		sbx_umount_rootfs "$wd/rootfs" "$wd"
	fi
	touch "$wd/.done" 2>/dev/null || true
}

# ---------- sandbox 子命令 ----------
cmd_sandbox_run() {
	require_root
	local mode=net mem=256 cpu=50 timeout=30 name="" kind=auto keep=0 url="" id wd size iself=0 created src=stdin _self
	while [ "$#" -gt 0 ]; do
		case "$1" in
			--net) mode="${2:-net}"; [ "$#" -ge 2 ] && shift 2 || shift ;;
			--mem) mem="${2:-256}"; [ "$#" -ge 2 ] && shift 2 || shift ;;
			--cpu) cpu="${2:-50}"; [ "$#" -ge 2 ] && shift 2 || shift ;;
			--timeout) timeout="${2:-30}"; [ "$#" -ge 2 ] && shift 2 || shift ;;
			--name) name="${2:-}"; [ "$#" -ge 2 ] && shift 2 || shift ;;
			--kind) kind="${2:-auto}"; [ "$#" -ge 2 ] && shift 2 || shift ;;
			--url) url="${2:-}"; [ "$#" -ge 2 ] && shift 2 || shift ;;
			--keep) keep=1; shift ;;
			*) shift ;;
		esac
	done
	case "$mode" in none|net|lan) ;; *) sbx_json_fail "未知网络模式: $mode（支持 none / net / lan）"; exit 1 ;; esac
	mem=$(sbx_num "$mem" 256)
	[ "$mem" -ge 32 ] || mem=32
	[ "$mem" -le 4096 ] || mem=4096
	cpu=$(sbx_num "$cpu" 50)
	[ "$cpu" -ge 1 ] || cpu=1
	[ "$cpu" -le 800 ] || cpu=800
	timeout=$(sbx_num "$timeout" 30)
	[ "$timeout" -ge 1 ] || timeout=1
	[ "$timeout" -le 3600 ] || timeout=3600
	case "$kind" in auto|sh|exec) ;; *) kind=auto ;; esac
	name=$(printf '%s' "$name" | tr -d '\000-\037')
	[ -n "$name" ] || name="沙箱"
	if [ -n "$url" ]; then
		case "$url" in
			http://*|https://*) ;;
			*) sbx_json_fail "仅支持 http/https 链接"; exit 1 ;;
		esac
		case "$url" in
			*' '*|*"'"*|*'"'*|*'`'*|*'\\'*) sbx_json_fail "链接包含非法字符"; exit 1 ;;
		esac
	fi
	if [ "$(sbx_active_count)" -ge "$SBX_ACTIVE_MAX" ]; then
		sbx_json_fail "同时运行的沙箱最多 $SBX_ACTIVE_MAX 个，请先停止或等待完成"
		exit 1
	fi
	id=$(sbx_gen_id)
	wd="$SBX_DIR/$id"
	mkdir -p "$wd" 2>/dev/null || { sbx_json_fail "无法创建沙箱目录（/tmp 空间不足？）"; exit 1; }
	chmod 700 "$wd" 2>/dev/null || true
	if [ -n "$url" ]; then
		if ! command -v curl >/dev/null 2>&1; then
			rm -rf "$wd" 2>/dev/null
			sbx_json_fail "缺少 curl，无法从 URL 获取内容"
			exit 1
		fi
		if ! curl -fsSL --connect-timeout 10 --max-time 30 -o "$wd/payload" "$url" 2>"$wd/dl.err"; then
			rm -rf "$wd" 2>/dev/null
			sbx_json_fail "下载失败：$(head -n 1 "$wd/dl.err" 2>/dev/null || echo 无法连接)"
			exit 1
		fi
		rm -f "$wd/dl.err" 2>/dev/null || true
		src=url
	else
		if ! cat > "$wd/payload" 2>/dev/null; then
			rm -rf "$wd" 2>/dev/null
			sbx_json_fail "读取脚本内容失败"
			exit 1
		fi
	fi
	size=$(wc -c < "$wd/payload" 2>/dev/null | tr -d ' ')
	size=$(sbx_num "$size" 0)
	if [ "$size" -le 0 ]; then
		rm -rf "$wd" 2>/dev/null
		sbx_json_fail "脚本 / 文件内容为空"
		exit 1
	fi
	if [ "$size" -gt "$SBX_MAX_PAYLOAD" ]; then
		rm -rf "$wd" 2>/dev/null
		sbx_json_fail "内容过大（最大 $((SBX_MAX_PAYLOAD / 1048576)) MB）"
		exit 1
	fi
	if head -c 4 "$wd/payload" 2>/dev/null | grep -q 'ELF'; then
		iself=1
	else
		iself=0
		# 文本脚本统一为 LF（Windows 粘贴的 CRLF 会让 shebang / 解释器报错）
		if sed 's/\r$//' "$wd/payload" > "$wd/payload.tmp" 2>/dev/null; then
			mv -f "$wd/payload.tmp" "$wd/payload" 2>/dev/null || rm -f "$wd/payload.tmp" 2>/dev/null
		fi
	fi
	created=$(date +%s)
	{
		echo "NAME=$name"
		echo "MODE=$mode"
		echo "MEM=$mem"
		echo "CPU=$cpu"
		echo "TIMEOUT=$timeout"
		echo "KEEP=$keep"
		echo "KIND=$kind"
		echo "ISELF=$iself"
		echo "SRC=$src"
		echo "CREATED=$created"
	} > "$wd/meta" 2>/dev/null || { rm -rf "$wd" 2>/dev/null; sbx_json_fail "写入沙箱元数据失败"; exit 1; }
	printf '{"ok":true,"id":%s,"name":%s,"state":"queued","status":"running","phase":"等待启动","error":"","net_mode":%s,"mem_mb":%s,"cpu_pct":%s,"timeout_sec":%s,"keep":%s,"timed_out":false,"oom":false,"stopped":false,"converted":false,"kept_as":"","has_rootfs":true,"exit_code":-1,"signal":0,"created_at":%s,"started_at":0,"ended_at":0,"duration_ms":0,"mem_kb":0,"peak_kb":0,"cpu_ms":0,"net_rx":0,"net_tx":0,"ip":"","ns":"","pid":"","conns":[],"conns_total":0,"files":{"added":[],"modified":[],"deleted":[],"added_total":0,"modified_total":0,"deleted_total":0},"log":%s,"log_path":%s}\n' \
		"$(jstr "$id")" "$(jstr "$name")" "$(jstr "$mode")" "$mem" "$cpu" "$timeout" "$(sbx_bool "$keep")" "$created" \
		"$(jstr "/tmp/run/linuxbox/sandbox-$id.log")" "$(jstr "$(sbx_log_path "$id")")" > "$SBX_STATE/sandbox-$id.json" 2>/dev/null
	_self="/usr/sbin/linuxbox"
	if command -v setsid >/dev/null 2>&1; then
		setsid "$_self" sandbox-worker "$id" >/dev/null 2>&1 </dev/null &
	else
		"$_self" sandbox-worker "$id" >/dev/null 2>&1 </dev/null &
	fi
	printf '{"ok":true,"id":%s,"name":%s,"net_mode":%s,"mem_mb":%s,"cpu_pct":%s,"timeout_sec":%s}\n' \
		"$(jstr "$id")" "$(jstr "$name")" "$(jstr "$mode")" "$mem" "$cpu" "$timeout"
}

cmd_sandbox_list() {
	require_root
	local f c out x base_ready=0
	mkdir -p "$SBX_STATE" 2>/dev/null || true
	[ -f "$SBX_BASE/alpine-$SBX_VER/ready" ] && base_ready=1
	out="$SBX_STATE/sandbox.json.tmp.$$"
	{
		printf '{"ok":true,"base_ready":%s,"base_version":%s,"max_active":%s,"items":[' \
			"$(sbx_bool "$base_ready")" "$(jstr "$SBX_VER")" "$SBX_ACTIVE_MAX"
		local first=1
		for f in $(for x in "$SBX_STATE"/sandbox-*.json; do
				[ -f "$x" ] || continue
				c=$(sed -n 's/.*"created_at":\([0-9]*\).*/\1/p' "$x" 2>/dev/null | head -1)
				printf '%s\t%s\n' "${c:-0}" "$x"
			done | sort -rn | cut -f2-); do
			[ -f "$f" ] || continue
			if [ "$first" = "1" ]; then first=0; else printf ','; fi
			printf '\n'
			cat "$f" 2>/dev/null
		done
		printf '\n]}\n'
	} > "$out" 2>/dev/null && mv -f "$out" "$SBX_STATE/sandbox.json" 2>/dev/null || rm -f "$out" 2>/dev/null
	cat "$SBX_STATE/sandbox.json" 2>/dev/null
}

cmd_sandbox_status() {
	local id="$1" j
	sbx_valid_id "$id" || { sbx_json_fail "非法沙箱 ID"; exit 1; }
	j=$(sbx_json_path "$id")
	if [ -f "$j" ]; then cat "$j" 2>/dev/null; else sbx_json_fail "沙箱不存在: $id"; exit 1; fi
}

cmd_sandbox_stop() {
	require_root
	local id="$1" wd pid i
	[ -n "$id" ] || { sbx_json_fail "用法: linuxbox sandbox stop <id>"; exit 1; }
	sbx_valid_id "$id" || { sbx_json_fail "非法沙箱 ID"; exit 1; }
	wd="$SBX_DIR/$id"
	[ -d "$wd" ] || { sbx_json_fail "沙箱不存在: $id"; exit 1; }
	if [ -f "$wd/.done" ]; then
		printf '{"ok":true,"id":%s,"already":true}\n' "$(jstr "$id")"
		return 0
	fi
	touch "$wd/stop" 2>/dev/null || true
	if [ -d "/sys/fs/cgroup/linuxbox/sandbox/$id" ]; then
		echo 1 > "/sys/fs/cgroup/linuxbox/sandbox/$id/cgroup.kill" 2>/dev/null || true
	fi
	i=0
	while [ "$i" -lt 8 ]; do
		[ -f "$wd/.done" ] && break
		sleep 1
		i=$((i + 1))
	done
	if [ ! -f "$wd/.done" ]; then
		pid=$(cat "$wd/worker.pid" 2>/dev/null)
		if [ -n "$pid" ]; then
			kill -TERM "$pid" 2>/dev/null || true
			sleep 1
			kill -KILL "$pid" 2>/dev/null || true
		fi
		sbx_force_cleanup "$id"
		j="$SBX_STATE/sandbox-$id.json"
		[ -f "$j" ] && sed -i 's/"state":"[a-z]*"/"state":"done"/; s/"status":"running"/"status":"stopped"/; s/"stopped":false/"stopped":true/' "$j" 2>/dev/null || true
	fi
	printf '{"ok":true,"id":%s}\n' "$(jstr "$id")"
}

cmd_sandbox_rm() {
	require_root
	local id="$1" wd pid i
	[ -n "$id" ] || { sbx_json_fail "用法: linuxbox sandbox rm <id>"; exit 1; }
	sbx_valid_id "$id" || { sbx_json_fail "非法沙箱 ID"; exit 1; }
	wd="$SBX_DIR/$id"
	if [ ! -d "$wd" ] && [ ! -f "$SBX_STATE/sandbox-$id.json" ]; then
		sbx_json_fail "沙箱不存在: $id"
		exit 1
	fi
	if [ -d "$wd" ] && [ ! -f "$wd/.done" ]; then
		touch "$wd/stop" 2>/dev/null || true
		if [ -d "/sys/fs/cgroup/linuxbox/sandbox/$id" ]; then
			echo 1 > "/sys/fs/cgroup/linuxbox/sandbox/$id/cgroup.kill" 2>/dev/null || true
		fi
		i=0
		while [ "$i" -lt 6 ]; do
			[ -f "$wd/.done" ] && break
			sleep 1
			i=$((i + 1))
		done
		if [ ! -f "$wd/.done" ]; then
			pid=$(cat "$wd/worker.pid" 2>/dev/null)
			[ -n "$pid" ] && kill -KILL "$pid" 2>/dev/null || true
		fi
	fi
	sbx_force_cleanup "$id"
	rm -rf "$wd" "$SBX_STATE/sandbox-$id.json" "$SBX_STATE/sandbox-$id.log" "$SBX_STATE/sandbox-$id.worker.log" 2>/dev/null || true
	rmdir /sys/fs/cgroup/linuxbox/sandbox 2>/dev/null || true
	printf '{"ok":true,"id":%s}\n' "$(jstr "$id")"
}

sbx_keep_patch_json() {
	local j="$SBX_STATE/sandbox-$1.json"
	[ -f "$j" ] || return 0
	sed -i "s/\"converted\":false/\"converted\":true/; s/\"kept_as\":\"\"/\"kept_as\":\"$2\"/; s/\"has_rootfs\":true/\"has_rootfs\":false/" "$j" 2>/dev/null || true
}

cmd_sandbox_keep() {
	require_root
	local id="$1" nm="$2" wd nid dd out rc
	[ -n "$id" ] || { sbx_json_fail "用法: linuxbox sandbox keep <id> [名称]"; exit 1; }
	sbx_valid_id "$id" || { sbx_json_fail "非法沙箱 ID"; exit 1; }
	wd="$SBX_DIR/$id"
	[ -d "$wd" ] || { sbx_json_fail "沙箱不存在: $id"; exit 1; }
	if [ ! -x "$wd/rootfs/bin/sh" ]; then
		if [ -f "$wd/kept_as" ]; then
			sbx_json_fail "该沙箱已保留为子系统：$(head -1 "$wd/kept_as" 2>/dev/null)"
		else
			sbx_json_fail "沙箱环境已销毁（启动时未开启“退出后保留”），无法保留为子系统"
		fi
		exit 1
	fi
	if [ -z "$nm" ] && [ -f "$wd/kept_as" ]; then
		sbx_json_fail "该沙箱已保留为子系统：$(head -1 "$wd/kept_as" 2>/dev/null)"
		exit 1
	fi
	[ -n "$nm" ] || nm="$id"
	nm=$(printf '%s' "$nm" | tr -d '\000-\037')
	sub_name_ok "$nm" || nm="$id"
	if [ "${#nm}" -gt 16 ]; then nm="$id"; fi
	if sub_rows | awk -F'|' -v w="$nm" '$2 == w { f = 1 } END { exit !f }'; then
		nm="$id"
	fi
	# 新建子系统配置（子 shell 执行：失败不影响本脚本流程）
	out=$( cmd_add "$nm" json 2>&1 )
	rc=$?
	if [ "$rc" != "0" ] || [ -z "$out" ]; then
		sbx_json_fail "创建子系统失败：$(printf '%s' "$out" | tail -n 1)"
		exit 1
	fi
	nid=$(printf '%s' "$out" | sed -n 's/.*"id": *"\([^"]*\)".*/\1/p' | head -1)
	if [ -z "$nid" ] && [ -f "$SBX_STATE/add.json" ]; then
		nid=$(sed -n 's/.*"id": *"\([^"]*\)".*/\1/p' "$SBX_STATE/add.json" 2>/dev/null | head -1)
	fi
	if [ -z "$nid" ]; then
		sbx_json_fail "无法解析新子系统 ID"
		exit 1
	fi
	dd="$(cfg data_dir /opt/linuxbox)/$nid"
	uci set "linuxbox.sub_$nid.data_dir=$dd" 2>/dev/null || true
	uci set "linuxbox.sub_$nid.os=alpine" 2>/dev/null || true
	uci set "linuxbox.sub_$nid.ver=$SBX_VER" 2>/dev/null || true
	uci set "linuxbox.sub_$nid.family=alpine" 2>/dev/null || true
	uci set "linuxbox.sub_$nid.enabled=0" 2>/dev/null || true
	uci commit linuxbox 2>/dev/null || true
	mkdir -p "$dd" 2>/dev/null
	cat > "$wd/tar.excl" 2>/dev/null <<'EOF'
./proc
./sys
./dev
./run
./tmp
EOF
	rm -rf "$dd/rootfs" 2>/dev/null
	mkdir -p "$dd/rootfs" 2>/dev/null
	if ! ( cd "$wd/rootfs" 2>/dev/null && tar -cf - -X "$wd/tar.excl" . 2>/dev/null ) | ( cd "$dd/rootfs" 2>/dev/null && tar -xf - 2>/dev/null ) || [ ! -x "$dd/rootfs/bin/sh" ]; then
		rm -rf "$dd" 2>/dev/null
		uci -q delete "linuxbox.sub_$nid" 2>/dev/null || true
		uci commit linuxbox 2>/dev/null || true
		rm -f "$wd/tar.excl" 2>/dev/null || true
		sbx_json_fail "复制沙箱 rootfs 失败（磁盘空间不足？）"
		exit 1
	fi
	rm -f "$wd/tar.excl" 2>/dev/null || true
	echo "$nid" > "$wd/kept_as" 2>/dev/null || true
	if [ -f "$wd/.done" ]; then
		rm -rf "$wd/rootfs" "$wd/base.list" "$wd/final.list" "$wd/diff.tsv" "$wd/net" 2>/dev/null || true
	fi
	sbx_keep_patch_json "$id" "$nid"
	printf '{"ok":true,"id":%s,"sub_id":%s,"name":%s,"data_dir":%s}\n' "$(jstr "$id")" "$(jstr "$nid")" "$(jstr "$nm")" "$(jstr "$dd")"
}

cmd_sandbox() {
	local sub="${1:-}"
	[ "$#" -gt 0 ] && shift
	case "$sub" in
		run) cmd_sandbox_run "$@" ;;
		list|ls) cmd_sandbox_list "$@" ;;
		stop) cmd_sandbox_stop "$@" ;;
		keep) cmd_sandbox_keep "$@" ;;
		rm|delete) cmd_sandbox_rm "$@" ;;
		status) cmd_sandbox_status "$@" ;;
		help|''|--help|-h) sbx_usage ;;
		*) err "未知 sandbox 子命令: $sub"; sbx_usage; exit 1 ;;
	esac
}
