#!/bin/sh
# LinuxBox 存储：数据卷（宿主目录 bind mount 进子系统）与容量统计 / 清理
# 由 /usr/sbin/linuxbox 引入（STORAGE_SH），供 CLI 与页面 CGI（lbx-storage）调用
#
# 数据卷配置（UCI，位于 /etc/config/linuxbox）：
#   config volume 'vol_ab12cd'
#       option name 'share'
#       option src '/mnt/mmcblk0p6/share'      # 宿主目录（允许数据目录 / 真实挂载盘）
#       option dst '/mnt/share/share'          # 子系统内路径（仅允许 /mnt /media /srv /data /home /share /workspace /opt 下）
#       option mode 'rw'                       # rw | ro
#       option subs '*'                        # * = 全部子系统（含以后新增）；或逗号分隔的子系统 ID
#       option enabled '1'
#
# 挂载生命周期：子系统 start → mount_rootfs 末尾按配置挂载；stop → unmount_rootfs 开头卸载；
# 运行中新增/修改/删除数据卷 → lbx_vol_sync_running 立即对运行中的子系统同步（无需重启）。
# 状态文件：<子系统 STATE_DIR>/vol.mounts（每行 dst|src|mode，只记录本进程实际挂载的项，停止时按此卸载）。

VOL_CACHE_DEFS="
var/cache/apt/archives|APT 安装包缓存
var/lib/apt/lists|APT 索引缓存
var/cache/apk|apk 缓存
var/cache/dnf|DNF 缓存
var/cache/libdnf5|DNF5 缓存
var/cache/yum|YUM 缓存
var/cache/pacman/pkg|pacman 包缓存
var/cache/zypp|zypper 缓存
var/cache/zypper|zypper 缓存
var/cache/xbps|XBPS 缓存
"

# ---------- JSON 小工具 ----------
lbx_vol_fail() {
	printf '{"ok":false,"error":%s}\n' "$(jstr "$1")"
	return 1
}

# ---------- 数据卷：校验 ----------
lbx_vol_id_ok() {
	local i="${1#vol_}"
	[ "$i" != "$1" ] || return 1
	[ "${#i}" -ge 4 ] && [ "${#i}" -le 12 ] || return 1
	case "$i" in *[!a-z0-9]*) return 1 ;; esac
	return 0
}

# 名称：允许字母数字、中文等非 ASCII 字符、空格与 _ . -；禁止控制字符与其它 ASCII 标点
lbx_vol_name_ok() {
	local n="$1" t
	[ -n "$n" ] || return 1
	[ "${#n}" -le 48 ] || return 1
	case "$n" in *'|'*) return 1 ;; esac
	t=$(printf '%s' "$n" | LC_ALL=C tr -d 'A-Za-z0-9_. -')
	[ -z "$t" ] && return 0
	printf '%s' "$t" | LC_ALL=C grep -q '[[:cntrl:][:punct:]]' && return 1
	return 0
}

# 宿主源目录是否在允许的数据范围（禁止系统/运行时目录；允许常见数据目录与真实文件系统挂载点）
lbx_vol_src_ok() {
	local rp="$1" mnt fs rest
	[ -n "$rp" ] && [ "$rp" != "/" ] || return 1
	case "$rp" in
		/tmp|/tmp/*|/etc|/etc/*|/bin|/bin/*|/sbin|/sbin/*|/lib|/lib/*|/lib64|/lib64/*|/var|/var/*|/root|/root/*|/www|/www/*|/rom|/rom/*|/overlay|/overlay/*|/proc|/proc/*|/sys|/sys/*|/dev|/dev/*|/run|/run/*|/boot|/boot/*|/init|/sbin) return 1 ;;
	esac
	case "$rp" in
		/usr|/usr/*)
			case "$rp" in /usr/local|/usr/local/*) ;; *) return 1 ;; esac ;;
	esac
	case "$rp" in
		/mnt|/mnt/*|/media|/media/*|/srv|/srv/*|/opt|/opt/*|/usr/local|/usr/local/*|/data|/data/*|/share|/share/*|/vol1|/vol1/*|/volume1|/volume1/*) return 0 ;;
	esac
	if [ -r /proc/mounts ]; then
		while read -r mnt fs rest; do
			case "$fs" in
				ext2|ext3|ext4|xfs|btrfs|f2fs|vfat|exfat|ntfs|ntfs3|fuseblk|nfs|nfs4|cifs|smb3|smbfs) ;;
				*) continue ;;
			esac
			[ "$mnt" != "/" ] || continue
			mnt=$(printf '%s' "$mnt" | sed 's/\\040/ /g')
			case "$rp" in "$mnt"|"$mnt"/*) return 0 ;; esac
		done < /proc/mounts
	fi
	return 1
}

# 解析并准备源目录：成功输出规范化绝对路径；不存在时仅在常见数据根目录下自动创建
lbx_vol_src_prepare() {
	local raw="$1" rp parent bn prp
	[ -n "$raw" ] || { echo "源目录不能为空"; return 1; }
	case "$raw" in /*) ;; *) echo "源目录必须是绝对路径（如 /mnt/sda1/share）"; return 1 ;; esac
	case "$raw" in *'|'*|*'\\'*|*'	'*|*'
'*) echo "源目录不能包含 |、反斜杠、制表符或换行"; return 1 ;; esac
	case "/$raw/" in *'/../'*|*'/./'*) echo "源目录不能包含 . 或 .. 路径段"; return 1 ;; esac
	while [ "$raw" != "/" ] && [ "${raw%/}" != "$raw" ]; do raw="${raw%/}"; done
	[ "$raw" != "/" ] || { echo "不能使用根目录"; return 1; }
	if [ -e "$raw" ] || [ -L "$raw" ]; then
		[ -d "$raw" ] || { echo "源路径不是目录: $raw"; return 1; }
		rp=$(readlink -f "$raw" 2>/dev/null) || { echo "无法解析源目录: $raw"; return 1; }
		[ -n "$rp" ] || { echo "无法解析源目录: $raw"; return 1; }
		lbx_vol_src_ok "$rp" || { echo "源目录不在允许的数据范围（仅支持 /mnt、/media、/srv、/opt、/usr/local、/data、/share 等数据目录或真实挂载盘）: $raw"; return 1; }
		printf '%s' "$rp"
		return 0
	fi
	parent=$(dirname "$raw"); bn=$(basename "$raw")
	[ -n "$bn" ] && [ "$bn" != "." ] && [ "$bn" != ".." ] || { echo "非法源目录名"; return 1; }
	[ -d "$parent" ] || { echo "源目录的上级目录不存在: $parent"; return 1; }
	prp=$(readlink -f "$parent" 2>/dev/null) || { echo "无法解析上级目录: $parent"; return 1; }
	case "$prp" in
		/mnt|/mnt/*|/media|/media/*|/srv|/srv/*|/opt|/opt/*|/usr/local|/usr/local/*|/data|/data/*|/share|/share/*) ;;
		*) echo "目录不存在，且不在可自动创建的范围（/mnt、/media、/srv、/opt、/usr/local、/data、/share）: $raw"; return 1 ;;
	esac
	mkdir -p "$prp/$bn" 2>/dev/null || { echo "无法创建源目录: $prp/$bn"; return 1; }
	rp=$(readlink -f "$prp/$bn" 2>/dev/null) || { echo "无法解析源目录: $raw"; return 1; }
	[ -d "$rp" ] && lbx_vol_src_ok "$rp" || { echo "源目录不在允许的数据范围: $raw"; return 1; }
	printf '%s' "$rp"
}

# 子系统内目标路径规范化：绝对路径，纯 ASCII 安全字符，必须落在非系统目录下
lbx_vol_dst_norm() {
	local d="$1" out="" OLDIFS seg
	[ -n "$d" ] || return 1
	case "$d" in /*) ;; *) return 1 ;; esac
	case "$d" in *'|'*|*'\\'*) return 1 ;; esac
	OLDIFS=$IFS; IFS='/'
	for seg in $d; do
		[ -n "$seg" ] || continue
		if [ "$seg" = "." ] || [ "$seg" = ".." ]; then IFS=$OLDIFS; return 1; fi
		case "$seg" in *[!A-Za-z0-9._@-]*) IFS=$OLDIFS; return 1 ;; esac
		out="$out/$seg"
	done
	IFS=$OLDIFS
	[ -n "$out" ] || return 1
	case "$out" in
		/mnt/*|/media/*|/srv/*|/data/*|/home/*|/share/*|/workspace/*|/opt/*) ;;
		*) return 1 ;;
	esac
	printf '%s' "$out"
}

# 目标子系统列表规范化：* / all → *；否则逗号分隔的现存子系统 ID（不存在的会被拒绝）
lbx_vol_subs_norm() {
	local raw="$1" out="" id OLDIFS
	if [ "$raw" = "*" ] || [ "$raw" = "all" ]; then printf '*'; return 0; fi
	[ -n "$raw" ] || return 1
	case "$raw" in *[!A-Za-z0-9_,-]*) return 1 ;; esac
	OLDIFS=$IFS; IFS=','
	for id in $raw; do
		[ -n "$id" ] || continue
		if ! sub_rows | awk -F'|' -v id="$id" '{ r=$1; if (r == "main") r="linuxbox"; else sub(/^sub_/, "", r); if (r == id) f=1 } END { exit !f }'; then
			IFS=$OLDIFS; return 1
		fi
		case ",$out," in *",$id,"*) ;; *) out="${out:+$out,}$id" ;; esac
	done
	IFS=$OLDIFS
	[ -n "$out" ] || return 1
	printf '%s' "$out"
}

# 两串子系统列表是否有交集（* 表示全部）
lbx_vol_subs_overlap() {
	local a="$1" b="$2" t OLDIFS
	if [ "$a" = "*" ] || [ "$b" = "*" ]; then return 0; fi
	OLDIFS=$IFS; IFS=','
	for t in $a; do
		case ",$b," in *",$t,"*) IFS=$OLDIFS; return 0 ;; esac
	done
	IFS=$OLDIFS
	return 1
}

lbx_vol_subs_match() { # subs 当前子系统ID
	if [ "$1" = "*" ]; then return 0; fi
	case ",$1," in *",$2,"*) return 0 ;; esac
	return 1
}

# 删除子系统后清理数据卷引用：从 subs 列表移除该 ID；若剩余为空则删除该卷配置（源目录保留）
lbx_vol_drop_sub() {
	local sid="$1" line id nm src dst mode subs en t new OLDIFS
	[ -n "$sid" ] || return 0
	lbx_vol_rows 2>/dev/null | while IFS='|' read -r id nm src dst mode subs en; do
		case "$subs" in
			""|"*"|all) continue ;;
		esac
		case ",$subs," in
			*",$sid,"*) ;;
			*) continue ;;
		esac
		new=""
		OLDIFS=$IFS; IFS=','
		for t in $subs; do
			[ -n "$t" ] && [ "$t" != "$sid" ] || continue
			new="${new:+$new,}$t"
		done
		IFS=$OLDIFS
		if [ -n "$new" ]; then
			uci -q set "linuxbox.$id.subs=$new" 2>/dev/null || true
			log "volume $id: subs 移除已删除子系统 $sid（剩余 $new）"
		else
			uci -q delete "linuxbox.$id" 2>/dev/null || true
			log "volume $id: 仅指向已删除子系统 $sid，配置已移除（源目录 $src 保留）"
		fi
	done
	uci -q commit linuxbox 2>/dev/null || true
	return 0
}

# 读取数据卷配置：每行 id|name|src|dst|mode|subs|enabled
lbx_vol_rows() {
	uci -q show linuxbox 2>/dev/null | awk -F= -v Q="'" '
		function unq(v) { gsub(Q, "", v); return v }
		$1 ~ /^linuxbox\.vol_[^.]+$/ {
			if (unq($2) == "volume") { id = $1; sub(/^linuxbox\./, "", id); order[++n] = id }
			next
		}
		$1 ~ /^linuxbox\.vol_[^.]+\./ {
			k = $1; sub(/^linuxbox\.vol_/, "", k); p = index(k, "."); id = "vol_" substr(k, 1, p - 1); opt = substr(k, p + 1)
			optv[id, opt] = unq(substr($0, index($0, "=") + 1)); next
		}
		END {
			for (i = 1; i <= n; i++) {
				id = order[i]; if (id == "") continue
				if (id !~ /^vol_[a-z0-9]{4,12}$/) continue
				nm = optv[id, "name"]; if (nm == "") nm = id
				src = optv[id, "src"]; dst = optv[id, "dst"]
				mode = optv[id, "mode"]; if (mode != "ro") mode = "rw"
				subs = optv[id, "subs"]; if (subs == "") subs = "*"
				en = optv[id, "enabled"]; if (en == "") en = "1"
				printf "%s|%s|%s|%s|%s|%s|%s\n", id, nm, src, dst, mode, subs, en
			}
		}'
}

lbx_vol_new_id() {
	local h i=0
	while [ "$i" -lt 12 ]; do
		h=$(hexdump -n 3 -e '3/1 "%02x"' /dev/urandom 2>/dev/null | tr -cd 'a-f0-9')
		[ "${#h}" -ge 4 ] || h=$(printf '%x' "$(( ( $$ * 1103515245 + $(date +%s) ) & 16777215 ))")
		h=$(printf '%s' "$h" | cut -c1-6)
		[ "${#h}" -ge 4 ] || { i=$((i + 1)); continue; }
		if [ -z "$(uci -q get "linuxbox.vol_$h" 2>/dev/null)" ]; then
			printf 'vol_%s' "$h"
			return 0
		fi
		i=$((i + 1))
	done
	return 1
}

# 目标路径冲突：同 dst 且子系统有交集 → 输出占用它的数据卷名称
lbx_vol_conflict_dst() {
	local self="$1" dst="$2" subs="$3" id nm src d m s en
	while IFS='|' read -r id nm src d m s en; do
		[ -n "$id" ] || continue
		[ "$id" != "$self" ] || continue
		[ "$d" = "$dst" ] || continue
		if lbx_vol_subs_overlap "$subs" "$s"; then printf '%s' "$nm"; return 0; fi
	done <<EOF_VOLROWS
$(lbx_vol_rows)
EOF_VOLROWS
	return 1
}

# 校验当前 VOL_* 全局变量并规范化。失败输出 JSON 并返回 1
lbx_vol_validate() {
	local d _nc _c id nm src rest
	VOL_NAME=$(printf '%s' "$VOL_NAME" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')
	lbx_vol_name_ok "$VOL_NAME" || { lbx_vol_fail "名称不合法（不能为空，最长 48 字节，不能包含 / \\ | 引号等特殊符号）"; return 1; }
	d=$(lbx_vol_src_prepare "$VOL_SRC") || { lbx_vol_fail "$d"; return 1; }
	VOL_SRC="$d"
	case "$VOL_MODE" in
		ro) VOL_MODE=ro ;;
		rw|"") VOL_MODE=rw ;;
		*) lbx_vol_fail "访问模式只能是 rw（读写）或 ro（只读）"; return 1 ;;
	esac
	d=$(lbx_vol_subs_norm "$VOL_SUBS") || { lbx_vol_fail "请至少选择一个有效的目标子系统"; return 1; }
	VOL_SUBS="$d"
	if [ -z "$VOL_DST" ]; then
		d=$(printf '%s' "$VOL_NAME" | tr 'A-Z' 'a-z' | tr -cd 'a-z0-9_-' | cut -c1-24)
		[ -n "$d" ] || d="${VOL_ID#vol_}"
		VOL_DST="/mnt/share/$d"
	fi
	d=$(lbx_vol_dst_norm "$VOL_DST") || { lbx_vol_fail "目标路径不合法：需为 /mnt、/media、/srv、/data、/home、/share、/workspace、/opt 下的子路径（如 /mnt/share/data），仅允许字母数字与 . _ - @"; return 1; }
	VOL_DST="$d"
	case "$VOL_ENABLED" in
		0|false|no|off|disabled) VOL_ENABLED=0 ;;
		*) VOL_ENABLED=1 ;;
	esac
	_nc=""
	while IFS='|' read -r id nm src rest; do
		[ -n "$id" ] || continue
		[ "$id" != "$VOL_ID" ] || continue
		if [ "$nm" = "$VOL_NAME" ]; then _nc="$id"; break; fi
	done <<EOF_VOLROWS
$(lbx_vol_rows)
EOF_VOLROWS
	[ -z "$_nc" ] || { lbx_vol_fail "已有同名数据卷「$VOL_NAME」"; return 1; }
	_c=$(lbx_vol_conflict_dst "$VOL_ID" "$VOL_DST" "$VOL_SUBS")
	[ -z "$_c" ] || { lbx_vol_fail "目标路径 $VOL_DST 已被数据卷「$_c」用于相同的子系统"; return 1; }
	return 0
}

# ---------- 数据卷：挂载 / 卸载 / 同步 ----------
lbx_vol_mount_one() { # dst src mode
	local dst="$1" src="$2" mode="$3" mp
	mp="$ROOTFS$dst"
	mkdir -p "$mp" 2>/dev/null || return 1
	mount --bind "$src" "$mp" 2>/dev/null || return 1
	if [ "$mode" = "ro" ]; then
		if ! mount -o remount,ro,bind "$mp" 2>/dev/null; then
			umount "$mp" 2>/dev/null || umount -l "$mp" 2>/dev/null || true
			return 1
		fi
	fi
	return 0
}

# 当前子系统期望的数据卷挂载：输出 dst|src|mode（按 dst 路径长度升序，父目录先挂）
lbx_vol_desired() {
	local id nm src dst mode subs en
	lbx_vol_rows | while IFS='|' read -r id nm src dst mode subs en; do
		[ "$en" = "1" ] || continue
		lbx_vol_subs_match "$subs" "$SUB_ID" || continue
		[ -n "$src" ] && [ -n "$dst" ] || continue
		[ -d "$src" ] || { log "volume $id: 源目录不存在 $src"; continue; }
		printf '%s|%s|%s\n' "$dst" "$src" "$mode"
	done | awk -F'|' '{ print length($1) "\t" $0 }' | sort -n | cut -f2-
}

# 卸载本子系统全部数据卷挂载（按路径深度倒序），删除状态文件
lbx_vol_unmount_all() {
	local sf dst src mode
	sf="$STATE_DIR/vol.mounts"
	[ -f "$sf" ] || return 0
	awk -F'|' '{ print length($1) "\t" $0 }' "$sf" 2>/dev/null | sort -rn | cut -f2- | while IFS='|' read -r dst src mode; do
		[ -n "$dst" ] || continue
		umount "$ROOTFS$dst" 2>/dev/null || umount -l "$ROOTFS$dst" 2>/dev/null || true
	done
	rm -f "$sf"
	return 0
}

# 将当前子系统的数据卷挂载同步为配置期望状态（增量：卸载不再需要的，挂载新增/变更的）
lbx_vol_reconcile() {
	local sf des cur dst src mode
	[ -n "$ROOTFS" ] && [ -d "$ROOTFS" ] || return 0
	sf="$STATE_DIR/vol.mounts"
	des="$STATE_DIR/.vol.des.$$"
	cur="$STATE_DIR/.vol.cur.$$"
	lbx_vol_desired > "$des" 2>/dev/null || : > "$des"
	if [ -f "$sf" ]; then cp -f "$sf" "$cur" 2>/dev/null || : > "$cur"; else : > "$cur"; fi
	# 1) 卸载已不需要或已变更的旧挂载（深目录优先）
	awk -F'|' '{ print length($1) "\t" $0 }' "$cur" 2>/dev/null | sort -rn | cut -f2- | while IFS='|' read -r dst src mode; do
		[ -n "$dst" ] || continue
		grep -Fqx "$dst|$src|$mode" "$des" 2>/dev/null && continue
		umount "$ROOTFS$dst" 2>/dev/null || umount -l "$ROOTFS$dst" 2>/dev/null || true
	done
	# 2) 挂载新增项（浅目录优先），并写入新的状态文件
	: > "$sf.new.$$"
	awk -F'|' '{ print length($1) "\t" $0 }' "$des" 2>/dev/null | sort -n | cut -f2- | while IFS='|' read -r dst src mode; do
		[ -n "$dst" ] || continue
		if grep -Fqx "$dst|$src|$mode" "$cur" 2>/dev/null; then
			printf '%s|%s|%s\n' "$dst" "$src" "$mode" >> "$sf.new.$$"
			continue
		fi
		if lbx_vol_mount_one "$dst" "$src" "$mode"; then
			printf '%s|%s|%s\n' "$dst" "$src" "$mode" >> "$sf.new.$$"
			log "volume mounted: sub=$SUB_ID src=$src -> dst=$dst ($mode)"
		else
			log "volume mount failed: sub=$SUB_ID src=$src -> dst=$dst ($mode)"
		fi
	done
	if mv -f "$sf.new.$$" "$sf" 2>/dev/null; then :; else rm -f "$sf.new.$$" 2>/dev/null || true; fi
	rm -f "$des" "$cur"
	return 0
}

# 对全部正在运行的子系统立即同步数据卷（每个子系统在子 shell 中定位，避免污染当前全局）
lbx_vol_sync_running() {
	local line rid
	sub_rows | while IFS= read -r line; do
		[ -n "$line" ] || continue
		rid=${line%%|*}
		if [ "$rid" = "main" ]; then rid="linuxbox"; else rid="${rid#sub_}"; fi
		(
			sub_locate "$rid" >/dev/null 2>&1 || exit 0
			is_running || exit 0
			lbx_vol_reconcile >/dev/null 2>&1 || true
		)
	done
	return 0
}

# ---------- 数据卷：CLI / JSON ----------
lbx_vol_json() {
	local id nm src dst mode subs en first=1 sx
	printf '['
	while IFS='|' read -r id nm src dst mode subs en; do
		[ -n "$id" ] || continue
		[ "$first" = 1 ] || printf ','
		first=0
		if [ -d "$src" ]; then sx=true; else sx=false; fi
		printf '\n  {"id":%s,"name":%s,"src":%s,"dst":%s,"mode":%s,"ro":%s,"subs":%s,"enabled":%s,"src_exists":%s}' \
			"$(jstr "$id")" "$(jstr "$nm")" "$(jstr "$src")" "$(jstr "$dst")" "$(jstr "$mode")" \
			"$([ "$mode" = "ro" ] && printf true || printf false)" "$(jstr "$subs")" \
			"$([ "$en" = "1" ] && printf true || printf false)" "$sx"
	done <<EOF_VOLROWS
$(lbx_vol_rows)
EOF_VOLROWS
	[ "$first" = 1 ] || printf '\n'
	printf ']'
}

lbx_vol_subs_json() {
	sub_rows | awk -F'|' '
		BEGIN { first = 1; printf "[" }
		{
			id = $1; if (id == "main") id = "linuxbox"; else sub(/^sub_/, "", id)
			if (!first) printf ","; first = 0
			nm = $2; gsub(/\\/, "\\\\", nm); gsub(/"/, "\\\"", nm)
			printf "{\"id\":\"%s\",\"name\":\"%s\"}", id, nm
		}
		END { printf "]" }'
}

lbx_vol_parse_opts() {
	VOL_NAME=""; VOL_SRC=""; VOL_DST=""; VOL_MODE="rw"; VOL_SUBS=""; VOL_ENABLED="1"
	VOL_G_NAME=0; VOL_G_SRC=0; VOL_G_DST=0; VOL_G_MODE=0; VOL_G_SUBS=0; VOL_G_ENABLED=0
	while [ "$#" -gt 0 ]; do
		case "$1" in
			--name) if [ "$#" -ge 2 ]; then VOL_NAME="$2"; VOL_G_NAME=1; shift 2; else shift; fi ;;
			--src) if [ "$#" -ge 2 ]; then VOL_SRC="$2"; VOL_G_SRC=1; shift 2; else shift; fi ;;
			--dst) if [ "$#" -ge 2 ]; then VOL_DST="$2"; VOL_G_DST=1; shift 2; else shift; fi ;;
			--mode) if [ "$#" -ge 2 ]; then VOL_MODE="$2"; VOL_G_MODE=1; shift 2; else shift; fi ;;
			--subs) if [ "$#" -ge 2 ]; then VOL_SUBS="$2"; VOL_G_SUBS=1; shift 2; else shift; fi ;;
			--enabled) if [ "$#" -ge 2 ]; then VOL_ENABLED="$2"; VOL_G_ENABLED=1; shift 2; else shift; fi ;;
			*) shift ;;
		esac
	done
}

lbx_vol_save_uci() {
	uci set "linuxbox.$VOL_ID=volume" 2>/dev/null || return 1
	uci set "linuxbox.$VOL_ID.name=$VOL_NAME" 2>/dev/null
	uci set "linuxbox.$VOL_ID.src=$VOL_SRC" 2>/dev/null
	uci set "linuxbox.$VOL_ID.dst=$VOL_DST" 2>/dev/null
	uci set "linuxbox.$VOL_ID.mode=$VOL_MODE" 2>/dev/null
	uci set "linuxbox.$VOL_ID.subs=$VOL_SUBS" 2>/dev/null
	uci set "linuxbox.$VOL_ID.enabled=$VOL_ENABLED" 2>/dev/null
	uci commit linuxbox 2>/dev/null || true
	return 0
}

lbx_vol_out_ok() {
	printf '{"ok":true,"id":%s,"name":%s,"src":%s,"dst":%s,"mode":%s,"ro":%s,"subs":%s,"enabled":%s}\n' \
		"$(jstr "$VOL_ID")" "$(jstr "$VOL_NAME")" "$(jstr "$VOL_SRC")" "$(jstr "$VOL_DST")" "$(jstr "$VOL_MODE")" \
		"$([ "$VOL_MODE" = "ro" ] && printf true || printf false)" "$(jstr "$VOL_SUBS")" \
		"$([ "$VOL_ENABLED" = "1" ] && printf true || printf false)"
}

cmd_volume_list() {
	printf '{"ok":true,"volumes":%s,"subs":%s}\n' "$(lbx_vol_json)" "$(lbx_vol_subs_json)"
}

cmd_volume_add() {
	require_root
	lbx_vol_parse_opts "$@"
	VOL_ID=$(lbx_vol_new_id) || { lbx_vol_fail "无法生成数据卷 ID"; return 1; }
	lbx_vol_validate || return 1
	lbx_vol_save_uci || { lbx_vol_fail "无法写入配置"; return 1; }
	log "volume add: $VOL_ID $VOL_NAME $VOL_SRC -> $VOL_DST ($VOL_MODE, subs=$VOL_SUBS, enabled=$VOL_ENABLED)"
	lbx_vol_sync_running >/dev/null 2>&1 || true
	lbx_vol_out_ok
}

cmd_volume_set() {
	require_root
	local id="${1:-}"
	[ -n "$id" ] && shift
	lbx_vol_id_ok "$id" || { lbx_vol_fail "非法数据卷 ID"; return 1; }
	[ -n "$(uci -q get "linuxbox.$id" 2>/dev/null)" ] || { lbx_vol_fail "数据卷不存在: $id"; return 1; }
	# 部分更新：未传入的字段沿用现有配置
	local cur_nm="" cur_src="" cur_dst="" cur_mode="rw" cur_subs="*" cur_en="1" rid rnm rsrc rdst rmode rsubs ren
	while IFS='|' read -r rid rnm rsrc rdst rmode rsubs ren; do
		[ "$rid" = "$id" ] || continue
		cur_nm="$rnm"; cur_src="$rsrc"; cur_dst="$rdst"; cur_mode="$rmode"; cur_subs="$rsubs"; cur_en="$ren"
		break
	done <<EOF_CURVOL
$(lbx_vol_rows)
EOF_CURVOL
	lbx_vol_parse_opts "$@"
	[ "$VOL_G_NAME" = 1 ] || VOL_NAME="$cur_nm"
	[ "$VOL_G_SRC" = 1 ] || VOL_SRC="$cur_src"
	[ "$VOL_G_DST" = 1 ] || VOL_DST="$cur_dst"
	[ "$VOL_G_MODE" = 1 ] || VOL_MODE="$cur_mode"
	[ "$VOL_G_SUBS" = 1 ] || VOL_SUBS="$cur_subs"
	[ "$VOL_G_ENABLED" = 1 ] || VOL_ENABLED="$cur_en"
	VOL_ID="$id"
	lbx_vol_validate || return 1
	lbx_vol_save_uci || { lbx_vol_fail "无法写入配置"; return 1; }
	log "volume set: $VOL_ID $VOL_NAME $VOL_SRC -> $VOL_DST ($VOL_MODE, subs=$VOL_SUBS, enabled=$VOL_ENABLED)"
	lbx_vol_sync_running >/dev/null 2>&1 || true
	lbx_vol_out_ok
}

cmd_volume_rm() {
	require_root
	local id="${1:-}"
	lbx_vol_id_ok "$id" || { lbx_vol_fail "非法数据卷 ID"; return 1; }
	[ -n "$(uci -q get "linuxbox.$id" 2>/dev/null)" ] || { lbx_vol_fail "数据卷不存在: $id"; return 1; }
	# 先移除配置，再同步运行中的子系统（状态文件中不再期望 → 立即卸载；源目录与文件不受影响）
	uci -q delete "linuxbox.$id" 2>/dev/null
	uci commit linuxbox 2>/dev/null || true
	lbx_vol_sync_running >/dev/null 2>&1 || true
	log "volume rm: $id"
	printf '{"ok":true,"id":%s}\n' "$(jstr "$id")"
}

# ---------- 容量统计 ----------
# 计算目录占用（KB），跳过其下挂载点（proc/sys/dev、运行中的数据卷等）
_lbx_du_walk() {
	local d="$1" node total=0 kb
	for node in "$d"/* "$d"/.[!.]* "$d"/..?*; do
		[ -e "$node" ] || [ -L "$node" ] || continue
		local hit=0 anc=0
		case "$DU_EXCL" in *"|$node|"*) hit=1 ;; esac
		if [ "$hit" = 1 ]; then continue; fi
		case "$DU_EXCL" in *"|$node/"*) anc=1 ;; esac
		if [ "$anc" = 1 ] && [ -d "$node" ] && [ ! -L "$node" ]; then
			kb=$(_lbx_du_walk "$node")
		else
			kb=$(du -sk "$node" 2>/dev/null | awk '{print $1}' | head -1)
			kb=$(num "${kb:-0}")
		fi
		total=$((total + kb))
	done
	echo "$total"
}

lbx_du_excl_kb() {
	local root="$1" mp dev fs rest
	DU_EXCL="|"
	if [ -r /proc/mounts ]; then
		while read -r dev mp fs rest; do
			mp=$(printf '%s' "$mp" | sed 's/\\040/ /g')
			case "$mp" in "$root"/*) DU_EXCL="$DU_EXCL$mp|" ;; esac
		done < /proc/mounts
	fi
	_lbx_du_walk "$root"
}

lbx_sub_running_by() { # real_id namespace state_dir
	local ns="$2" sd="$3" hif
	ip netns list 2>/dev/null | awk '{print $1}' | grep -qx "$ns" || return 1
	[ -n "$(sed -n 's/^IP=//p' "$sd/lease" 2>/dev/null | head -1)" ] || return 1
	if [ "$1" = "linuxbox" ]; then
		hif=$(uci -q get linuxbox.main.host_if 2>/dev/null)
		[ -n "$hif" ] || hif="lb-host"
	else
		hif=$(lbx_ifname "$ns" "-h")
	fi
	ip link show dev "$hif" >/dev/null 2>&1 || return 1
	return 0
}

lbx_fmt_mtime() { # epoch
	local s="$1"
	[ "$s" -gt 0 ] 2>/dev/null || { echo ''; return; }
	date -d "@$s" '+%Y-%m-%d %H:%M' 2>/dev/null || echo ''
}

cmd_storage_overview() {
	local rows="$1" bkfile="$2"
	printf '{"ok":true'
	# 数据盘容量
	set -- $(df -Pk "$DATA_DIR" 2>/dev/null | awk 'NR==2 { print $2, $3, $4, $6 }')
	local dt=$(num "${1:-0}") du=$(num "${2:-0}") da=$(num "${3:-0}") dm="${4:-}"
	printf ',"data_dir":%s,"fs":{"total_kb":%s,"used_kb":%s,"avail_kb":%s,"mount":%s}' "$(jstr "$DATA_DIR")" "$dt" "$du" "$da" "$(jstr "$dm")"
	# /tmp 容量（沙箱缓存所在 tmpfs）
	set -- $(df -Pk /tmp 2>/dev/null | awk 'NR==2 { print $2, $3, $4 }')
	printf ',"tmp":{"total_kb":%s,"used_kb":%s,"avail_kb":%s}' "$(num "${1:-0}")" "$(num "${2:-0}")" "$(num "${3:-0}")"
	# 数据卷
	printf ',"volumes":%s' "$(lbx_vol_json)"
	# 子系统占用
	local first=1 id nm dd rest rx sd ns hif run rb inst rootfs rkb bbytes bcnt ckb cjson vjson
	local bpath bf bn sz mt mts cpath clabel cdir ck res
	printf ',"subsystems":['
	rows=$(sub_rows)
	while IFS='|' read -r id nm dd ns rest; do
		[ -n "$id" ] || continue
		if [ "$id" = "main" ]; then rx="linuxbox"; else rx="${id#sub_}"; fi
		sd=$(lbx_state_dir "$rx")
		inst=false; run=false; rkb=0; bbytes=0; bcnt=0; ckb=0; cjson=""; vjson=""
		rootfs="$dd/rootfs"
		if [ -x "$rootfs/bin/sh" ]; then
			inst=true
			lbx_sub_running_by "$rx" "$ns" "$sd" && run=true
			rkb=$(lbx_du_excl_kb "$rootfs")
		fi
		# 备份清单（每个子系统 backups/*.tar.gz|*.tgz）
		if [ -d "$dd/backups" ]; then
			for bf in "$dd"/backups/*; do
				[ -f "$bf" ] || continue
				case "$bf" in *.tar.gz|*.tgz) ;; *) continue ;; esac
				bn="${bf##*/}"
				sz=$(wc -c < "$bf" 2>/dev/null | tr -d ' '); sz=$(num "${sz:-0}")
				mt=$(date -r "$bf" +%s 2>/dev/null); mt=$(num "${mt:-0}")
				mts=$(lbx_fmt_mtime "$mt")
				bbytes=$((bbytes + sz)); bcnt=$((bcnt + 1))
				printf '%s|%s|%s|%s|%s|%s\n' "$rx" "$nm" "$bn" "$sz" "$mt" "$mts" >> "$bkfile"
			done
		fi
		# 包管理器缓存
		if [ "$inst" = true ]; then
			while IFS='|' read -r cpath clabel; do
				[ -n "$cpath" ] || continue
				cdir="$rootfs/$cpath"
				[ -d "$cdir" ] && [ ! -L "$cdir" ] || continue
				[ -n "$(ls -A "$cdir" 2>/dev/null | head -1)" ] || continue
				ck=$(du -sk "$cdir" 2>/dev/null | awk '{ print $1 }' | head -1); ck=$(num "${ck:-0}")
				[ "$ck" -gt 0 ] || continue
				ckb=$((ckb + ck))
				cjson="$cjson${cjson:+,}{\"path\":$(jstr "$cpath"),\"label\":$(jstr "$clabel"),\"kb\":$ck}"
			done <<EOF_CACHE
$VOL_CACHE_DEFS
EOF_CACHE
		fi
		# 本子系统当前已挂载的数据卷目标路径
		if [ -f "$sd/vol.mounts" ]; then
			while IFS='|' read -r cpath res clabel; do
				[ -n "$cpath" ] || continue
				vjson="$vjson${vjson:+,}$(jstr "$cpath")"
			done < "$sd/vol.mounts"
		fi
		[ "$first" = 1 ] || printf ','
		first=0
		printf '\n  {"id":%s,"name":%s,"data_dir":%s,"installed":%s,"running":%s,"rootfs_kb":%s,"backup_kb":%s,"backup_count":%s,"cache_kb":%s,"caches":[%s],"vols":[%s]}' \
			"$(jstr "$rx")" "$(jstr "$nm")" "$(jstr "$dd")" "$inst" "$run" "$rkb" "$((bbytes / 1024))" "$bcnt" "$ckb" "$cjson" "$vjson"
	done <<EOF_SUBS
$rows
EOF_SUBS
	[ "$first" = 1 ] || printf '\n'
	printf ']'
	# 备份列表
	local bfirst=1 bsub bsname bname bsz bm bt btotal=0
	printf ',"backups":['
	if [ -f "$bkfile" ]; then
		while IFS='|' read -r bsub bsname bname bsz bm bt; do
			[ -n "$bname" ] || continue
			[ "$bfirst" = 1 ] || printf ','
			bfirst=0
			printf '{"sub":%s,"sub_name":%s,"name":%s,"size":%s,"mtime":%s,"time":%s}' \
				"$(jstr "$bsub")" "$(jstr "$bsname")" "$(jstr "$bname")" "$(num "$bsz")" "$(num "$bm")" "$(jstr "$bt")"
			btotal=$((btotal + $(num "$bsz")))
		done < "$bkfile"
	fi
	printf '],"backup_total_kb":%s' "$((btotal / 1024))"
	# 沙箱缓存与日志
	local sdir="/tmp/run/linuxbox" base_kb=0 log_kb=0 log_cnt=0 lf lsz
	if [ -d "$sdir/sandbox/base" ]; then
		base_kb=$(du -sk "$sdir/sandbox/base" 2>/dev/null | awk '{ print $1 }' | head -1); base_kb=$(num "${base_kb:-0}")
	fi
	for lf in "$sdir"/sandbox-*.log; do
		[ -f "$lf" ] || continue
		lsz=$(wc -c < "$lf" 2>/dev/null | tr -d ' '); lsz=$(num "${lsz:-0}")
		log_kb=$((log_kb + lsz)); log_cnt=$((log_cnt + 1))
	done
	printf ',"sandbox":{"base_kb":%s,"log_kb":%s,"log_count":%s}}\n' "$base_kb" "$((log_kb / 1024))" "$log_cnt"
}

# ---------- 容量清理 ----------
# 备份清理：mode=keep 保留最新 N 份；mode=older 删除早于 N 天（按 mtime）
lbx_st_clean_backups() {
	local mode="$1" val="$2" only="${3:-}" rows id nm dd rest rx b list mt sz bn cnt=0 freed=0 lcnt
	local cutoff=0 now bcnt_all=0
	[ "$val" -ge 0 ] 2>/dev/null || { lbx_vol_fail "参数不合法"; return 1; }
	now=$(date +%s)
	if [ "$mode" = "older" ]; then
		[ "$val" -ge 1 ] 2>/dev/null || { lbx_vol_fail "天数必须为正整数"; return 1; }
		cutoff=$((now - val * 86400))
	fi
	rows=$(sub_rows)
	while IFS='|' read -r id nm dd rest; do
		[ -n "$id" ] || continue
		if [ "$id" = "main" ]; then rx="linuxbox"; else rx="${id#sub_}"; fi
		if [ -n "$only" ]; then
			[ "$only" = "$rx" ] || [ "$only" = "$id" ] || continue
		fi
		b="$dd/backups"
		[ -d "$b" ] || continue
		list=$(for f in "$b"/*.tar.gz "$b"/*.tgz; do
			[ -f "$f" ] || continue
			bn="${f##*/}"
			sz=$(wc -c < "$f" 2>/dev/null | tr -d ' '); sz=$(num "${sz:-0}")
			mt=$(date -r "$f" +%s 2>/dev/null); mt=$(num "${mt:-0}")
			printf '%s|%s|%s\n' "$mt" "$sz" "$bn"
		done | sort -t'|' -k1,1 -rn)
		[ -n "$list" ] || continue
		lcnt=0
		while IFS='|' read -r mt sz bn; do
			[ -n "$bn" ] || continue
			lcnt=$((lcnt + 1))
			if [ "$mode" = "keep" ]; then
				[ "$lcnt" -gt "$val" ] || continue
			else
				[ "$mt" -le "$cutoff" ] || continue
			fi
			if rm -f "$b/$bn" 2>/dev/null; then
				cnt=$((cnt + 1)); freed=$((freed + sz))
			fi
		done <<EOF_LIST
$list
EOF_LIST
	done <<EOF_SUBS
$rows
EOF_SUBS
	printf '{"ok":true,"deleted":%s,"freed_kb":%s}\n' "$cnt" "$((freed / 1024))"
}

lbx_st_clean_caches() {
	local only="${1:-}" rows id nm dd rest rx rootfs cpath clabel cdir sz after cnt=0 freed=0
	rows=$(sub_rows)
	while IFS='|' read -r id nm dd rest; do
		[ -n "$id" ] || continue
		if [ "$id" = "main" ]; then rx="linuxbox"; else rx="${id#sub_}"; fi
		if [ -n "$only" ]; then
			[ "$only" = "$rx" ] || [ "$only" = "$id" ] || continue
		fi
		rootfs="$dd/rootfs"
		[ -d "$rootfs" ] || continue
		while IFS='|' read -r cpath clabel; do
			[ -n "$cpath" ] || continue
			cdir="$rootfs/$cpath"
			[ -d "$cdir" ] && [ ! -L "$cdir" ] || continue
			[ -n "$(ls -A "$cdir" 2>/dev/null | head -1)" ] || continue
			sz=$(du -sk "$cdir" 2>/dev/null | awk '{ print $1 }' | head -1); sz=$(num "${sz:-0}")
			[ "$sz" -gt 0 ] || continue
			rm -rf "$cdir"/* "$cdir"/.[!.]* "$cdir"/..?* 2>/dev/null || true
			after=$(du -sk "$cdir" 2>/dev/null | awk '{ print $1 }' | head -1); after=$(num "${after:-0}")
			[ "$after" -le "$sz" ] || after=$sz
			freed=$((freed + sz - after)); cnt=$((cnt + 1))
		done <<EOF_CACHE
$VOL_CACHE_DEFS
EOF_CACHE
	done <<EOF_SUBS
$rows
EOF_SUBS
	printf '{"ok":true,"freed_kb":%s,"targets":%s}\n' "$((freed / 1024))" "$cnt"
}

lbx_st_clean_sandbox_cache() {
	local base="/tmp/run/linuxbox/sandbox/base" sz freed=0
	if [ -d "$base" ]; then
		sz=$(du -sk "$base" 2>/dev/null | awk '{ print $1 }' | head -1); sz=$(num "${sz:-0}")
		if rm -rf "$base" 2>/dev/null; then freed=$sz; fi
	fi
	printf '{"ok":true,"freed_kb":%s}\n' "$freed"
}

lbx_st_clean_sandbox_logs() {
	local sdir="/tmp/run/linuxbox" f bn id pid sz cnt=0 freed=0
	for f in "$sdir"/sandbox-*.log; do
		[ -f "$f" ] || continue
		bn="${f##*/}"; id="${bn#sandbox-}"; id="${id%.log}"
		# 跳过仍在运行的沙箱（worker 存活）
		if [ -f "$sdir/sandbox/$id/worker.pid" ]; then
			pid=$(cat "$sdir/sandbox/$id/worker.pid" 2>/dev/null)
			if [ -n "$pid" ] && [ -d "/proc/$pid" ]; then continue; fi
		fi
		sz=$(wc -c < "$f" 2>/dev/null | tr -d ' '); sz=$(num "${sz:-0}")
		if rm -f "$f" 2>/dev/null; then cnt=$((cnt + 1)); freed=$((freed + sz)); fi
	done
	printf '{"ok":true,"deleted":%s,"freed_kb":%s}\n' "$cnt" "$((freed / 1024))"
}

cmd_storage_clean() {
	require_root
	local target="$1"; [ -n "$target" ] && shift
	case "$target" in
		backups-keep) lbx_st_clean_backups keep "${1:-1}" "${2:-}" ;;
		backups-older) lbx_st_clean_backups older "${1:-30}" "${2:-}" ;;
		caches) lbx_st_clean_caches "${1:-}" ;;
		sandbox-cache) lbx_st_clean_sandbox_cache ;;
		sandbox-logs) lbx_st_clean_sandbox_logs ;;
		*) lbx_vol_fail "未知清理目标: $target" ;;
	esac
}

cmd_storage() {
	case "${1:-}" in
		overview)
			shift
			local bkfile="/tmp/run/linuxbox/.storage.bak.$$"
			mkdir -p /tmp/run/linuxbox 2>/dev/null
			: > "$bkfile" 2>/dev/null || true
			cmd_storage_overview "" "$bkfile"
			rm -f "$bkfile" 2>/dev/null || true
			;;
		clean) shift; cmd_storage_clean "$@" ;;
		*) printf '{"ok":false,"error":"用法: linuxbox storage overview | clean <backups-keep N|backups-older DAYS|caches [ID]|sandbox-cache|sandbox-logs>"}\n'; return 1 ;;
	esac
}

cmd_volume() {
	case "${1:-}" in
		list) shift; cmd_volume_list "$@" ;;
		add) shift; cmd_volume_add "$@" ;;
		set) shift; cmd_volume_set "$@" ;;
		rm) shift; cmd_volume_rm "$@" ;;
		apply) shift; lbx_vol_sync_running >/dev/null 2>&1 || true; printf '{"ok":true}\n' ;;
		*) printf '{"ok":false,"error":"用法: linuxbox volume list | add --name N --src S [--dst D] [--mode rw|ro] [--subs *|a,b] [--enabled 0|1] | set <ID> ... | rm <ID> | apply"}\n'; return 1 ;;
	esac
}
