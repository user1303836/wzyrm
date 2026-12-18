import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { Script } from 'node:vm';
import { docs } from '../pages/docs.mjs';
import { fallback } from '../public/assets/releases.js';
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
  assert.doesNotMatch(html, /<!--(?:styles|symbols|data|anatomy|zone|engine|js)-->|data:video\/|data:audio\//);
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
