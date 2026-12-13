#!/usr/bin/env bash
set -euo pipefail

SOURCE="${BASH_SOURCE[0]}"
while [ -L "$SOURCE" ]; do
  DIR="$(cd -P "$(dirname "$SOURCE")" && pwd)"
  TARGET="$(readlink "$SOURCE")"
  if [[ "$TARGET" != /* ]]; then
    SOURCE="$DIR/$TARGET"
  else
    SOURCE="$TARGET"
  fi
done
SCRIPT_DIR="$(cd -P "$(dirname "$SOURCE")" && pwd)"

WZYRM_URL="${WZYRM_URL:-http://127.0.0.1:7433}"
WZYRM_URL="${WZYRM_URL%/}"
WZYRM_TOKEN="${WZYRM_TOKEN:-}"
WZYRM_OCR_FORCE="${WZYRM_OCR_FORCE:-0}"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

api_curl() {
  if [ -n "$WZYRM_TOKEN" ]; then
    curl -fsSL -H "Authorization: Bearer $WZYRM_TOKEN" "$@"
  else
    curl -fsSL "$@"
  fi
}

run_ocr() {
  local img_path="$1"
  if [ -x "$SCRIPT_DIR/ocr" ]; then
    "$SCRIPT_DIR/ocr" "$img_path"
  else
    swift "$SCRIPT_DIR/ocr.swift" "$img_path"
  fi
}

json_extract_event() {
  if command -v jq >/dev/null 2>&1; then
    jq -r '[(.type // ""), (.item_id // .payload.item_id // ""), (.payload.attachment_id // .attachment_id // "")] | join("\u001f")'
  else
    python3 -c '
import json, sys
d = json.load(sys.stdin)
p = d.get("payload") if isinstance(d.get("payload"), dict) else {}
print("\x1f".join([str(d.get("type") or ""), str(d.get("item_id") or p.get("item_id") or ""), str(p.get("attachment_id") or d.get("attachment_id") or "")]))
'
  fi
}

json_find_attachment() {
  local att_id="$1"
  if command -v jq >/dev/null 2>&1; then
    jq -r --arg id "$att_id" '
      (.attachments // [])
      | map(select(.id == $id))
      | first // empty
      | [(.kind // ""), (.mime_type // ""), (.content_url // ""), ((.extracted_text // "") | length | tostring)]
      | join("\u001f")
    '
  else
    python3 -c '
import json, sys
att_id = sys.argv[1]
d = json.load(sys.stdin)
for a in d.get("attachments") or []:
    if a.get("id") == att_id:
        print("\x1f".join([
            str(a.get("kind") or ""),
            str(a.get("mime_type") or ""),
            str(a.get("content_url") or ""),
            str(len(a.get("extracted_text") or "")),
        ]))
        break
' "$att_id"
  fi
}

json_encode_extracted_text() {
  local text="$1"
  if command -v jq >/dev/null 2>&1; then
    jq -n --arg t "$text" '{extracted_text: $t}'
  else
    python3 -c 'import json, sys; print(json.dumps({"extracted_text": sys.argv[1]}))' "$text"
  fi
}

json_extract_channel_slug() {
  if command -v jq >/dev/null 2>&1; then
    jq -r '.channel_slug // ""'
  else
    python3 -c 'import json, sys; d = json.load(sys.stdin); print(d.get("channel_slug") or "")'
  fi
}

json_list_unscanned_images() {
  if command -v jq >/dev/null 2>&1; then
    jq -r '
      .[] | (.attachments // [])[]
      | select(.kind == "image" and ((.mime_type // "") | ascii_downcase | contains("svg") | not) and ((.extracted_text // "") == ""))
      | [(.id // ""), (.content_url // "")]
      | join("\u001f")
    '
  else
    python3 -c '
import json, sys
items = json.load(sys.stdin)
for item in items or []:
    for a in item.get("attachments") or []:
        mime = (a.get("mime_type") or "").lower()
        if a.get("kind") == "image" and "svg" not in mime and not (a.get("extracted_text") or ""):
            print("\x1f".join([str(a.get("id") or ""), str(a.get("content_url") or "")]))
'
  fi
}

url_encode_segment() {
  local val="$1"
  if command -v jq >/dev/null 2>&1; then
    jq -rn --arg v "$val" '$v | @uri'
  else
    python3 -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$val"
  fi
}

ocr_and_patch() {
  local att_id="$1"
  local content_url="$2"
  local target_url
  if [ -z "$content_url" ]; then
    target_url="$WZYRM_URL/api/v1/attachments/$att_id/content"
  elif [[ "$content_url" == http://* || "$content_url" == https://* ]]; then
    target_url="$content_url"
  else
    target_url="$WZYRM_URL$content_url"
  fi

  local img_file="$TMP_DIR/$att_id"
  api_curl "$target_url" -o "$img_file"

  local raw_text
  raw_text="$(run_ocr "$img_file")"
  rm -f "$img_file"

  local trimmed
  trimmed="$(printf '%s' "$raw_text" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')"
  if [ -z "$trimmed" ]; then
    return 1
  fi

  json_encode_extracted_text "$trimmed" | api_curl -X PATCH \
    -H "Content-Type: application/json" \
    --data-binary @- \
    "$WZYRM_URL/api/v1/attachments/$att_id/text" >/dev/null
  return 0
}

run_backfill() {
  local slug="${1:-}"
  if [ -z "$slug" ] && [ ! -t 0 ]; then
    local stdin_data
    stdin_data="$(cat)"
    if [ -n "$stdin_data" ]; then
      slug="$(printf '%s' "$stdin_data" | json_extract_channel_slug 2>/dev/null || true)"
    fi
  fi

  slug="${slug#\#}"
  local list_url
  if [ -n "$slug" ]; then
    local encoded_slug
    encoded_slug="$(url_encode_segment "$slug")"
    list_url="$WZYRM_URL/api/v1/channels/$encoded_slug/items?lens=media&include_threads=true&limit=100"
  else
    list_url="$WZYRM_URL/api/v1/items?lens=media&limit=100"
  fi

  local items_json
  items_json="$(api_curl "$list_url")"

  local scanned=0
  local indexed=0
  while IFS=$'\x1f' read -r att_id content_url; do
    [ -z "$att_id" ] && continue
    scanned=$((scanned + 1))
    if ocr_and_patch "$att_id" "$content_url" 2>/dev/null; then
      indexed=$((indexed + 1))
    fi
  done < <(printf '%s' "$items_json" | json_list_unscanned_images)

  printf 'OCR indexed %d of %d unscanned images\n' "$indexed" "$scanned"
}

if [ "${1:-}" = "--backfill" ]; then
  run_backfill "${2:-}"
  exit 0
fi

EVENT_JSON="$(cat)"
[ -z "$EVENT_JSON" ] && exit 0

EVENT_LINE="$(printf '%s' "$EVENT_JSON" | json_extract_event)"
IFS=$'\x1f' read -r EVENT_TYPE ITEM_ID ATT_ID <<< "$EVENT_LINE"

if [ -n "$EVENT_TYPE" ] && [ "$EVENT_TYPE" != "attachment.ready" ]; then
  exit 0
fi
if [ -z "$ITEM_ID" ] || [ -z "$ATT_ID" ]; then
  exit 0
fi

ITEM_JSON="$(api_curl "$WZYRM_URL/api/v1/items/$ITEM_ID")"
META="$(printf '%s' "$ITEM_JSON" | json_find_attachment "$ATT_ID")"
[ -z "$META" ] && exit 0

IFS=$'\x1f' read -r KIND MIME_TYPE CONTENT_URL TEXT_LEN <<< "$META"

if [ "$KIND" != "image" ]; then
  exit 0
fi
case "$(printf '%s' "$MIME_TYPE" | tr '[:upper:]' '[:lower:]')" in
  *svg*) exit 0 ;;
esac
if [ "$WZYRM_OCR_FORCE" != "1" ] && [ "${TEXT_LEN:-0}" -gt 0 ]; then
  exit 0
fi

ocr_and_patch "$ATT_ID" "$CONTENT_URL" || true
