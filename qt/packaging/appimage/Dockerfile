# Build environment for the universal AppImage (used by ../../build.sh --appimage).
# AlmaLinux 9 = glibc 2.34: the AppImage runs on distributions from about 2022 on
# (Ubuntu 22.04+, Debian 12+, Fedora 35+, RHEL / Alma / Rocky 9+, current openSUSE, Arch, Mint 21+).
# Qt is the official 6.10 build from download.qt.io (via aqtinstall), compiler is gcc-toolset-13.
FROM almalinux:9

RUN dnf -y install epel-release dnf-plugins-core \
 && dnf config-manager --set-enabled crb \
 && dnf -y install gcc-toolset-13 cmake ninja-build python3.11 python3.11-pip file findutils which patchelf \
        libsecret-devel mesa-libGL-devel mesa-libEGL-devel libxkbcommon-devel libxkbcommon-x11 fontconfig \
        freetype dbus-libs libxcb xcb-util-wm xcb-util-image xcb-util-keysyms xcb-util-renderutil \
        xcb-util-cursor libX11 libwayland-client libwayland-cursor libwayland-egl openssl-libs glib2 \
 && dnf clean all

ARG QT_VERSION=6.10.3
RUN python3.11 -m pip install --no-cache-dir aqtinstall \
 && python3.11 -m aqt install-qt linux desktop ${QT_VERSION} linux_gcc_64 -O /opt/qt \
 && ln -s /opt/qt/${QT_VERSION}/gcc_64 /opt/qt/current

# linuxdeploy + its Qt plugin (they also make the .AppImage). Run without FUSE inside the container.
RUN mkdir -p /opt/tools \
 && curl -fsSL -o /opt/tools/linuxdeploy https://github.com/linuxdeploy/linuxdeploy/releases/download/continuous/linuxdeploy-x86_64.AppImage \
 && curl -fsSL -o /opt/tools/linuxdeploy-plugin-qt https://github.com/linuxdeploy/linuxdeploy-plugin-qt/releases/download/continuous/linuxdeploy-plugin-qt-x86_64.AppImage \
 && chmod +x /opt/tools/*
ENV APPIMAGE_EXTRACT_AND_RUN=1 PATH=/opt/tools:$PATH
