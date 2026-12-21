import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { Script } from 'node:vm';
import { docs } from '../pages/docs.mjs';
import { chapters } from '../pages/guide.mjs';
import { origin, siteHeader } from '../pages/layout.mjs';
import { endpoint, fallback, repository } from '../public/assets/releases.js';
import { home } from '../scripts/home.mjs';

const macCommand = 'curl -fsSL https://wzyrm.com/install.sh | sh';

function checkMacInstaller(markup) {
  const commands = [...markup.matchAll(/<code\b[^>]*>(curl[^<]*)<\/code>/g)];
  assert.deepEqual(commands.map(match => match[1]), [macCommand]);
  assert.match(markup, /href="\/install\.sh" target="_blank" rel="noreferrer"/);
  assert.match(markup, /<button[^>]*aria-label="Copy Mac install command"/);
  for (const word of ['Terminal', 'Return', 'GitHub', 'SHA-256', '/Applications/wzyrm.app']) {
    assert.ok(markup.includes(word), word);
  }
  assert.doesNotMatch(markup, /xattr -|spctl -|no gatekeeper warning|no pop-?ups/i);
}

test('the site builds a complete homepage from the tracked sources', t => {
  const dir = mkdtempSync(join(tmpdir(), 'wzyrm-home-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const html = home(dir);
  const guide = docs();
  const { files, clip, playlist, release } = JSON.parse(
    html.match(/<script type="application\/json" id="payload">(.+)<\/script>/)[1]
  );
  assert.deepEqual(release, fallback);
  assert.doesNotMatch(html, /<!--(?:styles|symbols|data|siteHeader|infoHead|mac-command|mac-summary|download-version|mac-downloads|other-downloads|anatomy|zone|engine|js)-->|data:video\/|data:audio\//);
  assert.ok(html.includes(siteHeader('home')));
  assert.ok(html.includes(siteHeader('info')));
  assert.doesNotMatch(html, /<a\b(?=[^>]*href="\/docs\/)[^>]*target="_blank"/);
  assert.doesNotMatch(html, /class="callout"/);
  assert.match(html, /<button[^>]*data-act="tabdump"[^>]*aria-haspopup="dialog"/);
  assert.match(html, /<a data-download href="\/docs\/#install"/);
  const downloads = html.match(/<dialog id="downloads"[\s\S]*?<\/dialog>/)[0];
  checkMacInstaller(downloads);
  assert.match(downloads, /id="macStep" role="status"/);
  assert.ok(downloads.includes(`direct downloads <span data-release>${fallback.tag}</span>`));
  assert.match(downloads, /damaged[\s\S]*Open Anyway is missing/);
  assert.match(downloads, /href="\/docs\/#first-launch"/);
  assert.deepEqual([...downloads.matchAll(/data-asset="(\w+)"/g)].map(match => match[1]),
    ['silicon', 'intel', 'windows', 'linux', 'deb', 'android', 'extension']);
  for (const id of ['silicon', 'intel']) {
    assert.ok(downloads.indexOf(macCommand) < downloads.indexOf(`data-asset="${id}"`));
    assert.ok(downloads.includes(`data-asset="${id}" href="${fallback.assets[id].url}"`));
    assert.ok(downloads.includes(`data-size="${id}"`));
  }
  assert.equal(downloads.match(/aria-describedby="macInstall"/g).length, 2);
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
  const scripts = [...html.matchAll(/<script [^>]*src="([^"]+)"/g)];
  assert.equal(scripts.length, 2);
  for (const [, path] of scripts) new Script(asset(path).toString(), { filename: path });
  asset(clip.poster);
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

test('the Mac tab and the first-launch bookmark each offer a copyable installer', () => {
  const guide = docs();
  const mac = guide.slice(guide.indexOf('id="mac"'), guide.indexOf('id="windows"'));
  const launch = guide.slice(guide.indexOf('id="first-launch"'), guide.indexOf('id="devices"'));
  checkMacInstaller(mac);
  checkMacInstaller(launch);
  assert.match(mac, /macOS 13/);
  assert.match(mac, /href="#first-launch"/);
  for (const id of ['silicon', 'intel']) {
    assert.ok(mac.includes(`data-asset="${id}" href="${fallback.assets[id].url}"`));
  }
  assert.match(launch, /is damaged[\s\S]*Move to Trash[\s\S]*App Store/);
  assert.match(launch, /No Open Anyway button[\s\S]*href="#mac-installer"[\s\S]*id="mac-installer"/);
  assert.match(launch, /could not verify[\s\S]*Done[\s\S]*Privacy &amp; Security[\s\S]*Open Anyway/);
  assert.match(launch, /will damage your computer[\s\S]*malware detected/i);
  assert.match(launch, /type="file" id="mac-image" accept="\.dmg"/);
  assert.ok(launch.includes(`data-asset="checksums" href="${fallback.assets.checksums.url}"`));
});

test('the README and setup guide use the same inspectable Mac installer', () => {
  for (const path of ['README.md', 'docs/GETTING_STARTED.md']) {
    const text = readFileSync(new URL('../../' + path, import.meta.url), 'utf8');
    assert.ok(text.includes('\n' + macCommand + '\n'), path);
    assert.ok(text.includes('](https://wzyrm.com/install.sh)'), path);
    assert.ok(text.includes('https://wzyrm.com/docs/#first-launch'), path);
    assert.match(text, /SHA-256.*\/Applications\/wzyrm\.app/);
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
    assert.deepEqual(links.map(([, , name]) => name), ['home', 'info', 'docs', 'github']);
    const base = new URL(page === 'docs' ? '/docs/' : '/', origin);
    const destinations = { home: '/', info: '/#info', docs: '/docs/', github: repository };
    for (const [, attributes, name] of links) {
      assert.equal(attributes.includes('aria-current="page"'), name === page);
      assert.equal(attributes.includes('target="_blank"'), name === 'github');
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
