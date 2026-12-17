# wzyrm.com

Static marketing site (`/`) and documentation (`/docs/`) for **wzyrm**. Zero build dependencies — runs on Node.js 20+ standard library.

## Local preview

```sh
npm --prefix site run dev
```

Open `http://127.0.0.1:4173/` or `http://127.0.0.1:4173/docs/`. Pass `-- --port 4174` to use another port.

## Build & test

- `npm --prefix site run build` writes `site/dist/index.html`, `site/dist/docs/index.html`, `robots.txt`, `sitemap.xml`, and copies `site/public/`.
- `npm --prefix site run preview` serves `site/dist/`.
- `npm --prefix site test` runs the release catalog and device detection unit tests.

Both `/` and `/docs/` query the public GitHub Releases API (`releases/latest`) client-side and update download URLs and version labels together when a newer complete release is live, falling back cleanly to the bundled release catalog in `site/public/assets/releases.js`.

## Cloudflare Workers (Static Assets)

Connect `user1303836/wzyrm` in Cloudflare Workers & Pages with:

- **Project name:** `wzyrm`
- **Build command:** `npm run build`
- **Deploy command:** `npx wrangler deploy`
- **Path (Advanced settings):** `/site`
- **Custom domain:** `wzyrm.com` (under Settings → Domains & Routes after first deploy)
