#!/usr/bin/env bash
# Linux build (Fedora: see README for the dnf packages).
#   ./build.sh              Release -> build-linux/teltobox
#   ./build.sh --debug      Debug build
#   ./build.sh --test       build + tests (starts rutos-mock for the end-to-end ones)
#   ./build.sh --package    Release + dist/teltobox-<ver>-*.rpm and .tar.gz
#   ./build.sh --appimage   dist/TeltoBox-<ver>-x86_64.AppImage for any distribution with glibc 2.34+
#                           (built in Docker on AlmaLinux 9 with the official Qt, see packaging/appimage)
set -euo pipefail
cd "$(dirname "$0")"

config=Release
test=0
package=0
for arg in "$@"; do
    case "$arg" in
        --debug) config=Debug ;;
        --test) test=1 ;;
        --package) package=1; config=Release ;;
        --appimage)
            command -v docker >/dev/null || { echo "--appimage needs Docker" >&2; exit 1; }
            docker info >/dev/null 2>&1 || { echo "--appimage: the Docker daemon is not running" >&2; exit 1; }
            docker build --progress=quiet -t teltobox-appimage packaging/appimage
            mkdir -p dist
            exec docker run --rm -v "$(pwd)":/src:ro -v "$(pwd)/dist":/out teltobox-appimage \
                 bash /src/packaging/appimage/build-inside.sh ;;
        -h|--help) sed -n '2,9p' "$0"; exit 0 ;;
        *) echo "unknown option: $arg" >&2; exit 2 ;;
    esac
done

dir=build-linux
[ "$config" = Debug ] && dir=build-linux-debug
cmake -S . -B "$dir" -G Ninja -DCMAKE_BUILD_TYPE="$config"
cmake --build "$dir"
echo "Built: $dir/teltobox"

if [ "$test" = 1 ]; then
    "./$dir/rutos-mock" --port 8080 >/tmp/rutos-mock.log 2>&1 &
    mock=$!
    trap 'kill $mock 2>/dev/null || true' EXIT
    sleep 2
    (cd "$dir" && QT_QPA_PLATFORM=offscreen ctest --output-on-failure)
fi

if [ "$package" = 1 ]; then
    command -v rpmbuild >/dev/null || echo "rpmbuild not found (dnf install rpm-build): only the .tar.gz is made" >&2
    gens="TGZ"
    command -v rpmbuild >/dev/null && gens="RPM;TGZ"
    mkdir -p dist
    (cd "$dir" && cpack -G "$gens" -B "$(pwd)/../dist" >/dev/null)
    rm -rf dist/_CPack_Packages
    ls -1 dist/teltobox-* 2>/dev/null | sed 's/^/Package: /'
fi
