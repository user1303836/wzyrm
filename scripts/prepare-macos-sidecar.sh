#!/bin/bash
set -euo pipefail

case "${1:-}" in
  aarch64-apple-darwin) arch=arm64 ;;
  x86_64-apple-darwin) arch=x86_64 ;;
  *) echo "Expected a macOS Rust target" >&2; exit 2 ;;
esac
cd "$(dirname "$0")/../desktop/src-tauri"
hub="binaries/wzyrmd-$1"
if [[ ! -f $hub || -L $hub || ! -x $hub || $(lipo -archs "$hub") != "$arch" ]]; then
  echo "Expected an executable $arch hub at $hub" >&2
  exit 1
fi

identity=${APPLE_SIGNING_IDENTITY:-}
options=(--options runtime --identifier io.wzyrm.desktop.wzyrmd)
if [[ -n ${APPLE_CERTIFICATE:-} ]]; then
  # Tauri imports the release certificate later, when signing the outer app.
  : "${APPLE_CERTIFICATE_PASSWORD:?Missing Apple certificate password}"
  umask 077
  tmp=$(mktemp -d)
  keychain="$tmp/hub.keychain-db"
  trap 'security delete-keychain "$keychain" 2>/dev/null || true; rm -rf -- "$tmp"' EXIT
  trap 'exit 1' HUP INT TERM
  password=$(openssl rand -hex 32)
  printf '%s' "$APPLE_CERTIFICATE" | base64 -D > "$tmp/cert.p12"
  security create-keychain -p "$password" "$keychain" >&2
  security unlock-keychain -p "$password" "$keychain" >&2
  security import "$tmp/cert.p12" -k "$keychain" -P "$APPLE_CERTIFICATE_PASSWORD" -T /usr/bin/codesign >&2
  security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$password" "$keychain" >/dev/null
  if [[ -z $identity ]]; then
    identity=$(security find-identity -v -p codesigning "$keychain" | awk '/"Developer ID Application:/ {print $2}')
  fi
  if [[ -z $identity || $identity == - || $identity == *$'\n'* ]]; then
    echo "Expected one Developer ID Application identity" >&2
    exit 1
  fi
  options+=(--keychain "$keychain")
elif [[ -z $identity ]]; then
  echo "Set APPLE_SIGNING_IDENTITY=- for an ad-hoc build" >&2
  exit 1
fi
if [[ $identity != - ]]; then options+=(--timestamp); fi
codesign --force --sign "$identity" "${options[@]}" "$hub" >&2
codesign --verify --strict -R='identifier "io.wzyrm.desktop.wzyrmd"' "$hub" >&2

# Tauri applies app entitlements to every externalBin. macOS.files copies an
# already signed helper into Contents before Tauri seals the app and archives it.
printf '{"bundle":{"externalBin":[],"macOS":{"files":{"MacOS/wzyrmd":"%s"}}}}\n' "$hub"
