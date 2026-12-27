import assert from 'node:assert/strict';
import test from 'node:test';
import { hasOpenModal, observeOpenModal } from '../src/lib/layerStack.ts';
import { addArrival } from '../src/lib/transfers.ts';

function fakeDom(initialMatches = false) {
  let matches = initialMatches;
  const observers = [];
  const root = {
    querySelector(selector) {
      assert.match(selector, /dialog\[open\]/);
      assert.match(selector, /\[role="dialog"\]\[aria-modal="true"\]/);
      assert.match(selector, /\[data-global-pairing-approval="true"\]/);
      return matches ? {} : null;
    }
  };
  class FakeMutationObserver {
    constructor(cb) {
      this.cb = cb;
      this.disconnected = false;
      observers.push(this);
    }
    observe(_target, opts) {
      this.opts = opts;
    }
    disconnect() {
      this.disconnected = true;
    }
  }
  return {
    root,
    observers,
    FakeMutationObserver,
    setOpen(next) {
      matches = next;
      for (const observer of observers) {
        if (!observer.disconnected) observer.cb([]);
      }
    }
  };
}

test('#40: hasOpenModal and observeOpenModal track modal lifecycle and ignore redundant mutations', () => {
  const dom = fakeDom(false);
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'MutationObserver');
  Object.defineProperty(globalThis, 'MutationObserver', { configurable: true, value: dom.FakeMutationObserver });
  try {
    assert.equal(hasOpenModal(dom.root), false);
    const transitions = [];
    const stop = observeOpenModal(open => transitions.push(open), dom.root);
    assert.equal(dom.observers.length, 1);
    assert.deepEqual(dom.observers[0].opts, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['open', 'aria-modal', 'role']
    });

    // Unrelated DOM churn while no modal is open does not fire
    dom.setOpen(false);
    assert.deepEqual(transitions, []);

    // Modal opens (e.g. Settings -> Rules)
    dom.setOpen(true);
    assert.equal(hasOpenModal(dom.root), true);
    assert.deepEqual(transitions, [true]);

    // Switching from Settings to another modal does not flicker false
    dom.setOpen(true);
    assert.deepEqual(transitions, [true]);

    // Modal closes -> deferred toast can surface
    dom.setOpen(false);
    assert.equal(hasOpenModal(dom.root), false);
    assert.deepEqual(transitions, [true, false]);

    // Cleanup disconnects observer
    stop();
    assert.equal(dom.observers[0].disconnected, true);
    dom.setOpen(true);
    assert.deepEqual(transitions, [true, false]);
  } finally {
    if (previous) Object.defineProperty(globalThis, 'MutationObserver', previous);
    else delete globalThis.MutationObserver;
  }
});

test('#40: deferred arrivals surface newest item first while active hover keeps current item stable', () => {
  const first = { item: { id: 'a' } };
  const second = { item: { id: 'b' } };
  // Deferred (not actively hovered/interacting): newest arrival leads when modal closes
  assert.deepEqual(addArrival([first], second, false).map(e => e.item.id), ['b', 'a']);
  // Actively hovered in workspace: current card stays stable under pointer
  assert.deepEqual(addArrival([first], second, true).map(e => e.item.id), ['a', 'b']);
});
