#!/usr/bin/env bash
# 京瓷 ECOSYS M1025d / FS-1025MFP GDI 一体机驱动（issue #58）：打印 + 扫描。
#
# ════════════════════════════════════════════════════════════════════
# 合规原则（2026-01 重写）：本仓库不再托管任何京瓷二进制
# ════════════════════════════════════════════════════════════════════
# 京瓷的 Linux 驱动包（deb 里的 rastertokpsl / PPD / libsane-kyocera）受
# "All Rights Reserved + 未经书面许可不得复制、修改、再分发" 条款约束，
# 放在本仓库 release 里属于违规再分发。现在改为**安装时从京瓷官方渠道下载**：
#
#   打印  kyocera-ecosys-1025 deb（京瓷中国站官方 OSS 直链，512 KB）
#        → rastertokpsl（KPSL 过滤器）+ 11 份 PPD（含 M1025d 专用那份）
#   扫描  SANE_Driver_zip（京瓷欧洲站官方下载中心，32 MB ZIP）
#         → 里面是 kyocera-sane_2.2.1511_amd64.deb，原样 dpkg -i
#
# 下载时既校验外层容器 sha256，也校验内层文件的 md5 —— 官方包一更新，
# 校验立刻失败并提示去官网复核，不会静默装到一个陌生的二进制。
#
# ⚠️ 用户下次点安装即表示接受京瓷随包提供的许可条款（官方下载页有
#    "Terms to accept before downloading"，请一并遵守）。本脚本只做搬运
#    与解包，**不修改任何厂商文件的内容**。
#
# 唯一随本仓库发布的是 arm64 运行时（qemu-user-static + 最小 amd64 sysroot），
# 全部为自由软件（GPL-2.0 / LGPL-2.1+ / MIT / Apache-2.0），并附 LICENSES 与
# 源码获取途径（见包内 SOURCES.txt），这部分再分发是合规的。
#
# ════════════════════════════════════════════════════════════════════
# 为什么这台机器只能用京瓷自家的 filter
# ════════════════════════════════════════════════════════════════════
#   M1025d 属于 GDI / host-based 家族（FS-1020MFP / FS-1025MFP / FS-1040 /
#   FS-1060DN / FS-1120MFP / FS-1125MFP / P1025 / P1025d / M1520h / M1025），
#   机器没有 PCL、也没有 PostScript。pxlmono / pcl6 / Gutenprint / foomatic /
#   IPP Everywhere / AirPrint 全部不出图，只有京瓷的 rastertokpsl 能生成 KPSL
#   数据流（输出以魔数 "LSPK" 开头）。
#
# ════════════════════════════════════════════════════════════════════
# 架构矩阵：amd64 打印+扫描；arm64 只打印（qemu-user）；其余 exit 3
# ════════════════════════════════════════════════════════════════════
# 退出码约定（全部 install-*.sh 共同遵守）：0 = 成功；3 = 当前架构不支持；
# 其他非零 = 真正的失败。必须用 3 而不是 0 —— driver-install 对 0 会照常写
# manifest.txt，Web UI 于是显示"已安装"。
#
#   amd64  → filter + PPD 直装（文件级快照可恢复）；SANE deb 原样 dpkg -i
#            （扫描产物多在白名单外，故同时交包级归档）。
#   arm64  → 下 release 里的 arm64 运行时（qemu-user-static + amd64 sysroot），
#            rastertokpsl 变成一层 exec wrapper（已在 Ubuntu 20.04 aarch64 /
#            CUPS 2.3.1 实测：作业输出 LSPK 头）。
#            扫描**不装**：libsane-kyocera 是 x86-64 共享库，由 aarch64 的
#            libsane 进程 dlopen 加载，跨架构塞不进去；qemu-user 只能模拟
#            独立可执行文件，模拟不了"往本进程里加载异架构 .so"。
#   armhf  → exit 3。filter 是 64 位 x86-64 ELF，32 位 ARM 用户态无法执行
#            64 位 qemu-user，没有可行路径。
#
# ⚠️ runtime 必须放在 /usr/lib/cups/ 下而不是 /usr/local/lib/：
#   driver-install 的文件级快照按路径前缀白名单（ALLOWED_PREFIXES）采集产物，
#   白名单含 /usr/lib/cups 但不含 /usr/local/lib。放错位置 → 20MB runtime 不进
#   manifest → 容器重建后 sysroot 消失，filter 变成找不到 loader 的破 wrapper。
#   同时 CUPS 的 filter 以 lp 用户运行，该目录必须 chmod a+rX。
#
# ════════════════════════════════════════════════════════════════════
# 已知厂商缺陷（不做二进制修补）
# ════════════════════════════════════════════════════════════════════
#   1. SANE 后端对 M1025d 这类 GDI 机型，在部分发行版（Debian 13 +
#      sane-backends 1.2.1）上 `scanimage -L` 会段错误（rc=139）。
#      网上流传的"修好的后端"经比对是厂商原件改了 2 个字节（build-id 相同），
#      属于篡改，违反京瓷条款，本驱动**不采用、也不再分发**。
#   2. `cupstestppd` 会报 8 条 `*UIConstraints` 引用了 PPD 里不存在的
#      *InputSlot（CUPS 运行时忽略无效约束，不影响打印）。PPD 许可要求
#      "内容不得改动"，所以原样安装，不做任何修补。
#
# 两套东西落在白名单内外的差异：
#   打印产物（/usr/share/cups/model、/usr/lib/cups/filter、runtime）都在白名单内，
#   文件级快照能完整恢复；扫描产物（/etc/sane.d、/usr/local/kyocera、/usr/lib/sane）
#   几乎全在白名单外，所以必须把**官方原始 deb** 交给 driver-install 做包级归档
#   （见脚本末尾的 DRIVER_PKG_DIR 段落）。

set -eo pipefail

ARCH="$(dpkg --print-architecture)"
case "${ARCH}" in
    amd64|arm64) ;;
    *)
        echo "[kyocera-m1025d] SKIP: 厂商只提供 x86-64 二进制（rastertokpsl / libsane-kyocera 均为 x86-64），当前架构 ${ARCH}"
        echo "[kyocera-m1025d]       arm64 走 qemu-user 模拟打印可用；armhf 等 32 位架构无可行路径"
        echo "[kyocera-m1025d]       替代方案：在 amd64/arm64 机器上建队列，本机用 IPP 客户端共享"
        exit 3
        ;;
esac

# ════════════════════════════════════════════════════════════════════
# 配置（官方来源 + 哈希；升级时同步更新这一组）
# ════════════════════════════════════════════════════════════════════
# 京瓷中国站「国产系统打印驱动」下载页的直链（阿里云 OSS）。
# 页面：https://www.kyoceradocumentsolutions.com.cn/support/mfp/download/qilin_tongxin
KYO_DEB_NAME="kyocera-ecosys-1025_1.0.0_amd64.deb"
KYO_DEB_URL="https://kyoceracms-prod.oss-cn-shanghai.aliyuncs.com/common/kyocera-ecosys-1025_1.0.0_amd64_1776575825066.deb"
KYO_DEB_SHA256="71b5b1992263df8312187bf2c22ef48247f8d3cb782241bcac97ee17e12dc1ca"

# 京瓷欧洲站 FS-1025MFP 下载中心的 SANE 驱动 ZIP。
# 页面：https://www.kyoceradocumentsolutions.eu/en/support/downloads.name-L2V1L2VuL21mcC9GUzEwMjVNRlA=.html
SANE_ZIP_URL="https://www.kyoceradocumentsolutions.eu/content/dam/download-center-cf/eu/drivers/all/SANE_Driver_zip.download.zip"
SANE_ZIP_SHA256="3076b7ae5e48564568ab7c660da3c77d6059b3fe96056f4df2a38544b579f8ab"
SANE_DEB_NAME="kyocera-sane_2.2.1511_amd64.deb"
SANE_DEB_MD5="6bf1b5f36e933356023d3d8945f305c2"

# arm64 运行时（qemu + sysroot，纯自由软件，由本仓库 release 托管）。
DRIVER_ZIP="kyocera-m1025d-arm64-runtime.tar.gz"
RUNTIME_SHA256="f278f66dfd9c8d49ddbe6e0a0890c962633a0e57795189cd62a69a0853398a91"
MIRROR_URL="https://github.com/look0613415/cups-web/releases/download/cups-driver/${DRIVER_ZIP}"

# ── 下载库：镜像优先 + 上游兜底 + 强制 SHA256 ──────────────────────────
_GH_LIB="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/github-download.sh"
if [ ! -f "${_GH_LIB}" ]; then
    echo "[kyocera-m1025d] FATAL: 缺少 ${_GH_LIB}"
    exit 1
fi
# shellcheck source=scripts/driver/github-download.sh
. "${_GH_LIB}"

PPD_NAME="Kyocera ECOSYS M1025dGDI.ppd"
# 官方 deb 内 PPD 目录（小写 kyocera）。装全部 11 份：同系列机型共用同一 filter。
PPD_SRC_DIR="/usr/share/cups/model/kyocera"
PPD_INSTALL_DIR="/usr/share/cups/model/kyocera"
# PPD 的 *cupsFilter 写死绝对路径 /usr/lib/cups/filter/rastertokpsl，不能改。
FILTER_INSTALL_PATH="/usr/lib/cups/filter/rastertokpsl"
# arm64 runtime。落在 ALLOWED_PREFIXES 内。
RUNTIME_DIR="/usr/lib/cups/kyocera-m1025d"
# 厂商 postinst 会往这些目录 ln/cp 一批库（预检与回滚共用）。usrmerge 下
# /lib/x86_64-linux-gnu 与 /usr/lib/x86_64-linux-gnu 是同一个目录（-ef 判等），
# 只算一份；非 usrmerge 镜像上才是两份真实目录。
MULTIARCH_DIRS=(/usr/lib/x86_64-linux-gnu)
if [ -d /lib/x86_64-linux-gnu ] && ! [ /lib/x86_64-linux-gnu -ef /usr/lib/x86_64-linux-gnu ]; then
    MULTIARCH_DIRS+=(/lib/x86_64-linux-gnu)
fi
# 厂商 postinst 会 sed 改这个文件（属 libsane-common 包，不归我们）。
# 安装前留底，卸载时还原 —— 否则 purge 之后 dll.conf 里会残留 kyocera 后端行。
DLL_CONF="/etc/sane.d/dll.conf"
DLL_CONF_BAK="${RUNTIME_DIR}/dll.conf.bak"

BUILD_DIR="$(mktemp -d /tmp/kyocera-m1025d.XXXXXX)"

# ════════════════════════════════════════════════════════════════════
# 失败回滚
# ════════════════════════════════════════════════════════════════════
INSTALL_OK=0

_postinst_targets() {
    # 提取 postinst 会写进 multiarch 目录的文件名（ln -s / ln -sf / cp -f 的目标）。
    # 取 $4 而不是 $NF：这些行尾巴普遍带 `2>/dev/null`，$NF 会取到重定向。
    # cp -f 的目标可能是**目录**（`cp -f /usr/lib/libkmscnapi.so /lib/x86_64-linux-gnu/`），
    # 这时落地的文件名取源文件的 basename。
    awk '
        function base(p,   n, a) { n = split(p, a, "/"); return a[n] }
        $1 == "ln" && ($2 == "-s" || $2 == "-sf") { print base($4); next }
        $1 == "cp" && $2 == "-f" {
            print ($4 ~ /\/$/) ? base($3) : base($4); next
        }
    ' "$1" | sort -u
}

_rollback() {
    [ "${INSTALL_OK}" = "1" ] && return 0
    echo "[kyocera-m1025d] 安装未完成，回滚本次改动..."

    if dpkg-query -W -f '${Status}' kyocera-sane 2>/dev/null | grep -q ' installed'; then
        DEBIAN_FRONTEND=noninteractive dpkg --purge --force-depends kyocera-sane >/dev/null 2>&1 || true
    fi

    if [ -f "${BUILD_DIR}/scan/DEBIAN/postinst" ]; then
        while IFS= read -r name; do
            [ -n "${name}" ] || continue
            for dir in "${MULTIARCH_DIRS[@]}"; do
                rm -f "${dir}/${name}" 2>/dev/null || true
            done
        done < <(_postinst_targets "${BUILD_DIR}/scan/DEBIAN/postinst")
    fi

    rm -f "${FILTER_INSTALL_PATH}" 2>/dev/null || true
    rm -rf "${PPD_INSTALL_DIR}" 2>/dev/null || true
    rm -rf "${RUNTIME_DIR}" 2>/dev/null || true
    ldconfig 2>/dev/null || true
    return 0
}

# 本脚本唯一的 EXIT trap。⚠️ 顺序不能反：_rollback 要读 postinst 才知道该清哪些
# postinst 产物（postinst 建的 multiarch 库不归 dpkg 管，purge 不会动它们）。
trap '_rollback; rm -rf "${BUILD_DIR}"' EXIT

_verify_md5() {
    local file="$1" want="$2" got
    got="$(md5sum "${file}" 2>/dev/null | awk '{print $1}')"
    if [ "${got}" != "${want}" ]; then
        echo "[kyocera-m1025d] FATAL: md5 不匹配：${file}"
        echo "[kyocera-m1025d]   期望 ${want}"
        echo "[kyocera-m1025d]   实际 ${got:-<无法读取>}"
        exit 1
    fi
}

# ════════════════════════════════════════════════════════════════════
# 下载打印驱动（京瓷官方 OSS 直链）并解出 filter + PPD
# ════════════════════════════════════════════════════════════════════
echo "[kyocera-m1025d] downloading 京瓷官方打印驱动: ${KYO_DEB_URL}"
github_download "${KYO_DEB_URL}" "${BUILD_DIR}/${KYO_DEB_NAME}" "${KYO_DEB_SHA256}"

mkdir -p "${BUILD_DIR}/print"
dpkg-deb -x "${BUILD_DIR}/${KYO_DEB_NAME}" "${BUILD_DIR}/print"
[ -x "${BUILD_DIR}/print${FILTER_INSTALL_PATH}" ] || {
    echo "[kyocera-m1025d] FATAL: 官方包里找不到 ${FILTER_INSTALL_PATH}，包结构已变，请复核下载源"
    exit 1
}
ls "${BUILD_DIR}/print${PPD_SRC_DIR}/"*.ppd >/dev/null 2>&1 || {
    echo "[kyocera-m1025d] FATAL: 官方包里找不到 PPD，包结构已变，请复核下载源"
    exit 1
}

# PPD：全部 11 份一起装（M1025d 主用，同系列机型共用同一 filter）。
mkdir -p "${PPD_INSTALL_DIR}"
cp -f "${BUILD_DIR}/print${PPD_SRC_DIR}/"*.ppd "${PPD_INSTALL_DIR}/"
chmod 0644 "${PPD_INSTALL_DIR}/"*.ppd
echo "[kyocera-m1025d] PPD installed: ${PPD_INSTALL_DIR}/*.ppd ($(ls -1 "${PPD_INSTALL_DIR}"/*.ppd | wc -l) 份)"

if [ "${ARCH}" = "amd64" ]; then
    # ════════════════════════════════════════════════════════════════
    # amd64：打印 filter 直装 + 扫描（官方 SANE deb 原样安装）
    # ════════════════════════════════════════════════════════════════
    # CUPS 要求 filter 属主为 root 且 group/other 不可写。
    install -m 0755 -o root -g root "${BUILD_DIR}/print${FILTER_INSTALL_PATH}" "${FILTER_INSTALL_PATH}"
    echo "[kyocera-m1025d] filter installed: ${FILTER_INSTALL_PATH}"

    # ── 扫描：下载官方 SANE ZIP，取出 deb，原样安装 ────────────────────
    echo "[kyocera-m1025d] downloading 京瓷官方 SANE 驱动 (32MB): ${SANE_ZIP_URL}"
    github_download "${SANE_ZIP_URL}" "${BUILD_DIR}/sane.zip" "${SANE_ZIP_SHA256}"
    mkdir -p "${BUILD_DIR}/sanezip"
    unzip -o -q "${BUILD_DIR}/sane.zip" "${SANE_DEB_NAME}" -d "${BUILD_DIR}/sanezip"
    _verify_md5 "${BUILD_DIR}/sanezip/${SANE_DEB_NAME}" "${SANE_DEB_MD5}"

    # 解包只为读 postinst（预检/回滚用），**不修改任何内容**。
    mkdir -p "${BUILD_DIR}/scan"
    dpkg-deb -R "${BUILD_DIR}/sanezip/${SANE_DEB_NAME}" "${BUILD_DIR}/scan"

    # ── 预检：postinst 会无条件往 multiarch 目录 ln/cp 一批库 ────────────
    # 这些目标不归 dpkg 管（postinst 现建的），且用的是 ln -sf / cp -f，
    # **会直接覆盖系统同名库**（libssl.so.1.1 / libtiff.so.5 之类）。
    # 正常镜像里这些名字全部 absent；一旦存在，宁可拒绝安装也不要静默覆盖。
    conflicts=()
    while IFS= read -r name; do
        [ -n "${name}" ] || continue
        for dir in "${MULTIARCH_DIRS[@]}"; do
            path="${dir}/${name}"
            if [ -e "${path}" ] || [ -L "${path}" ]; then
                conflicts+=("${path}")
            fi
        done
    done < <(_postinst_targets "${BUILD_DIR}/scan/DEBIAN/postinst")

    if [ ${#conflicts[@]} -gt 0 ]; then
        echo "[kyocera-m1025d] FATAL: 以下文件已存在，厂商 postinst 会覆盖它们（可能污染系统库）："
        printf '%s\n' "${conflicts[@]}" | sort -u | sed 's/^/  /'
        echo "[kyocera-m1025d]   请先确认这些文件属于什么包（dpkg -S），再决定是否继续。"
        exit 1
    fi

    # ── dll.conf 留底：厂商 postinst 会 sed 往里加后端行 ─────────────────
    # dll.conf 属镜像自带包 libsane-common。留在快照里会被当成我们的产物，
    # 卸载时连镜像原有内容一起删。备份放在 runtime 目录（白名单内），
    # 由 remove 脚本还原。
    mkdir -p "${RUNTIME_DIR}"
    if [ -f "${DLL_CONF}" ]; then
        cp -a "${DLL_CONF}" "${DLL_CONF_BAK}"
        echo "[kyocera-m1025d] 已备份 ${DLL_CONF} -> ${DLL_CONF_BAK}"
    fi

    # ⚠️ 故意不用 `apt-get -f install` 兜底（会污染 CUPS）：这个 deb 声明
    # `Depends: libsane (>= 1.0.21)`，而 trixie 上只有 libsane1 且不 Provides
    # libsane。运行期真正需要的 libsane.so.1 / sane-utils 镜像里都有，
    # --force-depends 跳过即可。
    echo "[kyocera-m1025d] installing ${SANE_DEB_NAME}（原样，dpkg -i --force-depends）"
    if ! dpkg -i --force-depends "${BUILD_DIR}/sanezip/${SANE_DEB_NAME}"; then
        echo "[kyocera-m1025d] ERROR: dpkg -i --force-depends failed"
        exit 1
    fi

    # ── 把**官方原始** deb 交给 driver-install 归档（包级持久化） ────────
    # 扫描产物大量落在白名单外（/etc/sane.d、/usr/local/kyocera、/usr/lib/sane），
    # 文件级快照一个都抓不到，只有包级归档能在容器重建后完整恢复。
    if [ -n "${DRIVER_PKG_DIR:-}" ]; then
        if cp -a "${BUILD_DIR}/sanezip/${SANE_DEB_NAME}" "${DRIVER_PKG_DIR}/" 2>/dev/null; then
            echo "[kyocera-m1025d] 已交接 ${SANE_DEB_NAME} 到包级快照"
        else
            echo "[kyocera-m1025d] WARNING: 交接 ${SANE_DEB_NAME} 到 ${DRIVER_PKG_DIR} 失败，"
            echo "[kyocera-m1025d] WARNING: 容器重建后扫描部分可能恢复不全（/etc/sane.d、/usr/local/kyocera 不在文件级白名单内）。"
        fi
    fi
else
    # ════════════════════════════════════════════════════════════════
    # arm64：只装打印（qemu-user + 最小 amd64 sysroot）
    # ════════════════════════════════════════════════════════════════
    echo "[kyocera-m1025d] downloading arm64 runtime（qemu + sysroot）: ${MIRROR_URL}"
    github_download "${MIRROR_URL}" "${BUILD_DIR}/${DRIVER_ZIP}" "${RUNTIME_SHA256}"

    rm -rf "${RUNTIME_DIR}"
    mkdir -p "${RUNTIME_DIR}"
    tar xzf "${BUILD_DIR}/${DRIVER_ZIP}" -C "${BUILD_DIR}"
    [ -x "${BUILD_DIR}/kyocera-arm64-runtime/qemu-x86_64-static" ] || {
        echo "[kyocera-m1025d] FATAL: runtime 包里缺少 qemu-x86_64-static"
        exit 1
    }
    [ -d "${BUILD_DIR}/kyocera-arm64-runtime/amd64-root" ] || {
        echo "[kyocera-m1025d] FATAL: runtime 包里缺少 amd64-root/，无法在 arm64 上模拟执行"
        exit 1
    }
    cp -a "${BUILD_DIR}/kyocera-arm64-runtime/." "${RUNTIME_DIR}/"
    # 原始 filter 留原样，由 wrapper 调 qemu 执行。
    install -m 0755 -o root -g root "${BUILD_DIR}/print${FILTER_INSTALL_PATH}" "${RUNTIME_DIR}/rastertokpsl-bin"

    # sysroot 的 loader 必须是可执行的实体文件：qemu 的 -L 会去 <sysroot>/lib64/
    # 找动态链接器，缺可执行位就直接 "No such file or directory"。
    chmod 0755 "${RUNTIME_DIR}/amd64-root/lib64/ld-linux-x86-64.so.2" 2>/dev/null || true
    # CUPS filter 以 lp 用户运行：整个 runtime 必须全局可读可执行。
    chmod -R a+rX "${RUNTIME_DIR}"

    cat > "${FILTER_INSTALL_PATH}" <<EOF
#!/bin/sh
# 由 cups-web 的 kyocera-m1025d 驱动生成：在 arm64 上用 qemu-user 执行京瓷的
# x86-64 rastertokpsl。runtime 必须放在 /usr/lib/cups 下（驱动快照白名单内）
# 且保持 a+rX（CUPS filter 以 lp 用户运行）。
exec ${RUNTIME_DIR}/qemu-x86_64-static -L ${RUNTIME_DIR}/amd64-root ${RUNTIME_DIR}/rastertokpsl-bin "\$@"
EOF
    chmod 0755 "${FILTER_INSTALL_PATH}"
    echo "[kyocera-m1025d] qemu runtime installed: ${RUNTIME_DIR} ($(du -sh "${RUNTIME_DIR}" | awk '{print $1}'))"
    echo "[kyocera-m1025d] wrapper installed: ${FILTER_INSTALL_PATH}"

    # 安装后自检：以 lp 用户跑一次，应当输出 usage（说明 qemu + sysroot + libcups
    # 全部加载成功）。跑不起来说明架构/权限有问题，宁可现在就失败。
    _probe="$(su -s /bin/sh lp -c "${FILTER_INSTALL_PATH}" 2>&1 || true)"
    if printf '%s' "${_probe}" | grep -qi 'rastertop'; then
        echo "[kyocera-m1025d] self-test ok: ${_probe%%$'\n'*}"
    else
        echo "[kyocera-m1025d] FATAL: qemu 自检失败，filter 无法启动："
        printf '%s\n' "${_probe}" | sed 's/^/[kyocera-m1025d]   /'
        exit 1
    fi
fi

ldconfig 2>/dev/null || true

INSTALL_OK=1
echo "[kyocera-m1025d] installed Kyocera ECOSYS M1025d driver:"
echo "[kyocera-m1025d]   打印 PPD   ${PPD_INSTALL_DIR}/${PPD_NAME}"
echo "[kyocera-m1025d]   打印 filter ${FILTER_INSTALL_PATH}"
if [ "${ARCH}" = "amd64" ]; then
    echo "[kyocera-m1025d]   扫描后端   官方 kyocera-sane 2.2.1511（原样安装，未修改）"
    echo "[kyocera-m1025d]   提示：部分发行版上 scanimage -L 会因厂商后端缺陷段错误（rc=139），"
    echo "[kyocera-m1025d]         本驱动不做二进制修补；打印不受影响。"
else
    echo "[kyocera-m1025d]   扫描未安装：SANE 后端是 x86-64 共享库，无法加载进 aarch64 进程。"
    echo "[kyocera-m1025d]   提示：cupstestppd 会报 8 条无效 UIConstraints，厂商 PPD 缺陷，不影响打印。"
fi
