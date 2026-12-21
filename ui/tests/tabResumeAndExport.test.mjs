import assert from 'node:assert/strict';
import { test } from 'node:test';
import { normalizeTabUrl, openTabKeys, visibleTabSelection, tabSession, tabUrl } from '../src/lib/tabResume.ts';
import { shelfEntry } from '../src/lib/shelf.ts';
import { workspaceEntries, workspaceZipName } from '../src/lib/workspaceExport.ts';
import { normalizeTabUrl as extensionKey } from '../../extensions/browser/lib/api.js';

test('capture and resume compare web URLs consistently and retain significant page identities', () => {
  const variants = [
    'http://www.EXAMPLE.org/watch/?v=one&lang=en&utm_source=feed#top',
    'https://example.org/watch?lang=en&fbclid=track&v=one',
    'https://example.org/watch/?v=one&igshid=4&lang=en&gclid=x'
  ];
  const distinct = [
    variants[0], 'https://example.org/watch?v=two&lang=en',
    'https://example.org/Watch?v=one&lang=en', 'https://example.org:8081/watch?v=one&lang=en',
    'https://example.org/#/projects/1', 'https://example.org/#/projects/2',
    'https://mail.google.com/mail/u/0/#sent', 'https://mail.google.com/mail/u/0/#inbox',
    'https://example.org/?s=work', 'https://example.org/?s=play'
  ];
  assert.equal(new Set(variants.map(normalizeTabUrl)).size, 1);
  assert.equal(new Set(distinct.map(normalizeTabUrl)).size, distinct.length);
  for (const url of [...variants, ...distinct]) assert.equal(normalizeTabUrl(url), extensionKey(url));
  for (const raw of ['file:///tmp/a', 'about:blank', 'chrome://settings', 'https://u:p@example.org', 'bad URL']) {
    assert.equal(normalizeTabUrl(raw), '');
  }
});

test('resume considers all windows, dedupes missing URLs, and reopens the original saved URL in order', () => {
  const windows = [
    { browser: 'Safari', tabs: [{ url: 'https://example.org/one/' }] },
    { browser: 'Chrome', tabs: [{ url: 'https://example.org/two?utm_source=search' }, { url: 'about:blank' }] }
  ];
  const one = 'https://example.org/one#detail';
  const two = 'https://example.org/two';
  const three = 'https://video.test/watch?v=3';
  const four = 'https://video.test/watch?v=4#mark';
  const tabs = [
    { body: one }, { links: [{ url: three }] },
    { metadata: { tab_url: two }, links: [{ url: 'https://login.test/' }] },
    { body: 'javascript:alert(0)' }, { links: [{ canonical_url: four }] }, { body: three + '&gclid=abc' }
  ];
  assert.equal(tabUrl(tabs[2]), two);
  assert.deepEqual(tabSession(tabs, openTabKeys(windows)), {
    urls: [one, three, two, four], missing: [three, four], alreadyOpen: 2
  });
  assert.equal(openTabKeys([]), null);
  assert.equal(openTabKeys([{ tabs: [{ url: 'chrome://settings' }] }]), null);
  assert.deepEqual(tabSession(tabs, null).urls, [one, three, two, four]);
});

test('exports keep notes and source metadata, merge overlapping targets and omit unselected siblings', () => {
  const make = id => ({ id, item_id: 'post', filename: 'image.png', tags: [{ name: 'print' }] });
  const a = make('a'), b = make('b');
  const item = {
    id: 'post', body: 'Look at the grid\nhttps://example.org/layout', channel_slug: 'inspo',
    created_at: '2026-12-14T23:00:00.123456Z', attachments: [a, b], tags: [{ name: 'type' }],
    links: [{ title: 'Magazine', url: 'https://example.org/layout', canonical_url: 'https://other.org/source' }]
  };
  const note = { id: 'note', body: 'A note', channel_slug: 'notes', created_at: item.created_at };
  const selection = [shelfEntry(item, b), shelfEntry(note)];
  const [first, second] = workspaceEntries(selection);
  assert.deepEqual(first, {
    title: 'Magazine', channel_slug: 'inspo', created_at: '2026-12-14T23:00:00Z', tags: ['type', 'print'],
    urls: ['https://example.org/layout', 'https://other.org/source'], body: item.body, attachments: [b]
  });
  assert.equal(second.body, 'A note');
  assert.deepEqual(second.attachments, []);
  const merged = workspaceEntries([...selection, shelfEntry(item)]);
  assert.equal(merged.length, 2);
  assert.deepEqual(merged[0].attachments.map(file => file.id), ['b','a']);
  assert.throws(() => workspaceEntries([{ item: note, attachment: a }]));
});

test('ZIP names are safe and use the hub’s UTC date format', () => {
  const date = new Date('2026-12-14T22:20:00-05:00');
  assert.equal(workspaceZipName('../Studio / Projects', date), 'studio-projects-2026-12-15.zip');
  assert.equal(workspaceZipName('..', date), 'wzyrm-shelf-2026-12-15.zip');
  const prefix = '字'.repeat(26);
  assert.equal(workspaceZipName(prefix + ' / 書', date), prefix + '-2026-12-15.zip');
  assert.equal(workspaceZipName(prefix + ' / café', date), prefix + '-c-2026-12-15.zip');
});

test('filtering a tab dump removes hidden selections even when result counts match', () => {
  const selected = new Set(['white1', 'white2']);
  assert.equal(visibleTabSelection(selected, ['white2', 'white1']), selected);
  assert.deepEqual([...visibleTabSelection(selected, ['white2', 'black1'])], ['white2']);
  assert.equal(visibleTabSelection(selected, ['black1', 'black2']).size, 0);
  assert.equal(visibleTabSelection(selected, []).size, 0);
});
