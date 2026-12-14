import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fileTags, isTagDelimiter, matchedAttachments, parseTags, taggedItem } from '../src/lib/tags.ts';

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

const post = {
  tags: [{ name: 'Shoot' }],
  attachments: Array.from({ length: 9 }, (_, index) => ({
    id: String(index), kind: index === 4 ? 'video' : 'image',
    tags: [1, 4, 7].includes(index) ? [{ name: 'Pick' }, { name: 'shoot' }] : undefined
  }))
};

test('tile tags omit inherited names, ignore case, and leave untagged files bare', () => {
  assert.deepEqual(fileTags(post, post.attachments[1]), [{ name: 'Pick' }]);
  assert.deepEqual(fileTags(post, post.attachments[2]), []);
  assert.equal(post.attachments[1].tags.length, 2);
});

test('live tag updates preserve siblings for Show all and narrow the visible files', () => {
  const hit = taggedItem(post, ['shoot', 'PICK']);
  assert.equal(hit.attachments.length, 9);
  assert.deepEqual(matchedAttachments(hit).map(file => file.id), ['1', '4', '7']);
  assert.deepEqual(taggedItem(post, ['pick'], ['image']).matched_attachment_ids, ['1', '7']);
  assert.deepEqual(taggedItem(post, ['shoot'], ['video']).matched_attachment_ids, ['4']);
  assert.equal(taggedItem(post, ['pick'], ['audio']), null);
  assert.equal(taggedItem(post, ['other']), null);
  assert.equal(taggedItem(post, ['shoot']), post);
  assert.equal(matchedAttachments(post).length, 9);
  assert.equal(matchedAttachments({ ...post, matched_attachment_ids: [] }).length, 9);
  assert.equal(matchedAttachments({ ...post, matched_attachment_ids: ['removed'] }).length, 0);
  assert.equal(taggedItem({ tags: post.tags }, ['shoot']).attachments, undefined);
});

test('file tags cannot be combined across siblings or widen a previous match', () => {
  const item = { attachments: [
    { id: 'a', tags: [{ name: 'red' }] }, { id: 'b', tags: [{ name: 'green' }] }
  ] };
  assert.equal(taggedItem(item, ['red', 'green']), null);
  assert.equal(taggedItem({ ...item, matched_attachment_ids: ['a'] }, ['green']), null);
});
