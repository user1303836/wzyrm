import { audioContext, sampleSource } from '../audioEngine';
import { createTransport, type Transport } from './transport';
import type { PcmDepth } from './dsp/renderWav';
import type { SamplerPatch } from './types';
import type { Pyramid, RenderedWave } from './waveformData';
import OfflineWorker from './offline.worker?worker&inline';

const analyzed = new WeakMap<AudioBuffer, Pyramid>();

export function editorSession(buffer: AudioBuffer, events: {
  waveform: (data: Pyramid) => void;
  bounce: (result?: RenderedWave) => void;
  ready: (mode: string) => void;
  status: (meter: Float64Array) => void;
  error: (message: string) => void;
}) {
  const source = sampleSource(buffer);
  const worker = new OfflineWorker();
  let disposed = false, revision = 0, connection = 0, busy = false;
  let patch: SamplerPatch, bits: PcmDepth, algorithm = '';
  let transport: Transport | undefined;
  let timer: ReturnType<typeof setTimeout>;
  let animation = 0;

  function render() {
    busy = true;
    worker.postMessage({ type: 'render', revision, patch, bits });
  }

  worker.onmessage = ({ data }) => {
    if (disposed) return;
    if (data.type === 'pyramid') {
      analyzed.set(buffer, data.pyramid);
      events.waveform(data.pyramid);
      return;
    }
    busy = false;
    if (data.type === 'error') events.error(data.message);
    else if (data.revision === revision) events.bounce(data.result);
  };
  worker.onerror = () => events.error('Could not prepare the waveform or WAV.');
  const cached = analyzed.get(buffer);
  if (cached) events.waveform(cached);
  worker.postMessage({ type: 'load', source, analyze: !cached });

  function requestMeter() {
    animation = requestAnimationFrame(requestMeter);
    transport?.measure();
  }

  function stop() {
    cancelAnimationFrame(animation);
    animation = 0;
    transport?.stop();
    events.status(new Float64Array(6));
  }

  function report(meter: Float64Array) {
    if (disposed || !animation) return;
    if (!meter[0]) {
      cancelAnimationFrame(animation);
      animation = 0;
      meter.fill(0);
    }
    events.status(meter);
  }

  async function connect(id: string) {
    // Switching A → B → A can finish the first A after the second one.
    const request = ++connection;
    stop();
    transport?.dispose();
    transport = undefined;
    algorithm = id;
    events.ready('');
    try {
      const output = await createTransport(audioContext(), source, patch, report, () => {
        stop();
        events.error('The audio processor stopped unexpectedly.');
      });
      if (disposed || request !== connection) return output.dispose();
      transport = output;
      output.configure(patch);
      events.ready(output.mode);
    } catch (e) {
      if (!disposed && request === connection) events.error(e instanceof Error ? e.message : 'Could not start audio playback.');
    }
  }

  return {
    source,
    update(next: SamplerPatch, depth: PcmDepth) {
      patch = next;
      bits = depth;
      revision++;
      if (patch.timestretch.algorithm !== algorithm) void connect(patch.timestretch.algorithm);
      else transport?.configure(patch);
      events.bounce();
      clearTimeout(timer);
      if (busy) {
        worker.postMessage({ type: 'cancel' });
        busy = false;
      }
      timer = setTimeout(render, 180);
    },
    trigger(hold: boolean, offset = 0) {
      if (!transport || disposed) return;
      window.dispatchEvent(new CustomEvent('wzyrm-audio-play'));
      void audioContext().resume().catch(() => events.error('Could not resume audio.'));
      transport.trigger(hold, offset);
      if (!animation) animation = requestAnimationFrame(requestMeter);
    },
    release: () => transport?.release(),
    stop,
    dispose() {
      disposed = true;
      clearTimeout(timer);
      cancelAnimationFrame(animation);
      transport?.dispose();
      worker.terminate();
    }
  };
}
