import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import test from 'node:test';
import { publishCask, renderCask } from './render-homebrew-cask.mjs';

const arm = 'a1'.repeat(32);
const intel = 'b2'.repeat(32);
const sums = (v = '1.2.3') => [
  intel + ' *wzyrm_' + v + '_x64.dmg',
  arm + '  wzyrm_' + v + '_aarch64.dmg.sig',
  arm.toUpperCase() + '  wzyrm_' + v + '_aarch64.dmg',
  ''
].join('\r\n');

test('the cask selects one pinned DMG per CPU, without changing security settings or deleting user data', () => {
  const cask = renderCask('v1.2.3', sums());
  assert.equal(cask, renderCask('1.2.3', sums()));
  assert.ok(cask.includes('arch arm: "aarch64", intel: "x64"'));
  assert.ok(cask.includes('version "1.2.3"'));
  assert.ok(cask.includes('sha256 arm:   "' + arm + '",\n         intel: "' + intel + '"'));
  assert.ok(cask.includes('url "https://github.com/user1303836/wzyrm/releases/download/v#{version}/wzyrm_#{version}_#{arch}.dmg"'));
  assert.ok(cask.includes('depends_on macos: :ventura'));
  assert.match(cask, /^  app "wzyrm\.app"$/m);
  assert.doesNotMatch(cask, /:no_check|quarantine|xattr|postflight|preflight|system_command|sudo|zap|uninstall|\.wzyrm\//);
  const ruby = spawnSync('ruby', ['-c'], { input: cask, encoding: 'utf8' });
  if (ruby.error?.code !== 'ENOENT') assert.equal(ruby.status, 0, ruby.stderr);
});

test('untrusted versions and manifest fields cannot become Ruby source', () => {
  for (const tag of ['v1.2.3-beta', '01.2.3', '1.2', 'v1.2.3\n', 'v1.2.3"\nend', '1.2.3#{x}', '../1.2.3']) {
    assert.throws(() => renderCask(tag, sums()), /stable version/);
  }
  for (const manifest of ['', sums('1.2.4'), sums() + sums(), sums().replace(intel, '0'.repeat(63)),
    sums().replace(intel, 'g'.repeat(64)), sums().replace(intel, '#{bad}'), sums().replace('.dmg', '.dmg injected')]) {
    assert.throws(() => renderCask('1.2.3', manifest), /checksum/);
  }
});

function oldFile(version, content = renderCask(version, sums(version))) {
  return Response.json({ type: 'file', encoding: 'base64', sha: 'c'.repeat(40), content: Buffer.from(content).toString('base64') });
}

function mockApi(...responses) {
  const calls = [];
  const send = async (url, init) => {
    assert.equal(url, 'https://api.github.com/repos/user1303836/homebrew-tap/contents/Casks/wzyrm.rb');
    assert.equal(init.redirect, 'error');
    assert.equal(init.headers.Authorization, 'Bearer test-token');
    calls.push(init);
    return responses.shift() ?? assert.fail('unexpected request');
  };
  return { calls, send };
}

test('unset token is a no-op, stable uploads create or update only the pinned cask', async () => {
  const { send } = mockApi();
  assert.match(await publishCask('v1.2.3', sums(), '', send), /disabled/);
  await assert.rejects(publishCask('v1.2.3-rc', sums(), 'test-token', send), /stable/);
  for (const create of [true, false]) {
    const api = mockApi(create ? new Response(null, { status: 404 }) : oldFile('1.2.9'), new Response());
    await publishCask('v1.2.10', sums('1.2.10'), 'test-token', api.send);
    assert.deepEqual(api.calls.map(call => call.method), ['GET', 'PUT']);
    const change = JSON.parse(api.calls[1].body);
    assert.equal(change.sha, create ? undefined : 'c'.repeat(40));
    assert.equal(Buffer.from(change.content, 'base64').toString(), renderCask('1.2.10', sums('1.2.10')));
  }
});

test('replays are idempotent and old or conflicting releases never overwrite a newer pin', async () => {
  for (const previous of ['1.2.3', '1.2.10', '2.0.0']) {
    const api = mockApi(oldFile(previous));
    await publishCask('1.2.3', sums(), 'test-token', api.send);
    assert.deepEqual(api.calls.map(call => call.method), ['GET']);
  }
  for (const details of [oldFile('1.2.3', 'invalid'), oldFile('1.2.3', renderCask('1.2.3', sums()) + 'changed'),
    Response.json({ type: 'symlink' }), new Response(null, { status: 403 })]) {
    const api = mockApi(details);
    await assert.rejects(publishCask('1.2.3', sums(), 'test-token', api.send), /tap|cask/);
    assert.equal(api.calls.length, 1);
  }
  const conflict = mockApi(oldFile('1.0.1'), new Response(null, { status: 409 }));
  await assert.rejects(publishCask('1.2.3', sums(), 'test-token', conflict.send), /409/);
  assert.equal(conflict.calls.length, 2);
});
