import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import { registerHooks } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';

const hooks = registerHooks({
  resolve(specifier, context, next) {
    if (specifier.endsWith('/api.ts')) return { ...next(specifier, context), format: 'module-typescript' };
    if (specifier !== '@raycast/api') return next(specifier, context);
    const stub = 'export const getPreferenceValues = () => ({hubUrl:"https://hub.test",apiToken:"private"})';
    return { url: 'data:text/javascript,' + encodeURIComponent(stub), shortCircuit: true };
  }
});
const api = await import('../src/lib/api.ts');
hooks.deregister();

test('pasted hub links and bare Tailnet IPs resolve to usable base URLs', () => {
  assert.equal(api.normalizeHubUrl('https://desk.test/base/?token=private#channel/music'), 'https://desk.test/base');
  assert.equal(api.normalizeHubUrl('100.64.0.1:7433'), 'http://100.64.0.1:7433');
  assert.equal(api.normalizeHubUrl('100.127.10.2:7433/'), 'http://100.127.10.2:7433');
  assert.equal(api.normalizeHubUrl('100.128.0.1:7433'), 'https://100.128.0.1:7433');
  assert.equal(api.normalizeHubUrl('https://100.100.0.1:7433'), 'https://100.100.0.1:7433');
});

test('URLs copied from attachment actions exclude the token and preserve other parameters', () => {
  const path = '/api/v1/attachments/file/content';
  assert.equal(api.resolveAssetUrl(path), 'https://hub.test' + path);
  assert.equal(api.resolveAssetUrl(path + '?download=1&token=old#part'), 'https://hub.test' + path + '?download=1#part');
  assert.equal(new URL(api.getDownloadUrl(path)).searchParams.get('token'), 'private');
  assert.equal(api.authenticatedAssetUrl('https://other.test' + path), 'https://other.test' + path);
});

test('a partial download is never opened or reused, and retries stream to the original filename', async t => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'wzyrm-raycast-test-'));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  t.mock.method(os, 'tmpdir', () => root);
  const file = {
    id: 'abc', filename: 'studio.wav', size_bytes: 6, storage_mode: 'managed',
    content_url: '/api/v1/attachments/abc/content'
  };
  let calls = 0;
  t.mock.method(globalThis, 'fetch', async (url, { headers }) => {
    assert.equal(headers.Authorization, 'Bearer private');
    const response = new Response(++calls === 1 ? 'abc' : 'abcdef');
    if (calls > 1) response.arrayBuffer = () => assert.fail('buffered entire response');
    return response;
  });
  await assert.rejects(api.downloadAttachmentToTemp(file), /incomplete/i);
  const result = await api.downloadAttachmentToTemp(file);
  assert.equal(path.basename(result), file.filename);
  assert.equal(await fs.readFile(result, 'utf8'), 'abcdef');
  assert.deepEqual(await fs.readdir(path.dirname(result)), [file.filename]);
  assert.equal(await api.downloadAttachmentToTemp(file), result);
  assert.equal(calls, 2);
  await fs.writeFile(result, 'abc');
  assert.equal(await fs.readFile(await api.downloadAttachmentToTemp(file), 'utf8'), 'abcdef');
  assert.equal(calls, 3);
});
