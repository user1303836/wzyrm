# wzyrm Browser Extension (Optional)

Zero-build Manifest V3 companion clipper for `wzyrm`. Works in Chrome, Arc, Brave, Edge, and Firefox. Completely optional—`wzyrm` works without it.

## Load Unpacked (3 Steps)

1. Open your browser's extension page (`chrome://extensions`, `arc://extensions`, `brave://extensions`, or `edge://extensions`) and enable **Developer mode**.
2. Click **Load unpacked** and select `extensions/browser/`.
3. Click the **wzyrm** toolbar icon. It connects automatically to `http://127.0.0.1:7433` (or open the gear icon to set a Tailscale URL like `https://<host>.ts.net` and an optional scoped API token).

When you change the hub address, the extension clears the previous token and channel. Enter a token for the new hub if it needs one. Tokens stay in this browser.

**Firefox:** open `about:debugging#/runtime/this-firefox` → **Load Temporary Add-on...** → select `extensions/browser/manifest.json`.

## Modes

The popup remembers the last permanent channel on this device. Temporary channels apply to one session. If all channels expire, choose one explicitly. A clip queued while channels are unavailable resolves the default when you reconnect. With a write-only token, the extension cannot list channels and uses `#general`.

- **Save** captures the active page, title, note and inline `#tags`. **Already saved** shows the most recent match. Hover over the time for the exact date, cycle through earlier saves or choose **Open in wzyrm** to jump to the post. You can still add a new note and save again.
- **Images:** Discover images on the page (`<img>`, `<picture>`, high-res `srcset`, CSS `background-image`), filter by size and format, multi-select thumbnails, and upload together in one multi-image item with the source URL attached.
- **Snap:** Hover any DOM element on the page (`Up`/`Down` to walk parent/child, `Esc` to cancel) and click to capture a cropped Retina-accurate PNG straight to your chosen channel.
- **Tabs** saves a window or all windows to one Tab Dump. Pinned tabs stay open by default. The extension waits for the hub to confirm the save before closing tabs. **Reopen missing** checks all windows in this browser and opens just the missing pages from this browser’s last dump in a new window.
- **Context Menu** saves a page, link, image or text selection to `#general` or the first permanent channel if `#general` was renamed or expires. If a clip fails, reopen the popup and click **Retry**. Pending clips stay local to this browser and the original hub.

## Page checks

After you configure a hub, activating a tab or finishing navigation sends the active web address to that hub to check for earlier saves. The toolbar shows `1` for a match. Private tabs, browser pages, addresses containing credentials and the hub itself are excluded. The lookup omits fragments and common tracking parameters. Other query parameters are sent to your hub.

The worker keeps up to 64 results in memory for 30 seconds and clears them on save or connection changes. The popup can also check the local hub when you open it. A scoped token needs read access to see matches. The extension stores only the most recent dump’s hub and item ID for resume.

## Verify

```bash
node --test test/*.test.mjs
```
