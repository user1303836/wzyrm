import type { SampleSource, VoiceSettings } from '../types.ts';
import { createAkaiCyclicStretch } from './akaiCyclicStretch.ts';
import { createGrainTextureStretch } from './grainTextureStretch.ts';

export interface StretchProcessor {
  left: number;
  right: number;
  configure(settings: VoiceSettings): void;
  reset(position: number): void;
  read(timeline: number, readStep: number, timelineStep: number): void;
}

export interface TimeStretchAlgorithm {
  id: string;
  name: string;
  // A self-contained factory, also embedded in the AudioWorklet module.
  create(source: SampleSource, outputRate: number): StretchProcessor;
}

const algorithms = new Map<string, TimeStretchAlgorithm>();

export function registerTimeStretchAlgorithm(algorithm: TimeStretchAlgorithm) {
  if (!/^[a-z][a-z0-9-]*$/.test(algorithm.id) || algorithms.has(algorithm.id)) {
    throw new Error('Invalid or duplicate stretch algorithm');
  }
  algorithms.set(algorithm.id, algorithm);
}

registerTimeStretchAlgorithm({ id: 'akai-s950', name: 'Akai S950 / S1000', create: createAkaiCyclicStretch });
registerTimeStretchAlgorithm({ id: 'grain-texture', name: 'Grain (Texture)', create: createGrainTextureStretch });

export function getTimeStretchAlgorithm(id: string): TimeStretchAlgorithm {
  const algorithm = algorithms.get(id);
  if (!algorithm) throw new Error('This stretch algorithm is unavailable.');
  return algorithm;
}

export function timeStretchAlgorithms() {
  return Array.from(algorithms.values());
}
