#!/bin/sh
# cups-autosetup 安装脚本：自动判断本机是 systemd 还是 supervisord，装到能管得住进程的那一边。
#
#   ./install.sh              安装 + 启动（可重复执行，幂等）
#   ./install.sh --status     看装在哪、服务是否在跑
#   ./install.sh --uninstall  停服务并移除服务定义（保留队列、状态与配置）
#   ./install.sh --purge      在 --uninstall 基础上再删配置与状态目录
#
# 判定顺序：
#   1. /run/systemd/system 存在且 PID1 是 systemd 或 systemctl 可用  -> systemd unit
#   2. 有正在跑的 supervisord                                     -> supervisord 配置（目录/通配符按它的 include 推断）
#   3. 两者都没有                                                -> cron 守护（每分钟拉起一次），并立刻启动一次
set -u

SELF_DIR=$(cd "$(dirname "$0")" && pwd)
SRC_SH="$SELF_DIR/cups-autosetup.sh"
SRC_CONF="$SELF_DIR/cups-autosetup.conf"
SRC_SYSTEMD="$SELF_DIR/cups-autosetup.service"
SRC_SUPERVISOR="$SELF_DIR/cups-autosetup.supervisor.conf"
SRC_README="$SELF_DIR/README.md"

BIN=/usr/local/sbin/cups-autosetup.sh
CONF=/etc/cups-autosetup.conf
DOC=/usr/local/share/doc/cups-autosetup/README.md
RULES=/etc/cups-autosetup.rules
STATE_DIR=/var/lib/cups-autosetup
SYSTEMD_UNIT=/etc/systemd/system/cups-autosetup.service
CRON_FILE=/etc/cron.d/cups-autosetup
SUPERVISOR_DIR=/etc/supervisor/conf.d
SUPERVISOR_CONF=""
MODE=""

say() { printf '%s\n' "$*"; }
warn() { printf '提示: %s\n' "$*" >&2; }
die() { printf '错误: %s\n' "$*" >&2; exit 1; }

# ---------- 探测 ----------

detect_mode() {
	# systemd：光是"有 systemctl 这个文件"不算，容器里常装着却连不上 bus
	if [ -d /run/systemd/system ] && [ "$(ps -p 1 -o comm= 2>/dev/null)" = "systemd" ]; then
		echo systemd
		return 0
	fi
	if command -v systemctl >/dev/null 2>&1 && systemctl is-system-running >/dev/null 2>&1; then
		echo systemd
		return 0
	fi
	if command -v supervisorctl >/dev/null 2>&1 && pgrep -f '[s]upervisord' >/dev/null 2>&1; then
		echo supervisor
		return 0
	fi
	if command -v cron >/dev/null 2>&1 || command -v crond >/dev/null 2>&1; then
		echo cron
		return 0
	fi
	echo none
}

# 正在跑的 supervisord 用的是哪份配置（可能 -c 指定，也可能是默认路径）
supervisord_conf() {
	pid=$(pgrep -f '[s]upervisord' 2>/dev/null | head -1)
	if [ -n "${pid:-}" ] && [ -r "/proc/$pid/cmdline" ]; then
		c=$(tr '\0' ' ' <"/proc/$pid/cmdline" | sed -n 's/.*-c[[:space:]]\+\([^[:space:]]*\).*/\1/p')
		[ -n "${c:-}" ] && [ -f "$c" ] && {
			printf '%s\n' "$c"
			return 0
		}
	fi
	for f in /etc/supervisor/supervisord.conf /etc/supervisord.conf; do
		[ -f "$f" ] && {
			printf '%s\n' "$f"
			return 0
		}
	done
	return 1
}

# 已经装过的话，复用原来那个文件名，避免同一 program 被定义两次
find_existing_supervisor_conf() {
	for d in "$SUPERVISOR_DIR" /etc/supervisord.d; do
		[ -d "$d" ] || continue
		f=$(grep -l '\[program:cups-autosetup\]' "$d"/*.conf 2>/dev/null | head -1)
		[ -n "${f:-}" ] && {
			printf '%s\n' "$f"
			return 0
		}
	done
	return 1
}

# 按 supervisord 的 [include] 通配符算出"我们该叫什么名字"
resolve_supervisor_conf() {
	if f=$(find_existing_supervisor_conf); then
		printf '%s\n' "$f"
		return 0
	fi
	main=$(supervisord_conf) || main=""
	if [ -n "$main" ]; then
		pat=$(grep -h -E '^[[:space:]]*files[[:space:]]*=' "$main" 2>/dev/null |
			tail -1 | sed 's/^[^=]*=[[:space:]]*//')
		if [ -n "$pat" ]; then
			first=$(printf '%s\n' "$pat" | tr ' ' '\n' | grep '\.conf$' | head -1)
			if [ -n "$first" ]; then
				dir=$(dirname "$first")
				base=$(basename "$first")
				case "$base" in
				*'*'*)
					name=$(printf '%s' "$base" | sed 's/\*/autosetup/')
					[ "$name" = "autosetup.conf" ] && name="cups-autosetup.conf"
					;;
				*) name="cups-autosetup.conf" ;;
				esac
				printf '%s\n' "$dir/$name"
				return 0
			fi
		fi
		# 主配置没有 [include]：落在它旁边，稍后补 include 行
		printf '%s\n' "$(dirname "$main")/cups-autosetup.conf"
		return 0
	fi
	printf '%s\n' "$SUPERVISOR_DIR/cups-autosetup.conf"
}

supervisor_has_include() {
	main=$(supervisord_conf) || return 1
	grep -qE '^[[:space:]]*files[[:space:]]*=' "$main" 2>/dev/null
}

# ---------- 安装 ----------

install_files() {
	[ -f "$SRC_SH" ] || die "找不到 $SRC_SH（请在解包目录里执行本脚本）"
	[ -f "$SRC_CONF" ] || die "找不到 $SRC_CONF"

	install -d "$(dirname "$BIN")" "$(dirname "$CONF")" "$(dirname "$DOC")" "$STATE_DIR" 2>/dev/null
	# 先写临时文件再 mv：并排覆盖正在运行的脚本会让 sh 读到"半新半旧"的字节
	# （sh 是边读边执行，install/cp 直接 truncate 目标文件）。
	tmp_bin="$BIN.new.$$"
	install -m 0755 "$SRC_SH" "$tmp_bin" && mv -f "$tmp_bin" "$BIN"
	install -m 0644 "$SRC_CONF" "$CONF"
	[ -f "$SRC_README" ] && install -m 0644 "$SRC_README" "$DOC"
	[ -f "$RULES" ] || : >"$RULES"
	say "文件已就位：$BIN / $CONF / $DOC"
}

start_systemd() {
	[ -f "$SRC_SYSTEMD" ] || die "找不到 $SRC_SYSTEMD"
	install -m 0644 "$SRC_SYSTEMD" "$SYSTEMD_UNIT"
	# 容器里残留的 enable 符号链接没有意义，顺手清掉
	rm -f /etc/systemd/system/multi-user.target.wants/cups-autosetup.service
	systemctl daemon-reload || die "systemctl daemon-reload 失败"
	systemctl enable cups-autosetup >/dev/null 2>&1
	systemctl restart cups-autosetup || die "systemctl start 失败，看 journalctl -u cups-autosetup"
	MODE=systemd
	say "已用 systemd 托管：$SYSTEMD_UNIT"
}

start_supervisor() {
	[ -f "$SRC_SUPERVISOR" ] || die "找不到 $SRC_SUPERVISOR"
	SUPERVISOR_CONF=$(resolve_supervisor_conf)
	dir=$(dirname "$SUPERVISOR_CONF")
	[ -d "$dir" ] || install -d "$dir"
	install -m 0644 "$SRC_SUPERVISOR" "$SUPERVISOR_CONF"
	say "supervisord 配置：$SUPERVISOR_CONF"

	# 主配置没有 [include] 时，我们这份不会生效，得补一行
	if ! supervisor_has_include; then
		main=$(supervisord_conf)
		if [ -n "$main" ]; then
			cp -a "$main" "$main.bak.cups-autosetup" 2>/dev/null
			printf '\n[include]\nfiles = %s\n' "$SUPERVISOR_CONF" >>"$main"
			warn "已给 $main 追加 [include]（备份 $main.bak.cups-autosetup），需 supervisorctl shutdown 后重启 supervisord 才生效"
		fi
	fi

	# 同名 program 若已存在，先停掉再 update，避免 "already exists"
	supervisorctl stop cups-autosetup >/dev/null 2>&1
	supervisorctl reread >/dev/null 2>&1
	supervisorctl update >/dev/null 2>&1
	if supervisorctl status cups-autosetup 2>/dev/null | grep -q 'no such process'; then
		die "supervisord 没加载到 $SUPERVISOR_CONF，检查它的 [include] 通配符是否覆盖该文件名"
	fi
	supervisorctl restart cups-autosetup >/dev/null 2>&1
	MODE=supervisor
	say "已用 supervisord 托管：$SUPERVISOR_CONF"
}

start_cron() {
	{
		printf 'SHELL=/bin/sh\nPATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n'
		printf '* * * * * root pgrep -f "[c]ups-autosetup.sh --event" >/dev/null 2>&1 || %s --event >/dev/null 2>&1\n' "$BIN"
	} >"$CRON_FILE"
	chmod 0644 "$CRON_FILE"
	MODE=cron
	say "没有 systemd 也没有 supervisord，已装 cron 守护：$CRON_FILE（每分钟检查一次，缺进程就拉起）"
	pgrep -f '[c]ups-autosetup.sh --event' >/dev/null 2>&1 ||
		nohup "$BIN" --event >/dev/null 2>&1 &
}

report() {
	say ""
	case "$MODE" in
	systemd) systemctl --no-pager --lines=0 status cups-autosetup 2>/dev/null | sed -n '1,4p' ;;
	supervisor) supervisorctl status cups-autosetup 2>/dev/null ;;
	cron)
		pgrep -f '[c]ups-autosetup.sh --event' >/dev/null 2>&1 &&
			say "进程在跑" || say "进程未在跑（cron 一分钟内会拉起）"
		;;
	esac
	say ""
	say "接下来："
	say "  $BIN --dry-run      # 只看决策"
	say "  $BIN --status       # 看处理记录"
	say "  tail -f /var/log/cups-autosetup.log"
}

# ---------- 卸载 ----------

uninstall() {
	purge=${1:-0}
	if [ -f "$SYSTEMD_UNIT" ]; then
		systemctl disable --now cups-autosetup >/dev/null 2>&1
		rm -f "$SYSTEMD_UNIT" /etc/systemd/system/multi-user.target.wants/cups-autosetup.service
		systemctl daemon-reload >/dev/null 2>&1
		say "已移除 systemd unit"
	fi
	if f=$(find_existing_supervisor_conf); then
		supervisorctl stop cups-autosetup >/dev/null 2>&1
		rm -f "$f"
		supervisorctl reread >/dev/null 2>&1
		supervisorctl update >/dev/null 2>&1
		say "已移除 supervisord 配置 $f"
	fi
	rm -f "$CRON_FILE"
	# 兜底：还在跑的进程停掉
	pkill -f '[c]ups-autosetup.sh --event' 2>/dev/null
	rm -rf "$STATE_DIR/.lock.d"
	say "已停止监听进程（CUPS 队列一个没动）"

	if [ "$purge" = "1" ]; then
		rm -f "$BIN" "$CONF" "$DOC" "$RULES"
		rm -rf "$STATE_DIR"
		say "已删除脚本、配置与状态目录"
	fi
}

status() {
	say "systemd unit : $([ -f "$SYSTEMD_UNIT" ] && echo "$SYSTEMD_UNIT" || echo 未安装)"
	if f=$(find_existing_supervisor_conf); then
		say "supervisor   : $f"
	else
		say "supervisor   : 未安装"
	fi
	say "cron         : $([ -f "$CRON_FILE" ] && echo "$CRON_FILE" || echo 未安装)"
	say "进程         : $(pgrep -f '[c]ups-autosetup.sh --event' >/dev/null 2>&1 && echo 在跑 || echo 未运行)"
	say ""
	if [ -f "$BIN" ]; then "$BIN" --status | head -n 20; fi
}

# ---------- 入口 ----------

ACTION=install
case "${1:-}" in
--status) ACTION=status ;;
--uninstall) ACTION=uninstall ;;
--purge) ACTION=purge ;;
-h | --help)
	sed -n '2,18p' "$0" | sed 's/^# \{0,1\}//'
	exit 0
	;;
"") : ;;
*) die "未知参数: $1（用 --help 看用法）" ;;
esac

case "$ACTION" in
status) status ;;
uninstall) uninstall 0 ;;
purge) uninstall 1 ;;
install)
	install_files
	MODE=$(detect_mode)
	case "$MODE" in
	systemd) start_systemd ;;
	supervisor) start_supervisor ;;
	cron) start_cron ;;
	*) die "既没有 systemd、supervisord，也没有 cron，无法托管。可手工运行：$BIN --event &" ;;
	esac
	report
	;;
esac
