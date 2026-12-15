import { test } from 'node:test';
import assert from 'node:assert/strict';
import { overlayDrag, startWindowDrag, windowDragHit } from '../src/lib/nativeWindow.ts';

class Target extends EventTarget {
  constructor(...selectors) {
    super();
    this.selectors = selectors;
  }
  matches(selector) { return selector.split(',').some(s => this.selectors.includes(s)); }
  closest(selector) { return this.matches(selector) ? this : null; }
}

globalThis.Element = Target;
const header = '[data-tauri-drag-region]';
const mouse = { button: 0, detail: 1, clientX: 90, clientY: 20, target: new Target('button') };

test('only the first primary press in the 38px titlebar can drag from a backdrop', () => {
  const hit = (data, mac = true) => windowDragHit({ ...mouse, ...data }, mac, true);
  assert.ok(hit({ clientY: 0 }));
  assert.ok(hit({ clientX: 78, clientY: 38 }));
  assert.ok(!hit({ clientY: 39 }));
  assert.ok(!hit({ clientX: 77 }));
  assert.ok(hit({ clientX: 10 }, false));
  for (const event of [{ button: 1 }, { button: 2 }, { detail: 0 }, { detail: 2 }, { defaultPrevented: true }]) {
    assert.ok(!hit(event));
  }
});

test('modal headers opt in below the titlebar, except controls and their descendants', () => {
  const hit = (target, data) => windowDragHit({ ...mouse, clientX: 12, clientY: 180, target, ...data }, true, false);
  assert.ok(hit(new Target(header)));
  assert.ok(!hit(new Target(header), { clientY: 38 }));
  assert.ok(!hit(new Target(header), { detail: 2 }));
  assert.ok(!hit(new Target(header), { button: 2 }));
  assert.ok(!hit(new Target('div'), { clientX: 200, clientY: 20 }));
  for (const control of ['button', 'label', 'input', 'select', 'textarea', 'a', '[role="slider"]',
    '[role="button"]', '[draggable="true"]', '[contenteditable]', '[data-tauri-drag-region="false"]']) {
    assert.ok(!hit(new Target(header, control)), control);
  }
});

test('native drag consumes the trailing click only after movement and releases its listeners', async t => {
  const button = new Target('button');
  assert.equal(overlayDrag(button), undefined);
  await startWindowDrag();
  const calls = [];
  globalThis.window = { __TAURI_INTERNALS__: { invoke: command => calls.push(command) } };
  t.after(() => { delete globalThis.window; });
  const drag = overlayDrag(button);
  const emit = (type, screenX = 100) => {
    const e = Object.assign(new Event(type, { cancelable: true }), {
      button: 0, detail: 1, clientX: 100, clientY: 16, screenX, screenY: 16
    });
    button.dispatchEvent(e);
    return e.defaultPrevented;
  };
  assert.ok(emit('mousedown'));
  assert.ok(!emit('click', 101));
  assert.ok(emit('mousedown'));
  emit('mousemove', 120);
  assert.ok(emit('click'));
  assert.ok(emit('mousedown'));
  assert.ok(emit('click', 130));
  drag.destroy();
  assert.ok(!emit('mousedown'));
  assert.deepEqual(calls, Array(3).fill('plugin:window|start_dragging'));
});
