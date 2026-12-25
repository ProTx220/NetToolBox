#!/usr/bin/env bash
# Builds NetToolBox on Linux.
#
#   ./build.sh              web UI + for Linux (amd64, arm64) in dist/: static binaries for servers,
#                           and the desktop app with its own window as .deb, .rpm and .tar.gz
#   ./build.sh --windows    + Windows exe (cross-compiled)
#   ./build.sh --docker     + Docker image nettoolbox:<ver>
set -euo pipefail
cd "$(dirname "$0")"
version=$(tr -d '[:space:]' < VERSION)
mkdir -p dist

windows=0 docker=0
for a in "$@"; do
  case $a in
    --windows) windows=1 ;;
    --docker) docker=1 ;;
    *) echo "unknown option $a" >&2; exit 2 ;;
  esac
done

echo "==> web UI"
(cd ui && { [ -d node_modules ] || npm ci; } && npm run build)
touch internal/webui/dist/.gitkeep

ld="-s -w -X main.version=$version"
for arch in amd64 arm64; do
  echo "==> Linux $arch"
  CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "$ld" -o "dist/nettoolbox-$version-linux-$arch" ./cmd/nettoolbox
  echo "==> Linux $arch, desktop"
  CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -tags desktop -trimpath -ldflags "$ld" -o "dist/.desktop-$arch" ./cmd/nettoolbox
  go run ./packaging/linux -version "$version" -arch $arch -bin "dist/.desktop-$arch" -out dist
done
rm -f dist/.desktop-amd64 dist/.desktop-arm64

if [ $windows = 1 ]; then
  echo "==> Windows exe"
  go run github.com/tc-hib/go-winres@v0.3.3 make --in cmd/nettoolbox/winres/winres.json --out cmd/nettoolbox/rsrc --arch amd64
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$ld -H windowsgui" -o "dist/nettoolbox-$version-win64.exe" ./cmd/nettoolbox
fi

if [ $docker = 1 ]; then
  echo "==> Docker image"
  docker build --build-arg VERSION="$version" -t "nettoolbox:$version" -t nettoolbox:latest .
fi

# next to the exe and the plain binaries, which have no folder for them (`nettoolbox licenses` prints them, too)
{ cat LICENSE; echo; cat THIRD_PARTY_LICENSES.txt; } > "dist/nettoolbox-$version-licenses.txt"

ls -lh dist/ | grep "nettoolbox[-_]$version" || true
