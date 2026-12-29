#!/usr/bin/env bash
# Lenovo M7650DNF 打印 + 网络扫描。构建与上游版本见 scripts/release/package-m7650dnf.sh。
set -euo pipefail

arch="$(dpkg --print-architecture)"
case "$arch" in
    amd64) sha256=b7779b6c7aec0b046734a06271a5ac4afd7763ad8136de5011c81601aff5074c ;;
    arm64) sha256=48cf9730cef943bdb44da522190c803fad880b8ebec5ad6479f0df07670dc3d9 ;;
    *) echo "[m7650dnf] 不支持架构 $arch" >&2; exit 3 ;;
esac

# shellcheck source=scripts/driver/github-download.sh
source "$(dirname "$0")/github-download.sh"
version=6.2.8.20261221-1
deb="printer-driver-m7650dnf_${version}_${arch}.deb"
url="https://github.com/hanxi/cups-web/releases/download/cups-driver/$deb"
work="$(mktemp -d "${TMPDIR:-/tmp}/m7650dnf.XXXXXX")"
trap 'rm -r -- "$work"' EXIT
github_download "$url" "$work/$deb" "$sha256"

# 镜像已含全部依赖，避免通过 apt 引入发行版 CUPS 组件。
dpkg -i "$work/$deb"
if [[ -n "${DRIVER_PKG_DIR:-}" ]]; then
    cp "$work/$deb" "$DRIVER_PKG_DIR/"
fi
