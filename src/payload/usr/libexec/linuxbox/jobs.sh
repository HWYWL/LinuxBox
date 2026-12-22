#!/bin/sh
# LinuxBox 定时任务：按计划自动执行子系统启停 / 备份 / 清理 / 自定义命令
# 由 /usr/sbin/linuxbox 引入（JOBS_SH），供 CLI 与页面 CGI（lbx-jobs）调用
#
# 调度：存在启用任务时在 /etc/crontabs/root 末尾维护标记块，每分钟调用
#   * * * * * /usr/sbin/linuxbox job tick >/dev/null 2>&1
#   （用户原有 crontab 内容与顺序保持不变；无启用任务时移除该块）
#
# 定时任务配置（UCI，位于 /etc/config/linuxbox）：
#   config job 'job_ab12cd'
#       option name '每日备份'
#       option sched 'daily'      # daily | weekly | monthly | interval | boot
#       option hour '3'           # 0-23
#       option minute '30'        # 0-59
#       option weekday '1'        # 0=周日 … 6=周六（weekly）
#       option day '1'            # 1-31（monthly；超过当月天数取月末）
#       option every '6'          # 间隔数（interval）
#       option unit 'hour'        # minute | hour（interval）
#       option action 'backup'    # start|stop|restart|backup|clean-backups-keep|clean-backups-older|clean-caches|clean-sandbox-cache|clean-sandbox-logs|exec
#       option sub 'linuxbox'     # 子系统 ID；清理类可为 *（全部）；开始/停止等必须为具体 ID；exec 在宿主执行时为空
#       option arg '3'            # backup=成功后保留备份份数(0 不清理)；clean-*=份数/天数；exec=命令
#       option where 'host'       # exec: host | sub
#       option enabled '1'
#
# 状态与日志：<数据根>/jobs/state/<id>（key=value）与 <数据根>/jobs/logs/<id>.log（≤16KB）
# 运行锁：/tmp/run/linuxbox/job-<id>.lock（mkdir 原子），以及 job-tick.lock 防止 tick 重叠

JOBS_LBX=/usr/sbin/linuxbox
JOBS_CRONTAB=/etc/crontabs/root
JOBS_CRON_BEGIN='# BEGIN LINUXBOX JOBS'
JOBS_CRON_END='# END LINUXBOX JOBS'
JOBS_CRON_LINE='* * * * * /usr/sbin/linuxbox job tick >/dev/null 2>&1'
# 错过计划超过该秒数（关机/长时间未运行）时只重排不补执行，避免开机瞬间同时触发多个任务
JOBS_MISS_GRACE=3600
# 开机任务等待系统稳定的秒数（网络/存储就绪）
JOBS_BOOT_WAIT=60

lbx_job_fail() {
	printf '{"ok":false,"error":%s}\n' "$(jstr "$1")"
	return 1
}

# ---------- 基础路径 / 校验 ----------
lbx_job_root() {
	local dd first
	dd=$(uci -q get linuxbox.main.data_dir 2>/dev/null)
	if [ -z "$dd" ]; then
		first=$(sub_rows | head -n 1 | cut -d'|' -f3)
		[ -n "$first" ] && dd=$(dirname "$first")
	fi
	[ -n "$dd" ] || dd="/opt/linuxbox"
	printf '%s/jobs' "$dd"
}

lbx_job_id_ok() {
	local h
	case "$1" in job_*) ;; *) return 1 ;; esac
	h=${1#job_}
	[ "${#h}" -ge 4 ] && [ "${#h}" -le 12 ] || return 1
	case "$h" in *[!a-z0-9]*) return 1 ;; esac
	return 0
}

# 任务名称：允许中英文、数字、空格与 _ . -；禁止 | 与控制字符
lbx_job_name_ok() {
	local n="$1" t
	[ -n "$n" ] || return 1
	[ "${#n}" -le 48 ] || return 1
	case "$n" in *'|'*) return 1 ;; esac
	t=$(printf '%s' "$n" | LC_ALL=C tr -d 'A-Za-z0-9_. -')
	[ -z "$t" ] && return 0
	printf '%s' "$t" | LC_ALL=C grep -q '[[:cntrl:][:punct:]]' && return 1
	return 0
}

lbx_job_uint_in() { # value min max
	case "$1" in ''|*[!0-9]*) return 1 ;; esac
	[ "${#1}" -le 5 ] || return 1
	[ "$1" -ge "$2" ] && [ "$1" -le "$3" ]
}

lbx_job_sub_exists() { # 对外子系统 ID（linuxbox 或 sub 段 id）
	[ -n "$1" ] && [ "$1" != "*" ] || return 1
	sub_rows | awk -F'|' -v s="$1" '
		{
			id = $1
			if (id == "main") id = "linuxbox"
			else if (id ~ /^sub_/) id = substr(id, 5)
			if (id == s) { found = 1; exit }
		}
		END { exit(found ? 0 : 1) }'
}

lbx_job_sub_label() { # 输出子系统显示名；* / 空 → 全部子系统
	local sid="$1" nm
	if [ -z "$sid" ] || [ "$sid" = "*" ]; then printf '全部子系统'; return 0; fi
	nm=$(sub_rows | awk -F'|' -v s="$sid" '
		{
			id = $1
			if (id == "main") id = "linuxbox"
			else if (id ~ /^sub_/) id = substr(id, 5)
			if (id == s) { print $2; exit }
		}')
	[ -n "$nm" ] || nm="$sid"
	printf '%s' "$nm"
}

lbx_job_new_id() {
	local h i=0
	while [ "$i" -lt 12 ]; do
		h=$(hexdump -n 3 -e '3/1 "%02x"' /dev/urandom 2>/dev/null | tr -cd 'a-f0-9')
		[ "${#h}" -ge 4 ] || h=$(printf '%x' "$(( ( $$ * 1103515245 + $(date +%s) ) & 16777215 ))")
		h=$(printf '%s' "$h" | cut -c1-6)
		[ "${#h}" -ge 4 ] || { i=$((i + 1)); continue; }
		if [ -z "$(uci -q get "linuxbox.job_$h" 2>/dev/null)" ]; then
			printf 'job_%s' "$h"
			return 0
		fi
		i=$((i + 1))
	done
	printf 'job_%s' "$(date +%s | tail -c 5)"
	return 0
}

# ---------- UCI 读取 ----------
# 输出每行：id|name|sched|hour|minute|weekday|day|every|unit|action|sub|arg|where|enabled
# 值按 UCI 单引号转义规则还原（'\'' → '），保留命令中的引号
lbx_job_rows() {
	uci -q show linuxbox 2>/dev/null | awk -F= -v Q="'" '
		function unq(v) {
			esc = Q "\\" Q Q
			gsub(esc, Q, v)
			if (substr(v, 1, 1) == Q) v = substr(v, 2)
			if (substr(v, length(v), 1) == Q) v = substr(v, 1, length(v) - 1)
			return v
		}
		$1 ~ /^linuxbox\.job_[^.]*$/ {
			if (unq(substr($0, index($0, "=") + 1)) == "job") { id = $1; sub(/^linuxbox\./, "", id); order[++n] = id }
			next
		}
		$1 ~ /^linuxbox\.job_[^.]+\./ {
			k = $1; sub(/^linuxbox\./, "", k); p = index(k, ".")
			id = substr(k, 1, p - 1); opt = substr(k, p + 1)
			val[id, opt] = unq(substr($0, index($0, "=") + 1))
			next
		}
		END {
			for (i = 1; i <= n; i++) {
				id = order[i]
				if (id !~ /^job_[a-z0-9]+$/) continue
				printf "%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s\n", id, val[id, "name"], val[id, "sched"], val[id, "hour"], val[id, "minute"], val[id, "weekday"], val[id, "day"], val[id, "every"], val[id, "unit"], val[id, "action"], val[id, "sub"], val[id, "arg"], val[id, "where"], val[id, "enabled"]
			}
		}'
}

lbx_job_row() { # id → 单行
	lbx_job_rows | awk -F'|' -v x="$1" '$1 == x { print; exit }'
}

# ---------- 选项解析（未传字段以 JB_G_* 标志记录，set 时沿用现有配置） ----------
lbx_job_parse_opts() {
	JB_G_NAME=0; JB_G_SCHED=0; JB_G_HOUR=0; JB_G_MINUTE=0; JB_G_WEEKDAY=0; JB_G_DAY=0
	JB_G_EVERY=0; JB_G_UNIT=0; JB_G_ACTION=0; JB_G_SUB=0; JB_G_ARG=0; JB_G_WHERE=0; JB_G_ENABLED=0
	JB_NAME=""; JB_SCHED=""; JB_HOUR=""; JB_MINUTE=""; JB_WEEKDAY=""; JB_DAY=""; JB_EVERY=""; JB_UNIT=""
	JB_ACTION=""; JB_SUB=""; JB_ARG=""; JB_WHERE=""; JB_ENABLED=""
	while [ "$#" -gt 0 ]; do
		case "$1" in
			--name) [ "$#" -ge 2 ] && { JB_NAME="$2"; JB_G_NAME=1; shift 2; } || shift ;;
			--sched) [ "$#" -ge 2 ] && { JB_SCHED="$2"; JB_G_SCHED=1; shift 2; } || shift ;;
			--hour) [ "$#" -ge 2 ] && { JB_HOUR="$2"; JB_G_HOUR=1; shift 2; } || shift ;;
			--minute) [ "$#" -ge 2 ] && { JB_MINUTE="$2"; JB_G_MINUTE=1; shift 2; } || shift ;;
			--weekday) [ "$#" -ge 2 ] && { JB_WEEKDAY="$2"; JB_G_WEEKDAY=1; shift 2; } || shift ;;
			--day) [ "$#" -ge 2 ] && { JB_DAY="$2"; JB_G_DAY=1; shift 2; } || shift ;;
			--every) [ "$#" -ge 2 ] && { JB_EVERY="$2"; JB_G_EVERY=1; shift 2; } || shift ;;
			--unit) [ "$#" -ge 2 ] && { JB_UNIT="$2"; JB_G_UNIT=1; shift 2; } || shift ;;
			--action) [ "$#" -ge 2 ] && { JB_ACTION="$2"; JB_G_ACTION=1; shift 2; } || shift ;;
			--sub) [ "$#" -ge 2 ] && { JB_SUB="$2"; JB_G_SUB=1; shift 2; } || shift ;;
			--arg) [ "$#" -ge 2 ] && { JB_ARG="$2"; JB_G_ARG=1; shift 2; } || shift ;;
			--where) [ "$#" -ge 2 ] && { JB_WHERE="$2"; JB_G_WHERE=1; shift 2; } || shift ;;
			--enabled) [ "$#" -ge 2 ] && { JB_ENABLED="$2"; JB_G_ENABLED=1; shift 2; } || shift ;;
			*) shift ;;
		esac
	done
}

# 校验并规范化 JB_*（配合 lbx_job_parse_opts 使用）
lbx_job_validate() {
	local nm s
	nm=$(printf '%s' "$JB_NAME" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')
	JB_NAME="$nm"
	[ -n "$JB_NAME" ] || { lbx_job_fail "请输入任务名称"; return 1; }
	lbx_job_name_ok "$JB_NAME" || { lbx_job_fail "任务名称不合法（最多 48 字节，仅支持中英文、数字、空格与 _ . -）"; return 1; }

	case "$JB_SCHED" in daily|weekly|monthly|interval|boot) ;; *) lbx_job_fail "调度方式不合法"; return 1 ;; esac
	case "$JB_ACTION" in
		start|stop|restart|backup|clean-backups-keep|clean-backups-older|clean-caches|clean-sandbox-cache|clean-sandbox-logs|exec) ;;
		*) lbx_job_fail "执行动作不合法"; return 1 ;;
	esac

	# 调度参数
	JB_HOUR=$(num "${JB_HOUR:-0}"); JB_MINUTE=$(num "${JB_MINUTE:-0}")
	JB_WEEKDAY=$(num "${JB_WEEKDAY:-0}"); JB_DAY=$(num "${JB_DAY:-1}")
	JB_EVERY=$(num "${JB_EVERY:-1}"); [ -n "$JB_UNIT" ] || JB_UNIT=hour
	case "$JB_SCHED" in
		daily)
			lbx_job_uint_in "$JB_HOUR" 0 23 || { lbx_job_fail "小时必须为 0-23"; return 1; }
			lbx_job_uint_in "$JB_MINUTE" 0 59 || { lbx_job_fail "分钟必须为 0-59"; return 1; }
			;;
		weekly)
			lbx_job_uint_in "$JB_WEEKDAY" 0 6 || { lbx_job_fail "星期必须为 0-6（0=周日）"; return 1; }
			lbx_job_uint_in "$JB_HOUR" 0 23 || { lbx_job_fail "小时必须为 0-23"; return 1; }
			lbx_job_uint_in "$JB_MINUTE" 0 59 || { lbx_job_fail "分钟必须为 0-59"; return 1; }
			;;
		monthly)
			lbx_job_uint_in "$JB_DAY" 1 31 || { lbx_job_fail "日期必须为 1-31"; return 1; }
			lbx_job_uint_in "$JB_HOUR" 0 23 || { lbx_job_fail "小时必须为 0-23"; return 1; }
			lbx_job_uint_in "$JB_MINUTE" 0 59 || { lbx_job_fail "分钟必须为 0-59"; return 1; }
			;;
		interval)
			case "$JB_UNIT" in
				minute) lbx_job_uint_in "$JB_EVERY" 1 1440 || { lbx_job_fail "间隔分钟必须为 1-1440"; return 1; } ;;
				hour) lbx_job_uint_in "$JB_EVERY" 1 168 || { lbx_job_fail "间隔小时必须为 1-168"; return 1; } ;;
				*) lbx_job_fail "间隔单位不合法（minute / hour）"; return 1 ;;
			esac
			;;
		boot) ;;
	esac

	# 动作参数
	case "$JB_ACTION" in
		start|stop|restart|backup)
			[ -n "$JB_SUB" ] && [ "$JB_SUB" != "*" ] || { lbx_job_fail "请选择要操作的子系统"; return 1; }
			lbx_job_sub_exists "$JB_SUB" || { lbx_job_fail "子系统不存在: $JB_SUB"; return 1; }
			if [ "$JB_ACTION" = "backup" ]; then
				JB_ARG=$(num "${JB_ARG:-0}")
				lbx_job_uint_in "$JB_ARG" 0 999 || { lbx_job_fail "保留份数必须为 0-999（0 表示不自动清理）"; return 1; }
			else
				JB_ARG=""
			fi
			JB_WHERE="host"
			;;
		clean-backups-keep)
			JB_ARG=$(num "${JB_ARG:-3}")
			lbx_job_uint_in "$JB_ARG" 0 999 || { lbx_job_fail "保留份数必须为 0-999"; return 1; }
			if [ -z "$JB_SUB" ] || [ "$JB_SUB" = "*" ]; then JB_SUB="*"; else lbx_job_sub_exists "$JB_SUB" || { lbx_job_fail "子系统不存在: $JB_SUB"; return 1; }; fi
			JB_WHERE="host"
			;;
		clean-backups-older)
			JB_ARG=$(num "${JB_ARG:-30}")
			lbx_job_uint_in "$JB_ARG" 1 3650 || { lbx_job_fail "天数必须为 1-3650"; return 1; }
			if [ -z "$JB_SUB" ] || [ "$JB_SUB" = "*" ]; then JB_SUB="*"; else lbx_job_sub_exists "$JB_SUB" || { lbx_job_fail "子系统不存在: $JB_SUB"; return 1; }; fi
			JB_WHERE="host"
			;;
		clean-caches)
			JB_ARG=""
			if [ -z "$JB_SUB" ] || [ "$JB_SUB" = "*" ]; then JB_SUB="*"; else lbx_job_sub_exists "$JB_SUB" || { lbx_job_fail "子系统不存在: $JB_SUB"; return 1; }; fi
			JB_WHERE="host"
			;;
		clean-sandbox-cache|clean-sandbox-logs)
			JB_SUB=""; JB_ARG=""; JB_WHERE="host"
			;;
		exec)
			[ -n "$JB_WHERE" ] || JB_WHERE="host"
			case "$JB_WHERE" in
				host) JB_SUB="" ;;
				sub)
					[ -n "$JB_SUB" ] && [ "$JB_SUB" != "*" ] || { lbx_job_fail "请选择执行命令的子系统"; return 1; }
					lbx_job_sub_exists "$JB_SUB" || { lbx_job_fail "子系统不存在: $JB_SUB"; return 1; }
					;;
				*) lbx_job_fail "执行位置不合法（host / sub）"; return 1 ;;
			esac
			[ -n "$JB_ARG" ] || { lbx_job_fail "请输入要执行的命令"; return 1; }
			[ "${#JB_ARG}" -le 512 ] || { lbx_job_fail "命令过长（最多 512 字节）"; return 1; }
			case "$JB_ARG" in
				*'
'*) lbx_job_fail "命令只能为单行"; return 1 ;;
			esac
			case "$JB_ARG" in *"$(printf '\r')"*) lbx_job_fail "命令不能包含回车符"; return 1 ;; esac
			;;
	esac

	# 启用状态
	case "$JB_ENABLED" in
		''|1|true|TRUE|yes|on) JB_ENABLED=1 ;;
		0|false|FALSE|no|off) JB_ENABLED=0 ;;
		*) lbx_job_fail "enabled 必须为 0 或 1"; return 1 ;;
	esac
	return 0
}

lbx_job_save_uci() { # id（使用 JB_*）
	local id="$1" kv val
	uci -q set "linuxbox.$id=job" 2>/dev/null || return 1
	for kv in name sched hour minute weekday day every unit action sub arg where enabled; do
		case "$kv" in
			name) val="$JB_NAME" ;;
			sched) val="$JB_SCHED" ;;
			hour) val="$JB_HOUR" ;;
			minute) val="$JB_MINUTE" ;;
			weekday) val="$JB_WEEKDAY" ;;
			day) val="$JB_DAY" ;;
			every) val="$JB_EVERY" ;;
			unit) val="$JB_UNIT" ;;
			action) val="$JB_ACTION" ;;
			sub) val="$JB_SUB" ;;
			arg) val="$JB_ARG" ;;
			where) val="$JB_WHERE" ;;
			enabled) val="$JB_ENABLED" ;;
		esac
		if [ -n "$val" ]; then
			uci -q set "linuxbox.$id.$kv=$val" 2>/dev/null || return 1
		else
			uci -q delete "linuxbox.$id.$kv" 2>/dev/null || true
		fi
	done
	return 0
}

# ---------- 调度时间计算 ----------
lbx_job_dec() { # 去前导零（避免 ash 按八进制解析 08/09）
	local v
	v=$(printf '%s' "$1" | sed 's/^0*//')
	[ -n "$v" ] || v=0
	printf '%s' "$v"
}

lbx_job_days_in_month() { # year month
	local y="$1" m="$2"
	case "$m" in
		1|3|5|7|8|10|12) echo 31 ;;
		4|6|9|11) echo 30 ;;
		2)
			if [ $(( y % 4 )) -eq 0 ] && { [ $(( y % 100 )) -ne 0 ] || [ $(( y % 400 )) -eq 0 ]; }; then echo 29; else echo 28; fi ;;
		*) echo 30 ;;
	esac
}

lbx_job_epoch_at() { # y m d H M → epoch（失败输出空）
	local ts
	ts=$(date -d "$(printf '%04d-%02d-%02d %02d:%02d:00' "$1" "$2" "$3" "$4" "$5")" +%s 2>/dev/null)
	case "$ts" in ''|*[!0-9]*) echo "" ;; *) echo "$ts" ;; esac
}

# lbx_job_calc_next sched hour minute weekday day every unit from_epoch → 下次到期 epoch（boot 输出 0）
lbx_job_calc_next() {
	local sched="$1" hour="$2" minute="$3" weekday="$4" day="$5" every="$6" unit="$7" from="$8"
	hour=$(num "$hour"); minute=$(num "$minute"); weekday=$(num "$weekday"); day=$(num "$day"); every=$(num "$every")
	[ "$day" -ge 1 ] 2>/dev/null || day=1
	[ "$every" -ge 1 ] 2>/dev/null || every=1
	case "$sched" in
		interval)
			case "$unit" in
				minute) echo $(( from + every * 60 )) ;;
				*) echo $(( from + every * 3600 )) ;;
			esac
			return 0
			;;
		daily)
			local base="$from" i=0 y mo d t
			while [ "$i" -lt 3 ]; do
				y=$(lbx_job_dec "$(date -d "@$base" +%Y)"); mo=$(lbx_job_dec "$(date -d "@$base" +%m)"); d=$(lbx_job_dec "$(date -d "@$base" +%d)")
				t=$(lbx_job_epoch_at "$y" "$mo" "$d" "$hour" "$minute")
				if [ -n "$t" ] && [ "$t" -gt "$from" ]; then echo "$t"; return 0; fi
				base=$(( base + 86400 )); i=$(( i + 1 ))
			done
			echo ""; return 1
			;;
		weekly)
			local base cw ahead y mo d t i=0
			cw=$(lbx_job_dec "$(date -d "@$from" +%w)")
			ahead=$(( (weekday - cw + 7) % 7 ))
			base=$(( from + ahead * 86400 ))
			while [ "$i" -lt 3 ]; do
				y=$(lbx_job_dec "$(date -d "@$base" +%Y)"); mo=$(lbx_job_dec "$(date -d "@$base" +%m)"); d=$(lbx_job_dec "$(date -d "@$base" +%d)")
				t=$(lbx_job_epoch_at "$y" "$mo" "$d" "$hour" "$minute")
				if [ -n "$t" ] && [ "$t" -gt "$from" ]; then echo "$t"; return 0; fi
				base=$(( base + 7 * 86400 )); i=$(( i + 1 ))
			done
			echo ""; return 1
			;;
		monthly)
			local y mo dim dd t i=0
			y=$(lbx_job_dec "$(date -d "@$from" +%Y)"); mo=$(lbx_job_dec "$(date -d "@$from" +%m)")
			while [ "$i" -lt 14 ]; do
				dim=$(lbx_job_days_in_month "$y" "$mo")
				dd="$day"; [ "$dd" -le "$dim" ] || dd="$dim"
				t=$(lbx_job_epoch_at "$y" "$mo" "$dd" "$hour" "$minute")
				if [ -n "$t" ] && [ "$t" -gt "$from" ]; then echo "$t"; return 0; fi
				mo=$(( mo + 1 )); if [ "$mo" -gt 12 ]; then mo=1; y=$(( y + 1 )); fi
				i=$(( i + 1 ))
			done
			echo ""; return 1
			;;
		boot) echo 0; return 0 ;;
	esac
	echo 0
	return 1
}

# ---------- 状态文件 ----------
# 文件字段：last_run / last_ok / last_msg / last_dur / next_due / runs / last_boot
lbx_job_state_load() { # id
	local f st
	st="$(lbx_job_root)/state"
	f="$st/$1"
	JST_LAST_RUN=0; JST_LAST_OK=1; JST_LAST_MSG=""; JST_LAST_DUR=0; JST_NEXT_DUE=0; JST_RUNS=0; JST_LAST_BOOT=""
	[ -f "$f" ] || return 0
	while IFS='=' read -r _k _v; do
		case "$_k" in
			last_run) JST_LAST_RUN=$(num "$_v") ;;
			last_ok) JST_LAST_OK=$(num "$_v") ;;
			last_msg) JST_LAST_MSG="$_v" ;;
			last_dur) JST_LAST_DUR=$(num "$_v") ;;
			next_due) JST_NEXT_DUE=$(num "$_v") ;;
			runs) JST_RUNS=$(num "$_v") ;;
			last_boot) JST_LAST_BOOT="$_v" ;;
		esac
	done < "$f"
	return 0
}

lbx_job_state_save() { # id
	local st f tmp msg
	st="$(lbx_job_root)/state"
	mkdir -p "$st" 2>/dev/null || return 1
	f="$st/$1"; tmp="$st/.$1.tmp.$$"
	msg=$(printf '%s' "${JST_LAST_MSG:-}" | tr '\n\r' '  ')
	{
		printf 'last_run=%s\n' "$(num "${JST_LAST_RUN:-0}")"
		printf 'last_ok=%s\n' "$(num "${JST_LAST_OK:-1}")"
		printf 'last_msg=%s\n' "$msg"
		printf 'last_dur=%s\n' "$(num "${JST_LAST_DUR:-0}")"
		printf 'next_due=%s\n' "$(num "${JST_NEXT_DUE:-0}")"
		printf 'runs=%s\n' "$(num "${JST_RUNS:-0}")"
		printf 'last_boot=%s\n' "${JST_LAST_BOOT:-}"
	} > "$tmp" 2>/dev/null || { rm -f "$tmp"; return 1; }
	mv -f "$tmp" "$f" 2>/dev/null || { rm -f "$tmp"; return 1; }
	return 0
}

# 重置调度状态（新建 / 修改计划后调用）：保留运行历史，重排下次时间
lbx_job_state_resched() { # id sched hour minute weekday day every unit [reset_boot]
	local id="$1" sched="$2" hour="$3" minute="$4" weekday="$5" day="$6" every="$7" unit="$8" reset_boot="${9:-0}" now nd
	now=$(date +%s)
	lbx_job_state_load "$id"
	if [ "$sched" = "boot" ]; then
		nd=0
		[ "$reset_boot" = "1" ] && JST_LAST_BOOT=""
	else
		nd=$(lbx_job_calc_next "$sched" "$hour" "$minute" "$weekday" "$day" "$every" "$unit" "$now")
		[ -n "$nd" ] || nd=0
	fi
	JST_NEXT_DUE="$nd"
	lbx_job_state_save "$id"
}

# ---------- 运行锁 ----------
lbx_job_running_lock() { # id → 锁路径
	printf '%s/job-%s.lock' "$STATE_DIR" "$1"
}

lbx_job_is_running() { # id：锁目录存在且 pid 存活；陈旧锁自动清理
	local lk p now mt
	lk=$(lbx_job_running_lock "$1")
	[ -d "$lk" ] || return 1
	p=$(cat "$lk/pid" 2>/dev/null)
	case "$p" in
		''|*[!0-9]*)
			# 刚 mkdir 尚未写入 pid 的瞬间视为运行中；超过 10 秒仍无有效 pid 则为残留锁
			now=$(date +%s); mt=$(date +%s -r "$lk" 2>/dev/null || echo "$now")
			[ $(( now - mt )) -gt 10 ] && rm -rf "$lk" 2>/dev/null
			return 1 ;;
	esac
	if kill -0 "$p" 2>/dev/null; then return 0; fi
	rm -rf "$lk" 2>/dev/null
	return 1
}

# ---------- 动作执行 ----------
lbx_job_do_action() { # action sub arg where
	local action="$1" sub="$2" arg="$3" where="$4" lbx="$JOBS_LBX" keep
	case "$action" in
		start|stop|restart)
			"$lbx" "$action" -n "$sub" 2>&1
			;;
		backup)
			local bn
			bn="lbx-$(date +%Y%m%d%H%M%S).tar.gz"
			"$lbx" backup "$bn" -n "$sub" 2>&1 || return $?
			keep=$(num "${arg:-0}")
			if [ "$keep" -gt 0 ] 2>/dev/null; then
				"$lbx" storage clean backups-keep "$keep" "$sub" 2>&1
			fi
			;;
		clean-backups-keep)
			if [ "$sub" = "*" ] || [ -z "$sub" ]; then "$lbx" storage clean backups-keep "$arg" 2>&1; else "$lbx" storage clean backups-keep "$arg" "$sub" 2>&1; fi
			;;
		clean-backups-older)
			if [ "$sub" = "*" ] || [ -z "$sub" ]; then "$lbx" storage clean backups-older "$arg" 2>&1; else "$lbx" storage clean backups-older "$arg" "$sub" 2>&1; fi
			;;
		clean-caches)
			if [ "$sub" = "*" ] || [ -z "$sub" ]; then "$lbx" storage clean caches 2>&1; else "$lbx" storage clean caches "$sub" 2>&1; fi
			;;
		clean-sandbox-cache)
			"$lbx" storage clean sandbox-cache 2>&1
			;;
		clean-sandbox-logs)
			"$lbx" storage clean sandbox-logs 2>&1
			;;
		exec)
			if [ "$where" = "sub" ]; then
				"$lbx" exec -n "$sub" "$arg" 2>&1
			else
				/bin/sh -c "$arg" 2>&1
			fi
			;;
		*)
			echo "未知动作: $action"
			return 1
			;;
	esac
}

# 把输出与退出码转成简短中文结果消息（单行）
lbx_job_short() { # text limit_chars
	local s t n="${2:-120}"
	s=$(printf '%s' "$1" | tr '\n\r' '  ' | sed 's/  */ /g; s/^ //; s/ $//')
	[ ${#s} -le "$n" ] && { printf '%s' "$s"; return 0; }
	t=$(printf '%s' "$s" | head -c $(( n * 3 )) | cut -c1-$(( n - 1 )))
	printf '%s…' "$t"
}

lbx_job_make_msg() { # action sub arg where rc outfile
	local action="$1" sub="$2" arg="$3" where="$4" rc="$5" outf="$6"
	local out last first freed deleted targets kb bn
	out=$(tail -n 40 "$outf" 2>/dev/null)
	last=$(printf '%s\n' "$out" | grep -v '^[[:space:]]*$' | tail -n 1)
	first=$(printf '%s\n' "$out" | grep -v '^[[:space:]]*$' | head -n 1)
	case "$action" in
		backup)
			if [ "$rc" = "0" ]; then
				bn=$(printf '%s\n' "$out" | awk '$1 == "OK" { n = split($2, a, "/"); print a[n]; exit }')
				kb=$(printf '%s\n' "$out" | awk '$1 == "OK" { printf "%.1f", $3 / 1048576; exit }')
				if [ -n "$bn" ]; then
					local msg="已创建备份 $bn${kb:+（$kb MB）}"
					deleted=$(printf '%s\n' "$out" | sed -n 's/.*"deleted":\([0-9][0-9]*\).*/\1/p' | tail -n 1)
					if [ -n "$deleted" ] && [ "$deleted" != "0" ]; then msg="$msg，清理旧备份 $deleted 个"; fi
					printf '%s' "$(lbx_job_short "$msg" 160)"
				else
					printf '%s' "$(lbx_job_short "$last" 160)"
				fi
			else
				printf '%s' "$(lbx_job_short "${last:-备份失败}" 160)"
			fi
			;;
		clean-backups-keep|clean-backups-older)
			if [ "$rc" = "0" ]; then
				deleted=$(printf '%s\n' "$last" | sed -n 's/.*"deleted":\([0-9][0-9]*\).*/\1/p')
				freed=$(printf '%s\n' "$last" | sed -n 's/.*"freed_kb":\([0-9][0-9]*\).*/\1/p')
				[ -n "$deleted" ] || deleted=0; [ -n "$freed" ] || freed=0
				printf '已删除 %s 个旧备份，释放 %s MB' "$deleted" "$(awk -v k="$freed" 'BEGIN { printf "%.1f", k / 1024 }')"
			else
				printf '%s' "$(lbx_job_short "${last:-清理失败}" 160)"
			fi
			;;
		clean-caches|clean-sandbox-cache|clean-sandbox-logs)
			if [ "$rc" = "0" ]; then
				freed=$(printf '%s\n' "$last" | sed -n 's/.*"freed_kb":\([0-9][0-9]*\).*/\1/p')
				targets=$(printf '%s\n' "$last" | sed -n 's/.*"targets":\([0-9][0-9]*\).*/\1/p')
				deleted=$(printf '%s\n' "$last" | sed -n 's/.*"deleted":\([0-9][0-9]*\).*/\1/p')
				[ -n "$freed" ] || freed=0
				local extra=""
				[ -n "$targets" ] && extra="（$targets 个目录）"
				[ -n "$deleted" ] && extra="（$deleted 个日志）"
				printf '已清理%s，释放 %s MB' "$extra" "$(awk -v k="$freed" 'BEGIN { printf "%.1f", k / 1024 }')"
			else
				printf '%s' "$(lbx_job_short "${last:-清理失败}" 160)"
			fi
			;;
		exec)
			if [ "$rc" = "0" ]; then
				if [ -n "$first" ]; then
					printf '命令执行成功：%s' "$(lbx_job_short "$last" 120)"
				else
					printf '命令执行成功（无输出）'
				fi
			else
				printf '命令执行失败（退出码 %s）：%s' "$rc" "$(lbx_job_short "${last:-无错误输出}" 120)"
			fi
			;;
		*)
			if [ "$rc" = "0" ]; then
				printf '%s' "$(lbx_job_short "${last:-执行成功}" 160)"
			else
				printf '%s' "$(lbx_job_short "${last:-执行失败}" 160)"
			fi
			;;
	esac
}

lbx_job_log_append() { # id trigger ok dur outfile
	local id="$1" trig="$2" ok="$3" dur="$4" outf="$5"
	local dir logf tmp res
	dir="$(lbx_job_root)/logs"
	mkdir -p "$dir" 2>/dev/null || return 0
	logf="$dir/$id.log"
	tmp="/tmp/run/linuxbox/job-log.$$"
	mkdir -p /tmp/run/linuxbox 2>/dev/null || true
	if [ "$trig" = "manual" ]; then res="手动执行"; else res="定时触发"; fi
	if [ "$ok" = "1" ]; then res="$res · 成功"; else res="$res · 失败"; fi
	{
		[ -f "$logf" ] && tail -c 8192 "$logf"
		printf '\n[%s] %s · 耗时 %ss\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$res" "$dur"
		[ -s "$outf" ] && tail -c 4096 "$outf" | tr -d '\r'
		printf '\n'
	} > "$tmp" 2>/dev/null
	if [ -f "$tmp" ]; then
		tail -c 16384 "$tmp" > "$tmp.keep" 2>/dev/null && mv -f "$tmp.keep" "$logf"
		rm -f "$tmp" "$tmp.keep"
	fi
	return 0
}

# 执行单个任务（tick 或 manual）
# 返回：0 执行成功；1 执行失败；2 已在运行
lbx_job_run_one() {
	local id="$1" trig="${2:-tick}" lk row name sched hour minute weekday day every unit action sub arg where enabled
	lk=$(lbx_job_running_lock "$id")
	if ! mkdir "$lk" 2>/dev/null; then
		if lbx_job_is_running "$id"; then return 2; fi
		mkdir "$lk" 2>/dev/null || return 2
	fi
	echo $$ > "$lk/pid" 2>/dev/null
	mkdir -p "$STATE_DIR" 2>/dev/null || true
	row=$(lbx_job_row "$id")
	if [ -z "$row" ]; then rm -rf "$lk" 2>/dev/null; return 1; fi
	IFS='|' read -r id name sched hour minute weekday day every unit action sub arg where enabled <<EOF_ROW
$row
EOF_ROW

	local t0 t1 dur rc outf ok msg
	t0=$(date +%s)
	outf="/tmp/run/linuxbox/job-out.$$"
	lbx_job_do_action "$action" "$sub" "$arg" "$where" > "$outf" 2>&1
	rc=$?
	t1=$(date +%s); dur=$(( t1 - t0 )); [ "$dur" -ge 0 ] || dur=0
	msg=$(lbx_job_make_msg "$action" "$sub" "$arg" "$where" "$rc" "$outf")
	if [ "$rc" -eq 0 ]; then ok=1; else ok=0; fi

	lbx_job_state_load "$id"
	JST_LAST_RUN="$t0"; JST_LAST_OK="$ok"; JST_LAST_MSG="$msg"; JST_LAST_DUR="$dur"
	JST_RUNS=$(( JST_RUNS + 1 ))
	lbx_job_state_save "$id"
	lbx_job_log_append "$id" "$trig" "$ok" "$dur" "$outf"
	rm -f "$outf"
	rm -rf "$lk" 2>/dev/null
	[ "$ok" = "1" ] && return 0
	return 1
}

# ---------- 调度：每分钟 tick ----------
lbx_job_tick_one() { # id sched hour minute weekday day every unit now
	local id="$1" sched="$2" hour="$3" minute="$4" weekday="$5" day="$6" every="$7" unit="$8" now="$9"
	local bid up nd miss
	if [ "$sched" = "boot" ]; then
		bid=$(cat /proc/sys/kernel/random/boot_id 2>/dev/null)
		[ -n "$bid" ] || return 0
		up=$(cut -d. -f1 /proc/uptime 2>/dev/null); up=$(num "${up:-0}")
		lbx_job_state_load "$id"
		if [ -z "$JST_LAST_BOOT" ]; then
			# 新建/重新启用的任务：先记录本次启动（不立即执行），等待下一次重启
			JST_LAST_BOOT="$bid"
			lbx_job_state_save "$id"
			return 0
		fi
		[ "$JST_LAST_BOOT" = "$bid" ] && return 0
		[ "$up" -ge "$JOBS_BOOT_WAIT" ] || return 0
		JST_LAST_BOOT="$bid"
		JST_NEXT_DUE=0
		lbx_job_state_save "$id"
		lbx_job_run_one "$id" tick
		return 0
	fi

	lbx_job_state_load "$id"
	if [ "$JST_NEXT_DUE" -le 0 ] 2>/dev/null; then
		nd=$(lbx_job_calc_next "$sched" "$hour" "$minute" "$weekday" "$day" "$every" "$unit" "$now")
		[ -n "$nd" ] || nd=0
		JST_NEXT_DUE="$nd"
		lbx_job_state_save "$id"
		return 0
	fi
	[ "$now" -ge "$JST_NEXT_DUE" ] || return 0
	local due="$JST_NEXT_DUE" miss label
	miss=$(( now - due ))
	nd=$(lbx_job_calc_next "$sched" "$hour" "$minute" "$weekday" "$day" "$every" "$unit" "$now")
	[ -n "$nd" ] || nd=0
	if [ "$miss" -gt "$JOBS_MISS_GRACE" ]; then
		# 错过太久（关机/长期未运行）：不补跑，仅重排并记录
		label=$(date -d "@$due" '+%m-%d %H:%M' 2>/dev/null)
		JST_NEXT_DUE="$nd"
		JST_LAST_MSG="错过计划时间（$label），已跳过并重排"
		lbx_job_state_save "$id"
		return 0
	fi
	# 先排下一轮（防止执行耗时导致重复触发）
	JST_NEXT_DUE="$nd"
	lbx_job_state_save "$id"
	lbx_job_run_one "$id" tick
	return 0
}

cmd_job_tick() {
	local rows now tlock tpid
	STATE_DIR="${STATE_DIR:-/tmp/run/linuxbox}"
	rows=$(lbx_job_rows)
	[ -n "$rows" ] || return 0
	now=$(date +%s)
	mkdir -p "$STATE_DIR" 2>/dev/null || true
	tlock="$STATE_DIR/job-tick.lock"
	if ! mkdir "$tlock" 2>/dev/null; then
		tpid=$(cat "$tlock/pid" 2>/dev/null)
		if [ -n "$tpid" ] && kill -0 "$tpid" 2>/dev/null; then return 0; fi
		rm -rf "$tlock" 2>/dev/null
		mkdir "$tlock" 2>/dev/null || return 0
	fi
	echo $$ > "$tlock/pid" 2>/dev/null
	while IFS='|' read -r id nm sched hour minute weekday day every unit action sub arg where enabled; do
		[ -n "$id" ] || continue
		[ "$enabled" = "1" ] || continue
		[ "$(uci -q get "linuxbox.$id" 2>/dev/null)" = "job" ] || continue
		lbx_job_tick_one "$id" "$sched" "$hour" "$minute" "$weekday" "$day" "$every" "$unit" "$now"
	done <<EOF_TICK
$rows
EOF_TICK
	rm -rf "$tlock" 2>/dev/null
	return 0
}

# ---------- crontab 标记块同步 ----------
lbx_job_cron_running() {
	pidof crond >/dev/null 2>&1 && return 0
	pgrep -f '/usr/sbin/crond' >/dev/null 2>&1 && return 0
	return 1
}

lbx_job_cron_has_block() {
	[ -f "$JOBS_CRONTAB" ] && grep -q "^$JOBS_CRON_BEGIN\$" "$JOBS_CRONTAB" 2>/dev/null
}

# 重写 /etc/crontabs/root 中的 LinuxBox 标记块（保留用户其它内容）；有启用任务才写入 tick 行
lbx_job_cron_sync() {
	local want=0 tmp keep
	if lbx_job_rows | awk -F'|' '$14 == "1" { f = 1; exit } END { exit(f ? 0 : 1) }'; then want=1; fi
	mkdir -p /etc/crontabs 2>/dev/null || return 0
	tmp="/tmp/run/linuxbox/cron.$$"
	keep="/tmp/run/linuxbox/cron-keep.$$"
	mkdir -p /tmp/run/linuxbox 2>/dev/null || true
	if [ -f "$JOBS_CRONTAB" ]; then
		awk -v b="$JOBS_CRON_BEGIN" -v e="$JOBS_CRON_END" '
			$0 == b { skip = 1; next }
			$0 == e { skip = 0; next }
			skip != 1 { print }
		' "$JOBS_CRONTAB" > "$keep" 2>/dev/null || cat "$JOBS_CRONTAB" > "$keep" 2>/dev/null || : > "$keep"
	else
		: > "$keep"
	fi
	cp "$keep" "$tmp" 2>/dev/null || : > "$tmp"
	if [ "$want" = "1" ]; then
		printf '%s\n%s\n%s\n' "$JOBS_CRON_BEGIN" "$JOBS_CRON_LINE" "$JOBS_CRON_END" >> "$tmp"
	fi
	if ! cmp -s "$tmp" "$JOBS_CRONTAB" 2>/dev/null; then
		cat "$tmp" > "$JOBS_CRONTAB" 2>/dev/null || true
		chmod 600 "$JOBS_CRONTAB" 2>/dev/null || true
		if [ -x /etc/init.d/cron ]; then
			/etc/init.d/cron reload >/dev/null 2>&1 || /etc/init.d/cron restart >/dev/null 2>&1 || true
			lbx_job_cron_running || /etc/init.d/cron start >/dev/null 2>&1 || true
		fi
	fi
	rm -f "$tmp" "$keep" 2>/dev/null
	return 0
}

# 无条件移除标记块（卸载时用）
lbx_job_cron_remove() {
	local tmp
	[ -f "$JOBS_CRONTAB" ] || return 0
	grep -q "^$JOBS_CRON_BEGIN\$" "$JOBS_CRONTAB" 2>/dev/null || return 0
	tmp="/tmp/run/linuxbox/cron-rm.$$"
	mkdir -p /tmp/run/linuxbox 2>/dev/null || true
	awk -v b="$JOBS_CRON_BEGIN" -v e="$JOBS_CRON_END" '
		$0 == b { skip = 1; next }
		$0 == e { skip = 0; next }
		skip != 1 { print }
	' "$JOBS_CRONTAB" > "$tmp" 2>/dev/null && cat "$tmp" > "$JOBS_CRONTAB" 2>/dev/null || true
	rm -f "$tmp" 2>/dev/null
	[ -x /etc/init.d/cron ] && /etc/init.d/cron reload >/dev/null 2>&1 || true
	return 0
}

# 子系统删除时：指向它的任务自动停用（保留配置与历史，可改绑其他子系统后重新启用）
lbx_jobs_drop_sub() {
	local sid="$1" ids id f
	[ -n "$sid" ] || return 0
	ids=$(lbx_job_rows | awk -F'|' -v s="$sid" '$11 == s { print $1 }')
	[ -n "$ids" ] || return 0
	for id in $ids; do
		[ -n "$id" ] || continue
		uci -q set "linuxbox.$id.enabled=0" 2>/dev/null || true
		f="$(lbx_job_root)/logs/$id.log"
		if [ -d "$(dirname "$f")" ]; then
			printf '\n[%s] 子系统 %s 已删除，任务已自动停用\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$sid" >> "$f" 2>/dev/null || true
		fi
	done
	uci commit linuxbox 2>/dev/null || true
	lbx_job_cron_sync >/dev/null 2>&1 || true
	log "jobs disabled for removed subsystem: $sid"
	return 0
}

# ---------- 文本描述（供页面直接显示） ----------
lbx_job_sched_text() { # sched hour minute weekday day every unit
	local sched="$1" hour="$2" minute="$3" weekday="$4" day="$5" every="$6" unit="$7" wd
	wd=$(printf '%02d:%02d' "$(num "$hour")" "$(num "$minute")")
	case "$sched" in
		daily) printf '每天 %s' "$wd" ;;
		weekly)
			case "$(num "$weekday")" in
				0) wd2='周日' ;; 1) wd2='周一' ;; 2) wd2='周二' ;; 3) wd2='周三' ;;
				4) wd2='周四' ;; 5) wd2='周五' ;; 6) wd2='周六' ;; *) wd2='周一' ;;
			esac
			printf '每%s %s' "$wd2" "$wd" ;;
		monthly) printf '每月 %s 日 %s' "$(num "$day")" "$wd" ;;
		interval)
			if [ "$unit" = "minute" ]; then
				if [ "$(num "$every")" = "1" ]; then printf '每 1 分钟'; else printf '每 %s 分钟' "$(num "$every")"; fi
			else
				if [ "$(num "$every")" = "1" ]; then printf '每 1 小时'; else printf '每 %s 小时' "$(num "$every")"; fi
			fi
			;;
		boot) printf '开机后（系统就绪约 1 分钟后）' ;;
		*) printf '%s' "$sched" ;;
	esac
}

lbx_job_action_text() { # action sub arg where
	local action="$1" sub="$2" arg="$3" where="$4" label cmd
	label=$(lbx_job_sub_label "$sub")
	case "$action" in
		start) printf '启动子系统「%s」' "$label" ;;
		stop) printf '停止子系统「%s」' "$label" ;;
		restart) printf '重启子系统「%s」' "$label" ;;
		backup)
			if [ "$(num "${arg:-0}")" -gt 0 ] 2>/dev/null; then
				printf '备份子系统「%s」（成功后保留最近 %s 份）' "$label" "$(num "$arg")"
			else
				printf '备份子系统「%s」' "$label"
			fi
			;;
		clean-backups-keep)
			if [ "$sub" = "*" ] || [ -z "$sub" ]; then printf '清理全部子系统的旧备份（每个保留最新 %s 份）' "$(num "$arg")"
			else printf '清理子系统「%s」的旧备份（保留最新 %s 份）' "$label" "$(num "$arg")"; fi ;;
		clean-backups-older)
			if [ "$sub" = "*" ] || [ -z "$sub" ]; then printf '清理全部子系统中 %s 天前的备份' "$(num "$arg")"
			else printf '清理子系统「%s」中 %s 天前的备份' "$label" "$(num "$arg")"; fi ;;
		clean-caches)
			if [ "$sub" = "*" ] || [ -z "$sub" ]; then printf '清理全部子系统的包管理器缓存'
			else printf '清理子系统「%s」的包管理器缓存' "$label"; fi ;;
		clean-sandbox-cache) printf '清理沙箱基础环境缓存' ;;
		clean-sandbox-logs) printf '清理已结束沙箱的日志' ;;
		exec)
			cmd=$(lbx_job_short "$arg" 56)
			if [ "$where" = "sub" ]; then printf '在子系统「%s」执行命令：%s' "$label" "$cmd"
			else printf '在宿主（OpenWrt）执行命令：%s' "$cmd"; fi ;;
		*) printf '%s' "$action" ;;
	esac
}

# ---------- CLI ----------
cmd_job_add() {
	require_root
	lbx_job_parse_opts "$@"
	lbx_job_validate || return 1
	local id
	id=$(lbx_job_new_id)
	lbx_job_save_uci "$id" || { lbx_job_fail "无法写入配置"; return 1; }
	uci commit linuxbox 2>/dev/null || true
	lbx_job_state_resched "$id" "$JB_SCHED" "$JB_HOUR" "$JB_MINUTE" "$JB_WEEKDAY" "$JB_DAY" "$JB_EVERY" "$JB_UNIT" 1
	lbx_job_cron_sync
	log "job add: $id $JB_NAME ($JB_SCHED -> $JB_ACTION)"
	printf '{"ok":true,"id":%s,"name":%s}\n' "$(jstr "$id")" "$(jstr "$JB_NAME")"
	return 0
}

cmd_job_set() {
	require_root
	local id="${1:-}"; [ -n "$id" ] && shift
	lbx_job_id_ok "$id" || { lbx_job_fail "非法任务 ID"; return 1; }
	local row c_name c_sched c_hour c_minute c_weekday c_day c_every c_unit c_action c_sub c_arg c_where c_enabled
	row=$(lbx_job_row "$id")
	[ -n "$row" ] || { lbx_job_fail "任务不存在: $id"; return 1; }
	IFS='|' read -r _ c_name c_sched c_hour c_minute c_weekday c_day c_every c_unit c_action c_sub c_arg c_where c_enabled <<EOF_CUR
$row
EOF_CUR
	lbx_job_parse_opts "$@"
	[ "$JB_G_NAME" = 1 ] || JB_NAME="$c_name"
	[ "$JB_G_SCHED" = 1 ] || JB_SCHED="$c_sched"
	[ "$JB_G_HOUR" = 1 ] || JB_HOUR="$c_hour"
	[ "$JB_G_MINUTE" = 1 ] || JB_MINUTE="$c_minute"
	[ "$JB_G_WEEKDAY" = 1 ] || JB_WEEKDAY="$c_weekday"
	[ "$JB_G_DAY" = 1 ] || JB_DAY="$c_day"
	[ "$JB_G_EVERY" = 1 ] || JB_EVERY="$c_every"
	[ "$JB_G_UNIT" = 1 ] || JB_UNIT="$c_unit"
	[ "$JB_G_ACTION" = 1 ] || JB_ACTION="$c_action"
	[ "$JB_G_SUB" = 1 ] || JB_SUB="$c_sub"
	[ "$JB_G_ARG" = 1 ] || JB_ARG="$c_arg"
	[ "$JB_G_WHERE" = 1 ] || JB_WHERE="$c_where"
	[ "$JB_G_ENABLED" = 1 ] || JB_ENABLED="$c_enabled"
	[ -n "$JB_ENABLED" ] || JB_ENABLED=1
	lbx_job_validate || return 1
	lbx_job_save_uci "$id" || { lbx_job_fail "无法写入配置"; return 1; }
	uci commit linuxbox 2>/dev/null || true
	lbx_job_state_resched "$id" "$JB_SCHED" "$JB_HOUR" "$JB_MINUTE" "$JB_WEEKDAY" "$JB_DAY" "$JB_EVERY" "$JB_UNIT" 1
	lbx_job_cron_sync
	log "job set: $id $JB_NAME ($JB_SCHED -> $JB_ACTION, enabled=$JB_ENABLED)"
	printf '{"ok":true,"id":%s,"name":%s}\n' "$(jstr "$id")" "$(jstr "$JB_NAME")"
	return 0
}

cmd_job_rm() {
	require_root
	local id="${1:-}"
	lbx_job_id_ok "$id" || { lbx_job_fail "非法任务 ID"; return 1; }
	[ -n "$(uci -q get "linuxbox.$id" 2>/dev/null)" ] || { lbx_job_fail "任务不存在: $id"; return 1; }
	if lbx_job_is_running "$id"; then lbx_job_fail "任务正在运行中，请稍后再删除"; return 1; fi
	uci -q delete "linuxbox.$id" 2>/dev/null
	uci commit linuxbox 2>/dev/null || true
	rm -f "$(lbx_job_root)/state/$id" "$(lbx_job_root)/logs/$id.log" 2>/dev/null || true
	lbx_job_cron_sync
	log "job rm: $id"
	printf '{"ok":true,"id":%s}\n' "$(jstr "$id")"
	return 0
}

cmd_job_run() {
	require_root
	local id="${1:-}"
	lbx_job_id_ok "$id" || { lbx_job_fail "非法任务 ID"; return 1; }
	[ "$(uci -q get "linuxbox.$id" 2>/dev/null)" = "job" ] || { lbx_job_fail "任务不存在: $id"; return 1; }
	lbx_job_run_one "$id" manual
	local rc=$?
	if [ "$rc" = "2" ]; then lbx_job_fail "任务正在运行中，请稍候"; return 1; fi
	lbx_job_state_load "$id"
	printf '{"ok":true,"run_ok":%s,"msg":%s,"duration":%s,"last_run":%s,"last_time":%s}\n' \
		"$([ "$JST_LAST_OK" = "1" ] && echo true || echo false)" \
		"$(jstr "$JST_LAST_MSG")" \
		"$(num "$JST_LAST_DUR")" \
		"$(num "$JST_LAST_RUN")" \
		"$(jstr "$(lbx_fmt_mtime "$JST_LAST_RUN")")"
	return 0
}

cmd_job_log() {
	local id="${1:-}"
	lbx_job_id_ok "$id" || { lbx_job_fail "非法任务 ID"; return 1; }
	[ -n "$(uci -q get "linuxbox.$id" 2>/dev/null)" ] || { lbx_job_fail "任务不存在: $id"; return 1; }
	local logf txt size
	logf="$(lbx_job_root)/logs/$id.log"
	txt=""; size=0
	if [ -f "$logf" ]; then
		size=$(wc -c < "$logf" 2>/dev/null | tr -d ' ')
		txt=$(tail -c 8000 "$logf" 2>/dev/null)
	fi
	printf '{"ok":true,"log":%s,"size":%s}\n' "$(jstr "$txt")" "$(num "${size:-0}")"
	return 0
}

cmd_job_list() {
	local now first id nm sched hour minute weekday day every unit action sub arg where enabled
	local jrow nrow sched_txt action_txt running cron_run cron_blk
	now=$(date +%s)
	if lbx_job_cron_running; then cron_run=true; else cron_run=false; fi
	if lbx_job_cron_has_block; then cron_blk=true; else cron_blk=false; fi
	printf '{"ok":true,"now":%s,"cron_running":%s,"cron_block":%s,"jobs":[' "$now" "$cron_run" "$cron_blk"
	first=1
	while IFS='|' read -r id nm sched hour minute weekday day every unit action sub arg where enabled; do
		[ -n "$id" ] || continue
		lbx_job_state_load "$id"
		running=false
		if lbx_job_is_running "$id"; then running=true; fi
		sched_txt=$(lbx_job_sched_text "$sched" "$hour" "$minute" "$weekday" "$day" "$every" "$unit")
		action_txt=$(lbx_job_action_text "$action" "$sub" "$arg" "$where")
		[ "$first" = 1 ] || printf ','
		first=0
		printf '\n  {"id":%s,"name":%s,"sched":%s,"hour":%s,"minute":%s,"weekday":%s,"day":%s,"every":%s,"unit":%s,"action":%s,"sub":%s,"sub_name":%s,"arg":%s,"where":%s,"enabled":%s,"sched_text":%s,"action_text":%s,"running":%s,"last_run":%s,"last_ok":%s,"last_msg":%s,"last_dur":%s,"last_time":%s,"next_due":%s,"next_time":%s,"runs":%s}' \
			"$(jstr "$id")" "$(jstr "$nm")" "$(jstr "$sched")" "$(num "$hour")" "$(num "$minute")" "$(num "$weekday")" "$(num "$day")" "$(num "$every")" "$(jstr "$unit")" \
			"$(jstr "$action")" "$(jstr "$sub")" "$(jstr "$(lbx_job_sub_label "$sub")")" "$(jstr "$arg")" "$(jstr "$where")" \
			"$(bool "${enabled:-1}")" "$(jstr "$sched_txt")" "$(jstr "$action_txt")" "$running" \
			"$(num "$JST_LAST_RUN")" "$(bool "$JST_LAST_OK")" "$(jstr "$JST_LAST_MSG")" "$(num "$JST_LAST_DUR")" "$(jstr "$(lbx_fmt_mtime "$JST_LAST_RUN")")" \
			"$(num "$JST_NEXT_DUE")" "$(jstr "$(lbx_fmt_mtime "$JST_NEXT_DUE")")" "$(num "$JST_RUNS")"
	done <<EOF_JOBS
$(lbx_job_rows)
EOF_JOBS
	printf '\n],"subsystems":['
	first=1
	local rx dd sd ns2 inst runv
	while IFS='|' read -r id nm dd ns2 _rest; do
		[ -n "$id" ] || continue
		if [ "$id" = "main" ]; then rx="linuxbox"; else rx="${id#sub_}"; fi
		sd=$(lbx_state_dir "$rx")
		inst=false; runv=false
		if [ -x "$dd/rootfs/bin/sh" ]; then
			inst=true
			lbx_sub_running_by "$rx" "$ns2" "$sd" && runv=true
		fi
		[ "$first" = 1 ] || printf ','
		first=0
		printf '\n  {"id":%s,"name":%s,"installed":%s,"running":%s}' "$(jstr "$rx")" "$(jstr "$nm")" "$inst" "$runv"
	done <<EOF_SUBS
$(sub_rows)
EOF_SUBS
	printf '\n]}\n'
	return 0
}

cmd_job() {
	case "${1:-}" in
		list) shift; cmd_job_list "$@" ;;
		add) shift; cmd_job_add "$@" ;;
		set) shift; cmd_job_set "$@" ;;
		rm) shift; cmd_job_rm "$@" ;;
		run) shift; cmd_job_run "$@" ;;
		log) shift; cmd_job_log "$@" ;;
		tick) shift; cmd_job_tick "$@" ;;
		apply) shift; lbx_job_cron_sync ;;
		*) lbx_job_fail "用法: linuxbox job list|add|set|rm|run|log|tick|apply" ;;
	esac
}
