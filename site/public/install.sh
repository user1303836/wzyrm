#!/bin/sh
# Optional macOS installer for wzyrm (https://wzyrm.com)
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
STAGE_DIR=""
MOUNTED=0
NEEDS_SUDO=0
RESTORE=0

install_command() {
  if [ "$NEEDS_SUDO" = 1 ]; then
    sudo "$@"
  else
    "$@"
  fi
}

cleanup() {
  if [ "$RESTORE" = 1 ]; then
    if [ -e "$TARGET_APP" ] || ! install_command mv "$STAGE_DIR/previous.app" "$TARGET_APP"; then
      printf 'Previous copy retained at %s/previous.app\n' "$STAGE_DIR" >&2
      STAGE_DIR=""
    fi
  fi
  if [ -n "$STAGE_DIR" ]; then
    install_command rm -rf -- "$STAGE_DIR" || true
  fi
  if [ "$MOUNTED" = 1 ]; then
    hdiutil detach "$MNT_DIR" -quiet 2>/dev/null || diskutil eject "$MNT_DIR" >/dev/null 2>&1 || return 1
  fi
  rm -rf -- "$TMP_DIR"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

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
hdiutil attach "$TMP_DIR/$DMG_NAME" -nobrowse -noautoopen -readonly -mountpoint "$MNT_DIR" >/dev/null 2>&1
MOUNTED=1

SOURCE_APP="$MNT_DIR/$APP_NAME"
PLIST="$SOURCE_APP/Contents/Info.plist"
if [ -L "$SOURCE_APP" ] || [ ! -x "$SOURCE_APP/Contents/MacOS/wzyrm-desktop" ] ||
   [ ! -x "$SOURCE_APP/Contents/MacOS/wzyrmd" ] ||
   [ "$(plutil -extract CFBundleIdentifier raw "$PLIST")" != "io.wzyrm.desktop" ] ||
   [ "$(plutil -extract CFBundleExecutable raw "$PLIST")" != "wzyrm-desktop" ] ||
   [ "$(plutil -extract CFBundleShortVersionString raw "$PLIST")" != "$VERSION" ]; then
  printf 'Error: missing or unexpected wzyrm app in %s\n' "$DMG_NAME" >&2
  exit 1
fi
codesign --verify --deep --strict -R='identifier "io.wzyrm.desktop"' "$SOURCE_APP"

mkdir -p "$INSTALL_DIR" 2>/dev/null || true
if [ ! -w "$INSTALL_DIR" ]; then
  if [ -r /dev/tty ]; then
    printf 'Administrator password required to install into %s:\n' "$INSTALL_DIR"
    NEEDS_SUDO=1
  else
    INSTALL_DIR="$HOME/Applications"
    mkdir -p "$INSTALL_DIR"
  fi
fi

TARGET_APP="$INSTALL_DIR/$APP_NAME"
if [ -L "$TARGET_APP" ] || { [ -e "$TARGET_APP" ] &&
   [ "$(plutil -extract CFBundleIdentifier raw "$TARGET_APP/Contents/Info.plist")" != "io.wzyrm.desktop" ]; }; then
  printf 'Refusing to replace an unexpected item at %s\n' "$TARGET_APP" >&2
  exit 1
fi

STAGE_DIR="$(install_command mktemp -d "$INSTALL_DIR/.wzyrm-install.XXXXXXXX")"
install_command ditto "$SOURCE_APP" "$STAGE_DIR/$APP_NAME"
install_command codesign --verify --deep --strict -R='identifier "io.wzyrm.desktop"' "$STAGE_DIR/$APP_NAME"
if [ -d "$TARGET_APP" ]; then
  RESTORE=1
  install_command mv "$TARGET_APP" "$STAGE_DIR/previous.app" || { RESTORE=0; exit 1; }
fi
install_command mv "$STAGE_DIR/$APP_NAME" "$TARGET_APP"
RESTORE=0

printf 'Installed wzyrm %s to %s\n' "$TAG" "$TARGET_APP"
printf 'Open wzyrm from Finder. For help with first launch, see https://wzyrm.com/docs/#first-launch\n'
