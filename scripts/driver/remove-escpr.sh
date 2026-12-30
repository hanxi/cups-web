#!/usr/bin/env bash
# install-escpr.sh 的卸载兜底钩子。
#
# 该驱动在安装时 purge 了镜像自带的 printer-driver-escpr（1.7.8）以接管那批
# 路径，所以卸载后必须把它装回来，否则一代 ESC/P-R 彻底缺席，原来能用的
# 568 个机型也打不了。
#
# 由 driver-remove 在 purge 包、按 manifest.txt 删除文件之后调用；
# 钩子失败只告警，不影响卸载结果（见 docs/driver-management.md）。
set -o pipefail

PKG="printer-driver-escpr"

if dpkg-query -W -f='${db:Status-Status}' "${PKG}" 2>/dev/null | grep -q '^installed$'; then
    echo "[escpr] ${PKG} 已存在，无需恢复"
    exit 0
fi

echo "[escpr] 恢复镜像自带的 ${PKG}"
if ! apt-get install -y --no-install-recommends "${PKG}"; then
    echo "[escpr] WARNING: 恢复 ${PKG} 失败（apt 索引缺失或离线），一体机的一代驱动暂不可用" >&2
    exit 1
fi
echo "[escpr] ${PKG} 已恢复"
