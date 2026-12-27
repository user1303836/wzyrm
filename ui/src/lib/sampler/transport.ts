import { compilePatch, type SampleSource, type SamplerPatch } from './types';
import { AudioCapabilityError, WEB_AUDIO_UNAVAILABLE_EDITOR } from '../audioPlaybackState';
import { workletSource } from './dsp/workletSource';
import { samplerVoice } from './dsp/voice';

const modules = new WeakMap<AudioContext, Map<string, Promise<void>>>();

async function install(context: AudioContext, id: string) {
  let cache = modules.get(context);
  if (!cache) modules.set(context, cache = new Map());
  if (cache.has(id)) return cache.get(id);
  const blob = new Blob([workletSource(id)], { type: 'text/javascript' });
  const url = URL.createObjectURL(blob);
  try {
    const ready = context.audioWorklet.addModule(url);
    cache.set(id, ready);
    await ready;
  } catch (error) {
    cache.delete(id);
    throw error;
  } finally {
    URL.revokeObjectURL(url);
  }
}

export async function createTransport(context: AudioContext, source: SampleSource, initial: SamplerPatch,
  report: (status: Float64Array) => void, onError: () => void) {
  const settings = (p: SamplerPatch) => compilePatch(p, source.left.length, source.sampleRate, context.sampleRate);
  const id = initial.timestretch.algorithm;
  if (context.audioWorklet && typeof AudioWorkletNode === 'function') {
    await install(context, id);
    const node = new AudioWorkletNode(context, 'wzyrm-' + id, {
      numberOfInputs: 0, numberOfOutputs: 1, outputChannelCount: [2]
    });
    node.onprocessorerror = onError;
    node.port.onmessage = e => report(e.data);
    node.port.postMessage({ type: 'load', source, settings: settings(initial) });
    node.connect(context.destination);
    return {
      mode: 'AudioWorklet',
      configure: (patch: SamplerPatch) => node.port.postMessage({ type: 'configure', settings: settings(patch) }),
      trigger: (hold: boolean, offset: number) => node.port.postMessage({ type: 'trigger', hold, offset }),
      stop: () => node.port.postMessage({ type: 'stop' }),
      release: () => node.port.postMessage({ type: 'release' }),
      measure: () => node.port.postMessage({ type: 'measure' }),
      dispose() {
        node.onprocessorerror = null;
        node.port.postMessage({ type: 'dispose' });
        node.port.onmessage = null;
        node.port.close();
        node.disconnect();
      }
    };
  }

  // AudioWorklet is unavailable on plain HTTP LAN origins.
  if (typeof context.createScriptProcessor !== 'function') {
    throw new AudioCapabilityError(WEB_AUDIO_UNAVAILABLE_EDITOR);
  }
  const node = context.createScriptProcessor(1024, 0, 2);
  const voice = samplerVoice(source, initial, context.sampleRate);
  node.onaudioprocess = ({ outputBuffer }) => {
    voice.renderBlock(outputBuffer.getChannelData(0), outputBuffer.getChannelData(1), outputBuffer.length);
  };
  node.connect(context.destination);
  return {
    mode: 'ScriptProcessor',
    configure: (patch: SamplerPatch) => voice.configure(settings(patch)),
    trigger: voice.trigger, stop: voice.stop, release: voice.release,
    measure: () => report(voice.measure().slice()),
    dispose() {
      node.onaudioprocess = null;
      node.disconnect();
    }
  };
}

export type Transport = Awaited<ReturnType<typeof createTransport>>;
