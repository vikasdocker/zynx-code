#!/usr/bin/env bash
# Build Linux distribution artifacts: portable tar.gz, .deb and (if available) .rpm
# Usage: packaging/linux/build.sh [outdir]
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="${1:-$ROOT/release-linux}"
VERSION="$(python3 -c "import json;print(json.load(open('$ROOT/package.json'))['version'])" 2>/dev/null || grep -o '"version": *"[^"]*"' "$ROOT/package.json" | head -1 | grep -o '[0-9][0-9.]*')"
ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64) DEB_ARCH="amd64"; RPM_ARCH="x86_64"; PORTABLE_ARCH="x64" ;;
  aarch64|arm64) DEB_ARCH="arm64"; RPM_ARCH="aarch64"; PORTABLE_ARCH="arm64" ;;
  *) DEB_ARCH="$ARCH_RAW"; RPM_ARCH="$ARCH_RAW"; PORTABLE_ARCH="$ARCH_RAW" ;;
esac
MAINTAINER="Blueflutex <support@blueflutex.in>"
PKG="zynx-code"

STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT
APP="$STAGE/opt/zynx-code"
PORT="$STAGE/portable/$PKG-$VERSION"
mkdir -p "$APP" "$PORT" "$OUT"

cp -r "$ROOT/bin" "$ROOT/src" "$ROOT/package.json" "$ROOT/README.md" "$APP/"
cp -r "$ROOT/bin" "$ROOT/src" "$ROOT/package.json" "$ROOT/README.md" "$PORT/"
# Bundle the Node runtime so end users do not need Node installed.
NODE_BIN="$(command -v node || true)"
if [ -n "$NODE_BIN" ]; then
  mkdir -p "$APP/runtime" "$PORT/runtime"
  cp "$NODE_BIN" "$APP/runtime/node"
  cp "$NODE_BIN" "$PORT/runtime/node"
  chmod +x "$APP/runtime/node" "$PORT/runtime/node"
fi

cat > "$PORT/install.sh" <<'SH'
#!/bin/sh
# Install Zynx Code for the current user
set -e
DIR="${HOME}/.local/share/blueflutex/zynx"
BIN="${HOME}/.local/bin"
mkdir -p "$DIR" "$BIN"
cp -r "$(dirname "$0")/bin" "$(dirname "$0")/src" "$(dirname "$0")/package.json" "$DIR/"
cat > "$BIN/zynx" <<EOF
#!/bin/sh
if [ -x "$DIR/runtime/node" ]; then exec "$DIR/runtime/node" "$DIR/bin/zynx.js" "\$@"; fi
exec node "$DIR/bin/zynx.js" "\$@"
EOF
chmod +x "$BIN/zynx"
echo "Installed. Add $BIN to PATH if needed, then run: zynx"
SH
chmod +x "$PORT/install.sh"

# ---- portable tar.gz ----
tar -czf "$OUT/$PKG-$VERSION-linux-$PORTABLE_ARCH.tar.gz" -C "$STAGE/portable" "$PKG-$VERSION"

# ---- deb ----
DEB="$STAGE/deb"
mkdir -p "$DEB/DEBIAN" "$DEB/usr/bin" "$DEB/opt"
cp -r "$APP" "$DEB/opt/"
cat > "$DEB/usr/bin/zynx" <<'SH'
#!/bin/sh
if [ -x /opt/zynx-code/runtime/node ]; then exec /opt/zynx-code/runtime/node /opt/zynx-code/bin/zynx.js "$@"; fi
exec node /opt/zynx-code/bin/zynx.js "$@"
SH
chmod +x "$DEB/usr/bin/zynx"
INSTALLED_SIZE="$(du -sk "$DEB" | cut -f1)"
cat > "$DEB/DEBIAN/control" <<EOF
Package: $PKG
Version: $VERSION
Section: devel
Priority: optional
Architecture: $DEB_ARCH
Depends: nodejs (>= 18)
Installed-Size: $INSTALLED_SIZE
Maintainer: $MAINTAINER
Homepage: https://zynx.blueflutex.in
Description: Zynx Code - autonomous terminal coding agent
 An AI coding agent for your terminal with filesystem, shell, git,
 project-intelligence, MCP and subagent tools.
EOF
dpkg-deb --build --root-owner-group "$DEB" "$OUT/${PKG}_${VERSION}_${DEB_ARCH}.deb" >/dev/null

# ---- rpm (optional) ----
if command -v rpmbuild >/dev/null 2>&1; then
  TOP="$STAGE/rpmbuild"
  mkdir -p "$TOP"/{BUILD,RPMS,SOURCES,SPECS,SRPMS}
  tar -czf "$TOP/SOURCES/$PKG-$VERSION.tar.gz" -C "$STAGE/portable" "$PKG-$VERSION"
  cat > "$TOP/SPECS/$PKG.spec" <<EOF
Name: $PKG
Version: $VERSION
Release: 1
Summary: Zynx Code - autonomous terminal coding agent
License: MIT
URL: https://zynx.blueflutex.in
Source0: $PKG-$VERSION.tar.gz
Requires: nodejs >= 18
BuildArch: noarch

%description
An AI coding agent for your terminal with filesystem, shell, git,
project-intelligence, MCP and subagent tools.

%prep
%setup -q

%build

%install
mkdir -p %{buildroot}/opt/zynx-code %{buildroot}/usr/bin
cp -r bin src package.json README.md %{buildroot}/opt/zynx-code/
printf '#!/bin/sh\nif [ -x /opt/zynx-code/runtime/node ]; then exec /opt/zynx-code/runtime/node /opt/zynx-code/bin/zynx.js "\$@"; fi\nexec node /opt/zynx-code/bin/zynx.js "\$@"\n' > %{buildroot}/usr/bin/zynx
chmod +x %{buildroot}/usr/bin/zynx

%files
/opt/zynx-code
/usr/bin/zynx

%changelog
EOF
  rpmbuild --define "_topdir $TOP" -bb "$TOP/SPECS/$PKG.spec" >/dev/null 2>&1 || echo "rpmbuild failed (skipping rpm)"
  find "$TOP/RPMS" -name '*.rpm' -exec cp {} "$OUT/" \; 2>/dev/null || true
fi

echo "Linux artifacts in $OUT:"
ls -l "$OUT"
