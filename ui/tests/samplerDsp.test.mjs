import assert from 'node:assert/strict';
import { test } from 'node:test';
import { runInNewContext } from 'node:vm';
import { compilePatch, defaultPatch, normalizePatch } from '../src/lib/sampler/types.ts';
import { envelope } from '../src/lib/sampler/dsp/envelope.ts';
import { getTimeStretchAlgorithm, registerTimeStretchAlgorithm, timeStretchAlgorithms } from '../src/lib/sampler/dsp/registry.ts';
import { buildPyramid, peakBuilder, readWindow } from '../src/lib/sampler/waveformData.ts';
import { createWavRenderer, renderWav, renderedFrames } from '../src/lib/sampler/dsp/renderWav.ts';
import { samplerVoice } from '../src/lib/sampler/dsp/voice.ts';
import { workletSource } from '../src/lib/sampler/dsp/workletSource.ts';

const rate = 48000, tau = Math.PI * 2;
const sine = (frames = rate, sampleRate = rate, freq = 440) => {
  const left = Float32Array.from({ length: frames }, (_, i) => 0.8 * Math.sin(tau * i * freq / sampleRate));
  return { left, right: left.map(v => v * 0.5), sampleRate };
};
const original = sine();
const flat = defaultPatch(1);
function stretch(pitch, stretchRatio, cycleMs = 35) {
  return { ...flat, transposeSemitones: 12 * Math.log2(pitch),
    timestretch: { ...flat.timestretch, enabled: true, stretchRatio, cycleMs } };
}

function grain(pitch = 1, ratio = 1, flux = 0.25, grainSizeMs = 65) {
  const patch = stretch(pitch, ratio);
  return { ...patch, timestretch: { ...patch.timestretch, algorithm: 'grain-texture', grainSizeMs, flux } };
}

function render(p, src = original, outputRate = rate) {
  const voice = samplerVoice(src, p, outputRate);
  const left = new Float32Array(128), right = new Float32Array(128);
  const result = new Float32Array(renderedFrames(src, p, outputRate) + 128);
  const other = new Float32Array(result.length);
  let count = 0, peak = 0, delta = 0, drift = 0;
  voice.trigger(false);
  while (voice.playing) {
    const n = voice.renderBlock(left, right, 128);
    assert.ok(n > 0 && n <= 128);
    for (let i = 0; i < n; ++i) {
      peak = Math.max(peak, Math.abs(left[i]));
      if (count) delta = Math.max(delta, Math.abs(left[i] - result[count - 1]));
      drift = Math.max(drift, Math.abs(left[i] - 2 * right[i]));
      other[count] = right[i];
      result[count++] = left[i];
    }
    assert.ok(count < result.length);
  }
  return { samples: result.subarray(0, count), right: other.subarray(0, count), peak, delta, drift };
}

function frequency(samples, sampleRate = rate) {
  let first = -1, last = 0, n = 0;
  for (let i = 1; i < samples.length; i++) {
    if (samples[i - 1] <= 0 && samples[i] > 0) {
      last = i - samples[i] / (samples[i] - samples[i - 1]);
      if (first < 0) first = last;
      n++;
    }
  }
  return sampleRate * (n - 1) / (last - first);
}

function dft(samples, hz) {
  let re = 0, im = 0;
  for (let i = 0; i < samples.length; ++i) {
    re += samples[i] * Math.cos(tau * i * hz / rate);
    im += samples[i] * Math.sin(tau * i * hz / rate);
  }
  return 2 * Math.hypot(re, im) / samples.length;
}

function rms(samples, reference) {
  return Math.sqrt(samples.reduce((sum, v, i) => sum + (v - (reference?.[i] ?? 0)) ** 2, 0) / samples.length);
}

test('the Sample Editor offers both stretch processors with Akai first', () => {
  assert.deepEqual(timeStretchAlgorithms().map(a => [a.id, a.name]), [
    ['akai-s950', 'Akai S950 / S1000'], ['grain-texture', 'Grain (Texture)']
  ]);
});

test('identity is bit transparent with stretch off and at unity, including the last frame', t => {
  const off = grain();
  off.timestretch.enabled = false;
  for (const p of [flat, stretch(1, 1), off, grain(1, 1, 0)]) {
    const { samples } = render(p);
    const error = rms(samples, original.left);
    t.diagnostic('Identity RMS error ' + error);
    assert.equal(error, 0);
    assert.deepEqual(samples, original.left);
  }
});

for (const [pitch, scale] of [[1, 2], [2, 1], [1.25, 1.5], [0.5, 0.75], [1.13, 2.37], [4, 4], [0.25, 0.25]]) {
  test('phase-locked cyclic pitch ' + pitch + ', duration ' + scale, t => {
    const { samples, peak, delta, drift } = render(stretch(pitch, scale));
    const hz = frequency(samples);
    t.diagnostic(JSON.stringify({ frames: samples.length, hz, peak, delta, drift }));
    assert.equal(samples.length, Math.round(rate * scale));
    assert.ok(peak <= 0.801 && peak > 0.79);
    assert.ok(drift < 1e-5);
    assert.ok(delta < 0.05 * pitch + 0.001);
    assert.ok(Math.abs(hz - 440 * pitch) < 0.15);
    assert.ok(dft(samples, 440 * pitch) > 0.78);
  });
}

test('Grain stretches time and transposes independently without moving the fundamental off pitch', t => {
  for (const [pitch, ratio, flux] of [[1, 2, 0], [2, 1, 0], [1, 2, 0.25], [2, 1, 0.25], [0.5, 0.75, 0], [1.25, 1.5, 0]]) {
    const { samples, drift, delta } = render(grain(pitch, ratio, flux));
    const hz = frequency(samples), amplitude = dft(samples, 440 * pitch);
    t.diagnostic(JSON.stringify({ pitch, ratio, flux, hz, amplitude, delta }));
    assert.equal(samples.length, Math.round(rate * ratio));
    assert.equal(drift, 0);
    assert.ok(Math.abs(hz - 440 * pitch) < 0.2);
    assert.ok(amplitude > 0.72);
    assert.ok(delta < 0.05 * pitch + 0.002);
  }
});

test('Flux is repeatable, audibly different and level across tones and broadband material', t => {
  let seed = 1;
  const noise = original.left.map(() => ((seed = Math.imul(seed, 1664525) + 1013904223 >>> 0) / 2 ** 32 - 0.5));
  for (const src of [original, sine(rate, rate, 1200), { left: noise, sampleRate: rate }]) {
    for (const flux of [0, 0.25, 0.6, 1]) {
      const patch = grain(1, 1, flux);
      const { samples, peak } = render(patch, src);
      const level = rms(samples) / rms(src.left), difference = rms(samples, src.left);
      t.diagnostic(JSON.stringify({ source: src === original ? '440 Hz' : src.right ? '1200 Hz' : 'noise', flux, peak, level, difference }));
      assert.deepEqual(samples, render(patch, src).samples);
      assert.ok(peak < 1 && level > 0.95 && level < 1.05);
      for (let i = 0; i + 2048 <= rate; i += 512) {
        const local = rms(samples.subarray(i, i + 2048)) / rms(src.left.subarray(i, i + 2048));
        assert.ok(local > 0.85 && local < 1.15, 'local RMS ratio ' + local);
      }
      if (flux) assert.ok(difference > 0.01);
    }
  }
});

test('Grain avoids cancellation on low bass and tones aligned with the analysis stride', () => {
  for (const hz of [32.7, 4000, 8000, 12000]) {
    const src = sine(rate, rate, hz);
    for (const flux of [0, 1]) {
      const { samples, peak } = render(grain(1, 2, flux), src);
      assert.ok(peak < 1 && dft(samples, hz) > 0.7, hz + ' Hz at Flux ' + flux);
      for (let i = 0; i + 2048 <= samples.length; i += 512) {
        const level = rms(samples.subarray(i, i + 2048)) / rms(src.left);
        assert.ok(level > 0.85 && level < 1.15, hz + ' Hz local RMS ratio ' + level);
      }
    }
  }
});

test('Grain keeps full-scale unity transparent and coherent overlap steady', () => {
  const src = { left: new Float32Array(5003).fill(1), sampleRate: rate };
  src.left[1] = -1;
  src.left[1783] = -0.91;
  for (const ms of [5, 65, 260]) {
    const { samples } = render(grain(1, 1, 0, ms), src);
    assert.ok(samples.every((v, i) => v === src.left[i]));
  }
  src.left.fill(0.98);
  for (const flux of [0, 0.25, 0.6, 1]) {
    assert.ok(render(grain(1.1, 1.5, flux), src).samples.every(v => v === src.left[0]));
  }
});

test('Grain shares grain timing across stereo, including anti-phase and hard-panned sources', () => {
  const left = original.left;
  const patch = grain(1.27, 1.83, 1, 36.7);
  for (const scale of [1, -1, 0, 0.5]) {
    const rendered = render(patch, { ...original, right: left.map(x => x * scale) }, 44100);
    assert.ok(rendered.peak > 0.7);
    assert.ok(rendered.right.every((x, i) => x === rendered.samples[i] * scale));
  }
  const rightOnly = render(patch, { ...original, left: new Float32Array(rate) });
  assert.equal(rightOnly.peak, 0);
  assert.ok(rms(rightOnly.right) > 0.25);
});

test('Grain never reads beyond the trim, even for one frame, high pitch and resampling', () => {
  const start = 327;
  for (const n of [1, 2, 7, 36, 123, 773, 2417]) {
    const src = sine(3600);
    for (const channel of [src.left, src.right]) {
      channel.fill(NaN, 0, start);
      channel.fill(NaN, start + n);
    }
    for (const [pitch, scale, flux] of [[4, 4, 1], [1, 2, 0], [0.25, 0.25, 0.6]]) {
      const p = { ...grain(pitch, scale, flux, 260), startSec: start / rate, endSec: (start + n) / rate };
      const { samples, peak, drift } = render(p, src, 44100);
      assert.equal(samples.length, Math.max(1, Math.round(n * scale * 44100 / rate)));
      assert.ok(peak > 0 && peak <= 1);
      assert.equal(drift, 0);
    }
  }
});

test('live pitch and grain size changes keep overlapping windows active across loop boundaries', () => {
  const src = { sampleRate: rate, left: new Float32Array(2039).fill(0.75) };
  const voice = samplerVoice(src, grain(), 44100);
  const left = new Float32Array(128), right = new Float32Array(128);
  voice.trigger(true);
  for (let i = 0; i < 128; i++) {
    const patch = grain(i % 2 ? 4 : 0.25, i % 3 ? 1.33 : 0.25, 1, i % 4 ? 260 : 5);
    voice.configure(compilePatch(patch, src.left.length, rate, 44100));
    assert.equal(voice.renderBlock(left, right, 128), 128);
    assert.ok(left.every(x => x === 0.75));
    assert.deepEqual(left, right);
  }
});

test('varispeed, rate conversion and trim stay in source frame coordinates', () => {
  const src = sine(96000, 96000);
  const p = { ...flat, startSec: 0.125, endSec: 0.875, transposeSemitones: 12 };
  const { samples } = render(p, src, 44100);
  assert.equal(samples.length, Math.round(44100 * 0.375));
  assert.ok(Math.abs(frequency(samples, 44100) - 880) < 0.01);
  const cut = stretch(1.5, 1.7);
  src.left.fill(NaN, 0, 12000);
  src.left.fill(NaN, 84000);
  const inside = render({ ...cut, startSec: 0.125, endSec: 0.875 }, src, 44100);
  assert.equal(inside.samples.length, Math.round(75 * 17 * 44100 / 1000));
  assert.ok(Number.isFinite(inside.peak));
  assert.ok(Math.abs(frequency(inside.samples, 44100) - 660) < 0.1);
});

test('tiny, silent, anti-phase and mono samples are finite at extreme ratios', () => {
  for (const n of [1, 2, 3, 13, 273, 48000]) {
    const src = sine(n);
    src.right = src.left.map(v => -v);
    for (const right of [undefined, src.right, new Float32Array(n)]) {
      const { samples, peak } = render(stretch(3.72, 3.98), { ...src, right });
      assert.equal(samples.length, Math.round(n * 3.98));
      assert.ok(peak < 0.81);
    }
  }
});

test('a bad floating-point sample cannot mute the rest of a bounce or poison waveform levels', () => {
  const src = sine(4800);
  src.left[0] = NaN;
  src.left[7] = Infinity;
  src.right[23] = -Infinity;
  for (const patch of [grain(1.1, 1.5), stretch(0.9, 2), flat]) {
    const { samples, right } = render(patch, src);
    assert.ok(samples.every(Number.isFinite) && right.every(Number.isFinite), patch.timestretch.algorithm);
    assert.ok(samples.slice(-512).some(v => Math.abs(v) > 0.1));
    const wav = Buffer.from(renderWav(src, patch, 16));
    assert.ok(wav.subarray(-512).some(b => b !== 0));
  }
  assert.ok(buildPyramid(src).every(level => level.data.every(Number.isFinite)));
});

test('empty clips and invalid rates fail before emitting a fabricated WAV frame', () => {
  assert.throws(() => renderWav(sine(0), flat), /empty/i);
  for (const invalid of [0, -1, Infinity, NaN]) {
    assert.throws(() => renderWav(original, flat, 16, invalid), /sample rate/i);
    assert.throws(() => samplerVoice({ ...original, sampleRate: invalid }, flat), /sample rate/i);
  }
});

test('an invalid start offset cannot leave a one-shot voice running forever', () => {
  const voice = samplerVoice(sine(8), flat);
  voice.trigger(false, NaN);
  assert.equal(voice.renderBlock(new Float32Array(16), new Float32Array(16), 16), 8);
  assert.equal(voice.playing, false);
  assert.ok(voice.measure().every(Number.isFinite));
});

test('volume and pitch updates slew, with no jumps or retained tail in the output block', () => {
  const voice = samplerVoice({ left: new Float32Array(rate).fill(1), sampleRate: rate }, flat);
  const left = new Float32Array(128), right = new Float32Array(128);
  voice.trigger(false);
  voice.renderBlock(left, right, 128);
  voice.configure(compilePatch({ ...flat, volumeDb: -48, transposeSemitones: 12 }, rate, rate));
  voice.renderBlock(left, right, 128);
  assert.ok(left[0] > 0.99 && left[127] < 0.6);
  const elapsed = voice.measure()[1] * rate;
  assert.ok(elapsed > 256 && elapsed < 384);
  voice.stop();
  assert.equal(voice.renderBlock(left, right, 128), 0);
  assert.ok(left.every(v => !v) && right.every(v => !v));
});

test('ADSR curves, hold, early gate-off, fades and visual evaluator match every rendered frame', () => {
  for (const tension of [-1, 0, 1]) {
    const p = { ...flat, volumeDb: -6, fadeInSec: 0.22, fadeOutSec: 0.31, adsr: {
      attackSec: 0.1, decaySec: 0.2, sustain: 0.65, releaseSec: 0.25,
      attackCurve: tension, decayCurve: tension, releaseCurve: tension } };
    const v = compilePatch(p, rate, rate);
    assert.equal(envelope.curve(0.5, tension), 1 / (1 + 2 ** (-4 * tension)));
    assert.equal(envelope.adsr(v, 0.1, Infinity), 1);
    assert.equal(envelope.adsr(v, 5, Infinity), 0.65);
    assert.equal(envelope.adsr(v, 0.5, 0.25), 0);
    assert.equal(envelope.adsr(v, 0.05, 0.05), envelope.adsr(v, 0.05, Infinity));
    assert.equal(envelope.fade(v, 0.11), 0.5);
    const src = { left: new Float32Array(rate).fill(1), sampleRate: rate };
    const { samples } = render(p, src);
    for (let i = 0; i < rate; ++i) assert.equal(samples[i], Math.fround(envelope.gainAt(v, i / rate)));
    const voice = samplerVoice(src, p);
    const l = new Float32Array(rate), r = new Float32Array(rate);
    voice.trigger(true);
    voice.renderBlock(l, r, rate);
    voice.renderBlock(l, r, rate / 2);
    assert.equal(l[rate / 3], Math.fround(0.65 * v.gain));
    voice.release();
    assert.equal(voice.renderBlock(l, r, rate), rate / 4);
    assert.ok(!voice.playing);
    assert.equal(l[rate / 8], Math.fround(envelope.gainAt(v, 0.625, 1.625, 1.5)));
  }
});

test('16 and 24-bit stereo RIFF stores the exact one-shot DSP result, including signed clipping', () => {
  const p = { ...stretch(1.25, 1.5), volumeDb: 6 };
  const { samples } = render(p);
  for (const depth of [16, 24]) {
    const bytes = Buffer.from(renderWav(original, { ...p, loop: true }, depth));
    assert.equal(bytes.toString('ascii', 0, 4), 'RIFF');
    assert.equal(bytes.toString('ascii', 8, 16), 'WAVEfmt ');
    assert.equal(bytes.readUInt32LE(4), bytes.length - 8);
    assert.equal(bytes.readUInt16LE(20), 1);
    assert.equal(bytes.readUInt16LE(22), 2);
    assert.equal(bytes.readUInt32LE(24), rate);
    assert.equal(bytes.readUInt16LE(34), depth);
    assert.equal(bytes.toString('ascii', 36, 40), 'data');
    assert.equal(bytes.readUInt32LE(40), samples.length * depth / 4);
    const scale = 2 ** (depth - 1);
    for (let i = 0; i < samples.length * 2; ++i) {
      const x = samples[i >> 1] * scale / (i % 2 ? 2 : 1);
      const expected = Math.max(-scale, Math.min(scale - 1, Math.round(x)));
      assert.equal(bytes.readIntLE(44 + i * depth / 8, depth / 8), expected || 0);
    }
  }
});

for (const patch of [stretch(1.25, 1.5, 29), { ...grain(0.75, 1.73, 0.86, 71), startSec: 0.061 }]) {
  const id = patch.timestretch.algorithm;
  test(id + ' isolated worklet matches offline audio on every trigger and uses preallocated hot paths', () => {
    let Processor;
    runInNewContext(workletSource(id), {
      sampleRate: rate, AudioWorkletProcessor: class { port = { close() {} }; },
      registerProcessor: (name, type) => { assert.equal(name, 'wzyrm-' + id); Processor = type; }
    });
    const proc = new Processor();
    const message = data => proc.port.onmessage({ data });
    message({ type: 'load', source: original, settings: compilePatch(patch, rate, rate) });
    const kernel = getTimeStretchAlgorithm(id).create(original, rate);
    for (const fn of [proc.process, proc.voice.renderBlock, kernel.read]) {
      assert.doesNotMatch(fn.toString(), /\bnew\b|=>|\.slice\(|\.map\(|\[\]|\.postMessage\(|=\s*\{/);
    }
    const { samples, right } = render(patch);
    const wav = Buffer.from(renderWav(original, patch, 24));
    for (const size of [128, 257]) {
      message({ type: 'trigger', hold: false });
      const out = [[new Float32Array(size), new Float32Array(size)]];
      for (let i = 0; i < samples.length; i += size) {
        assert.equal(proc.process(null, out), true);
        const n = Math.min(size, samples.length - i);
        assert.deepEqual(out[0][0].subarray(0, n), samples.subarray(i, i + size));
        assert.deepEqual(out[0][1].subarray(0, n), right.subarray(i, i + size));
        for (let j = 0; j < n; j++) {
          assert.equal(wav.readIntLE(44 + (i + j) * 6, 3), Math.round(out[0][0][j] * 8388608) || 0);
        }
      }
    }
    message({ type: 'dispose' });
    assert.equal(proc.process(null, [[]]), false);
  });
}

test('patch validation and registry guard invalid data', () => {
  const p = normalizePatch({ ...flat, endSec: -1, startSec: Infinity, adsr: {}, timestretch: {} }, rate, rate);
  assert.equal(p.endSec, 1 / rate);
  assert.equal(p.adsr.sustain, 1);
  assert.throws(() => registerTimeStretchAlgorithm(getTimeStretchAlgorithm('akai-s950')));
  assert.throws(() => getTimeStretchAlgorithm('missing'));
});

test('old edits keep their cyclic settings and get safe Grain defaults', () => {
  const unversioned = { ...flat, timestretch: undefined };
  assert.deepEqual(renderWav(sine(8), unversioned), renderWav(sine(8), flat));
  const legacy = { ...flat, timestretch: {
    enabled: true, algorithm: 'akai-s950', stretchRatio: 1.25, cycleMs: 41, crossfadeRatio: 0.15
  } };
  const defaults = { grainSizeMs: 65, flux: 0.25 };
  assert.deepEqual(normalizePatch(legacy, rate, rate).timestretch, { ...legacy.timestretch, ...defaults });
  for (const [size, flux, expectedSize, expectedFlux] of [
    [undefined, undefined, 65, 0.25], [NaN, Infinity, 65, 0.25], [0, -1, 5, 0], [300, 2, 260, 1], [93.5, 0, 93.5, 0]
  ]) {
    const settings = compilePatch({ ...legacy, timestretch: { ...legacy.timestretch, grainSizeMs: size, flux } }, rate, rate);
    assert.equal(settings.grainSizeMs, expectedSize);
    assert.equal(settings.flux, expectedFlux);
  }
});

test('chunked bounces preserve byte boundaries, rendered peaks, RMS and microscopic PCM windows', async () => {
  const patch = { ...stretch(1.25, 1.51), startSec: 0.006, fadeOutSec: 0.24 };
  const { samples } = render(patch);
  const expected = buildPyramid({ left: samples, right: samples.map(v => v / 2), sampleRate: rate });
  for (const bits of [16, 24]) {
    const { render: next, frames } = createWavRenderer(original, patch, bits);
    const builder = peakBuilder(frames, rate);
    const parts = [];
    for (let i = 0; i < frames; i += 1337) parts.push(new Blob([next(1337, builder.write)]));
    const wav = new Blob(parts);
    assert.deepEqual(await wav.arrayBuffer(), renderWav(original, patch, bits));
    const pyramid = builder.finish();
    assert.deepEqual(pyramid, expected);
    const window = await readWindow({ wav, bits, pyramid, frames }, frames - 1440, frames + 10);
    assert.equal(window.left.length, 1442);
    for (let i = 0; i < window.left.length; ++i) {
      const sample = samples[window.offset + i];
      assert.ok(Math.abs(sample - window.left[i]) <= 2 ** -bits);
      assert.ok(Math.abs(sample / 2 - window.right[i]) <= 2 ** -bits);
    }
  }
});

test('fractional stretches round a half frame once, even with a nonzero trim or different device rate', () => {
  const start = 331;
  for (const frames of [2, 121, 335, 1025, 1310, 3999]) {
    for (const ratio of [0.25, 1.05, 1.1, 1.25, 1.5, 1.75]) {
      const p = { ...stretch(1, ratio), startSec: start / rate, endSec: (start + frames) / rate };
      for (const deviceRate of [rate, 44100, 96000]) {
        const count = Math.max(1, Math.round(frames * ratio * (deviceRate / rate)));
        assert.equal(renderedFrames(original, p, deviceRate), count);
        assert.equal(render(p, original, deviceRate).samples.length, count);
      }
    }
  }
});
