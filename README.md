<p align="center">
  <a href="https://wzyrm.com/"><img src="./docs/assets/wzyrm.png" alt="wzyrm" width="148"></a>
</p>

<h1 align="center">wzyrm</h1>

<p align="center">
  <strong>A private stash for one person. It runs on your own computer.</strong><br>
  For all the stuff you keep sending yourself on Discord or Slack.
</p>

<p align="center">
  <a href="https://wzyrm.com/#download"><strong>Download wzyrm</strong></a> ·
  <a href="https://wzyrm.com/">Try it on wzyrm.com</a> ·
  <a href="https://wzyrm.com/docs/">Docs</a> ·
  <a href="https://github.com/user1303836/wzyrm/releases/latest">All builds</a>
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/preview-dark.png">
  <img src="./docs/assets/preview-light.png" alt="A wzyrm channel with artwork, a playable audio waveform and files gathered on the Shelf" width="100%">
</picture>

## Quick start

**Mac (macOS 13 or later).** Open **Terminal**, paste this line and press **Return**.

```sh
curl -fsSL https://github.com/user1303836/wzyrm/releases/latest/download/install.sh | sh
```

Open **wzyrm** from the Applications folder shown in Terminal. [View the script](https://github.com/user1303836/wzyrm/blob/main/install.sh).

1. Open wzyrm on macOS, Windows or Linux. You spawn in with a single channel `#general`.
2. Start dumping stuff into `#general` or make new channels. Everything is chronological-- it's like you're using Discord except it's just you and your files.
3. Press `Cmd+K` or `Ctrl+K` for **Quick Find**, if you're on macOS try the tab dump feature to dump all your open tabs straight to a channel, put stuff on the shelf.
4. Setup a [tailscale tailnet](https://tailscale.com/docs/how-to/quickstart) if you don't already have one.
5. Add your other devices
6. [Back your stuff up](https://wzyrm.com/docs/#storage) on another drive, NAS, or gdrive, dropbox, onedrive, etc.

No account, no telemetry. By default your files live in `~/.wzyrm/blobs/` and your notes and search index live in `~/.wzyrm/wzyrm.db`.

## What it does

- **Tab Dump** saves a whole browser window as one searchable post. Reopen just the tabs you’re missing. Use the [browser extension](./extensions/browser/) or do it directly from wzyrm on a Mac.
- Open **Saved around this time** on a photo to find the track you saved five minutes later, even if it’s in another channel.
- **Shelf** holds files from different channels. Select a bunch in Grid, add them with `Shift+S`, then drag the whole set into a thread or another desktop app.
- Built in image/video/audio editors. Akai S950/S1000 style timestretching is implemented in the audio editor for some reason
- **Import from Discord** under **Settings → Import** brings in channels, threads, links, and media from offline exports (DiscordChatExporter, Discrub, Discord Data Package, `second-skin`), your own private Discord bot, or a temporary direct account session—with filters, preview curation, and one-click undo. [How Discord import works](./docs/GETTING_STARTED.md#import-from-discord)
- the z is silent

## One library across devices

Choose **Add a device** to pair an iPhone, [Android](./mobile/android/) or another computer. Use local Wi-Fi at home or **Anywhere** over Tailscale. The built-in connection works without a separate Tailscale app on the host. Keep that computer awake. [Phone setup and troubleshooting](./docs/GETTING_STARTED.md#2-add-your-phone--other-computers-tailscale-local-wi-fi--6-digit-pairing)

[Encrypted backups](./docs/GETTING_STARTED.md#encrypted-backups) can go to a drive, a NAS, Google Drive, Dropbox or OneDrive. Save the recovery key separately.

<details>
<summary>Build from source, run a hub or connect an agent</summary>

You’ll need Go, Node.js and pnpm. Desktop builds also need Rust and the [Tauri prerequisites](https://v2.tauri.app/start/prerequisites/).

| To run or build | From the repo root |
| --- | --- |
| Web app and hub at `http://127.0.0.1:7433` | `make build && ./bin/wzyrmd` |
| Desktop app with live reload | `make dev-desktop` |
| Desktop installer | `make build-desktop` |

For an always-on hub, see [Docker Compose](./docker-compose.yml) and the [setup guide](./docs/GETTING_STARTED.md). The [CLI](./docs/GETTING_STARTED.md#cli-and-agents), REST API and `wzyrm mcp` let scripts and agents work with your library. Everything works without an agent.

</details>

[Setup guide](./docs/GETTING_STARTED.md) · [Configuration](./config.example.toml) · [Architecture](./docs/ARCHITECTURE.md) · [UI guide](./docs/UI_DESIGN_GUIDE.md) · [Changelog](./CHANGELOG.md)
