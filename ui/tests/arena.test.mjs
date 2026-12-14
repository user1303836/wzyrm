import { test } from 'node:test';
import assert from 'node:assert/strict';
import { itemTitle } from '../src/lib/quickFind.ts';
import {
  arenaCaption, arenaCollections, arenaCounts, arenaFilters, arenaURL, blockMatches, blockTitle, blockURL,
  collectionLink, hasArenaLink
} from '../src/lib/arena.ts';

const board = {
  slug: 'hardware', title: 'Hardware', owner: 'designer', url: 'https://www.are.na/designer/hardware',
  thread_id: 't1', archived_blocks: 84, total_blocks: 84, downloaded_files: 79, preview_attachment_ids: ['one', 'two']
};

test('a collection replaces just its channel link and preserves the rest of the post', () => {
  const url = 'http://are.na/designer/hardware/?view=grid#top';
  const post = { metadata: { arena_collection: board }, body: 'A study\n' + url + '\nhttps://example.org/notes' };
  const collections = arenaCollections(post);
  assert.deepEqual(collections, [board]);
  assert.equal(arenaCaption(post, collections), 'A study\n\nhttps://example.org/notes');
  assert.equal(arenaCaption({ body: url }, collections), '');
  assert.equal(arenaCaption(post, []), post.body);
  assert.equal(collectionLink(board.url, collections), true);
  for (const other of ['https://are.na/block/hardware', 'https://are.na/me/other', 'https://fake.are.na/me/hardware']) {
    assert.equal(collectionLink(other, collections), false);
  }
});

test('multiple boards share a thread and malformed metadata cannot create a card', () => {
  const other = { ...board, slug: 'prints', title: 'Prints', preview_attachment_ids: [] };
  const bad = { ...board, preview_attachment_ids: [null] };
  assert.deepEqual(arenaCollections({ metadata: { arena_collection: bad } }), []);
  assert.deepEqual(arenaCollections({ metadata: { arena_collection: board, arena_collections: { prints: other } } }), [board, other]);
  assert.equal(arenaURL({ ...board, url: 'javascript:void(0)' }), board.url);
  assert.equal(arenaURL({ ...board, url: 'https://are.na.other.test/private' }), board.url);
});

test('the archive action is available for original posts and old link cards', () => {
  for (const url of [board.url, 'http://are.na/user-name/a_channel?view=grid', 'https://www.are.na/block/42/full?mode=preview']) {
    assert.equal(hasArenaLink({ links: [{ url }] }), true);
    assert.equal(hasArenaLink({ actor_id: 'system:arena', links: [{ url }] }), false);
  }
  for (const url of ['https://are.na/blog/test', 'https://are.na/settings/account', 'https://are.na/block/abc', 'https://example.org/are.na/block/2']) {
    assert.equal(hasArenaLink({ links: [{ url }] }), false);
  }
});

test('archive counts distinguish unavailable or extracted blocks from saved files', () => {
  assert.equal(arenaCounts(board), '84 blocks · 79 files');
  assert.equal(arenaCounts(board, false), '84 blocks');
  assert.equal(arenaCounts({ ...board, remaining_blocks: 82, remaining_files: 77 }), '82 of 84 blocks · 77 files');
  assert.equal(arenaCounts({ ...board, archived_blocks: 200, total_blocks: 1500 }), '200 of 1500 blocks · 79 files');
  assert.equal(arenaCounts({ ...board, total_blocks: 1, remaining_blocks: 1, remaining_files: 1 }), '1 block · 1 file');
});

test('filters include hydrated attachments, readable text, screenshots and linked channels', () => {
  const matches = (type, kind) => arenaFilters.filter((f) =>
    blockMatches({ metadata: { arena_block_type: type }, attachments: kind ? [{ kind }] : [] }, f, ''));
  assert.deepEqual(matches('Image', 'image'), ['All', 'Images']);
  assert.deepEqual(matches('Attachment', 'video'), ['All', 'Videos']);
  assert.deepEqual(matches('Attachment', 'audio'), ['All', 'Audio']);
  for (const kind of ['document', 'file', undefined]) assert.deepEqual(matches('Attachment', kind), ['All', 'Files']);
  assert.deepEqual(matches('Text'), ['All', 'Text']);
  assert.deepEqual(matches('Channel'), ['All', 'Links']);
  assert.deepEqual(matches('Link', 'image'), ['All', 'Images', 'Links']);
  assert.deepEqual(matches('Embed'), ['All', 'Links']);
});

test('filter text matches source, title, tags, content and filenames without changing exports', () => {
  const link = { title: 'Headphones', article_text: 'Cabinet notes', description: 'A prototype',
    url: 'https://www.are.na/block/17', canonical_url: 'https://example.org/gallery' };
  const item = { body: 'A note', links: [link], tags: [{ name: 'design' }],
    attachments: [{ filename: 'Wireframe 3.jpg', width: 840, height: 600, kind: 'image' }] };
  for (const needle of ['headphones', '  NOTE ', 'prototype', 'Wireframe', '#design', 'BLOCK/17', 'example.org/gallery', 'Cabinet']) {
    assert.ok(blockMatches(item, 'All', needle), needle);
  }
  assert.equal(blockMatches(item, 'Audio', 'Cabinet'), false);
  assert.equal(blockURL(item), link.canonical_url);
  assert.equal(blockTitle(item), 'Headphones');
  link.title = '352976380a657a0774ee6bc093f14388.jpg';
  assert.equal(blockTitle(item), '840 × 600');
  assert.equal(item.attachments[0].filename, 'Wireframe 3.jpg');
  assert.equal(blockURL({ links: [{ canonical_url: 'javascript:bad' }] }), '');
});

test('inline media folds only the URL of a verified Are.na download', () => {
  const url = 'https://are.na/block/0042/view';
  const item = { body: url, links: [{ url }], attachments: [{ blob_hash: 'x' }], metadata: { arena_block_files: { '42': 'x' } } };
  assert.equal(arenaCaption(item, []), '');
  assert.equal(arenaCaption({ ...item, body: 'A caption' }, []), 'A caption');
  assert.equal(arenaCaption({ ...item, attachments: [] }, []), url);
  assert.equal(arenaCaption({ ...item, metadata: {} }, []), url);
  assert.equal(arenaCaption({ body: '**Notes**', actor_id: 'system:arena', links: [{ url, article_markdown: '**Notes**' }] }, []), '');
});

test('Quick Find pairs opaque Are.na filenames with the human title', () => {
  const file = { filename: 'd399511a5b33ab13696dd4864b35b675.jpg' };
  const item = { actor_id: 'system:arena', links: [{ title: 'Apple Jonathan Concept' }] };
  assert.equal(itemTitle(item, file), 'Apple Jonathan Concept · ' + file.filename);
  assert.equal(itemTitle(item, { filename: 'hardware.jpg' }), 'hardware.jpg');
  assert.equal(itemTitle({ ...item, actor_id: 'me' }, file), file.filename);
});
