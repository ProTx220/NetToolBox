#!/usr/bin/env bash
# Runs inside the packaging/appimage container: /src = qt/ (read-only), /out = where the AppImage goes.
set -euo pipefail
source /opt/rh/gcc-toolset-13/enable
qt=/opt/qt/current
ver=$(sed -n 's/^project(TeltoBox VERSION \([0-9.]*\).*/\1/p' /src/CMakeLists.txt)

rm -rf /work && mkdir -p /work
cmake -S /src -B /work/build -G Ninja -DCMAKE_BUILD_TYPE=Release -DCMAKE_PREFIX_PATH="$qt" \
      -DCMAKE_INSTALL_PREFIX=/usr -DCMAKE_EXE_LINKER_FLAGS="-Wl,--as-needed" -DOpenGL_GL_PREFERENCE=LEGACY
# Qt's CMake targets would link the GLVND pair libOpenGL.so.0 + libGLX.so.0, which many desktops lack
# (Ubuntu / Debian: libopengl0). Qt itself only needs libGL.so.1 / libEGL.so.1: LEGACY + --as-needed keep it so.
cmake --build /work/build --target teltobox
DESTDIR=/work/AppDir cmake --install /work/build >/dev/null

export QMAKE="$qt/bin/qmake"
export LD_LIBRARY_PATH="$qt/lib"
export EXTRA_PLATFORM_PLUGINS="libqwayland.so"      # Wayland next to X11 (xcb is always deployed)
export EXTRA_QT_MODULES="waylandclient;wayland-shell-integration;wayland-decoration-client;wayland-graphics-integration-client;tls"
export LDAI_OUTPUT="/work/TeltoBox-$ver-x86_64.AppImage"
cd /work
# libssl goes in next to the libcrypto that Kerberos pulls in: one matching OpenSSL pair. A newer host
# libssl next to this older libcrypto would break HTTPS (Qt's TLS plugin loads libssl at run time).
linuxdeploy --appdir AppDir \
    --executable AppDir/usr/bin/teltobox \
    --desktop-file AppDir/usr/share/applications/teltobox.desktop \
    --icon-file AppDir/usr/share/icons/hicolor/256x256/apps/teltobox.png \
    --library /usr/lib64/libssl.so.3 \
    --plugin qt
cp -f AppDir/usr/share/icons/hicolor/256x256/apps/teltobox.png AppDir/.DirIcon
# Nothing in the bundle may need libOpenGL.so.0 (GLVND), which is not installed everywhere.
if grep -l "libOpenGL.so.0" AppDir/usr/bin/teltobox AppDir/usr/lib/*.so* 2>/dev/null; then
    echo "error: the files above need libOpenGL.so.0" >&2; exit 1
fi
linuxdeploy --appdir AppDir --output appimage
install -m 755 "$LDAI_OUTPUT" /out/
echo "AppImage: /out/$(basename "$LDAI_OUTPUT")"
