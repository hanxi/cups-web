#!/usr/bin/env bash
# 在 Debian trixie 中执行：package-m7650dnf.sh OUTPUT_DIR
# 依赖 cmake make g++ libcups2-dev。arm64 可原生编译，或在 amd64 上设
# CXX=aarch64-linux-gnu-g++ CUPS_LIB=/path/to/arm64/libcups.so.2 交叉编译。
# 两个 deb 和固定版本的上游源码一起上传到 cups-driver。
set -euo pipefail
commit=22f9461b38897aabc41ac029939e37c6670b189c
sha256=c038fa142c86155643d1c55452bb149e601438cdf3ef9b842a8a533b7f19c4e9
repo=https://github.com/lalasou/Lenovo-M7650DNF-driver
version=6.2.8.20261221-1
export SOURCE_DATE_EPOCH=1797833444
case "$("${CXX:-g++}" -dumpmachine)" in
    x86_64-linux-gnu) arch=amd64 ;;
    aarch64-linux-gnu) arch=arm64 ;;
    *) echo "Unsupported compiler target" >&2; exit 3 ;;
esac

# shellcheck source=scripts/driver/github-download.sh
source "$(dirname "$0")/../driver/github-download.sh"
mkdir -p "${1:?specify output directory}"
out="$(cd "$1" && pwd)"
archive="$out/m7650dnf-${commit:0:7}.tar.gz"
if [[ ! -f "$archive" ]]; then
    github_download "$repo/archive/$commit.tar.gz" "$archive" "$sha256"
fi
echo "$sha256  $archive" | sha256sum -c -
work="$(mktemp -d "${TMPDIR:-/tmp}/m7650dnf.XXXXXX")"
trap 'rm -r -- "$work"' EXIT
tar -xzf "$archive" --strip-components=1 -C "$work"
src="$work/print/02-源码/brlaser"
# 使用上游的本地化 PPD，只构建 filter，不安装通用 brlaser 文件。
cmake -S "$src" -B "$work/build" -DCMAKE_BUILD_TYPE=Release \
    -DCUPS_LIBS="${CUPS_LIB:--lcups}" -DCMAKE_EXE_LINKER_FLAGS="-Wl,--allow-shlib-undefined"
cmake --build "$work/build" --target rastertobrlaser -j2

pkg=printer-driver-m7650dnf
root="$work/pkg"
ppd="$work/print/01-安装即用/lenovo-m7650dnf.ppd"
grep -Eq '^\*cupsFilter: ".+ rastertobrlaser-m7650"$' "$ppd"
# PPD 的 PCFileName 字段按 8.3 格式填写，文件路径不变。
sed -i 's/^\*PCFileName:.*/*PCFileName: "M7650DNF.PPD"/' "$ppd"
install -Dm755 "$work/build/rastertobrlaser" "$root/usr/lib/cups/filter/rastertobrlaser-m7650"
install -Dm644 "$ppd" "$root/usr/share/cups/model/Lenovo/lenovo-m7650dnf.ppd"
install -Dm755 "$work/scan/brscan" "$root/usr/lib/cups/m7650dnf/brscan"
install -Dm644 "$src/COPYING" "$root/usr/share/doc/$pkg/COPYING"
install -Dm644 "$work/scan/LICENSE-MIT" "$root/usr/share/doc/$pkg/LICENSE-MIT"
mkdir "$root/DEBIAN"
cat > "$root/DEBIAN/control" <<CONTROL
Package: $pkg
Version: $version
Architecture: $arch
Maintainer: CUPS Web <hanxi@users.noreply.github.com>
Depends: libcups2t64 | libcups2, libc6 (>= 2.34), libstdc++6 (>= 13.2), libgcc-s1, python3
Homepage: $repo
Description: Lenovo M7650DNF CUPS filter, PPD and network scanner for CUPS Web
 Built from $repo/tree/$commit
CONTROL
dpkg-deb --root-owner-group --build "$root" "$out"
sha256sum "$out/${pkg}_${version}_${arch}.deb"
