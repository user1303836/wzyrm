import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isTagDelimiter, parseTags } from '../src/lib/tags.ts';

test('inline tags strip leading hashes and duplicates but keep spaces and embedded hashes', () => {
  assert.deepEqual(parseTags(' #rough mix, ##rough mix, ,# , ###c#, #音楽 '), ['rough mix', 'c#', '音楽']);
  assert.deepEqual(parseTags(' , ##,  '), []);
});

test('batch tags also accept whitespace-separated lists', () => {
  assert.deepEqual(parseTags('one #two, #three\nfour\t#one', true), ['one', 'two', 'three', 'four']);
});

test('tag delimiters leave input method composition and keyboard shortcuts alone', () => {
  for (const key of ['Enter', ',']) {
    assert.equal(isTagDelimiter({ key }), true);
    assert.equal(isTagDelimiter({ key, isComposing: true }), false);
    assert.equal(isTagDelimiter({ key, defaultPrevented: true }), false);
  }
  assert.equal(isTagDelimiter({ key: ',', metaKey: true }), false);
  assert.equal(isTagDelimiter({ key: ' ' }), false);
});
