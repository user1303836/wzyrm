import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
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

test('URLs copied from attachment actions exclude the token and preserve other parameters', () => {
  const path = '/api/v1/attachments/file/content';
  assert.equal(api.resolveAssetUrl(path), 'https://hub.test' + path);
  assert.equal(api.resolveAssetUrl(path + '?download=1&token=old#part'), 'https://hub.test' + path + '?download=1#part');
  assert.equal(new URL(api.getDownloadUrl(path)).searchParams.get('token'), 'private');
  assert.equal(api.authenticatedAssetUrl('https://other.test' + path), 'https://other.test' + path);
});
