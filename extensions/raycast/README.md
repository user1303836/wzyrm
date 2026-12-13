# wzyrm Raycast Extension

Native Raycast companion for your self-hosted `wzyrm` hub (`Search wzyrm`, `Browse Media`, and `Quick Capture`).

## Commands

- **Search wzyrm** — Live search (`GET /api/v1/search?q=...`) across notes, links, files, and OCR screenshot text with channel filters, detail previews (`Cmd+D`), and 1-keystroke Copy / Open / Download actions.
- **Browse Media** — Visual 4-column media grid (`lens=media`) across all channels with channel filtering, OCR/filename filtering, Quick Look (`Cmd+Y`), Open, and Copy URL.
- **Quick Capture** — Fast capture form defaulting to `#_` with automatic clipboard pre-fill, optional link/tags/pin, posting straight to `POST /api/v1/channels/{slug}/items`.

## Setup

1. Install dependencies:
   ```bash
   cd extensions/raycast && npm install
   ```
2. Import this folder in Raycast via **Import Extension** (or run `npm run dev`).
3. Set **Hub URL** (default `http://127.0.0.1:7433`, or your Tailscale `https://<host>.ts.net` URL) and optional **API Token** in extension preferences.
