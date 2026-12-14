import assert from 'node:assert/strict';
import { test } from 'node:test';
import { appendAssetQueryParam } from '../src/lib/assetUrl.ts';

test('appendAssetQueryParam appends cleanly to plain, parameterized, and hashed URLs', () => {
  assert.equal(
    appendAssetQueryParam('/api/v1/attachments/abc/content', 'cors', '1'),
    '/api/v1/attachments/abc/content?cors=1'
  );
  assert.equal(
    appendAssetQueryParam('http://127.0.0.1:7433/api/v1/attachments/abc/content?token=t1', 'cors', '1'),
    'http://127.0.0.1:7433/api/v1/attachments/abc/content?token=t1&cors=1'
  );
  assert.equal(
    appendAssetQueryParam('/api/v1/attachments/abc/content?start_ms=100&end_ms=200#t=1', 'retry', '2'),
    '/api/v1/attachments/abc/content?start_ms=100&end_ms=200&retry=2#t=1'
  );
});

test('appendAssetQueryParam leaves empty, blob, and data URLs untouched', () => {
  assert.equal(appendAssetQueryParam('', 'cors', '1'), '');
  assert.equal(appendAssetQueryParam('blob:tauri://localhost/1234', 'cors', '1'), 'blob:tauri://localhost/1234');
  assert.equal(appendAssetQueryParam('data:image/png;base64,AAAA', 'retry', '1'), 'data:image/png;base64,AAAA');
});
