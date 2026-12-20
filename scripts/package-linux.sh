#!/usr/bin/env bash
# Build and package the pure-Rust Cloudy-RS Linux desktop application as both
# a portable .tar.gz archive (with ~/.local installer) and a Debian .deb package.
#
# Prerequisites on Debian/Ubuntu:
#   sudo apt-get install -y build-essential pkg-config libasound2-dev
#
# Usage:
#   ./scripts/package-linux.sh [output_dir]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT_DIR="${1:-$ROOT/build/packages}"
CARGO_VERSION="$(sed -nE 's/^[[:space:]]*version[[:space:]]*=[[:space:]]*"([0-9]+\.[0-9]+\.[0-9]+)"[[:space:]]*$/\1/p' "$ROOT/Cargo.toml" | head -n 1)"
VERSION="${CLOUDY_VERSION:-${CARGO_VERSION:-2.0.0}}"
ARCH_UNAME="$(uname -m)"
case "$ARCH_UNAME" in
  x86_64)  ARCH="amd64" ;;
  aarch64) ARCH="arm64" ;;
  *)       ARCH="$ARCH_UNAME" ;;
esac

cd "$ROOT"
echo "==> Building Cloudy-RS pure-Rust desktop & playback binaries ($ARCH)..."
cargo build --release --locked -p cloudy-desktop -p cloudy-playback

DESKTOP_BIN="$ROOT/target/release/cloudy-desktop"
PLAYBACK_BIN="$ROOT/target/release/cloudy-playback"
mkdir -p "$OUT_DIR"

# 1. Portable tar.gz bundle with standalone user installer (~/.local)
STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT
PKG_NAME="cloudy-rs-${VERSION}-linux-${ARCH}"
BUNDLE="$STAGE/$PKG_NAME"
mkdir -p "$BUNDLE/bin" "$BUNDLE/share/applications" "$BUNDLE/share/icons/hicolor/256x256/apps" "$BUNDLE/share/cloudy-rs/fonts"

install -m 755 "$DESKTOP_BIN" "$BUNDLE/bin/cloudy-desktop"
install -m 755 "$PLAYBACK_BIN" "$BUNDLE/bin/cloudy-playback"
install -m 644 "$ROOT/resources/linux/cloudy-rs.desktop" "$BUNDLE/share/applications/cloudy-rs.desktop"
install -m 644 "$ROOT/resources/icon.png" "$BUNDLE/share/icons/hicolor/256x256/apps/cloudy-rs.png"
if [ -f "$ROOT/resources/fonts/LXGWWenKai-Regular.ttf" ]; then
  install -m 644 "$ROOT/resources/fonts/LXGWWenKai-Regular.ttf" "$BUNDLE/share/cloudy-rs/fonts/"
fi

cat > "$BUNDLE/install.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PREFIX="${HOME}/.local"
mkdir -p "$PREFIX/bin" "$PREFIX/share/applications" "$PREFIX/share/icons/hicolor/256x256/apps" "$PREFIX/share/cloudy-rs/fonts"
install -m 755 "$SRC/bin/cloudy-desktop" "$PREFIX/bin/cloudy-desktop"
install -m 755 "$SRC/bin/cloudy-playback" "$PREFIX/bin/cloudy-playback"
install -m 644 "$SRC/share/icons/hicolor/256x256/apps/cloudy-rs.png" "$PREFIX/share/icons/hicolor/256x256/apps/cloudy-rs.png"
if [ -d "$SRC/share/cloudy-rs/fonts" ]; then
  cp -f "$SRC/share/cloudy-rs/fonts/"* "$PREFIX/share/cloudy-rs/fonts/" 2>/dev/null || true
fi
sed "s|^Exec=cloudy-desktop|Exec=${PREFIX}/bin/cloudy-desktop|" \
  "$SRC/share/applications/cloudy-rs.desktop" > "$PREFIX/share/applications/cloudy-rs.desktop"
update-desktop-database "$PREFIX/share/applications" >/dev/null 2>&1 || true
echo "Installed Cloudy-RS to ${PREFIX}/bin/cloudy-desktop"
EOF
chmod +x "$BUNDLE/install.sh"

TARBALL="$OUT_DIR/${PKG_NAME}.tar.gz"
tar -C "$STAGE" -czf "$TARBALL" "$PKG_NAME"
echo "==> Created portable archive: $TARBALL"

# 2. Debian .deb package (when dpkg-deb is installed)
if command -v dpkg-deb >/dev/null 2>&1; then
  DEB_ROOT="$STAGE/deb"
  mkdir -p "$DEB_ROOT/DEBIAN" \
    "$DEB_ROOT/usr/bin" \
    "$DEB_ROOT/usr/share/applications" \
    "$DEB_ROOT/usr/share/icons/hicolor/256x256/apps" \
    "$DEB_ROOT/usr/share/cloudy-rs/fonts"

  install -m 755 "$DESKTOP_BIN" "$DEB_ROOT/usr/bin/cloudy-desktop"
  install -m 755 "$PLAYBACK_BIN" "$DEB_ROOT/usr/bin/cloudy-playback"
  install -m 644 "$ROOT/resources/linux/cloudy-rs.desktop" "$DEB_ROOT/usr/share/applications/cloudy-rs.desktop"
  install -m 644 "$ROOT/resources/icon.png" "$DEB_ROOT/usr/share/icons/hicolor/256x256/apps/cloudy-rs.png"
  if [ -f "$ROOT/resources/fonts/LXGWWenKai-Regular.ttf" ]; then
    install -m 644 "$ROOT/resources/fonts/LXGWWenKai-Regular.ttf" "$DEB_ROOT/usr/share/cloudy-rs/fonts/"
  fi

  cat > "$DEB_ROOT/DEBIAN/control" <<EOF
Package: cloudy-rs
Version: ${VERSION}
Section: sound
Priority: optional
Architecture: ${ARCH}
Depends: libc6, libasound2 | libasound2t64
Recommends: zenity | kdialog, wl-clipboard | xclip
Maintainer: Cloudy-RS Contributors
Description: Native Rust NetEase Cloud Music & Local Audio Player
 Pure-Rust desktop music player with Wayland/X11 native rendering,
 Symphonia lossless decoding, 10-band EQ & spatial DSP effects,
 real-time FFT spectrum analysis, and Apple Music style lyrics.
EOF

  DEB_OUT="$OUT_DIR/cloudy-rs_${VERSION}_${ARCH}.deb"
  dpkg-deb --build --root-owner-group "$DEB_ROOT" "$DEB_OUT"
  echo "==> Created Debian package: $DEB_OUT"
fi
