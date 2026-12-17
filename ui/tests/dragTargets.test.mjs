import assert from 'node:assert/strict';
import { test } from 'node:test';
import { selectionEntries, selectionFiles } from '../src/lib/dragTargets.ts';

test('mixed selections keep note and attachment identity separate from native text exports', () => {
  const files = [{ id: 'one', item_id: 'album' }, { id: 'two', item_id: 'album' }];
  const note = { id: 'idea', body: 'Website redesign', updated_at: 'now' };
  assert.deepEqual(selectionEntries(files, [note]), [
    { item_id: 'album', attachment_id: 'one' },
    { item_id: 'album', attachment_id: 'two' },
    { item_id: 'idea' }
  ]);
  const exported = selectionFiles(files, [note]);
  assert.deepEqual(exported.slice(0, 2), files);
  assert.equal(exported[2].filename, 'Website redesign.txt');
  assert.match(exported[2].content_url, /^\/api\/v1\/items\/idea\/text/);
  assert.equal(selectionFiles(files, []), files);
});
