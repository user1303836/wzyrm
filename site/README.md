# wzyrm.com

The interactive homepage (`/`) and documentation (`/docs/`) use Node.js 22.13+ with no npm dependencies. Run the build from a checkout of the repository. The homepage shares the app’s grid layouts, sidebar sizing, channel symbols, theme tints, voice memo and preview code in `ui/src/`.

## Local preview

```sh
npm --prefix site run dev
```

Open `http://127.0.0.1:4173/` or `http://127.0.0.1:4173/docs/`. Pass `-- --port 4174` to use another port.

## Build & test

- `npm --prefix site run build` writes `site/dist/index.html`, `site/dist/docs/index.html`, `robots.txt`, `sitemap.xml`, and copies `site/public/` and the repository’s root `install.sh`.
- `npm --prefix site run preview` serves `site/dist/`.
- `npm --prefix site test` checks the homepage bundle, media, documentation links, release catalog and device detection.

Home, info and docs share the navigation in `site/pages/layout.mjs` and the styles in `site/public/assets/base.css`. Edit the guide text in `site/pages/guide.mjs` and its layout in `site/pages/docs.mjs` and `site/public/assets/docs.css`. Keep existing section IDs stable so bookmarks and links from the app still work.

Edit the homepage in `site/pages/home.html` and `site/pages/home/`. Use `/#info`, `/#zone`, `/#download` or `/?channel=sound` to preview a specific view. The build gives scripts and media content-based URLs so they can be cached independently. Visitors’ changes to the demo stay in the current tab.

Open `/?view=everything&layout=semantic` to try the Semantic grid across the sample library. The demo groups posts by keywords and samples colors from thumbnails locally. It runs without a hub or an embedding model.

Try `/?view=links` for expandable posts. The initial cards use local metadata and thumbnails. Expanding a saved link fetches its text through the same-origin reader. The preview plays uploaded clips in place. The Flip video and YouTube player load from their hosts on play.

When the system requests reduced motion, Info shows one pose per section and the Zone waits for input. Both offer `[ play motion ]` to restore animation for the current tab.

To update the sample library, add originals to `site/pages/home/media/` or `chamber/`, reference them in the demo and run `npm --prefix site run previews` with ffmpeg and ffprobe installed. Commit the originals and generated previews together. The normal build uses the committed previews.

Both `/` and `/docs/` query the public GitHub Releases API (`releases/latest`) client-side and update download URLs and version labels together when a newer complete release is live, falling back cleanly to the bundled release catalog in `site/public/assets/releases.js`.

The Mac command uses the [latest GitHub Release installer](https://github.com/user1303836/wzyrm/releases/latest/download/install.sh). The build verifies the root script’s version and both DMG digests against the catalog before serving the same script at `/install.sh` for older commands. Follow the [release checklist](../docs/RELEASING.md#standard-release-steps) before deploying.

## Cloudflare Workers

The Worker handles MP3 and MP4 byte ranges under `/media/`. The build writes file sizes to `dist/_headers` so the Worker can stream a slice without buffering the whole file. The homepage, docs, scripts and artwork stay on static asset hosting.

The Worker and local server share `scripts/readings.mjs`. It maps five fixed `/readings/` paths to public sources (including FxTwitter for X posts). Only the sample cards in `pages/home/links.js` use those paths. Pasting a URL never sends it to the Worker.

Connect `user1303836/wzyrm` in Cloudflare Workers & Pages with:

- **Project name:** `wzyrm`
- **Build command:** `npm run build`
- **Deploy command:** `npx wrangler deploy`
- **Path (Advanced settings):** `/site`
- **Custom domain:** `wzyrm.com` (under Settings → Domains & Routes after first deploy)
