import assert from 'node:assert/strict';
import test from 'node:test';
import { exclusiveVideo, pauseActiveMedia, videoFullscreen } from '../src/lib/mediaPlayback.ts';

test('video-only fullscreen on iPhone keeps the native receiver and hides unsupported actions', () => {
  const player = { ownerDocument: { fullscreenEnabled: false } };
  const video = { webkitEnterFullscreen() { this.entered = true; } };
  videoFullscreen(player, video)();
  assert.equal(video.entered, true);
  assert.equal(videoFullscreen(player, {}), undefined);
});

test('standard fullscreen retains the custom player and can exit', async () => {
  const ownerDocument = {
    fullscreenEnabled: true,
    exitFullscreen() { this.fullscreenElement = null; }
  };
  const player = { ownerDocument, requestFullscreen() { ownerDocument.fullscreenElement = this; } };
  const toggle = videoFullscreen(player, { webkitEnterFullscreen() { assert.fail('unexpected fallback'); } });
  await toggle();
  assert.equal(ownerDocument.fullscreenElement, player);
  await toggle();
  assert.equal(ownerDocument.fullscreenElement, null);
});

class FakeVideo extends EventTarget {
  paused = true;
  pauseCalls = 0;

  play() {
    this.paused = false;
    this.dispatchEvent(new Event('play'));
  }

  pause() {
    this.paused = true;
    this.pauseCalls++;
  }
}

function installFakeDom(videos) {
  const prevDoc = globalThis.document;
  const prevWin = globalThis.window;
  const win = new EventTarget();
  globalThis.document = { querySelectorAll: (sel) => (sel === 'video' ? videos : []) };
  globalThis.window = win;
  return {
    win,
    restore() {
      globalThis.document = prevDoc;
      globalThis.window = prevWin;
    }
  };
}

test('opening a video preview pauses underlying playing videos and notifies audio players', () => {
  const inlineVideo = new FakeVideo();
  const previewVideo = new FakeVideo();
  const env = installFakeDom([inlineVideo, previewVideo]);
  const audioEvents = [];
  env.win.addEventListener('wzyrm-audio-play', (e) => audioEvents.push(e.detail));

  const a = exclusiveVideo(inlineVideo);
  const b = exclusiveVideo(previewVideo);
  try {
    inlineVideo.play();
    assert.equal(inlineVideo.paused, false);

    // Opening Lightbox / preview pauses background videos even before the preview video starts.
    pauseActiveMedia();
    assert.equal(inlineVideo.paused, true);
    assert.equal(inlineVideo.pauseCalls, 1);

    // Starting playback in preview keeps preview playing and stops any restarted background video.
    inlineVideo.play();
    assert.equal(inlineVideo.paused, false);
    previewVideo.play();
    assert.equal(inlineVideo.paused, true);
    assert.equal(previewVideo.paused, false);

    // Audio playback starting elsewhere pauses any playing video.
    env.win.dispatchEvent(new CustomEvent('wzyrm-audio-play', { detail: Symbol('audio') }));
    assert.equal(previewVideo.paused, true);
    assert.ok(audioEvents.length >= 3);
  } finally {
    a.destroy();
    b.destroy();
    env.restore();
  }
});

test('destroying exclusiveVideo detaches listeners cleanly', () => {
  const video = new FakeVideo();
  const env = installFakeDom([video]);
  const handle = exclusiveVideo(video);
  try {
    video.paused = false;
    handle.destroy();
    env.win.dispatchEvent(new CustomEvent('wzyrm-audio-play', { detail: Symbol('audio') }));
    assert.equal(video.paused, false);
    assert.equal(video.pauseCalls, 0);
  } finally {
    env.restore();
  }
});
