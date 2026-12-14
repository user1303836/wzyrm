import { buildPyramid, peakBuilder, type RenderedWave } from './waveformData';
import { createWavRenderer, type PcmDepth } from './dsp/renderWav';
import type { SampleSource, SamplerPatch } from './types';

type Command =
  | { type: 'load'; source: SampleSource; analyze: boolean }
  | { type: 'cancel' }
  | { type: 'render'; revision: number; patch: SamplerPatch; bits: PcmDepth };

let source: SampleSource, current: Command;
self.onmessage = async (event: MessageEvent<Command>) => {
  const message = current = event.data;
  try {
    if (message.type === 'load') {
      source = message.source;
      if (message.analyze) {
        const pyramid = buildPyramid(source);
        self.postMessage({ type: 'pyramid', pyramid }, { transfer: pyramid.map(level => level.data.buffer) });
      }
    } else if (message.type === 'render') {
      const { patch, bits, revision } = message;
      const { frames, render } = createWavRenderer(source, patch, bits);
      const peaks = peakBuilder(frames, source.sampleRate);
      const parts: Blob[] = [];
      // Yield between chunks so a new edit can discard an unfinished long bounce.
      const chunk = 524288;
      for (let i = 0; i < frames; i += chunk) {
        if (i) await new Promise(resolve => setTimeout(resolve, 0));
        if (message !== current) return;
        parts.push(new Blob([render(chunk, peaks.write)]));
      }
      const pyramid = peaks.finish();
      const result: RenderedWave = { frames, bits, pyramid, wav: new Blob(parts, { type: 'audio/wav' }) };
      self.postMessage({ type: 'wav', revision, result }, { transfer: pyramid.map(level => level.data.buffer) });
    }
  } catch (e) {
    self.postMessage({ type: 'error', message: e instanceof Error ? e.message : 'Audio processing failed.' });
  }
};
