#!/bin/bash
set -euo pipefail

if [[ $# -lt 4 || $# -gt 5 ]]; then
  echo "Usage: $0 VERSION aarch64|x64 APP DMG [UPDATER.app.tar.gz]" >&2
  exit 2
fi
version=$1
case "$2" in
  aarch64) arch=arm64 ;;
  x64) arch=x86_64 ;;
  *) echo "Unknown macOS release architecture: $2" >&2; exit 2 ;;
esac
source_app=$3
image=$4
work=$(mktemp -d "${TMPDIR:-/tmp}/wzyrm-verify.XXXXXXXX")
mount="$work/mount"
mounted=false

cleanup() {
  if [[ $mounted == true ]]; then
    hdiutil detach "$mount" || return 1
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

verify_app() {
  local app=$1 plist="$1/Contents/Info.plist" file
  echo "Checking $app ($arch, $version)"
  if [[ -L $app || $(plutil -extract CFBundleIdentifier raw "$plist") != io.wzyrm.desktop ||
        $(plutil -extract CFBundleExecutable raw "$plist") != wzyrm-desktop ||
        $(plutil -extract CFBundleShortVersionString raw "$plist") != "$version" ]]; then
    echo "Unexpected app, bundle ID, executable or version: $app" >&2
    return 1
  fi
  for file in "$app/Contents/MacOS/"{wzyrm-desktop,wzyrmd}; do
    if [[ ! -f $file || ! -x $file || -L $file || $(lipo -archs "$file") != "$arch" ]]; then
      echo "Missing, non-executable or wrong architecture: $file" >&2
      return 1
    fi
  done
  codesign --verify --deep --strict --verbose=2 -R='identifier "io.wzyrm.desktop"' "$app"
  if [[ $app != "$source_app" ]]; then
    diff -qr "$source_app" "$app"
  fi
}

verify_app "$source_app"
hdiutil verify "$image"
mkdir "$mount"
hdiutil attach -readonly -nobrowse -noautoopen -mountpoint "$mount" "$image"
mounted=true
ditto "$mount/wzyrm.app" "$work/wzyrm.app"
hdiutil detach "$mount"
mounted=false
verify_app "$work/wzyrm.app"

# An unquarantined scan can allow even a broken seal. Only mark the disposable copy.
xattr -wr com.apple.quarantine "0081;$(printf '%x' "$(date +%s)");wzyrm-release;$(uuidgen)" "$work/wzyrm.app"
result=0
LC_ALL=C gktool scan "$work/wzyrm.app" > "$work/gatekeeper.log" 2>&1 || result=$?
cat "$work/gatekeeper.log"
if [[ $result -ne 0 ]]; then
  # The distributor and altered-software verdicts both exit 70.
  if [[ $result -ne 70 ]] || ! codesign -dv "$source_app" 2>&1 | grep -Fx 'Signature=adhoc' ||
     ! grep -Fq 'not signed by a distributor that meets the system Gatekeeper requirements' "$work/gatekeeper.log"; then
    exit "$result"
  fi
  echo "Expected unidentified distributor warning for this ad-hoc build."
fi

if [[ $# == 5 ]]; then
  # The updater removes the first path component when installing the archive.
  if ! tar -tzf "$5" | awk '!/^wzyrm\.app\// || /(^|\/)\.\.(\/|$)/ { bad=1 } END { exit bad || !NR }'; then
    echo "Expected one wzyrm.app root in $5" >&2
    exit 1
  fi
  mkdir "$work/update"
  tar -xzf "$5" -C "$work/update"
  verify_app "$work/update/wzyrm.app"
fi
