#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p dist
go test -buildvcs=false -timeout=60s .
if command -v rsrc >/dev/null; then
    rsrc -arch amd64 -ico icon.ico -o icon_windows_amd64.syso
else
    go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -ico icon.ico -o icon_windows_amd64.syso
fi
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags="-s -w -H=windowsgui" -o dist/LanBeam-Windows-x64.exe .
GOOS=linux GOARCH=amd64 CGO_ENABLED=1 go build -buildvcs=false -trimpath -ldflags="-s -w" -o dist/LanBeam-Ubuntu-x64 .
chmod +x dist/LanBeam-Ubuntu-x64
cp 使用说明.md dist/使用说明.md
cp web/notices.txt dist/THIRD-PARTY-NOTICES.txt
cd dist
tar -czf LanBeam-Ubuntu-x64.tar.gz LanBeam-Ubuntu-x64 使用说明.md THIRD-PARTY-NOTICES.txt
zip -q -j -9 LanBeam-Windows-x64.zip LanBeam-Windows-x64.exe 使用说明.md THIRD-PARTY-NOTICES.txt
sha256sum LanBeam-Windows-x64.exe LanBeam-Ubuntu-x64 LanBeam-Ubuntu-x64.tar.gz LanBeam-Windows-x64.zip > SHA256SUMS.txt
