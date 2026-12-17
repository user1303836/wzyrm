import assert from 'node:assert/strict';
import { test } from 'node:test';
import { get } from 'svelte/store';
import {
  checkInterval, compareVersions, composeUpdate, createUpdates, githubUpdate, hubUpdateNotice, releaseNotes, releasesUrl
} from '../src/lib/updates.ts';

const info = { current_version: '0.3.1', platform: 'macos', arch: 'aarch64', can_install: true, reason: null };
const release = {
  tag_name: 'v0.3.2', published_at: '2026-12-15T18:00:00Z', body: '### Changes\n\n- Fix **one** item',
  html_url: 'https://example.org/', assets: [{ browser_download_url: 'https://example.org/file' }]
};
const available = {
  ...githubUpdate('0.3.1', release), can_install: true, update_id: 13,
  download_url: releasesUrl + '/download/v0.3.2/wzyrm_0.3.2_aarch64.app.tar.gz'
};

function preferences() {
  const values = new Map();
  return { getItem: key => values.get(key) ?? null, setItem: (key, value) => values.set(key, value) };
}

function desktop(overrides, storage = preferences()) {
  return createUpdates({
    getUpdaterInfo: async () => info,
    checkForUpdate: async () => available,
    installUpdate: async () => {},
    ...overrides
  }, storage);
}

test('SemVer handles release and prerelease precedence, large integers and v prefixes', () => {
  const ordered = [
    'v0.3.1', '0.3.2', '0.3.10', '0.10.1', '1.0.0-alpha', '1.0.0-alpha.1', '1.0.0-alpha.beta',
    '1.0.0-beta', '1.0.0-beta.2', '1.0.0-beta.11', '1.0.0-rc.1', '1.0.0', '1.0.1-a-b',
    '1.0.1-rc.9007199254740992', '1.0.1-rc.9007199254740993'
  ];
  for (const [i, version] of ordered.entries()) {
    for (const [j, other] of ordered.entries()) assert.equal(compareVersions(version, other), Math.sign(i - j));
  }
  assert.equal(compareVersions(' v1.0.0+build.3 ', '1.0.0+456'), 0);
  assert.equal(compareVersions('0.3.2-rc.1+build.4', 'v0.3.2-rc.1'), 0);
});

test('invalid versions are never considered upgrades', () => {
  for (const value of ['', 'dev', 'latest', 'vv0.3.2', '0.3', 'v01.2.3', '1.2.3-012', '1.0.0-', '1.0.0-rc..2',
    '0.3.2/other', '1.2.3+1+', '2.0.0\nmalformed']) {
    assert.equal(compareVersions(value, '0.3.1'), null);
    assert.equal(compareVersions('0.3.1', value), null);
  }
});

test('hub notices require a strictly older hub and distinguish the local service from another computer', () => {
  assert.match(hubUpdateNotice('v0.2.0', '0.4.4', false), /hub computer.*Audio and Files/);
  assert.match(hubUpdateNotice('0.4.4-rc.1', '0.4.4', true), /restart.*wzyrmd.*this computer/);
  assert.doesNotMatch(hubUpdateNotice('0.4.2', '0.4.4', false), /Audio and Files/);
  for (const version of [undefined, 'dev', '0.5.0', '0.4.4', '0.4.4+local', '0.10.1']) {
    assert.equal(hubUpdateNotice(version, 'v0.4.4', true), '');
  }
  assert.equal(hubUpdateNotice('0.2.0', undefined, false), '');
});

test('GitHub metadata retains notes and date but cannot supply an install handle or redirect the link', () => {
  assert.deepEqual(githubUpdate('v0.3.1', release), {
    status: 'available', current_version: '0.3.1', version: '0.3.2', notes: release.body, pub_date: release.published_at,
    release_url: 'https://github.com/user1303836/wzyrm/releases/tag/v0.3.2',
    can_install: false, update_id: null, download_url: null
  });
  assert.equal(githubUpdate('0.3.2-rc.3', release).status, 'available');
  assert.equal(githubUpdate('0.3.2+local', release).status, 'up_to_date');
  assert.equal(githubUpdate('0.4.0', release).status, 'up_to_date');
  assert.equal(githubUpdate('0.3.1', { tag_name: '0.3.2' }).notes, null);
  assert.throws(() => githubUpdate('0.3.1', { tag_name: '../../' }));
});

test('plain text notes omit the install footer and the NAS command is copy-ready', () => {
  const body = release.body + '\n- See [notes](https://example.org)\n\n---\n\n### Install & Verify\nDownload links';
  assert.equal(releaseNotes(body), 'Changes\n\n- Fix one item\n- See notes');
  assert.equal(releaseNotes(null), '');
  assert.equal(composeUpdate, 'docker compose pull && docker compose up -d');
});

test('automatic checks default on, throttle across reloads for 12 hours and manual checks bypass both gates', async () => {
  const storage = preferences();
  let calls = 0;
  const native = { checkForUpdate: async () => { calls++; return available; } };
  const first = desktop(native, storage);
  assert.equal(get(first).automatic, true);
  assert.equal(checkInterval, 43200000);
  await first.check(false, 100);
  await first.check(false, 101);
  const second = desktop(native, storage);
  await second.check(false, 100 + checkInterval - 1);
  assert.equal(calls, 1);
  await second.check(false, 100 + checkInterval);
  assert.equal(calls, 2);
  second.setAutomatic(false);
  const third = desktop(native, storage);
  assert.equal(get(third).automatic, false);
  await third.check(false, 200 + 2 * checkInterval);
  assert.equal(calls, 2);
  await third.check(true, 200 + 2 * checkInterval);
  await third.check(true, 201 + 2 * checkInterval);
  assert.equal(calls, 4);
  third.setAutomatic(true);
  assert.equal(get(desktop(native, storage)).automatic, true);
});

test('blocked storage and failures still throttle attempts in memory and allow a manual retry', async () => {
  const blocked = () => { throw new Error('private browsing'); };
  let calls = 0;
  const updates = desktop({ checkForUpdate: async () => {
    if (++calls === 1) throw new Error('sensitive diagnostic');
    return available;
  } }, { getItem: blocked, setItem: blocked });
  await updates.check(false, 100);
  assert.match(get(updates).error, /Try again/);
  assert.doesNotMatch(get(updates).error, /sensitive/);
  await updates.check(false, 200);
  assert.equal(calls, 1);
  await updates.check();
  assert.equal(get(updates).error, '');
  assert.equal(get(updates).reminder, '0.3.2');
});

test('tabs share new version hints and dismissals without sharing install handles', async () => {
  const storage = preferences();
  let calls = 0;
  const tab = desktop({ checkForUpdate: async () => { calls++; return available; } }, storage);
  await tab.loadInfo();
  const other = desktop({}, storage);
  await other.check(false, 0);
  await tab.check(false, 1);
  assert.equal(calls, 0);
  tab.sync({ key: 'wzyrm_updates_available', newValue: '0.3.2' });
  assert.equal(get(tab).reminder, '0.3.2');
  assert.equal(get(tab).result, null);
  tab.sync({ key: 'wzyrm_updates_dismissed', newValue: '0.3.2' });
  assert.equal(get(tab).reminder, '');
  tab.sync({ key: 'wzyrm_updates_auto', newValue: 'false' });
  await tab.check(false, checkInterval);
  assert.equal(calls, 0);
  await tab.check(true, checkInterval);
  assert.equal(calls, 1);
  tab.sync({ key: 'wzyrm_updates_available', newValue: '0.3.3' });
  assert.equal(get(tab).reminder, '0.3.3');
  assert.equal(get(tab).result, null);
});

test('a cached reminder survives reload but cannot install, and dismissal applies to just one release', async () => {
  const storage = preferences();
  const first = desktop({}, storage);
  await first.check();
  let installs = 0;
  const second = desktop({ installUpdate: async () => { installs++; } }, storage);
  await second.loadInfo();
  assert.equal(get(second).reminder, '0.3.2');
  await second.install();
  assert.equal(installs, 0);
  second.dismiss();
  assert.equal(get(second).reminder, '');
  const third = desktop({}, storage);
  await third.loadInfo();
  await third.check();
  assert.equal(get(third).reminder, '');
  assert.equal(get(third).result.version, '0.3.2');
  const fourth = desktop({ checkForUpdate: async () => ({ ...available, version: '0.3.3' }) }, storage);
  await fourth.check();
  assert.equal(get(fourth).reminder, '0.3.3');
  const upgraded = desktop({ getUpdaterInfo: async () => ({ ...info, current_version: '0.3.3' }) }, storage);
  await upgraded.loadInfo();
  assert.equal(get(upgraded).reminder, '');
});

test('desktop checks use the local version and install only the most recently inspected handle once', async t => {
  t.mock.method(globalThis, 'fetch', () => assert.fail('desktop should use native IPC'));
  const installs = [];
  const pending = Promise.withResolvers();
  let checks = 0;
  const updates = desktop({
    checkForUpdate: async () => ({ ...available, update_id: ++checks }),
    installUpdate: id => { installs.push(id); return pending.promise; }
  });
  await updates.loadInfo();
  updates.setHubVersion('42.0.0');
  assert.equal(get(updates).current, '0.3.1');
  await updates.install();
  await updates.check();
  await updates.check();
  const installing = updates.install();
  await updates.install();
  await updates.check();
  assert.equal(checks, 2);
  assert.deepEqual(installs, [2]);
  assert.equal(get(updates).progress.percent, null);
  updates.progress({ stage: 'downloading', downloaded_bytes: 48, total_bytes: 100, percent: 48 });
  assert.equal(get(updates).progress.percent, 48);
  for (const stage of ['verifying', 'installing', 'restarting']) {
    updates.progress({ stage });
    assert.equal(get(updates).progress.stage, stage);
  }
  pending.resolve();
  await installing;
});

test('failed install keeps the release available, permits retry, and ignores late progress', async () => {
  let calls = 0;
  const updates = desktop({ installUpdate: async () => { if (++calls === 1) {
    updates.progress({ stage: 'error', message: 'Couldn’t verify the update.' });
    throw new Error('ignored duplicate');
  } } });
  await updates.check();
  await updates.install();
  updates.progress({ stage: 'installing' });
  assert.equal(get(updates).progress, null);
  assert.match(get(updates).error, /verify/);
  await updates.install();
  assert.equal(calls, 2);
  assert.equal(get(updates).error, '');
});

test('no install is possible after a failed recheck or with GitHub-only metadata', async () => {
  let calls = 0;
  const updates = desktop({
    checkForUpdate: async () => {
      if (++calls === 1) return available;
      if (calls === 2) throw new Error('offline');
      return githubUpdate('0.3.1', release);
    },
    installUpdate: () => assert.fail('unexpected installation')
  });
  await updates.check();
  await updates.check();
  assert.equal(get(updates).result, null);
  await updates.install();
  await updates.check();
  await updates.install();
  assert.equal(get(updates).result.can_install, false);
  assert.equal(get(updates).error, '');
});

test('browser waits for a known hub version, coalesces requests and never sends hub credentials', async t => {
  const pending = Promise.withResolvers();
  const mock = t.mock.method(globalThis, 'fetch', () => pending.promise);
  const updates = createUpdates(undefined, preferences());
  await updates.check(false);
  assert.equal(mock.mock.callCount(), 0);
  assert.equal(get(updates).error, '');
  updates.setHubVersion('v0.3.1');
  const first = updates.check(false);
  await updates.check();
  assert.equal(get(updates).checking, true);
  assert.equal(mock.mock.callCount(), 1);
  const [url, options] = mock.mock.calls[0].arguments;
  assert.equal(url, 'https://api.github.com/repos/user1303836/wzyrm/releases/latest');
  assert.equal(options.credentials, 'omit');
  assert.equal(options.referrerPolicy, 'no-referrer');
  assert.deepEqual(options.headers, { Accept: 'application/vnd.github+json' });
  updates.setHubVersion('0.4.0');
  pending.resolve(Response.json(release));
  await first;
  assert.deepEqual(get(updates).result, { status: 'up_to_date', current_version: '0.4.0' });
  assert.equal(get(updates).reminder, '');
});

test('browser checks suppress network, malformed response and rate-limit diagnostics and recover manually', async t => {
  const responses = [
    () => Promise.reject(new Error('network down')),
    () => new Response('slow down', { status: 429 }),
    () => Response.json({ message: 'rate limit' }, { status: 403 }),
    () => Response.json({ tag_name: 'bad' }),
    () => Response.json(release)
  ];
  t.mock.method(globalThis, 'fetch', () => responses.shift()());
  const updates = createUpdates(undefined, preferences());
  updates.setHubVersion('0.3.1');
  for (let i = 0; i < 4; i++) {
    await updates.check();
    assert.equal(get(updates).checking, false);
    assert.equal(get(updates).reminder, '');
    assert.match(get(updates).error, /Try again/);
  }
  await updates.check();
  assert.equal(get(updates).reminder, '0.3.2');
  assert.equal(get(updates).result.can_install, false);
  updates.setHubVersion('0.3.2');
  assert.equal(get(updates).reminder, '');
  assert.equal(get(updates).result, null);
});

test('teardown aborts the browser request and prevents further checks', async t => {
  const mock = t.mock.method(globalThis, 'fetch', (_, { signal }) => new Promise((_, reject) =>
    signal.addEventListener('abort', () => reject(signal.reason), { once: true })
  ));
  const updates = createUpdates(undefined, preferences());
  updates.setHubVersion('0.3.1');
  const checking = updates.check();
  updates.destroy();
  await checking;
  await updates.check();
  assert.equal(mock.mock.callCount(), 1);
  assert.equal(mock.mock.calls[0].arguments[1].signal.aborted, true);
  assert.equal(get(updates).error, '');
});
