#!/bin/sh
# LinuxBox 硬盘识别与解析（供 linuxbox、install.sh 共用，只读扫描，不做挂载/写操作）
#
# 自动识别：
#   1. internal  : 内置存储（OpenWrt 系统盘 / overlay 所在文件系统，默认数据目录 /opt/linuxbox）
#   2. mounted   : 已挂载的外置/数据磁盘分区（ext4/f2fs/xfs/btrfs 可用；exfat/ntfs/vfat 会列出但不可选）
#   3. unmounted : 存在但未挂载的磁盘分区（ext4/f2fs/xfs/btrfs，选择后由安装器自动挂载到 /mnt/lbx-<名>）
#
# 扫描结果每条记录一行，字段以 | 分隔：
#   id|kind|dev|fs|model|size_kb|free_kb|mount|data_dir|internal|selectable|reason|removable|uuid
#   free_kb = -1 表示尚未挂载、暂时无法统计可用空间（以 size_kb 作为容量上限）
#
# 依赖 OpenWrt 自带的 /proc/self/mountinfo、/sys/class/block、df、dd、hexdump（均为 busybox 默认组件）

# 字段清理：去首尾空白，分隔符/换行替换为空格
lbx_disks_clean() {
	tr '|\r\n' '   ' 2>/dev/null | sed 's/^[[:space:]]*//; s/[[:space:]]*$//'
}

# 以 majmin（如 8:2）查块设备名（如 sda2）
lbx_majmin_dev() {
	_p=$(readlink -f "/sys/dev/block/$1" 2>/dev/null) || return 1
	[ -n "$_p" ] || return 1
	echo "${_p##*/}"
}

# 分区所属整盘名（sda2 -> sda，mmcblk0p1 -> mmcblk0）
lbx_disk_diskname() {
	if [ -f "/sys/class/block/$1/partition" ]; then
		_p=$(readlink -f "/sys/class/block/$1" 2>/dev/null)
		[ -n "$_p" ] || return 1
		basename "$(dirname "$_p")"
	else
		echo "$1"
	fi
}

lbx_disk_model() {
	_d=$(lbx_disk_diskname "$1" 2>/dev/null) || return 1
	_m=""
	if [ -r "/sys/block/$_d/device/model" ]; then
		_m=$(tr -d '\r\n' < "/sys/block/$_d/device/model" 2>/dev/null | lbx_disks_clean)
	fi
	if [ -z "$_m" ] && [ -r "/sys/block/$_d/device/name" ]; then
		_m=$(tr -d '\r\n' < "/sys/block/$_d/device/name" 2>/dev/null | lbx_disks_clean)
	fi
	echo "$_m"
}

lbx_disk_removable() {
	_d=$(lbx_disk_diskname "$1" 2>/dev/null) || { echo 0; return; }
	_r=$(cat "/sys/block/$_d/removable" 2>/dev/null)
	case "$_r" in 1) echo 1 ;; *) echo 0 ;; esac
}

# 读取设备指定偏移的十六进制字节串
lbx_hexat() {
	dd if="$1" bs=1 skip="$2" count="$3" 2>/dev/null | hexdump -v -e '1/1 "%02x"' | tr -d '\r\n'
}

# 识别文件系统类型（不依赖 blkid / block）：
#   ext4 / f2fs / btrfs / xfs / exfat / vfat / ntfs / swap，未识别返回空
lbx_fs_sniff() {
	_dv="$1"
	[ -b "$_dv" ] || return 1
	_h=$(lbx_hexat "$_dv" 0 4)
	[ -n "$_h" ] || return 1
	[ "$_h" = "58465342" ] && { echo xfs; return 0; }                     # XFSB
	_h=$(lbx_hexat "$_dv" 3 8)
	[ "$_h" = "4558464154202020" ] && { echo exfat; return 0; }           # EXFAT   
	[ "$_h" = "4e54465320202020" ] && { echo ntfs; return 0; }            # NTFS    
	_h=$(lbx_hexat "$_dv" 54 5)
	case "$_h" in 4641543132|4641543136|4641542020) echo vfat; return 0 ;; esac  # FAT12/FAT16
	_h=$(lbx_hexat "$_dv" 82 5)
	[ "$_h" = "4641543332" ] && { echo vfat; return 0; }                  # FAT32
	_h=$(lbx_hexat "$_dv" 1080 2)
	[ "$_h" = "53ef" ] && { echo ext4; return 0; }                        # ext2/3/4 magic 0xEF53
	_h=$(lbx_hexat "$_dv" 1024 4)
	[ "$_h" = "1020f5f2" ] && { echo f2fs; return 0; }                    # f2fs magic 0xF2F52010
	# btrfs: 64KB 处超级块，magic 在块内偏移 64
	_h=$(dd if="$_dv" bs=1024 skip=64 count=1 2>/dev/null | dd bs=1 skip=64 count=8 2>/dev/null | hexdump -v -e '1/1 "%02x"' | tr -d '\r\n')
	[ "$_h" = "5f42485266535f4d" ] && { echo btrfs; return 0; }           # _BHRfS_M
	# swap: 第一页最后 10 字节为 SWAPSPACE2
	_h=$(lbx_hexat "$_dv" 4086 10)
	[ "$_h" = "53574150535041434532" ] && { echo swap; return 0; }
	return 0
}

lbx_fs_supported() {
	case "$1" in ext2|ext3|ext4|f2fs|btrfs|xfs) return 0 ;; esac
	return 1
}

# 统一显示名：ext2/ext3/ext4 都按 ext4 展示
lbx_fs_okname() {
	case "$1" in ext2|ext3|ext4) echo ext4 ;; *) echo "$1" ;; esac
}

# 读取 ext2/3/4 UUID（用于重启后盘符漂移时按 UUID 找盘）
lbx_ext_uuid() {
	[ -b "$1" ] || return 1
	[ "$(lbx_hexat "$1" 1080 2)" = "53ef" ] || return 1
	_h=$(lbx_hexat "$1" 1128 16)
	[ "${#_h}" = 32 ] || return 1
	case "$_h" in *[!0]*) ;; *) return 1 ;; esac
	printf '%s-%s-%s-%s-%s\n' \
		"$(printf '%s' "$_h" | cut -c1-8)" "$(printf '%s' "$_h" | cut -c9-12)" \
		"$(printf '%s' "$_h" | cut -c13-16)" "$(printf '%s' "$_h" | cut -c17-20)" \
		"$(printf '%s' "$_h" | cut -c21-32)"
}

# 按 ext UUID 在所有块设备中找当前设备名（输出如 sdb1）
lbx_find_ext_uuid() {
	[ -n "$1" ] || return 1
	for _b in /sys/class/block/*; do
		_n=${_b##*/}
		case "$_n" in loop*|ram*|zram*|nbd*|dm-*|md*|mtdblock*|sr*|fd*) continue ;; esac
		[ -b "/dev/$_n" ] || continue
		_u=$(lbx_ext_uuid "/dev/$_n" 2>/dev/null) || continue
		if [ "$_u" = "$1" ]; then echo "$_n"; return 0; fi
	done
	return 1
}

# 从 /proc/self/mountinfo 取挂载点信息：输出 "majmin fstype source"
lbx_mountinfo_get() {
	awk -v mp="$1" -F' - ' '
		{
			split($1, a, " ");
			if (a[5] == mp) { split($2, b, " "); print a[3], b[1], b[2]; exit }
		}' /proc/self/mountinfo 2>/dev/null
}

# ---------- 三个扫描函数（各输出若干条记录，见文件头字段说明） ----------

# 内置存储：/opt 所在文件系统（支持 overlay 根，取其上层分区）
lbx_disks_internal() {
	_dft=$(df -Pk /opt 2>/dev/null | awk 'NR==2{print $2" "$4" "$6}')
	[ -n "$_dft" ] || _dft=$(df -Pk / 2>/dev/null | awk 'NR==2{print $2" "$4" "$6}')
	[ -n "$_dft" ] || return 0
	set -- $_dft
	_tot=${1:-0}; _free=${2:-0}; _mp=${3:-/}
	[ -n "$_mp" ] || _mp="/"
	_mi=$(lbx_mountinfo_get "$_mp")
	set -- $_mi
	_mm=${1:-}; _fs=${2:-}; _src=${3:-}
	# 根为 overlay 时取 /overlay（upperdir 所在分区）作为内置存储的物理盘
	if [ "$_fs" = "overlay" ]; then
		_bi=$(lbx_mountinfo_get /overlay)
		if [ -n "$_bi" ]; then set -- $_bi; _mm=${1:-}; _fs=${2:-}; _src=${3:-}; fi
	fi
	[ -n "$_fs" ] || _fs="unknown"
	_dev=""
	case "$_mm" in *:*) _dev=$(lbx_majmin_dev "$_mm" 2>/dev/null || true) ;; esac
	[ -n "$_dev" ] || _dev="overlay"
	_model=$(lbx_disk_model "$_dev" 2>/dev/null || true)
	_fsok=1; _reason=""
	case "$_fs" in squashfs|iso9660|udf|tmpfs) _fsok=0; _reason="不支持的文件系统 $_fs" ;; esac
	_uuid=""
	case "$_fs" in ext2|ext3|ext4) _uuid=$(lbx_ext_uuid "/dev/$_dev" 2>/dev/null || true) ;; esac
	printf 'internal|internal|/dev/%s|%s|%s|%s|%s|%s|/opt/linuxbox|1|%s|%s|0|%s\n' \
		"$_dev" "$_fs" "$_model" "$_tot" "$_free" "$_mp" "$_fsok" "$_reason" "$_uuid"
}

# 已挂载的外置/数据分区
lbx_disks_mounted() {
	awk -F' - ' '
		{
			split($1, a, " ");
			split($2, b, " ");
			print a[5] "|" a[3] "|" b[1] "|" b[2];
		}' /proc/self/mountinfo 2>/dev/null | while IFS='|' read -r _mp _mm _fs _src; do
		[ -n "$_mp" ] || continue
		case "$_mm" in ''|0:*) continue ;; esac
		case "$_mp" in
			/|/boot|/boot/*|/rom|/rom/*|/overlay|/overlay/*|/tmp|/tmp/*|/dev|/dev/*|/proc|/proc/*|/sys|/sys/*|/run|/run/*|/usr|/usr/*|/var|/var/*) continue ;;
		esac
		case "$_mp" in /opt/linuxbox|/opt/linuxbox/*) continue ;; esac
		if [ -n "$DATA_DIR" ]; then
			case "$_mp" in "$DATA_DIR"|"$DATA_DIR"/*) continue ;; esac
		fi
		case "$_mp" in */rootfs|*/rootfs/*) continue ;; esac
		_n=$(lbx_majmin_dev "$_mm" 2>/dev/null || true)
		[ -n "$_n" ] || continue
		[ -b "/dev/$_n" ] || continue
		[ "$(cat "/sys/class/block/$_n/ro" 2>/dev/null)" = "1" ] && continue
		_rem=$(lbx_disk_removable "$_n" 2>/dev/null || echo 0)
		_model=$(lbx_disk_model "$_n" 2>/dev/null || true)
		_dft=$(df -Pk "$_mp" 2>/dev/null | awk 'NR==2{print $2" "$4}')
		set -- $_dft
		_tot=${1:-0}; _free=${2:-0}
		_fs=$(lbx_fs_okname "$_fs")
		_fsok=1; _reason=""
		if ! lbx_fs_supported "$_fs"; then
			_fsok=0; _reason="不支持 $_fs 文件系统（需 ext4 / f2fs）"
		fi
		case "$_fs" in fuseblk|fuse*) _fsok=0; _reason="不支持 FUSE 文件系统（需内核 ext4 / f2fs）" ;; esac
		_dd="${_mp%/}/linuxbox"
		_uuid=""
		case "$_fs" in ext4) _uuid=$(lbx_ext_uuid "/dev/$_n" 2>/dev/null || true) ;; esac
		printf 'mnt:%s|mounted|/dev/%s|%s|%s|%s|%s|%s|%s|0|%s|%s|%s|%s\n' \
			"$_mp" "$_n" "$_fs" "$_model" "$_tot" "$_free" "$_mp" "$_dd" \
			"$_fsok" "$_reason" "$_rem" "$_uuid"
	done
}

# 未挂载的磁盘/分区
lbx_disks_unmounted() {
	_mounted=$(awk -F' - ' '{split($1, a, " "); print a[3]}' /proc/self/mountinfo 2>/dev/null | tr '\n' ' ')
	for _bd in /sys/block/*; do
		[ -d "$_bd" ] || continue
		_dn=${_bd##*/}
		case "$_dn" in loop*|ram*|zram*|nbd*|dm-*|md*|mtdblock*|sr*|fd*) continue ;; esac
		_cands=""
		for _p in "$_bd"/"$_dn"*; do
			[ -f "$_p/partition" ] && _cands="$_cands $(basename "$_p")"
		done
		# 整盘直接格式化（无分区表）的情况
		[ -n "$_cands" ] || _cands="$_dn"
		for _n in $_cands; do
			[ -b "/dev/$_n" ] || continue
			[ "$(cat "/sys/class/block/$_n/ro" 2>/dev/null)" = "1" ] && continue
			_mm=$(cat "/sys/class/block/$_n/dev" 2>/dev/null || true)
			[ -n "$_mm" ] || continue
			case " $_mounted " in *" $_mm "*) continue ;; esac
			_sz=$(cat "/sys/class/block/$_n/size" 2>/dev/null || true)
			[ -n "$_sz" ] || continue
			_kb=$(( _sz * 512 / 1024 ))
			[ "$_kb" -ge 32768 ] || continue   # 忽略 <32MB 的引导/保留小分区
			_fs=$(lbx_fs_sniff "/dev/$_n" 2>/dev/null || true)
			[ "$_fs" = "swap" ] && continue
			_rem=$(lbx_disk_removable "$_n" 2>/dev/null || echo 0)
			_model=$(lbx_disk_model "$_n" 2>/dev/null || true)
			_fsok=1; _reason=""; _uuid=""
			if [ -z "$_fs" ]; then
				_fs="未格式化"; _fsok=0; _reason="未识别到文件系统，需先格式化为 ext4 / f2fs"
			else
				_fs=$(lbx_fs_okname "$_fs")
				if lbx_fs_supported "$_fs"; then
					case "$_fs" in ext4) _uuid=$(lbx_ext_uuid "/dev/$_n" 2>/dev/null || true) ;; esac
				else
					_fsok=0; _reason="不支持 $_fs 文件系统（需格式化为 ext4 / f2fs）"
				fi
			fi
			_mnt="/mnt/lbx-$_n"
			printf 'dev:/dev/%s|unmounted|/dev/%s|%s|%s|%s|-1|%s|%s|0|%s|%s|%s|%s\n' \
				"$_n" "$_n" "$_fs" "$_model" "$_kb" "$_mnt" "$_mnt/linuxbox" \
				"$_fsok" "$_reason" "$_rem" "$_uuid"
		done
	done
}

# 扫描全部硬盘：内置存储 -> 已挂载外置 -> 未挂载分区
lbx_disks_scan() {
	lbx_disks_internal
	lbx_disks_mounted
	lbx_disks_unmounted
}

# 按 id 解析硬盘记录，设置 DSK_* 变量；找不到返回 1
lbx_disk_resolve() {
	_want="$1"
	[ -n "$_want" ] || return 1
	_rec=$(lbx_disks_scan 2>/dev/null | awk -F'|' -v id="$_want" '$1 == id { print; exit }')
	[ -n "$_rec" ] || return 1
	DSK_ID=""; DSK_KIND=""; DSK_DEV=""; DSK_FS=""; DSK_MODEL=""; DSK_SIZE_KB=0; DSK_FREE_KB=0
	DSK_MOUNT=""; DSK_DATA_DIR=""; DSK_INTERNAL=0; DSK_SELECTABLE=0; DSK_REASON=""; DSK_REMOVABLE=0; DSK_UUID=""
	DSK_NEED_MOUNT=0
	IFS='|' read -r DSK_ID DSK_KIND DSK_DEV DSK_FS DSK_MODEL DSK_SIZE_KB DSK_FREE_KB DSK_MOUNT DSK_DATA_DIR \
		DSK_INTERNAL DSK_SELECTABLE DSK_REASON DSK_REMOVABLE DSK_UUID <<EOF
$_rec
EOF
	[ "$DSK_KIND" = "unmounted" ] && DSK_NEED_MOUNT=1
	return 0
}
