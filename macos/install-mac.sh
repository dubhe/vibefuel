#!/usr/bin/env bash
set -euo pipefail
export PATH="/opt/homebrew/bin:/usr/local/go/bin:/usr/local/bin:$PATH"

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "This installer builds VibeFuel.app on macOS (Darwin)." >&2
  exit 1
fi

if ! command -v clang >/dev/null 2>&1; then
  echo "Xcode Command Line Tools required to compile the native status bar shell." >&2
  echo "Run: xcode-select --install" >&2
  exit 1
fi

REPO_GIT_URL="${VIBEFUEL_GIT_URL:-https://github.com/dubhe/vibefuel.git}"
REPO_RAW_BASE="${VIBEFUEL_RAW_BASE:-https://raw.githubusercontent.com/dubhe/vibefuel/main}"
REPO_REL_BASE="${VIBEFUEL_RELEASE_BASE:-https://github.com/dubhe/vibefuel/releases/latest/download}"

SCRIPT_DIR=""
if [[ -n "${BASH_SOURCE[0]:-}" && -f "${BASH_SOURCE[0]}" ]]; then
  SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
fi
ROOT_DIR=""
if [[ -n "$SCRIPT_DIR" && -f "$SCRIPT_DIR/../cmd/vibefuel/main.go" ]]; then
  ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
fi

TMP_WORK="$(mktemp -d)"
cleanup() { rm -rf "$TMP_WORK"; }
trap cleanup EXIT

BIN_DIR="$HOME/.local/bin"
APP_DIR="$HOME/Applications/VibeFuel.app"
LAUNCH_AGENTS="$HOME/Library/LaunchAgents"
PLIST="$LAUNCH_AGENTS/app.vibefuel.daemon.plist"

mkdir -p "$BIN_DIR" "$APP_DIR/Contents/MacOS" "$LAUNCH_AGENTS"

if [[ -n "$ROOT_DIR" ]] && command -v go >/dev/null 2>&1; then
  echo "==> Building vibefuel core binary from local Go 1.23+ source..."
  (cd "$ROOT_DIR" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$BIN_DIR/vibefuel" ./cmd/vibefuel)
else
  ARCH="$(uname -m)"
  case "$ARCH" in
    arm64|aarch64) ASSET="vibefuel-darwin-arm64" ;;
    x86_64|amd64)  ASSET="vibefuel-darwin-amd64" ;;
    *)
      echo "Unsupported macOS architecture: $ARCH" >&2
      exit 1
      ;;
  esac
  echo "==> Downloading prebuilt $ASSET binary from GitHub Releases..."
  if curl -fsSL "$REPO_REL_BASE/$ASSET" -o "$TMP_WORK/vibefuel" 2>/dev/null; then
    xattr -c "$TMP_WORK/vibefuel" 2>/dev/null || true
    mv "$TMP_WORK/vibefuel" "$BIN_DIR/vibefuel"
  elif command -v go >/dev/null 2>&1 && command -v git >/dev/null 2>&1; then
    echo "==> No prebuilt release binary found yet; building cleanly from MIT source with local Go..."
    git clone --depth 1 "$REPO_GIT_URL" "$TMP_WORK/src"
    ROOT_DIR="$TMP_WORK/src"
    (cd "$ROOT_DIR" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$BIN_DIR/vibefuel" ./cmd/vibefuel)
  else
    echo "Failed to download $REPO_REL_BASE/$ASSET and local Go compiler was not found." >&2
    echo "Tip: install Go ('brew install go') and re-run this installer." >&2
    exit 1
  fi
fi

chmod 755 "$BIN_DIR/vibefuel"
cp -f "$BIN_DIR/vibefuel" "$APP_DIR/Contents/MacOS/vibefuel"
chmod 755 "$APP_DIR/Contents/MacOS/vibefuel"

OBJC_SRC=""
if [[ -n "$ROOT_DIR" && -f "$ROOT_DIR/macos/VibeFuelBar.m" ]]; then
  OBJC_SRC="$ROOT_DIR/macos/VibeFuelBar.m"
else
  echo "==> Fetching VibeFuelBar.m menu bar shell..."
  OBJC_SRC="$TMP_WORK/VibeFuelBar.m"
  curl -fsSL "$REPO_RAW_BASE/macos/VibeFuelBar.m" -o "$OBJC_SRC"
fi

echo "==> Compiling native AppKit menu bar app VibeFuel.app (zero Gatekeeper quarantine)..."
clang -fobjc-arc -O2 -framework Cocoa -framework WebKit \
  "$OBJC_SRC" -o "$APP_DIR/Contents/MacOS/VibeFuelBar"
xattr -cr "$APP_DIR" 2>/dev/null || true

cat > "$APP_DIR/Contents/Info.plist" <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>VibeFuel</string>
  <key>CFBundleDisplayName</key>
  <string>VibeFuel</string>
  <key>CFBundleIdentifier</key>
  <string>app.vibefuel.desktop</string>
  <key>CFBundleVersion</key>
  <string>0.1.0</string>
  <key>CFBundleShortVersionString</key>
  <string>0.1.0</string>
  <key>CFBundleExecutable</key>
  <string>VibeFuelBar</string>
  <key>LSUIElement</key>
  <true/>
  <key>NSHighResolutionCapable</key>
  <true/>
</dict>
</plist>
EOF

echo "==> Installing passive zero-ban Claude Code statusLine hooks..."
"$BIN_DIR/vibefuel" init >/dev/null || true
"$BIN_DIR/vibefuel" setup-hooks || true

cat > "$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>app.vibefuel.daemon</string>
  <key>ProgramArguments</key>
  <array>
    <string>$BIN_DIR/vibefuel</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>$HOME/.cache/vibefuel/daemon.log</string>
  <key>StandardErrorPath</key>
  <string>$HOME/.cache/vibefuel/daemon.log</string>
</dict>
</plist>
EOF

mkdir -p "$HOME/.cache/vibefuel"
launchctl unload "$PLIST" >/dev/null 2>&1 || true
launchctl load "$PLIST"

pkill -f "VibeFuel.app/Contents/MacOS/VibeFuelBar" >/dev/null 2>&1 || true
open "$APP_DIR"

echo "✅ VibeFuel is now running in your macOS Menu Bar!"
echo "   CLI installed to: $BIN_DIR/vibefuel"
echo "   Activate Pro anytime: $BIN_DIR/vibefuel license activate <YOUR-LICENSE-KEY>"
