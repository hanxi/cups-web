#!/bin/sh
# 假 sysfs 自检：验证 USB 1284 device ID 的三个来源（不需要真打印机）
SRC=$(dirname "$0")/cups-autosetup.sh
T=$(mktemp -d) || exit 1
trap 'rm -rf "$T"' EXIT
mkdir -p "$T/sys/bus/usb/devices/4-1" "$T/sys/bus/usb/devices/4-1:1.0" "$T/sys/bus/usb/devices/5-1" \
	"$T/sys/bus/usb/devices/2-1" "$T/sys/class/usbmisc"

# 设备 4-1：佳能 G4010（usblp 已占住 → 有完整 1284 ID）
printf '04a9\n' >"$T/sys/bus/usb/devices/4-1/idVendor"
printf '1796\n' >"$T/sys/bus/usb/devices/4-1/idProduct"
printf 'Canon\n' >"$T/sys/bus/usb/devices/4-1/manufacturer"
printf 'G4010 series\n' >"$T/sys/bus/usb/devices/4-1/product"
printf 'KLLS00439\n' >"$T/sys/bus/usb/devices/4-1/serial"
printf '00\n' >"$T/sys/bus/usb/devices/4-1/bDeviceClass"
printf '07\n' >"$T/sys/bus/usb/devices/4-1:1.0/bInterfaceClass"
printf 'MFG:Canon;MDL:G4010 series;CMD:URF,BV,ESCPR;DES:Canon G4010 series;\n' \
	>"$T/sys/bus/usb/devices/4-1:1.0/ieee1284_id"
# 设备 2-1：只有描述符，没有 1284 ID（模拟 CUPS 用 libusb 抢占了 usblp）
mkdir -p "$T/sys/bus/usb/devices/2-1:1.0"
printf '07\n' >"$T/sys/bus/usb/devices/2-1:1.0/bInterfaceClass"
printf '04b8\n' >"$T/sys/bus/usb/devices/2-1/idVendor"
printf '0005\n' >"$T/sys/bus/usb/devices/2-1/idProduct"
printf 'EPSON\n' >"$T/sys/bus/usb/devices/2-1/manufacturer"
printf 'L805 Series\n' >"$T/sys/bus/usb/devices/2-1/product"
printf 'XK1Y200001\n' >"$T/sys/bus/usb/devices/2-1/serial"
printf '00\n' >"$T/sys/bus/usb/devices/2-1/bDeviceClass"
# 设备 5-1：hub，应被忽略
printf '1d6b\n' >"$T/sys/bus/usb/devices/5-1/idVendor"
printf '0002\n' >"$T/sys/bus/usb/devices/5-1/idProduct"
printf '09\n' >"$T/sys/bus/usb/devices/5-1/bDeviceClass"
# usblp 的类设备（symlink 指向接口）
ln -s ../../../bus/usb/devices/4-1:1.0 "$T/sys/class/usbmisc/lp0"

sed -n '/^norm()/,/^}/p' "$SRC" >"$T/fn.sh"
sed -n '/^parse_devid()/,/^}/p' "$SRC" >>"$T/fn.sh"
sed -n '/^usb_devdir()/,/^# ---- 物理身份/p' "$SRC" | head -n -1 >>"$T/fn.sh"
# shellcheck disable=SC1090
. "$T/fn.sh"
SYSFS_ROOT=$T
norm() { printf '%s' "$1" | tr 'A-Z' 'a-z' | tr -s ' '; }

ok=0; ng=0
chk() { # 标题 期望 实际
	if [ "$2" = "$3" ]; then ok=$((ok + 1)); printf 'PASS  %-34s %s\n' "$1" "${3:-（空）}"
	else ng=$((ng + 1)); printf 'FAIL  %-34s 期望[%s] 实际[%s]\n' "$1" "$2" "$3"; fi
}

U1="usb://Canon/G4010%20series?serial=KLLS00439"
U2="usb://EPSON/L805%20Series?serial=XK1Y200001"
U3="usb://Canon/G4010%20series?serial=NOPE"

chk "devdir 按序列号定位" "4-1" "$(basename "$(usb_devdir "$U1")")"
chk "1284ID 从 usblp 类设备取全串" \
	"MFG:Canon;MDL:G4010 series;CMD:URF,BV,ESCPR;DES:Canon G4010 series;" \
	"$(usb_1284id "$U1")"
chk "1284ID 解析出 CMD" "URF,BV,ESCPR" "$(parse_devid "$(usb_1284id "$U1")" | cut -d'|' -f3)"
chk "无 1284ID 时退回描述符" "MFG:EPSON;MDL:L805 Series;SN:XK1Y200001;VID:04b8;PID:0005;" "$(usb_sysinfo_id "$U2")"
chk "序列号不匹配时按型号兜底" "4-1" "$(basename "$(usb_devdir "$U3")")"
chk "两台 printer 类设备时不瞎猜" "" "$(basename "$(usb_devdir "usb://X/Y?serial=ZZZ")")"

# 第二棵假树：只有一台 printer + 一个 U 盘 + 一个 hub，且序列号/型号都对不上
T2=$T/second
mkdir -p "$T2/sys/bus/usb/devices/3-1" "$T2/sys/bus/usb/devices/3-1:1.0" \
	"$T2/sys/bus/usb/devices/3-2" "$T2/sys/bus/usb/devices/3-2:1.0" "$T2/sys/class/usbmisc"
printf '04a9\n' >"$T2/sys/bus/usb/devices/3-1/idVendor"
printf '1796\n' >"$T2/sys/bus/usb/devices/3-1/idProduct"
printf 'G4010 series\n' >"$T2/sys/bus/usb/devices/3-1/product"
printf '07\n' >"$T2/sys/bus/usb/devices/3-1:1.0/bInterfaceClass"
printf '152d\n' >"$T2/sys/bus/usb/devices/3-2/idVendor"
printf '2590\n' >"$T2/sys/bus/usb/devices/3-2/idProduct"
printf 'Generic USB Device\n' >"$T2/sys/bus/usb/devices/3-2/product"
printf '08\n' >"$T2/sys/bus/usb/devices/3-2:1.0/bInterfaceClass" # 08 = mass storage
printf 'MFG:Canon;MDL:G4010 series;CMD:URF,BV,ESCPR;DES:;\n' >"$T2/sys/bus/usb/devices/3-1:1.0/ieee1284_id"
ln -s ../../../bus/usb/devices/3-1:1.0 "$T2/sys/class/usbmisc/lp0"
SYSFS_ROOT=$T2
chk "只剩一台 printer 类设备时兜底定位" "3-1" "$(basename "$(usb_devdir "usb://X/Y?serial=ZZZ")")"
chk "该树取 1284ID" "MFG:Canon;MDL:G4010 series;CMD:URF,BV,ESCPR;DES:;" "$(usb_1284id "usb://X/Y?serial=ZZZ")"
SYSFS_ROOT=$T

printf '\n结果: %s 通过 / %s 失败\n' "$ok" "$ng"
[ "$ng" = "0" ]
