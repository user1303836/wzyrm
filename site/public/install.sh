#!/bin/sh
# Zero-quarantine macOS installer for wzyrm (https://wzyrm.com)
# Usage: curl -fsSL https://wzyrm.com/install.sh | sh
#
# Downloads the latest official GitHub Release DMG for your Mac architecture,
# verifies its SHA-256 against SHA256SUMS.txt, and installs wzyrm.app to
# /Applications (or WZYRM_INSTALL_DIR if set).
set -eu

REPO="user1303836/wzyrm"
APP_NAME="wzyrm.app"
INSTALL_DIR="${WZYRM_INSTALL_DIR:-/Applications}"

if [ "$(uname -s)" != "Darwin" ]; then
  printf 'This installer is for macOS. Download builds for other platforms at:\n  https://github.com/%s/releases/latest\n' "$REPO" >&2
  exit 1
fi

ARCH="$(uname -m)"
if [ "$ARCH" = "x86_64" ] && [ "$(sysctl -in sysctl.proc_translated 2>/dev/null || printf '0')" = "1" ]; then
  ARCH="arm64"
fi

case "$ARCH" in
  arm64) DMG_ARCH="aarch64" ;;
  x86_64) DMG_ARCH="x64" ;;
  *)
    printf 'Unsupported macOS architecture: %s\n' "$ARCH" >&2
    exit 1
    ;;
esac

if [ -n "${WZYRM_VERSION:-}" ]; then
  TAG="v${WZYRM_VERSION#v}"
else
  LATEST_URL="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/${REPO}/releases/latest")"
  TAG="${LATEST_URL##*/}"
fi

if ! printf '%s\n' "$TAG" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$'; then
  printf 'Could not determine latest wzyrm release version (got: %s).\n' "$TAG" >&2
  printf 'Download manually at https://github.com/%s/releases/latest\n' "$REPO" >&2
  exit 1
fi

VERSION="${TAG#v}"
DMG_NAME="wzyrm_${VERSION}_${DMG_ARCH}.dmg"
BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/wzyrm-install.XXXXXX")"
MNT_DIR="$TMP_DIR/mnt"
STAGE_APP=""
MOUNTED=0

cleanup() {
  if [ "$MOUNTED" = "1" ]; then
    hdiutil detach "$MNT_DIR" -quiet 2>/dev/null || diskutil eject "$MNT_DIR" >/dev/null 2>&1 || true
  fi
  if [ -n "$STAGE_APP" ] && [ -e "$STAGE_APP" ]; then
    rm -rf "$STAGE_APP" 2>/dev/null || true
  fi
  rm -rf "$TMP_DIR" 2>/dev/null || true
}
trap cleanup EXIT INT TERM

printf 'Downloading wzyrm %s (%s)...\n' "$TAG" "$DMG_ARCH"
curl -fL --progress-bar "${BASE_URL}/${DMG_NAME}" -o "$TMP_DIR/$DMG_NAME"
curl -fsSL "${BASE_URL}/SHA256SUMS.txt" -o "$TMP_DIR/SHA256SUMS.txt"

EXPECTED_SHA="$(awk -v f="$DMG_NAME" '$2 == f || $2 == "*" f { print $1; exit }' "$TMP_DIR/SHA256SUMS.txt")"
if [ -z "$EXPECTED_SHA" ]; then
  printf 'Error: %s not found in SHA256SUMS.txt\n' "$DMG_NAME" >&2
  exit 1
fi

ACTUAL_SHA="$(shasum -a 256 "$TMP_DIR/$DMG_NAME" | awk '{print $1}')"
if [ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]; then
  printf 'Error: SHA-256 checksum mismatch for %s\n  expected: %s\n  actual:   %s\n' "$DMG_NAME" "$EXPECTED_SHA" "$ACTUAL_SHA" >&2
  exit 1
fi
printf 'Verified SHA-256 (%s).\n' "$DMG_NAME"

mkdir -p "$MNT_DIR"
hdiutil attach "$TMP_DIR/$DMG_NAME" -nobrowse -readonly -mountpoint "$MNT_DIR" >/dev/null 2>&1
MOUNTED=1

if [ ! -d "$MNT_DIR/$APP_NAME" ]; then
  printf 'Error: %s not found inside %s\n' "$APP_NAME" "$DMG_NAME" >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR" 2>/dev/null || true
TARGET_APP="$INSTALL_DIR/$APP_NAME"
STAGE_APP="$INSTALL_DIR/.wzyrm-install.$$.app"

if [ -w "$INSTALL_DIR" ]; then
  ditto "$MNT_DIR/$APP_NAME" "$STAGE_APP"
  xattr -dr com.apple.quarantine "$STAGE_APP" 2>/dev/null || true
  rm -rf "$TARGET_APP"
  mv "$STAGE_APP" "$TARGET_APP"
  STAGE_APP=""
elif [ -r /dev/tty ]; then
  printf 'Administrator password required to install into %s:\n' "$INSTALL_DIR"
  sudo ditto "$MNT_DIR/$APP_NAME" "$STAGE_APP" </dev/tty
  sudo xattr -dr com.apple.quarantine "$STAGE_APP" 2>/dev/null || true
  sudo rm -rf "$TARGET_APP"
  sudo mv "$STAGE_APP" "$TARGET_APP"
  STAGE_APP=""
else
  INSTALL_DIR="$HOME/Applications"
  mkdir -p "$INSTALL_DIR"
  TARGET_APP="$INSTALL_DIR/$APP_NAME"
  STAGE_APP="$INSTALL_DIR/.wzyrm-install.$$.app"
  ditto "$MNT_DIR/$APP_NAME" "$STAGE_APP"
  xattr -dr com.apple.quarantine "$STAGE_APP" 2>/dev/null || true
  rm -rf "$TARGET_APP"
  mv "$STAGE_APP" "$TARGET_APP"
  STAGE_APP=""
fi

printf 'Installed wzyrm %s to %s\n' "$TAG" "$TARGET_APP"
printf 'Open it from Applications, or run: open -a "%s"\n' "$TARGET_APP"
