import { icon, symbols } from './icons.mjs';
import { endpoint, fallback, latest, repository } from '../public/assets/releases.js';

export const origin = 'https://wzyrm.com';
export const macInstallCommand = `curl -fsSL ${latest}/download/install.sh | sh`;
export const macScriptSource = `${repository}/blob/main/install.sh`;
export const discord = 'https://discord.gg/DuWtv3BrwX';

export function escapeHTML(value) {
  return value.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;');
}

export function commandHTML(text) {
  return escapeHTML(text).replace(/https:\/\/\S+/g, url => url.replaceAll(/(\w)\//g, '$1/<wbr>'));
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

function outboundLink(label, href) {
  return `<a class="bracket outbound" href="${href}" target="_blank" rel="noreferrer" aria-label="${label} (opens in a new tab)">${label.toLowerCase()}<svg width="12" height="12" viewBox="0 0 16 16" aria-hidden="true"><path d="M3 13 13 3M4 3h9v9" stroke="currentColor" stroke-width="1.4" fill="none"/></svg></a>`;
}

export function siteHeader(page) {
  const home = page === 'home';
  const info = page === 'info';
  const id = home ? 'siteHeader' : info ? 'infoHead' : 'docsHead';
  const word = home ? 'h1' : 'div';
  const current = name => page === name ? ' aria-current="page"' : '';
  const start = home ? '#top' : '/';
  return `<header class="site-head" id="${id}">
    <div class="signature">
      <${word} class="wordmark"><a href="${start}"${info ? ' id="infoHome"' : ''} aria-label="wzyrm home">wzyrm</a>${home
        ? '<a id="puncture" href="#zone" data-zone aria-label="z o n e" aria-haspopup="dialog"><span aria-hidden="true">z o n e</span></a>'
        : ''}</${word}>
      ${home ? '<button class="secret" data-z aria-keyshortcuts="Z">the <kbd>z</kbd> is silent.</button>' : '<span class="secret">the z is silent.</span>'}
    </div>
    <nav aria-label="wzyrm">
      <a class="bracket" href="${start}"${info ? ' id="infoClose"' : ''}${current('home')}>home</a>
      <a class="bracket" href="${page === 'docs' ? '/#info' : '#info'}"${home ? ' id="information" aria-haspopup="dialog"' : ''}${current('info')}>info</a>
      <a class="bracket" href="${page === 'docs' ? '#quick-start' : '/docs/'}"${current('docs')}>docs</a>
      ${outboundLink('GitHub', repository)}
      ${outboundLink('Discord', discord)}
    </nav>
  </header>`;
}

export function layout({ title, description, content, tools }) {
  const canonical = origin + '/docs/';
  const body = `<a class="skip" href="#quick-start">Skip to content</a>
  <div class="masthead">
    ${siteHeader('docs')}
    ${tools}
  </div>
  ${content}
  <footer class="footer">
    <a href="../#download" class="bracket">Download</a>
    ${community(false)}
    <a href="#quick-start">Back to top${icon('up', 14)}</a>
  </footer>
  <div id="status" role="status" class="status"></div>`;
  const imageDescription = 'wzyrm — A local private stash for notes, links, tabs, and raw media.';
  return `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
  <meta name="color-scheme" content="dark">
  <meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src ${endpoint}; base-uri 'none'; form-action 'none'">
  <meta name="theme-color" content="#000000">
  <title>${title}</title>
  <meta name="description" content="${description}">
  <link rel="canonical" href="${canonical}">
  <link rel="icon" type="image/svg+xml" href="/favicon.svg">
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
  <link rel="stylesheet" href="/assets/base.css">
  <link rel="stylesheet" href="/assets/docs.css">
  <script type="module" src="/assets/docs.js"></script>
  ${['shared', 'releases', 'device', 'doc-search'].map(name => `<link rel="modulepreload" href="/assets/${name}.js">`).join('\n  ')}
</head>
<body class="docs">
  ${symbols(body)}
  ${body}
</body>
</html>
`.replace(/^[ \t]+$/gm, '');
}
