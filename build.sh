#!/usr/bin/env bash
# Build the four portable desktop executables on Linux.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p dist
go test -buildvcs=false -timeout=90s .
host=$(go env GOHOSTARCH)
if command -v rsrc >/dev/null; then
    rsrc=(rsrc)
else
    rsrc=(go run github.com/akavel/rsrc@v0.10.2)
fi

# Keep GTK, WebKitGTK and the tray available on both architectures. Link
# against the system libc, and load optional desktop libraries at runtime.
linux_cc() {
    local arch=$1 triple=$2 override=$3
    if [[ -n "$override" ]]; then
        echo "$override"
    elif [[ "$host" == "$arch" ]]; then
        go env CC
    elif command -v zig >/dev/null; then
        echo "zig cc -target $triple-linux-gnu.2.31"
    elif command -v "$triple-linux-gnu-gcc" >/dev/null; then
        echo "$triple-linux-gnu-gcc"
    else
        echo "需要 Zig 或 $triple-linux-gnu-gcc 才能构建 Ubuntu $arch 版本" >&2
        return 1
    fi
}

cc_x64=$(linux_cc amd64 x86_64 "${CC_AMD64:-}")
cc_arm=$(linux_cc arm64 aarch64 "${CC_ARM64:-}")
# Complete all targets before updating the release directory.
stage=$(mktemp -d dist/.build-XXXXXX)
trap 'rm -rf -- "$stage"' EXIT
build_pair() {
    local arch=$1 label=$2 cc=$3
    "${rsrc[@]}" -arch "$arch" -ico icon.ico -o "icon_windows_${arch}.syso"
    echo "Windows $label"
    GOOS=windows GOARCH="$arch" CGO_ENABLED=0 go build -buildvcs=false -trimpath \
        -ldflags="-s -w -H=windowsgui" -o "$stage/LanBeam-Windows-$label.exe" .
    echo "Ubuntu $label"
    GOOS=linux GOARCH="$arch" CGO_ENABLED=1 CC="$cc" go build -buildvcs=false -trimpath \
        -ldflags="-s -w -extldflags=-Wl,--strip-all" -o "$stage/LanBeam-Ubuntu-$label" .
    chmod +x "$stage/LanBeam-Ubuntu-$label"
}
build_pair amd64 x64 "$cc_x64"
build_pair arm64 ARM64 "$cc_arm"
cp 使用说明.md "$stage/"
cp web/notices.txt "$stage/THIRD-PARTY-NOTICES.txt"
(cd "$stage" && sha256sum LanBeam-* > SHA256SUMS.txt)
mv "$stage"/* dist/
