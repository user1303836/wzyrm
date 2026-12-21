#!/bin/sh
# curl -fsSL https://github.com/user1303836/wzyrm/releases/latest/download/install.sh | sh
# Source: https://github.com/user1303836/wzyrm/blob/main/install.sh
# Installs the pinned macOS release without sudo or automatic launch.
# WZYRM_INSTALL_DIR selects an absolute destination. To select another release,
# set WZYRM_VERSION and its architecture-specific WZYRM_SHA256 together.
set -eu
export PATH=/usr/bin:/bin:/usr/sbin:/sbin LC_ALL=C
unset CDPATH

release=0.4.17
arm_sha=8154a23cb5c8f12484849997fa01b7f18197ffa6e9dbe6ce6e4b11ede8325c8b
intel_sha=3ed8b328e2f90f736aab01d57b8404f4445ed9b722b377a3b30f40571e8a773e
system_apps=/Applications

fail() {
  printf 'wzyrm: %s\n' "$1" >&2
  exit 1
}

valid_version() {
  case "$1" in ''|*[!0-9.]*) return 1 ;; esac
  printf '%s\n' "$1" | grep -Eq '^(0|[1-9][0-9]{0,8})(\.(0|[1-9][0-9]{0,8})){2}$'
}

select_release() {
  [ "$(uname -s)" = Darwin ] || fail 'This installer requires macOS. See https://wzyrm.com/#download'
  os=$(sw_vers -productVersion)
  [ "${os%%.*}" -ge 13 ] || fail 'wzyrm needs macOS 13 or later.'
  arch=$(uname -m)
  if [ "$arch" = x86_64 ] && [ "$(sysctl -in sysctl.proc_translated 2>/dev/null || :)" = 1 ]; then
    arch=arm64
  fi
  case "$arch" in
    arm64) suffix=aarch64; pin=$arm_sha ;;
    x86_64) suffix=x64; pin=$intel_sha ;;
    *) fail 'Unsupported Mac processor.' ;;
  esac

  version=${WZYRM_VERSION:-$release}
  version=${version#v}
  if [ "$version" != "$release" ]; then
    valid_version "$version" || fail 'Expected WZYRM_VERSION in X.Y.Z format.'
    pin=${WZYRM_SHA256:-}
  fi
  case "$pin" in *[!0-9a-f]*) fail 'Invalid WZYRM_SHA256.' ;; esac
  [ "${#pin}" -eq 64 ] || fail 'For a different release, set WZYRM_SHA256 to the trusted DMG digest for this Mac.'
  [ "${WZYRM_SHA256:-$pin}" = "$pin" ] || fail 'WZYRM_SHA256 does not match this release.'
  image="wzyrm_${version}_${suffix}.dmg"
  base="https://github.com/user1303836/wzyrm/releases/download/v$version"
}

check_quarantine() {
  attrs=$(xattr -rs "$1") || fail 'Could not check quarantine attributes.'
  if printf '%s\n' "$attrs" | grep -Eq '(^|: )com\.apple\.quarantine$'; then
    fail 'macOS quarantined this copy. Installation stopped without changing security settings.'
  fi
}

download() {
  curl -q -fsSL --proto '=https' --proto-redir '=https' --max-redirs 5 \
    --connect-timeout 15 --max-time 300 --retry 2 --max-filesize "$2" \
    -o "$work/$1" "$base/$1" || fail "Could not download $1. Check your connection and try again."
}

verify_download() {
  printf 'Downloading wzyrm v%s (%s)...\n' "$version" "$arch"
  download SHA256SUMS.txt 262144
  expected=$(awk -v name="$image" '
    { sub(/\r$/, "") }
    $2 == name || $2 == "*" name {
      if (++matches != 1 || NF != 2 || length($1) != 64 || $1 ~ /[^0-9a-fA-F]/) exit 1
      print tolower($1)
    }
    END { if (matches != 1) exit 1 }
  ' "$work/SHA256SUMS.txt") || fail "Missing, duplicate or invalid checksum for $image."
  [ "$expected" = "$pin" ] || fail 'The release checksum differs from the trusted SHA-256. Stopping.'
  download "$image" 268435456
  actual=$(shasum -a 256 < "$work/$image") || fail 'Could not calculate SHA-256.'
  [ "${actual%% *}" = "$expected" ] || fail "SHA-256 mismatch for $image. Stopping."
  check_quarantine "$work/$image"
  printf 'Verified SHA-256 for %s.\n' "$image"
}

attach() {
  mkdir "$mount"
  if diskutil image attach --help 2>/dev/null | grep -q -- '--mountPoint'; then
    diskutil image attach --readOnly --nobrowse --mountPoint "$mount" "$work/$image" \
      >"$work/attach.log" 2>&1
  else
    hdiutil attach -readonly -nobrowse -noautoopen -mountpoint "$mount" "$work/$image" \
      >"$work/attach.log" 2>&1
  fi || { cat "$work/attach.log" >&2; fail 'Could not mount the disk image.'; }
  mounted=1
}

detach() {
  diskutil eject "$mount" >"$work/eject.log" 2>&1 ||
    hdiutil detach "$mount" >>"$work/eject.log" 2>&1 || return 1
  mounted=0
}

cleanup() {
  status=$?
  trap - 0
  trap '' HUP INT TERM
  if [ -n "$stage" ]; then
    if [ "$installed" = 0 ] && [ -d "$stage/previous.app" ]; then
      if [ -e "$target" ] || [ -L "$target" ] || ! mv "$stage/previous.app" "$target"; then
        printf 'Previous copy retained at %s/previous.app\n' "$stage" >&2
        stage=
      fi
    fi
    if [ -n "$stage" ]; then rm -rf -- "$stage" || status=1; fi
  fi
  if [ "$locked" = 1 ]; then rmdir "$lock" || status=1; fi
  if [ "$mounted" = 1 ] && ! detach; then
    cat "$work/eject.log" >&2
    fail "Eject the disk image at $mount before removing $work."
  fi
  # Never recursively delete through a mount left behind by an interrupted attach.
  if [ -d "$mount" ]; then rmdir "$mount" || fail "Check the disk image at $mount."; fi
  rm -rf -- "$work" || status=1
  exit "$status"
}

choose_destination() {
  if [ -n "${WZYRM_INSTALL_DIR:-}" ]; then
    dest=$WZYRM_INSTALL_DIR
  elif [ -d "$system_apps" ] && [ -w "$system_apps" ] &&
       stage=$(mktemp -d "$system_apps/.wzyrm-install.XXXXXXXX" 2>/dev/null); then
    dest=$system_apps
    return
  else
    [ -n "${HOME:-}" ] || fail 'Set WZYRM_INSTALL_DIR to a writable folder.'
    dest="$HOME/Applications"
    printf 'Using your personal Applications folder.\n'
  fi
  case "$dest" in /*) ;; *) fail 'Choose an absolute installation path.' ;; esac
  case "$dest" in *[[:cntrl:]]*) fail 'Invalid installation path.' ;; esac
  if ! mkdir -p "$dest" || ! stage=$(mktemp -d "$dest/.wzyrm-install.XXXXXXXX"); then
    fail "Cannot install in $dest. Choose a writable folder with WZYRM_INSTALL_DIR."
  fi
}

check_identity() {
  plist="$1/Contents/Info.plist"
  [ ! -L "$1" ] && [ ! -L "$1/Contents" ] && [ ! -L "$plist" ] &&
    [ ! -L "$1/Contents/MacOS" ] && [ -f "$plist" ] &&
    [ "$(plutil -extract CFBundleIdentifier raw "$plist")" = io.wzyrm.desktop ] &&
    [ "$(plutil -extract CFBundleExecutable raw "$plist")" = wzyrm-desktop ]
}

check_target() {
  [ ! -L "$target" ] || fail "Refusing to replace a link at $target."
  [ -e "$target" ] || return 0
  check_identity "$target" || fail "Refusing to replace an unexpected item at $target."
  if [ -z "${WZYRM_VERSION:-}" ]; then
    current=$(plutil -extract CFBundleShortVersionString raw "$target/Contents/Info.plist")
    # A prerelease may precede another build with the same numeric version.
    if [ "$current" != "$version" ] && [ "$version" != "${version%%-*}" ] && [ "${current%%-*}" = "${version%%-*}" ]; then
      fail "Set WZYRM_VERSION=$version explicitly to replace v$current with this prerelease."
    fi
    if valid_version "${current%%-*}" && awk -v old="${current%%-*}" -v new="${version%%-*}" 'BEGIN {
      split(old, a, /[.]/); split(new, b, /[.]/)
      for (i = 1; i <= 3; i++) {
        if (a[i] + 0 > b[i] + 0) exit 0
        if (a[i] + 0 < b[i] + 0) break
      }
      exit 1
    }'; then
      fail "A newer wzyrm (v$current) is already installed. Keeping it."
    fi
  fi
  command -v lsof >/dev/null || fail 'Cannot check whether wzyrm is running.'
  # Check each file separately. lsof may exit 1 if only one of several files is open.
  for bin in "$target/Contents/MacOS/wzyrm-desktop" "$target/Contents/MacOS/wzyrmd"; do
    [ -f "$bin" ] && [ ! -L "$bin" ] || fail "Refusing to replace an unexpected item at $bin."
    if lsof -nP -t -- "$bin" >/dev/null; then
      fail 'Quit wzyrm and its bundled hub, then run this command again.'
    elif [ "$?" -ne 1 ]; then
      fail 'Cannot check whether wzyrm is running.'
    fi
  done
}

verify_bundle() {
  check_identity "$1" && [ "$(plutil -extract CFBundleShortVersionString raw "$1/Contents/Info.plist")" = "$version" ] ||
    fail 'Unexpected wzyrm app or version in the disk image.'
  for bin in "$1/Contents/MacOS/wzyrm-desktop" "$1/Contents/MacOS/wzyrmd"; do
    [ -f "$bin" ] && [ -x "$bin" ] && [ ! -L "$bin" ] || fail "Missing or invalid executable at $bin."
  done
  if ! codesign --verify --deep --strict --architecture "$arch" -R='identifier "io.wzyrm.desktop"' "$1" ||
     ! codesign --verify --strict --architecture "$arch" "$1/Contents/MacOS/wzyrmd"; then
    fail 'The app or its bundled hub failed signature or architecture verification.'
  fi
}

install_app() {
  choose_destination
  target="$dest/wzyrm.app"
  lock="$dest/.wzyrm-install.lock"
  check_target
  verify_download
  attach
  verify_bundle "$mount/wzyrm.app"
  ditto "$mount/wzyrm.app" "$stage/wzyrm.app" || fail 'Could not copy wzyrm. Check your free space and permissions.'
  detach || fail 'Could not eject the disk image.'
  verify_bundle "$stage/wzyrm.app"
  check_quarantine "$stage/wzyrm.app"
  if command -v gktool >/dev/null; then
    gktool scan "$stage/wzyrm.app" >"$work/scan.log" 2>&1 ||
      { cat "$work/scan.log" >&2; fail 'macOS did not approve this copy. Installation stopped.'; }
  fi
  printf 'Verified the app and bundled hub.\n'

  mkdir "$lock" 2>/dev/null || fail "Another installation may be in progress. Check $lock."
  locked=1
  check_target
  if [ -d "$target" ]; then
    mv "$target" "$stage/previous.app" || fail 'Could not move the previous app. Check your permissions.'
  fi
  mv -n "$stage/wzyrm.app" "$dest/" && [ ! -e "$stage/wzyrm.app" ] || fail 'Could not install the new app.'
  installed=1
  printf 'Installed wzyrm v%s to %s\n' "$version" "$target"
  printf "Open it from Finder or run\n  open '%s'\n" "$(printf '%s' "$target" | sed "s/'/'\\\\''/g")"
}

main() {
  [ "$#" -eq 0 ] || fail 'Usage: sh install.sh'
  select_release
  work=$(mktemp -d "${TMPDIR:-/tmp}/wzyrm-install.XXXXXXXX")
  mount="$work/mnt"
  stage=
  mounted=0
  installed=0
  locked=0
  trap cleanup 0
  trap 'exit 1' HUP INT TERM
  install_app
}

# Read the whole installer before starting, including when piped to sh.
main "$@"
