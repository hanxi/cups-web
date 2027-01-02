#!/bin/sh
# cups-autosetup —— CUPS 打印机自动发现与驱动分级匹配
#
# 决策优先级（可逐级开关）：
#   1. 专用 PPD    —— PPD 库中 *1284DeviceID / *ModelName / *NickName 与设备对得上的
#   2. 免驱        —— IPP Everywhere（lpadmin -m everywhere）
#   3. 通用兜底    —— 按 device-id 的 CMD 选 Generic PostScript / PCL / PWG 光栅
#
# 用法：
#   cups-autosetup.sh --once [--dry-run]   跑一轮（默认）
#   cups-autosetup.sh --watch              常驻轮询
#   cups-autosetup.sh --status             看处理记录
#   cups-autosetup.sh --forget all         清空记录（不动队列）
#   cups-autosetup.sh --index              重建 PPD 索引
#
# 原则：只新建、不删不改已有队列；同一 URI 或同一机型只建一个队列。

set -u
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

CONF=${AUTOSETUP_CONF:-/etc/cups-autosetup.conf}
[ -r "$CONF" ] && . "$CONF"

WATCH_INTERVAL=${WATCH_INTERVAL:-60}
QUEUE_PREFIX=${QUEUE_PREFIX:-AUTO-}
ENABLE_SPECIALIST=${ENABLE_SPECIALIST:-1}
ENABLE_DRIVERLESS=${ENABLE_DRIVERLESS:-1}
ENABLE_FALLBACK=${ENABLE_FALLBACK:-1}
MIN_SCORE=${MIN_SCORE:-70}
STATE_DIR=${STATE_DIR:-/var/lib/cups-autosetup}
LOG_FILE=${LOG_FILE:-/var/log/cups-autosetup.log}
RULES_FILE=${RULES_FILE:-/etc/cups-autosetup.rules}
PPD_DIRS=${PPD_DIRS:-"/usr/share/cups/model /usr/share/ppd /etc/cups/ppd"}
DEDUP_BY_MODEL=${DEDUP_BY_MODEL:-0}
SKIP_IF_MODEL_QUEUED=${SKIP_IF_MODEL_QUEUED:-1}
EXCLUDE_URI_RE=${EXCLUDE_URI_RE:-'^(file|serial|cups-brf|cups-pdf|hp|hpfax|beh|hplip)'}
# 1 = 不自动建"局域网里 CUPS 分享出来的队列"（那些不是物理打印机）
EXCLUDE_CUPS_SHARED=${EXCLUDE_CUPS_SHARED:-1}
# 查 DNS-SD TXT 判分享时，avahi-browse 最多等几秒
AVAHI_TIMEOUT=${AVAHI_TIMEOUT:-6}
# 1 = 采信厂商 backend（cnijbe2/cnusbufr2 之类）报出来的型号，作为"型号裁判"
#     厂商自己在 Linux 上就是靠 device-id / SNMP 认型号的（实测 cnusbufr2 里只有 MFG:/MDL:），
#     所以它报的型号比 PPD 打分更权威；device-id 缺失或报 Generic 时尤其有用
VENDOR_VIEW=${VENDOR_VIEW:-1}
# 跑哪几个厂商 backend 取型号视图（空格分隔，不存在会自动跳过）
VENDOR_BACKENDS=${VENDOR_BACKENDS:-"cnijbe2 cnusbufr2"}
# 每个厂商 backend 最多跑几秒（它们会去扫网段，别拖住轮询）
VENDOR_TIMEOUT=${VENDOR_TIMEOUT:-10}
# 厂商视图缓存多久有效（秒）；厂商 backend 枚举慢，没必要每轮都跑
VENDOR_TTL=${VENDOR_TTL:-300}
# 1 = 机型闸遇到"两边都有可比硬身份"时，允许用"MAC/序列号对不上"证明同型号的第二台（默认）
#     三条同时满足才放行：本设备有 mac:/sn: + 同型号既有队列也有 mac:/sn: + 两边都对不上。
#     只有 IP、或只有佳能式序列号派生 uuid 都不算硬身份，保守跳过。
# 0 = 严格按机型去重：同型号只保留一个队列（旧行为）
MODEL_GATE_IF_PHYS_UNKNOWN=${MODEL_GATE_IF_PHYS_UNKNOWN:-1}
# 事件模式下探测 USB 拓扑变化的间隔（秒）。只是几次 ls，成本可以忽略，
# 所以给得很小：USB 打印机插上去 2~3 秒内就会触发一轮，不用等 WATCH_INTERVAL。
EVENT_INTERVAL=${EVENT_INTERVAL:-3}
# ---- PPD 后补升级（已有队列改用后来才装上的驱动）----
# 1 = PPD 索引发现新 PPD 时，自动检查已有队列能不能从免驱/通用兜底换成专用 PPD（默认开）
# 0 = 只在手工执行 --upgrade-ppd 时才检查
AUTO_UPGRADE_PPD=${AUTO_UPGRADE_PPD:-1}
# 只动这些前缀的队列；留空或 * = 所有队列（默认）。填 AUTO- 就只动自己建的那批
UPGRADE_PPD_PREFIXES=${UPGRADE_PPD_PREFIXES:-*}
# 哪些建队方式允许被自动换 PPD；specialist/vendor-ppd/rule 属于已经用了专用 PPD，
# 默认只升不降（要连它们一起换得 --force）
UPGRADE_PPD_METHODS=${UPGRADE_PPD_METHODS:-"driverless fallback"}
# 队列 PPD 的落盘目录
PPD_STATE_DIR=${PPD_STATE_DIR:-/etc/cups/ppd}
# ---- 防覆盖：手动改过的队列不许再被自动换 PPD ----
# 1 = 换 PPD 前先核对"当前 PPD 还是不是脚本当初写进去的那份"，
#     不是就认定有人手动改过，当场冻结该队列并写进 pinned.tsv，以后再也不动（默认开）
# 0 = 不核对（旧行为，手动改过的会被下次 PPD 库变动覆盖）
AUTO_FREEZE_MANUAL=${AUTO_FREEZE_MANUAL:-1}
# 显式冻结清单：空格分隔的队列名，支持通配（例如 "AUTO-* Canon_G4010_*"）。
# 这里的队列永远不被自动换 PPD（--force 也不行），要解冻用 --unpin
PINNED_QUEUES=${PINNED_QUEUES:-}
DRY_RUN=${DRY_RUN:-0}

INDEX="$STATE_DIR/ppd.index"
STATE="$STATE_DIR/handled.tsv"
VENDOR_VIEW_FILE="$STATE_DIR/vendor.view"
APPLIED="$STATE_DIR/ppd.applied.tsv" # 队列<TAB>脚本写入时 PPD 的 md5<TAB>PPD 名
PIN="$STATE_DIR/pinned.tsv"          # 队列<TAB>冻结时间<TAB>原因

log() {
	line="$(date '+%Y-%m-%d %H:%M:%S') [$$] $*"
	printf '%s\n' "$line"
	[ -n "${LOG_FILE:-}" ] && printf '%s\n' "$line" >>"$LOG_FILE" 2>/dev/null
}

rotate_log() {
	[ -f "$LOG_FILE" ] || return 0
	size=$(wc -c <"$LOG_FILE" 2>/dev/null || echo 0)
	if [ "$size" -gt 5242880 ]; then
		tail -n 2000 "$LOG_FILE" >"$LOG_FILE.tmp" 2>/dev/null && mv "$LOG_FILE.tmp" "$LOG_FILE"
	fi
}

norm() {
	printf '%s' "$1" | tr 'A-Z' 'a-z' | tr -c 'a-z0-9' ' ' | tr -s ' ' | sed 's/^ *//; s/ *$//'
}

# 机型名归一，并剥掉尾部固件版本号（"canon g4010 series 1 110" -> "canon g4010 series"）
norm_model() {
	norm "$1" | sed -E 's/ [0-9]+([ .][0-9]+)*$//'
}

san_name() {
	printf '%s' "$1" | sed 's/[^A-Za-z0-9]\+/_/g; s/^_*//; s/_*$//' | cut -c1-40
}

# URI -> 物理设备标识，用于“同一台机器的多条 URI 只建一个队列”
#   dnssd/ipp/ipps/http(s): 取服务名（去掉 ._ipp._tcp.local 之类后缀），
#     这样 dnssd://NAME._ipp._tcp.local 与 ipp://NAME._ipp._tcp.local 会合并
#   usb: 整条 URI（含序列号）
#   socket/lpd: 只取 IP
device_key() {
	case "$1" in
	dnssd://* | ipp://* | ipps://* | http://* | https://*)
		printf '%s' "$1" |
			sed -E 's#^[a-z]+://##; s#/.*$##; s#\._(ipp|ipps|pdl-datastream|printer|socket)\._tcp\.local\.?$##'
		;;
	usb://*)
		printf '%s' "$1"
		;;
	cnijbe2://*)
		# 厂商 backend 的 URI 形如 cnijbe2://Canon/?port=net&serial=5C-62-5A-DD-1B-DC
		# 只取 scheme 就会把同厂商所有机器都归一成 "Canon"，必须带序列号
		printf 'cnijbe2:%s' "$(printf '%s' "$1" | sed -n 's/.*[?&]serial=\([^&]*\).*/\1/p' | tr 'A-Z' 'a-z')"
		;;
	*://*)
		printf '%s' "$1" | sed -E 's#^[a-z]+://##; s#/.*$##; s#:.*$##'
		;;
	*)
		printf '%s' "$1"
		;;
	esac
}

hash6() {
	if command -v md5sum >/dev/null 2>&1; then
		printf '%s' "$1" | md5sum | cut -c1-6
	else
		printf '%s' "$1" | cksum | awk '{print $1}' | cut -c1-6
	fi
}

# ---- 局域网 CUPS 分享出来的队列（不是物理打印机） ----
# 判据（任一命中即算分享）：
#   1. URI 路径带 /printers/ 或 /classes/  —— CUPS 队列的 IPP 路径；物理机一般是 /ipp/print
#   2. URI 里带 _cups 子类型
#   3. DNS-SD 的 TXT 里有 rp=printers/… 或 …:631/printers/…（物理机是 rp=ipp/print）
# 第 3 条要跑 avahi-browse（默认超时 6 秒），所以只在真遇到候选设备时才加载一次，结果按轮缓存。
CUPS_SHARED_NAMES=""
CUPS_SHARED_LOADED=0

load_cups_shared_names() {
	CUPS_SHARED_LOADED=1
	command -v avahi-browse >/dev/null 2>&1 || return 0
	resp=$(timeout "${AVAHI_TIMEOUT:-6}" avahi-browse -rt _ipp._tcp 2>/dev/null)
	[ -n "$resp" ] || return 0
	CUPS_SHARED_NAMES=$(printf '%s\n' "$resp" | awk '
		function trim(s) { sub(/^[ \t]+/, "", s); sub(/[ \t]+$/, "", s); return s }
		/^=/ {
			name = $0
			sub(/^[^ \t]+[ \t]+[^ \t]+[ \t]+[^ \t]+[ \t]+/, "", name)
			sub(/[ \t]+Internet Printer.*$/, "", name)
			sub(/[ \t]+@ .*$/, "", name)
			name = trim(name)
			next
		}
		/^[ \t]*txt = \[/ {
			if (name == "") next
			if ($0 ~ /rp=printers\// || $0 ~ /:631\/printers\//) {
				if (!(name in done)) { print name; done[name] = 1 }
			}
			name = ""
		}')
}

is_cups_shared() {
	u=$1
	case "$u" in
	ipp://* | ipps://* | http://* | https://*)
		printf '%s' "$u" | grep -qE '/(printers|classes)(/|$)' && return 0
		;;
	esac
	printf '%s' "$u" | grep -q '_cups' && return 0
	case "$u" in
	dnssd://* | ipp://* | ipps://*)
		[ "$CUPS_SHARED_LOADED" = "1" ] || load_cups_shared_names
		[ -z "$CUPS_SHARED_NAMES" ] && return 1
		sn=$(printf '%s' "$u" |
			sed -E 's#^[a-z]+://##; s#/.*$##; s#\._(ipp|ipps|pdl-datastream|printer|socket)\._tcp.*$##')
		# %20 之类的百分号转义要还原成空格，才能和 avahi 的服务名对上。
		# 不用 printf '%b' 的 \xHH——dash 的 printf 不认，用 awk 按字节解更稳。
		sn=$(printf '%s' "$sn" | awk '{
			s = $0; out = "";
			while (match(s, /%[0-9A-Fa-f][0-9A-Fa-f]/)) {
				out = out substr(s, 1, RSTART - 1);
				h = toupper(substr(s, RSTART + 1, 2));
				hi = index("0123456789ABCDEF", substr(h, 1, 1)) - 1;
				lo = index("0123456789ABCDEF", substr(h, 2, 1)) - 1;
				out = out sprintf("%c", hi * 16 + lo);
				s = substr(s, RSTART + 3);
			}
			print out s
		}')
		printf '%s\n' "$CUPS_SHARED_NAMES" | grep -Fxq -- "$sn" && return 0
		;;
	esac
	return 1
}

# ---- 厂商 backend 视图（型号裁判）----
# cnijbe2 / cnusbufr2 这类厂商 backend 无参运行会自己枚举设备并报出型号：
#   network cnijbe2://Canon/?port=net&serial=5C-...-DC "Canon G4010 series" "Canon-G4010-series_5C-..."
# 厂商在 Linux 上认型号靠的就是 device-id / SNMP（不是 VID:PID），所以它报的型号最权威。
vendor_scan() {
	[ "$VENDOR_VIEW" = "1" ] || return 0
	if [ -s "$VENDOR_VIEW_FILE" ]; then
		_now=$(date +%s)
		_mt=$(date -r "$VENDOR_VIEW_FILE" +%s 2>/dev/null || echo 0)
		if [ "${_mt:-0}" -gt 0 ] && [ $((_now - _mt)) -lt "$VENDOR_TTL" ]; then
			return 0
		fi
	fi
	_tmp="$VENDOR_VIEW_FILE.tmp.$$"
	: >"$_tmp"
	for _b in $VENDOR_BACKENDS; do
		_bin="/usr/lib/cups/backend/$_b"
		[ -x "$_bin" ] || continue
		_out=$(timeout "$VENDOR_TIMEOUT" "$_bin" 2>/dev/null)
		[ -n "$_out" ] || continue
		printf '%s\n' "$_out" |
			sed -n 's#^[a-zA-Z]*[ \t]\{1,\}\([^ \t]*\)[ \t]*"\([^"]*\)"[ \t]*"\([^"]*\)".*#\1	\2	\3#p' >>"$_tmp"
	done
	if [ -s "$_tmp" ]; then
		mv "$_tmp" "$VENDOR_VIEW_FILE"
		log "厂商 backend 视图：$(wc -l <"$VENDOR_VIEW_FILE") 台（来源：$VENDOR_BACKENDS）"
	else
		rm -f "$_tmp"
		: >"$VENDOR_VIEW_FILE"
	fi
}

# 厂商视图里某条 URI 报的型号（没有则空）
vendor_model_of() {
	[ -s "$VENDOR_VIEW_FILE" ] || return 0
	awk -F'\t' -v u="$1" '$1 == u { print $2; exit }' "$VENDOR_VIEW_FILE"
}

# 厂商断言过的型号（归一），用于日志里标 "vendor-confirmed"
build_vendor_models() {
	: >"$STATE_DIR/vendor.models"
	[ -s "$VENDOR_VIEW_FILE" ] || return 0
	cut -f2 "$VENDOR_VIEW_FILE" | while IFS= read -r _m; do
		[ -n "$_m" ] || continue
		# norm_model 内部用 printf '%s'（不带换行），必须显式补 \n，否则会粘成一整行
		printf '%s\n' "$(norm_model "$_m")"
	done | sort -u >"$STATE_DIR/vendor.models"
}

# 厂商报的型号 -> PPD 索引里的精确命中（视同 95 分：低于 1284 device-id 精确匹配的 100，高于 ModelName 模糊命中）
match_ppd_assert() {
	[ -s "$INDEX" ] || return 1
	_nm=$(norm_model "$1")
	[ -n "$_nm" ] || return 1
	awk -F'\t' -v nm="$_nm" '
	{
		if ($3 == nm || $4 == nm) { print "95|" $1; found = 1; exit 0 }
	}
	END { exit(found ? 0 : 1) }' "$INDEX"
}

# ---- USB quirk 判定 ----
# usb:// 走的是标准 usb backend，这个 backend 会按 VID:PID 读 /usr/share/cups/usb/*.usb-quirks：
# soft-reset / unidir / no-reattach 影响能不能正常出纸，blacklist 则是"这台机器它不认"。
# usb:// URI 本身不带 VID:PID，所以拿型号名去 /sys/bus/usb/devices 反查。
quirk_hint() { # uri model
	case "$1" in usb://*) ;; *) return 0 ;; esac
	[ -d /sys/bus/usb/devices ] || return 0
	[ -n "${2:-}" ] || return 0
	_vid=""
	_pid=""
	for _d in /sys/bus/usb/devices/*; do
		[ -r "$_d/idVendor" ] || continue
		_p=$(cat "$_d/product" 2>/dev/null) || continue
		[ -n "$_p" ] || continue
		if [ "$(norm "$_p")" = "$(norm "$2")" ]; then
			_vid=$(cat "$_d/idVendor" 2>/dev/null)
			_pid=$(cat "$_d/idProduct" 2>/dev/null)
			break
		fi
	done
	[ -n "$_vid" ] && [ -n "$_pid" ] || return 0
	_q=$(grep -ih "^0x${_vid}[[:space:]]\+0x${_pid}" /usr/share/cups/usb/*.usb-quirks 2>/dev/null |
		sed 's/^0x[0-9a-fA-F]*[[:space:]]*0x[0-9a-fA-F]*[[:space:]]*//' | tr '\n' ' ')
	[ -n "$_q" ] && log "USB quirk（${_vid}:${_pid}）：${_q}"
	case " $_q " in
	*blacklist*)
		log "注意：${_vid}:${_pid} 在 CUPS usb-quirks 里被 blacklist，标准 usb backend 不会接管它"
		;;
	esac
}

# ---- USB 1284 device ID ----
# usb:// 这条通道上，lpinfo 给的 device-id 经常是空的，于是"专用 PPD"没得打分、"通用兜底"
# 也不知道该按 CMD 选哪个。IEEE 1284 device ID（MFG/MDL/CMD/DES 全串）能直接把这三样补齐。
# 三个来源，按可得性依次尝试（SYSFS_ROOT 只用于自检时指向假 sysfs，正常留空）：
#   1) usblp 占着设备时，内核已经把 1284 ID 读进 sysfs：/sys/class/usbmisc/lp*\/device/ieee1284_id
#      —— 这是唯一能给出 CMD/DES 的完整来源；
#   2) 少数内核把属性挂在 usb 设备或接口上：/sys/bus/usb/devices/*/ieee1284_id；
#   3) 一个都没有（常见：CUPS 用 libusb 抢占、usblp 被 detach）时，退回纯 sysfs 描述符
#      idVendor/idProduct/manufacturer/product/serial —— 拿不到 CMD，但至少型号是准的。
usb_devdir() { # usb:// URI -> sysfs 设备目录（拿不到就空）
	case "$1" in usb://*) ;; *) return 0 ;; esac
	_root=${SYSFS_ROOT:-}
	[ -d "$_root/sys/bus/usb/devices" ] || return 0
	_serial=$(printf '%s' "$1" | sed -n 's/.*[?&]serial=\([^&]*\).*/\1/p')
	_h=$(printf '%s' "$1" | sed -E 's#^usb://##; s#\?.*$##' | sed 's/%20/ /g; s/%2F/\//g')
	_mdl=$(printf '%s' "$_h" | sed 's#^[^/]*/##')
	# 1) 序列号最硬，直接认
	if [ -n "$_serial" ]; then
		for _d in "$_root"/sys/bus/usb/devices/*; do
			[ -r "$_d/serial" ] || continue
			if [ "$(cat "$_d/serial" 2>/dev/null)" = "$_serial" ]; then
				printf '%s\n' "$_d"
				return 0
			fi
		done
	fi
	# 2) 退回型号名（product 描述符）
	if [ -n "$_mdl" ]; then
		for _d in "$_root"/sys/bus/usb/devices/*; do
			[ -r "$_d/idVendor" ] || continue
			_p=$(cat "$_d/product" 2>/dev/null) || continue
			[ -n "$_p" ] || continue
			if [ "$(norm "$_p")" = "$(norm "$_mdl")" ]; then
				printf '%s\n' "$_d"
				return 0
			fi
		done
	fi
	# 3) 兜底：整机只有一个"接口类 0x07（printer）"的设备时用它。
	#    不能只看"非 hub 的 USB 设备只有一个"——U 盘、移动硬盘也在里面（170 上就有两块）。
	_n=0
	_only=""
	for _d in "$_root"/sys/bus/usb/devices/*; do
		[ -r "$_d/idVendor" ] || continue
		_ispr=0
		# 接口目录是设备的兄弟节点（4-1 -> 4-1:1.0），不是子目录
		for _i in "$_root"/sys/bus/usb/devices/"$(basename "$_d")":*/bInterfaceClass; do
			[ -r "$_i" ] || continue
			[ "$(cat "$_i" 2>/dev/null)" = "07" ] && _ispr=1
		done
		[ "$_ispr" = "1" ] || continue
		_n=$((_n + 1))
		_only=$_d
	done
	[ "$_n" = "1" ] && printf '%s\n' "$_only"
	return 0
}

usb_1284id() { # usb:// URI -> 1284 串（可能为空）
	case "$1" in usb://*) ;; *) return 0 ;; esac
	_root=${SYSFS_ROOT:-}
	_dev=$(usb_devdir "$1")
	_want=""
	[ -n "$_dev" ] && _want=$(basename "$_dev")
	# usblp 的类设备优先（含 CMD/DES 的完整串）
	for _l in "$_root"/sys/class/usbmisc/lp*; do
		[ -d "$_l" ] || continue
		[ -r "$_l/device/ieee1284_id" ] || continue
		if [ -n "$_want" ]; then
			_tgt=$(readlink -f "$_l/device" 2>/dev/null)
			case "$_tgt" in
			*"/$_want" | *"/$_want:"*) ;;
			*) continue ;;
			esac
		fi
		cat "$_l/device/ieee1284_id" 2>/dev/null
		return 0
	done
	# 接口/设备上的同名属性
	if [ -n "$_want" ]; then
		for _f in "$_root/sys/bus/usb/devices/$_want/ieee1284_id" "$_root"/sys/bus/usb/devices/"$_want":*/ieee1284_id; do
			[ -r "$_f" ] || continue
			cat "$_f" 2>/dev/null
			return 0
		done
	else
		for _f in "$_root"/sys/bus/usb/devices/*/ieee1284_id "$_root"/sys/bus/usb/devices/*/*/ieee1284_id; do
			[ -r "$_f" ] || continue
			cat "$_f" 2>/dev/null
			return 0
		done
	fi
	return 0
}

# 退路：用 sysfs 描述符拼一个最小 device-id（没有 CMD，但 MFG/MDL 是真的）
usb_sysinfo_id() { # usb:// URI
	case "$1" in usb://*) ;; *) return 0 ;; esac
	_root=${SYSFS_ROOT:-}
	_dev=$(usb_devdir "$1")
	[ -n "$_dev" ] || return 0
	_v=$(cat "$_dev/idVendor" 2>/dev/null)
	_p=$(cat "$_dev/idProduct" 2>/dev/null)
	_m=$(cat "$_dev/manufacturer" 2>/dev/null)
	_mm=$(cat "$_dev/product" 2>/dev/null)
	_s=$(cat "$_dev/serial" 2>/dev/null)
	[ -n "$_mm" ] || return 0
	printf 'MFG:%s;MDL:%s;' "${_m:-USB}" "$_mm"
	[ -n "$_s" ] && printf 'SN:%s;' "$_s"
	[ -n "$_v" ] && [ -n "$_p" ] && printf 'VID:%s;PID:%s;' "$_v" "$_p"
	return 0
}

# USB 拓扑指纹：只用 ls，几毫秒级。用来判断"有没有新设备插进来/拔出去"——
# 容器里没有 systemd-udevd（实测 udevadm 在、/run/udev 不在），收不到 udev 事件，
# 但 /dev/bus/usb 是整目录挂进来的，新节点会直接出现在容器里，ls 就能看见。
usb_fingerprint() {
	_root=${SYSFS_ROOT:-}
	{
		ls -1 "$_root"/sys/class/usbmisc 2>/dev/null | tr '\n' ' '
		printf '|'
		ls -1 "$_root"/sys/bus/usb/devices 2>/dev/null | tr '\n' ' '
		printf '|'
		ls -1 /dev/usb 2>/dev/null | tr '\n' ' '
		printf '|'
		ls -1 /dev/bus/usb/* 2>/dev/null | tr '\n' ' '
	}
}

# ---- 物理身份：跨通道认出"同一台机器" ----
# 同一台打印机常以多条 URI 出现（socket://IP、dnssd://…?uuid=、cnijbe2://…?serial=MAC、usb://…?serial=SN），
# 各通道的 device_key 天然不同，光靠 URI 归一认不出是一台。这里改用硬件身份：
#   socket/lpd  -> ARP 表里的 MAC
#   cnijbe2     -> URI 的 serial 参数本身就是 MAC（佳能 backend 报的）
#   dnssd/ipp   -> uuid 末 12 位十六进制（IPP DNS-SD 的 uuid 常以 MAC 结尾）
#   usb         -> ?serial= 里的序列号
# 输出形如 mac:6c3c7c9768b6 / sn:xxxx / ip:172.19.119.243，一行一个。
# 归一成 12 位小写十六进制。
# 注意不能用 tr -d ':-.'：tr 会把 ":-." 当成逆序区间直接报错退出（实测 exit 1，输出空），
# 所以改成"只保留十六进制字符"。
macnorm() {
	printf '%s' "$1" | tr 'A-Z' 'a-z' | tr -dc '0-9a-f'
}

# ARP 表里所有已知 MAC（每轮只读一次）
ARP_MACS=""
ARP_LOADED=0
load_arp_macs() {
	ARP_LOADED=1
	ARP_MACS=$(awk '$1 ~ /^[0-9]+\./ && $4 != "00:00:00:00:00:00" && $4 != "" {
		m = tolower($4); gsub(/[:.-]/, "", m); print m
	}' /proc/net/arp 2>/dev/null | sort -u)
}

# uuid 末 12 位能不能当真 MAC 用：只有 ARP 表里真有这颗 MAC 时才算（EPSON 的 uuid 就是 MAC，
# 佳能的 uuid 是序列号派生的，别错当成 MAC 去比）
uuid_mac_confirmed() {
	[ "$ARP_LOADED" = "1" ] || load_arp_macs
	[ -n "$ARP_MACS" ] || return 1
	printf '%s\n' "$ARP_MACS" | grep -Fxq -- "$1"
}

mac_of_ip() { # IP -> MAC（容器里 ip neigh 可能不可用，退回 /proc/net/arp）
	awk -v ip="$1" '$1 == ip && $4 != "00:00:00:00:00:00" && $4 != "" { print tolower($4); exit }' \
		/proc/net/arp 2>/dev/null
}

is_mac() { # 12 位十六进制才算 MAC
	case "$1" in
	'' | *[!0-9a-f]*) return 1 ;;
	esac
	[ ${#1} -eq 12 ]
}

phys_ids() {
	_u="$1"
	case "$_u" in
	usb://*)
		_sn=$(printf '%s' "$_u" | sed -n 's/.*[?&]serial=\([^&]*\).*/\1/p')
		[ -n "$_sn" ] && printf 'sn:%s\n' "$(printf '%s' "$_sn" | tr 'A-Z' 'a-z')"
		;;
	cnijbe2://*)
		_s=$(printf '%s' "$_u" | sed -n 's/.*[?&]serial=\([^&]*\).*/\1/p')
		_m=$(macnorm "$_s")
		is_mac "$_m" && printf 'mac:%s\n' "$_m"
		;;
	socket://* | lpd://*)
		_ip=$(printf '%s' "$_u" | sed -E 's#^[a-z]+://##; s#[:/].*$##')
		if [ -n "$_ip" ]; then
			printf 'ip:%s\n' "$_ip"
			_m=$(macnorm "$(mac_of_ip "$_ip")")
			is_mac "$_m" && printf 'mac:%s\n' "$_m"
		fi
		;;
	dnssd://* | ipp://* | ipps://* | http://* | https://*)
		_uu=$(printf '%s' "$_u" | sed -n 's/.*[?&]uuid=\([^&]*\).*/\1/p' | tr -d '-' | tr 'A-Z' 'a-z')
		if [ -n "$_uu" ]; then
			_last=$(printf '%s' "$_uu" | tail -c 12)
			if is_mac "$_last"; then
				printf 'uuid:%s\n' "$_last"
				# EPSON/Samsung 这类设备的 uuid 末 12 位就是真 MAC；只有 ARP 表能确认时才升级成 mac，
				# 佳能 dnssd 的 uuid 是序列号派生的，升级会把两台不同设备判成同一台。
				uuid_mac_confirmed "$_last" && printf 'mac:%s\n' "$_last"
			fi
		fi
		;;
	esac
	return 0
}

# device-id -> MFG|MDL|CMD|DES
parse_devid() {
	printf '%s' "$1" | awk -F';' '
	{
		mfg = ""; mdl = ""; cmd = ""; des = "";
		for (i = 1; i <= NF; i++) {
			e = $i; p = index(e, ":");
			if (p < 2) continue;
			k = toupper(substr(e, 1, p - 1)); v = substr(e, p + 1);
			gsub(/^[ \t]+/, "", k); gsub(/[ \t]+$/, "", k);
			if (k == "MFG") mfg = v;
			else if (k == "MDL") mdl = v;
			else if (k == "CMD") cmd = v;
			else if (k == "DES") des = v;
		}
		gsub(/^[ \t]+/, "", mfg); gsub(/[ \t]+$/, "", mfg);
		gsub(/^[ \t]+/, "", mdl); gsub(/[ \t]+$/, "", mdl);
		print mfg "|" mdl "|" cmd "|" des;
	}'
}

# lpinfo -l -v -> RANK<TAB>URI<TAB>CLASS<TAB>INFO<TAB>MAKE-AND-MODEL<TAB>DEVICE-ID
# RANK 用来排序：同机型多条 URI 时优先 IPP 系，其次 DNS-SD，再次 socket/lpd
scan_devices() {
	lpinfo -l -v 2>/dev/null | awk '
	{
		p = index($0, " = ");
		if (p < 2) next;
		k = substr($0, 1, p - 1); v = substr($0, p + 3);
		sub(/^.*\t/, "", k); gsub(/^[ \t]+|[ \t]+$/, "", k);
		if (k == "uri") {
			if (uri != "") print uri "\t" cls "\t" info "\t" mm "\t" did;
			uri = v; cls = ""; info = ""; mm = ""; did = ""; next;
		}
		if (k == "class") cls = v;
		else if (k == "info") info = v;
		else if (k == "make-and-model") mm = v;
		else if (k == "device-id") did = v;
	}
	END { if (uri != "") print uri "\t" cls "\t" info "\t" mm "\t" did }
	' | awk -F'\t' '
	{
		r = 4;
		if ($1 ~ /^(ipp|ipps):\/\//) r = 1;
		else if ($1 ~ /^dnssd:\/\/.*_ipp\._tcp/) r = 1;
		else if ($1 ~ /^dnssd:\/\/.*_ipps\._tcp/) r = 1;
		else if ($1 ~ /^usb:\/\//) r = 2;
		else if ($1 ~ /^dnssd:\/\//) r = 3;
		else if ($1 ~ /^(socket|lpd):\/\//) r = 3;
		print r "\t" $0;
	}' | sort -n -k1,1
}

# 建 PPD 索引：path<TAB>norm(mfg)<TAB>norm(mdl)<TAB>norm(modelname)<TAB>norm(nickname)
# 空字段保持为“空列”，下游一律用 awk -F'\t' 解析（shell 的 IFS=tab 会合并连续分隔符）
build_index() {
	mkdir -p "$STATE_DIR"
	tmp="$INDEX.tmp.$$"
	: >"$tmp"
	for d in $PPD_DIRS; do
		[ -d "$d" ] || continue
		find "$d" -name '*.ppd' -type f 2>/dev/null
	done | while IFS= read -r f; do
		did=$(grep -m1 -i '^\*1284DeviceID' "$f" 2>/dev/null |
			sed 's/^[^:]*:[ \t]*//; s/^"//; s/"[ \t]*$//')
		mfg=""
		mdl=""
		case "$did" in
		*[Mm][Ff][Gg]:*)
			mfg=$(printf '%s' "$did" | sed -n 's/.*[Mm][Ff][Gg]:\([^;]*\).*/\1/p')
			;;
		esac
		case "$did" in
		*[Mm][Dd][Ll]:*)
			mdl=$(printf '%s' "$did" | sed -n 's/.*[Mm][Dd][Ll]:\([^;]*\).*/\1/p')
			;;
		esac
		mn=$(grep -m1 '^\*ModelName' "$f" 2>/dev/null |
			sed 's/^[^:]*:[ \t]*//; s/^"//; s/"[ \t]*$//')
		nn=$(grep -m1 '^\*NickName' "$f" 2>/dev/null |
			sed 's/^[^:]*:[ \t]*//; s/^"//; s/"[ \t]*$//')
		[ -z "$mn" ] && [ -z "$mdl" ] && continue
		printf '%s\t%s\t%s\t%s\t%s\n' \
			"$f" "$(norm "$mfg")" "$(norm "$mdl")" "$(norm "$mn")" "$(norm "$nn")" >>"$tmp"
	done
	entry=$(wc -l <"$tmp" 2>/dev/null || echo 0)
	if [ "$entry" -gt 0 ]; then
		mv "$tmp" "$INDEX"
		INDEX_REBUILT=1
		log "PPD 索引重建：$entry 条（来源：$PPD_DIRS）"
	else
		rm -f "$tmp"
		log "警告：PPD 索引为空，专用匹配将被跳过"
	fi
}

ensure_index() {
	mkdir -p "$STATE_DIR"
	if [ ! -s "$INDEX" ]; then
		build_index
		return 0
	fi
	for d in $PPD_DIRS; do
		[ -d "$d" ] || continue
		if [ -n "$(find "$d" -name '*.ppd' -newer "$INDEX" -print -quit 2>/dev/null)" ]; then
			build_index
			return 0
		fi
	done
}

# 规则文件：正则|模型（PPD 路径或 drv:/// 名称）
match_rules() {
	[ -r "$RULES_FILE" ] || return 1
	line_target="$1"
	while IFS= read -r line; do
		case "$line" in '' | '#'*) continue ;; esac
		pat=${line%%|*}
		model=${line#*|}
		[ -z "$pat" ] && continue
		if printf '%s' "$line_target" | grep -Eq -- "$pat"; then
			printf 'rule|%s\n' "$model"
			return 0
		fi
	done <"$RULES_FILE"
	return 1
}

# 专用 PPD 匹配：输出 "score|path"，awk 精确按 tab 分列
match_ppd() {
	[ -s "$INDEX" ] || return 1
	nf=$(norm "$1")
	nm=$(norm "$2")
	nmm=$(norm "$3")
	[ -z "$nm" ] && [ -z "$nmm" ] && return 1
	awk -F'\t' -v nf="$nf" -v nm="$nm" -v nmm="$nmm" -v minscore="$MIN_SCORE" '
	function has(h, n) { return (n != "" && index(h, n) > 0) }
	{
		path = $1; imfg = $2; imdl = $3; imn = $4; inn = $5; s = 0;
		if (nm != "" && imdl != "" && nm == imdl)
			s = (nf == "" || imfg == "" || nf == imfg) ? 100 : 60;
		if (s < 90 && nm != "" && imn != "" && nm == imn) s = 90;
		if (s < 85 && nm != "" && imn != "" && has(imn, nm) && length(nm) >= 4) s = 85;
		if (s < 80 && nmm != "" && imn != "") {
			if (has(nmm, imn) && length(imn) >= 6) s = 80;
			else if (has(imn, nmm) && length(nmm) >= 6) s = 80;
		}
		if (s < 75 && nm != "" && inn != "" && has(inn, nm) && length(nm) >= 5) s = 75;
		# PPD 文件名兜底：cups-web 之类生成的队列 PPD 文件名就是队列名/机型名
		fn = path; sub(/.*\//, "", fn); sub(/\.ppd$/, "", fn);
		gsub(/[_-]+/, " ", fn); fn = tolower(fn); gsub(/ +/, " ", fn);
		if (s < 76) {
			if (nm != "" && length(nm) >= 6 && fn == nm) s = 76;
			else if (nmm != "" && length(nmm) >= 6 && fn == nmm) s = 76;
			else if (nm != "" && length(nm) >= 6 && (index(fn, nm) > 0 || index(nm, fn) > 0)) s = 73;
			else if (nmm != "" && length(nmm) >= 6 && (index(fn, nmm) > 0 || index(nmm, fn) > 0)) s = 73;
		}
		# /etc/cups/ppd 里的 PPD 带队列定制，只作参考，压低 2 分让官方 PPD 优先
		if (s > 0 && path ~ /^\/etc\/cups\/ppd\//) s -= 2;
		if (s > best) { best = s; bp = path }
	}
	END {
		if (bp != "" && best >= minscore) { print best "|" bp; exit 0 }
		exit 1
	}' "$INDEX"
}

# 兜底模型：按 CMD 选（结果为 lpinfo -m 的模型名）
MODELS_CACHE=""
all_models() {
	[ -n "$MODELS_CACHE" ] && {
		printf '%s\n' "$MODELS_CACHE"
		return 0
	}
	MODELS_CACHE=$(lpinfo -m 2>/dev/null)
	printf '%s\n' "$MODELS_CACHE"
}

pick_fallback() {
	cmd=$(printf '%s' "$1" | tr 'A-Z' 'a-z')
	all=$(all_models)
	find_model() { printf '%s' "$all" | grep -i -m1 -- "$1" | awk '{print $1}'; }
	case "$cmd" in
	*postscript* | *ps3* | *kpsl* | *kpdl*)
		m=$(find_model 'Generic-PostScript_Printer-Postscript.ppd')
		[ -n "$m" ] && {
			printf '%s\n' "$m"
			return 0
		}
		printf 'drv:///sample.drv/generic.ppd\n'
		return 0
		;;
	*pclxl* | *pcl*)
		m=$(find_model 'Generic-PCL_5_Printer')
		[ -n "$m" ] && {
			printf '%s\n' "$m"
			return 0
		}
		;;
	*pwg* | *urf* | *jpeg* | *pdf*)
		m=$(find_model 'cupsfilters.drv/pwgrast.ppd')
		[ -n "$m" ] && {
			printf '%s\n' "$m"
			return 0
		}
		;;
	esac
	m=$(find_model 'sample.drv/generic.ppd')
	[ -n "$m" ] && {
		printf '%s\n' "$m"
		return 0
	}
	return 1
}

uri_taken() {
	lpstat -v 2>/dev/null | awk -F': ' 'NF > 1 {
		u = $2; gsub(/[ \t]+$/, "", u); print u "\t" $1
	}' | awk -F'\t' -v u="$1" '$1 == u { print $2; found = 1 } END { if (!found) exit 1 }'
}

# 返回 0=已建 1=失败 4=仅 dry-run
# model 为绝对路径（PPD 文件）时用 -P，为 model 名（everywhere / drv:///）时用 -m
add_queue() { # name uri model
	case "$3" in
	/*)
		if [ "$DRY_RUN" = "1" ]; then
			log "[dry-run] lpadmin -p $1 -v $2 -P $3 -E"
			return 4
		fi
		err=$(lpadmin -p "$1" -v "$2" -P "$3" -E -o printer-is-shared=false 2>&1)
		;;
	*)
		if [ "$DRY_RUN" = "1" ]; then
			log "[dry-run] lpadmin -p $1 -v $2 -m $3 -E"
			return 4
		fi
		err=$(lpadmin -p "$1" -v "$2" -m "$3" -E -o printer-is-shared=false 2>&1)
		;;
	esac
	if [ $? -ne 0 ]; then
		log "建队列失败: $1 → $3（$err）"
		lpadmin -x "$1" >/dev/null 2>&1
		return 1
	fi
	return 0
}

record_state() { # uri method queue
	[ "$DRY_RUN" = "1" ] && return 0
	printf '%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$(date '+%Y-%m-%d %H:%M:%S')" >>"$STATE"
}

# 本轮已处理集合：D:=URI 归一，M:=机型，P:=物理身份
mark_seen() {
	[ -n "${dkey:-}" ] && printf 'D:%s\n' "$dkey" >>"$seen"
	[ -n "${mkey:-}" ] && printf 'M:%s\n' "$mkey" >>"$seen"
	for _p in ${pids:-}; do
		printf 'P:%s\n' "$_p" >>"$seen"
	done
	return 0
}

already_handled() {
	[ -f "$STATE" ] || return 1
	cut -f1 "$STATE" | grep -Fxq -- "$1"
}

# 现有队列的机型名单（各自 PPD 的 *ModelName 归一后），用于避免重复建同型号队列
build_queued_models() {
	: >"$STATE_DIR/queued.models"
	: >"$STATE_DIR/queued.qmodel"
	lpstat -p 2>/dev/null | awk '{print $2}' | while IFS= read -r q; do
		p="/etc/cups/ppd/$q.ppd"
		[ -f "$p" ] || continue
		mn=$(grep -m1 '^\*ModelName' "$p" 2>/dev/null |
			sed 's/^[^:]*:[ \t]*//; s/^"//; s/"[ \t]*$//')
		[ -n "$mn" ] && printf '%s\n' "$(norm_model "$mn")" >>"$STATE_DIR/queued.models"
		# 队列名本身也当作机型线索（有些 PPD 的 ModelName 是无意义的 "Printer"）
		qn=$(printf '%s' "$q" | sed "s/^$QUEUE_PREFIX//; s/_/ /g")
		[ -n "$qn" ] && printf '%s\n' "$(norm_model "$qn")" >>"$STATE_DIR/queued.models"
		# 队列 -> 机型，用于"同型号的那几个队列到底有没有可比的 MAC/序列号"
		[ -n "$mn" ] && printf '%s\t%s\n' "$q" "$(norm_model "$mn")" >>"$STATE_DIR/queued.qmodel"
		[ -n "$qn" ] && printf '%s\t%s\n' "$q" "$(norm_model "$qn")" >>"$STATE_DIR/queued.qmodel"
	done
}

# 同型号的既有队列里，有没有能拿来做物理比对的 MAC/序列号。
# 只有"两边都有可比身份"时，才允许用"身份不同"证明这是第二台；否则只能算"无法证明"。
queued_model_has_phys() {
	_m=$1
	[ -f "$STATE_DIR/queued.qmodel" ] && [ -f "$STATE_DIR/queued.phys" ] || return 1
	_qs=$(awk -F'\t' -v m="$_m" '$2 == m { print $1 }' "$STATE_DIR/queued.qmodel" | sort -u)
	# 空集必须判"没有可比身份"，否则 while 不迭代会返回 0（假阳性）
	[ -n "$_qs" ] || return 1
	printf '%s\n' "$_qs" | while IFS= read -r _q; do
			[ -n "$_q" ] || continue
			awk -F'\t' -v q="$_q" '
				($1 ~ /^mac:/ || $1 ~ /^sn:/) && $2 == q { f = 1; exit }
				END { exit(f ? 0 : 1) }' "$STATE_DIR/queued.phys" && exit 0
		done
}

# 现有队列占用的物理身份（MAC/序列号），用于跨通道认出"同一台机器"
build_queued_phys() {
	: >"$STATE_DIR/queued.phys"
	LANG=C lpstat -v 2>/dev/null |
		awk '{u=$3; sub(/:$/,"",u); if ($4 != "") print $4"\t"u}' |
	while IFS= read -r line; do
		uri=${line%%	*}
		q=${line#*	}
		[ -n "$uri" ] || continue
		phys_ids "$uri" | while IFS= read -r p; do
			[ -n "$p" ] && printf '%s\t%s\n' "$p" "$q"
		done
	done >>"$STATE_DIR/queued.phys"
}

# 现有队列的设备（URI 归一后），用于避免给同一台设备重复建队列
build_queued_devices() {
	: >"$STATE_DIR/queued.devices"
	LANG=C lpstat -v 2>/dev/null |
		awk '{u=$3; sub(/:$/,"",u); if ($4 != "") print u"\t"$4}' |
		while IFS= read -r line; do
			uri=${line#*	}
			[ -n "$uri" ] || continue
			printf '%s\n' "$(device_key "$uri")" >>"$STATE_DIR/queued.devices"
		done
}

md5_of() {
	[ -n "${1:-}" ] && [ -f "$1" ] || return 1
	md5sum "$1" 2>/dev/null | cut -d' ' -f1
}

# ── 防覆盖：记住"脚本写进去的那份 PPD"是什么样，再比对现在还是不是 ──
applied_md5() { # 队列名 -> 当时记录的 md5
	[ -s "$APPLIED" ] || return 1
	awk -F'\t' -v q="$1" '$1 == q { m = $2 } END { if (m == "") exit 1; print m }' "$APPLIED"
}

mark_applied() { # 队列名 [PPD 名]：把当前 PPD 记为"脚本认可的基线"
	[ "$DRY_RUN" = "1" ] && return 0
	_m=$(md5_of "$PPD_STATE_DIR/$1.ppd") || return 1
	: >"$STATE_DIR/ppd.applied.tsv.tmp"
	[ -s "$APPLIED" ] && awk -F'\t' -v q="$1" '$1 != q' "$APPLIED" >"$STATE_DIR/ppd.applied.tsv.tmp"
	printf '%s\t%s\t%s\n' "$1" "$_m" "${2:--}" >>"$STATE_DIR/ppd.applied.tsv.tmp"
	mv -f "$STATE_DIR/ppd.applied.tsv.tmp" "$APPLIED"
}

is_pinned() { # 队列名 -> 0 表示已冻结
	for _p in ${PINNED_QUEUES:-}; do
		case "$1" in
		$_p) return 0 ;;
		esac
	done
	[ -s "$PIN" ] || return 1
	awk -F'\t' -v q="$1" '$1 == q { f = 1 } END { exit f ? 0 : 1 }' "$PIN"
}

pin_queue() { # 队列名 [原因]
	[ "$DRY_RUN" = "1" ] && return 0
	is_pinned "$1" && return 0
	: >"$PIN.tmp"
	[ -s "$PIN" ] && awk -F'\t' -v q="$1" '$1 != q' "$PIN" >"$PIN.tmp"
	printf '%s\t%s\t%s\n' "$1" "$(date '+%Y-%m-%d %H:%M:%S')" "${2:-手动}" >>"$PIN.tmp"
	mv -f "$PIN.tmp" "$PIN"
}

unpin_queue() { # 队列名：解冻，并把当前 PPD 接纳为新基线（这样以后还能被升级）
	[ "$DRY_RUN" = "1" ] && return 0
	: >"$PIN.tmp"
	[ -s "$PIN" ] && awk -F'\t' -v q="$1" '$1 != q' "$PIN" >"$PIN.tmp"
	mv -f "$PIN.tmp" "$PIN"
	mark_applied "$1" "-"
}

# 队列 -> URI 列表（队列名里可能带空格，按 ": " 之后整段当 URI）
queue_uris() {
	LANG=C lpstat -v 2>/dev/null | sed 's/^device for //' |
		awk -F': ' 'NF > 1 { q = $1; u = $2; sub(/[ \t]+$/, "", u); print q "\t" u }'
}

# 这个 URI 当初是用哪种方式建的（specialist/vendor-ppd/driverless/fallback/rule）
# 注意：同一 URI 后面还会有 adopt/adopt-model/skip-shared 之类的记录，那些不代表建队方式，
# 所以只认"建队方式"那几种，取最后一条。
method_of_uri() {
	[ -s "$STATE" ] || return 1
	awk -F'\t' -v u="$1" '
		$1 == u && ($2 == "specialist" || $2 == "vendor-ppd" || $2 == "driverless" ||
			$2 == "fallback" || $2 == "rule") { m = $2 }
		END { if (m == "") exit 1; print m }' "$STATE"
}

# 拿不到建队记录时，看队列自己的 PPD 判断现在用的哪类驱动
ppd_kind_of() { # queue -> driverless|fallback|specialist|missing
	p="$PPD_STATE_DIR/$1.ppd"
	[ -f "$p" ] || {
		printf 'missing\n'
		return 0
	}
	if grep -qiE 'ipp[[:space:]]everywhere' "$p" 2>/dev/null; then
		printf 'driverless\n'
		return 0
	fi
	if grep -qiE '^\*(ModelName|NickName):.*generic' "$p" 2>/dev/null; then
		printf 'fallback\n'
		return 0
	fi
	printf 'specialist\n'
}

# --upgrade-ppd：把"当初没专用驱动、后来补上了"的队列换成专用 PPD
#   upgrade_scan 0  只看不改（默认）
#   upgrade_scan 1  真改（--apply）
# 始终不动的内容：URI、队列名、共享开关；只换 PPD，旧 PPD 先备份。
upgrade_scan() { # apply(0/1)
	apply=${1:-0}
	ensure_index
	vendor_scan
	build_vendor_models
	list=$(scan_devices)
	[ -z "$list" ] && {
		log "PPD 升级：当前没有可见设备，跳过（离线设备无法判定型号，不做猜测式替换）"
		return 0
	}

	# 只有手工跑 --upgrade-ppd 才逐队列打表；自动模式只把"换了/失败了"写进日志
	vv=0
	[ "${ACTION:-once}" = "upgradeppd" ] && vv=1
	[ "$vv" = "1" ] && printf '%-30s %-11s %-46s %s\n' "队列" "原驱动" "候选 PPD（得分）" "动作"
	queue_uris | while IFS='	' read -r q uri; do
		[ -n "${q:-}" ] && [ -n "${uri:-}" ] || continue
		# 只看指定前缀的队列（留空或 * = 所有队列）
		_matched=0
		case "${UPGRADE_PPD_PREFIXES:-*}" in '' | '*') _matched=1 ;; esac
		if [ "$_matched" = "0" ]; then
			for _pfx in $UPGRADE_PPD_PREFIXES; do
				case "$q" in "$_pfx"*) _matched=1 ;; esac
			done
		fi
		[ "$_matched" = "1" ] || continue

		# 已冻结的队列一律不动（--force 也不动：冻结的语义就是"绝对优先"）
		if is_pinned "$q"; then
			[ "$vv" = "1" ] &&
				printf '%-30s %-11s %-46s %s\n' "$q" "-" "-" "已冻结，不动（要接管执行 --unpin $q）"
			continue
		fi

		rec=$(printf '%s\n' "$list" | awk -F'\t' -v u="$uri" '$2 == u { print; exit }')
		if [ -z "$rec" ]; then
			# 队列里的 URI 与 backend 报的写法常差一点（端口、尾斜杠、socket vs lpd），
			# 退一步按主机名/IP 找同一台设备，别因为字符串不等就说"不在线"
			_host=$(printf '%s' "$uri" | sed 's#^[a-z]*://##; s#/.*$##; s#:[0-9]*$##')
			[ -n "$_host" ] && rec=$(printf '%s\n' "$list" | awk -F'\t' -v h="$_host" '{
				u = $2; sub(/^[a-z]*:\/\//, "", u); sub(/\/.*/, "", u); sub(/:[0-9]+$/, "", u);
				if (u == h) { print; exit } }')
		fi
		if [ -z "$rec" ]; then
			[ "$vv" = "1" ] &&
				printf '%-30s %-11s %-46s %s\n' "$q" "-" "-" "设备当前不在线，跳过"
			continue
		fi
		mm=$(printf '%s\n' "$rec" | awk -F'\t' '{ print $5 }')
		did=$(printf '%s\n' "$rec" | awk -F'\t' '{ print $6 }')

		parsed=$(parse_devid "$did")
		dmfg=${parsed%%|*}
		rest=${parsed#*|}
		dmdl=${rest%%|*}
		case "$uri" in
		usb://*)
			if [ -z "$dmdl" ]; then
				_u1284=$(usb_1284id "$uri")
				[ -n "$_u1284" ] && {
					did="$_u1284"
					parsed=$(parse_devid "$did")
					dmfg=${parsed%%|*}
					rest=${parsed#*|}
					dmdl=${rest%%|*}
				}
			fi
			;;
		esac
		vmm=""
		[ "$VENDOR_VIEW" = "1" ] && vmm=$(vendor_model_of "$uri")
		eff_model="$dmdl"
		[ -n "$vmm" ] && case "$(norm_model "$dmdl")" in
		'' | printer | generic | unknown) eff_model="$vmm" ;;
		esac

		cand=""
		score=0
		if s=$(match_ppd "$dmfg" "${eff_model:-$dmdl}" "$mm"); then
			cand=${s#*|}
			score=${s%%|*}
		elif [ "$VENDOR_VIEW" = "1" ] && [ -n "$vmm" ]; then
			if s=$(match_ppd_assert "$vmm"); then
				cand=${s#*|}
				score=${s%%|*}
			fi
		fi

		cur_ppd="$PPD_STATE_DIR/$q.ppd"
		kind=$(method_of_uri "$uri" 2>/dev/null) || kind=""
		[ -z "$kind" ] && kind=$(ppd_kind_of "$q")

		# 手动改过就不许覆盖：拿"脚本当初写进去的那份 PPD"的 md5 跟现在比，
		# 对不上就认定有人手动改过，当场冻结并写进 pinned.tsv，之后永远跳过。
		if [ "$AUTO_FREEZE_MANUAL" = "1" ]; then
			_am=$(applied_md5 "$q") || _am=""
			_cm=$(md5_of "$cur_ppd") || _cm=""
			if [ -z "$_am" ] && [ -n "$_cm" ]; then
				# 本脚本 1.9 以前的队列没有基线记录，无从判断"当初写的"是什么，
				# 就先接管现状：把当前 PPD 记为基线，这一轮不动，绝不拿旧行为去覆盖。
				mark_applied "$q" "$(basename "$cur_ppd")"
				log "接管 $q：把当前 PPD（$(basename "$cur_ppd")）记为基线，本轮不动；若这条是你手动配的、希望以后永远不变，执行 --pin $q"
				[ "$vv" = "1" ] &&
					printf '%-30s %-11s %-46s %s\n' "$q" "$kind" "-" "首次接管，记为基线"
				continue
			fi
			if [ -n "$_am" ] && [ -n "$_cm" ] && [ "$_am" != "$_cm" ]; then
				_nk=$(ppd_kind_of "$q")
				if [ "$_nk" = "driverless" ] && [ "$kind" = "driverless" ]; then
					# 免驱队列的 PPD 是 CUPS 现场生成的，打印机换纸型/固件升级后
					# CUPS 会自己重写它——md5 变了不代表有人手动改，更新基线即可。
					mark_applied "$q" "$(basename "$cur_ppd")"
					log "更新基线 $q：免驱 PPD 被 CUPS 重新生成（md5 变化），按当前内容记为基线"
					continue
				fi
				_why="PPD 已被手动替换（现在是 $(printf '%s' "$_cm" | cut -c1-8)，脚本写入的是 $(printf '%s' "$_am" | cut -c1-8)）"
				pin_queue "$q" "$_why"
				log "冻结 $q：$_why → 以后不再自动换 PPD（要交回脚本管理：--unpin $q 后再 --upgrade-ppd --apply）"
				[ "$vv" = "1" ] &&
					printf '%-30s %-11s %-46s %s\n' "$q" "$kind" "-" "已冻结（手动改过），不动"
				continue
			fi
		fi


		if [ -z "$cand" ]; then
			[ "$vv" = "1" ] &&
				printf '%-30s %-11s %-46s %s\n' "$q" "$kind" "-" "库里还没有对得上的专用 PPD"
			continue
		fi
		# 内容一样就是已经用上了，别白折腾
		if [ "$(md5_of "$cur_ppd")" = "$(md5_of "$cand")" ]; then
			[ "$vv" = "1" ] &&
				printf '%-30s %-11s %-46s %s\n' "$q" "$kind" "$(basename "$cand")($score)" "已是最优，不动"
			continue
		fi

		eligible=0
		for k in $UPGRADE_PPD_METHODS; do
			[ "$kind" = "$k" ] && eligible=1
		done
		[ "${FORCE:-0}" = "1" ] && eligible=1

		if [ "$eligible" = "0" ]; then
			[ "$vv" = "1" ] &&
				printf '%-30s %-11s %-46s %s\n' "$q" "$kind" "$(basename "$cand")($score)" "跳过（已用专用 PPD，要换加 --force）"
			continue
		fi

		if [ "$apply" != "1" ] || [ "$DRY_RUN" = "1" ]; then
			log "[dry-run] PPD 升级：$q  $kind → $cand（得分 $score）"
			[ "$vv" = "1" ] &&
				printf '%-30s %-11s %-46s %s\n' "$q" "$kind" "$(basename "$cand")($score)" "[dry-run] 将换 PPD"
			continue
		fi

		bak="$STATE_DIR/ppd-backup"
		mkdir -p "$bak" 2>/dev/null
		stamp=$(date +%Y%m%d%H%M%S)
		# 换 PPD 会丢掉"进纸来源"这类默认值（新 PPD 里 *DefaultInputSlot 回到它自己的默认，
		# 例如 Epson 的从 Cassette 变回 Auto → 实际出的是后进纸）。换之前记下来，换完补回去。
		pre_slot=$(grep -m1 '^\*DefaultInputSlot' "$cur_ppd" 2>/dev/null |
			sed 's/^[^:]*:[[:space:]]*//; s/[[:space:]]*$//')
		[ -f "$cur_ppd" ] && cp -a "$cur_ppd" "$bak/$q.ppd.$stamp" 2>/dev/null
		if err=$(lpadmin -p "$q" -P "$cand" 2>&1); then
			kept=""
			if [ -n "$pre_slot" ] &&
				grep -q "^\*InputSlot[[:space:]]\+${pre_slot}/" "$PPD_STATE_DIR/$q.ppd" 2>/dev/null; then
				lpadmin -p "$q" -o InputSlot="$pre_slot" >/dev/null 2>&1 &&
					kept="，保留原进纸默认 $pre_slot"
			fi
			log "PPD 升级：$q  $kind → $cand（得分 $score，旧 PPD 备份 $bak/$q.ppd.$stamp$kept）"
			# 换完立刻记下"这份是脚本写的"，以后谁手动改了都能立刻发现并冻结
			mark_applied "$q" "$(basename "$cand")"
			[ "$vv" = "1" ] && printf '%-30s %-11s %-46s %s\n' "$q" "$kind" "$(basename "$cand")($score)" "已更换"
		else
			log "PPD 升级失败：$q ← $cand（$err），旧 PPD 保持不动"
			[ "$vv" = "1" ] && printf '%-30s %-11s %-46s %s\n' "$q" "$kind" "$(basename "$cand")($score)" "失败：$err"
		fi
	done
}

run_once() {
	ensure_index
	rotate_log
	vendor_scan
	build_vendor_models

	# PPD 库有新文件（索引刚重建）→ 检查老队列能不能从免驱/兜底升到专用 PPD
	if [ "$AUTO_UPGRADE_PPD" = "1" ] && [ "${INDEX_REBUILT:-0}" = "1" ]; then
		log "PPD 库有变化，检查已有队列能否升级到专用 PPD"
		upgrade_scan 1
	fi

	list=$(scan_devices)
	[ -z "$list" ] && {
		log "未发现任何设备"
		return 0
	}

	seen="$STATE_DIR/.seen.$$"
	: >"$seen"
	trap 'rm -f "$seen"' EXIT
	build_queued_models
	build_queued_devices
	build_queued_phys

	printf '%s\n' "$list" | while IFS= read -r rec; do
		rank=${rec%%	*}
		rec=${rec#*	}
		uri=$(printf '%s\n' "$rec" | awk -F'\t' '{print $1}')
		mm=$(printf '%s\n' "$rec" | awk -F'\t' '{print $4}')
		did=$(printf '%s\n' "$rec" | awk -F'\t' '{print $5}')
		info=$(printf '%s\n' "$rec" | awk -F'\t' '{print $3}')

		[ -z "$uri" ] && continue
		case "$uri" in
		*://*) ;;
		*) continue ;; # backend 占位项（beh / hp / ipp / socket ...）
		esac
		printf '%s' "$uri" | grep -Eq -- "$EXCLUDE_URI_RE" && continue
		# 规则文件能兜住误判，所以先看规则，规则没命中才做"分享队列"判定
		if [ "$EXCLUDE_CUPS_SHARED" = "1" ] &&
			! match_rules "$(printf '%s\t%s\t%s\t%s' "$uri" "$mm" "$did" "$info")" &&
			is_cups_shared "$uri"; then
			log "跳过（局域网 CUPS 分享出来的队列，不是物理打印机）: $uri ($mm)"
			record_state "$uri" "skip-shared" "-"
			continue
		fi
		already_handled "$uri" && continue
		if q=$(uri_taken "$uri"); then
			log "跳过（URI 已被队列 $q 使用）: $uri"
			record_state "$uri" "adopt" "$q"
			continue
		fi

		parsed=$(parse_devid "$did")
		dmfg=${parsed%%|*}
		rest=${parsed#*|}
		dmdl=${rest%%|*}
		rest=${rest#*|}
		dcmd=${rest%%|*}

		# USB 通道补 1284 device ID：lpinfo 对 usb:// 常常给空 did，缺了它
		# "专用 PPD 打分"没输入、"通用兜底"也不知道按 CMD 选哪个。
		case "$uri" in
		usb://*)
			if [ -z "$dmdl" ]; then
				_u1284=$(usb_1284id "$uri")
				if [ -n "$_u1284" ]; then
					log "USB 1284 device ID（sysfs，usblp）：$uri → $_u1284"
					did="$_u1284"
					parsed=$(parse_devid "$did")
					dmfg=${parsed%%|*}
					rest=${parsed#*|}
					dmdl=${rest%%|*}
					rest=${rest#*|}
					dcmd=${rest%%|*}
				fi
			fi
			if [ -z "$dmdl" ]; then
				_u1284=$(usb_sysinfo_id "$uri")
				if [ -n "$_u1284" ]; then
					log "USB 1284 device ID（sysfs 描述符，无 CMD）：$uri → $_u1284"
					did="$_u1284"
					parsed=$(parse_devid "$did")
					dmfg=${parsed%%|*}
					rest=${parsed#*|}
					dmdl=${rest%%|*}
					rest=${rest#*|}
					dcmd=${rest%%|*}
					[ -z "$dcmd" ] && log "该 USB 设备拿不到 CMD，通用兜底会跳过（只记日志不建队列）"
				fi
			fi
			;;
		esac

		# 厂商 backend 报过型号就拿它裁判（device-id 报 Generic/Printer 这类废物串时尤其有用）
		vmm=""
		[ "$VENDOR_VIEW" = "1" ] && vmm=$(vendor_model_of "$uri")
		eff_model="$dmdl"
		if [ -n "$vmm" ]; then
			case "$(norm_model "$dmdl")" in
			'' | printer | generic | unknown)
				eff_model="$vmm"
				log "型号取自厂商 backend（device-id 未给出有效型号）: $uri → $vmm"
				;;
			esac
		fi

		# 去重：设备键 D:（同一台机器多条 URI）+ 机型键 M:（socket/lpd 视为同一台）
		mkey=$(norm_model "$mm")
		[ -z "$mkey" ] && mkey=$(norm_model "$eff_model")
		[ -z "$mkey" ] && mkey=$(norm_model "$dmfg $dmdl")
		dkey=$(device_key "$uri")

		if [ -n "$dkey" ] && grep -Fxq -- "D:$dkey" "$seen"; then
			log "跳过（同一设备本轮已处理）: $uri ($mm)"
			continue
		fi
		if [ -n "$dkey" ] && grep -Fxq -- "$dkey" "$STATE_DIR/queued.devices" 2>/dev/null; then
			log "跳过（该设备已有队列）: $uri ($mm)"
			record_state "$uri" "adopt-device" "-"
			continue
		fi
		# 物理身份比对（MAC/序列号）：跨通道认出"同一台机器"，比机型名可靠得多
		pids=""
		phys_hit=""
		phys_dup=""
		if [ -s "$STATE_DIR/queued.phys" ]; then
			pids=$(phys_ids "$uri" | tr '\n' ' ' | sed 's/ *$//')
		fi
		if [ -n "$pids" ]; then
			for p in $pids; do
				q=$(awk -F'\t' -v p="$p" '$1 == p { print $2; exit }' "$STATE_DIR/queued.phys")
				[ -n "$q" ] && {
					phys_hit="$p|$q"
					break
				}
			done
			if [ -z "$phys_hit" ]; then
				for p in $pids; do
					grep -Fxq -- "P:$p" "$seen" && {
						phys_dup="$p"
						break
					}
				done
			fi
		fi
		if [ -n "$phys_hit" ]; then
			log "跳过（同一台设备已有队列 ${phys_hit#*|}，物理身份 ${phys_hit%%|*}）: $uri ($mm)"
			record_state "$uri" "adopt-device" "${phys_hit#*|}"
			continue
		fi
		if [ -n "$phys_dup" ]; then
			log "跳过（同一台设备本轮已通过别的通道处理，物理身份 $phys_dup）: $uri ($mm)"
			continue
		fi

		if [ "$SKIP_IF_MODEL_QUEUED" = "1" ] && [ -n "$mkey" ] &&
			grep -Fxq -- "$mkey" "$STATE_DIR/queued.models" 2>/dev/null; then
			# 型号相同不等于同一台，但"看着不同"也不等于就是另一台：
			# 只有当【本设备有硬身份】且【同型号的既有队列也有硬身份】且【两边一个都对不上】时，
			# 才算证明它是同型号的第二台。否则（只有 IP、只有佳能那种序列号派生的 uuid、
			# 或者既有队列是 dnssd 拿不到 MAC）一律按"无法证明"保守跳过，绝不重复建队列。
			pstrong=$(printf '%s\n' $pids | grep -E '^(mac|sn):' | tr '\n' ' ' | sed 's/ *$//')
			if [ "$MODEL_GATE_IF_PHYS_UNKNOWN" = "1" ] && [ -n "$pstrong" ] &&
				queued_model_has_phys "$mkey"; then
				log "同型号但确认是另一台（本机 $pstrong，与同型号既有队列的 MAC/序列号均不同），按新设备处理: $uri ($mm)"
			else
				if [ -n "$pstrong" ]; then
					log "跳过（已有同型号队列，但既有队列拿不到 MAC/序列号、无法证明是新的一台）: $uri ($mm)"
				else
					log "跳过（已有同型号队列，本设备也拿不到可比的 MAC/序列号，无法证明是新的一台）: $uri ($mm)"
				fi
				record_state "$uri" "adopt-model" "-"
				continue
			fi
		fi
		case "$uri" in
		socket://* | lpd://*)
			if [ -n "$mkey" ] && grep -Fxq -- "M:$mkey" "$seen"; then
				log "跳过（同机型已有队列，raw 通道视为同一台）: $uri ($mm)"
				continue
			fi
			;;
		*)
			if [ "$DEDUP_BY_MODEL" = "1" ] && [ -n "$mkey" ] && grep -Fxq -- "M:$mkey" "$seen"; then
				log "跳过（同机型本轮已处理）: $uri ($mm)"
				continue
			fi
			;;
		esac

		quirk_hint "$uri" "${eff_model:-$mm}"

		label=$(san_name "${mm:-$dmfg $eff_model}")
		[ -z "$label" ] && label=$(san_name "$uri")
		qname="${QUEUE_PREFIX}${label}-$(hash6 "$uri")"

		method=""
		model=""
		why=""

		# 1) 人工规则
		if r=$(match_rules "$(printf '%s\t%s\t%s\t%s' "$uri" "$mm" "$did" "$info")"); then
			method="rule"
			model=${r#*|}
			why="命中 $RULES_FILE"
		fi

		# 2) 专用 PPD
		if [ -z "$method" ] && [ "$ENABLE_SPECIALIST" = "1" ]; then
			if s=$(match_ppd "$dmfg" "${eff_model:-$dmdl}" "$mm"); then
				method="specialist"
				model=${s#*|}
				why="专用 PPD 得分 ${s%%|*}"
			fi
		fi

		# 2a) 厂商 backend 断言过型号 → 索引里精确命中（视同 95 分）
		#     低于 device-id 精确匹配的 100，高于 ModelName 模糊命中的 85/90
		if [ -z "$method" ] && [ "$VENDOR_VIEW" = "1" ] && [ -n "$vmm" ]; then
			if s=$(match_ppd_assert "$vmm"); then
				method="vendor-ppd"
				model=${s#*|}
				why="厂商 backend 报「$vmm」精确匹配 PPD"
			fi
		fi

		# 3) 免驱
		if [ -z "$method" ] && [ "$ENABLE_DRIVERLESS" = "1" ]; then
			case "$uri" in
			ipp://* | ipps://* | dnssd://* | http://* | https://*)
				if [ "$DRY_RUN" = "1" ]; then
					method="driverless"
					model="everywhere"
					why="[dry-run] 将尝试 -m everywhere"
				elif lpadmin -p "$qname" -v "$uri" -m everywhere -E \
					-o printer-is-shared=false >/dev/null 2>&1; then
					method="driverless"
					model="everywhere"
					why="IPP Everywhere 现场生成 PPD"
				else
					lpadmin -x "$qname" >/dev/null 2>&1
				fi
				;;
			esac
		fi

		# 4) 通用兜底
		if [ -z "$method" ] && [ "$ENABLE_FALLBACK" = "1" ]; then
			if [ -z "$dcmd" ]; then
				log "无法决策（device-id 无 CMD，且无专用 PPD / 免驱不可用）: $uri ($mm)"
				record_state "$uri" "unmatched" "-"
				continue
			fi
			if model=$(pick_fallback "$dcmd"); then
				method="fallback"
				why="CMD=$dcmd 通用模型"
			fi
		fi

		if [ -z "$method" ]; then
			log "无法决策: $uri ($mm)"
			record_state "$uri" "unmatched" "-"
			continue
		fi

		if [ "$method" = "driverless" ] && [ "$DRY_RUN" != "1" ]; then
			log "已建队列 $qname [$method] $model ← $uri（$why）"
			record_state "$uri" "$method" "$qname"
			mark_applied "$qname" "everywhere"
			mark_seen
			continue
		fi

		add_queue "$qname" "$uri" "$model"
		rc=$?
		case "$rc" in
		0)
			log "已建队列 $qname [$method] $model ← $uri（$why）"
			record_state "$uri" "$method" "$qname"
			mark_applied "$qname" "$model"
			mark_seen
			;;
		4)
			log "将建队列 $qname [$method] $model ← $uri（$why）"
			mark_seen
			;;
		*)
			record_state "$uri" "failed" "-"
			;;
		esac
	done
}

usage() {
	cat <<'EOF'
用法: cups-autosetup.sh [--once|--watch|--event|--status|--forget all|--index|--upgrade-ppd|--check-shared URI|--vendor-view|--usb-id] [--dry-run] [--apply] [--force]

  --once              跑一轮（默认）
  --watch             常驻，间隔 WATCH_INTERVAL 秒
  --status            打印处理记录
  --forget all        清空处理记录（不动 CUPS 队列）
  --index             重建 PPD 索引
  --upgrade-ppd       检查已有队列能不能换成后来才装上的专用 PPD（默认只看）
    --apply           与 --upgrade-ppd 同用：真的换（旧 PPD 备份到 STATE_DIR/ppd-backup）
    --force           与 --upgrade-ppd 同用：连已用专用 PPD 的队列也比一遍（默认只升不降）
  --pin 队列           冻结该队列：以后不再被自动换 PPD（手动改过的驱动不会再被覆盖）
  --unpin 队列         解冻，并把该队列当前 PPD 接纳为新的基线
  --pinned            列出已冻结的队列和脚本当前认可的 PPD 基线
  --check-shared URI  诊断某个设备 URI 会不会被当成"局域网 CUPS 分享出来的队列"
  --vendor-view       打印厂商 backend（cnijbe2 等）枚举出来的设备与型号
  --usb-id            打印每台 usb:// 设备的 1284 device ID 及其来源（lpinfo/sysfs/描述符）
  --event             USB 拓扑一变就立刻跑一轮；网络设备仍按 WATCH_INTERVAL 兜底全扫
  --dry-run           只打印决策，不建队列、不落状态
EOF
}

ACTION=once
CHKURI=""
APPLY=0
FORCE=0
for a in "$@"; do
	case "$a" in
	--once) ACTION=once ;;
	--watch) ACTION=watch ;;
	--status) ACTION=status ;;
	--forget) ACTION=forget ;;
	--index) ACTION=index ;;
	--upgrade-ppd) ACTION=upgradeppd ;;
	--apply) APPLY=1 ;;
	--force) FORCE=1 ;;
	--check-shared) ACTION=chkshared ;;
	--pin) ACTION=pin ;;
	--unpin) ACTION=unpin ;;
	--pinned) ACTION=pinned ;;
	--vendor-view) ACTION=vendorview ;;
	--usb-id) ACTION=usbid ;;
	--event) ACTION=event ;;
	--dry-run) DRY_RUN=1 ;;
	-h | --help) usage; exit 0 ;;
	all) : ;;
	*)
		case "$ACTION" in
		chkshared | pin | unpin) CHKURI=$a ;;
		*)
			log "未知参数: $a"
			usage
			exit 2
			;;
		esac
		;;
	esac
done

mkdir -p "$STATE_DIR" 2>/dev/null

case "$ACTION" in
index)
	build_index
	;;
upgradeppd)
	upgrade_scan "$APPLY"
	;;
status)
	if [ -s "$STATE" ]; then
		awk -F'\t' 'BEGIN{printf "%-64s %-10s %-28s %s\n", "URI", "方式", "队列", "时间"} \
			{printf "%-64s %-10s %-28s %s\n", $1, $2, $3, $4}' "$STATE"
	else
		echo "（还没有记录）"
	fi
	;;
forget)
	rm -f "$STATE"
	log "已清空处理记录，队列保持不变（冻结清单不受影响，仍是 $PIN）"
	;;
pin)
	[ -n "$CHKURI" ] || {
		log "--pin 需要一个队列名"
		exit 2
	}
	pin_queue "$CHKURI" "手动 pin"
	log "已冻结 $CHKURI：以后不会再被自动换 PPD（清单 $PIN；要解冻用 --unpin $CHKURI）"
	;;
unpin)
	[ -n "$CHKURI" ] || {
		log "--unpin 需要一个队列名"
		exit 2
	}
	unpin_queue "$CHKURI"
	log "已解冻 $CHKURI：当前 PPD 已记为新的基线，之后脚本可以再次自动升级它"
	;;
pinned)
	printf '%-34s %-19s %s\n' "已冻结队列" "时间" "原因"
	if [ -s "$PIN" ]; then
		awk -F'\t' '{ printf "%-34s %-19s %s\n", $1, $2, $3 }' "$PIN"
	else
		echo "（pinned.tsv 里没有记录）"
	fi
	[ -n "${PINNED_QUEUES:-}" ] && printf '\n配置文件里的 PINNED_QUEUES：%s\n' "$PINNED_QUEUES"
	printf '\n脚本认可的 PPD 基线（%s）：\n' "$APPLIED"
	if [ -s "$APPLIED" ]; then
		awk -F'\t' '{ printf "  %-34s %s  %s\n", $1, substr($2, 1, 8), $3 }' "$APPLIED"
	else
		echo "  （还没有记录）"
	fi
	;;
chkshared)
	[ -n "$CHKURI" ] || {
		log "--check-shared 需要一个设备 URI"
		exit 2
	}
	load_cups_shared_names
	if [ "$EXCLUDE_CUPS_SHARED" != "1" ]; then
		log "EXCLUDE_CUPS_SHARED=0：不做这项排除，无论如何都会建"
		exit 0
	fi
	if match_rules "$CHKURI" >/dev/null 2>&1; then
		log "会按规则文件处理（$RULES_FILE 命中，不参与分享队列判定）: $CHKURI"
		exit 0
	fi
	if is_cups_shared "$CHKURI"; then
		log "会被排除（判定为局域网 CUPS 分享出来的队列）: $CHKURI"
		[ -n "$CUPS_SHARED_NAMES" ] &&
			log "DNS-SD 里带 rp=printers/… 的服务：$(printf '%s' "$CUPS_SHARED_NAMES" | tr '\n' ' ')"
		exit 0
	fi
	log "不会被排除（当作物理打印机处理）: $CHKURI"
	exit 0
	;;
vendorview)
	vendor_scan
	if [ -s "$VENDOR_VIEW_FILE" ]; then
		awk -F'\t' 'BEGIN{printf "%-56s %-34s %s\n", "URI", "厂商报的型号", "info"} \
			{printf "%-56s %-34s %s\n", $1, $2, $3}' "$VENDOR_VIEW_FILE"
		printf '\n（厂商 backend 枚举慢，结果缓存 %s 秒；要强制刷新先删 %s）\n' "$VENDOR_TTL" "$VENDOR_VIEW_FILE"
	else
		echo "（厂商 backend 没有报出设备；检查 VENDOR_VIEW=1 与 VENDOR_BACKENDS=\"$VENDOR_BACKENDS\" 是否装了）"
	fi
	;;
usbid)
	printf '%-46s %-9s %s\n' "USB URI" "来源" "1284 device ID"
	_n=0
	LANG=C lpinfo -l -v 2>/dev/null | awk '
		{ p = index($0, " = "); if (p < 2) next
		  k = substr($0, 1, p - 1); v = substr($0, p + 3)
		  sub(/^.*\t/, "", k); gsub(/^[ \t]+|[ \t]+$/, "", k)
		  if (k == "uri") { if (uri ~ /^usb:\/\//) print uri "\t" did; uri = v; did = "" }
		  else if (k == "device-id") did = v }
		END { if (uri ~ /^usb:\/\//) print uri "\t" did }' |
		while IFS='	' read -r _u _d; do
			_n=$((_n + 1))
			_src="-"
			[ -n "$_d" ] && _src="lpinfo"
			if [ -z "$_d" ]; then
				_d=$(usb_1284id "$_u")
				[ -n "$_d" ] && _src="sysfs"
			fi
			if [ -z "$_d" ]; then
				_d=$(usb_sysinfo_id "$_u")
				[ -n "$_d" ] && _src="描述符"
			fi
			printf '%-46s %-9s %s\n' "$_u" "$_src" "${_d:-（拿不到）}"
			if [ -n "$_d" ]; then
				printf '%-46s %-9s MFG=%s MDL=%s CMD=%s DES=%s\n' "" "" \
					"$(parse_devid "$_d" | cut -d'|' -f1)" "$(parse_devid "$_d" | cut -d'|' -f2)" \
					"$(parse_devid "$_d" | cut -d'|' -f3)" "$(parse_devid "$_d" | cut -d'|' -f4)"
			fi
		done
	[ "$_n" = "0" ] && echo "（没有 usb:// 设备；USB 打印机要插上并让 lpinfo 能看到，容器里需映射 /dev/bus/usb）"
	echo
	echo "sysfs 可用性："
	echo "  /sys/class/usbmisc        $([ -d "${SYSFS_ROOT:-}/sys/class/usbmisc" ] && echo 有 || echo 无)"
	if ls "${SYSFS_ROOT:-}"/sys/class/usbmisc/lp*/device/ieee1284_id >/dev/null 2>&1; then
		echo "  ieee1284_id（usblp 在用） 有"
	else
		echo "  ieee1284_id（usblp 在用） 无（usblp 没占住设备，或设备没插）"
	fi
	echo "  /sys/bus/usb/devices      $([ -d "${SYSFS_ROOT:-}/sys/bus/usb/devices" ] && echo 有 || echo 无)"
	;;
event)
	if mkdir "$STATE_DIR/.lock.d" 2>/dev/null; then
		trap 'rm -rf "$STATE_DIR/.lock.d"; exit 0' INT TERM
		log "事件模式启动：USB 拓扑一变立刻跑一轮（每 ${EVENT_INTERVAL}s 探测），网络设备每 ${WATCH_INTERVAL}s 兜底全扫"
		last_fp=$(usb_fingerprint)
		tick=$(date +%s)
		while :; do
			sleep "$EVENT_INTERVAL"
			cur_fp=$(usb_fingerprint)
			now=$(date +%s)
			if [ "$cur_fp" != "$last_fp" ]; then
				log "检测到 USB 拓扑变化，立即执行一轮"
				last_fp=$cur_fp
				run_once
				tick=$(date +%s)
			elif [ $((now - tick)) -ge "$WATCH_INTERVAL" ]; then
				run_once
				tick=$(date +%s)
			fi
		done
	else
		log "已有实例在运行，退出"
		exit 1
	fi
	;;
watch)
	if mkdir "$STATE_DIR/.lock.d" 2>/dev/null; then
		trap 'rm -rf "$STATE_DIR/.lock.d"; exit 0' INT TERM
		log "开始监听，间隔 ${WATCH_INTERVAL}s（专用 PPD > 免驱 > 通用兜底）"
		while :; do
			run_once
			sleep "$WATCH_INTERVAL"
		done
	else
		log "已有实例在运行，退出"
		exit 1
	fi
	;;
*)
	run_once
	;;
esac
