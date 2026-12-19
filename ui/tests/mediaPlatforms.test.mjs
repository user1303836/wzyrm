import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { platformGroups, setMediaPlatforms } from '../src/lib/mediaPlatforms.ts';

const list = groups => groups.flatMap(g => g.sources);
const ids = groups => list(groups).map(p => p.id);

test('settings cover the entire hub registry once and keep direct links separate', () => {
  const registry = readFileSync(new URL('../../internal/xdl/platforms.go', import.meta.url), 'utf8');
  const server = Array.from(registry.matchAll(/\{ID: "([^"]+)", Label: "([^"]+)"/g), ([, id, label]) => ({ id, label }));
  const groups = platformGroups(undefined, {});
  assert.equal(groups.length, 5);
  assert.equal(server.length, 36);
  assert.equal(list(groups).length, server.length);
  assert.deepEqual(new Map(list(groups).map(p => [p.id, p.label])), new Map(server.map(p => [p.id, p.label])));
  const example = readFileSync(new URL('../../config.example.toml', import.meta.url), 'utf8');
  const section = example.split('[media.media_platforms]')[1].split('[')[0];
  const configured = Array.from(section.matchAll(/^# (\w+) = true$/gm), ([, id]) => id);
  assert.deepEqual(configured.sort(), ids(groups).sort());
  assert.ok(list(groups).every(p => p.enabled));
  assert.ok(!ids(groups).includes('direct'));
});

test('a partial or newer hub supplies available sources, labels and defaults', () => {
  const hub = [{ id: 'x', label: 'X', enabled: false }, { id: 'other', label: 'New service', enabled: false }];
  assert.deepEqual(list(platformGroups(hub, { other: true })), [hub[0], { ...hub[1], enabled: true }]);
  assert.deepEqual(ids(platformGroups(['arena', 'youtube'], {})).sort(), ['arena', 'youtube']);
  assert.deepEqual(platformGroups([], {}), []);
});

test('filter and group changes only touch displayed platforms, in one patch', () => {
  assert.deepEqual(ids(platformGroups(undefined, {}, ' ARENA ')), ['arena']);
  assert.equal(list(platformGroups(undefined, {}, 'gallery')).length, 9);
  assert.equal(list(platformGroups(undefined, {}, 'docs')).length, 4);
  assert.deepEqual(ids(platformGroups(undefined, {}, 'Hugging face')), ['huggingface_papers']);
  assert.deepEqual(ids(platformGroups(undefined, {}, 'twitter')), ['x']);
  const before = { x: false, future: true, arxiv: true };
  const research = ids(platformGroups(undefined, before, 'research'));
  assert.equal(research.length, 4);
  const after = setMediaPlatforms(before, research, false);
  assert.equal(before.arxiv, true);
  assert.equal(after.future, true);
  assert.equal(after.x, false);
  assert.equal(list(platformGroups(undefined, after, 'research')).filter(p => p.enabled).length, 0);
  assert.equal(list(platformGroups(undefined, after)).filter(p => p.enabled).length, 31);
  assert.deepEqual(ids(platformGroups(undefined, after, 'no such platform')), []);
});
