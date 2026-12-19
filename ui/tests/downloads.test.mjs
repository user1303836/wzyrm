import { test } from 'node:test';
import assert from 'node:assert/strict';
import { installMediaTools, retryItemMedia } from '../src/lib/api.ts';
import {
  downloadStatusLabel,
  isDownloadInFlight,
  legacyMissingToolNotice,
  retryDownloadState,
  sanitizeDownloadError,
  sanitizeSetupError,
  summarizeMediaTools,
  updateDownloads
} from '../src/lib/downloads.ts';

const first = 'https://x.com/a/status/10001';
const second = 'https://x.com/a/status/10002';
const ytUrl = 'https://www.youtube.com/watch?v=dQw4w9WgXcQ';

const event = (url, status, error, extra = {}) => ({
  type: status ? 'xdl.finished' : 'xdl.started',
  item_id: 'post',
  payload: { platform_label: 'X / Twitter', url, status, error, ...extra }
});

function withStorage(t, settings = {}) {
  const storage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: { getItem: (key) => settings[key] ?? null }
  });
  t.after(() => (storage ? Object.defineProperty(globalThis, 'localStorage', storage) : delete globalThis.localStorage));
}

test('preparing transitions seamlessly to downloading and clears on completion', () => {
  const downloads = {};
  updateDownloads(downloads, {
    type: 'xdl.started',
    item_id: 'yt1',
    payload: { platform: 'youtube', platform_label: 'YouTube', url: ytUrl, phase: 'preparing' }
  });
  assert.equal(downloads.yt1.length, 1);
  assert.equal(downloads.yt1[0].status, 'preparing');
  assert.equal(isDownloadInFlight(downloads.yt1[0]), true);
  assert.equal(downloadStatusLabel(downloads.yt1[0]), 'Preparing media saving…');

  updateDownloads(downloads, {
    type: 'xdl.started',
    item_id: 'yt1',
    payload: { platform: 'youtube', platform_label: 'YouTube', url: ytUrl, phase: 'downloading' }
  });
  assert.equal(downloads.yt1.length, 1);
  assert.equal(downloads.yt1[0].status, 'downloading');
  assert.equal(isDownloadInFlight(downloads.yt1[0]), true);
  assert.equal(downloadStatusLabel(downloads.yt1[0]), 'Saving YouTube video…');

  updateDownloads(downloads, {
    type: 'xdl.finished',
    item_id: 'yt1',
    payload: { platform: 'youtube', platform_label: 'YouTube', url: ytUrl, status: 'ok' }
  });
  assert.deepEqual(downloads, {});
});

test('a no-op or successful completion clears the spinner without displaying an error', () => {
  for (const status of ['skipped', 'no_media', 'ok']) {
    const downloads = {};
    updateDownloads(downloads, event(first));
    assert.equal(downloads.post[0].status, 'downloading');
    assert.equal(downloadStatusLabel(downloads.post[0]), 'Saving from X / Twitter…');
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
    {
      url: first,
      platformLabel: 'X / Twitter',
      status: 'failed',
      error: 'This site is temporarily unavailable. Try again in a moment.',
      retryable: true
    }
  ]);
  updateDownloads(downloads, event(first));
  assert.equal(downloads.post[0].status, 'downloading');
  updateDownloads(downloads, event(first, 'ok'));
  assert.deepEqual(downloads, {});
});

test('failed downloads respect explicit retryable=false while defaulting to retryable=true', () => {
  const downloads = {};
  updateDownloads(downloads, event(ytUrl, 'failed', 'This media is private or unavailable.', {
    platform: 'youtube',
    platform_label: 'YouTube',
    retryable: false
  }));
  assert.equal(downloads.post[0].status, 'failed');
  assert.equal(downloads.post[0].retryable, false);
  assert.equal(downloads.post[0].error, 'This media is private or unavailable.');
  assert.equal(isDownloadInFlight(downloads.post[0]), false);
});

test('raw yt-dlp, ffmpeg, deno, and network errors are sanitized into calm plain English', () => {
  const rawFormatErr =
    'ERROR: [youtube] dQw4w9WgXcQ: Requested format is not available. Use --list-formats for a list of available formats';
  const sanitizedFormat = sanitizeDownloadError(rawFormatErr, 'YouTube');
  assert.equal(sanitizedFormat, 'Couldn’t save this video right now. Try again in a moment.');
  assert.doesNotMatch(sanitizedFormat, /yt-dlp|--list-formats|ffmpeg|deno/i);

  for (const ejsErr of [
    'WARNING: [youtube] No supported JavaScript runtime could be found',
    'WARNING: [youtube] Signature solving failed: Some formats may be missing',
    'ERROR: [youtube] abc: Only images are available for download',
    'ERROR: [youtube] abc: challenge solver failed for n challenge'
  ]) {
    assert.equal(
      sanitizeDownloadError(ejsErr, 'YouTube'),
      'Couldn’t save this video right now. Try again in a moment.'
    );
  }

  const rawOffline = 'install yt-dlp: Get "https://github.com/...": dial tcp: lookup github.com: no such host';
  assert.equal(
    sanitizeDownloadError(rawOffline, 'YouTube'),
    'Couldn’t connect to save this media. Check your internet connection and try again.'
  );
  assert.equal(
    sanitizeSetupError(rawOffline),
    'Couldn’t connect to finish setup. Check your internet connection and try again.'
  );

  const rawBot = 'yt-dlp failed: exit status 1: ERROR: [youtube] abc: Sign in to confirm you’re not a bot';
  assert.equal(
    sanitizeDownloadError(rawBot, 'YouTube'),
    'This site temporarily limited downloads. Try again in a moment.'
  );

  const rawPrivate = 'ERROR: [youtube] abc: Private video. Sign in if you have been granted access';
  assert.equal(sanitizeDownloadError(rawPrivate, 'YouTube'), 'This media is private or unavailable.');

  const rawTool = 'exec: "deno": executable file not found in %PATH%';
  assert.equal(
    sanitizeDownloadError(rawTool, 'YouTube'),
    'Media saving setup couldn’t finish. Check your connection and try again.'
  );
  assert.equal(
    sanitizeSetupError(rawTool),
    'Media saving setup couldn’t finish right now. Try again in a moment.'
  );

  // Clean plain-English backend and Are.na messages pass through untouched.
  assert.equal(sanitizeDownloadError('Some blocks were unavailable.', 'Are.na'), 'Some blocks were unavailable.');
  assert.equal(
    sanitizeDownloadError('Couldn’t reach YouTube right now. Try again shortly.', 'YouTube'),
    'Couldn’t reach YouTube right now. Try again shortly.'
  );
});

test('xdl.finished sanitizes raw yt-dlp CLI errors even from older hubs', () => {
  const downloads = {};
  updateDownloads(downloads, {
    type: 'xdl.finished',
    item_id: 'legacy-yt',
    payload: {
      platform: 'youtube',
      platform_label: 'YouTube',
      url: ytUrl,
      status: 'failed',
      error: 'ERROR: [youtube] abc: Requested format is not available. Use --list-formats for a list of available formats'
    }
  });
  assert.equal(downloads['legacy-yt'][0].status, 'failed');
  assert.equal(downloads['legacy-yt'][0].retryable, true);
  assert.equal(
    downloadStatusLabel(downloads['legacy-yt'][0]),
    'Couldn’t save this video right now. Try again in a moment.'
  );
});

test('an item-wide finish from an older hub clears pending and active downloads', () => {
  const downloads = { post: [{ platformLabel: 'media', status: 'downloading' }] };
  updateDownloads(downloads, event(first));
  assert.equal(downloads.post.length, 1);
  updateDownloads(downloads, { type: 'xdl.finished', payload: { item_id: 'post', status: 'skipped' } });
  assert.deepEqual(downloads, {});
});

test('legacy xdl.missing_tool clears target pending retry without affecting others and uses jargon-free notice', () => {
  const downloads = { post: [{ platformLabel: 'media', status: 'downloading' }] };
  updateDownloads(downloads, { ...event(first), item_id: 'other' });
  updateDownloads(downloads, {
    type: 'xdl.missing_tool',
    payload: { item_id: 'post', platform: 'youtube', platform_label: 'YouTube', url: second }
  });
  assert.equal(downloads.post, undefined);
  assert.equal(downloads.other[0].status, 'downloading');

  const notice = legacyMissingToolNotice({ platform: 'youtube', platform_label: 'YouTube' });
  assert.equal(notice.message, 'Set up media saving to save YouTube links automatically');
  assert.equal(notice.actionLabel, 'Set up media saving');
  assert.doesNotMatch(`${notice.message} ${notice.actionLabel}`, /yt-dlp|ffmpeg|deno/i);
});

test('retryDownloadState uses preparing when tools are missing or installing, and downloading when ready or Are.na', () => {
  const prev = { platform: 'youtube', platformLabel: 'YouTube', status: 'failed', error: 'Offline' };
  assert.deepEqual(
    retryDownloadState(prev, { media_tools_ready: false, media_tools_installing: false }, false),
    { platform: 'youtube', platformLabel: 'YouTube', status: 'preparing' }
  );
  assert.deepEqual(
    retryDownloadState(prev, { media_tools_ready: false, media_tools_installing: true }, false),
    { platform: 'youtube', platformLabel: 'YouTube', status: 'preparing' }
  );
  assert.deepEqual(
    retryDownloadState(prev, { media_tools_ready: true, media_tools_installing: false }, false),
    { platform: 'youtube', platformLabel: 'YouTube', status: 'downloading' }
  );
  assert.deepEqual(
    retryDownloadState(null, { media_tools_ready: false, media_tools_installing: false }, true),
    { platform: 'arena', platformLabel: 'Are.na', status: 'downloading' }
  );
  assert.equal(
    downloadStatusLabel(retryDownloadState(null, { media_tools_ready: true }, true)),
    'Archiving Are.na…'
  );
});

test('retryItemMedia posts to /api/v1/items/{id}/retry-media', async (t) => {
  withStorage(t, { wzyrm_hub_url: 'http://127.0.0.1:7433', wzyrm_token: 'tok' });
  const req = t.mock.method(globalThis, 'fetch', async () => Response.json({ ok: true, item_id: 'item/1' }));
  const res = await retryItemMedia('item/1');
  assert.deepEqual(res, { ok: true, item_id: 'item/1' });
  assert.equal(req.mock.callCount(), 1);
  const [url, options] = req.mock.calls[0].arguments;
  assert.equal(url, 'http://127.0.0.1:7433/api/v1/items/item%2F1/retry-media');
  assert.equal(options.method, 'POST');
  assert.equal(options.headers.Authorization, 'Bearer tok');
});

test('installMediaTools calls unified endpoint and falls back to /api/v1/tools/ytdlp/install on 404 for legacy hubs', async (t) => {
  withStorage(t, { wzyrm_hub_url: 'http://127.0.0.1:7433' });
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    calls.push({ url, method: options.method, body: JSON.parse(options.body) });
    if (url.endsWith('/api/v1/tools/media/install')) {
      return Response.json({ ok: true, ready: true, js_runtime_enabled: true, js_runtime_name: 'deno' });
    }
    throw new Error(`unexpected url ${url}`);
  });
  const unified = await installMediaTools({ retryItemId: 'post-1', forceUpdate: true });
  assert.equal(unified.ready, true);
  assert.deepEqual(calls[0], {
    url: 'http://127.0.0.1:7433/api/v1/tools/media/install',
    method: 'POST',
    body: { retry_item_id: 'post-1', item_id: 'post-1', force_update: true }
  });

  const legacyCalls = [];
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    legacyCalls.push({ url, body: JSON.parse(options.body) });
    if (url.endsWith('/api/v1/tools/media/install')) {
      return Response.json({ error: 'not found' }, { status: 404 });
    }
    return Response.json({ ok: true, installed: true, managed: true, version: '2026.01.01' });
  });
  const legacy = await installMediaTools({ retryItemId: 'post-2' });
  assert.equal(legacy.ok, true);
  assert.equal(legacy.ready, true);
  assert.equal(legacy.version, '2026.01.01');
  assert.deepEqual(legacyCalls, [
    { url: 'http://127.0.0.1:7433/api/v1/tools/media/install', body: { retry_item_id: 'post-2', item_id: 'post-2' } },
    { url: 'http://127.0.0.1:7433/api/v1/tools/ytdlp/install', body: { retry_item_id: 'post-2' } }
  ]);

  const forbiddenCalls = [];
  t.mock.method(globalThis, 'fetch', async (url) => {
    forbiddenCalls.push(url);
    return Response.json({ error: 'owner required' }, { status: 403 });
  });
  await assert.rejects(installMediaTools(), (err) => err?.status === 403);
  assert.deepEqual(forbiddenCalls, ['http://127.0.0.1:7433/api/v1/tools/media/install']);
});

test('summarizeMediaTools keeps primary labels jargon-free while tucking tool metadata into detailsTooltip', () => {
  const passive = summarizeMediaTools({
    media_tools_ready: false,
    media_tools_installing: true,
    ytdlp_enabled: false,
    ffmpeg_enabled: false,
    js_runtime_enabled: false
  });
  assert.equal(passive.installing, true);
  assert.equal(passive.needsSetup, false);
  assert.equal(passive.statusLabel, 'Setting up automatically…');
  assert.doesNotMatch(passive.statusLabel, /yt-dlp|ffmpeg|deno/i);

  const ready = summarizeMediaTools({
    media_tools_ready: true,
    media_tools_installing: false,
    ytdlp_enabled: true,
    ytdlp_managed: true,
    ytdlp_version: '2026.03.17',
    ffmpeg_enabled: true,
    js_runtime_enabled: true,
    js_runtime_name: 'deno'
  });
  assert.equal(ready.ready, true);
  assert.equal(ready.canUpdate, true);
  assert.equal(ready.statusLabel, 'Ready');
  assert.equal(ready.detailsTooltip, 'yt-dlp 2026.03.17 · ffmpeg ready · deno ready');

  const upgradingPartial = summarizeMediaTools({
    media_tools_ready: false,
    media_tools_installing: false,
    ytdlp_enabled: true,
    ffmpeg_enabled: false,
    js_runtime_enabled: false
  });
  assert.equal(upgradingPartial.ready, false);
  assert.equal(upgradingPartial.needsSetup, true);
  assert.equal(upgradingPartial.statusLabel, 'Setup needed');

  const legacyHub = summarizeMediaTools({
    ytdlp_enabled: true,
    ytdlp_managed: false,
    ffmpeg_enabled: true
  });
  assert.equal(legacyHub.ready, true);
  assert.equal(legacyHub.canUpdate, false);
  assert.equal(legacyHub.statusLabel, 'Ready');
  assert.equal(legacyHub.detailsTooltip, 'yt-dlp ready (system) · ffmpeg ready');
});
