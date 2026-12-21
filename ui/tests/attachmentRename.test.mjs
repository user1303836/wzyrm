import assert from 'node:assert/strict';
import { test } from 'node:test';
import { filenameEditKey, filenameError, filenameStemRange } from '../src/lib/filename.ts';

test('rename selects the stem before the last extension in input selection units', () => {
  for (const [name, stem] of [
    ['acid_loop_128bpm.wav', 'acid_loop_128bpm'],
    ['session.tar.gz', 'session.tar'],
    ['v1.2.final.png', 'v1.2.final'],
    ['.env', '.env'],
    ['.env.local', '.env'],
    ['Makefile', 'Makefile'],
    ['trailing.', 'trailing.'],
    ['𝄞 旋律.wav', '𝄞 旋律']
  ]) {
    assert.deepEqual(filenameStemRange(name), [0, stem.length], name);
  }
});

test('rename validates plain filenames and counts UTF-8 bytes after trimming', () => {
  for (const name of ['.env', 'Makefile', '  mix v2.wav  ', '日本語'.repeat(26), '  ' + 'é'.repeat(120)]) {
    assert.equal(filenameError(name), '', name);
  }
  for (const name of ['', '   ', ' . ', '..', '...', '../x', 'a/b', 'a\\b', 'x\0y', '\tname', 'a\n', 'a\u007fb', 'a\u0085']) {
    assert.ok(filenameError(name), name);
  }
  for (const name of ['x'.repeat(241), 'é'.repeat(120) + 'a']) assert.match(filenameError(name), /240/);
});

test('rename saves on plain Enter and lets IME, repeat, editing chords and consumed keys pass', () => {
  assert.equal(filenameEditKey({ key: 'Enter' }), 'save');
  assert.equal(filenameEditKey({ key: 'Escape' }), 'cancel');
  for (const key of ['Enter', 'Escape']) {
    for (const guards of [{ isComposing: true }, { keyCode: 229 }, { repeat: true }, { defaultPrevented: true }]) {
      assert.equal(filenameEditKey({ key, ...guards }), undefined);
    }
  }
  for (const modifier of ['altKey', 'metaKey', 'ctrlKey', 'shiftKey']) {
    for (const key of ['Enter', 'ArrowLeft', 'ArrowRight', 'a', 'c', 'v', 'x', 'z']) {
      assert.equal(filenameEditKey({ key, [modifier]: true }), undefined);
    }
  }
});
