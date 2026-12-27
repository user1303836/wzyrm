import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createNavHistory, listColumnSortLabel, navFromHash, navHash, pinnedViewState, pinViewDefaults, recordStreamReadingPosition, sameWorkspace, savedViewState, workspaceQuery, workspaceState } from '../src/lib/navHistory.ts';
import { comboFromKeyboardEvent, defaultHotkeyMap, historyDirection, matchesHotkey, mergeHotkeys } from '../src/lib/hotkeys.ts';
import { quietPosition } from '../src/lib/feedScroll.ts';
import { dismissLayer } from '../src/lib/layerStack.ts';
import { buildPresetDateFilter } from '../src/lib/dateFilter.ts';

const channel = (slug, threadId = null) => ({ kind: 'channel', slug, threadId });
const workspace = (nav, changes = {}) => ({
  activeNav: nav, ...workspaceState(nav), scrollTop: 0, focusedItemId: null, ...changes
});

function harness(browser, limit) {
  let state = workspace(channel('general'));
  let controls;
  const capture = () => structuredClone(state);
  const history = createNavHistory(capture, (entry) => state = structuredClone(entry), (value) => controls = value, limit);
  history.reset(browser);
  return {
    history, get state() { return state; }, get controls() { return controls; },
    visit(next) {
      const before = capture();
      state = next;
      history.push(before);
    }
  };
}

test('captures at departure, including scroll changes and the final Quick Find selection, in both directions', () => {
  const app = harness();
  assert.deepEqual(app.controls, { canBack: false, canForward: false });
  const grid = workspace({ kind: 'lens', lens: 'media' }, {
    typeFilter: 'image', dateFilter: { mode: 'range', from: '2026-01-01', to: '2026-01-04' },
    gridDensity: 'large', focusedItemId: 'kept', scrollTop: 236.5
  });
  app.visit(grid);
  app.visit({ ...grid, quickFind: { open: true, query: '', scope: 'photos', highlightedId: null } });
  Object.assign(app.state.quickFind, { query: 'night lights', highlightedId: 'b', attachmentId: 'second', grid: true });
  const search = structuredClone(app.state);
  const jumped = workspace(channel('other', 'thread'), { focusedItemId: 'b' });
  app.visit(jumped);
  app.state.scrollTop = 712;
  app.visit({ ...jumped, overlayItemId: 'b', readerLinkId: 'article' });
  assert.equal(app.history.go(1), false);
  assert.ok(app.history.go(-1));
  assert.deepEqual(app.state, jumped);
  assert.equal(app.state.scrollTop, 712);
  app.history.go(-1);
  assert.deepEqual(app.state, search);
  app.history.go(-1);
  assert.deepEqual(app.state, grid);
  app.state.scrollTop = 0;
  app.history.go(1);
  assert.deepEqual(app.state, search);
  app.history.go(1);
  assert.deepEqual(app.state, jumped);
  app.history.go(1);
  assert.equal(app.state.readerLinkId, 'article');
  for (let i = 0; i < 3; i++) app.history.go(-1);
  assert.equal(app.state.scrollTop, 0);
});

test('nested collections and lightbox replace the current preview while paging', () => {
  const app = harness();
  const origin = { ...app.state, scrollTop: 128 };
  app.state.scrollTop = 128;
  const arena = { ...origin, activeArenaItemId: 'post', arenaSlug: 'studio', arenaFocusId: 'block' };
  app.visit(arena);
  app.visit({ ...arena, lightboxAttachmentId: 'a', overlayItemId: 'block' });
  app.state.lightboxAttachmentId = 'b';
  app.history.go(-1);
  assert.deepEqual(app.state, arena);
  app.history.go(1);
  assert.equal(app.state.lightboxAttachmentId, 'b');
  app.history.go(-1);
  app.history.go(-1);
  assert.deepEqual(app.state, origin);
  app.visit({ ...origin, activeTabDumpId: 'tabs', selectedTabIds: ['a', 'b'] });
  assert.equal(app.controls.canForward, false);
  app.history.go(-1);
  app.history.go(1);
  assert.deepEqual(app.state.selectedTabIds, ['a', 'b']);
});

test('interrupting an asynchronous preview restore preserves its target and the latest scroll', async () => {
  const origin = workspace(channel('notes'));
  let rendered = origin;
  const requested = [];
  let finish;
  const pending = new Promise(resolve => { finish = resolve; });
  const history = createNavHistory(() => rendered, next => {
    requested.push(next);
    if (!next.lightboxAttachmentId) {
      rendered = next;
      return;
    }
    rendered = { ...origin, scrollTop: 98, following: false };
    return pending;
  }, () => {});
  history.reset();
  rendered = { ...origin, lightboxAttachmentId: 'coast', overlayItemId: 'post' };
  history.push(origin);
  history.go(-1);
  history.go(1);
  history.go(-1);
  finish();
  await pending;
  history.go(1);
  assert.equal(requested.at(-1).lightboxAttachmentId, 'coast');
  assert.equal(requested.at(-1).overlayItemId, 'post');
  assert.equal(requested.at(-1).scrollTop, 98);
});

test('deduplicates identical destinations, preserves forward on no-op, and drops it on a new branch', () => {
  const app = harness();
  app.visit(workspace({ kind: 'channel', slug: 'general' }, { scrollTop: 137 }));
  assert.equal(app.history.go(-1), false);
  app.visit({ ...app.state, typeFilter: 'image' });
  app.visit({ ...app.state, viewMode: 'grid' });
  app.visit({ ...app.state, dateFilter: { mode: 'exact', from: '2026-01-01' } });
  app.history.go(-1);
  app.visit({ ...app.state });
  assert.equal(app.controls.canForward, true);
  app.visit({ ...app.state, focusedItemId: 'jump' });
  assert.equal(app.history.go(1), false);
  app.history.go(-1);
  assert.equal(app.state.viewMode, 'grid');
  assert.equal(app.state.dateFilter, null);
  app.history.go(-1);
  assert.equal(app.state.viewMode, 'stream');
  app.history.go(-1);
  assert.equal(app.state.typeFilter, 'all');
  assert.equal(app.state.scrollTop, 137);
});

test('bounded history evicts only the oldest and a library reset discards back and forward', () => {
  const app = harness();
  for (let i = 0; i < 75; i++) app.visit(workspace(channel('item' + i)));
  let count = 0;
  while (app.history.go(-1)) count++;
  assert.equal(count, 49);
  assert.equal(app.state.activeNav.slug, 'item25');
  assert.equal(app.history.go(1), true);
  app.history.reset();
  assert.deepEqual(app.controls, { canBack: false, canForward: false });
});

test('browser traversal uses opaque markers and snapshots on popstate, even for a multi-entry traversal', () => {
  const states = [];
  const moves = [];
  const browser = {
    state: { unrelated: true },
    replaceState(state, _, url) { this.state = state; states[0] = { state, url }; },
    pushState(state, _, url) { this.state = state; states.push({ state, url }); },
    go(delta) { moves.push(delta); }
  };
  const app = harness(browser);
  app.visit({ ...app.state, quickFind: { open: true, query: 'private phrase', scope: null, highlightedId: 'secret-id' } });
  app.visit(workspace(channel('other')));
  assert.equal(states.length, 3);
  assert.ok(states.every(({ state }) => state.unrelated));
  assert.doesNotMatch(JSON.stringify(states), /private|secret-id/);
  app.history.go(-1);
  assert.deepEqual(moves, [-1]);
  assert.equal(app.state.activeNav.slug, 'other');
  app.state.scrollTop = 303;
  app.history.pop(states[1].state);
  assert.equal(app.state.quickFind.query, 'private phrase');
  app.history.pop(null);
  app.history.pop({ wzyrmNav: { session: 'another-window', id: 1 } });
  assert.ok(app.state.quickFind);
  app.history.pop(states[0].state);
  app.history.pop(states[2].state);
  assert.equal(app.state.scrollTop, 303);
  assert.equal(states.length, 3);
  app.history.reset();
  app.history.pop(states[1].state);
  assert.equal(app.state.activeNav.slug, 'other');
});

test('history still works when a webview denies pushState or traversal', () => {
  for (const denied of ['replaceState', 'pushState', 'go']) {
    const browser = { replaceState() {}, pushState() {}, go() {}, [denied]() { throw Error('Unavailable'); } };
    const app = harness(browser);
    app.visit(workspace({ kind: 'tag', tag: 'thing' }));
    assert.ok(app.history.go(-1));
    assert.equal(app.state.activeNav.slug, 'general');
    assert.ok(app.history.go(1));
    assert.equal(app.state.activeNav.tag, 'thing');
  }
});

test('channel remaps apply to previous and forward entries', () => {
  const app = harness();
  app.visit(workspace(channel('one')));
  app.visit(workspace(channel('two')));
  app.history.go(-1);
  app.history.rewrite((entry) => ({ ...entry, activeNav: channel(entry.activeNav.slug + '-new') }));
  app.history.go(-1);
  assert.equal(app.state.activeNav.slug, 'general-new');
  app.history.go(1);
  app.history.go(1);
  assert.equal(app.state.activeNav.slug, 'two-new');
});

test('navigation hashes round trip supported targets and tolerate missing views or malformed hashes', () => {
  const view = { id: 'test/id', name: 'Saved', query: 'hello' };
  for (const nav of [channel('day dreams', 'hello/world'), { kind: 'lens', lens: 'file' }, { kind: 'tag', tag: 'a/b & c' }, { kind: 'view', view }]) {
    assert.deepEqual(navFromHash(navHash(nav), [view]), nav);
  }
  for (const hash of ['#channel/%zz', '#channel/', '#lens/unknown', '#view/gone', '#anything']) assert.equal(navFromHash(hash), null);
});

test('legacy views retain chronological defaults, saved presets are relative on reopening', () => {
  const nav = { kind: 'view', view: { id: 'v', query: 'in:#music' } };
  assert.deepEqual(workspaceState(nav), {
    viewMode: 'stream', typeFilter: 'all', sort: 'newest', dateFilter: null, gridDensity: 'standard',
    sheet: { layout: 'square', spacing: 'tight', size: 200, groupByDate: true, stackDuplicates: false },
    filesSort: { column: 'Saved', direction: 'desc' }
  });
  const before = workspace(nav);
  nav.view.view_state = {
    view_mode: 'grid', sort: 'oldest', grid_density: 'compact', type_filter: 'audio',
    date_filter: { mode: 'range', preset: '7d', from: '2024-03-02', to: '2024-03-08' }
  };
  const next = workspace(nav);
  assert.deepEqual(next.dateFilter, buildPresetDateFilter('7d'));
  assert.equal(next.typeFilter, 'audio');
  assert.equal(next.sort, 'oldest');
  assert.equal(next.gridDensity, 'compact');
  assert.equal(next.sheet.size, 130);
  assert.equal(sameWorkspace(before, next), false);
  assert.equal(sameWorkspace(next, { ...next, scrollTop: 8, focusedItemId: 'x' }), true);
  assert.equal(workspaceQuery(nav), 'in:#music');
  assert.equal(workspaceQuery(channel('music')), 'in:#music');
  assert.equal(workspaceQuery({ kind: 'lens', lens: 'file' }), 'type:file,document,image,audio,video');
  assert.equal(workspaceQuery({ kind: 'tag', tag: 'mix' }), 'tag:mix');
});

test('full saved layouts survive JSON, including List, both false flags and every Files column', () => {
  for (const [i, key] of ['name', 'kind', 'size', 'channel', 'saved'].entries()) {
    const view_state = {
      view_mode: ['grid', 'list', 'stream'][i % 3], type_filter: 'image',
      date_filter: { mode: 'after', from: '2026-01-01' }, sort: ['oldest', 'newest', 'relevance'][i % 3],
      grid_density: 'large', contact_layout: 'justified', contact_spacing: i ? 'comfortable' : 'tight',
      tile_size: [240, 110, 340, 178, 225][i], group_by_date: i > 0, stack_duplicates: i < 3,
      files_sort: { key, dir: i % 2 ? 'asc' : 'desc' }
    };
    const nav = { kind: 'view', view: { id: 'proofs', query: 'type:media', view_state } };
    const state = workspaceState(nav);
    assert.equal(state.viewMode, view_state.view_mode);
    assert.equal(state.filesSort.column.toLowerCase(), key);
    assert.deepEqual(JSON.parse(JSON.stringify(savedViewState(state))), view_state);
  }
});

test('layout, date grouping, stacks and file sort belong to each history entry', () => {
  const app = harness();
  const nav = { kind: 'lens', lens: 'media' };
  const current = workspace(nav);
  app.visit(current);
  for (const [key, value] of Object.entries({
    layout: 'justified', spacing: 'comfortable', size: 240, groupByDate: false, stackDuplicates: true
  })) {
    const changed = { ...current, sheet: { ...current.sheet, [key]: value } };
    assert.equal(sameWorkspace(current, changed), false);
    app.visit(changed);
    app.history.go(-1);
    assert.deepEqual(app.state, current);
    app.history.go(1);
    assert.deepEqual(app.state, changed);
    app.history.go(-1);
  }
  for (const filesSort of [{ column: 'Size', direction: 'desc' }, { column: 'Saved', direction: 'asc' }]) {
    assert.equal(sameWorkspace(current, { ...current, filesSort }), false);
  }
});

test('history key bindings respect custom keys, composition and modifiers', () => {
  const event = (key, extra) => ({ key, altKey: false, ctrlKey: false, metaKey: false, shiftKey: false, ...extra });
  const keys = defaultHotkeyMap();
  for (const [key, mod, delta] of [['[', 'metaKey', -1], [']', 'metaKey', 1], ['ArrowLeft', 'altKey', -1], ['ArrowRight', 'altKey', 1]]) {
    assert.equal(historyDirection(event(key, { [mod]: true }), keys), delta);
    assert.equal(historyDirection(event(key), keys), null);
    assert.equal(historyDirection(event(key, { [mod]: true, isComposing: true }), keys), null);
    assert.equal(historyDirection(event(key, { [mod]: true, defaultPrevented: true }), keys), null);
  }
  const custom = mergeHotkeys({ history_back: 'Mod+B' });
  assert.equal(historyDirection(event('ArrowLeft', { altKey: true }), custom), null);
  assert.equal(historyDirection(event('b', { ctrlKey: true }), custom), -1);
});

test('Quiet Mode records and matches shifted period on both platforms, with custom overrides', () => {
  const keys = defaultHotkeyMap();
  assert.equal(keys.toggle_quiet, 'Mod+Shift+.');
  const event = { ctrlKey: false, metaKey: false, altKey: false, shiftKey: true };
  for (const mod of ['metaKey', 'ctrlKey']) {
    for (const key of ['.', '>']) {
      const e = { ...event, [mod]: true, key, code: 'Period' };
      assert.equal(comboFromKeyboardEvent(e), keys.toggle_quiet);
      assert.ok(matchesHotkey(e, keys.toggle_quiet));
      for (const extra of [{ shiftKey: false }, { isComposing: true }, { defaultPrevented: true }, { altKey: true }]) {
        assert.equal(matchesHotkey({ ...e, ...extra }, keys.toggle_quiet), false);
      }
      const custom = mergeHotkeys({ toggle_quiet: 'Cmd+Shift+U' });
      assert.equal(matchesHotkey(e, custom.toggle_quiet), false);
      assert.ok(matchesHotkey({ ...e, key: 'U', code: 'KeyU' }, custom.toggle_quiet));
    }
  }
});

test('Quiet Mode preserves the previous scroll position through nested Escape layers and key repeat', () => {
  const viewport = { scrollTop: 412.5, querySelectorAll: () => [], getBoundingClientRect: () => ({ top: 0, bottom: 720 }) };
  const calls = [];
  const scroll = { release: () => calls.push('release'), pin: () => calls.push('pin') };
  let quiet = quietPosition(viewport, scroll, false);
  quiet.enter();
  viewport.scrollTop = 80;
  let lightbox = true;
  const escape = (repeat = false) => dismissLayer({
    key: 'Escape', repeat, preventDefault() {}, stopImmediatePropagation() {}
  }, [lightbox && (() => lightbox = false), quiet && (() => { quiet.restore(); quiet = null; })]);
  assert.ok(escape());
  assert.equal(lightbox, false);
  assert.ok(escape(true));
  assert.equal(viewport.scrollTop, 80);
  assert.ok(escape());
  assert.equal(quiet, null);
  assert.equal(viewport.scrollTop, 412.5);
  assert.equal(escape(), false);
  const atEnd = quietPosition(viewport, scroll, true);
  atEnd.enter();
  atEnd.restore();
  assert.deepEqual(calls, ['release', 'pin', 'pin']);
});

test('Quiet Mode follows the first visible file within a multi-file capture during reflow', t => {
  const css = Object.getOwnPropertyDescriptor(globalThis, 'CSS');
  Object.defineProperty(globalThis, 'CSS', { configurable: true, value: { escape: id => id } });
  t.after(() => css ? Object.defineProperty(globalThis, 'CSS', css) : delete globalThis.CSS);
  for (const key of ['sheetCell', 'fileRow', 'audioRow']) {
    let y = -40;
    const row = (id, offset) => ({
      dataset: { itemId: 'post', [key]: id },
      getBoundingClientRect: () => ({ top: y + offset, bottom: y + offset + 90, height: 90 })
    });
    const files = [row('a', -100), row('b', 0)];
    const viewport = {
      scrollTop: 480, getBoundingClientRect: () => ({ top: 0, bottom: 500 }),
      querySelectorAll: () => files, querySelector: () => files[0]
    };
    const quiet = quietPosition(viewport, { release() {} }, false);
    y -= 120;
    quiet.enter();
    assert.equal(viewport.scrollTop, 360);
    quiet.restore();
    assert.equal(viewport.scrollTop, 480);
  }
});

test('Files views round trip filename, specific or missing extensions, and never page depth', () => {
  const files = workspaceState({ kind: 'lens', lens: 'file' });
  for (const extension of ['txt', '', null]) {
    const saved = savedViewState({ ...files, library: { rows: 200, filename: ' rocket ', extension } });
    const view_state = JSON.parse(JSON.stringify(saved));
    assert.deepEqual(workspaceState({ kind: 'view', view: { view_state } }).library,
      { rows: 0, filename: 'rocket', ...(extension != null && { extension }) });
  }
  assert.equal(savedViewState({ ...files, library: { rows: 10, filename: '', extension: null } }).files_filter, undefined);
  assert.equal(savedViewState({ ...files, viewMode: 'grid', library: { rows: 10, extension: 'txt' } }).files_filter, undefined);
  assert.equal(savedViewState({ ...files, library: { rows: 10, extension: '' } }).files_filter.extension, '');
});

test('Quick Find Pin view preserves Semantic layout and restores it on open', () => {
  const base = { ...workspaceState(channel('notes')), viewMode: 'semantic', sort: 'newest' };
  const defaults = pinViewDefaults(base, '', false);
  assert.equal(defaults.mode, 'semantic');
  assert.equal(defaults.sort, 'newest');
  const saved = pinnedViewState(base, {
    viewMode: 'semantic', sort: defaults.sort, gridDensity: defaults.density, includeFilters: defaults.includeFilters
  });
  assert.equal(saved.view_mode, 'semantic');
  const restored = workspaceState({ kind: 'view', view: { id: 'sem', name: 'Topic Map', query: 'in:#notes', view_state: saved } });
  assert.equal(restored.viewMode, 'semantic');
});

test('Quick Find Pin view applies explicit List sort over previous workspace filesSort while preserving active column sort by default', () => {
  const sortedByName = {
    ...workspaceState({ kind: 'lens', lens: 'file' }),
    viewMode: 'list',
    sort: 'newest',
    filesSort: { column: 'Name', direction: 'asc' }
  };
  assert.equal(listColumnSortLabel(sortedByName.filesSort), 'Name (ascending)');

  // Unchanged default when pinning the active Files List preserves the Name column sort.
  const activeDefaults = pinViewDefaults(sortedByName, '', false);
  assert.equal(activeDefaults.mode, 'list');
  assert.equal(activeDefaults.sort, 'column');
  const keepColumn = pinnedViewState(sortedByName, {
    viewMode: 'list', sort: activeDefaults.sort, gridDensity: activeDefaults.density, includeFilters: true
  });
  assert.deepEqual(keepColumn.files_sort, { key: 'name', dir: 'asc' });

  // Explicitly picking Newest or Oldest overrides the previous Name column sort.
  const pickNewest = pinnedViewState(sortedByName, {
    viewMode: 'list', sort: 'newest', gridDensity: activeDefaults.density, includeFilters: true
  });
  assert.equal(pickNewest.sort, 'newest');
  assert.deepEqual(pickNewest.files_sort, { key: 'saved', dir: 'desc' });

  const pickOldest = pinnedViewState(sortedByName, {
    viewMode: 'list', sort: 'oldest', gridDensity: activeDefaults.density, includeFilters: true
  });
  assert.equal(pickOldest.sort, 'oldest');
  assert.deepEqual(pickOldest.files_sort, { key: 'saved', dir: 'asc' });

  // Pinning a search or non-List workspace as List never leaks stale Name sort from Files.
  const fromStreamWithStaleName = { ...sortedByName, viewMode: 'stream' };
  const streamDefaults = pinViewDefaults(fromStreamWithStaleName, '', false);
  assert.equal(streamDefaults.sort, 'newest');
  const streamAsListNewest = pinnedViewState(fromStreamWithStaleName, {
    viewMode: 'list', sort: 'newest', gridDensity: 'standard', includeFilters: false
  });
  assert.deepEqual(streamAsListNewest.files_sort, { key: 'saved', dir: 'desc' });
  const searchAsListRelevance = pinnedViewState(sortedByName, {
    viewMode: 'list', sort: 'relevance', gridDensity: 'standard', includeFilters: false
  });
  assert.deepEqual(searchAsListRelevance.files_sort, { key: 'saved', dir: 'desc' });

  // Active Saved ascending/descending maps directly to oldest/newest.
  assert.equal(pinViewDefaults({ ...sortedByName, filesSort: { column: 'Saved', direction: 'asc' } }, '', false).sort, 'oldest');
  assert.equal(pinViewDefaults({ ...sortedByName, filesSort: { column: 'Saved', direction: 'desc' } }, '', false).sort, 'newest');

  // Reopening a saved List view honors saved sort even if legacy view_state omitted files_sort.
  const legacyOldest = workspaceState({
    kind: 'view',
    view: { id: 'old', name: 'ListOld', query: 'in:#general', view_state: { view_mode: 'list', sort: 'oldest' } }
  });
  assert.deepEqual(legacyOldest.filesSort, { column: 'Saved', direction: 'asc' });
});

test('recordStreamReadingPosition preserves anchored stream reading positions and clears them at live bottom', () => {
  const positions = new Map();
  const base = workspace(channel('alpha'), {
    scrollTop: 1273,
    anchor: { id: 'post-39', offset: -12 },
    anchorFallback: { id: 'post-40', offset: 38 }
  });

  // Scrolled up in Stream -> stores scrollTop, anchor, and anchorFallback.
  recordStreamReadingPosition(positions, base, 'ch-alpha', { active: true, hasNewer: false, atBottom: false });
  assert.deepEqual(positions.get('ch-alpha'), {
    scrollTop: 1273,
    anchor: { id: 'post-39', offset: -12 },
    anchorFallback: { id: 'post-40', offset: 38 }
  });

  // At the bottom of an older window (hasNewer=true) -> keeps anchored reading position.
  recordStreamReadingPosition(positions, base, 'ch-alpha', { active: true, hasNewer: true, atBottom: true });
  assert.equal(positions.get('ch-alpha')?.anchor?.id, 'post-39');

  // Inactive viewport (e.g. still loading) -> does not clobber saved position.
  recordStreamReadingPosition(positions, workspace(channel('alpha')), 'ch-alpha', { active: false, hasNewer: false, atBottom: true });
  assert.equal(positions.get('ch-alpha')?.anchor?.id, 'post-39');

  // Filtered, non-stream, or thread views are ignored.
  recordStreamReadingPosition(positions, { ...base, typeFilter: 'image' }, 'ch-alpha', { active: true, hasNewer: false, atBottom: true });
  recordStreamReadingPosition(positions, { ...base, viewMode: 'grid' }, 'ch-alpha', { active: true, hasNewer: false, atBottom: true });
  recordStreamReadingPosition(positions, { ...base, activeNav: channel('alpha', 't1') }, 'ch-alpha', { active: true, hasNewer: false, atBottom: true });
  assert.equal(positions.get('ch-alpha')?.anchor?.id, 'post-39');

  // Returning to the live bottom clears the stored position.
  recordStreamReadingPosition(positions, workspace(channel('alpha')), 'ch-alpha', { active: true, hasNewer: false, atBottom: true });
  assert.equal(positions.has('ch-alpha'), false);
});

test('navHistory preserves anchor and anchorFallback across Back, Forward, and interrupted preview restores', async () => {
  const origin = workspace(channel('alpha'), {
    scrollTop: 1273,
    anchor: { id: 'post-39', offset: -12 },
    anchorFallback: { id: 'post-40', offset: 38 },
    following: false
  });
  let rendered = origin;
  const requested = [];
  let finish;
  const pending = new Promise(resolve => { finish = resolve; });
  const history = createNavHistory(() => structuredClone(rendered), next => {
    requested.push(structuredClone(next));
    if (!next.lightboxAttachmentId) {
      rendered = structuredClone(next);
      return;
    }
    rendered = { ...origin, scrollTop: 940, anchor: { id: 'post-31', offset: 4 }, anchorFallback: { id: 'post-32', offset: 54 }, following: false };
    return pending;
  }, () => {});
  history.reset();
  rendered = workspace(channel('beta'));
  history.push(origin);
  history.go(-1);
  assert.deepEqual(rendered.anchor, { id: 'post-39', offset: -12 });
  assert.deepEqual(rendered.anchorFallback, { id: 'post-40', offset: 38 });
  history.go(1);
  rendered = { ...origin, lightboxAttachmentId: 'img-1', overlayItemId: 'post-39' };
  history.push(workspace(channel('beta')));
  history.go(-1);
  history.go(1);
  history.go(-1);
  finish();
  await pending;
  history.go(1);
  assert.deepEqual(requested.at(-1).anchor, { id: 'post-31', offset: 4 });
  assert.deepEqual(requested.at(-1).anchorFallback, { id: 'post-32', offset: 54 });
});
