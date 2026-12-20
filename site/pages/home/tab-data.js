const TABS_24 = [
  {
    host: 'figma.com', title: 'Coast Study Poster Proof — Figma', cat: 'design', bg: '#222329',
    mark: '<path fill="#f24e1e" d="M12 1.5H8.5a3.5 3.5 0 0 0 0 7H12z"/><path fill="#ff7262" d="M12 1.5h3.5a3.5 3.5 0 0 1 0 7H12z"/><path fill="#a259ff" d="M12 8.5H8.5a3.5 3.5 0 0 0 0 7H12z"/><circle fill="#1abcfe" cx="15.5" cy="12" r="3.5"/><path fill="#0acf83" d="M12 15.5H8.5A3.5 3.5 0 1 0 12 19z"/>',
  },
  {
    host: 'github.com', title: 'wzyrm v0.4.13 Release Notes & Binaries', cat: 'code', bg: '#f5f7fb',
    mark: '<path fill="#16191e" d="M12 1.6a10.5 10.5 0 0 0-3.3 20.46c.54.1.72-.23.72-.51v-2c-2.95.66-3.58-1.23-3.58-1.23-.48-1.22-1.17-1.54-1.17-1.54-.94-.66.08-.65.08-.65 1.05.08 1.61 1.09 1.61 1.09.94 1.62 2.47 1.14 3.08.88.1-.68.38-1.15.67-1.4-2.35-.27-4.82-1.18-4.82-5.21 0-1.15.41-2.1 1.08-2.84-.1-.26-.47-1.34.11-2.79 0 0 .89-.28 2.9 1.09a10.2 10.2 0 0 1 5.28 0c2.01-1.37 2.9-1.09 2.9-1.09.58 1.45.21 2.53.11 2.79.67.74 1.08 1.69 1.08 2.84 0 4.04-2.48 4.93-4.83 5.2.38.33.72.97.72 1.96v2.9c0 .29.19.62.73.51A10.5 10.5 0 0 0 12 1.6Z"/>',
  },
  {
    host: 'youtube.com', title: 'Upright piano mic placement — YouTube', cat: 'audio', bg: '#fff',
    mark: '<rect x="1.6" y="4.6" width="20.8" height="14.8" rx="4.2" fill="#f03"/><path d="M10 8.4v7.2l6.1-3.6z"/>',
  },
  {
    host: 'linear.app', title: 'Media grid and drag-out interactions — Linear', cat: 'design', bg: '#5e63dc',
    mark: '<path d="M3.4 6.9a10 10 0 1 1 13.7 13.7ZM2.6 8.6l12.8 12.8-2.1.55L2.05 10.7ZM2 13l9 9-3.2-.94-4.86-4.87Z"/>',
  },
  {
    host: 'open.spotify.com', title: 'Late Night Jazz — Spotify', cat: 'audio', bg: '#151719',
    mark: '<circle cx="12" cy="12" r="10.4" fill="#1ed760"/><path d="M5.5 9q6.8-2.1 13 1.1M6.6 12.4q6-1.8 10.8 1.1M7.5 15.6q5-1.3 8.6.8" fill="none" stroke="#121515" stroke-width="1.85" stroke-linecap="round"/>',
  },
  {
    host: 'tailscale.com', title: 'MagicDNS · Tailscale Docs', cat: 'docs', bg: '#f7f6f3',
    mark: '<g fill="#a9a9aa"><circle cx="5" cy="5" r="2.6"/><circle cx="12" cy="5" r="2.6"/><circle cx="19" cy="5" r="2.6"/><circle cx="5" cy="19" r="2.6"/><circle cx="19" cy="19" r="2.6"/></g><g fill="#252528"><circle cx="5" cy="12" r="2.6"/><circle cx="12" cy="12" r="2.6"/><circle cx="19" cy="12" r="2.6"/><circle cx="12" cy="19" r="2.6"/></g>',
  },
  {
    host: 'sqlite.org', title: 'SQLite FTS5 Extension — Full-Text Search', cat: 'docs', bg: '#e4f6ff',
    mark: '<rect x="2.5" y="3" width="14" height="18" rx="2" fill="#2b90c1"/><path fill="#85dbf5" d="M4 4.5h11v10l-11-4z"/><path fill="#063f67" d="M8 23c.4-7.7 4-18.5 12.6-22 2.2-.6 1 4.5-1.5 8l-3.9 2.2 3-.4q-1.9 3.2-4.9 4.2l1.8.3-4.6 3q2.1-8.6 7.9-14.8Q10.8 10.4 9 23z"/>',
  },
  {
    host: 'dribbble.com', title: 'Album sleeve layouts — Dribbble', cat: 'design', bg: '#f36ca8',
    mark: '<g fill="none" stroke="#8c2057" stroke-width="1.65"><circle cx="12" cy="12" r="9.7"/><path d="M7 3.4q7 7.6 9.1 17.4M2.6 10.4Q15 11 18.7 5.3M5.4 19.3Q10 10.4 21.5 13"/></g>',
  },
  {
    host: 'bandcamp.com', title: 'Discover ambient music — Bandcamp', cat: 'audio', bg: '#1698aa',
    mark: '<path d="M7.8 6H23l-6.8 12H1z"/>',
  },
  {
    host: 'developer.apple.com', title: 'File System Programming Guide — Apple Developer', cat: 'docs', bg: '#f2f4f8',
    mark: '<path fill="#15171b" d="M16.5 1c.25 2.3-1.9 5.1-4.4 5.1C12 3.7 14 1.4 16.5 1ZM20 8.5c-2.8 1.7-3.55 6.1.6 8-.77 2.12-2.85 5.82-4.85 5.82-1.47 0-2.05-.9-3.9-.9-1.8 0-2.5.92-3.9.92-2.22 0-5.4-5.12-5.4-9.62C2.55 9 4.99 6.4 7.86 6.4c1.73 0 3.16 1.06 4.2 1.06 1.24 0 2.43-1.13 4.44-1.13 1.57 0 2.86.86 3.5 2.17Z"/>',
  },
  {
    host: 'soundcloud.com', title: 'Tape saturation A/B test — SoundCloud', cat: 'audio', bg: '#f65c12',
    mark: '<path d="M11 7.6a5.2 5.2 0 0 1 8.3 4.1 3 3 0 1 1 .65 5.96H11z"/><path d="M2.2 13v2.4m2.5-4.2v5.5m2.5-7.5v8m2.2-9.5v9.6" stroke="white" stroke-width="1.4" stroke-linecap="round"/>',
  },
  {
    host: 'codepen.io', title: 'Justified gallery row packing — CodePen', cat: 'code', bg: '#15161b',
    mark: '<path fill="none" d="m12 2 10 6.5v7L12 22 2 15.5v-7zM12 2v6.5m0 7V22M2 8.5l10 7 10-7M2 15.5l10-7 10 7" stroke="white" stroke-width="1.75" stroke-linejoin="round"/>',
  },
  {
    host: 'notion.so', title: 'Studio recording checklist — Notion', cat: 'docs', bg: '#f8f8f6',
    mark: '<path d="M2.5 3.4 17 2l4.5 3.7v15l-15.3 1-3.7-4zM2.5 3.4l3.8 3.5 15.2-1.2M6.3 7v14" stroke="#101010" stroke-width="1.7" stroke-linejoin="round"/><path fill="#101010" d="m8 9 4-.4 5 7V9.4l-1.4-.2v-1l4-.3v1l-1.2.4v9.1l-2.2.3-5.4-7.5v6.6l1.6.2v1l-4.4.3v-1l1.2-.4v-8L8 9.8z"/>',
  },
  {
    host: 'stripe.com', title: 'Designing accessible color systems — Stripe', cat: 'design', bg: '#6659ff',
    mark: '<path d="M18.1 3.8v4.5q-2.2-1.14-5.1-1.14c-1.5 0-2.2.44-2.2 1.23 0 2.16 8.05 1.46 8.05 7.33 0 3.49-2.77 5.5-7.22 5.5q-3.35 0-5.88-1.23v-4.62a12 12 0 0 0 5.87 1.58q2.24 0 2.24-1.3c0-2.4-8.05-1.58-8.05-7.2 0-3.47 2.87-5.56 7.02-5.56q2.94 0 5.27.91"/>',
  },
  {
    host: 'dropbox.com', title: 'Print proofs — Dropbox', cat: 'design', bg: '#0d63f3',
    mark: '<path d="m6.7 3 5.3 3.4-5.3 3.4-5.4-3.4zm10.6 0 5.4 3.4-5.4 3.4L12 6.4zm-10.6 7.2 5.3 3.4L6.7 17l-5.4-3.4zm10.6 0 5.4 3.4-5.4 3.4-5.3-3.4zM12 14.5l5.3 3.4-5.3 3.4-5.3-3.4z"/>',
  },
  {
    host: 'vercel.com', title: 'Image Optimization — Vercel Docs', cat: 'code', bg: '#111114',
    mark: '<path d="M12 3 22.4 21H1.6z"/>',
  },
  {
    host: 'slack.com', title: 'Studio · #print-proofs — Slack', cat: 'design', bg: '#fff',
    mark: '<path fill="#36c5f0" d="M9.3 2a2.2 2.2 0 0 1 2.2 2.2v2.2H9.3a2.2 2.2 0 0 1 0-4.4zm-5.1 5h5.1a2.2 2.2 0 0 1 0 4.4H4.2a2.2 2.2 0 0 1 0-4.4"/>'
      + '<path fill="#2eb67d" d="M22 9.3a2.2 2.2 0 0 1-2.2 2.2h-2.2V9.3a2.2 2.2 0 0 1 4.4 0ZM17 4.2v5.1a2.2 2.2 0 0 1-4.4 0V4.2a2.2 2.2 0 0 1 4.4 0"/>'
      + '<path fill="#ecb22e" d="M14.7 22a2.2 2.2 0 0 1-2.2-2.2v-2.2h2.2a2.2 2.2 0 0 1 0 4.4zm5.1-5h-5.1a2.2 2.2 0 0 1 0-4.4h5.1a2.2 2.2 0 0 1 0 4.4"/>'
      + '<path fill="#e01e5a" d="M2 14.7a2.2 2.2 0 0 1 2.2-2.2h2.2v2.2a2.2 2.2 0 0 1-4.4 0zM7 19.8v-5.1a2.2 2.2 0 0 1 4.4 0v5.1a2.2 2.2 0 0 1-4.4 0"/>',
  },
  {
    host: 'pinterest.com', title: 'Chrome and ceramic references — Pinterest', cat: 'design', bg: '#df0022',
    mark: '<path d="M10 22c-.24-1.6 1.1-5.2 1.5-6.8.69 1.3 2.26 1.76 3.48 1.76 3.78 0 6.33-3.4 6.33-7.28C21.3.4 5.2-.25 3 8.24c-.78 3 .7 6.48 2.85 6.8l.56-2.36c-2.64-3.85.76-8.12 5.23-8.12 8.6 0 6.25 12.15 1.65 10.23-2.24-.94.4-4.17.4-6.35 0-3.78-5.25-2.63-4.64 2.18l.3 1.32C8.88 14.42 7 19.09 7.55 21z"/>',
  },
  {
    host: 'substack.com', title: 'The Sunday sound design newsletter — Substack', cat: 'audio', bg: '#fff5ed',
    mark: '<path fill="#ff6719" d="M3 2h18v2.7H3zm0 4.5h18v2.7H3zm0 4.5h18v11l-9-5-9 5z"/>',
  },
  {
    host: 'developer.mozilla.org', title: 'OfflineAudioContext — Web APIs | MDN', cat: 'code', bg: '#191a1b',
    mark: '<path d="m4 17 4-13v13l4-13v13l4-13" fill="none" stroke="#97c8ff" stroke-width="2.1"/><path d="M14 17h8v2.7h-8z"/>',
  },
  {
    host: 'x.com', title: 'Local-first software thread on X', cat: 'docs', bg: '#101114',
    mark: '<path fill-rule="evenodd" d="M2 3h6.2l5.3 7L19.6 3h2.2l-7.3 8.4L22 21h-6.2l-5.6-7.42L3.75 21H1.5l7.6-8.8zm3.1 1.5 11.45 15h2.33L7.48 4.5z"/>',
  },
  {
    host: 'developers.cloudflare.com', title: 'S3 API compatibility · Cloudflare R2', cat: 'code', bg: '#fff8ee',
    mark: '<path fill="#f38020" d="M1 17.5a4 4 0 0 1 3.7-4.1 3.4 3.4 0 0 1 .21-2.3l2.6-.1a5.8 5.8 0 0 1 11.45.65l-.56 1.9-8 .7 6 .4-.87 2.85Z"/><path d="M16.83 17.5l.56-1.6 3-.57-2.76-.32 1.48-2.34a4.86 4.86 0 0 1 3.96 4.83z" fill="#faad3f"/>',
  },
  {
    host: 'are.na', title: 'Swiss print grids and type scales — Are.na', cat: 'design', bg: '#f1f1ed',
    mark: '<path d="M6.5 6v12M1.4 9l10.2 6M1.4 15l10.2-6M17.5 6v12m-5.1-9 10.2 6m-10.2 0 10.2-6" fill="none" stroke="#252525" stroke-width="1.95"/>',
  },
  {
    host: 'raycast.com', title: 'Building a clipboard extension — Raycast API', cat: 'code', bg: '#261f25',
    mark: '<path fill="#ff5867" d="M2 8v8l6 6h8zm1-2 3-3 6 6-3 3zm5-4h8l6 6v8zM12 14l3-3 7 7-3 3zM1 18l5 5H1z"/>',
  },
].map((t, i) => ({ ...t, id: i, kept: i < 4 }));

function favicon(tab, className = 'fav-sq') {
  return `<span class="${className}" style="background:${tab.bg}" aria-hidden="true"><svg viewBox="0 0 24 24" fill="white" focusable="false">${tab.mark}</svg></span>`;
}
