import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import vm from 'node:vm';
import { docs } from '../pages/docs.mjs';
import { chapters } from '../pages/guide.mjs';
import { discord, origin, siteHeader } from '../pages/layout.mjs';
import { endpoint, fallback, fileSize, repository } from '../public/assets/releases.js';
import { home, sharedScripts } from '../scripts/home.mjs';

const macCommand = 'curl -fsSL https://github.com/user1303836/wzyrm/releases/latest/download/install.sh | sh';
const macSource = 'https://github.com/user1303836/wzyrm/blob/main/install.sh';

function checkMacInstaller(markup) {
  const commands = [...markup.replaceAll('<wbr>', '').matchAll(/<code\b[^>]*>(curl[^<]*)<\/code>/g)];
  assert.deepEqual(commands.map(match => match[1]), [macCommand]);
  assert.ok(markup.includes(`href="${macSource}" target="_blank" rel="noreferrer"`));
  assert.equal(markup.match(/<button[^>]*aria-label="Copy Mac install command"/g)?.length, 1);
  assert.match(markup, /terminal/i);
  assert.doesNotMatch(markup, /type="file"|data-asset="(?:silicon|intel|checksums)"|sha-?256|xattr -|spctl -/i);
  assert.doesNotMatch(markup, /gatekeeper|open anyway|signing|certificate|notari[sz]|damage|malware/i);
}

test('the site builds a complete homepage from the tracked sources', t => {
  const dir = mkdtempSync(join(tmpdir(), 'wzyrm-home-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const html = home(dir);
  const guide = docs();
  const { files, clip, playlist, release, linkImages } = JSON.parse(
    html.match(/<script type="application\/json" id="payload">(.+)<\/script>/)[1]
  );
  assert.deepEqual(release, fallback);
  assert.doesNotMatch(html, /<!--(?:styles|symbols|data|siteHeader|infoHead|mac-command|mac-source|download-version|other-downloads|anatomy|zone|engine|js)-->|data:video\/|data:audio\//);
  assert.ok(html.includes(siteHeader('home')));
  assert.ok(html.includes(siteHeader('info')));
  assert.doesNotMatch(html, /<a\b(?=[^>]*href="\/docs\/)[^>]*target="_blank"/);
  assert.doesNotMatch(html, /class="callout"/);
  assert.doesNotMatch(html, /id="clipViewer"/);
  assert.equal(html.match(/\bdata-motion\b hidden/g)?.length, 2);
  assert.match(html, /<button[^>]*data-act="tabdump"[^>]*aria-haspopup="dialog"/);
  assert.match(html, /<a data-download href="\/docs\/#install"/);
  const downloads = html.match(/<dialog id="downloads"[\s\S]*?<\/dialog>/)[0];
  checkMacInstaller(downloads);
  assert.match(downloads, /id="macStep" role="status"/);
  assert.doesNotMatch(downloads, /\.dmg|macInstall|#first-launch|direct downloads/i);
  assert.ok(downloads.includes(`<h2 id="dlHeading">wzyrm <span data-release>${fallback.tag}</span></h2>`));
  const otherPlatforms = ['windows', 'linux', 'deb', 'android', 'extension'];
  assert.deepEqual([...downloads.matchAll(/data-asset="(\w+)"/g)].map(match => match[1]), otherPlatforms);
  for (const id of otherPlatforms) {
    const { url, size } = fallback.assets[id];
    assert.ok(downloads.includes(`data-asset="${id}" href="${url}" target="_blank" rel="noreferrer"`));
    assert.ok(downloads.includes(`data-size="${id}">${fileSize(size)}</span>`));
  }
  for (const [, id] of html.matchAll(/href="\/docs\/#([\w-]+)"/g)) {
    assert.ok(guide.includes(`id="${id}"`), 'Missing docs destination ' + id);
  }
  for (const [, id] of html.matchAll(/<use href="#([\w-]+)"/g)) {
    assert.ok(html.includes(`id="${id}"`), 'Missing icon ' + id);
  }

  function asset(path) {
    assert.match(path, /^\/media\/[0-9a-f]{24}\.\w+$/);
    const bytes = readFileSync(join(dir, path));
    const hash = createHash('sha256').update(bytes).digest('hex').slice(0, 24);
    assert.equal(path.slice(7, 31), hash);
    return bytes;
  }
  const scripts = [...html.matchAll(/<script\b[^>]*\bsrc="([^"]+)"[^>]*>/g)];
  assert.equal(scripts.length, 2);
  for (const [tag, path] of scripts) {
    assert.match(tag, /\bdefer\b/);
    assert.doesNotMatch(tag, /\btype="module"/);
    new vm.Script(asset(path).toString(), { filename: path });
  }
  asset(clip.poster);
  for (const image of Object.values(linkImages)) asset(image);
  const demo = asset(scripts.at(-1)[1]).toString();
  for (const [, filename] of demo.matchAll(/files\['([^']+)'\]/g)) {
    assert.ok(Object.hasOwn(files, filename), 'Unknown sample file ' + filename);
  }
  const links = readFileSync(new URL('../pages/home/links.js', import.meta.url), 'utf8');
  const metadata = vm.runInNewContext(links + '\n;linkMetadata');
  for (const { avatar, image } of metadata.values()) {
    for (const key of [avatar, image].filter(Boolean)) {
      assert.ok(Object.hasOwn(linkImages, key), 'Missing link preview ' + key);
    }
  }
  for (const [, name] of demo.matchAll(/\bicon\('([A-Z]\w+)'\)/g)) {
    assert.ok(html.includes(`id="i${name}"`), 'Missing demo icon ' + name);
  }
  for (const file of Object.values(files)) {
    assert.equal(asset(file.src).length, file.size);
    if (file.preview) asset(file.preview);
  }
  for (const name of playlist) {
    assert.ok(files[name].peaks.length && files[name].duration > 0, name);
    assert.ok(files[name].credit, name);
  }
  const grace = files['Grace Under Maximal Pressure.mp3'];
  assert.equal(grace.credit, 'Audio by binty');
  assert.equal(grace.artistPage, undefined);
});

test('the preview shares app symbols, sidebar snapping and grid geometry', () => {
  const { symbolCatalog, sidebarSizing, semanticGrid } = vm.runInNewContext(
    sharedScripts().join('\n;\n') + '\n;({ symbolCatalog, sidebarSizing, semanticGrid })'
  );
  const symbols = symbolCatalog.filterSymbols('wave');
  assert.ok(symbols.some(s => s.id === 'waveform-rack'));
  assert.ok(symbolCatalog.getSymbol('iso-cube').shapes.length);
  const resize = sidebarSizing.trackSidebarResize({ compact: false, width: 220 });
  assert.equal(resize(70).compact, true);
  assert.equal(resize(220).compact, false);
  const metrics = semanticGrid.computeGridMetrics(4, 4, 15);
  const left = semanticGrid.cellRect(0, 0, metrics);
  const right = semanticGrid.cellRect(1, 0, metrics);
  assert.ok(left.x + left.width <= right.x);
  assert.equal(left.y, right.y);
});

test('saved links render offline, expose searchable text and only match exact URLs', () => {
  const source = readFileSync(new URL('../pages/home/links.js', import.meta.url), 'utf8');
  const { previewLinks, linkPreview, linkSearch } = vm.runInNewContext(
    source + '\n;({previewLinks, linkPreview, linkSearch})',
    { URL, icon: () => '', safe: String, book: { linkImages: {} } }
  );
  for (const [key, url] of Object.entries(previewLinks)) {
    const card = linkPreview(url);
    assert.ok(card.includes(`href="${url}"`));
    assert.ok(card.includes(`data-link-embed="${key}"`));
    assert.match(card, /data-read="toggle" aria-expanded="false"/);
    assert.match(card, /class="embed-body" hidden/);
    assert.ok(card.includes(url.startsWith('https://x.com/') ? 'Show full post' : 'Expand'));
    assert.doesNotMatch(card, /src="https?:/);
    assert.ok(linkSearch(url).length);
    assert.equal(linkPreview(url + '?extra'), '');
  }
  assert.equal(linkPreview('javascript:alert(1)'), '');
});

test('the Mac tab and the first-launch bookmark each offer a copyable installer', () => {
  const guide = docs();
  const mac = guide.slice(guide.indexOf('id="mac"'), guide.indexOf('id="windows"'));
  const launch = guide.slice(guide.indexOf('id="first-launch"'), guide.indexOf('id="devices"'));
  checkMacInstaller(mac);
  checkMacInstaller(launch);
  assert.match(mac, /macOS 13/);
  assert.doesNotMatch(mac, /\.dmg/);
  assert.match(launch, /id="mac-installer"[\s\S]*data-copy[\s\S]*\.dmg/);
  assert.ok(launch.includes(`href="${repository}/releases/latest"`));
  for (const id of ['windows', 'msi', 'linux', 'deb', 'android', 'extension']) {
    assert.ok(guide.includes(`data-asset="${id}" href="${fallback.assets[id].url}"`));
  }
});

test('public instructions use the same GitHub installer and source link', () => {
  for (const path of ['README.md', 'docs/GETTING_STARTED.md', 'docs/RELEASING.md', 'install.sh', '.github/workflows/release.yml']) {
    const text = readFileSync(new URL('../../' + path, import.meta.url), 'utf8');
    assert.ok(text.includes(macCommand), path);
    assert.ok(text.includes(macSource), path);
    assert.doesNotMatch(text, /curl -fsSL https:\/\/wzyrm\.com\/install\.sh/);
  }
});

test('installer inspection serves plain text and docs constrain scripts and the release lookup', () => {
  const headers = readFileSync(new URL('../public/_headers', import.meta.url), 'utf8');
  assert.match(headers, /X-Content-Type-Options: nosniff/);
  assert.match(headers, /\/install\.sh\s+Content-Type: text\/plain; charset=utf-8/);
  const policy = docs().match(/http-equiv="Content-Security-Policy" content="([^"]+)"/)[1];
  assert.ok(policy.includes('connect-src ' + endpoint + ';'));
  assert.match(policy, /default-src 'none'; script-src 'self';/);
  assert.doesNotMatch(policy, /unsafe-inline|unsafe-eval/);
});

test('home, info and docs keep the same navigation with one current page', () => {
  for (const page of ['home', 'info', 'docs']) {
    const nav = siteHeader(page).match(/<nav\b[^>]*>(.*?)<\/nav>/s)[1];
    const links = [...nav.matchAll(/<a\b([^>]+)>(\w+)/g)];
    assert.deepEqual(links.map(([, , name]) => name), ['home', 'info', 'docs', 'github', 'discord']);
    const base = new URL(page === 'docs' ? '/docs/' : '/', origin);
    const destinations = { home: '/', info: '/#info', docs: '/docs/', github: repository, discord };
    for (const [, attributes, name] of links) {
      assert.equal(attributes.includes('aria-current="page"'), name === page);
      const outbound = name === 'github' || name === 'discord';
      assert.equal(attributes.includes('target="_blank"'), outbound);
      if (outbound) assert.ok(attributes.includes('rel="noreferrer"'));
      const href = attributes.match(/href="([^"]+)"/)[1];
      const url = new URL(href, base);
      if (name === page && name !== 'info') url.hash = '';
      assert.equal(url.href, new URL(destinations[name], origin).href);
    }
  }
});

test('docs preserve the guide and all chapter and topic anchors', () => {
  const guide = docs();
  assert.ok(guide.includes(siteHeader('docs')));
  const article = guide.match(/<article>(.*?)<\/article>/s)[1];
  for (const { id, lead, topics } of chapters) {
    assert.ok(guide.includes('href="#' + id + '"'));
    assert.ok(article.includes('id="' + id + '"'));
    assert.ok(article.includes(lead));
    for (const topic of topics) {
      assert.ok(article.includes('id="' + topic.id + '"'));
      assert.ok(article.includes(topic.body.trim()), topic.id);
    }
  }
});
