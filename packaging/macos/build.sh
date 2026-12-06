#!/usr/bin/env bash
# Build macOS artifacts: Zynx.app bundle + .dmg
# Usage: packaging/macos/build.sh [outdir]
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="${1:-$ROOT/release-macos}"
VERSION="$(python3 -c "import json;print(json.load(open('$ROOT/package.json'))['version'])")"
ARCH="$(uname -m)"
if [ "$ARCH" = "arm64" ]; then LABEL="AppleSilicon"; else LABEL="Intel"; fi

STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT
APP="$STAGE/Zynx.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources/app" "$OUT"

cp -R "$ROOT/bin" "$ROOT/src" "$ROOT/package.json" "$ROOT/README.md" "$APP/Contents/Resources/app/"
# Bundle the Node runtime so end users do not need Node installed.
NODE_BIN="$(command -v node || true)"
if [ -n "$NODE_BIN" ]; then
  mkdir -p "$APP/Contents/Resources/app/runtime"
  cp "$NODE_BIN" "$APP/Contents/Resources/app/runtime/node"
  chmod +x "$APP/Contents/Resources/app/runtime/node"
fi

cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>Zynx</string>
  <key>CFBundleDisplayName</key><string>Zynx Code</string>
  <key>CFBundleIdentifier</key><string>in.blueflutex.zynx</string>
  <key>CFBundleVersion</key><string>$VERSION</string>
  <key>CFBundleShortVersionString</key><string>$VERSION</string>
  <key>CFBundleExecutable</key><string>Zynx</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>LSMinimumSystemVersion</key><string>10.15</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
PLIST

cat > "$APP/Contents/MacOS/Zynx" <<'LAUNCH'
#!/bin/sh
DIR="$(cd "$(dirname "$0")/../Resources/app" && pwd)"
NODE="$DIR/runtime/node"
if [ ! -x "$NODE" ]; then NODE="$(command -v node || true)"; fi
if [ -z "$NODE" ]; then
  osascript -e 'display alert "Zynx runtime missing" message "Reinstall Zynx from the official DMG."'
  exit 1
fi
if [ -t 1 ]; then exec "$NODE" "$DIR/bin/zynx.js"; fi
osascript -e "tell application \"Terminal\" to do script \"cd ~ && '$NODE' '$DIR/bin/zynx.js'\"" -e 'tell application "Terminal" to activate'
LAUNCH
chmod +x "$APP/Contents/MacOS/Zynx"

cat > "$STAGE/Install CLI.command" <<'CLI'
#!/bin/sh
DIR="$(cd "$(dirname "$0")/Zynx.app/Contents/Resources/app" 2>/dev/null && pwd || echo "")"
if [ -z "$DIR" ] || [ ! -d "$DIR" ]; then
  DIR="$(cd "$(dirname "$0")" && pwd)/Zynx.app/Contents/Resources/app"
fi
if [ ! -d "$DIR" ]; then
  echo "Put this file next to Zynx.app and run it again."; read -r _; exit 1
fi
mkdir -p "$HOME/.local/bin"
printf '#!/bin/sh\nif [ -x "%s/runtime/node" ]; then exec "%s/runtime/node" "%s/bin/zynx.js" "$@"; fi\nexec node "%s/bin/zynx.js" "$@"\n' "$DIR" "$DIR" "$DIR" "$DIR" > "$HOME/.local/bin/zynx"
chmod +x "$HOME/.local/bin/zynx"
echo "Installed CLI: $HOME/.local/bin/zynx"
echo "Add ~/.local/bin to PATH if needed, then run: zynx"
read -r _
CLI
chmod +x "$STAGE/Install CLI.command"

hdiutil create -volname "Zynx Code" -srcfolder "$STAGE" -ov -format UDZO "$OUT/Zynx-Code-macOS-$LABEL.dmg" >/dev/null

echo "macOS artifacts in $OUT:"
ls -l "$OUT"
