#!/usr/bin/env bash
# 安装 Epson ESC/P-R（一代）1.8.10 驱动。
#
# 镜像自带的 printer-driver-escpr 是 Debian trixie 的 1.7.8（568 个 PPD）。
# Debian sid 的 1.8.10 有 622 个 PPD，多出 54 个新机型（PX-M731F、EW-M531F、
# WF-3920/4920/4930/5930、EP-889A 等），本脚本把这版装进来。
#
# ── 为什么不用 deb ──────────────────────────────────────────────────────
# 一代 filter 的 RUNPATH 写死 /usr/lib/printer-driver-escpr（Debian 打包时定的），
# wrapper 也写死 /usr/lib/cups/filter/epson-escpr —— 也就是说文件路径必须与镜像里
# 的 printer-driver-escpr 完全重合，装到别处要么找不到共享库，要么 wrapper
# exec 不到 filter。所以这里只能原地升级：先把镜像自带的 apt 包 purge 掉（否则
# 那些路径仍算 baseline 包所有，文件级快照不会接管），再放我们自己的二进制。
# 卸载钩子 remove-escpr.sh 会把 apt 包装回来。
#
# ── 许可 ────────────────────────────────────────────────────────────────
# 二进制与 PPD 是 GPL-2.0，对应源码随发布包分发（sources/ 下的
# epson-inkjet-printer-escpr_1.8.10.orig.tar.gz），满足 GPLv2 §3(a)。
#
# ── 版本门槛 ────────────────────────────────────────────────────────────
# 1.8.10 由 Debian sid 链接 glibc 2.41 构建，硬性要求 glibc >= 2.38。
# trixie(2.41) / Ubuntu 24.04(2.39) 可用；bookworm(2.36)、armbian(2.31)、
# 22.04(2.35) 一律返回 3，让用户继续用镜像自带的 1.7.8。
#
# 升级版本时：先构建三架构 tar.gz 并上传到 Release，再同步更新版本、地址与 SHA256。
set -eo pipefail

# ────────────────────────────────────────────────────────────────────
# 配置
# ────────────────────────────────────────────────────────────────────
ESCPR_VERSION="1.8.10"
# 三架构分包各约 4.8 MB（622 个 .ppd.gz + filter + lib），不必拉整个整合包。
ESCPR_MIRROR_BASE="https://github.com/look0613415/Epson-ESC-P-R-amd64-arm64-armhf/releases/download/v1.4.5"
ESCPR_TGZ_AMD64_URL="${ESCPR_MIRROR_BASE}/escpr-1810-amd64.tar.gz"
ESCPR_TGZ_ARM64_URL="${ESCPR_MIRROR_BASE}/escpr-1810-arm64.tar.gz"
ESCPR_TGZ_ARMHF_URL="${ESCPR_MIRROR_BASE}/escpr-1810-armhf.tar.gz"
ESCPR_TGZ_AMD64_SHA256="8ce09f93eaf07d708421f1525923b8aa9918f2d4c6d0fdf46168a32c1eb3d1ef"
ESCPR_TGZ_ARM64_SHA256="eeeac7f90e0a685bec8cb1ce1271d0a71d57228a491198d65bc6dfaad3a6f009"
ESCPR_TGZ_ARMHF_SHA256="83777c6905b9a0351739a5762854a015ee58598c18b67a655f3682ad18e046af"
# 二进制会被 CUPS 以 root 执行，PPD 会被 lpadmin 直接读取，下载又经过第三方反代，
# 所以三个包都必须按 SHA256 校验。
ESCPR_GLIBC_MIN="2.38"

# 安装位置与 Debian 包保持一致（见文件头 RUNPATH 说明）。
ESCPR_FILTER_DIR="/usr/lib/cups/filter"
ESCPR_LIB_DIR="/usr/lib/printer-driver-escpr"
ESCPR_PPD_DIR="/usr/share/cups/model/epson-escpr-1810"
ESCPR_APT_PKG="printer-driver-escpr"

# ── GitHub 下载：镜像优先 + 上游兜底 + 强制 SHA256 ──────────────────────
_GH_LIB="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/github-download.sh"
if [ ! -f "${_GH_LIB}" ]; then
    echo "[escpr] FATAL: 缺少 ${_GH_LIB}"
    exit 1
fi
# shellcheck source=scripts/driver/github-download.sh
. "${_GH_LIB}"

BUILD_DIR=""
_APT_PURGED=0
_INSTALLED=0

# 全局只注册一个 EXIT trap（同一信号只保留最后一个 handler）。
# 中途失败时若已 purge 掉 apt 包，必须把它装回来，否则这台机器的 escpr 队列直接打不出来。
_cleanup() {
    local rc=$?
    if [ -n "${BUILD_DIR}" ]; then
        rm -rf "${BUILD_DIR}"
    fi
    if [ "${rc}" -ne 0 ] && [ "${_APT_PURGED}" = "1" ] && [ "${_INSTALLED}" = "0" ]; then
        echo "[escpr] 安装失败，回滚：重新安装 ${ESCPR_APT_PKG}" >&2
        apt-get install -y --no-install-recommends "${ESCPR_APT_PKG}" || \
            echo "[escpr] WARNING: 回滚失败，请手动 apt-get install ${ESCPR_APT_PKG}" >&2
    fi
    return $rc
}
trap _cleanup EXIT

# ────────────────────────────────────────────────────────────────────
# 架构选择（Debian 架构名，与 driver-install.sh 一致）
# ────────────────────────────────────────────────────────────────────
ARCH="$(dpkg --print-architecture 2>/dev/null || uname -m)"
case "${ARCH}" in
    amd64)
        ESCPR_URL="${ESCPR_TGZ_AMD64_URL}"
        ESCPR_SHA256="${ESCPR_TGZ_AMD64_SHA256}"
        ;;
    arm64)
        ESCPR_URL="${ESCPR_TGZ_ARM64_URL}"
        ESCPR_SHA256="${ESCPR_TGZ_ARM64_SHA256}"
        ;;
    armhf)
        ESCPR_URL="${ESCPR_TGZ_ARMHF_URL}"
        ESCPR_SHA256="${ESCPR_TGZ_ARMHF_SHA256}"
        ;;
    *)
        echo "[escpr] arch=${ARCH} 没有预编译包（仅 amd64 / arm64 / armhf），跳过"
        exit 3
        ;;
esac

# ────────────────────────────────────────────────────────────────────
# glibc 门槛：1.8.10 需要 >= 2.38
# ────────────────────────────────────────────────────────────────────
escpr_glibc_version() {
    # 老版 ldd 输出 "ldd (Debian EGLIBC 2.13-38+deb7u4) 2.13"，
    # 新版 "ldd (Debian GLIBC 2.41-6) 2.41"，统一取末尾版本号。
    ldd --version 2>/dev/null | head -1 | grep -oE '[0-9]+\.[0-9]+$'
}
GLIBC_VER="$(escpr_glibc_version || true)"
if [ -z "${GLIBC_VER}" ]; then
    echo "[escpr] WARNING: 读不到 glibc 版本，按不满足 ${ESCPR_GLIBC_MIN} 处理"
    exit 3
fi
if ! printf '%s\n%s\n' "${ESCPR_GLIBC_MIN}" "${GLIBC_VER}" | sort -V -C; then
    echo "[escpr] glibc ${GLIBC_VER} < ${ESCPR_GLIBC_MIN}：1.8.10 无法运行，继续使用镜像自带的 1.7.8（568 个 PPD）"
    exit 3
fi

echo "[escpr] arch=${ARCH} glibc=${GLIBC_VER} → installing ${ESCPR_VERSION} (622 PPD)"

# ────────────────────────────────────────────────────────────────────
# 下载
# ────────────────────────────────────────────────────────────────────
BUILD_DIR="$(mktemp -d "${TMPDIR:-/tmp}/escpr-build.XXXXXX")"
cd "${BUILD_DIR}"
echo "[escpr] downloading from mirror ${ESCPR_URL}"
github_download "${ESCPR_URL}" escpr.tar.gz "${ESCPR_SHA256}"
tar xzf escpr.tar.gz

for f in filter/epson-escpr filter/epson-escpr-wrapper lib/libescpr.so.1.0.0; do
    [ -f "${f}" ] || { echo "[escpr] FATAL: 包内缺少 ${f}" >&2; exit 1; }
done

# ────────────────────────────────────────────────────────────────────
# 让出 Debian 包占用的路径
# ────────────────────────────────────────────────────────────────────
# 不 purge 的话，/usr/lib/cups/filter/epson-escpr 等路径仍算 baseline 包
# （printer-driver-escpr，镜像层自带）所有，driver-install 的归属守卫会拒绝
# 接管它们 → 文件级快照为空 → 容器重建后驱动消失、只剩 apt 的 1.7.8。
if dpkg-query -W -f='${db:Status-Status}' "${ESCPR_APT_PKG}" 2>/dev/null | grep -q '^installed$'; then
    echo "[escpr] 移除镜像自带的 ${ESCPR_APT_PKG}（1.7.8），由本驱动接管这批路径"
    _APT_PURGED=1
    if ! apt-get purge -y "${ESCPR_APT_PKG}"; then
        echo "[escpr] FATAL: purge ${ESCPR_APT_PKG} 失败（apt 锁？），未做任何改动" >&2
        exit 1
    fi
fi

# ────────────────────────────────────────────────────────────────────
# 安装
# ────────────────────────────────────────────────────────────────────
mkdir -p "${ESCPR_FILTER_DIR}" "${ESCPR_LIB_DIR}" "${ESCPR_PPD_DIR}"
install -m 755 filter/epson-escpr "${ESCPR_FILTER_DIR}/epson-escpr"
install -m 755 filter/epson-escpr-wrapper "${ESCPR_FILTER_DIR}/epson-escpr-wrapper"
install -m 644 lib/libescpr.so.1.0.0 "${ESCPR_LIB_DIR}/libescpr.so.1.0.0"
ln -sfn libescpr.so.1.0.0 "${ESCPR_LIB_DIR}/libescpr.so.1"

# PPD 直接放成 .ppd.gz：CUPS 认 .ppd.gz，体积只有解压后的八分之一。
# 先清掉上一次装的，避免 1.7.8/1.8.10 版本互换后残留指向已不存在机型的 PPD。
rm -f "${ESCPR_PPD_DIR}"/*.ppd "${ESCPR_PPD_DIR}"/*.ppd.gz
cp -f ppd/*.ppd.gz "${ESCPR_PPD_DIR}/"

# ────────────────────────────────────────────────────────────────────
# 校验
# ────────────────────────────────────────────────────────────────────
# filter 的 RUNPATH 指向 ${ESCPR_LIB_DIR}，这里实际跑一次 ldd，
# 确认 libescpr 能被解析——否则打印时才报 "cannot open shared object file"。
if ! ldd "${ESCPR_FILTER_DIR}/epson-escpr" 2>/dev/null | grep -q 'libescpr\.so\.1 =>'; then
    echo "[escpr] FATAL: filter 无法解析 libescpr.so.1" >&2
    ldd "${ESCPR_FILTER_DIR}/epson-escpr" 2>&1 | grep -i escpr >&2 || true
    exit 1
fi

ppd_count="$(find "${ESCPR_PPD_DIR}" -maxdepth 1 -name '*.ppd.gz' | wc -l)"
if [ "${ppd_count}" -lt 600 ]; then
    echo "[escpr] FATAL: PPD 数量异常（${ppd_count}），期望 622" >&2
    exit 1
fi

_INSTALLED=1
echo "[escpr] installed ${ESCPR_VERSION} (${ARCH}): ${ppd_count} 个 PPD，filter + libescpr 已就位"
echo "[escpr] 1.7.8 未覆盖的 54 个机型现在可用；1.7.8 原有 568 个机型不受影响"
