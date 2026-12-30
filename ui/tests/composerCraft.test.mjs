import assert from 'node:assert/strict';
import { test } from 'node:test';
import { get } from 'svelte/store';
import { createDrafts, draftLimit, draftTextLimit, formatMissingAttachments } from '../src/lib/drafts.ts';
import { filterChannels, paletteChannels, palettePosition, rememberChannel } from '../src/lib/destinations.ts';
import { clipboardFiles, insertFile, isStagedImage, keyboardMove, nameClipboardImages, planPosts } from '../src/lib/stagedFiles.ts';
import { composerHeights } from '../src/lib/mobile.ts';

function storage(t) {
  const values = new Map();
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: key => values.get(key) ?? null,
      setItem: (key, value) => values.set(key, value),
      removeItem: key => values.delete(key)
    }
  });
  t.after(() => {
    if (original) Object.defineProperty(globalThis, 'localStorage', original);
    else delete globalThis.localStorage;
  });
  return values;
}

const image = (data, name = 'image.png') => new File([data], name, { type: 'image/png', lastModified: 100 });
const value = (body, files = [], split = false) => ({ body, files, split });

test('drafts isolate channels, threads, replies and libraries, and only text survives a reload', t => {
  const values = storage(t);
  const open = createDrafts();
  const file = image('local', 'private.png');
  const channel = open('A', 'channel:1');
  const close = channel.subscribe(() => {});
  channel.set(value('  note\n#ideas  ', [file]));
  close();
  for (const [lib, key] of [['A', 'channel:2'], ['A', 'thread:1'], ['A', 'reply:1'], ['B', 'channel:1']]) {
    const other = open(lib, key);
    assert.deepEqual(other.value, value(''));
    other.set(value(lib + key));
    other.flush();
  }
  assert.equal(open('A', 'channel:1').value.files[0], file);
  assert.ok(!(values.get('wzyrm_drafts_v1:A') ?? '').includes('private.png'));
  assert.ok(!JSON.stringify([...values]).includes('local'));
  const reload = createDrafts();
  assert.deepEqual(reload('A', 'channel:1').value, value('  note\n#ideas  '));
  assert.deepEqual(get(reload('A', 'channel:1').missingFiles), ['private.png']);
  assert.equal(reload('A', 'thread:1').value.body, 'Athread:1');
  assert.equal(reload('A', 'reply:1').value.body, 'Areply:1');
  assert.equal(reload('B', 'channel:1').value.body, 'Bchannel:1');
});

test('draft storage and merged drafts keep Unicode characters intact at the text limit', t => {
  storage(t);
  const open = createDrafts();
  const target = open('A', 'channel:target');
  const source = open('A', 'channel:source');
  const prefix = 'a'.repeat(draftTextLimit - 1);
  target.set(value(prefix + '🎵'));
  target.flush();
  assert.equal(createDrafts()('A', 'channel:target').value.body.length, prefix.length);
  target.set(value(prefix.slice(2)));
  source.set(value('🎵'));
  target.absorb(source);
  assert.equal(target.value.body, prefix.slice(2) + '\n\n🎵');
  assert.equal(get(target.warning), 'limit');
  assert.equal(open.unsafeToClose(), true);
  const persisted = createDrafts()('A', 'channel:target').value.body;
  assert.equal(persisted.length, prefix.length);
  assert.ok(persisted.endsWith('\n\n'));
});

test('ordinary staged files trigger unsafeToClose across channels and persist missing-attachment notices across reload (#18)', async t => {
  const values = storage(t);
  const open = createDrafts();
  const general = open('A', 'channel:general');
  const notes = open('A', 'channel:notes');
  const invoice = new File(['inv'], 'invoice.txt', { type: 'text/plain' });
  const terms = new File(['terms'], 'terms.txt', { type: 'text/plain' });
  general.set(value('Invoice attached', [invoice, terms]));
  general.flush();
  // Active or inactive staged files protect against silent unload loss.
  assert.equal(general.unsafeToClose, true);
  assert.equal(open.unsafeToClose(), true);
  assert.deepEqual(get(general.missingFiles), []);
  notes.set(value('Unrelated note'));
  notes.flush();
  assert.equal(notes.unsafeToClose, false);
  assert.equal(open.unsafeToClose(), true);

  // Forced reload restores the caption and surfaces lightweight missing-attachment metadata.
  const afterReload = createDrafts();
  const restored = afterReload('A', 'channel:general');
  assert.equal(restored.value.body, 'Invoice attached');
  assert.deepEqual(restored.value.files, []);
  assert.deepEqual(get(restored.missingFiles), ['invoice.txt', 'terms.txt']);
  assert.equal(formatMissingAttachments(get(restored.missingFiles)), 'Attachments need reattaching: invoice.txt, terms.txt');
  assert.equal(afterReload.unsafeToClose(), false);

  // Editing caption without clearing keeps the notice; dismissing clears it and removes metadata.
  restored.set(value('Invoice attached (revised)'));
  restored.flush();
  assert.deepEqual(get(restored.missingFiles), ['invoice.txt', 'terms.txt']);
  restored.dismissMissingFiles();
  assert.deepEqual(get(restored.missingFiles), []);
  assert.deepEqual(get(createDrafts()('A', 'channel:general').missingFiles), []);

  // Attaching a replacement file, clearing text, or submitting each clear the notice.
  const open2 = createDrafts();
  const d2 = open2('A', 'channel:g2');
  d2.set(value('With file', [invoice]));
  d2.flush();
  const r2 = createDrafts()('A', 'channel:g2');
  assert.deepEqual(get(r2.missingFiles), ['invoice.txt']);
  assert.equal(formatMissingAttachments(get(r2.missingFiles)), 'Attachment needs reattaching: invoice.txt');
  r2.set(value('With file', [terms]));
  assert.deepEqual(get(r2.missingFiles), []);
  r2.set(value('With file', []));
  assert.equal(r2.unsafeToClose, false);
  r2.flush();
  assert.equal(values.has('wzyrm_draft_files_v1:A'), false);

  // Clearing text clears the post-reload notice.
  const d3 = createDrafts()('A', 'channel:g3');
  d3.set(value('Draft', [invoice]));
  d3.flush();
  const r3 = createDrafts()('A', 'channel:g3');
  assert.deepEqual(get(r3.missingFiles), ['invoice.txt']);
  r3.set(value(''));
  r3.flush();
  assert.deepEqual(get(r3.missingFiles), []);
  assert.deepEqual(get(createDrafts()('A', 'channel:g3').missingFiles), []);

  // Submitting clears the post-reload notice and removes metadata.
  const d4 = createDrafts()('A', 'channel:g4');
  d4.set(value('Draft', [invoice]));
  d4.flush();
  const r4 = createDrafts()('A', 'channel:g4');
  assert.deepEqual(get(r4.missingFiles), ['invoice.txt']);
  assert.equal(await r4.submit(async () => 1), true);
  assert.deepEqual(get(r4.missingFiles), []);
  assert.deepEqual(get(createDrafts()('A', 'channel:g4').missingFiles), []);
});

test('single-tab library budget eviction reconciles live drafts without false other-window conflicts (#21)', async t => {
  storage(t);
  const open = createDrafts();
  const keys = ['channel:a', 'channel:b', 'channel:c', 'channel:d', 'channel:e'];
  const drafts = keys.map(k => open('lib', k));
  drafts.forEach((draft, i) => {
    const ch = String.fromCharCode(65 + i);
    draft.set(value(ch.repeat(53000)));
    draft.flush();
  });
  const [draftA, , , , draftE] = drafts;
  // A was evicted by THIS tab's write of E -> local-only 'evicted' warning (NOT 'conflict'), protected on unload.
  assert.equal(get(draftA.warning), 'evicted');
  assert.equal(open.unsafeToClose(), true);
  assert.equal(createDrafts()('lib', 'channel:a').value.body, '');

  // Free budget by clearing E, then replace A with a short note -> persists cleanly with zero conflict!
  draftE.set(value(''));
  await draftE.flush();
  draftA.set(value('New note A for replacement'));
  await draftA.flush();
  assert.equal(get(draftA.warning), null);
  assert.equal(open.unsafeToClose(), false);
  assert.equal(createDrafts()('lib', 'channel:a').value.body, 'New note A for replacement');

  // Genuine edit from another window after eviction is STILL protected as a real conflict.
  const tab1 = createDrafts();
  const tab1Drafts = keys.map(k => tab1('lib2', k));
  tab1Drafts.forEach((draft, i) => {
    draft.set(value(String.fromCharCode(65 + i).repeat(53000)));
    draft.flush();
  });
  assert.equal(get(tab1Drafts[0].warning), 'evicted');
  const tab2A = createDrafts()('lib2', 'channel:a');
  tab2A.set(value('Other window wrote A'));
  await tab2A.flush();
  tab1.storageChanged('wzyrm_drafts_v1:lib2');
  assert.equal(get(tab1Drafts[0].warning), 'conflict');
  tab1Drafts[0].set(value('Tab 1 overwrite attempt'));
  await tab1Drafts[0].flush();
  assert.equal(get(tab1Drafts[0].warning), 'conflict');
  assert.equal(createDrafts()('lib2', 'channel:a').value.body, 'Other window wrote A');
});

test('typing is debounced and successful submit clears storage before a pending timer can recreate it', async t => {
  const values = storage(t);
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const draft = createDrafts()('A', 'channel:id');
  draft.set(value('old'));
  draft.set(value('new'));
  assert.equal(values.size, 0);
  t.mock.timers.tick(250);
  assert.equal(createDrafts()('A', 'channel:id').value.body, 'new');
  draft.set(value('  ready ', [image('a'), image('b')], true));
  assert.equal(await draft.submit(async posts => {
    assert.equal(posts.length, 2);
    assert.equal(posts[0].body, 'ready');
    assert.equal(createDrafts()('A', 'channel:id').value.body, '  ready ');
    return 2;
  }), true);
  assert.deepEqual(draft.value, value(''));
  assert.equal(values.size, 0);
  t.mock.timers.tick(500);
  assert.equal(values.size, 0);
  assert.equal(await draft.submit(() => assert.fail('empty submit')), false);
});

test('storage keeps recently edited drafts and bounds count, individual length and total per library', t => {
  const values = storage(t);
  const open = createDrafts();
  const save = (key, body) => {
    const draft = open('lib', key);
    draft.set(value(body));
    draft.flush();
  };
  for (let i = 0; i < draftLimit; i++) save('channel:' + i, 'body');
  save('channel:0', 'updated');
  save('new', 'newest');
  assert.equal(createDrafts()('lib', 'channel:0').value.body, 'updated');
  assert.equal(createDrafts()('lib', 'channel:1').value.body, '');
  assert.equal(JSON.parse([...values.values()][0]).length, draftLimit);
  const long = 'a'.repeat(draftTextLimit + 1);
  for (let i = 0; i < 8; i++) save('large:' + i, long);
  assert.equal(open('lib', 'large:7').value.body, long);
  assert.equal(createDrafts()('lib', 'large:7').value.body.length, draftTextLimit);
  assert.ok([...values.values()][0].length < 270000);
});

test('corrupt, unavailable and unscoped storage do not break capture', async t => {
  const values = storage(t);
  const unknown = createDrafts()(null, 'channel:1');
  unknown.set(value('unscoped'));
  unknown.flush();
  assert.equal(values.size, 0);
  values.set('wzyrm_drafts_v1:lib', '{');
  const draft = createDrafts()('lib', 'channel:1');
  assert.deepEqual(draft.value, value(''));
  localStorage.setItem = () => { throw new Error('quota'); };
  draft.set(value('edited'));
  draft.flush();
  assert.equal(draft.value.body, 'edited');
  assert.equal(await draft.submit(async () => 1), true);
  assert.equal(draft.hasContent, false);
});

test('a stale tab cannot clear or overwrite a newer draft on submit, stage or late flush', async t => {
  storage(t);
  const first = createDrafts();
  const notes = first('A', 'channel:notes');
  notes.set(value('base note'));
  await notes.flush();
  const second = createDrafts()('A', 'channel:notes');
  second.set(value('important followup in the second tab'));
  await second.flush();
  const reload = () => createDrafts()('A', 'channel:notes').value.body;
  first.storageChanged('wzyrm_drafts_v1:other');
  assert.equal(first.unsafeToClose(), false);
  first.storageChanged('wzyrm_drafts_v1:A');
  assert.equal(first.unsafeToClose(), true);
  assert.equal(notes.value.body, 'base note');
  assert.ok(await notes.submit(async posts => {
    assert.equal(posts[0].body, 'base note');
    notes.staged(posts);
    assert.equal(reload(), second.value.body);
    return 1;
  }));
  assert.equal(reload(), second.value.body);
  assert.equal(first.unsafeToClose(), false);
  notes.set(value('edits in the original tab'));
  await notes.flush();
  assert.equal(reload(), second.value.body);
  assert.equal(first.unsafeToClose(), true);
  assert.equal(notes.value.body, 'edits in the original tab');
  notes.set(value(''));
  await notes.flush();
  assert.equal(first.unsafeToClose(), false);
  assert.equal(reload(), second.value.body);
});

test('partial and failed autosaves protect the full draft until saved or shortened', async t => {
  storage(t);
  const open = createDrafts();
  const draft = open('A', 'thread:42');
  const original = 'z'.repeat(draftTextLimit) + 'final paragraph';
  draft.set(value(original));
  await draft.flush();
  assert.equal(open.unsafeToClose(), true);
  assert.equal(draft.value.body, original);
  assert.equal(createDrafts()('A', 'thread:42').value.body, original.slice(0, draftTextLimit));
  draft.set(value('short enough'));
  await draft.flush();
  assert.equal(open.unsafeToClose(), false);
  const setItem = localStorage.setItem;
  localStorage.setItem = () => { throw new Error('quota'); };
  draft.set(value('offline changes'));
  await draft.flush();
  assert.equal(open.unsafeToClose(), true);
  assert.equal(draft.value.body, 'offline changes');
  localStorage.setItem = setItem;
  await draft.flush();
  assert.equal(open.unsafeToClose(), false);
  assert.equal(createDrafts()('A', 'thread:42').value.body, 'offline changes');
});

test('redirecting a capture carries files and text without mixing in a pre-existing destination draft', async t => {
  storage(t);
  const open = createDrafts();
  const start = open('A', 'channel:start');
  const middle = open('A', 'channel:middle');
  const end = open('A', 'channel:end');
  const files = [image('first'), image('second')];
  start.set(value('for later', files, true));
  end.set(value('unrelated'));
  end.flush();
  const redirected = start.redirect(middle);
  assert.equal(redirected, middle);
  assert.equal(start.hasContent, false);
  assert.equal(createDrafts()('A', 'channel:middle').value.body, 'for later');
  assert.equal(middle.redirect(open('B', 'channel:end')), middle);
  assert.equal(middle.redirect(end), middle);
  await middle.submit(async posts => {
    assert.equal(posts[0].body, 'for later');
    assert.equal(posts[1].files[0], files[1]);
    return posts.length;
  });
  assert.deepEqual(end.value, value('unrelated'));
  assert.equal(createDrafts()('A', 'channel:end').value.body, 'unrelated');
  assert.equal(middle.redirect(end), end);
});

test('redirected submit releases its draft synchronously for a second independent capture', async t => {
  storage(t);
  const open = createDrafts();
  const home = open('A', 'channel:general');
  home.set(value('first'));
  const selected = home.redirect(open('A', 'channel:notes'));
  const hold = Promise.withResolvers();
  const pending = selected.submit(posts => {
    assert.equal(posts[0].body, 'first');
    return hold.promise;
  });
  assert.equal(selected.hasContent, false);
  home.set(value('second'));
  hold.resolve(1);
  assert.equal(await pending, true);
  assert.deepEqual(home.value, value('second'));
  assert.deepEqual(selected.value, value(''));
});

test('late success keeps newer edits, late failure restores the right draft, and concurrent submission is ignored', async t => {
  storage(t);
  const open = createDrafts();
  const draft = open('A', 'channel:notes');
  const other = open('A', 'channel:inspo');
  const first = image('first');
  const second = image('second');
  draft.set(value('first', [first]));
  const hold = Promise.withResolvers();
  const saving = draft.submit(() => hold.promise);
  draft.set(value('second', [second]));
  other.set(value('other channel'));
  other.flush();
  assert.equal(await draft.submit(() => assert.fail('double submit')), false);
  hold.resolve(0);
  assert.equal(await saving, false);
  assert.deepEqual(draft.value, value('first\nsecond', [first, second]));
  assert.deepEqual(other.value, value('other channel'));
  const success = draft.submit(async () => 1);
  draft.set(value('third'));
  assert.equal(await success, true);
  assert.deepEqual(createDrafts()('A', 'channel:notes').value, value('third'));
});

test('bootstrap and thread creation preserve work begun before the final destination ID was known', async t => {
  storage(t);
  const open = createDrafts();
  const early = open(null, 'pending:notes');
  const file = image('details');
  early.set(value('before bootstrap', [file]));
  const notes = open('A', 'channel:notes-id', 'pending:notes');
  assert.equal(notes.value.files[0], file);
  assert.equal(createDrafts()('A', 'channel:notes-id').value.body, 'before bootstrap');
  const reply = open('A', 'reply:parent');
  reply.set(value('first reply'));
  const hold = Promise.withResolvers();
  const saving = reply.submit(() => hold.promise);
  const identified = open('A', 'thread:id', 'reply:parent');
  assert.equal(identified, reply);
  identified.set(value('while waiting'));
  hold.resolve(0);
  await saving;
  assert.equal(identified.value.body, 'first reply\nwhile waiting');
  assert.equal(createDrafts()('A', 'thread:id').value.body, identified.value.body);
  assert.equal(createDrafts()('A', 'reply:parent').value.body, '');
  await identified.submit(async () => 1);
  assert.equal(createDrafts()('A', 'thread:id').value.body, '');
});

test('restoring a saved destination leaves the subscribed startup draft alone and preserves early input once', t => {
  storage(t);
  const saved = createDrafts()('lib', 'channel:id');
  saved.set(value('prior note'));
  saved.flush();
  const open = createDrafts();
  const early = open('lib', 'pending:notes');
  const seen = [];
  const seenMissing = [];
  const close = early.subscribe(draft => seen.push(draft.body));
  const closeMissing = early.missingFiles.subscribe(files => seenMissing.push(files));
  const file = image('waiting');
  early.set(value('new note', [file]));
  early.flush();
  const ready = open('lib', 'channel:id', 'pending:notes');
  close();
  closeMissing();
  assert.deepEqual(seen, ['', 'new note']);
  assert.deepEqual(seenMissing, [[]]);
  assert.deepEqual(ready.value, value('prior note\nnew note', [file]));
  const reload = createDrafts();
  assert.equal(reload('lib', 'pending:notes').value.body, '');
  assert.deepEqual(reload('lib', 'channel:id', 'pending:notes').value, value('prior note\nnew note'));
});

test('retrying a partial split neither duplicates successful posts nor repeats the first note', async t => {
  storage(t);
  const draft = createDrafts()('A', 'thread:1');
  const files = ['first', 'second', 'third'].map(data => image(data));
  draft.set(value('Note #study', files, true));
  assert.equal(await draft.submit(async () => 1), false);
  assert.deepEqual(draft.value, value('#study', files.slice(1), true));
  assert.equal(await draft.submit(async () => 1), false);
  assert.deepEqual(draft.value, value('#study', [files[2]]));
  await draft.submit(async () => 1);
  assert.deepEqual(draft.value, value(''));
});

test('clipboard file items take precedence over duplicate files, with a files-only fallback', () => {
  const file = image('one');
  const items = [{ kind: 'string' }, { kind: 'file', getAsFile: () => file }];
  assert.deepEqual(clipboardFiles({ items, files: [file] }), [file]);
  assert.deepEqual(clipboardFiles({ items: [{ kind: 'file', getAsFile: () => null }], files: [file] }), [file]);
  assert.deepEqual(clipboardFiles({ files: [file] }), [file]);
  assert.deepEqual(clipboardFiles({ items: [{ kind: 'string' }] }), []);
});

test('iPhone photos can be staged from Files even without a media type', () => {
  for (const ext of ['HEIC', 'heif']) {
    assert.ok(isStagedImage(new File([], 'IMG_0042.' + ext)));
  }
  assert.equal(isStagedImage(new File([], 'IMG_0042.MOV')), false);
});

test('three image.png pastes retain distinct data, timestamps and names in the order received', async () => {
  let files = [];
  for (const data of ['one', 'two', 'three']) files.push(...nameClipboardImages(files, [image(data)]));
  assert.deepEqual(files.map(f => f.name), ['image.png', 'image-2.png', 'image-3.png']);
  assert.deepEqual(await Promise.all(files.map(f => f.text())), ['one', 'two', 'three']);
  assert.ok(files.every(f => f.lastModified === 100 && f.type === 'image/png'));
  const note = new File(['data'], 'note.txt', { type: 'text/plain' });
  const more = nameClipboardImages([files[0], files[2], note], [image('a'), image('b'), image('c', 'IMAGE.PNG'), note]);
  assert.deepEqual(more.map(f => f.name), ['image-2.png', 'image-4.png', 'IMAGE-5.PNG', 'note.txt']);
  assert.equal(more[3], note);
  const [unknownType] = nameClipboardImages(files, [new File(['other'], 'image.png')]);
  assert.equal(unknownType.name, 'image-4.png');
  assert.equal(await unknownType.text(), 'other');
});

test('insertion slots and keyboard moves preserve identity and leave boundaries and adjacent slots alone', () => {
  const files = [image('a'), image('b'), image('c'), image('d')];
  const [a, b, c, d] = files;
  assert.deepEqual(insertFile(files, 0, 4), [b, c, d, a]);
  assert.deepEqual(insertFile(files, 0, 3), [b, c, a, d]);
  assert.deepEqual(insertFile(files, 3, 1), [a, d, b, c]);
  assert.deepEqual(insertFile(files, 2, 0), [c, a, b, d]);
  assert.equal(insertFile(files, 2, 2), files);
  assert.equal(insertFile(files, 2, 3), files);
  assert.equal(insertFile(files, -1, 2), files);
  assert.equal(insertFile(files, 2, 6), files);
  assert.equal(keyboardMove(files, 0, 'ArrowLeft'), files);
  assert.equal(keyboardMove(files, 3, 'ArrowRight'), files);
  assert.equal(keyboardMove(files, 1, 'Enter'), files);
  assert.equal(keyboardMove(files, 2, 'ArrowLeft')[1], c);
  assert.equal(keyboardMove(files, 0, 'ArrowRight')[1], a);
  assert.deepEqual(files, [a, b, c, d]);
});

test('post plans group by default and only copy hub-recognized tags after the first split file', () => {
  const files = [image('c'), image('a'), image('b')];
  const body = 'Study #Paper, #mood-board (#PAPER) #palette_2 #abc #abcdef #abcdabcd\n' +
    'https://example.org/#anchor #hi\n# Heading #bad\n## Subtitle #skip\n```\n#code\n```\n#z #99';
  assert.deepEqual(planPosts('  ', [], false), []);
  assert.deepEqual(planPosts('  note ', [], true), [{ body: 'note', files: [] }]);
  assert.deepEqual(planPosts(body, files, false), [{ body, files }]);
  assert.deepEqual(planPosts('  only note', files, true).map(p => p.body), ['only note', '', '']);
  const posts = planPosts(body, files, true);
  assert.deepEqual(posts.map(p => p.body), [body, '#paper #mood-board #palette_2 #hi', '#paper #mood-board #palette_2 #hi']);
  assert.deepEqual(posts.map(p => p.files.length), [1, 1, 1]);
  posts.forEach((p, i) => assert.equal(p.files[0], files[i]));
});

const channels = Array.from({ length: 11 }, (_, i) => ({
  id: 'id' + i, name: 'Channel ' + i, slug: i === 0 ? '_' : 'ch-' + i, kind: i === 0 ? 'scratchpad' : 'stream',
  position: i, item_count: i === 5 ? 42 : 1
}));

test('picker matches names and slugs, ignores # and finds the Scratchpad by its label', () => {
  assert.equal(filterChannels(channels, ''), channels);
  assert.deepEqual(filterChannels(channels, ' #CH-1 '), [channels[1], channels[10]]);
  assert.deepEqual(filterChannels(channels, 'channel 9'), [channels[9]]);
  assert.deepEqual(filterChannels(channels, 'scratch'), [channels[0]]);
  assert.deepEqual(filterChannels(channels, 'missing'), []);
  const choices = ['dev-inspo', 'inspo-2', 'inspo'].map(slug => ({ slug, name: slug }));
  assert.deepEqual(filterChannels(choices, '#inspo').map(ch => ch.slug), ['inspo', 'inspo-2', 'dev-inspo']);
});

test('composer destinations rank canonically equivalent names ahead of prefixes', () => {
  const exact = { slug: 'recordings', name: 'Café'.normalize('NFD') };
  const prefix = { slug: 'photos', name: 'Café photos' };
  assert.deepEqual(filterChannels([prefix, exact], '#CAFÉ'), [exact, prefix]);
  assert.deepEqual(filterChannels([prefix, exact], 'café'.normalize('NFD')), [exact, prefix]);
});

test('palette ranks live favorite channels then library recents then popular channels with room for Scratchpad', t => {
  const values = storage(t);
  values.set('wzyrm_sidebar_v1:A', JSON.stringify({ favorites: [
    'view:id6', 'channel:id8', 'channel:id9', 'channel:deleted', 'channel:id8', 'channel:id0', 2
  ] }));
  for (const id of ['id7', 'id10', 'id8', 'id7']) rememberChannel('A', id);
  rememberChannel('B', 'id4');
  const ids = lib => paletteChannels(channels, lib).map(ch => ch.id);
  assert.deepEqual(ids('A'), ['id8', 'id9', 'id7', 'id10', 'id5', 'id1', 'id2', 'id0']);
  assert.deepEqual(ids('B'), ['id4', 'id5', 'id1', 'id2', 'id3', 'id6', 'id7', 'id0']);
  assert.equal(ids(null)[0], 'id5');
  assert.deepEqual(paletteChannels([], 'A'), []);
  assert.equal(paletteChannels(channels.slice(1), 'A').length, 8);
  for (const key of values.keys()) values.set(key, '{');
  assert.equal(ids('A')[0], 'id5');
  assert.deepEqual(channels.map(ch => ch.position), Array.from({ length: 11 }, (_, i) => i));
});

test('palette fits at every edge and opens left of the cursor when there is no room to the right', () => {
  const size = { width: 232, height: 334 };
  const viewport = { width: 1024, height: 768 };
  for (const x of [0, 8, 320, 510, 900, 1024]) {
    for (const y of [0, 8, 230, 480, 768]) {
      const pos = palettePosition({ x, y }, size, viewport);
      assert.ok(pos.left >= 8 && pos.left + size.width <= viewport.width - 8);
      assert.ok(pos.top >= 8 && pos.top + size.height <= viewport.height - 8);
      assert.ok(pos.left > x || pos.left + size.width < x);
    }
  }
  assert.deepEqual(palettePosition({ x: 512, y: 350 }, size, viewport), { left: 524, top: 183 });
  assert.deepEqual(palettePosition({ x: 1018, y: 752 }, size, viewport), { left: 774, top: 426 });
  assert.deepEqual(palettePosition({ x: 1, y: 1 }, size, { width: 248, height: 350 }), { left: 8, top: 8 });
});

test('mobile composer height budget keeps editable text and Save row within shrunk visual viewports', () => {
  // Portrait 360x640 shrunk to 310px (284px main - 48px header = 236px available) with 2 staged files
  const portrait = composerHeights({ available: 236, viewportHeight: 310, outerChrome: 10, stagedHeight: 116, hasStaged: true });
  assert.equal(portrait.compact, true);
  assert.ok(portrait.textareaMax >= 32);
  const portraitTotal = 10 + (portrait.stagedMax ?? 116) + Math.max(52, portrait.textareaMax + 14);
  assert.ok(portraitTotal <= 236, JSON.stringify({ portrait, portraitTotal }));

  // Portrait 390x844 shrunk to 320px (294px main - 48px header = 246px available)
  const tall = composerHeights({ available: 246, viewportHeight: 320, outerChrome: 10, stagedHeight: 116, hasStaged: true });
  assert.equal(tall.compact, true);
  const tallTotal = 10 + (tall.stagedMax ?? 116) + Math.max(52, tall.textareaMax + 14);
  assert.ok(tallTotal <= 246, JSON.stringify({ tall, tallTotal }));

  // Landscape 844x390 shrunk to 205px (179px main - 48px header = 131px available)
  const landscape = composerHeights({ available: 131, viewportHeight: 205, outerChrome: 10, stagedHeight: 116, hasStaged: true });
  assert.equal(landscape.compact, true);
  assert.ok(landscape.stagedMax !== null && landscape.stagedMax < 116, JSON.stringify(landscape));
  assert.ok(landscape.textareaMax >= 32, JSON.stringify(landscape));
  const landscapeTotal = 10 + landscape.stagedMax + Math.max(52, landscape.textareaMax + 14);
  assert.ok(landscapeTotal <= 131, JSON.stringify({ landscape, landscapeTotal }));

  // Unshrunk portrait 360x640 leaves full textarea cap and staged tray untouched
  const open = composerHeights({ available: 566, viewportHeight: 640, outerChrome: 20, stagedHeight: 116, hasStaged: true });
  assert.equal(open.compact, false);
  assert.equal(open.stagedMax, null);
  assert.equal(open.textareaMax, 176);
});
