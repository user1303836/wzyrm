import assert from 'node:assert/strict';
import { test } from 'node:test';
import { channelIndex, channelLabel, defaultNavigation, mergeChannel } from '../src/lib/channels.ts';

const notes = { id: 'n', slug: 'notes', name: 'random-files', threads: [{ id: 'thread' }] };
const other = { id: 'o', slug: 'other', name: 'Other' };
const change = { id: 'n', old_slug: 'notes', slug: 'random-files', name: 'random-files' };

test('initial navigation follows a renamed permanent channel or opens Everything', () => {
  const temporary = [{ slug: '_' }, { slug: 'general', default_ttl_sec: 60 }];
  assert.deepEqual(defaultNavigation(temporary), { kind: 'lens', lens: 'everything' });
  assert.deepEqual(defaultNavigation([...temporary, { slug: 'kpop' }, other]), { kind: 'channel', slug: 'kpop' });
});

test('capture labels follow display-only renames without changing the address', () => {
  const legacy = { id: 'g', name: 'kpop', slug: 'general' };
  assert.equal(channelLabel(legacy), '#kpop');
  assert.equal(channelLabel(legacy, false), 'kpop');
  assert.equal(channelLabel(legacy.slug), '#general');
  assert.equal(channelLabel({ ...legacy, name: '#Photos' }), '#Photos');
  assert.equal(channelLabel({ slug: '_', name: '_' }), 'Scratchpad');
});

test('the response and live event preserve threads and change only the renamed channel', () => {
  const channels = [notes, other];
  const next = mergeChannel(channels, change);
  assert.deepEqual(next[0], { ...notes, slug: 'random-files' });
  assert.equal(next[1], other);
  assert.equal(mergeChannel(next, change), next);
  const later = mergeChannel(next, { ...change, old_slug: change.slug, slug: 'later', name: 'Later' });
  assert.equal(mergeChannel(later, change), later);
  const index = channelIndex(next, channels);
  const nav = { kind: 'channel', slug: 'notes', threadId: 'thread' };
  assert.deepEqual(index.nav(nav), { ...nav, slug: change.slug });
  const lens = { kind: 'lens', lens: 'media' };
  assert.equal(index.nav(lens), lens);
  assert.equal(index.nav({ ...nav, slug: 'other' }).slug, 'other');
});

test('loaded items, references and queued drops follow stable IDs with a legacy slug fallback', () => {
  const index = channelIndex([change, other], [notes, other]);
  const item = { id: 'i', channel_id: notes.id, channel_slug: 'notes', attachments: [{ id: 'file' }] };
  const parent = { id: 'p', channel_id: other.id, channel_slug: 'other', refs: [{ target: item }, {}] };
  const result = index.item(parent);
  assert.equal(result.channel_slug, 'other');
  assert.equal(result.refs[0].target.channel_slug, change.slug);
  assert.equal(result.refs[0].target.attachments, item.attachments);
  assert.equal(item.channel_slug, 'notes');
  assert.equal(index.item(result), result);
  assert.equal(index.item({ channel_slug: 'notes' }).channel_slug, change.slug);
  assert.equal(index.item({ channel_id: notes.id }).channel_slug, change.slug);
  assert.equal(index.item({ channel_slug: 'notes-2' }).channel_slug, 'notes-2');
  assert.equal(index.drop({ channelSlug: 'notes', channelId: notes.id }).channelSlug, change.slug);
  const reused = { ...notes, id: 'replacement' };
  assert.equal(channelIndex([change, reused], [notes]).item({ channel_id: reused.id, channel_slug: 'notes' }).channel_slug, 'notes');
});

test('scoped searches and saved views change exact channel qualifiers only', () => {
  const index = channelIndex([change, other], [notes, other]);
  const query = 'in:#notes,notes-extra  CHANNEL:"other, #NOTES" tag:notes #notes "in:#notes" notes';
  const expected = 'in:#random-files,notes-extra  CHANNEL:"other, #random-files" tag:notes #notes "in:#notes" notes';
  assert.equal(index.query(query), expected);
  assert.equal(index.query('a "find in:#notes" in:notes'), 'a "find in:#notes" in:random-files');
  const nav = { kind: 'view', view: { id: 'v', name: 'notes', query } };
  assert.deepEqual(index.nav(nav).view, { ...nav.view, query: expected });
});

test('rename keeps filtered feed and thread keys distinct and repairs legacy outbox destinations', () => {
  const index = channelIndex([change, other], [notes, other]);
  assert.equal(index.feedKey('ch:notes:thread:type=image:date=today'), 'ch:random-files:thread:type=image:date=today');
  assert.equal(index.feedKey('ch:notes-extra:'), 'ch:notes-extra:');
  assert.equal(index.feedKey('tag:notes'), 'tag:notes');
  const queued = { channelId: 'notes', channelSlug: 'notes', files: [{}] };
  assert.deepEqual(index.drop(queued), { ...queued, channelId: 'n', channelSlug: 'random-files' });
});

test('outbox resolves legacy slugs on bootstrap but never redirects a deleted ID to a reused slug', () => {
  const renamed = { ...notes, name: 'kpop', slug: 'kpop' };
  const index = channelIndex([renamed], [notes]);
  const file = new File(['photo'], 'cover.png');
  const drop = { channelId: 'deleted', channelSlug: 'notes', files: [file] };
  assert.equal(index.drop(drop), drop);
  assert.equal(index.resolve('deleted', 'kpop'), undefined);
  assert.equal(index.resolve('n', 'notes'), renamed);
  assert.equal(index.resolve(undefined, 'notes'), renamed);
  const fresh = channelIndex([renamed]);
  for (const channelId of ['kpop', '', undefined]) {
    const repaired = fresh.drop({ ...drop, channelId, channelSlug: 'kpop' });
    assert.equal(repaired.channelId, 'n');
    assert.equal(repaired.files[0], file);
  }
  assert.equal(fresh.resolve(undefined, 'general'), undefined);
});
