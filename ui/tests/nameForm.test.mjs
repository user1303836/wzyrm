import assert from 'node:assert/strict';
import { test } from 'node:test';
import { nameForm, submitName, unchangedForm, savedViewPatch } from '../src/lib/nameForm.ts';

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

test('late saves cannot dismiss a replaced view form or edits made in flight', () => {
  const form = { isConnected: true };
  let query = 'field', sort = 'newest';
  const unchanged = unchangedForm({ currentTarget: form }, () => ['Recordings', query, sort]);
  assert.ok(unchanged());
  query = 'field spring 2026';
  assert.ok(!unchanged());
  query = 'field';
  sort = 'oldest';
  assert.ok(!unchanged());
  sort = 'newest';
  form.isConnected = false;
  assert.ok(!unchanged());
});

test('saved view edits omit unchanged fields to preserve another window’s edits', () => {
  const view = { name: 'Recordings', query: 'field' };
  assert.deepEqual(savedViewPatch(view, 'Studio', 'field'), { name: 'Studio' });
  assert.deepEqual(savedViewPatch(view, 'Recordings', 'field spring'), { query: 'field spring' });
  assert.deepEqual(savedViewPatch(view, 'Recordings', 'field'), {});
});

test('a routing rule save preserves the next condition, destination or tags', () => {
  const fields = ['Quote', '', 'note', '', '', 'lake', 'notes', 'atlas'];
  const unchanged = unchangedForm({ currentTarget: { isConnected: true } }, () => [...fields]);
  for (const index of [0, 5, 6, 7]) {
    const previous = fields[index];
    fields[index] = 'next';
    assert.ok(!unchanged());
    fields[index] = previous;
  }
});
