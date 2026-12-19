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
import { fallback, repository } from '../public/assets/releases.js';
import { home } from '../scripts/home.mjs';

test('the site builds a complete homepage from the tracked sources', t => {
  const dir = mkdtempSync(join(tmpdir(), 'wzyrm-home-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const html = home(dir);
  const guide = docs();
  const { files, clip, playlist, release } = JSON.parse(
    html.match(/<script type="application\/json" id="payload">(.+)<\/script>/)[1]
  );
  assert.deepEqual(release, fallback);
  assert.doesNotMatch(html, /<!--(?:styles|symbols|data|siteHeader|infoHead|mac-downloads|other-downloads|anatomy|zone|engine|js)-->|data:video\/|data:audio\//);
  assert.ok(html.includes(siteHeader('home')));
  assert.ok(html.includes(siteHeader('info')));
  assert.doesNotMatch(html, /<a\b(?=[^>]*href="\/docs\/)[^>]*target="_blank"/);
  assert.doesNotMatch(html, /class="callout"/);
  assert.match(html, /<button[^>]*data-act="tabdump"[^>]*aria-haspopup="dialog"/);
  assert.match(html, /<a data-download href="\/docs\/#install"/);
  const downloads = html.match(/<dialog id="downloads"[\s\S]*?<\/dialog>/)[0];
  for (const page of [downloads, guide]) {
    for (const id of ['silicon', 'intel']) {
      assert.ok(page.includes(`data-asset="${id}" href="${fallback.assets[id].url}"`));
    }
    assert.match(page, /Applications[\s\S]*Done[\s\S]*Privacy &amp; Security[\s\S]*Open Anyway/);
    assert.doesNotMatch(page, /xattr -|curl .*install\.sh|data-copy-cmd|no gatekeeper warning/i);
  }
  assert.match(downloads, /href="\/docs\/#first-launch"/);
  assert.match(downloads, /Stop if macOS reports damage or malware/);
  assert.match(guide, /“damaged”[\s\S]*Don’t override/);
  assert.match(guide, /type="file" id="mac-image" accept="\.dmg"/);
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
