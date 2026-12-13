# Apple Vision OCR Plugin (macOS)

Opt-in on-device OCR for `wzyrm` screenshots and images using macOS Vision (`VNRecognizeTextRequest`). Zero AI model downloads (0 MB), fully offline.

## Install

```bash
./install.sh
```

Compiles `ocr.swift` (when `swiftc` is available) and installs into `~/.wzyrm/plugins/apple-vision-ocr` (override base data dir with `WZYRM_DATA_DIR`, or pass `--symlink` for development). Restart `wzyrmd` to load the plugin.

## How It Works

1. `wzyrmd` emits `attachment.ready` to `run.sh` on `stdin`.
2. `run.sh` fetches item metadata, skips non-images, downloads the image from `WZYRM_URL` (default `http://127.0.0.1:7433`, optional `WZYRM_TOKEN`), and runs `ocr` (or `swift ocr.swift`).
3. Recognized text is sent back via `PATCH /api/v1/attachments/{id}/text`, making screenshots searchable in `Cmd+K` (SQLite FTS5).

## Manual & Backfill Usage

```bash
# Run OCR directly on a local image
./ocr /path/to/screenshot.png

# Backfill unscanned images across all channels (or one channel slug)
./run.sh --backfill
./run.sh --backfill dev-inspo
```
