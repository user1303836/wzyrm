#!/usr/bin/env bash
set -euo pipefail

if [ "$#" -lt 1 ]; then
  echo "Usage: $0 <version-or-tag> [changelog-path]" >&2
  exit 1
fi

RAW_VERSION="$1"
VERSION="${RAW_VERSION#v}"
CHANGELOG="${2:-CHANGELOG.md}"

if [ ! -f "$CHANGELOG" ]; then
  echo "Release v${VERSION}"
  exit 0
fi

SECTION=$(awk -v target="## [${VERSION}]" '
  BEGIN { found = 0 }
  /^## \[/ {
    if (found) exit
    if (substr($0, 1, length(target)) == target) {
      found = 1
      next
    }
  }
  found && /^\[[^]]+\]:[[:space:]]+https?:\/\// { exit }
  found { print }
' "$CHANGELOG" | sed -e '/./,$!d' -e :a -e '/^\n*$/{$d;N;ba' -e '}')

if [ -n "$SECTION" ]; then
  printf '%s\n' "$SECTION"
else
  printf 'Release v%s — see [CHANGELOG.md](https://github.com/user1303836/wzyrm/blob/main/CHANGELOG.md) for details.\n' "$VERSION"
fi
