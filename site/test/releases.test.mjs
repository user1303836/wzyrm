import assert from 'node:assert/strict';
import test from 'node:test';
import { endpoint, fallback, fileSize, latestRelease, repository, resolveRelease } from '../public/assets/releases.js';
import { release } from './release.mjs';

const keys = ['silicon', 'intel', 'windows', 'msi', 'linux', 'deb', 'android', 'extension', 'checksums'];

test('the static v0.4.27 links match the release file names', () => {
  assert.equal(fallback.tag, 'v0.4.27');
  const { assets } = release('0.4.27');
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
  assert.equal(resolved.tag, 'v0.4.27');
  assert.equal(Object.keys(resolved.assets).length, keys.length);
  for (const [i, id] of keys.entries()) {
    const { name, size, browser_download_url: url, digest } = published[i];
    const expected = { name, size, url };
    if (digest) expected.sha256 = digest.slice(7);
    assert.deepEqual(resolved.assets[id], expected);
    assert.deepEqual(fallback.assets[id], expected);
  }
  assert.equal(fileSize(resolved.assets.silicon.size), '27 MB');
  assert.equal(fileSize(resolved.assets.extension.size), '72 KB');
});

test('adding a standalone install.sh asset leaves the platform catalog unchanged', () => {
  const data = release();
  const before = resolveRelease(data);
  data.assets.unshift({
    name: 'install.sh', state: 'uploaded', size: 9500,
    browser_download_url: `${repository}/releases/download/${data.tag_name}/install.sh`
  });
  const after = resolveRelease(data);
  assert.notEqual(after, fallback);
  assert.deepEqual(after, before);
});

test('a live response cannot replace a pinned Mac checksum or reuse it for a new release', () => {
  const same = release();
  same.assets[0].digest = 'sha256:' + '0'.repeat(64);
  assert.equal(resolveRelease(same).assets.silicon.sha256, fallback.assets.silicon.sha256);
  for (const digest of [undefined, null, 'sha256:bad', 'md5:' + '0'.repeat(64)]) {
    const newer = release('0.4.28');
    newer.assets[0].digest = digest;
    const resolved = resolveRelease(newer);
    assert.equal(resolved.assets.silicon.sha256, undefined);
  }
});

test('only stable, valid versions at or above the fallback qualify', () => {
  for (const version of ['0.4.27', '0.4.28', '0.10.1', '1.0.0']) {
    assert.equal(resolveRelease(release(version)).tag, 'v' + version);
  }
  for (const version of ['0.3.99', '0.4.26', '0.4', '0.4.27-beta.2', '0.04.27', '1.0.0/other', '1.1.9007199254740992']) {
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
      { browser_download_url: asset.browser_download_url.replace('/v0.4.27/', '/v0.4.26/') }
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
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json(release('0.4.28')));
  assert.equal((await latestRelease()).tag, 'v0.4.28');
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
