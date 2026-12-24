import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import {
  AUDITION_MONITOR_GAIN,
  AuditionBufferCache,
  MAX_AUDITION_CACHE_SLOTS,
  MAX_AUDITION_DURATION_MS,
  MAX_AUDITION_FLOAT_BYTES,
  MAX_AUDITION_INPUT_BYTES,
  TakeAuditionError,
  createTakeAuditionController,
  decodeCanonicalWav,
  hasEligibleWavCompanions,
  inspectCanonicalWav,
  isEligibleWavCandidate,
  normalizeAuditionWindow
} from '../src/lib/takeAudition.ts';

async function sha256Hex(bytes) {
  const owned = new Uint8Array(new ArrayBuffer(bytes.byteLength));
  owned.set(bytes);
  const digest = await crypto.subtle.digest('SHA-256', owned);
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, '0')).join('');
}

function buildCanonicalWav({
  channels = 2,
  sampleRate = 48000,
  bitsPerSample = 16,
  frameCount = 4800,
  audioFormat = 1,
  fillSample,
  extraBeforeData = null,
  extraAfterData = null,
  omitTrailingOddPad = false,
  danglingInsideRiff = 0,
  dataBeforeFmt = false,
  corruptDataSize = null,
  corruptRiffSize = null,
  corruptBlockAlign = null
} = {}) {
  const bytesPerSample = bitsPerSample / 8;
  const blockAlign = channels * bytesPerSample;
  const dataSize = frameCount * blockAlign;
  const beforePad = extraBeforeData ? extraBeforeData.byteLength % 2 : 0;
  const beforeLen = extraBeforeData ? 8 + extraBeforeData.byteLength + beforePad : 0;
  const afterPad = extraAfterData ? (omitTrailingOddPad ? 0 : extraAfterData.byteLength % 2) : 0;
  const afterLen = extraAfterData ? 8 + extraAfterData.byteLength + afterPad : 0;
  const totalBytes = 44 + beforeLen + dataSize + afterLen + danglingInsideRiff;
  const buf = new ArrayBuffer(totalBytes);
  const bytes = new Uint8Array(buf);
  const view = new DataView(buf);

  const writeFourCC = (off, str) => {
    for (let i = 0; i < 4; i++) bytes[off + i] = str.charCodeAt(i);
  };

  writeFourCC(0, 'RIFF');
  view.setUint32(4, corruptRiffSize ?? (totalBytes - 8), true);
  writeFourCC(8, 'WAVE');

  const writeFmt = (off) => {
    writeFourCC(off, 'fmt ');
    view.setUint32(off + 4, 16, true);
    view.setUint16(off + 8, audioFormat, true);
    view.setUint16(off + 10, channels, true);
    view.setUint32(off + 12, sampleRate, true);
    view.setUint32(off + 16, sampleRate * blockAlign, true);
    view.setUint16(off + 20, corruptBlockAlign ?? blockAlign, true);
    view.setUint16(off + 22, bitsPerSample, true);
    return off + 24;
  };

  const writeData = (off) => {
    writeFourCC(off, 'data');
    view.setUint32(off + 4, corruptDataSize ?? dataSize, true);
    let pos = off + 8;
    const scale = 2 ** (bitsPerSample - 1);
    for (let f = 0; f < frameCount; f++) {
      for (let ch = 0; ch < channels; ch++) {
        const value = fillSample ? fillSample(f, ch) : 0;
        const n = Math.max(-scale, Math.min(scale - 1, Math.round(value * scale)));
        if (bitsPerSample === 16) {
          view.setInt16(pos, n, true);
          pos += 2;
        } else if (bitsPerSample === 24) {
          view.setInt16(pos, n, true);
          pos += 2;
          view.setInt8(pos++, n >> 16);
        }
      }
    }
    return off + 8 + dataSize;
  };

  let offset = 12;
  if (dataBeforeFmt) {
    offset = writeData(offset);
    offset = writeFmt(offset);
  } else {
    offset = writeFmt(offset);
    if (extraBeforeData) {
      writeFourCC(offset, 'JUNK');
      view.setUint32(offset + 4, extraBeforeData.byteLength, true);
      bytes.set(extraBeforeData, offset + 8);
      offset += beforeLen;
    }
    offset = writeData(offset);
    if (extraAfterData) {
      writeFourCC(offset, 'FLLR');
      view.setUint32(offset + 4, extraAfterData.byteLength, true);
      bytes.set(extraAfterData, offset + 8);
      offset += afterLen;
    }
  }
  return bytes;
}

// Instrumented AudioContext double allocating real Float32Array channel buffers and tracking peak live PCM bytes.
function makeFakeAudioContext() {
  const started = [];
  const stopped = [];
  const gains = [];
  const liveBuffers = new Set();
  let liveFloatBytes = 0;
  let peakLiveFloatBytes = 0;
  let closed = false;
  let currentSource = null;

  const ctx = {
    state: 'running',
    destination: { kind: 'dest' },
    async close() {
      closed = true;
    },
    createBuffer(channels, length, sampleRate) {
      const chs = Array.from({ length: channels }, () => new Float32Array(length));
      const floatBytes = channels * length * Float32Array.BYTES_PER_ELEMENT;
      const bufObj = {
        numberOfChannels: channels,
        length,
        sampleRate,
        floatBytes,
        getChannelData(ch) {
          return chs[ch];
        },
        release() {
          if (liveBuffers.delete(bufObj)) {
            liveFloatBytes -= floatBytes;
          }
        }
      };
      liveBuffers.add(bufObj);
      liveFloatBytes += floatBytes;
      if (liveFloatBytes > peakLiveFloatBytes) {
        peakLiveFloatBytes = liveFloatBytes;
      }
      return bufObj;
    },
    createGain() {
      const node = {
        gain: { value: 1 },
        connect() {},
        disconnect() {}
      };
      gains.push(node);
      return node;
    },
    createBufferSource() {
      const src = {
        buffer: null,
        onended: null,
        connect() {},
        disconnect() {},
        start(when = 0, offset = 0, duration) {
          currentSource = src;
          started.push({ when, offset, duration, buffer: src.buffer, gain: gains.at(-1)?.gain.value });
        },
        stop() {
          stopped.push(src);
        }
      };
      return src;
    }
  };

  return {
    ctx,
    started,
    stopped,
    gains,
    getLiveFloatBytes: () => liveFloatBytes,
    getPeakLiveFloatBytes: () => peakLiveFloatBytes,
    isClosed: () => closed,
    finishCurrent: () => currentSource?.onended?.()
  };
}

async function makeEntryForBytes(id, bytes, overrides = {}) {
  return {
    id,
    item_id: 'post-1',
    channel_id: 'ch-1',
    filename: `${id}.wav`,
    mime_type: 'audio/wav',
    size: bytes.byteLength,
    sha256: await sha256Hex(bytes),
    duration_ms: 1000,
    sort_order: 1,
    audition_eligible: true,
    ...overrides
  };
}

test('takeAudition.ts is strictly isolated from shared global audio engine', () => {
  const src = readFileSync(resolve(import.meta.dirname, '../src/lib/takeAudition.ts'), 'utf8');
  assert.equal(src.includes('audioEngine'), false);
});

test('decodeCanonicalWav decodes mono/stereo PCM16 and packed PCM24 at 44.1/48 kHz with sample-0 intact and no normalization', () => {
  const pcm16 = buildCanonicalWav({
    channels: 1,
    sampleRate: 44100,
    bitsPerSample: 16,
    frameCount: 4,
    fillSample: (f) => [0.25, -0.25, 0, -1.0][f]
  });
  const dec16 = decodeCanonicalWav(pcm16);
  assert.equal(dec16.channels, 1);
  assert.equal(dec16.sampleRate, 44100);
  assert.equal(dec16.bitsPerSample, 16);
  assert.equal(dec16.frameCount, 4);
  assert.ok(Math.abs(dec16.channelData[0][0] - 0.25) < 1e-4);
  assert.ok(Math.abs(dec16.channelData[0][1] - -0.25) < 1e-4);
  assert.equal(dec16.channelData[0][2], 0);
  assert.equal(dec16.channelData[0][3], -1.0);

  const pcm24 = buildCanonicalWav({
    channels: 2,
    sampleRate: 48000,
    bitsPerSample: 24,
    frameCount: 4,
    extraBeforeData: new Uint8Array([1, 2, 3]), // properly padded odd chunk
    extraAfterData: new Uint8Array([9, 8, 7]), // properly padded trailing odd chunk at EOF
    fillSample: (f, ch) => (ch === 0 ? [0.125, -0.5, 0.75, -1.0][f] : [-0.125, 0.5, -0.25, 0.999999][f])
  });
  const dec24 = decodeCanonicalWav(pcm24);
  assert.equal(dec24.channels, 2);
  assert.equal(dec24.sampleRate, 48000);
  assert.equal(dec24.bitsPerSample, 24);
  assert.ok(Math.abs(dec24.channelData[0][0] - 0.125) < 1e-6);
  assert.ok(Math.abs(dec24.channelData[0][1] - -0.5) < 1e-6);
  assert.ok(Math.abs(dec24.channelData[0][3] - -1.0) < 1e-6);
  assert.ok(Math.abs(dec24.channelData[1][0] - -0.125) < 1e-6);
  assert.ok(Math.abs(dec24.channelData[1][2] - -0.25) < 1e-6);
});

test('#17 inspectCanonicalWav and decodeCanonicalWav reject malformed/unordered/unpadded/dangling WAVs BEFORE allocating', () => {
  const cases = [
    ['too short', new Uint8Array(20), 'invalid_header'],
    ['oversize input bytes', new Uint8Array(MAX_AUDITION_INPUT_BYTES + 1), 'file_too_large'],
    ['non-RIFF', new Uint8Array(64), 'invalid_header'],
    ['data before fmt', buildCanonicalWav({ dataBeforeFmt: true, frameCount: 16 }), 'invalid_header'],
    ['missing odd-byte pad at EOF', buildCanonicalWav({ extraAfterData: new Uint8Array([1, 2, 3]), omitTrailingOddPad: true, frameCount: 16 }), 'truncated_data'],
    ['7 dangling bytes inside RIFF', buildCanonicalWav({ danglingInsideRiff: 7, frameCount: 16 }), 'truncated_data'],
    ['IEEE float WAV', buildCanonicalWav({ audioFormat: 3, frameCount: 16 }), 'unsupported_format'],
    ['3 channels', buildCanonicalWav({ channels: 3, frameCount: 16 }), 'unsupported_channels'],
    ['96 kHz sample rate', buildCanonicalWav({ sampleRate: 96000, frameCount: 16 }), 'unsupported_sample_rate'],
    ['8-bit depth', (() => { const w = buildCanonicalWav({ bitsPerSample: 16, frameCount: 16 }); new DataView(w.buffer).setUint16(34, 8, true); return w; })(), 'unsupported_bit_depth'],
    ['misaligned data chunk', buildCanonicalWav({ channels: 2, bitsPerSample: 16, frameCount: 16, corruptDataSize: 63 }), 'misaligned_data'],
    ['truncated data chunk', buildCanonicalWav({ channels: 2, bitsPerSample: 16, frameCount: 16, corruptDataSize: 1000 }), 'truncated_data'],
    ['truncated RIFF size', buildCanonicalWav({ channels: 2, bitsPerSample: 16, frameCount: 16, corruptRiffSize: 5000 }), 'truncated_data'],
    ['bad blockAlign', buildCanonicalWav({ channels: 2, bitsPerSample: 16, frameCount: 16, corruptBlockAlign: 8 }), 'invalid_header'],
    ['> 10s duration (480,001 frames mono PCM16)', buildCanonicalWav({ channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 480_001 }), 'duration_exceeded']
  ];

  for (const [label, bytes, expectedReason] of cases) {
    let allocated = false;
    assert.throws(
      () =>
        decodeCanonicalWav(bytes, {
          onBeforeAllocate() {
            allocated = true;
          }
        }),
      (err) => err instanceof TakeAuditionError && err.reason === expectedReason,
      label
    );
    assert.equal(allocated, false, `must not allocate Float32Array for ${label}`);
  }

  const exactMax = buildCanonicalWav({ channels: 2, sampleRate: 48000, bitsPerSample: 24, frameCount: 480_000 });
  assert.equal(exactMax.byteLength, MAX_AUDITION_INPUT_BYTES);
  const inspected = inspectCanonicalWav(exactMax);
  assert.equal(inspected.durationMs, MAX_AUDITION_DURATION_MS);
  assert.equal(inspected.floatBytes, 3_840_000);
});

test('#12 total live PCM float bytes (cache + active playback buffer) stay strictly <= 7,680,000 B across 3 max-size WAVs', async () => {
  const cache = new AuditionBufferCache(MAX_AUDITION_CACHE_SLOTS, MAX_AUDITION_FLOAT_BYTES);
  cache.set('a', { floatBytes: 3_840_000 });
  cache.set('b', { floatBytes: 3_840_000 });
  assert.ok(cache.get('a'));
  assert.deepEqual(cache.prepareForAllocation(3_840_000, 'c'), ['b']);

  const maxWav1 = buildCanonicalWav({ channels: 2, sampleRate: 48000, bitsPerSample: 16, frameCount: 480_000, fillSample: () => 0.1 });
  const maxWav2 = buildCanonicalWav({ channels: 2, sampleRate: 48000, bitsPerSample: 16, frameCount: 480_000, fillSample: () => 0.2 });
  const maxWav3 = buildCanonicalWav({ channels: 2, sampleRate: 48000, bitsPerSample: 16, frameCount: 480_000, fillSample: () => 0.3 });

  const e1 = await makeEntryForBytes('w1', maxWav1, { duration_ms: 10000 });
  const e2 = await makeEntryForBytes('w2', maxWav2, { duration_ms: 10000 });
  const e3 = await makeEntryForBytes('w3', maxWav3, { duration_ms: 10000 });
  const map = new Map([['w1', maxWav1], ['w2', maxWav2], ['w3', maxWav3]]);

  const fake = makeFakeAudioContext();
  const observedPreAlloc = [];
  const controller = createTakeAuditionController({
    fetchBytes: async (entry) => map.get(entry.id),
    createAudioContext: () => fake.ctx,
    onBeforeDecodeAllocate: (inspection, stats) => {
      observedPreAlloc.push({
        residentSlots: stats.slotCount,
        residentBytes: stats.totalFloatBytes,
        incomingBytes: inspection.floatBytes
      });
      assert.ok(stats.slotCount < MAX_AUDITION_CACHE_SLOTS);
      assert.ok(stats.totalFloatBytes + inspection.floatBytes <= MAX_AUDITION_FLOAT_BYTES);
    }
  });

  await controller.playWindow(e1, 0, 500);
  assert.equal(fake.getLiveFloatBytes(), 3_840_000);
  await controller.playWindow(e2, 0, 500);
  assert.equal(fake.getLiveFloatBytes(), 7_680_000);
  // Replaying cached e2 allocates ZERO extra float bytes!
  await controller.playFull(e2);
  assert.equal(fake.getLiveFloatBytes(), 7_680_000);
  // Loading e3 evicts e1 BEFORE allocating e3, keeping peak total live floats strictly <= 7,680,000 B!
  await controller.playWindow(e3, 0, 500);
  assert.equal(fake.getLiveFloatBytes(), 7_680_000);
  assert.equal(fake.getPeakLiveFloatBytes(), MAX_AUDITION_FLOAT_BYTES);
  assert.equal(observedPreAlloc.length, 3);
  assert.deepEqual(controller.getCacheStats().keys, [`w2:${e2.sha256}`, `w3:${e3.sha256}`]);

  controller.dispose();
  assert.equal(fake.isClosed(), true);
  assert.equal(fake.getLiveFloatBytes(), 0);
  assert.equal(controller.getCacheStats().slotCount, 0);
});

test('#04/#10/#17 audition transport enforces HTTP 200, redirect:error, size/SHA-256 verification, and late-fetch row binding', async () => {
  const validWav = buildCanonicalWav({ channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 4800, fillSample: () => 0.25 });
  const entry = await makeEntryForBytes('okwav', validWav, { duration_ms: 100 });
  const fake = makeFakeAudioContext();

  // 1. Reject HTTP 206 Partial Content!
  let seenInit = null;
  const c206 = createTakeAuditionController({
    fetchFn: async (_url, init) => {
      seenInit = init;
      return new Response(validWav, { status: 206 });
    },
    createAudioContext: () => fake.ctx
  });
  const s206 = await c206.playFull(entry);
  assert.equal(seenInit?.redirect, 'error');
  assert.equal(s206.state, 'unavailable');
  assert.equal(fake.started.length, 0);
  c206.dispose();

  // 2. Reject tampered bytes with wrong SHA-256!
  const tampered = new Uint8Array(validWav);
  tampered[tampered.byteLength - 1] ^= 0xff;
  const cHash = createTakeAuditionController({
    fetchFn: async () => new Response(tampered, { status: 200, headers: { 'Content-Length': String(tampered.byteLength) } }),
    createAudioContext: () => fake.ctx
  });
  const sHash = await cHash.playFull(entry);
  assert.equal(sHash.state, 'unavailable');
  assert.equal(fake.started.length, 0);
  cHash.dispose();

  // 3. Reject late fetch if focus moved to another row (e.g. studio.txt) before fetch resolved!
  let focusedId = 'okwav';
  let releaseFetch;
  const cLate = createTakeAuditionController({
    fetchBytes: () =>
      new Promise((resolve) => {
        releaseFetch = () => resolve(validWav);
      }),
    isEntryCurrent: (id) => id === focusedId,
    createAudioContext: () => fake.ctx
  });
  const pendingPlay = cLate.playWindow(entry, 0, 500);
  focusedId = 'studio-txt';
  releaseFetch();
  await pendingPlay;
  assert.equal(fake.started.length, 0, 'late fetch must never play after focus moved to another row');
  cLate.dispose();

  // 4. Stalled fetch deadline transitions cleanly from loading -> unavailable without permanently demoting the WAV!
  const timeoutStatuses = [];
  let demotedOnTimeout = false;
  const cTimeout = createTakeAuditionController({
    timeoutMs: 25,
    fetchFn: (_url, init) =>
      new Promise((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => {
          reject(new DOMException('Aborted', 'AbortError'));
        });
      }),
    onStatus: (s) => timeoutStatuses.push(s.state),
    onCandidateInvalid: () => {
      demotedOnTimeout = true;
    },
    createAudioContext: () => fake.ctx
  });
  const sTimeout = await cTimeout.playWindow(entry, 0, 500);
  assert.equal(sTimeout.state, 'unavailable');
  assert.equal(sTimeout.message, 'Audition unavailable');
  assert.equal(cTimeout.getStatus().state, 'unavailable');
  assert.deepEqual(timeoutStatuses, ['loading', 'unavailable']);
  assert.equal(demotedOnTimeout, false, 'transient fetch timeout must not demote valid WAV candidate');
  cTimeout.dispose();
});

test('playWindow and playFull keep sample-0 intact, unity gain, and stop prior playback on shorter/unavailable rows', async () => {
  const longWav = buildCanonicalWav({ channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 48000, fillSample: () => 0.3 });
  const shortWav = buildCanonicalWav({ channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 9600, fillSample: () => 0.3 });

  const eLong = await makeEntryForBytes('long', longWav, { duration_ms: 1000 });
  const eShort = await makeEntryForBytes('short', shortWav, { duration_ms: 200 });
  const ePdf = { id: 'notes', item_id: 'post-1', channel_id: 'ch-1', filename: 'notes.pdf', mime_type: 'application/pdf', size: 12000, sha256: 'a'.repeat(64), duration_ms: null, sort_order: 3, audition_eligible: false };

  const fake = makeFakeAudioContext();
  const controller = createTakeAuditionController({
    fetchBytes: async (entry) => (entry.id === 'short' ? shortWav : longWav),
    createAudioContext: () => fake.ctx
  });

  const s1 = await controller.playWindow(eLong, 150, 500);
  assert.equal(s1.state, 'playing');
  assert.equal(s1.mode, 'window');
  assert.equal(fake.started.length, 1);
  assert.equal(fake.started[0].offset, 0.15);
  assert.ok(Math.abs(fake.started[0].duration - 0.35) < 1e-6);
  assert.equal(fake.started[0].gain, AUDITION_MONITOR_GAIN);

  const s2 = await controller.playWindow(eShort, 400, 800);
  assert.equal(fake.stopped.length, 1);
  assert.equal(s2.state, 'shorter');
  assert.equal(s2.message, 'Shorter than window');

  const s3 = await controller.playFull(eShort);
  assert.equal(s3.state, 'playing');
  assert.equal(s3.mode, 'full');
  assert.equal(fake.started.length, 2);
  assert.equal(fake.started[1].offset, 0);
  assert.equal(fake.started[1].duration, undefined);
  assert.equal(fake.started[1].gain, 1.0);

  const s4 = await controller.playWindow(ePdf, 0, 500);
  assert.equal(fake.stopped.length, 2);
  assert.equal(s4.state, 'unavailable');
  assert.equal(s4.message, 'Audition unavailable');

  controller.dispose();
});

test('#11 hasEligibleWavCompanions trusts server audition_eligible and demotes failed candidates', async () => {
  assert.equal(normalizeAuditionWindow(0, 500)?.endMs, 500);
  assert.equal(normalizeAuditionWindow(500, 500), null);
  assert.equal(normalizeAuditionWindow(600, 500), null);

  // F16: omitted audition_eligible MUST fail closed (never infer from .wav extension alone).
  const omittedEligibilityPosts = [
    {
      item_id: 'p-omitted',
      companions: [
        { id: 'omit-1', filename: 'mystery.wav', mime_type: 'audio/wav', size: 100_000, duration_ms: 1000 },
        { id: 'omit-2', filename: 'pcm.wav', mime_type: 'audio/x-wav', size: 50_000, duration_ms: 500, audition_eligible: undefined }
      ]
    }
  ];
  assert.equal(hasEligibleWavCompanions(omittedEligibilityPosts), false);
  assert.equal(isEligibleWavCandidate(omittedEligibilityPosts[0].companions[0]), false);

  // Two unsupported WAVs (e.g. 32-bit float & 96 kHz) marked audition_eligible: false MUST NOT expose audition controls!
  const unsupportedWavPosts = [
    {
      item_id: 'p1',
      companions: [
        { id: 'f32', filename: 'float32.wav', mime_type: 'audio/wav', size: 100_000, duration_ms: 1000, audition_eligible: false },
        { id: 'sr96', filename: 'pcm96k.wav', mime_type: 'audio/wav', size: 100_000, duration_ms: 1000, audition_eligible: false }
      ]
    }
  ];
  assert.equal(hasEligibleWavCompanions(unsupportedWavPosts), false);

  // Client validation failure demotes candidate via onCandidateInvalid.
  const floatWav = buildCanonicalWav({ audioFormat: 3, frameCount: 16 });
  const badEntry = await makeEntryForBytes('bad-float', floatWav, { audition_eligible: true });
  const demoted = new Set();
  const fake = makeFakeAudioContext();
  const controller = createTakeAuditionController({
    fetchBytes: async () => floatWav,
    createAudioContext: () => fake.ctx,
    onCandidateInvalid: (id) => demoted.add(id)
  });

  const posts = [{ item_id: 'p2', companions: [badEntry] }];
  assert.equal(hasEligibleWavCompanions(posts, demoted), true);
  const st = await controller.playFull(badEntry);
  assert.equal(st.state, 'unavailable');
  assert.equal(demoted.has('bad-float'), true);
  assert.equal(hasEligibleWavCompanions(posts, demoted), false);
  assert.equal(isEligibleWavCandidate(badEntry, demoted), false);
  controller.dispose();
});

test('clearCache stops active playback, evicts all cached WAVs on library switch, and stays reusable', async () => {
  const wav = buildCanonicalWav({ channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 4800 });
  const entry = await makeEntryForBytes('switch-1', wav, { duration_ms: 100 });
  const fake = makeFakeAudioContext();
  let fetchCount = 0;
  const controller = createTakeAuditionController({
    fetchBytes: async () => {
      fetchCount++;
      return wav;
    },
    createAudioContext: () => fake.ctx
  });

  await controller.playFull(entry);
  assert.equal(fetchCount, 1);
  assert.equal(controller.getCacheStats().slotCount, 1);
  assert.equal(controller.getStatus().state, 'playing');

  await controller.playFull(entry);
  assert.equal(fetchCount, 1);

  controller.clearCache();
  assert.equal(controller.getCacheStats().slotCount, 0);
  assert.equal(controller.getCacheStats().totalFloatBytes, 0);
  assert.equal(fake.getLiveFloatBytes(), 0);
  assert.equal(controller.getStatus().state, 'idle');
  assert.equal(fake.isClosed(), false);

  await controller.playFull(entry);
  assert.equal(fetchCount, 2);
  assert.equal(controller.getCacheStats().slotCount, 1);
  assert.equal(controller.getStatus().state, 'playing');

  controller.dispose();
  assert.equal(fake.isClosed(), true);
});

test('F03: audition transport works with strict-receiver native Window.fetch (both default and passed fetchFn)', async () => {
  const wav = buildCanonicalWav({ channels: 1, sampleRate: 48000, bitsPerSample: 16, frameCount: 4800, fillSample: () => 0.25 });
  const entry = await makeEntryForBytes('strict-wav', wav, { duration_ms: 100 });
  const fake = makeFakeAudioContext();
  const prevFetch = globalThis.fetch;

  function strictWindowFetch() {
    if (this !== globalThis) {
      throw new TypeError("Failed to execute 'fetch' on 'Window': Illegal invocation");
    }
    return Promise.resolve(new Response(wav, { status: 200, headers: { 'Content-Length': String(wav.byteLength) } }));
  }

  try {
    globalThis.fetch = strictWindowFetch;
    for (const fetchFn of [undefined, strictWindowFetch]) {
      const controller = createTakeAuditionController({
        ...(fetchFn ? { fetchFn } : {}),
        createAudioContext: () => fake.ctx
      });
      const st = await controller.playFull(entry);
      assert.equal(st.state, 'playing');
      controller.dispose();
    }
  } finally {
    globalThis.fetch = prevFetch;
  }
});
