#!/bin/bash
set -euo pipefail
export LC_ALL=C
exec /usr/bin/python3 -I -B "$(dirname "$0")/verify_macos_release.py" "$@"
