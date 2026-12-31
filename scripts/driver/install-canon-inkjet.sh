#!/usr/bin/env bash
# Canon IJ 喷墨官方驱动（cnijfilter2 6.90）：amd64 + arm64。
#
# 覆盖机型：PIXMA / MAXIFY 喷墨系列，随包 179 个 PPD —— G（G1020…G7080）、
# GX（GX1000…GX7100i）、GM（GM2000/2080/4000/4080）、TS、TR、MG、MB、E、
# XK、iB、MX 等。与 canon-ufr2（激光）、canon-capt（LBP2900）互补。
#
# ────────────────────────────────────────────────────────────────────
# 为什么不用免驱（IPP Everywhere）
# ────────────────────────────────────────────────────────────────────
# G/TS 系列大多支持 AirPrint，免驱也能出纸；原厂 PPD 的价值在高级选项：
# 双面、纸盒选择、无边距、维护动作与墨量查询（本包的 cnijlgmon3）。网页
# 「管理 → 驱动」检测到 vendor PPD 匹配时才会把队列归为 ready。
#
# ────────────────────────────────────────────────────────────────────
# 架构覆盖
# ────────────────────────────────────────────────────────────────────
# Canon 的 deb 归档（cnijfilter2-6.90-1-deb.tar.gz）只提供四个架构：
#   packages/cnijfilter2_6.90-1_amd64.deb     → amd64
#   packages/cnijfilter2_6.90-1_arm64.deb     → arm64
#   packages/cnijfilter2_6.90-1_i386.deb      → i386（Debian 已弃，不用）
#   packages/cnijfilter2_6.90-1_mips64el.deb  → 龙芯，本镜像不覆盖
# 没有 32 位 ARM（armhf）二进制 —— 根因是 com/libs_bin_* 里的 4 个闭源
# .so（libcnbpcnclapicom2 / libcnbpnet20 / libcnbpnet30 / libcnnet2）只有
# 上述四种构建。所以 armhf 直接 exit 3，让它走免驱，别让用户以为能装。
#
# ────────────────────────────────────────────────────────────────────
# 下载策略（与 escpr2/epson-cn 的 GitHub 镜像路线不同，这里故意直连厂商）
# ────────────────────────────────────────────────────────────────────
# Canon EULA 第 2 条(1) 禁止 rent/lease/sublicense/sell/assign/convey/
# transfer，deb 内含闭源库，因此**不能**把它上传到本仓库的 cups-driver
# Release 做镜像（和 escpr2 那种 GPL 驱动的情况不同）。只能在安装时从
# 佳能官方 CDN 现取，SHA-256 由本脚本内置常量校验，不依赖镜像站信誉。
# 升级版本时同步更新 CANON_IJ_VERSION / CANON_IJ_TARBALL / CANON_IJ_SHA256，
# 并重新下载核对哈希。
# fail-fast：下载、校验、dpkg 任一步失败立即非零退出，避免镜像里缺驱动
# 却静默成功。

set -eo pipefail

ARCH="$(dpkg --print-architecture)"
case "${ARCH}" in
    amd64|arm64)
        ;;
    *)
        # 退出码约定（全部 install-*.sh 共同遵守）：0 成功，3 架构不支持。
        # 必须用 3：driver-install 对 0 会写 manifest.txt，Web UI 于是显示
        # “已安装”，用户以为能用，实际 filter 根本不存在。
        echo "[canon-inkjet] unsupported arch=${ARCH} (Canon IJ driver has no ${ARCH} binary; supported: amd64/arm64). Use driverless (IPP Everywhere) instead."
        exit 3
        ;;
esac

# ────────────────────────────────────────────────────────────────────
# 配置（升级版本时同步更新这一组）
# ────────────────────────────────────────────────────────────────────
CANON_IJ_VERSION="6.90"
CANON_IJ_TARBALL="cnijfilter2-${CANON_IJ_VERSION}-1-deb.tar.gz"
# GDS 路径里的二级目录（7/.../01）会随版本号变化，升级时去佳能下载页抓新
# URL：https://id.canon/id/support/0101281701 （IJ Printer Driver Ver. 6.90
# for Linux, debian Packagearchive）。
CANON_IJ_URL="https://gdlp01.c-wss.com/gds/7/0100012817/01/${CANON_IJ_TARBALL}"
CANON_IJ_SHA256="d52490da9e6eeac84f9cda9cc6757254e5101d6c640f933ff041679a28ca0802"
CANON_IJ_UA="Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"

DEB_NAME="cnijfilter2_${CANON_IJ_VERSION}-1_${ARCH}.deb"

BUILD_DIR="$(mktemp -d /tmp/canon-ij.XXXXXX)"
trap 'rm -rf "${BUILD_DIR}"' EXIT

cd "${BUILD_DIR}"

echo "[canon-inkjet] arch=${ARCH} → packages/${DEB_NAME}"
echo "[canon-inkjet] downloading ${CANON_IJ_URL}"
wget --tries=3 --timeout=60 --retry-connrefused \
     --user-agent="${CANON_IJ_UA}" \
     -O "${CANON_IJ_TARBALL}" "${CANON_IJ_URL}"

# SHA-256 必须校验：这是会被 dpkg -i 以 root 安装的二进制，且来源是厂商 CDN
# 而不是我们维护的镜像。
echo "${CANON_IJ_SHA256}  ${CANON_IJ_TARBALL}" | sha256sum -c - >/dev/null \
    || { echo "[canon-inkjet] FATAL: SHA256 mismatch for ${CANON_IJ_TARBALL}"; exit 1; }

mkdir -p src
tar xzf "${CANON_IJ_TARBALL}" -C src --strip-components=1

# 用 find 兜底：Canon 偶尔调整目录层级/大小写。
DEB_PATH="$(find src -type f -name "${DEB_NAME}" -print -quit 2>/dev/null || true)"
if [ -z "${DEB_PATH}" ]; then
    echo "[canon-inkjet] FATAL: deb not found in tarball, expected ${DEB_NAME}"
    echo "[canon-inkjet]   tarball layout:"
    find src -maxdepth 4 -type f -name "*.deb" || true
    exit 1
fi

echo "[canon-inkjet] installing ${DEB_PATH}"

# ── 包级持久化：把 .deb 原件交给 driver-install 归档 ──────────────────
# 原因：本包的产物大量落在文件级白名单之外 —— 4 个闭源库装到裸 /usr/lib、
# 179 个 PPD 在 /usr/share/ppd（白名单内，但 /usr/share/cups/model 里的是
# postinst 建的软链）、cnnet.ini 在 /usr/lib/bjlib2、命令在 /usr/bin。
# 只有归档 .deb + 重建时重跑 postinst 才能完整恢复。
# 故意 `|| true`：归档失败不影响安装成败，也不改变退出码语义（0/3/其他）。
if [ -n "${DRIVER_PKG_DIR:-}" ]; then
    cp -a "${DEB_PATH}" "${DRIVER_PKG_DIR}/" 2>/dev/null || true
fi

# 依赖声明里带了已废弃的 libcupsys2（并提供 libcups2 备选），Debian trixie
# 上还可能缺 libusb-1.0-0 之外的东西。用 --force-depends 而不是
# apt-get -f install：后者会为了“修复依赖”把整个 Canon 包删掉（canon-ufr2 /
# epson-cn 都踩过这个坑），核心 filter 只链接 libcups/libcupsimage，已随镜像。
dpkg -i --force-depends "${DEB_PATH}"

# ── 验证核心产物 ──────────────────────────────────────────────────────
MISSING=""
for f in /usr/lib/cups/filter/cmdtocanonij2 /usr/lib/cups/filter/cmdtocanonij3 \
         /usr/lib/cups/filter/rastertocanonij /usr/lib/cups/backend/cnijbe2; do
    [ -e "${f}" ] || MISSING="${MISSING} ${f}"
done
if [ -n "${MISSING}" ]; then
    echo "[canon-inkjet] FATAL: missing after dpkg install:${MISSING}"
    exit 1
fi

# postinst 负责把 /usr/share/ppd/*.ppd 软链进 /usr/share/cups/model；debian
# 打包规范下它一定会跑，但 dpkg 被中断或镜像裁剪时可能漏，这里补一次兜底。
PPD_SRC="/usr/share/ppd"
PPD_DST="/usr/share/cups/model"
if [ -d "${PPD_SRC}" ]; then
    mkdir -p "${PPD_DST}"
    for p in "${PPD_SRC}"/canon*.ppd; do
        [ -e "${p}" ] || continue
        [ -e "${PPD_DST}/$(basename "${p}")" ] || ln -fs "${p}" "${PPD_DST}/$(basename "${p}")"
    done
fi

PPD_COUNT="$(ls "${PPD_SRC}"/canon*.ppd 2>/dev/null | wc -l)"
echo "[canon-inkjet] installed Canon IJ driver v${CANON_IJ_VERSION} (${ARCH}), ${PPD_COUNT} PPDs"

# Clear apt indexes only in image builds. 在运行中的容器里清空
# /var/lib/apt/lists 会让后续安装其它驱动时 apt-get install 失败。
if [ "${CUPS_DRIVER_RUNTIME:-0}" != "1" ]; then
    rm -rf /var/lib/apt/lists/*
fi
