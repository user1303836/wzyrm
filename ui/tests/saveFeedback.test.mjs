import assert from 'node:assert/strict';
import { test } from 'node:test';
import { channelIndex } from '../src/lib/channels.ts';
import { saveFeedback } from '../src/lib/saveFeedback.ts';

const channels = channelIndex([
  { id: 'default', slug: 'general', name: 'general' },
  { id: 'studio', slug: 'studio-mixes', name: 'Studio mixes' },
  { id: 'scratch', slug: '_', name: '_' }
]);
const note = { id: 'note-id', channel_id: 'default', channel_slug: 'general' };
const file = { id: 'file-id', channel_id: 'studio', channel_slug: 'old-name' };

test('a hidden default save offers Show for the exact note, even when a sibling is visible', () => {
  const result = saveFeedback([note, file], channels, id => id === file.id);
  assert.equal(result.message, 'Saved to #general');
  assert.equal(result.actionLabel, 'Show');
  assert.equal(result.item, note);
  assert.equal(saveFeedback([note, file], channels, () => true), undefined);
});

test('save feedback uses live display names and the actual routed destination', () => {
  const hidden = item => saveFeedback([item], channels, () => false);
  assert.equal(hidden(file).message, 'Saved to #Studio mixes');
  assert.equal(hidden({ ...note, channel_id: 'scratch' }).message, 'Saved to Scratchpad');
  const routed = { ...file, routing_applied: { rule_name: 'Proofs' } };
  assert.equal(hidden(routed).actionLabel, 'Show');
  assert.equal(hidden(routed).message, 'Saved to #Studio mixes · Applied Proofs');
  assert.equal(saveFeedback([routed], channels, () => true).actionLabel, 'Undo');
  assert.equal(saveFeedback([routed], channels, () => true).message, 'Applied Proofs');
});
