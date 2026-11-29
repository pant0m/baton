#!/usr/bin/env bash
# Installs the latest Baton Desktop macOS app into /Applications without browser
# quarantine prompts (for unsigned community builds).
set -euo pipefail

REPO="${BATON_REPO:-pant0m/baton}"
ARCH="$(uname -m)"
case "$ARCH" in
  arm64|aarch64)
    ASSET_PATTERN="-arm64-mac.zip"
    ;;
  x86_64|amd64)
    ASSET_PATTERN="-mac.zip"
    ;;
  *)
    printf 'Unsupported macOS architecture: %s\n' "$ARCH" >&2
    exit 1
    ;;
esac

if [ -w "/Applications" ]; then
  DEST_DIR="/Applications"
else
  DEST_DIR="$HOME/Applications"
  mkdir -p "$DEST_DIR"
fi

TMP_DIR="$(mktemp -d)"
cleanup() {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT INT TERM

printf 'Fetching latest Baton Desktop release from %s...\n' "$REPO"
RELEASE_JSON="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest")"
if [ "$ASSET_PATTERN" = "-arm64-mac.zip" ]; then
  DOWNLOAD_URL="$(printf '%s' "$RELEASE_JSON" | grep -Eo '"browser_download_url":[[:space:]]*"[^"]+-arm64-mac\.zip"' | head -n 1 | cut -d'"' -f4 || true)"
else
  DOWNLOAD_URL="$(printf '%s' "$RELEASE_JSON" | grep -Eo '"browser_download_url":[[:space:]]*"[^"]+-mac\.zip"' | grep -v -- '-arm64-mac\.zip' | head -n 1 | cut -d'"' -f4 || true)"
fi

if [ -z "$DOWNLOAD_URL" ]; then
  # Fallback to any release containing the macOS zip if latest is still building in CI.
  RELEASES_JSON="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases?per_page=5")"
  if [ "$ASSET_PATTERN" = "-arm64-mac.zip" ]; then
    DOWNLOAD_URL="$(printf '%s' "$RELEASES_JSON" | grep -Eo '"browser_download_url":[[:space:]]*"[^"]+-arm64-mac\.zip"' | head -n 1 | cut -d'"' -f4 || true)"
  else
    DOWNLOAD_URL="$(printf '%s' "$RELEASES_JSON" | grep -Eo '"browser_download_url":[[:space:]]*"[^"]+-mac\.zip"' | grep -v -- '-arm64-mac\.zip' | head -n 1 | cut -d'"' -f4 || true)"
  fi
fi

if [ -z "$DOWNLOAD_URL" ]; then
  printf 'Error: could not find a macOS Baton Desktop .zip asset in %s releases.\n' "$REPO" >&2
  exit 1
fi

ZIP_PATH="$TMP_DIR/Baton.zip"
printf 'Downloading %s...\n' "$DOWNLOAD_URL"
curl -fL "$DOWNLOAD_URL" -o "$ZIP_PATH"

ditto -x -k "$ZIP_PATH" "$TMP_DIR/unpacked"
rm -rf "$DEST_DIR/Baton.app"
mv "$TMP_DIR/unpacked/Baton.app" "$DEST_DIR/Baton.app"
xattr -cr "$DEST_DIR/Baton.app" 2>/dev/null || true

printf 'Installed Baton.app to %s/Baton.app\n' "$DEST_DIR"
open "$DEST_DIR/Baton.app"
