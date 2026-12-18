import assert from 'node:assert/strict';
import test from 'node:test';
import { endpoint, fallback, fileSize, latestRelease, resolveRelease } from '../public/assets/releases.js';
import { release } from './release.mjs';

const keys = ['silicon', 'intel', 'windows', 'msi', 'linux', 'deb', 'android', 'extension', 'checksums'];

test('the static v0.4.6 links match the release file names', () => {
  assert.equal(fallback.tag, 'v0.4.6');
  const { assets } = release('0.4.6');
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
  assert.equal(resolved.tag, 'v0.4.6');
  assert.equal(Object.keys(resolved.assets).length, keys.length);
  for (const [i, id] of keys.entries()) {
    const { name, size, browser_download_url: url } = published[i];
    assert.deepEqual(resolved.assets[id], { name, size, url });
  }
  assert.equal(fileSize(resolved.assets.silicon.size), '22 MB');
  assert.equal(fileSize(resolved.assets.extension.size), '53 KB');
});

test('only stable, valid versions at or above the fallback qualify', () => {
  for (const version of ['0.4.6', '0.4.10', '0.10.1', '1.0.0']) {
    assert.equal(resolveRelease(release(version)).tag, 'v' + version);
  }
  for (const version of ['0.3.99', '0.4.5', '0.4', '0.4.6-beta.2', '0.04.6', '1.0.0/other', '1.1.9007199254740992']) {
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
      { browser_download_url: asset.browser_download_url.replace('/v0.4.6/', '/v0.4.5/') }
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
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json(release('0.4.7')));
  assert.equal((await latestRelease()).tag, 'v0.4.7');
  const [url, options] = fetch.mock.calls[0].arguments;
  assert.equal(url, endpoint);
  assert.equal(options.credentials, 'omit');
  assert.equal(options.referrerPolicy, 'no-referrer');
  assert.ok(options.signal instanceof AbortSignal);
  fetch.mock.mockImplementation(async () => new Response(null, { status: 403 }));
  assert.equal(await latestRelease(), fallback);
  fetch.mock.mockImplementation(async () => new Response('<html>'));
  assert.equal(await latestRelease(), fallback);
  fetch.mock.mockImplementation(async () => { throw new TypeError('Offline'); });
  assert.equal(await latestRelease(), fallback);
});
