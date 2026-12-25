#!/bin/sh
# Puts NetToolBox into the menu of the desktop.
#
#   ./install.sh                for you only (~/.local), no root needed
#   sudo ./install.sh --system  for everybody (/usr/local)
#   ./install.sh --uninstall    takes it away again (with --system: the one for everybody); your data stays
set -eu
cd "$(dirname "$0")"

prefix=${XDG_DATA_HOME:-$HOME/.local/share}
bin=$HOME/.local/bin
remove=0
for a in "$@"; do
  case $a in
    --system) prefix=/usr/local/share bin=/usr/local/bin ;;
    --uninstall) remove=1 ;;
    *) echo "unknown option $a" >&2; exit 2 ;;
  esac
done
menu=$prefix/applications
icons=$prefix/icons/hicolor

refresh() { # so that the menu shows it at once; where these are missing it does so after the next login
  if command -v update-desktop-database >/dev/null; then update-desktop-database -q "$menu" || true; fi
  if command -v gtk-update-icon-cache >/dev/null; then gtk-update-icon-cache -qtf "$icons" || true; fi
}

if [ $remove = 1 ]; then
  rm -f "${bin:?}/nettoolbox" "${menu:?}/nettoolbox.desktop"
  for f in icons/*/apps/*; do
    rm -f "${icons:?}/${f#icons/}"
  done
  refresh
  echo "NetToolBox is removed. Its data is still in ${XDG_CONFIG_HOME:-$HOME/.config}/NetToolBox."
  exit 0
fi

mkdir -p "$bin" "$menu"
# A new file and then its name: the program may be running.
cp nettoolbox "$bin/.nettoolbox.new"
chmod 755 "$bin/.nettoolbox.new"
mv -f "$bin/.nettoolbox.new" "$bin/nettoolbox"
for f in icons/*/apps/*; do
  to=$icons/${f#icons/}
  mkdir -p "$(dirname "$to")"
  cp "$f" "$to"
  chmod 644 "$to"
done
# With the full path: ~/.local/bin is not always among the folders the desktop looks in.
sed "s|^Exec=.*|Exec=\"$bin/nettoolbox\"|" nettoolbox.desktop > "$menu/nettoolbox.desktop"
chmod 644 "$menu/nettoolbox.desktop"
refresh
echo "NetToolBox is in the menu now, and here: $bin/nettoolbox"

if ! { ldconfig -p 2>/dev/null || /sbin/ldconfig -p 2>/dev/null; } | grep -q 'libwebkit2gtk-4\.[01]\.so'; then
  cat <<'T'

WebKitGTK was not found, so NetToolBox will open in the web browser. For a window of its own install:
  Debian, Ubuntu   libwebkit2gtk-4.1-0
  Fedora           webkit2gtk4.1
  Arch             webkit2gtk-4.1
  openSUSE         libwebkit2gtk-4_1-0
T
fi
