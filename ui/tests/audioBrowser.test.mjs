import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  audioEstimates, audioRows, filenameMusic, loudnessGain, measureLevels, musicalKey,
  musicInfo, namedRegions, regionFile, regionPatch
} from '../src/lib/audioMetadata.ts';
import { analyzeAudio } from '../src/lib/audioAnalysis.ts';
import { libraryParams } from '../src/lib/library.ts';

const acid = { id: 'a', item_id: 'one', filename: 'acid_loop_128_Am.wav', kind: 'audio', duration_ms: 4000 };
const snare = { ...acid, id: 'b', filename: 'snare_room.wav' };
const bass = { ...acid, item_id: 'two', id: 'c', filename: 'bass_v4_120_Fm.wav' };
const one = { id: 'one', channel_slug: 'audio', attachments: [acid, { kind: 'image' }, snare] };
const two = { id: 'two', channel_slug: 'bass', attachments: [bass] };

test('tempo and key tokens are conservative and tags take precedence over filenames and estimates', () => {
  for (const [filename, bpm, key] of [
    [acid.filename, 128, 'Am'], [bass.filename, 120, 'Fm'], ['pad_128bpm_F#m.flac', 128, 'F#m'],
    ['Dmaj - 140 BPM.webm', 140, 'D'], ['piano (Cmin) 97.5BPM.m4a', 97.5, 'Cm'],
    ['Drum_BPM-85.ogg', 85], ['loop_128.wav', 128], ['snare_120.wav'], ['track_A_v4.wav'],
    ['sounds_am_lovely.mp3'], ['2024-02-01.wav'], ['Guitar Jam 03.wav'], ['12345bpm.wav'], ['take-24bit.wav']
  ]) assert.deepEqual(filenameMusic(filename), { bpm, key }, filename);
  assert.deepEqual(musicInfo({ ...acid, metadata: { bpm: 92, key: 'Bb minor' } }, { bpm: 140, key: 'G' }), { bpm: 92, key: 'Bbm' });
  assert.deepEqual(musicInfo(snare, { bpm: 100, key: 'G' }), { bpm: 100, key: 'G' });
  assert.equal(musicalKey('Db major'), 'Db');
  assert.equal(musicalKey('AM'), 'A');
  assert.equal(musicalKey('bad'), undefined);
});

test('one selectable row per matching audio file in library order, using the server’s resolved tempo and key', () => {
  const rows = audioRows({ items: [one, two], rows: [
    { attachment_id: 'c', bpm: 130, key: 'F#m' }, { attachment_id: 'b' }
  ] });
  assert.deepEqual(rows.map(r => r.file), [bass, snare]);
  assert.equal(rows[0].item, two);
  assert.equal(rows[0].bpm, 130);
  assert.equal(rows[0].key, 'F#m');
  assert.equal(rows[1].bpm, undefined);
  assert.deepEqual(audioRows(null), []);
});

test('paging sends all audio filters together, preserving sharps and omitting local loudness data', () => {
  const query = { lens: 'audio', sort: 'date_desc', scope: { kind: 'all' }, channel: 'studio',
    text: '  marimba #studio ', minimum: 125, maximum: 130, key: 'F#m' };
  assert.deepEqual(Object.fromEntries(libraryParams(query, 100, 100)), {
    sort: 'date_desc', limit: '100', offset: '100', channel: 'studio', q: 'marimba #studio',
    bpm_min: '125', bpm_max: '130', key: 'F#m'
  });
  const levels = { rms: 0.2, peak: 0.85 };
  assert.deepEqual(audioEstimates({ a: { ...levels, bpm: 120, key: 'D' }, b: levels }), { a: { bpm: 120, key: 'D' } });
});

test('RMS compensation uses both channels, a peak ceiling and finite silence', () => {
  const quiet = measureLevels(new Float32Array([0.01, -0.01]), new Float32Array([-0.02, 0.02]));
  assert.ok(Math.abs(quiet.rms - Math.sqrt(0.00025)) < 1e-7);
  assert.ok(Math.abs(20 * Math.log10(quiet.rms * loudnessGain(quiet)) + 14) < 1e-5);
  assert.equal(loudnessGain({ rms: 0.001, peak: 0.5 }), 1.96);
  assert.equal(loudnessGain(measureLevels(new Float32Array(500))), 1);
});

test('named regions are scoped by file, filtered, ordered and safe to drag', () => {
  const kick = { name: 'Kick 1', start_ms: 0, end_ms: 140 };
  const fill = { name: 'Intro / Fill', start_ms: 1000, end_ms: 2200 };
  const item = { ...one, metadata: { audio_regions: { a: { z: fill, x: kick,
    bad: { ...kick, start_ms: -1 }, later: { ...kick, start_ms: 5000, end_ms: 8000 } } } } };
  const regions = namedRegions(item, acid);
  assert.deepEqual(regions.map(r => r.id), ['x', 'z']);
  assert.deepEqual(namedRegions(item, snare), []);
  assert.deepEqual(regionPatch(acid, 'z', null), { audio_regions: { a: { z: null } } });
  const file = regionFile({ ...acid, preview_url: '/full-track' }, regions[1]);
  assert.equal(file.preview_url, undefined);
  assert.equal(file.filename, 'acid_loop_128_Am - Intro _ Fill.wav');
  const take = regionFile({ ...acid, filename: 'take.AIF', mime_type: 'audio/x-aiff' }, regions[0]);
  assert.equal(take.filename, 'take - Kick 1.aiff');
  assert.equal(take.mime_type, 'audio/aiff');
  assert.equal(file.content_url, '/api/v1/attachments/a/slice?start_ms=1000&end_ms=2200');
  assert.deepEqual(audioRows({ items: [item], rows: [{ attachment_id: 'a' }] })[0].regions, regions);
});

test('local onset and tonal analysis estimates an A minor chord at 120 BPM and rejects silence', () => {
  const sampleRate = 24000, left = new Float32Array(8 * sampleRate);
  assert.deepEqual(analyzeAudio({ left, sampleRate }), { rms: 0, peak: 0, bpm: undefined, key: undefined });
  for (let i = 0; i < left.length; ++i) {
    const t = i / sampleRate;
    for (const hz of [220, 261.6256, 329.6276]) left[i] += 0.2 * Math.sin(2 * Math.PI * hz * t) * Math.exp(-9 * (t % 0.5));
  }
  const result = analyzeAudio({ left, sampleRate });
  assert.equal(result.bpm, 120);
  assert.equal(result.key, 'Am');
  assert.ok(result.rms > 0);
});
