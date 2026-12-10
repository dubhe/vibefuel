#!/usr/bin/env bash
# Build self-contained Universal macOS VibeFuel.app + VibeFuel-<version>.dmg
# Supports both:
#   1) Zero-cost local / beta ad-hoc signed .dmg (no paid Apple Developer account needed to build & test)
#   2) Full Apple Developer ID signing + Apple Notarization + Stapling when env vars are set:
#        APPLE_SIGN_IDENTITY="Developer ID Application: Your Name (TEAMID)"
#        APPLE_ID="you@example.com"
#        APPLE_TEAM_ID="TEAMID"
#        APPLE_APP_SPECIFIC_PASSWORD="xxxx-xxxx-xxxx-xxxx"
set -euo pipefail

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "build-dmg.sh must run on macOS (or GitHub Actions macos-latest)." >&2
  exit 1
fi

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${VERSION:-0.1.0}"
CLEAN_VER="${VERSION#v}"
COMMIT="$(git rev-parse --short=8 HEAD 2>/dev/null || echo release)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
PKG="github.com/dubhe/vibefuel/internal/version"
LDFLAGS="-s -w -X ${PKG}.SemVer=${CLEAN_VER} -X ${PKG}.Commit=${COMMIT} -X ${PKG}.BuildTime=${BUILD_TIME}"

DIST_DIR="$ROOT_DIR/dist"
STAGE_DIR="$DIST_DIR/dmg-stage"
APP_BUNDLE="$STAGE_DIR/VibeFuel.app"
DMG_PATH="$DIST_DIR/VibeFuel-v${CLEAN_VER}.dmg"

rm -rf "$STAGE_DIR" "$DMG_PATH"
mkdir -p "$APP_BUNDLE/Contents/MacOS" "$APP_BUNDLE/Contents/Resources"

echo "==> [1/5] Building Universal Go engine (arm64 + amd64)..."
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="$LDFLAGS" -o "$DIST_DIR/vibefuel-arm64" ./cmd/vibefuel
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="$LDFLAGS" -o "$DIST_DIR/vibefuel-amd64" ./cmd/vibefuel
lipo -create -output "$APP_BUNDLE/Contents/MacOS/vibefuel" "$DIST_DIR/vibefuel-arm64" "$DIST_DIR/vibefuel-amd64"
chmod 755 "$APP_BUNDLE/Contents/MacOS/vibefuel"
rm -f "$DIST_DIR/vibefuel-arm64" "$DIST_DIR/vibefuel-amd64"

echo "==> [2/5] Building Universal native AppKit menu bar shell (arm64 + x86_64)..."
clang -fobjc-arc -O2 -arch arm64 -arch x86_64 -mmacosx-version-min=12.0 \
  -framework Cocoa -framework WebKit \
  macos/VibeFuelBar.m -o "$APP_BUNDLE/Contents/MacOS/VibeFuelBar"
chmod 755 "$APP_BUNDLE/Contents/MacOS/VibeFuelBar"

cat > "$APP_BUNDLE/Contents/Info.plist" <<EOF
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
  <string>${CLEAN_VER}</string>
  <key>CFBundleShortVersionString</key>
  <string>${CLEAN_VER}</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleExecutable</key>
  <string>VibeFuelBar</string>
  <key>LSMinimumSystemVersion</key>
  <string>12.0</string>
  <key>LSUIElement</key>
  <true/>
  <key>NSHighResolutionCapable</key>
  <true/>
</dict>
</plist>
EOF

echo "==> [3/5] Code signing VibeFuel.app..."
if [[ -n "${APPLE_SIGN_IDENTITY:-}" ]]; then
  codesign --force --options runtime --timestamp --sign "$APPLE_SIGN_IDENTITY" "$APP_BUNDLE/Contents/MacOS/vibefuel"
  codesign --force --options runtime --timestamp --sign "$APPLE_SIGN_IDENTITY" "$APP_BUNDLE/Contents/MacOS/VibeFuelBar"
  codesign --force --options runtime --timestamp --sign "$APPLE_SIGN_IDENTITY" "$APP_BUNDLE"
else
  echo "    (APPLE_SIGN_IDENTITY not set -> applying local ad-hoc signature for beta testing)"
  codesign --force --deep --sign - "$APP_BUNDLE"
fi

echo "==> [4/5] Packaging drag-to-Applications .dmg..."
ln -s /Applications "$STAGE_DIR/Applications"
hdiutil create -volname "VibeFuel" -srcfolder "$STAGE_DIR" -ov -format UDZO "$DMG_PATH"

if [[ -n "${APPLE_SIGN_IDENTITY:-}" ]] && [[ -n "${APPLE_ID:-}" ]] && [[ -n "${APPLE_TEAM_ID:-}" ]] && [[ -n "${APPLE_APP_SPECIFIC_PASSWORD:-}" ]]; then
  echo "==> [5/5] Submitting .dmg to Apple Notary Service & stapling ticket..."
  codesign --force --timestamp --sign "$APPLE_SIGN_IDENTITY" "$DMG_PATH"
  xcrun notarytool submit "$DMG_PATH" \
    --apple-id "$APPLE_ID" \
    --team-id "$APPLE_TEAM_ID" \
    --password "$APPLE_APP_SPECIFIC_PASSWORD" \
    --wait
  xcrun stapler staple "$DMG_PATH"
else
  echo "==> [5/5] Skipping Apple Notarization (set APPLE_ID / APPLE_TEAM_ID / APPLE_APP_SPECIFIC_PASSWORD for commercial release)"
fi

shasum -a 256 "$DMG_PATH" | tee "${DMG_PATH}.sha256"
echo "✅ Built: $DMG_PATH"
