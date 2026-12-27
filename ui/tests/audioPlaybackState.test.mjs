import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  AudioCapabilityError,
  AudioPlaybackError,
  classifyAudioError,
  reconcileAudioSlotsForAttachmentRemoval,
  reconcileAudioSlotsForContainerRemoval,
  reconcileAudioSlotsForItem,
  reconcileAudioSlotsForPage,
  WEB_AUDIO_UNAVAILABLE_EDITOR,
  WEB_AUDIO_UNAVAILABLE_PLAYBACK,
  webAudioSupport
} from '../src/lib/audioPlaybackState.ts';

function makeAudioItem(overrides = {}) {
  const fileA = {
    id: 'att_a',
    item_id: 'item_1',
    kind: 'audio',
    filename: 'drum_loop.wav',
    content_url: '/api/v1/attachments/att_a/content',
    ...overrides.fileA
  };
  const attachments = overrides.attachments ?? [fileA];
  return {
    id: 'item_1',
    seq: 10,
    channel_id: 'ch_general',
    channel_slug: 'general',
    thread_id: null,
    updated_at: '2026-01-01T00:00:10.000Z',
    attachments,
    ...overrides.item
  };
}

test('reconcileAudioSlotsForItem updates moved item across active track, A/B slots and Sample Editor without stopping playback', () => {
  const original = makeAudioItem();
  const other = makeAudioItem({
    item: { id: 'item_2', seq: 11, channel_id: 'ch_inspo', channel_slug: 'inspo' },
    fileA: { id: 'att_b', item_id: 'item_2', filename: 'pad.wav' }
  });
  const slots = {
    current: { item: original, file: original.attachments[0] },
    a: { item: original, file: original.attachments[0] },
    b: { item: other, file: other.attachments[0] },
    editor: { item: original, file: original.attachments[0] }
  };

  const moved = makeAudioItem({
    item: { seq: 15, channel_id: 'ch_notes', channel_slug: 'notes', updated_at: '2026-01-01T00:01:00.000Z' },
    fileA: { filename: 'drum_loop_renamed.wav' }
  });

  const next = reconcileAudioSlotsForItem(slots, original.id, moved);
  assert.equal(next.changed, true);
  assert.equal(next.currentRemoved, false);
  assert.deepEqual(next.removedFileIds, []);
  assert.equal(next.current?.item.channel_id, 'ch_notes');
  assert.equal(next.current?.item.channel_slug, 'notes');
  assert.equal(next.current?.file.filename, 'drum_loop_renamed.wav');
  assert.equal(next.a?.item.channel_slug, 'notes');
  assert.equal(next.b?.item.channel_slug, 'inspo');
  assert.equal(next.editor?.item?.channel_id, 'ch_notes');
  assert.equal(next.editor?.item?.channel_slug, 'notes');
  assert.equal(next.editor?.file.filename, 'drum_loop_renamed.wav');
  assert.equal(next.editor?.sourceUnavailable, false);

  // Stale snapshots must never regress a moved track back to its old channel.
  const stale = reconcileAudioSlotsForItem(next, original.id, original);
  assert.equal(stale.changed, false);
  assert.equal(stale.current?.item.channel_slug, 'notes');
  assert.equal(stale.editor?.item?.channel_slug, 'notes');
});

test('reconcileAudioSlotsForItem clears active track, A/B slots and Sample Editor source when item or attachment is deleted', () => {
  const item = makeAudioItem();
  const secondFile = { id: 'att_a2', item_id: 'item_1', kind: 'audio', filename: 'snare.wav', content_url: '/api/v1/attachments/att_a2/content' };
  const multi = makeAudioItem({ attachments: [item.attachments[0], secondFile] });
  const slots = {
    current: { item: multi, file: multi.attachments[0] },
    a: { item: multi, file: multi.attachments[0] },
    b: { item: multi, file: secondFile },
    editor: { item: multi, file: multi.attachments[0] }
  };

  // Deleting only one attachment keeps sibling audio slot B intact.
  const partial = makeAudioItem({
    item: { seq: 12, updated_at: '2026-01-01T00:00:12.000Z' },
    attachments: [secondFile]
  });
  const afterAttDelete = reconcileAudioSlotsForItem(slots, 'item_1', partial);
  assert.equal(afterAttDelete.currentRemoved, true);
  assert.equal(afterAttDelete.current, undefined);
  assert.equal(afterAttDelete.a, undefined);
  assert.equal(afterAttDelete.b?.file.id, 'att_a2');
  assert.equal(afterAttDelete.editor?.item, undefined);
  assert.equal(afterAttDelete.editor?.sourceUnavailable, true);
  assert.deepEqual(afterAttDelete.removedFileIds, ['att_a']);

  // Deleting the whole item clears remaining slot B too.
  const afterItemDelete = reconcileAudioSlotsForItem(afterAttDelete, 'item_1', undefined);
  assert.equal(afterItemDelete.b, undefined);
  assert.deepEqual(afterItemDelete.removedFileIds.sort(), ['att_a', 'att_a2']);
});

test('attachment removal, container removal and complete Audio page refresh purge stale slots while filtered views keep tracks', () => {
  const gen = makeAudioItem();
  const notes = makeAudioItem({
    item: { id: 'item_2', seq: 11, channel_id: 'ch_notes', channel_slug: 'notes', thread_id: 'th_1' },
    fileA: { id: 'att_notes', item_id: 'item_2', filename: 'notes.wav' }
  });
  const slots = {
    current: { item: gen, file: gen.attachments[0] },
    a: { item: gen, file: gen.attachments[0] },
    b: { item: notes, file: notes.attachments[0] },
    editor: { item: gen, file: gen.attachments[0] }
  };

  const byAttachment = reconcileAudioSlotsForAttachmentRemoval(slots, 'att_notes');
  assert.equal(byAttachment.currentRemoved, false);
  assert.equal(byAttachment.a?.file.id, 'att_a');
  assert.equal(byAttachment.b, undefined);
  assert.deepEqual(byAttachment.removedFileIds, ['att_notes']);

  const byChannel = reconcileAudioSlotsForContainerRemoval(slots, { channelId: 'ch_general' });
  assert.equal(byChannel.currentRemoved, true);
  assert.equal(byChannel.current, undefined);
  assert.equal(byChannel.a, undefined);
  assert.equal(byChannel.b?.file.id, 'att_notes');
  assert.equal(byChannel.editor?.sourceUnavailable, true);

  const byThread = reconcileAudioSlotsForContainerRemoval(slots, { threadId: 'th_1' });
  assert.equal(byThread.currentRemoved, false);
  assert.equal(byThread.a?.file.id, 'att_a');
  assert.equal(byThread.b, undefined);

  // Filtered page missing tracks (complete: false) must NOT clear filtered-out active or A/B tracks.
  const filteredEmpty = reconcileAudioSlotsForPage(slots, [], false);
  assert.equal(filteredEmpty.changed, false);
  assert.equal(filteredEmpty.current?.file.id, 'att_a');
  assert.equal(filteredEmpty.a?.file.id, 'att_a');
  assert.equal(filteredEmpty.b?.file.id, 'att_notes');

  // Complete unfiltered empty Audio page clears deleted tracks & A/B pins.
  const completeEmpty = reconcileAudioSlotsForPage(slots, [], true);
  assert.equal(completeEmpty.currentRemoved, true);
  assert.equal(completeEmpty.current, undefined);
  assert.equal(completeEmpty.a, undefined);
  assert.equal(completeEmpty.b, undefined);
  assert.equal(completeEmpty.editor?.sourceUnavailable, true);
  assert.deepEqual(completeEmpty.removedFileIds.sort(), ['att_a', 'att_notes']);
});

test('webAudioSupport and classifyAudioError handle missing AudioContext/OfflineAudioContext without leaking raw JS errors', () => {
  const FakeAC = function AudioContext() {};
  const FakeOAC = function OfflineAudioContext() {};

  assert.equal(webAudioSupport({ AudioContext: FakeAC, OfflineAudioContext: FakeOAC }).supported, true);
  assert.equal(webAudioSupport({ AudioContext: undefined, OfflineAudioContext: FakeOAC }).supported, false);
  assert.equal(webAudioSupport({ AudioContext: FakeAC, OfflineAudioContext: undefined }).supported, false);
  assert.equal(webAudioSupport({}).supported, false);
  // Shadowing AudioContext to undefined must not fall back to webkitAudioContext.
  assert.equal(webAudioSupport({ AudioContext: undefined, webkitAudioContext: FakeAC, OfflineAudioContext: FakeOAC }).supported, false);
  // Legacy Safari without standard properties can still use webkit-prefixed constructors.
  assert.equal(webAudioSupport({ webkitAudioContext: FakeAC, webkitOfflineAudioContext: FakeOAC }).supported, true);

  for (const err of [
    new AudioCapabilityError(),
    new ReferenceError("Can't find variable: AudioContext"),
    new TypeError('AudioContext is not a constructor'),
    new ReferenceError('OfflineAudioContext is not defined')
  ]) {
    const info = classifyAudioError(err, 'Could not play audio.', { AudioContext: FakeAC, OfflineAudioContext: FakeOAC });
    assert.equal(info.kind, 'unsupported');
    assert.equal(info.retryable, false);
    assert.equal(info.message, WEB_AUDIO_UNAVAILABLE_PLAYBACK);
    assert.doesNotMatch(info.message, /AudioContext|OfflineAudioContext|Can't find variable|is not a constructor/i);
  }

  const editorInfo = classifyAudioError(
    new TypeError('window.OfflineAudioContext is not a constructor'),
    'Could not load this sample.',
    {},
    WEB_AUDIO_UNAVAILABLE_EDITOR
  );
  assert.equal(editorInfo.kind, 'unsupported');
  assert.equal(editorInfo.retryable, false);
  assert.equal(editorInfo.message, WEB_AUDIO_UNAVAILABLE_EDITOR);
  assert.doesNotMatch(editorInfo.message, /AudioContext|OfflineAudioContext/i);

  // Transient network and decode errors remain retryable.
  const net = classifyAudioError(
    new AudioPlaybackError('network', 'Audio unavailable. Check your connection or source drive.', true),
    'Could not play audio.',
    { AudioContext: FakeAC, OfflineAudioContext: FakeOAC }
  );
  assert.equal(net.kind, 'network');
  assert.equal(net.retryable, true);

  const decode = classifyAudioError(
    new AudioPlaybackError('decode', 'This browser could not decode the audio file.', true),
    'Could not play audio.',
    { AudioContext: FakeAC, OfflineAudioContext: FakeOAC }
  );
  assert.equal(decode.kind, 'decode');
  assert.equal(decode.retryable, true);
});
