import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileTypeFilters, fileTypeMatches, filterQuery, matchesType, typeFilters, utilityActions } from '../src/lib/workspace.ts';
import { savedViewState, workspaceState } from '../src/lib/navHistory.ts';

test('Files offers disjoint file types and keeps the full post for scoped actions', () => {
  const files = { kind: 'lens', lens: 'file' };
  const post = { attachments: ['image', 'video', 'audio', 'document', 'file'].map(kind => ({ kind, id: kind })) };
  assert.deepEqual(fileTypeFilters.map(option => option.label), ['All', 'Images', 'Video', 'Audio', 'Documents', 'Other']);
  assert.equal(fileTypeMatches(post, 'all'), post);
  for (const [{ id }, file] of fileTypeFilters.slice(1).map((option, i) => [option, post.attachments[i]])) {
    const filtered = fileTypeMatches(post, id);
    assert.deepEqual(filtered.matched_attachment_ids, [file.id]);
    assert.equal(filtered.attachments, post.attachments);
    assert.equal(filterQuery(files, id), 'type:' + file.kind);
    assert.equal(post.attachments.filter(att => matchesType({ attachments: [att] }, id)).length, 1);
    const saved = savedViewState({ ...workspaceState(files), typeFilter: id });
    assert.equal(saved.type_filter, ['document', 'other'].includes(id) ? 'all' : id);
  }
});

const base = {
  channel: true, pinned: false, pinCount: 0, pinShortcut: 'Ctrl+P', dateOpen: false,
  filteredByDate: false, threadOpen: false, tabsOpen: false, inspecting: false,
  plugins: false, pluginsOpen: false, quietShortcut: 'Ctrl+Shift+.'
};

test('rail tooltips and overflow actions share labels, distinct icons and configured shortcuts', () => {
  const actions = utilityActions(base);
  assert.deepEqual(actions.map(({ id }) => id), ['pinned', 'date', 'thread', 'tabs', 'quiet', 'inspector']);
  assert.deepEqual(actions.map(({ label }) => label), [
    'Pinned items', 'Filter by date', 'New thread', 'Dump browser tabs', 'Quiet Mode', 'Inspector'
  ]);
  assert.equal(new Set(actions.map(({ icon }) => icon)).size, actions.length);
  assert.equal(actions[0].shortcut, 'Ctrl+P');
  assert.equal(actions.find(a => a.id === 'quiet').shortcut, base.quietShortcut);
  assert.equal(actions.at(-1).shortcut, 'I');
  assert.ok(actions.every(({ active, indicator }) => !active && !indicator));
  assert.deepEqual(utilityActions({ ...base, channel: false, plugins: true }).map(({ id }) => id),
    ['pinned', 'date', 'quiet', 'inspector', 'plugins']);
});

test('drawer highlights and pin and date indicators reflect independent state', () => {
  const actions = utilityActions({ ...base, pinCount: 3, filteredByDate: true, inspecting: true });
  assert.deepEqual(actions.filter(a => a.indicator).map(a => a.id), ['pinned', 'date']);
  assert.deepEqual(actions.filter(a => a.active).map(a => a.id), ['date', 'inspector']);
  assert.equal(actions[1].expanded, false);
  const opened = utilityActions({ ...base, pinned: true, dateOpen: true, plugins: true, pluginsOpen: true });
  assert.equal(opened[1].expanded, true);
  assert.equal(opened[1].indicator, false);
  assert.deepEqual(opened.filter(a => a.active).map(a => a.id), ['pinned', 'date', 'plugins']);
  assert.equal(utilityActions({ ...base, channel: false, pinCount: 5 })[0].indicator, false);
});

test('type matching is consistent for loaded, live and offline items', () => {
  const item = { attachments: [{ kind: 'document' }, { kind: 'image' }], links: [{ url: 'https://test.invalid' }] };
  assert.deepEqual(typeFilters.filter(f => matchesType(item, f.id)).map(f => f.id), ['all', 'image', 'link', 'file']);
  assert.equal(matchesType({ metadata: { kind: 'tab_dump' } }, 'tab_dump'), true);
  assert.equal(matchesType({ body: 'notes only' }, 'file'), false);
});

test('the active filters generate a scoped saved search and keep the Scratchpad alias', () => {
  assert.deepEqual(typeFilters.map(type => type.id), ['all', 'image', 'video', 'audio', 'link', 'file', 'tab_dump', 'note']);
  assert.equal(filterQuery({ kind: 'channel', slug: '_' }, 'image', 'after:2026-12-01'), 'in:#_ type:image after:2026-12-01');
  assert.equal(filterQuery({ kind: 'lens', lens: 'pinned' }, 'file'), 'pinned:true type:file,document');
  assert.equal(filterQuery({ kind: 'lens', lens: 'media' }, 'all', 'on:2026-12-14'), 'type:media on:2026-12-14');
  assert.equal(filterQuery({ kind: 'tag', tag: 'studio' }, 'tab_dump'), 'tag:studio type:tab_dump');
  assert.equal(filterQuery({ kind: 'view', view: { query: 'in:#notes print' } }, 'link'), 'in:#notes print type:link');
});
