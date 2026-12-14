# wzyrm Browser Extension (Optional)

Zero-build Manifest V3 companion clipper for `wzyrm`. Works in Chrome, Arc, Brave, Edge, and Firefox. Completely optional—`wzyrm` works without it.

## Load Unpacked (3 Steps)

1. Open your browser's extension page (`chrome://extensions`, `arc://extensions`, `brave://extensions`, or `edge://extensions`) and enable **Developer mode**.
2. Click **Load unpacked** and select `extensions/browser/`.
3. Click the **wzyrm** toolbar icon. It connects automatically to `http://127.0.0.1:7433` (or open the gear icon to set a Tailscale URL like `https://<host>.ts.net` and an optional scoped API token).

**Firefox:** open `about:debugging#/runtime/this-firefox` → **Load Temporary Add-on...** → select `extensions/browser/manifest.json`.

## Modes

- **Save:** Save the active tab URL, title, note, and inline `#tags` to any channel (default `#general`).
- **Images:** Discover images on the page (`<img>`, `<picture>`, high-res `srcset`, CSS `background-image`), filter by size and format, multi-select thumbnails, and upload together in one multi-image item with the source URL attached.
- **Snap:** Hover any DOM element on the page (`Up`/`Down` to walk parent/child, `Esc` to cancel) and click to capture a cropped Retina-accurate PNG straight to your chosen channel.
- **Tabs:** Dump open web tabs from the current window or across all windows into a single Tab Dump card, keeping pinned tabs open by default and closing tabs only after `wzyrmd` confirms persistence.
- **Context Menu:** Right-click any page, link, image, or text selection to save directly to `#general`. If a clip fails, reopen the popup and click **Retry**. Pending clips stay local to this browser and the original hub.

## Verify

```bash
node test/manifest.test.mjs
```
