#!/usr/bin/env bash
set -euo pipefail

if [ "$(uname -s)" != "Darwin" ]; then
  echo "apple-vision-ocr requires macOS." >&2
  exit 1
fi

SCRIPT_DIR="$(cd -P "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DATA_DIR="${WZYRM_DATA_DIR:-$HOME/.wzyrm}"
PLUGINS_DIR="$DATA_DIR/plugins"
DEST_DIR="$PLUGINS_DIR/apple-vision-ocr"
MODE="copy"

for arg in "$@"; do
  case "$arg" in
    --symlink) MODE="symlink" ;;
    --copy) MODE="copy" ;;
    --help|-h)
      echo "Usage: ./install.sh [--copy|--symlink]"
      exit 0
      ;;
    *)
      echo "Unknown option: $arg" >&2
      exit 2
      ;;
  esac
done

chmod +x "$SCRIPT_DIR/run.sh"

if command -v swiftc >/dev/null 2>&1; then
  echo "Compiling ocr.swift -> ocr..."
  swiftc -O "$SCRIPT_DIR/ocr.swift" -o "$SCRIPT_DIR/ocr"
else
  echo "swiftc not found; run.sh will fall back to 'swift ocr.swift'." >&2
fi

mkdir -p "$PLUGINS_DIR"
rm -rf "$DEST_DIR"

if [ "$MODE" = "symlink" ]; then
  ln -s "$SCRIPT_DIR" "$DEST_DIR"
else
  mkdir -p "$DEST_DIR"
  cp "$SCRIPT_DIR/ocr.swift" "$SCRIPT_DIR/run.sh" "$DEST_DIR/"
  [ -x "$SCRIPT_DIR/ocr" ] && cp "$SCRIPT_DIR/ocr" "$DEST_DIR/ocr"
  chmod +x "$DEST_DIR/run.sh"
  cat > "$DEST_DIR/plugin.toml" <<EOF
name = "apple-vision-ocr"
description = "On-device macOS Apple Vision OCR for screenshots and images (0 MB model download)"

[[triggers]]
event = "attachment.ready"
command = ["$DEST_DIR/run.sh"]

[[actions]]
id = "backfill"
label = "OCR Unscanned Images"
description = "Extract searchable text from unscanned images in this channel using Apple Vision"
scope = "channel"
command = ["$DEST_DIR/run.sh", "--backfill"]
EOF
fi

echo "Installed apple-vision-ocr to $DEST_DIR"
echo "Restart wzyrmd to activate automatic screenshot OCR."
