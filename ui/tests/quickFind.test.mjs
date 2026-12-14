import { test } from 'node:test';
import assert from 'node:assert/strict';
import { matchingAttachments, rememberUse, searchTerms, splitByDevice, usedTargets } from '../src/lib/quickFind.ts';

const item = { attachments: [
  { id: 'a', kind: 'image', filename: 'cover.png' },
  { id: 'b', kind: 'audio', filename: 'Bass Loop.wav' },
  { id: 'c', kind: 'image', filename: 'final-study.jpg', extracted_text: 'Marble room' }
] };

test('targets filenames, extension, OCR, kind aliases and quoted matches independently of attachment order', () => {
  for (const [query, expected] of [
    ['loop', ['b']], ['"Bass Loop" in:#ideas', ['b']], ['type:music', ['b']], ['type:media', ['a', 'c']],
    ['ext:.jpg', ['c']], ['extension:wav', ['b']], ['has:photo marble', ['c']],
    ['"final study"', ['c']], ['type:image ext:png', ['a']], ['#work pinned:true', ['a', 'b', 'c']], ['', ['a', 'b', 'c']]
  ]) assert.deepEqual(matchingAttachments(item, query).map((file) => file.id), expected, query);
  assert.deepEqual(searchTerms('in:#audio tag:mix "bass loop" #work drum'), ['bass loop', 'drum']);
  assert.deepEqual(matchingAttachments({}, 'anything'), []);
});

test('from other devices is case-insensitive, preserves recency and never duplicates results', () => {
  const items = [' Phone ', 'MAC', 'mac', 'phone', undefined, '', 'laptop', 's25', 's25'].map((source_device, id) => ({ source_device, id }));
  const { other, recent } = splitByDevice(items, ' mac ');
  assert.deepEqual(other.map((it) => it.id), [0, 3, 6, 7]);
  assert.deepEqual(recent.map((it) => it.id), [1, 2, 4, 5, 8]);
});

test('usage history stores only identifiers, is bounded, deduplicated, and scoped per library', () => {
  const values = new Map();
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: { getItem: (key) => values.get(key), setItem: (key, value) => values.set(key, value) }
  });
  try {
    rememberUse(null, 'unknown');
    assert.equal(values.size, 0);
    for (let i = 0; i < 12; i++) rememberUse('A', String(i));
    rememberUse('A', '9', 'b');
    rememberUse('B', '9', 'a');
    assert.equal(usedTargets('A').length, 8);
    assert.deepEqual(usedTargets('A')[0], { id: '9', attachmentId: 'b' });
    assert.deepEqual(usedTargets('B'), [{ id: '9', attachmentId: 'a' }]);
    assert.equal(usedTargets('A').filter((entry) => entry.id === '9').length, 1);
    for (const key of values.keys()) values.set(key, '{invalid');
    assert.deepEqual(usedTargets('A'), []);
  } finally {
    delete globalThis.localStorage;
  }
});
