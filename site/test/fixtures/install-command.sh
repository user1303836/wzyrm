#!/bin/sh
set -eu
tool=${0##*/}
printf '%s %s\n' "$tool" "$*" >> "$LAB/calls"

attach() {
  case "$1" in "$LAB/tmp/"*/mnt) ;; *) exit 10 ;; esac
  if [ "$FAULT" = attach ]; then echo 'fixture mount error' >&2; exit 1; fi
  echo 'fixture deprecation warning' >&2
  cp -R "$LAB/source/wzyrm.app" "$1/"
}

detach() {
  case "$1" in "$LAB/tmp/"*/mnt) ;; *) exit 10 ;; esac
  if [ "$FAULT" = detach ]; then echo 'fixture eject error' >&2; exit 1; fi
  /bin/mv "$1/wzyrm.app" "$LAB/detached"
}

case "$tool" in
  uname)
    case "$1" in -s) echo "$OS" ;; -m) echo "$CPU" ;; esac ;;
  sw_vers) echo "$SYSTEM" ;;
  sysctl) echo "$TRANSLATED" ;;
  curl)
    [ "$1" = -q ]
    while [ "$1" != -o ]; do shift; done
    file=${2##*/}
    [ "$3" = "https://github.com/user1303836/wzyrm/releases/download/v$VERSION/$file" ]
    if [ "$FAULT" = network ]; then exit 28; fi
    cp "$LAB/release/$file" "$2" ;;
  diskutil)
    if [ "$1" = eject ]; then
      if [ "$FAULT" = busy ]; then exit 1; fi
      detach "$2"
    elif [ "$3" = --help ]; then
      [ "$MODERN" = 1 ] && echo '--mountPoint'
    else
      [ "$3 $4 $5" = '--readOnly --nobrowse --mountPoint' ]
      attach "$6"
    fi ;;
  hdiutil)
    if [ "$1" = detach ]; then
      detach "$2"
    else
      [ "$1 $2 $3 $4 $5" = 'attach -readonly -nobrowse -noautoopen -mountpoint' ]
      attach "$6"
    fi ;;
  plutil)
    [ "$1" = -extract ] && [ "$3" = raw ] || exit 10
    awk -v key="$2" '$1 == key {print $2}' "$4" ;;
  codesign)
    [ "$1" = --verify ]
    case "$FAULT:$*" in
      source:*mnt/wzyrm.app|stage:*.wzyrm-install.*/wzyrm.app|hub:*/MacOS/wzyrmd) exit 1 ;;
    esac ;;
  ditto)
    if [ "$FAULT" = copy ]; then exit 1; fi
    cp -R "$1" "$2"
    touch "$LAB/copied" ;;
  lsof)
    case "$FAULT:$*" in
      desktop:*/wzyrm-desktop|daemon:*/wzyrmd) echo 888 ;;
      late:*/wzyrmd) [ -e "$LAB/copied" ] ;;
      probe:*) exit 2 ;;
      *) exit 1 ;;
    esac ;;
  xattr)
    [ "$1" = -rs ]
    case "$FAULT:$2" in
      quarantine:*.app) echo "$2/Contents/MacOS/wzyrmd: com.apple.quarantine" ;;
      quarantined-dmg:*.dmg) echo "$2: com.apple.quarantine" ;;
      unreadable:*.app) exit 1 ;;
      *) echo "$2: com.apple.provenance" ;;
    esac ;;
  gktool)
    [ "$1" = scan ]
    if [ "$FAULT" = policy ]; then echo 'fixture policy denial' >&2; exit 70; fi ;;
  mv)
    if [ "$1" = -n ]; then
      case "$FAULT" in
        move) exit 1 ;;
        interrupt) kill -TERM "$PPID"; exit 1 ;;
        conflict) mkdir "$3/wzyrm.app"; exit 0 ;;
      esac
    fi
    exec /bin/mv "$@" ;;
  *) echo "Unexpected command $tool" >&2; exit 10 ;;
esac
