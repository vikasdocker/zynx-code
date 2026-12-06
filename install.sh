#!/bin/sh
# Zynx Code CLI installer (macOS / Linux)
set -e

BASE="${ZYNX_DOWNLOAD_URL:-https://zynx.blueflutex.in/downloads}"
DIR="${HOME}/.zynx/cli"
BIN="${HOME}/.local/bin"

command -v node >/dev/null 2>&1 || { echo "Node.js 18+ is required: https://nodejs.org"; exit 1; }
command -v curl >/dev/null 2>&1 || { echo "curl is required."; exit 1; }

mkdir -p "$DIR" "$BIN"
echo "Downloading Zynx Code CLI..."
curl -fsSL "$BASE/zynx-code.tgz" -o "$DIR/zynx-code.tgz"
rm -rf "$DIR/bin" "$DIR/package.json" "$DIR/README.md"
tar -xzf "$DIR/zynx-code.tgz" -C "$DIR" --strip-components=1
chmod +x "$DIR/bin/zynx.js"
ln -sf "$DIR/bin/zynx.js" "$BIN/zynx"

case ":$PATH:" in
  *":$BIN:"*) ;;
  *)
    echo "Adding $BIN to PATH in your shell profile..."
    for rc in "$HOME/.profile" "$HOME/.bashrc" "$HOME/.zshrc"; do
      [ -f "$rc" ] || continue
      grep -q '\.local/bin' "$rc" 2>/dev/null && continue
      printf '\n# added by Zynx CLI installer\nexport PATH="$HOME/.local/bin:$PATH"\n' >> "$rc"
      echo "  updated $rc"
    done
    echo "Restart your shell or run: export PATH=\"$BIN:\$PATH\""
    ;;
esac

echo "Installed. Run: zynx login"
