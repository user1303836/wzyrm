import assert from 'node:assert/strict';
import { test } from 'node:test';
import { copyResultToast, editorLabels, fileActionLabels, postActionLabels, selectionCopyLabel } from '../src/lib/actionLabels.ts';

test('selection copy labels stay honest in browser mode and preserve desktop copy labels', () => {
  const image = { kind: 'image' };
  const file = { kind: 'file' };
  const audio = { kind: 'audio' };
  for (const selection of [[image], [image, image], [file], Array.from({ length: 6 }, () => file)]) {
    assert.deepEqual(selectionCopyLabel(selection, true, true), {
      label: 'Copy selected files', buttonText: 'Copy'
    });
  }
  assert.deepEqual(selectionCopyLabel([image], false, true), {
    label: 'Copy image', buttonText: 'Copy image'
  });
  assert.deepEqual(selectionCopyLabel([image], false, false), {
    label: 'Copy link', buttonText: 'Copy link'
  });
  assert.deepEqual(selectionCopyLabel([file], false, true), {
    label: 'Copy link', buttonText: 'Copy link'
  });
  assert.deepEqual(selectionCopyLabel([audio], false, true), {
    label: 'Copy link', buttonText: 'Copy link'
  });
  assert.deepEqual(selectionCopyLabel([image, image], false, true), {
    label: 'Copy links', buttonText: 'Copy links'
  });
  assert.deepEqual(selectionCopyLabel([image, file], false, true), {
    label: 'Copy links', buttonText: 'Copy links'
  });
  assert.deepEqual(selectionCopyLabel(Array.from({ length: 6 }, () => file), false, true), {
    label: 'Copy links', buttonText: 'Copy links'
  });
  assert.equal(copyResultToast('File link copied'), 'File link copied');
  assert.equal(copyResultToast('File links copied'), 'File links copied');
  for (const nativeOrImage of ['Image copied', 'File copied', '2 files copied', 'Copied']) {
    assert.equal(copyResultToast(nativeOrImage), null);
  }
});

test('one file has one target even when filing actions affect four siblings together', () => {
  assert.deepEqual(fileActionLabels('audio', true), {
    copy: 'Copy this file', share: 'Share this file', remove: 'Remove this file'
  });
  assert.equal(fileActionLabels('audio', false).copy, 'Copy link to this file');
  assert.equal(fileActionLabels('image', false).copy, 'Copy this image');
  assert.deepEqual(postActionLabels(4, false), {
    move: 'Move entire post (4 files)', pin: 'Pin entire post',
    archive: 'Archive entire post', delete: 'Delete entire post (4 files)'
  });
  assert.equal(postActionLabels(4, true).pin, 'Unpin entire post');
});

test('single-file posts and notes keep compact filing commands', () => {
  for (const count of [0, 1]) {
    assert.deepEqual(postActionLabels(count, false), {
      move: 'Move to…', pin: 'Pin', archive: 'Archive', delete: 'Delete entire post'
    });
  }
});

test('only local linked files open the original in the selected editor', () => {
  const original = editorLabels('linked', true);
  assert.equal(original.inApp('Preview'), 'Open original in Preview');
  assert.match(original.description, /modify the linked file/);
  for (const [mode, local] of [['linked', false], ['cow_clone', true], ['managed', true], ['managed', false]]) {
    const copy = editorLabels(mode, local);
    assert.equal(copy.menu, 'Open copy with…');
    assert.equal(copy.inApp('Preview'), 'Open copy in Preview');
    assert.match(copy.description, /won’t modify the original/);
  }
});
