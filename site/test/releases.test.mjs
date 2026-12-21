import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import test from 'node:test';
import { checkMacDownload, endpoint, fallback, fileSize, latestRelease, resolveRelease } from '../public/assets/releases.js';
import { release } from './release.mjs';

const keys = ['silicon', 'intel', 'windows', 'msi', 'linux', 'deb', 'android', 'extension', 'checksums'];

test('the static v0.4.16 links match the release file names', () => {
  assert.equal(fallback.tag, 'v0.4.16');
  const { assets } = release('0.4.16');
  for (const [i, id] of keys.entries()) {
    assert.equal(fallback.assets[id].url, assets[i].browser_download_url);
    assert.equal(fallback.assets[id].size, assets[i].size);
  }
});

test('the resolver picks the nine public assets by name, regardless of upload order', () => {
  const data = release();
  const published = [...data.assets];
  data.assets.reverse();
  const resolved = resolveRelease(data);
  assert.equal(resolved.tag, 'v0.4.16');
  assert.equal(Object.keys(resolved.assets).length, keys.length);
  for (const [i, id] of keys.entries()) {
    const { name, size, browser_download_url: url, digest } = published[i];
    const expected = { name, size, url };
    if (digest) expected.sha256 = digest.slice(7);
    assert.deepEqual(resolved.assets[id], expected);
    assert.deepEqual(fallback.assets[id], expected);
  }
  assert.equal(fileSize(resolved.assets.silicon.size), '26 MB');
  assert.equal(fileSize(resolved.assets.extension.size), '71 KB');
});

test('Mac downloads are checked locally against the selected version, even after a browser rename', async () => {
  const data = release('0.4.17');
  for (const [i, bytes] of ['arm', 'x64'].entries()) {
    data.assets[i].size = bytes.length;
    data.assets[i].digest = 'sha256:' + createHash('sha256').update(bytes).digest('hex');
  }
  const resolved = resolveRelease(data);
  const disk = contents => new File([contents], 'wzyrm (1).dmg');
  for (const [contents, id, chip] of [['arm', 'silicon', 'Apple silicon'], ['x64', 'intel', 'Intel']]) {
    const match = await checkMacDownload(disk(contents), resolved);
    assert.ok(match.includes('v0.4.17') && match.includes(chip));
    assert.ok(match.includes(resolved.assets[id].name));
    assert.doesNotMatch(match, /wzyrm \(1\)|safe to open/i);
  }
  assert.match(await checkMacDownload(disk('bad'), resolved), /doesn’t match.*Don’t open/);
  assert.match(await checkMacDownload({ size: 1 }, resolved), /doesn’t match/);
  delete resolved.assets.intel.sha256;
  assert.match(await checkMacDownload(disk('arm'), resolved), /Apple silicon/);
  assert.match(await checkMacDownload(disk('x64'), resolved), /unavailable/);
  resolved.assets.silicon.size = 300 * 1024 * 1024;
  assert.match(await checkMacDownload({ size: resolved.assets.silicon.size }, resolved), /unavailable/);
});

test('a live response cannot replace a pinned Mac checksum or reuse it for a new release', async () => {
  const same = release();
  same.assets[0].digest = 'sha256:' + '0'.repeat(64);
  assert.equal(resolveRelease(same).assets.silicon.sha256, fallback.assets.silicon.sha256);
  for (const digest of [undefined, null, 'sha256:bad', 'md5:' + '0'.repeat(64)]) {
    const newer = release('0.4.17');
    newer.assets[0].digest = digest;
    const resolved = resolveRelease(newer);
    assert.equal(resolved.assets.silicon.sha256, undefined);
    assert.match(await checkMacDownload({ size: newer.assets[0].size }, resolved), /unavailable/);
  }
});

test('only stable, valid versions at or above the fallback qualify', () => {
  for (const version of ['0.4.16', '0.4.17', '0.10.1', '1.0.0']) {
    assert.equal(resolveRelease(release(version)).tag, 'v' + version);
  }
  for (const version of ['0.3.99', '0.4.15', '0.4', '0.4.16-beta.2', '0.04.16', '1.0.0/other', '1.1.9007199254740992']) {
    assert.equal(resolveRelease(release(version)), fallback, version);
  }
  for (const data of [null, {}, { ...release(), draft: true }, { ...release(), prerelease: true }]) {
    assert.equal(resolveRelease(data), fallback);
  }
});

test('partial uploads, duplicates and mismatched URLs fall back as a whole', () => {
  for (const [i, key] of keys.entries()) {
    const data = release();
    const list = data.assets;
    const [asset] = list.splice(i, 1);
    assert.equal(resolveRelease(data), fallback, key);
    for (const patch of [
      { state: 'new' }, { size: 0 }, { size: '100' },
      { browser_download_url: asset.browser_download_url.replace('github.com', 'example.org') },
      { browser_download_url: asset.browser_download_url.replace('/v0.4.16/', '/v0.4.15/') }
    ]) {
      list.push({ ...asset, ...patch });
      assert.equal(resolveRelease(data), fallback, key);
      list.pop();
    }
    list.push(asset, asset);
    assert.equal(resolveRelease(data), fallback, key);
  }
});

test('the public lookup omits credentials and tolerates offline, limited and malformed responses', async t => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json(release('0.4.17')));
  assert.equal((await latestRelease()).tag, 'v0.4.17');
  const [url, options] = fetch.mock.calls[0].arguments;
  assert.equal(url, endpoint);
  assert.equal(options.credentials, 'omit');
  assert.equal(options.referrerPolicy, 'no-referrer');
  assert.equal(options.redirect, 'error');
  assert.ok(options.signal instanceof AbortSignal);
  fetch.mock.mockImplementation(async () => new Response(null, { status: 403 }));
  assert.equal(await latestRelease(), fallback);
  fetch.mock.mockImplementation(async () => new Response('<html>'));
  assert.equal(await latestRelease(), fallback);
  fetch.mock.mockImplementation(async () => { throw new TypeError('Offline'); });
  assert.equal(await latestRelease(), fallback);
});
