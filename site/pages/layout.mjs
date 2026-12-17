import { readFileSync } from 'node:fs';
import { icon, symbols } from './icons.mjs';
import { fallback, repository } from '../public/assets/releases.js';

export const origin = 'https://wzyrm.com';
export const discord = 'https://discord.gg/DuWtv3BrwX';
const theme = readFileSync(new URL('theme.js', import.meta.url), 'utf8');
const night = readFileSync(new URL('night.css', import.meta.url), 'utf8');

export function escapeHTML(value) {
  return value.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;');
}

export const enterLabel = '<span data-key="Return" data-ctrl="Enter">Enter</span>';
export const enterKey = `<kbd>${enterLabel}</kbd>`;

export function shortcut(keys) {
  return `<kbd><span class="sr-only" data-key="Command ${keys}" data-ctrl="Control ${keys}">Command or Control ${keys}</span><span aria-hidden="true" data-key="⌘ ${keys}" data-ctrl="Ctrl ${keys}">⌘ / Ctrl ${keys}</span></kbd>`;
}

export function assetLink(id, label) {
  return `<a data-asset="${id}" href="${fallback.assets[id].url}">${label}</a>`;
}

export function iconButton(label, glyph, attributes = '', size = 18) {
  return `<button type="button" class="icon-button" aria-label="${label}" title="${label}" ${attributes}>${icon(glyph, size)}</button>`;
}

export function closeButton(label) {
  return iconButton(label, 'close', 'data-close');
}

export function community(arrows = true) {
  const glyph = arrows ? icon('external', 14) : '';
  return `<a href="${repository}">GitHub${glyph}</a>
    <a class="discord" href="${discord}">Discord${glyph}</a>`;
}

function header(docs, brand) {
  return `<header class="masthead">
    <div class="wrap">
      ${docs ? iconButton('Open contents', 'menu', 'data-drawer aria-haspopup="dialog" aria-controls="contents"') : ''}
      ${brand}
      ${docs ? '<span class="docs-label">Docs</span>' : '<span class="aside">the z is silent</span>'}
      <nav aria-label="Main">
        ${docs ? '<a href="../#download">Download</a>' : '<a href="./docs">Docs</a>'}
        ${community()}
        ${docs ? iconButton('Search docs', 'search', 'data-search aria-haspopup="dialog" aria-controls="search"') : ''}
        <button type="button" class="icon-button theme" aria-label="Switch theme">
          ${icon('moon', 18)}${icon('sun', 18)}
        </button>
      </nav>
    </div>
  </header>`;
}

function footer(docs, brand) {
  return `<footer class="wrap footer">
    <div>${brand}<span class="aside">the z is silent</span></div>
    <nav aria-label="Footer">
      <a href="${docs ? '../' : './docs'}">${docs ? 'Home' : 'Docs'}</a>
      ${community(false)}
      <a href="${docs ? '#quick-start' : '#download'}">${docs ? 'Back to top' : 'Download'}${icon('up', 14)}</a>
    </nav>
  </footer>`;
}

export function layout({ page, title, description, content, styles = [], modules = [], preload = [] }) {
  const docs = page === 'docs';
  const root = docs ? '../' : './';
  const canonical = origin + (docs ? '/docs/' : '/');
  const preloadModule = name => `<link rel="modulepreload" href="${root}assets/${name}.js">`;
  const early = [
    ...['shared', 'releases', 'device'].map(preloadModule),
    ...preload.map(url => `<link rel="preload" as="image" type="image/webp" href="${url}" fetchpriority="high">`),
    ...modules.map(preloadModule)
  ];
  const brand = `<a class="brand" href="${root}" aria-label="wzyrm home">
    <img src="${root}favicon.svg" width="38" height="38" alt="">wzyrm
  </a>`;
  const body = `<a class="skip" href="#${docs ? 'quick-start' : 'headline'}">Skip to content</a>
  ${header(docs, brand)}
  ${content}
  ${footer(docs, brand)}
  <div id="status" role="status" class="status"></div>`;
  const imageDescription = 'wzyrm — A local inbox for notes, links, tabs, and raw media.';
  return `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="color-scheme" content="light dark">
  <meta name="theme-color" content="#ffffff">
  <title>${title}</title>
  <meta name="description" content="${description}">
  <link rel="canonical" href="${canonical}">
  <link rel="icon" type="image/svg+xml" href="${root}favicon.svg">
  <meta property="og:site_name" content="wzyrm">
  <meta property="og:title" content="${title}">
  <meta property="og:type" content="website">
  <meta property="og:description" content="${description}">
  <meta property="og:url" content="${canonical}">
  <meta property="og:image" content="${origin}/og.png">
  <meta property="og:image:type" content="image/png">
  <meta property="og:image:width" content="1200">
  <meta property="og:image:height" content="630">
  <meta property="og:image:alt" content="${imageDescription}">
  <meta name="twitter:card" content="summary_large_image">
  <meta name="twitter:image" content="${origin}/og.png">
  <meta name="twitter:image:alt" content="${imageDescription}">
  <style id="night" media="(prefers-color-scheme: dark)">@media screen {${night.trim()}}</style>
  <script>${theme.trim()}</script>
  ${['base', page, ...styles].map(name => `<link rel="stylesheet" href="${root}assets/${name}.css">`).join('\n  ')}
  <script type="module" blocking="render" src="${root}assets/${docs ? 'docs' : 'downloads'}.js"></script>
  ${early.join('\n  ')}
  ${docs ? '' : `<script type="module" src="${root}assets/home.js"></script>`}
</head>
<body class="${page}">
  ${symbols(body)}
  ${body}
</body>
</html>
`.replace(/^[ \t]+$/gm, '');
}
