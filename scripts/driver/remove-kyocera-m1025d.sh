#!/bin/bash
# driver-remove 已按包归属和 manifest 删除驱动文件。只清理 postinst 追加的后端。
set -e
[[ "$(dpkg --print-architecture)" == amd64 ]] || exit 0
conf=/etc/sane.d/dll.conf
if [[ -f "$conf" ]] && ! dpkg-query -W -f '${Status}' kyocera-sane 2>/dev/null | grep -q ' installed$'; then
    sed -i -E '/^kyocera(_gdi_a3|_wc3|_wc3_usb)?$/d' "$conf"
fi
