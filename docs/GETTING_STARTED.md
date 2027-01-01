# Getting Started with wzyrm

This guide walks through setting up `wzyrm` on your computer, connecting your phone and other devices, capturing from anywhere, dragging files and audio slices straight into apps like Figma or Ableton Live, and choosing optional extensions or backups. No networking background required.

---

## How wzyrm Works (The 20-Second Version)

Pick **one** computer to be your **hub**—a Mac Mini, a home desktop, or the laptop you already use every day. All of your notes, archived articles, photos, audio bounces, and videos live safely on that computer under `~/.wzyrm/`.

Every other device you own—another computer, an Android phone, or an iPhone—connects straight to your hub over your private Tailscale network. Nothing is uploaded to a third-party cloud, and your media is never compressed.

---

## 1. Set Up the Desktop App & Daily Capture

The native desktop app wraps `wzyrm` in a lightweight macOS/Windows window, starts your local hub automatically, sits quietly in your menu bar / system tray, and unlocks native multi-file drag-out, Quick Capture, and always-on-top Float windows.

### First Launch

1. [Install on a Mac](#mac-first-launch) or [download the desktop installer](https://wzyrm.com/#download) for Windows or Linux. The desktop app includes the hub.
2. Open **wzyrm**. Your local library starts automatically and opens to **`#general`**. If you already have a library, choose **Connect an existing library** or **Restore from backup** below the welcome message.
3. Drop a screenshot, paste a link, or write a note. Press `Enter` to save.
4. Try the Quick Find shortcut shown beside your first save. Drag the result into another app or press `Cmd/Ctrl+C` to copy it. You can also open **Quick Find** from the sidebar.

Add inline `#tags` whenever you like. For temporary saves, use **`#_`** (Scratchpad). Choose **Keep** beside the 14-day expiry to keep a drop permanently, or move it to a permanent channel.

Prefer building from source? Run `make build-desktop` or `make dev-desktop`. For browser-only mode, run `make build && ./bin/wzyrmd` and open [http://127.0.0.1:7433](http://127.0.0.1:7433).

### Mac first launch

On macOS 13 or later, open **Terminal** from Spotlight, paste this line and press **Return**.

```sh
curl -fsSL https://github.com/user1303836/wzyrm/releases/latest/download/install.sh | sh
```

Open **wzyrm** from the Applications folder shown in Terminal. [View the script](https://github.com/user1303836/wzyrm/blob/main/install.sh).

Already downloaded a `.dmg` from [GitHub Releases](https://github.com/user1303836/wzyrm/releases/latest)? Open it and drag **wzyrm** to **Applications**. If macOS reports damage or malware, stop.

### Updates

Open **Settings → General → Updates** or choose **Check for Updates…** from the desktop tray. By default, this device checks GitHub every 12 hours. You can turn that off or hide the reminder for one release.

On macOS, Windows or Linux AppImage, save staged files and finish recordings before choosing **Download & Install** and **Install & Restart**. This updates the desktop app and its bundled hub. A separate hub stays running.

If the status strip says **Older hub**, click it to see both versions. Audio and Files still work with older hubs, though large libraries may take longer to load. Update and restart wzyrm on the computer hosting your library. If you run `wzyrmd` as a separate service, update and restart that service.

The browser checks the connected hub version. Open the release page to update it, or copy the Docker Compose command for a NAS. For a Linux `.deb` installation, use your package manager or download the new package.

### Save without leaving your place

Use the channel name beside **Save** to send one capture elsewhere. Type to filter the list, use the arrow keys to choose a channel, and press `Enter`. Press `Esc` to cancel. In a reply thread, **Reply** keeps your message in that thread.

Global views like Media and Audio, Quick Capture, Dock drops and PWA shares default to `#general` when it exists and has no expiry. Otherwise they use the first permanent channel on the hub. If none exists, choose a destination in the app.

Each channel and thread keeps its own text draft on this device. Renaming a channel keeps the draft together. If the destination disappears, choose another channel. Files you add stay in the window until you press **Save**. Switching apps or channels while recording stops the memo and keeps the audio in the original draft.

Paste screenshots one after another. Drag the previews into order or focus a preview and press `Alt/Option` with the left or right arrow. **One post** keeps them together. **Split** saves each file separately in order, with your note on the first post and your `#tags` on every post.

To skip the composer, drop files directly onto a sidebar channel. Or hold `Option` on Mac or `Alt` on Windows and Linux while dragging files over the window. Drop on a channel in the palette. If a save is outside the current view, choose **Show** beside **Saved to #general** or the other destination. **Back** returns to the previous view and filters.

### Format a note or save code

When writing a new post, use `Shift+Enter` for a new line. Press `Enter` to save, even inside a code block.

**Edit a saved message** with the pencil or **More → Edit message**. You can also press `E` on a focused post, or press the up arrow in an empty composer to edit the latest post in that channel or thread. Choose **Expand** (`Cmd/Ctrl+Shift+Enter`) for more space and **Preview** to check Markdown.

While editing, `Enter` adds a new line. Only **Save** or `Cmd/Ctrl+Enter` sends the changes. Press `Esc` to leave an inline edit unfinished. Look for **Unsaved edit** on the post, in Quick Find or in the bottom status strip to resume. **Discard** has an **Undo** action.

Drafts stay on this device. If a save fails, choose **Retry save**. If another device changes the post, compare the latest text with your draft and choose **Use latest** or **Save my version**. If the post is deleted, **Copy text** lets you keep your writing. Copy any edit marked **In memory only** before closing the app.

````text
# Delay settings #mixing
> Keep the first repeat **quiet**.
- [x] Print the dry track
- [ ] Check `feedback` in mono
```py
def delay_ms(bpm):
    return 60_000 / bpm
```
````

Use a space after `#` for a heading. Keep `#mixing` together to make a tag. Start a line with `>>> ` to quote the rest of the note. Wrap text in `||` on both sides to hide a spoiler until you click it. Anyone with the original text, including a share recipient, can read it.

Use three backticks or tildes on their own lines around code. Add a language such as `py`, `ts` or `sql` after the opening marks for highlighting. **Copy** on the block copies just the code. Quick Find searches it, and links and tags inside code stay literal.

### Global Quick Capture, Dock Drop & Double-Copy (Desktop)

- **Global Quick-Capture (`Cmd/Ctrl+Shift+Space`)** opens a compact capture bar from any app. Press `Cmd/Ctrl+J` or `Tab` in an empty box to find a channel. Outside the text fields, `Alt/Option+Up/Down` cycles through channels. Paste or type, then press `Enter` to save and dismiss or `Esc` to cancel. Customize shortcuts in **Settings → Hotkeys**.
  If the save fails, correct the draft and choose **Retry**. If you have already started a new capture, the previous one stays separate in **Transfers**. When local storage is unavailable, keep the window open and choose **Resume previous capture** after saving your new draft.
- Drag files onto the **wzyrm Dock icon** on macOS to save them in the default permanent channel.
- **Double-Copy Silent Stash** is off by default. Enable it in the tray or **Settings → General**. Press `Cmd+C` on Mac or `Ctrl+C` on Windows twice quickly to save text, a link, or an image to Scratchpad. On Linux, use Quick Capture instead.

### Automatic Media Downloads & Readable Articles

- **Media auto-download** supports 36 sources. Paste a link to save media as attachments. The default limit is 500 MB per file. Use **Settings → General → Auto-download Media Links** to search or expand a group. You can switch a single source, a group or all sources on or off. With a filter active, bulk changes apply only to matches.
- **Video, music and social posts** include X/Twitter, YouTube, Instagram, TikTok, SoundCloud, Bandcamp, Pinterest, Reddit, Bluesky, Vimeo, Twitch Clips, Streamable, Bilibili, Medal.tv and public Facebook videos and Reels. Some need the optional media downloader. YouTube captions are searchable. Public and unlisted Mastodon posts can include photos, video and audio when the instance allows anonymous access.
- **Instagram** saves public photos and videos in slide order, even if you paste a link to the middle of a carousel. Photos work without the optional video downloader. If a slide fails, **Retry** keeps the files already saved and fills in the gaps. Instagram may limit public access to a preview or require sign-in.
- **Papers** from arXiv, OpenReview and Hugging Face Papers include a PDF and available details such as authors, abstract and version or venue. OpenReview can include excerpts from public reviews. Hugging Face adds the current vote count and related links.
- **Google Drive and Dropbox** support individual, publicly downloadable files. Paste a file share link. If a site requires a login or blocks downloading, the original link stays in your stash.
- **Direct file links** work on public sites, including download links without a filename. The hub checks the file type and size before saving images, audio, video, PDFs, EPUBs, MIDI, Photoshop files and fonts. Use the separate **Direct file links** switch in Settings or set `auto_download_direct_files = false` under `[media]` on the hub. A matching platform’s own switch takes priority.
- **Public media** saves ordered Imgur albums, Internet Archive books and recordings, and individual Apple Podcasts episodes with show notes and artwork. Paste a Discord attachment URL while it is valid. Kick clips and replays can expire.
- **Creative projects** can include ordered files from Cosmos, Behance, ArtStation, Flickr or Tumblr. Public access varies. A partial collection shows what was available. For longer Flickr albums, set `WZYRM_FLICKR_API_KEY` on the hub or `flickr_api_key` under `[media]`. Public photos work without a key.
- **Wikimedia Commons** saves the original file with its attribution. Public Substack articles can include episode audio or video. BandLab links save the shared recording.
- **Freesound** saves the public audio preview, creator and license. For optional API access set `WZYRM_FREESOUND_TOKEN` on the hub or `freesound_token` under `[media]`. No key is required for public previews.
- **Are.na blocks** save the image, original attachment, readable note, or linked page preview directly on the post. For a link saved before this feature was available, right-click the post and choose **Archive Are.na Link**.
- **Are.na channels** appear as a single collection. Choose **Open**, filter by type or search inside the collection, and press **Space** to preview a block. Drag one or more files out, add them to the Shelf, or choose **Move to…** to take them out of the collection. Quick Find also finds individual blocks by title, text, source URL, and filename.
- The hub saves up to 200 blocks per channel. Nested channels stay links. **Retry** fills in missing downloads and preserves blocks you already moved out. If Are.na lists more blocks than it returns, the card shows how many were available.
- Public and closed Are.na channels work without a token or `yt-dlp`. For private content, set `WZYRM_ARENA_TOKEN` on the hub or put `arena_token` under `[media]` in its `config.toml`. Restart the hub and retry the post. The environment variable takes precedence.
- **Reading saved articles.** When a page makes its text available, your hub saves a searchable copy. Choose **Expand** to read it in the stream or **Read** to open Reader. **Copy text** keeps paragraphs and lists. Reader also offers **Copy Markdown** when available. Use `Cmd/Ctrl+K` to find a passage offline.

---

## 2. Add Your Phone & Other Computers (Tailscale, Local Wi-Fi & 6-Digit Pairing)

1. On the computer with your library, open **Add a device** in the sidebar.
   - **Anywhere** uses Tailscale over HTTPS. Connect the other device to the same Tailscale network. On the library computer, use the installed Tailscale app or sign in through wzyrm. With the built-in option, seeing just **wzyrm** and your phone on the network is normal.
   - **At home or in the studio** turns on Local Wi-Fi. Both devices need the same trusted network. This connection requires approval and uses unencrypted HTTP. A second desktop can switch to Tailscale automatically if it can reach the same library there. Browser sessions stay at the address you opened. Choose **Turn off** in **Add a device** to stop Local Wi-Fi.
2. Connect your other device:
   - **Second computer** — Open **wzyrm** and choose **Connect Existing Hub**. Your hub appears automatically under **Available hubs** over Tailscale or Local Wi-Fi—click **Connect** without copying any links. You can also enter the short hub address and 6-digit code shown under **Another Mac or PC**, open the address in a browser to request access, or paste a pairing link as a fallback. Select **Bring local items along** before connecting if you want to copy existing saves.
   - **Phone or tablet** — Scan the QR code with your camera. On Android, choose **Pair in Android app** to use the [installed app](https://github.com/user1303836/wzyrm/releases/latest) and its share sheet. Choose **Continue in browser** for a browser shortcut, then use **Add to Home Screen** after pairing.
3. Check that the six digits match, then click **Approve** on your hub computer. Leave the other device open until it finishes connecting. If a code expires or you change networks, get a fresh code.
4. Share a photo from your phone. The first save appears right in the pairing window. Drag it into another app or click **Show**.

**On Android**, the browser and installed app pair separately. If your browser already opens the library or doesn’t offer to open the app, paste a fresh pairing link in **Hub Settings** in the app or choose **Nearby on this Wi-Fi**. Reopen the same app or browser shortcut after approval. If the hub is asleep or the network drops, let it reconnect.

**On iPhone**, open the Anywhere link in Safari and finish pairing before choosing **Share → Add to Home Screen**. [iOS 17.2 and later](https://webkit.org/blog/14787/webkit-features-in-safari-17-2/#login-cookies) copy login cookies when you add the app. If an existing Home Screen app asks you to connect again, tap **Request access** there and compare the codes.

**If Anywhere needs help**, follow the prompt to enable **MagicDNS** and **HTTPS Certificates** in [Tailscale DNS settings](https://login.tailscale.com/admin/dns), then choose **Try again**. The first certificate can take a moment. If Tailscale reports connection trouble, check both devices are online and whether [another VPN](https://tailscale.com/docs/reference/faq/other-vpns) is interfering. If you already know the full HTTPS address of your library, you can open it with `/pair` at the end and tap **Request access**.

Keep the library computer awake and online. **Keep running in background** lets you close its window. Quitting wzyrm or putting the computer to sleep pauses access. In **Settings → Devices**, you can rename a device, remove its access or enable **Launch at login**.

---

### Browse on a phone

Swipe right across a channel to open the sidebar. Swipe left on the sidebar or its backdrop to close it. You can start in the middle of the feed, clear of the phone’s Back gesture. Use the view button beside Search to switch layouts.

To pick photos, touch and hold one and choose **Select**. Tap the checkboxes to add or remove files. **More** → **Select files** picks a whole group.

### Send something between devices

For later saves, use the arrival above the status strip to drag, copy, keep on the Shelf or **Show** the post. A dot on **Devices** in the sidebar signals a new save from another device. Choose **Devices** to open **From devices**, or open Quick Find with an empty search.

- **Paste on your computer.** In Android’s share sheet, turn on **Copy to computer clipboard** for this share. For an existing file or note, choose **Send to other devices' clipboard** from its menu. Paste after the receiving computer confirms the copy. Ordinary saves leave the clipboard alone.
- **Receiving** is on by default for paired devices and the hub computer. Change **Accept clipboard handoffs from my paired devices** in **Settings → General** on each receiver. Keep the receiving app connected. Reopening it won’t replace the clipboard with an old request. Browsers may require a tap on **Copy**.
- **Quick Save on Share** in Android Hub Settings skips the share sheet and queues new shares in your last channel, initially #general. Leave it off to pick a channel, add notes or request a clipboard copy.

## 3. Check Health with `wzyrm setup` and `wzyrm doctor`

Run `./bin/wzyrm doctor` anytime (add `--json` for scripts) to check `data_dir`, `storage`, `hub`, `ffmpeg`, `ytdlp`, `tailscale`, and `tailscale_serve` with plain-English pass/warn/fail fix hints.

If a waveform or video preview is missing, choose **Enable** in the player or under **Settings → General → Audio & video tools**. The hub owner can install these tools for every connected device. Your selection stays in place, exports work immediately, and existing previews fill in automatically. Choose **Later** to keep using the originals.

The hub detects existing tools. You can also install or update the optional media downloader from **Settings → General** or with `./bin/wzyrm setup --install-ytdlp`. For manual installation, run the appropriate command on the hub computer and restart the hub.

| Platform | `ffmpeg` (waveforms, audio slices, video thumbs/sprites) | `yt-dlp` (multi-platform video/audio & YouTube captions) |
| :--- | :--- | :--- |
| **macOS (Homebrew)** | `brew install ffmpeg` | `brew install yt-dlp` |
| **Windows (winget)** | `winget install Gyan.FFmpeg` | `winget install yt-dlp.yt-dlp` |
| **Linux (Debian/Ubuntu)** | `sudo apt install ffmpeg` | `pipx install yt-dlp` |

### CLI and agents

Run these from a source checkout after `make build`, with your hub running. For the standalone CLI, replace `./bin/wzyrm` with `wzyrm`. Use your own channel and thread names.

```sh
./bin/wzyrm post general --file ./bass_v3.wav --tag dsp "acid bassline bounce"
./bin/wzyrm --json search "type:image,link after:7d"
./bin/wzyrm --json thread ls visual
./bin/wzyrm --json ls visual --thread Website-redesign --paths
./bin/wzyrm watch --channel general
./bin/wzyrm export ./obsidian-export
./bin/wzyrm import discord --file ./discord-export.json --dry-run
./bin/wzyrm import ls
./bin/wzyrm mcp
```

`ls` accepts a thread ID or a case-insensitive standalone title. An MCP client can call `get_channel_items` with `{"channel":"visual","thread":"Website-redesign","include_paths":true}`. Each file includes its original name and a `content_url` relative to the hub. With `--paths` or `include_paths`, files on the hub computer also include `local_path`. Treat those paths as read-only.

- `setup --json` prints its report and exits with an error if a requested `--enable-serve` or `--install-ytdlp` action fails.
- `watch` streams new events. Pass `--since 0` to replay all retained events or `--since N` to resume after sequence N.
- `post --file` verifies chunk offsets and the final SHA-256 checksum. If the file changes during upload, save it and retry.
- `get <item-id> --download <dir>` keeps existing files and adds a suffix to duplicate names. `export` lists unavailable attachments in the Markdown, continues, then exits with an error if any downloads failed. Use regular directories and files inside the export folder. The CLI refuses symbolic links there.
- `import discord` imports from `--file` (uploaded in chunks), `--local-path` (zero-copy on the local hub, with optional `--media-dir`), a private Bot token (`--bot-token-env` or `--bot-token-stdin`), or a temporary user token (`--user-token-env` or `--user-token-stdin`), plus optional `--refresh-bot-token-env` / `--refresh-bot-token-stdin` for expired archive CDN links, `--dry-run`, and `--json`. Passing tokens directly as command-line arguments is rejected. Manage batches with `wzyrm import ls|status|pause|resume|cancel|rollback`.

---

## 4. Finding Fast, Creative Drag-Out & Themes

### Quick Find, Date Filtering, Inspector & Pinned Drawer

From any desktop app, press **Cmd/Ctrl+Shift+K** or choose **Quick Find** in the tray. Inside wzyrm, **Cmd/Ctrl+K** searches everywhere and **Cmd/Ctrl+F** starts in the current channel. Change the desktop shortcuts under **Settings → Hotkeys**.

1. Browse recent saves or type what you remember. Try `images yesterday`, `wav last week`, `youtube synth`, `screenshots from phone`, `videos over 10 minutes` or `blue portrait`. Click a filter to change it, use its close button to remove it, or choose **Search literally** to keep the words. Backspace at the start of the input removes the last filter.
2. Select a thumbnail under the preview to choose a particular file. With focus on a Quick Find button, **Alt/Option+Left/Right** cycles through files. In the search field, those keys stay available for text editing. A matching filename or extension selects that file automatically.
3. Drag it into another app, press **Cmd/Ctrl+C** to copy, **Cmd/Ctrl+D** to save, or **Cmd/Ctrl+J** for more actions. **Enter** follows the highlighted match to the note, Reader passage, recognized text in an image or time in a video when available. **Esc** dismisses the window.

Quick Find shows how many matches are in your library. Choose **Show more results** or press **Cmd/Ctrl+Enter** to add the next 40 and keep your place.

Choose **Images** for orientation and screenshot filters. Pick a swatch from the results or Inspector to find that color. Right-click an Inspector swatch to copy its hex value. Drop a reference image into Quick Find or choose **More like this** on a saved image to check for exact copies and visually similar images. A dropped reference goes to your hub for comparison without creating a post.

Desktop copy puts image pixels or files on the clipboard. Linux uses `wl-copy` or `xclip`. Browsers copy a single image when allowed; selecting multiple files or a non-image file copies hub links that require hub access. Sharing a selected file keeps its siblings and the post note private by default. Check the recipient preview and choose **Include post note** to send the text with that file.
- **Typed filters** also work alongside words and quoted phrases. Try `in:#inspo`, `tag:dsp`, `ext:xrns`, `after:7d`, `domain:stripe.press`, `pinned:true`, `device:s25`, `color:#255bbf`, `orient:portrait`, `is:screenshot` or `duration:>10m`.
- **Saved around this time** is available on a post or file’s right-click menu, in Inspector, and in Quick Find under **Cmd/Ctrl+J**. The timeline starts one hour before and after that save across all channels. Choose **±15m**, **±1h**, **±1d**, or **±1w** to adjust the window. Use the arrow keys to browse, **Space** to preview, or **Enter** to jump. Drag files out or add a post to your shelf. From Quick Find, **Esc** returns to your results.
- **Media** opens in Grid. Choose **Square** or **Justified** for natural proportions. Adjust thumbnail size and spacing. With **Group by date** on, click a date to fold the day or use the right edge to jump between dates. Turn it off for one continuous sheet. Navigate with the arrows, preview with Space and toggle selection with `X` or Shift+Space. Hold Shift while using the arrows or dragging across photos to extend your selection. Drag from a gap to start a new selection.
- **Stack similar** groups images on the loaded sheet. With **Group by date** on, each day keeps its own stacks. Turn it off to check across dates. Click a stack or press `Enter` to see every image, **Compare** versions or **Select all**. **Collapse stack** keeps your picks. Press `Space` to preview the cover. Checking or dragging an unselected cover acts on that file alone. Stream always shows every original.
- **Files** includes standalone photos, videos and audio. Use **Filter** to choose All, Images, Video, Audio, Documents or Other. In List, search by filename, click a heading to sort, or choose an extension. Counts and sorting cover the whole matching library. Click a row for an inline preview. Hold Space over an image or video to peek, or tap Space to open it in Lightbox. Double-click or press Enter for Inspector. Shift-click to select a range, then drag any selected row to take the group.
- **Audio** searches filenames, notes, tags, channels and sample metadata. Narrow the list by BPM, key or channel. In both Files and Audio, scroll down or choose **Load more** to continue.
- **Filter** searches the entire archive in Stream, Grid and List. Choose an item type or **Filter by date**. Remove individual chips or choose **Clear**. Scroll for older saves. Jumping from Quick Find shows the posts on both sides of the match. **Jump to latest** returns to the newest saves.
- **Save view** keeps your current search and layout in the sidebar. Find it in **Filter** or next to the active filters. You can also choose **Pin view** in Quick Find. A saved view reopens in Stream, Grid or List with its thumbnail settings, grouping, stacks and sorting. Changing the layout inside a saved view leaves your library defaults alone.
- **Quiet Mode** hides the sidebar, header, composer and status strip. Use the right rail, **More** or `Cmd/Ctrl+Shift+.`. Press Escape after closing any preview, repeat the shortcut or move to the top-right corner and choose **Exit Quiet Mode**. The previous sidebar and scroll position return.
- **Personalize the sidebar.** Choose **Configure lenses** beside the wordmark to move or hide lenses. Right-click a channel or saved view and choose **Add to Favorites**. Drag the sidebar edge to resize it or double-click to reset. Drag a channel row within or between categories, or focus it and press **Alt/Option + Up/Down**. Drop on **Channels** to move it out of a category. Channel order and folded categories sync across devices. Scratchpad stays in its own spot.
- **Make room with icons.** On desktop, drag the sidebar edge left past the stop or choose **Configure lenses** → **Compact icon rail**. Hover or focus an icon to see its name. Choose **Expand sidebar** at the top, drag right or double-click the edge to return to your previous width. With the edge focused, press Left at minimum width to switch to icons and Right to expand. Each library remembers your layout, lenses and favorites on this device, even when you hide the sidebar with `Cmd/Ctrl+\`.
- **Show or hide threads.** Click the arrow beside a channel or right-click its icon in the compact rail. With the channel focused, press **Left** to collapse or **Right** to expand. This device remembers the choice for each library. Opening a thread reveals it. You can fold it away again and the channel stays highlighted.
- **Post actions.** Hover for Copy, Pin, More and the move handle. Use **More** or right-click for Reply, Edit tags, sharing and other actions. **Archive** moves a post to the permanent `#archive` channel, creating it on first use. Choose **Undo** to move it back.
- Choose **Remove this file** for one attachment. Moving, pinning, archiving and deleting the entire post affect all its files. Use **Undo** or `Cmd/Ctrl+Z` outside a text field. You can also **Restore** a post or file from **Recently Deleted** at the bottom of the sidebar. Only **Delete permanently** and **Empty Trash** are final.
- **Saved to #general** confirms the hub has your item. **Waiting to sync** means a copy is on this device and will retry when you reconnect. For **Couldn't save · Retry**, open **Transfers** from the status bar to retry or choose another channel. **Restore to composer** keeps the files on this device and pauses retries until you save again or discard. If you see a storage warning, keep the window open until the save succeeds.
- **File icons follow your library.** A desktop with the right app installed shares its file-type icon with the hub. Other devices use that icon or show the extension when none is available.
- **Metadata Inspector.** Click a non-media file, press `i`, or choose **Inspect** from the post menu to see file details, colors, location and extension filters. While Inspector is open, click a post, Grid tile or file row, or open a Quick Find result to follow that item. In Grid, double-click a tile or choose **Preview** to open it. Hold **Space** for a quick look.
- **Workspace tools.** Hover over the right rail for tool names and shortcuts. In a narrow window, open **More** in the header. **Pinned items** (`Cmd/Ctrl+Shift+P`) opens the channel’s pins.
- **Quick Look.** In Stream, Grid or Files, focus or point at an attachment. Hold `Space` to peek and release to dismiss, or tap to keep the preview open. Space opens a focused archived article in Reader. In **Audio**, press `↑`/`↓` to audition tracks. Use `Cmd/Ctrl` + `+`/`-`/`0` to adjust the desktop UI scale.
- **Custom Shortcuts:** Press `?` or open **Settings -> Hotkeys** (`Cmd/Ctrl+,`) to rebind any shortcut.

### Lightbox shortcuts
- On a phone, swipe left across a photo or video for the next file and right for the previous one. Pinch to zoom an image, then drag to pan. Tap **Fit** to resume browsing.
- Use `←` and `→` to browse and `X` to pick files. Your selection is ready to tag, drag or keep on the Shelf when you close the preview. Toggle the filmstrip with `F`.
- Double-click to switch between Fit and actual size (200% for small images). Pinch or use `+` and `-` to zoom. Drag or scroll to pan. Press `1` for 100% or `0` for Fit.
- Choose **Compare** or Shift-click a thumbnail. Pick another thumbnail to change B, press `S` to swap, or hold `\` to see B over A. Zoom and pan follow either image. Opening one of two selected images starts in Compare.
- Check transparency against the four background swatches. Press `E` or hold Alt/Option, then click a pixel to copy its hex color.
- Press `Cmd/Ctrl+C` to copy an image. Press `C` and draw a crop to copy just that region or use **Drag Crop** to take the PNG straight into another app.

### Dragging Files, Audio Slices & Floating References (Desktop App)
- **Gather on the Shelf.** Select files in Grid, focus a post in Stream or open a file in Lightbox and press `Shift+S`. Change this shortcut in **Keyboard Shortcuts**. In Quick Find, use **Shelf** or `Cmd/Ctrl+Shift+S`. You can also drag a file or a post’s move handle onto the Shelf, even when it’s empty. The small stack icon on a post or file shows it’s already there. Each library has its own Shelf on this device.
- **Browse and pick.** Choose **Browse** for a grid or list. Search, filter by type or sort by name, type or channel. Use the arrows to move, `Space` to preview and `Esc` to go back. Click a channel name to reveal the original. Check a tile or press `X` to select it. Extend the selection with Shift and the arrows. Actions use your selection first, then the filtered results.
- **Arrange or remove.** In Added order, drag within the Shelf or use Alt/Option and the arrows to reorder. Press Delete or Backspace to remove. Use **Shelf actions** to clear everything or remove duplicate files. **Undo** or `Cmd/Ctrl+Z` brings removed entries back. After reloading, focus a tile and press `Cmd/Ctrl+Z`, or choose **Undo removal** from **Shelf actions**. After clearing, **Restore shelf** also stays available in the composer.
- **Carry or send.** Grab a tile or the count to drag into another app, even from the collapsed stack. Notes travel as text files. Drag to a sidebar destination or choose **Send** and pick a channel or thread. This posts one ordered collection that depends on the originals and leaves them in place. **Save as Reference** lets you add a note and choose a channel without automatic expiry. **Share** previews the recipient’s 24-hour link.
- **Detach or export.** In the desktop app, **Detach shelf** keeps the Shelf above other apps. Files dropped from your computer are saved to the indicated channel and added to the Shelf. **Export** creates a folder on desktop or a ZIP in the browser. Open `INDEX.md` for notes, links and unavailable files. The `files/` folder keeps both copies of a repeated filename. Audio loops and older clips that need rendering download separately. Are.na collections also offer **Export**.
- **Open a file in an editor.** Right-click a file or use Inspector. **Open original with…** edits a locally linked file in place. **Open copy with…** opens a working copy of a managed file or a remote linked file. Use **Save As** to keep edits outside the app cache.
- **Single or multi-file drag-out:** Grab any image, audio card, video, or project file directly—or select multiple items with hover checkboxes / `Cmd/Ctrl+Click` / `Shift+Click` and drag straight into Figma, Ableton Live, REAPER, or Finder/Explorer with miniaturized thumbnail/clump previews and exact original filenames. Use the **`⋮⋮`** move grip on any card to move items between channels cleanly.
- **Export part of a recording.** Hold `Shift` and drag across the waveform to select a loop. Drag **Drag Slice** onto a DAW track or use **Download trimmed slice** in a browser.
- **Trim a video.** Click the filename below a video and choose **Trim**. Drag either end of the filmstrip to see the cut frame, or drag the top edge to move the whole selection. Click the video or press `Space` to loop the cut. **Reset** restores the full timeline. Use **Drag Clip** to export the MP4 or **Save Clip** to post a separate, playable MP4 in the channel. If prompted, enable audio and video tools and save again. Your selection stays in place.
- **Fine-tune playback.** Drag across the filmstrip to seek. Press `J` or `L` to skip five seconds, `M` to mute, and `,` or `.` to step while paused. `I` and `O` set the start and end at the playhead. With a handle focused, the arrow keys nudge it, `Shift` plus an arrow moves it one second, and `Home` or `End` takes it to its limit. `Esc` leaves Trim before closing the preview.
- **Use a saved clip.** Open the clip to play the cut or choose **From** to restore the selection on the original. **Undo** moves only the new clip to Recently Deleted. Earlier clips with a **Drag Clip** button still use the original file. To keep a separate MP4, choose **From** and then **Save Clip**.
- **Keep other selections.** **Save Loop** keeps a reference to the original audio. **Save Frame** and **Save Crop** create full-resolution PNGs. Select **From** to return to the source and restore the selection.
- **Video hover-scrub:** Hover left-to-right over video tiles in the **Media** grid to scrub smoothly across generated preview frames.
- **Always-on-top Float window:** Select 1–8 images in the desktop app and click **Float** on the selection bar to pin a borderless reference moodboard (with opacity slider and layout toggle) above Figma, Blender, or your editor.

### Built-In & Custom `.css` Themes
Open **Settings -> General** to choose between 5 built-in WCAG-AA themes (`Light`, `Paper`, `Mono`, `Dark`, `Charcoal`) or `System`.

* **Import with live preview:** Copy the Starter CSS, adjust any of the 153 public tokens (`--bg-*`, `--ink-*`, `--accent*`, `--wave-*`, `--sg-*`, `--radius-*`, `--font-*`) or `data-wzyrm-part` surface hooks, and click **Import `.css`**. wzyrm validates the file offline and opens an isolated preview (**Keep** / **Cancel**, with overwrite confirmation if replacing an existing slug) before saving. You can also **Export CSS** from any installed custom theme.
* **Storage & live reload:** Custom themes live as portable, zero-JavaScript `.css` files (max 512 KiB) in `<data_dir>/themes/<slug>.css` (default `~/.wzyrm/themes/`). Both API/UI imports and direct edits saved on disk are watched, revalidated, and live-reloaded across connected devices—broken intermediate editor saves are skipped safely.
* **Emergency recovery:** If a custom stylesheet hides controls or makes Settings hard to reach, choose **Open Without Custom Theme** from the desktop tray or open the web app with `?safe-theme=1`. Safe mode boots directly into Light so you can **Restore Previous Theme**, **Use Light on This Device**, or **Reset Theme on All Devices** without deleting any theme files.
* **CLI & validation workflow:** Manage themes from scripts or agents via `wzyrm theme ls|get|validate|install|apply|reset|rm`. From a source checkout, run `node ui/scripts/theme-check.mjs <theme.css> --json` for static offline policy and composited WCAG AA contrast checks, and `node ui/scripts/theme-preview.mjs <theme.css> --out ./theme-review` to render an isolated 8-view contact sheet (`contact-sheet.png`, `contrast.json`, `diagnostics.json`). See [docs/UI_DESIGN_GUIDE.md](./UI_DESIGN_GUIDE.md) and `ui/src/lib/theme-contract.json` for the complete contract.

---

## 5. Tab Dump, Discord Import, Auto-Routing, Watched Folders & 24h Share Links

### Tab Dump (Browser Extension & macOS Desktop)
Clear a cluttered browser window in one move without losing tabs:
- **Browser Extension (`Tabs` tab):** Click the toolbar icon -> **Tabs**, optionally uncheck tabs or toggle **Keep pinned tabs open** (on by default), and click **Dump & Close Tabs** or **Dump (Keep Open)**. Tabs are only closed after the hub confirms they are safely saved.
- **macOS desktop.** Choose **Dump browser tabs** from the right rail or **More** in a channel. Review the tabs and choose whether to close them after saving.
- **Triage Workspace:** Click any collapsed Tab Dump card in your feed to group tabs by **Chronological**, **Site**, **Tag**, or **Type** (Articles, Media, Links, App Tabs), drag tabs into sidebar channels, run **Auto-Extract (Rules)**, or reopen selected tabs in a fresh browser window.
- **Resume a session.** On macOS, choose **Reopen missing** in a Tab Dump or its menu to skip pages already open in the browsers wzyrm can read. In the extension, **Tabs** can resume its last dump across this browser’s windows. Use **Open all** in the web app. You may need to allow pop-ups for the hub.

### Local Auto-Tagging & Deterministic Routing Rules
- **Auto-Tagging:** Lightweight local tagging runs with zero models (capped at 2 tags by default; auto-tags have a dashed outline and can be dismissed in **Edit tags**). Configure or switch to existing-tags-only mode under **Settings -> General**.
- **Auto-Routing Rules:** Open **Settings -> Rules** to route drops automatically as they arrive—for example, sending any `.wav` dropped in `#_` straight to `#audio`, or tagging every `github.com` link with `#dev`.

### Save a channel’s files in a local folder

1. As the hub owner, right-click a channel in the sidebar and choose **Local folder…**. Scratchpad is excluded.
2. Choose **Browse…** on the hub’s desktop app. In a browser or on another device, enter the full path on the **hub computer**. Choose an existing writable folder outside wzyrm’s storage on a drive that supports hard links. Click **Bind folder**.
3. New attachments, including uploads from your phone, go straight there. A second `note.txt` becomes `note (2).txt`. Notes and captions stay in wzyrm. If the drive goes offline, reconnect it and choose **Retry** in **Transfers**.

Choose **Import existing files** to add up to 200 files in place. Repeat for large folders or later additions. This manual scan skips names starting with a dot, subfolders, symbolic links and files already linked in this channel.

**Unlink folder** returns future uploads to normal storage. Existing posts still use their original files. Renaming an attachment in wzyrm changes its display name. Deleting posts, emptying Trash or merging channels leaves your files on disk.

### Watched Local Folders (`[[watch]]`)
To automatically ingest screenshots or audio bounces from a local folder on your hub computer without duplicating disk space, add one or more `[[watch]]` blocks to `~/.wzyrm/config.toml` and restart `wzyrmd`:

```toml
[[watch]]
path = "~/Desktop/Screenshots"
channel = "inspo"
tags = ["screenshot"]
mode = "cow"           # "cow" (zero-copy APFS/Linux clone) or "linked" (external drive)
interval_seconds = 5
```

### Import from Discord
Bring existing channels, threads, links, and media from Discord into your library optionally under **Settings → Import**. All three modes are ready out of the box—no extra flags or environment variables needed:

- **Connect Your Server** *(Recommended)*: connect your own private Discord bot using the official Discord API (zero account risk). wzyrm verifies **Message Content Intent**, generates a server invite link (plus an optional private-thread invite), and supports fast search filters or an exhaustive channel scan. Discord bots cannot read personal Direct Messages.
- **Import Archive File** *(Offline)*: drop a `.json` or `.zip` export, pick an export folder with media, or point directly at a local file/folder on the hub computer without making an upload copy. Supports **DiscordChatExporter** JSON (with optional `--media` folders), **Discrub** JSON/ZIP, **Discord Official Data Package** ZIP, and **`second-skin`** JSON (`full-list`, `full-map`, `list`, `map`), including DMs. If an archive contains expired Discord attachment links (`?ex=`), you can optionally attach a Bot token to refresh server attachments.
- **Direct Account Session** *(Caution)*: pull live DMs, group chats, or servers you don’t administer with a temporary account token. Discord does not officially support using a personal account token this way and automating your account carries a suspension risk; wzyrm paces requests conservatively and keeps the token in memory only.

The five-step flow lets you pick **Source** → **Channels** (choose **Mirror structure**, **One channel**, or **Custom** destination, plus **What to include**—original timestamps, threads, local attachments, author names you can uncheck for clean solo-server cards, reply context, duplicate skipping, exhaustive scan, and opt-in link archiving, `yt-dlp`, routing rules, or a batch tag under **More options**) → **Filters** (date range, content types, authors, mentions, excluding bots, keywords, domains) → **Preview** (lazy-paginated matches with an inline inspector, `/` filter, and `Space` / `x` or `Shift`-range checkboxes to curate individual messages before importing) → **Import** (live progress with **Pause**, **Resume**, **Cancel**, and **Run in background**, tracked by a quiet pill in the bottom status strip).

Live tokens stay strictly in hub memory—never saved to SQLite, `config.toml`, or encrypted backups—so resuming an API import after a hub restart or idle timeout simply asks you to reconnect the token. Every finished, partial, cancelled, failed, or paused batch with imported items has a one-click **Undo** in **Settings → Import** that removes its imported items, attachments, and any empty channels or threads it created while leaving channels that contain other posts intact.

### Expiring 24h Read-Only Share Links
Choose **Share** on a post, selected files or the Shelf. Check who can open the link, when it expires and what the recipient will see. Keep the computer or server with your library online. If only this computer can open links, copy or export the selection, or choose **Add a device** to set up Wi-Fi or Tailscale.

**Snapshot** freezes the preview. Later edits and new attachments stay private. For selected files, **Include post note** adds just the text. **Include entire post and all files** adds the rest. Turn on **Update link when I edit this post** only if you want a live link. Older links remain live. Check or revoke them in **Settings → Tokens & Shares**.

Wi-Fi links work on your local network. Private Tailscale links require access to your Tailscale network. For public sharing, expose only `/s/` through Tailscale Funnel or a reverse proxy. Set `share_base_url` under `[server]` to the proxy origin, for example `https://share.example.org`. This setting alone does not open network access.

---

## 6. Optional Add-Ons (100% Optional)

`wzyrm` works completely standalone. Add only the companions you want:

### Browser Extension (Chrome, Arc, Brave, Edge, Firefox)
Zero build step—load directly from `extensions/browser/`:

1. Open `chrome://extensions` (`arc://extensions`, `brave://extensions`, or `edge://extensions`) and enable **Developer mode**.
2. Click **Load unpacked** and select `extensions/browser/`.
3. Click the **wzyrm** toolbar icon. It connects automatically to `http://127.0.0.1:7433` (click the gear icon to set a Tailscale URL and optional token). For Firefox, open `about:debugging#/runtime/this-firefox` -> **Load Temporary Add-on...** -> `extensions/browser/manifest.json`.

A **1** on the toolbar means the configured hub has a matching save. Open the popup to read the note, check tags, or jump to the post with **Open in wzyrm**. [How page checks work](../extensions/browser/README.md#page-checks)

The extension supports **Save Page**, **Images** (harvest & multi-select high-res images from any page into one drop), **Snap** (hover any DOM element and click for a Retina-cropped PNG), **Tabs** (safe Tab Dump), and right-click context menus.

### macOS Apple Vision OCR Plugin (0 MB On-Device)
Automatically extracts text from dropped screenshots using macOS `Vision` so captionless screenshots appear in `Cmd/Ctrl+K` search:

```bash
cd plugins/apple-vision-ocr && ./install.sh
```

Restart `wzyrmd` after installing. Backfill existing images anytime with `./run.sh --backfill` (or via the channel plugin action).

### Raycast Extension
Search items, browse the visual media grid, and quick-capture straight from Raycast:

```bash
cd extensions/raycast && npm install
```

Import `extensions/raycast/` in Raycast via **Import Extension** (or `npm run dev`) and confirm your **Hub URL** preference (default `http://127.0.0.1:7433`).

---

## 7. Storage, Backups, NAS & Docker

By default, the hub stores your library in `~/.wzyrm/`. The database lives in `wzyrm.db`, original files in `blobs/` and previews in `derived/`. Captures taken offline stay in the **Outbox** in the bottom status strip, with **Retry** and **Discard** controls.

The optional `views/<channel>/` folders let you browse files by name in Finder or File Explorer. If your computer blocks symbolic links, the hub skips the mirror. You can still save, rename and move files or merge channels. On Windows, you can enable Developer Mode and restart the hub to allow links.

### Move Files to an External Drive or Mounted NAS
Open **Settings -> Storage** (or click the storage pill in the bottom status strip) and click **Change storage location**:

1. Pick a mounted external drive / NAS volume (or click **Browse for a folder…**) and review the verified file count and free space.
2. Click **Start moving**. You can keep capturing while `wzyrm` copies and SHA-256-verifies every file in the background and switches live with zero restart.
3. Once verified, click **Free up space on this computer** (or keep local copies).
4. **Keep a copy on the hub.** Right-click a managed file, post or channel and choose **Keep on** followed by the hub’s name. These copies stay on the hub when its drive or NAS disconnects. **Managed by #audio** opens the channel setting. To take a file with you, choose **Download to this device**. New captures wait on the hub until the drive reconnects, then sync with SHA-256 verification.

### Encrypted backups

Backups are optional. **Storage** controls where your live files are kept. **Backups** keeps a separate copy of your library. Pair a phone in **Devices**.

1. Open **Settings → Backups**. Choose an existing folder on a separate drive, a mounted network share, or a synced folder such as iCloud Drive. The named hub computer needs access to it. In a browser or on a remote hub, enter the full path on that hub. You can also sign in to Google Drive, Dropbox or OneDrive if the hub has [direct sign-in configured](ARCHITECTURE.md#direct-provider-setup).
2. Check the library, destination and estimated size. Select **Include linked originals** to recover files you linked from another drive. Otherwise they stay on that drive. Unsent drafts and unfinished transfers stay on your device.
3. Copy the **recovery key** to a password manager or download the key file to a private location separate from your backup. **If you lose the hub and the key, signing in to your cloud account can’t unlock the backup.** Confirm you saved the key and choose **Start first backup**.

The hub encrypts before saving, runs daily while awake and keeps seven recovery points. You can change the schedule, pause, or back up now. A missing drive or failed upload keeps the last complete point. Reconnect the drive or account and retry. **Disconnect** forgets the hub’s key and sign-in and leaves your copies in place. To revoke the app’s access, use your provider’s account settings.

**Saved to synced folder** means the hub checked the folder. Check your sync app for upload completion. Direct connections report **Cloud backup verified** after remote checks. **Verify now** and weekly checks read all backup data and may download online-only files.

### Restore on a new computer

1. Choose **Restore from backup** in the empty library, or **Settings → Backups → Restore**. Reconnect the same account or choose the retrieved `wzyrm-backup` folder or its parent.
2. Paste the key or open the key file. Choose a dated recovery point and check its contents, exclusions and free space. Restoring replaces the library on this hub. Confirm replacement if it already contains work.
3. Choose **Verify and restore**. The hub verifies every original from the backup, saves a local `wzyrm.db.pre-restore-…` safety copy and reopens the library. Search and drag out files as usual. Included linked files become managed copies. Set up backups and shares again. The new hub keeps its own device access settings.

**Older folder backups** remain readable without a key. Only restore unencrypted copies you trust. Plaintext schedules are paused. Choose **Upgrade to encrypted backups** to start a separate encrypted set. The older copies stay unencrypted. Keep them until you’ve restored an encrypted copy successfully.

### Move to a 24/7 NAS Hub (Docker)
Ready for an always-on Synology, Unraid, TrueNAS, or Linux home server?

1. Start `wzyrm` on your NAS with [docker-compose.yml](../docker-compose.yml):
   ```bash
   docker compose up -d
   ```
   *(On Linux NAS hosts, switching `ports` to `network_mode: host` enables automatic local Wi-Fi mDNS discovery.)*
2. On your computer, open **Settings -> Storage -> Move wzyrm to another computer or NAS**, pick the discovered NAS (or paste its URL), and click **Move my library here**. Any blobs already stored on that NAS are reused in place (0 bytes re-copied), your paired devices transfer automatically, and your old hub enters safe read-only relocation mode with a 1-click **Switch to new hub** banner.

### Synced Folders, S3/R2 & Zero-Copy CLI Ingest
- **Synced folders.** Use **Settings → Backups** for an encrypted copy. A custom `storage.blob_dir` changes the location of live originals. Keep the hub data directory, including `wzyrm.db` and its private keys, outside synced folders. For a readable Markdown export with attachments, run `./bin/wzyrm export ~/Backups/wzyrm-export`.
- **Cloud object storage (Cloudflare R2, Backblaze B2, AWS S3, MinIO):** Set `storage.backend = "s3"` and configure `[storage.s3]` in `~/.wzyrm/config.toml` (see [config.example.toml](../config.example.toml)), passing `WZYRM_S3_ACCESS_KEY_ID` and `WZYRM_S3_SECRET_ACCESS_KEY` via environment variables. Local `blobs/` acts as a bounded hot cache while the bucket holds durable originals.
- **Zero-copy local files & external drives:** On the hub computer, ingest giant files with zero extra disk blocks via `./bin/wzyrm post #audio --local ~/Music/bounce.wav`, or link an external drive without copying via `./bin/wzyrm post #video --link /Volumes/Archive/shoot_raw.mov`.

---

## More Documentation

- Full configuration reference: [config.example.toml](../config.example.toml)
- System architecture, API & plugin model: [docs/ARCHITECTURE.md](./ARCHITECTURE.md)
- Themes & custom `.css` ricing contract: [docs/UI_DESIGN_GUIDE.md](./UI_DESIGN_GUIDE.md)
- Optional local OCR & visual image search roadmap: [docs/IMAGE_QUICK_FIND.md](./IMAGE_QUICK_FIND.md)
