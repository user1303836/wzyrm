import { test } from 'node:test';
import assert from 'node:assert/strict';
import { updateDownloads } from '../src/lib/downloads.ts';

const first = 'https://x.com/a/status/10001';
const second = 'https://x.com/a/status/10002';
const event = (url, status, error) => ({
  type: status ? 'xdl.finished' : 'xdl.started',
  item_id: 'post',
  payload: { platform_label: 'X / Twitter', url, status, error }
});

test('a no-op or successful completion clears the spinner without displaying an error', () => {
  for (const status of ['skipped', 'no_media', 'ok']) {
    const downloads = {};
    updateDownloads(downloads, event(first));
    assert.equal(downloads.post[0].status, 'downloading');
    updateDownloads(downloads, event(first, status));
    assert.deepEqual(downloads, {});
  }
});

test('a text-only link leaves a sibling failure retryable until its own retry finishes', () => {
  const downloads = {};
  updateDownloads(downloads, event(first));
  updateDownloads(downloads, event(first, 'failed', 'HTTP 503'));
  updateDownloads(downloads, event(second));
  updateDownloads(downloads, event(second, 'skipped'));
  assert.deepEqual(downloads.post, [
    { url: first, platformLabel: 'X / Twitter', status: 'failed', error: 'HTTP 503' }
  ]);
  updateDownloads(downloads, event(first));
  assert.equal(downloads.post[0].status, 'downloading');
  updateDownloads(downloads, event(first, 'ok'));
  assert.deepEqual(downloads, {});
});

test('an item-wide finish from an older hub clears pending and active downloads', () => {
  const downloads = { post: [{ platformLabel: 'media', status: 'downloading' }] };
  updateDownloads(downloads, event(first));
  assert.equal(downloads.post.length, 1);
  updateDownloads(downloads, { type: 'xdl.finished', payload: { item_id: 'post', status: 'skipped' } });
  assert.deepEqual(downloads, {});
});

test('an install prompt ends a pending retry without affecting another item', () => {
  const downloads = { post: [{ platformLabel: 'media', status: 'downloading' }] };
  updateDownloads(downloads, { ...event(first), item_id: 'other' });
  updateDownloads(downloads, { type: 'xdl.missing_tool', payload: { item_id: 'post', url: second } });
  assert.equal(downloads.post, undefined);
  assert.equal(downloads.other[0].status, 'downloading');
});
