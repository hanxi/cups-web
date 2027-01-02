#!/bin/sh
# 不访问真实打印机或修改本机 CUPS 配置。
set -eu
src=$(dirname "$0")/../../integrations/cups-autosetup/cups-autosetup.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export STATE_DIR=$work LOG_FILE=$work/log AUTOSETUP_CONF=/dev/null
export SYSFS_ROOT=$work PPD_STATE_DIR=$work VENDOR_VIEW=0
unset AUTO_UPGRADE_PPD
sed '/^ACTION=once/,$d' "$src" >"$work/functions"
. "$work/functions"
[ "$AUTO_UPGRADE_PPD" = 0 ]
lpstat() { echo "device for Manual: usb://Canon/A"; }
lpadmin() { echo "$*" >>"$work/calls"; return 1; }
if add_queue manual usb://Canon/B everywhere; then exit 1; fi
[ ! -e "$work/calls" ]
lpstat() { echo "lpstat: No destinations added." >&2; return 1; }
if add_queue New usb://Canon/B everywhere; then exit 1; fi
[ "$(wc -l <"$work/calls")" -eq 1 ]
: >"$work/calls"
ensure_index() { :; }
vendor_scan() { :; }
build_vendor_models() { :; }
scan_devices() { printf '2\tusb://Canon/A\tdirect\tCanon\tCanon A\tMFG:Canon;MDL:A;\n'; }
queue_uris() { printf 'Manual\tusb://Canon/A\n'; }
match_ppd() { echo "100|$work/vendor.ppd"; }
echo '*NickName: "Generic PS"' >"$work/Manual.ppd"
echo vendor >"$work/vendor.ppd"
record_state usb://Canon/A fallback Other
record_state usb://Canon/B fallback Manual
FORCE=1
upgrade_scan 1 || :
upgrade_scan 1 || :
[ ! -s "$work/calls" ]
record_state usb://Canon/A fallback Manual
mark_applied Manual old
lpadmin() { echo "$*" >>"$work/calls"; }
upgrade_scan 1 || :
grep -q '^-p Manual -P ' "$work/calls"
sh "$src" --event &
pid=$!
sleep 1
kill -KILL "$pid"
wait "$pid" 2>/dev/null || :
flock -n "$work/.lock" true
