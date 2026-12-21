import assert from 'node:assert/strict';
import { test } from 'node:test';
import { nameForm, submitName } from '../src/lib/nameForm.ts';

test('double Enter creates one thread and a late response belongs only to the old form', async () => {
  const original = nameForm();
  original.name = ' testsprint ';
  const pending = Promise.withResolvers();
  const calls = [];
  const create = name => { calls.push(name); return pending.promise; };
  const first = submitName(original, create);
  assert.equal(original.busy, true);
  assert.equal(await submitName(original, create), undefined);
  const current = nameForm();
  assert.equal(current.name, '');
  current.name = 'Notes thread';
  pending.resolve('thread-id');
  assert.deepEqual(await first, { result: 'thread-id' });
  assert.deepEqual(calls, ['testsprint']);
  assert.deepEqual(current, { name: 'Notes thread', busy: false, error: '' });
});

test('channel and category errors retain the name for a single retry', async () => {
  const form = nameForm();
  form.name = 'general';
  assert.equal(await submitName(form, async () => { throw new Error('already exists'); }), undefined);
  assert.deepEqual(form, { name: 'general', busy: false, error: 'already exists' });
  form.name = 'works';
  assert.deepEqual(await submitName(form, async () => {}), { result: undefined });
  assert.equal(form.error, '');
});
