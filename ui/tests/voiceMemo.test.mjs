import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  attachmentChoices, minMemoMs, recordVoiceMemo, slideToCancel, voiceMemoFilename,
  voiceMemoMime, WaveHistory, withWebmDuration
} from '../src/lib/voiceMemo.ts';

test('prefers Opus in WebM, then WebM, MP4, Ogg and finally the browser default', () => {
  const supported = ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4', 'audio/ogg;codecs=opus'];
  for (let i = 0; i <= supported.length; i++) {
    assert.equal(voiceMemoMime(type => supported.slice(i).includes(type)), supported[i]);
  }
});

test('uses a sortable local timestamp and the audio container extension', () => {
  const when = new Date(2026, 0, 2, 3, 4, 5);
  for (const [type, extension] of [
    ['audio/webm;codecs=opus', 'webm'], ['audio/webm', 'webm'],
    ['audio/MP4; codecs=mp4a.40.2', 'm4a'], ['audio/ogg;codecs=opus', 'ogg']
  ]) {
    assert.equal(voiceMemoFilename(type, when), 'voice-memo-2026-01-02-030405.' + extension);
  }
});

test('adds duration only to unindexed streaming WebM and preserves all encoded audio', async () => {
  const header = Buffer.from(
    '1a45dfa39f4286810142f7810142f2810442f381084282847765626d4287810442858102' +
    '1853806701ffffffffffffff1549a966992ad7b1830f42404d80865765624b69745741865765624b6974',
    'hex'
  );
  const audio = Buffer.concat([Buffer.from('1654ae6b', 'hex'), Buffer.alloc(4096, 7)]);
  const original = new File([header, audio], 'memo.webm', { type: 'audio/webm' });
  const timed = await withWebmDuration(original, 1234.5);
  assert.equal(timed.name, original.name);
  assert.equal(timed.type, original.type);
  const bytes = Buffer.from(await timed.arrayBuffer());
  assert.equal(bytes.length, original.size + 11);
  assert.equal(bytes[52], header[52] + 11);
  assert.equal(bytes.readDoubleBE(header.length + 3), 1234.5);
  assert.deepEqual(bytes.subarray(header.length + 11), audio);
  assert.equal(await withWebmDuration(timed, 5000), timed);
  const truncated = original.slice(0, 60);
  assert.equal(await withWebmDuration(truncated, 5000), truncated);
  header[47] = 0;
  const indexed = new File([header, audio], 'indexed.webm');
  assert.equal(await withWebmDuration(indexed, 5000), indexed);
});

test('newest amplitude sits at the right edge and old samples scroll off the left', () => {
  const bars = new WaveHistory(3);
  const visible = () => [2, 1, 0].map(i => bars.fromRight(i));
  assert.deepEqual(visible(), [0, 0, 0]);
  bars.push(.25);
  assert.deepEqual(visible(), [0, 0, .25]);
  bars.push(.5);
  bars.push(.75);
  assert.deepEqual(visible(), [.25, .5, .75]);
  bars.push(2);
  assert.deepEqual(visible(), [.5, .75, 1]);
  bars.push(-.5);
  assert.deepEqual(visible(), [.75, 1, 0]);
  assert.equal(bars.length, 3);
  assert.equal(bars.fromRight(3), 0);
});

test('leftward drag arms, can be reversed, and uses the actual release position', () => {
  const slide = slideToCancel(320, 350);
  assert.equal(slide.progress(345), 0);
  assert.equal(slide.progress(253.5), .5);
  assert.ok(slide.progress(188) < 1);
  assert.equal(slide.progress(187), 1);
  assert.equal(slide.progress(40), 1);
  assert.equal(slide.release(40, 3200), 'cancel');
  assert.equal(slide.release(187, 20), 'cancel');
  assert.equal(slide.release(240, 900), 'send');
  assert.equal(slide.release(320, minMemoMs - 1), 'hint');
  assert.equal(slide.release(320, minMemoMs), 'send');
  assert.equal(slideToCancel(670, 740).release(530, 900), 'cancel');
});

test('mobile upload tiles pass the full set of native picker hints', () => {
  assert.deepEqual(attachmentChoices.map(({ label, accept }) => [label, accept]), [
    ['Photos', 'image/*'], ['Videos', 'video/*'], ['Audio', 'audio/*'],
    ['Documents', '.pdf,.doc,.docx,.txt,.md,.rtf,.csv,.xls,.xlsx,.ppt,.pptx,.epub,.pages,.numbers,.key,application/pdf,text/*'],
    ['Files', '*/*']
  ]);
});

function microphone(t, options = {}) {
  const events = [];
  const files = [];
  const preserved = [];
  const messages = [];
  const track = { enabled: true, stop: () => events.push('track stopped') };
  const stream = { getTracks: () => [track] };
  const controller = new AbortController();
  let device;
  class AudioContext {
    createAnalyser() { return { getByteTimeDomainData: values => values.fill(128) }; }
    createMediaStreamSource() { return { connect() {} }; }
    async close() { events.push('context closed'); }
  }
  class MediaRecorder {
    state = 'inactive';
    static isTypeSupported(type) { return type === options.type; }
    constructor(input, config) {
      assert.equal(input, stream);
      this.mimeType = config?.mimeType ?? '';
      device = this;
    }
    start() { this.state = 'recording'; }
    pause() { this.state = 'paused'; }
    resume() { this.state = 'recording'; }
    stop() {
      this.state = 'inactive';
      queueMicrotask(() => {
        this.ondataavailable?.({ data: new Blob([options.data ?? 'memo'], { type: this.mimeType || 'audio/mp4' }) });
        this.onstop?.();
      });
    }
  }
  const getUserMedia = async () => {
    if (options.deny) throw new DOMException('Denied', 'NotAllowedError');
    await options.delay;
    return stream;
  };
  Object.assign(globalThis, { window: new EventTarget(), document: new EventTarget(), AudioContext, MediaRecorder });
  Object.assign(window, { AudioContext, MediaRecorder });
  Object.defineProperty(navigator, 'mediaDevices', { configurable: true, value: { getUserMedia } });
  t.after(() => {
    controller.abort();
    delete navigator.mediaDevices;
    delete globalThis.AudioContext;
    delete globalThis.MediaRecorder;
    delete globalThis.window;
    delete globalThis.document;
  });
  return {
    events, track, files, messages, preserved,
    get device() { return device; },
    cancel: () => controller.abort(),
    start: () => recordVoiceMemo(controller.signal, (file, keep) => {
      files.push(file);
      preserved.push(keep);
    }, error => messages.push(error))
  };
}

test('browser-default recording uses the final blob type and waits for data after stop', async t => {
  const mic = microphone(t);
  const session = await mic.start();
  assert.equal(session.level(), 0);
  assert.equal(session.togglePause(), true);
  const paused = session.elapsed();
  assert.equal(mic.track.enabled, false);
  assert.equal(session.elapsed(), paused);
  assert.equal(session.togglePause(), false);
  assert.equal(mic.track.enabled, true);
  session.send();
  assert.deepEqual(mic.events, ['track stopped', 'context closed']);
  assert.equal(mic.files.length, 0);
  await Promise.resolve();
  assert.equal(mic.files.length, 1);
  assert.match(mic.files[0].name, /\.m4a$/);
  assert.equal(mic.files[0].type, 'audio/mp4');
  assert.equal(await mic.files[0].text(), 'memo');
  assert.deepEqual(mic.preserved, [false]);
  assert.deepEqual(mic.messages, []);
});

test('cancel before permission closes Web Audio immediately and stops the late stream', async t => {
  const { promise, resolve } = Promise.withResolvers();
  const mic = microphone(t, { delay: promise });
  const pending = mic.start();
  mic.cancel();
  assert.deepEqual(mic.events, ['context closed']);
  resolve();
  assert.equal(await pending, undefined);
  assert.equal(mic.device, undefined);
  assert.deepEqual(mic.events, ['context closed', 'track stopped']);
  assert.deepEqual(mic.files, []);
});

test('permission denial reports an actionable message without keeping the context alive', async t => {
  const mic = microphone(t, { deny: true });
  assert.equal(await mic.start(), undefined);
  assert.match(mic.messages[0], /allow microphone access/i);
  assert.deepEqual(mic.events, ['context closed']);
});

test('missing media APIs explain insecure connections and unsupported browsers before capture', async t => {
  const mic = microphone(t);
  delete navigator.mediaDevices;
  window.isSecureContext = false;
  assert.equal(await mic.start(), undefined);
  assert.match(mic.messages[0], /HTTPS/);
  window.isSecureContext = true;
  assert.equal(await mic.start(), undefined);
  assert.match(mic.messages[1], /unavailable in this browser/);
  assert.deepEqual(mic.events, []);
});

test('a recorder without type probing or pause can still send its default format', async t => {
  const mic = microphone(t);
  delete MediaRecorder.isTypeSupported;
  delete MediaRecorder.prototype.pause;
  const session = await mic.start();
  assert.equal(session.togglePause, undefined);
  session.send();
  await Promise.resolve();
  assert.equal(mic.files[0].type, 'audio/mp4');
  assert.deepEqual(mic.events, ['track stopped', 'context closed']);
});

for (const reason of ['hidden', 'draft switch', 'pagehide', 'ended', 'unexpected stop', 'device error']) {
  test(`a memo interrupted by ${reason} keeps the final audio for its draft without sending`, async t => {
    const mic = microphone(t, { type: 'audio/webm;codecs=opus' });
    const session = await mic.start();
    if (reason === 'hidden') {
      session.togglePause();
      document.hidden = true;
      document.dispatchEvent(new Event('visibilitychange'));
    }
    if (reason === 'draft switch') session.preserve();
    if (reason === 'pagehide') window.dispatchEvent(new Event('pagehide'));
    if (reason === 'ended') mic.track.onended();
    if (reason === 'unexpected stop') mic.device.stop();
    if (reason === 'device error') mic.device.onerror();
    await new Promise(resolve => setImmediate(resolve));
    assert.deepEqual(mic.preserved, [true]);
    assert.equal(await mic.files[0].text(), 'memo');
    assert.deepEqual(mic.messages, []);
    assert.deepEqual(mic.events, ['track stopped', 'context closed']);
    assert.equal(mic.device.state, 'inactive');
  });
}

for (const reason of ['abort', 'empty', 'explicit cancel while stopping']) {
  test(`no file or live capture after ${reason}`, async t => {
    const mic = microphone(t, { type: 'audio/webm;codecs=opus', data: reason === 'empty' ? '' : 'memo' });
    const session = await mic.start();
    assert.equal(mic.device.mimeType, 'audio/webm;codecs=opus');
    if (reason !== 'abort') session.send();
    if (reason !== 'empty') mic.cancel();
    await Promise.resolve();
    assert.deepEqual(mic.files, []);
    assert.equal(mic.messages.length, reason === 'empty' ? 1 : 0);
    assert.deepEqual(mic.events, ['track stopped', 'context closed']);
    assert.equal(mic.device.state, 'inactive');
  });
}
