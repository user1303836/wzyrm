import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { parseSearchFilters, editSearch, toggleFilter, updateSearchText, colorNames } from '../src/lib/searchFilters.ts';
import { localDayStartISO, localDayEndISO } from '../src/lib/dateFilter.ts';

const now = new Date(2026, 0, 5, 13);
const examples = JSON.parse(readFileSync(new URL('../../internal/db/testdata/recall_phrases.json', import.meta.url)));
const parse = (raw, literal = false) => parseSearchFilters(raw, now, literal);
const dates = (start, end = start) => 'after:' + localDayStartISO(start) + ' before:' + localDayEndISO(end);

test('Quick Find distinguishes a tag from a channel without changing typed syntax', () => {
  const result = parse('in:#audio #audio');
  assert.deepEqual(result.filters.map(f => f.label), ['In #audio', 'Tag audio']);
  assert.equal(result.query, 'in:#audio #audio');
});

test('memory phrases become explicit independent filters and untouched free terms', () => {
  for (const { phrase: raw, structured, labels, text = '' } of examples) {
    const result = parse(raw);
    assert.equal(result.query, parse(structured, true).query, raw);
    assert.equal(result.text, text, raw);
    assert.deepEqual(
      result.filters.map(f => f.label),
      labels
    );
    assert.equal(parse(raw, true).query, raw);
  }
  assert.equal(
    parse('Orange landscape last winter pricing').query,
    'color:orange orient:landscape ' + dates('2024-12-01', '2025-02-28') + ' pricing'
  );
  for (const [raw, query] of [
    ['under 4 mins', 'duration:<4m'],
    ['over 1.5 sec', 'duration:>=1.5s'],
    ['under 10 seconds', 'duration:<10s'],
    ['over 2min', 'duration:>=2m'],
    ['under 1 minute', 'duration:<1m']
  ])
    assert.equal(parse(raw).query, query);
  for (const color of colorNames) assert.equal(parse(color.toUpperCase()).query, 'color:' + color);
  assert.equal(colorNames.length, 12);
});

test('filter controls toggle types, replace a single color or shape and preserve literal phrases', () => {
  const initial = parse('images blue "red shift"');
  const mixed = parse(toggleFilter(initial, 'type:video'));
  assert.equal(mixed.query, 'type:image color:blue type:video "red shift"');
  assert.equal(parse(toggleFilter(mixed, 'type:image')).query, 'color:blue type:video "red shift"');
  const color = parse(toggleFilter(initial, 'color:#ff8a22'));
  assert.equal(color.query, 'type:image color:#ff8a22 "red shift"');
  const shape = parse(toggleFilter(parse('blue portrait'), 'orient:landscape'));
  assert.equal(shape.query, 'color:blue orient:landscape');
  assert.equal(parse(toggleFilter(shape, 'is:screenshot', 1)).query, 'color:blue is:screenshot');
  assert.equal(toggleFilter(initial, 'color:unknown'), null);
});

test('local calendar bounds survive year changes, leap years, Monday and daylight saving', () => {
  for (const [raw, from, to] of [
    ['today', '2026-01-05'],
    ['yesterday', '2026-01-04'],
    ['this week', '2026-01-05'],
    ['this month', '2026-01-01', '2026-01-05'],
    ['last month', '2025-12-01', '2025-12-31'],
    ['last spring', '2025-03-01', '2025-05-31'],
    ['last summer', '2025-06-01', '2025-08-31'],
    ['last fall', '2025-09-01', '2025-11-30']
  ])
    assert.equal(parse(raw).query, dates(from, to));
  assert.equal(parseSearchFilters('last winter', new Date(2024, 2, 5)).query, dates('2023-12-01', '2024-02-29'));
  assert.equal(parseSearchFilters('yesterday', new Date(2026, 2, 9)).query, dates('2026-03-08'));
  assert.equal(parseSearchFilters('this week', new Date(2026, 10, 1)).query, dates('2026-10-26', '2026-11-01'));
  assert.equal(parse('date:2026-03-08').query, dates('2026-03-08'));
  assert.equal(parse('after:2026-03-08 before:2026-11-01').query, dates('2026-03-08', '2026-11-01'));
  assert.equal(parse('date:2026-02-29').text, 'date:2026-02-29');
});

test('structured aliases, CSV, hashtags and quoted device labels stay editable', () => {
  const raw =
    'has:img,vid after:7d in:#audio #dsp extension:.wav site:youtube.com pinned:true device:"Studio Mac" color:#4c80dd orient:portrait is:screenshot duration:>10m from:agent "red drum"';
  const result = parse(raw);
  assert.equal(result.text, '"red drum"');
  assert.deepEqual(
    result.filters.map(f => f.kind),
    ['type', 'type', 'after', 'in', 'tag', 'ext', 'domain', 'pinned', 'device', 'color', 'orient', 'is', 'duration', 'from']
  );
  assert.equal(result.filters.find(f => f.kind === 'device').value, 'Studio Mac');
  assert.match(result.query, /duration:>10m/);
  assert.equal(parse(result.query, true).query, result.query);
  assert.equal(parse('tag:dsp blue portrait', true).query, 'tag:dsp blue portrait');
  for (const raw of [
    '"blue portrait"',
    '"images yesterday"',
    '"type:image"',
    'https://youtube.com/blue',
    'duration:soon',
    'type:note,unknown',
    'pinned:maybe',
    'ext:.',
    'after:9999999w',
    'before:nonsense',
    'unknown:abc',
    'is:me',
    'color:opaque',
    'bluebird',
    'images.png',
    'device:"Office'
  ]) {
    assert.equal(parse(raw).filters.length, 0, raw);
    assert.equal(parse(raw).text, raw);
  }
});

test('typing through a recognized word, removing, toggling and replacing keeps other terms intact', () => {
  let raw = '';
  for (const c of 'images yesterday bluebird') {
    const current = parse(raw);
    raw = updateSearchText(raw, current, current.text + c, c);
  }
  assert.equal(raw, 'images yesterday bluebird');
  const result = parse(raw);
  assert.equal(result.text, 'bluebird');
  assert.equal(parse(editSearch(result, 0)).query, dates('2026-01-04') + ' bluebird');
  assert.equal(
    parse(editSearch(result, 1, 'date:last-month')).query,
    'type:image ' + dates('2025-12-01', '2025-12-31') + ' bluebird'
  );
  assert.equal(parse(editSearch(parse('in:#audio type:video'), 0, 'tag:mix')).query, 'tag:mix type:video');
});
