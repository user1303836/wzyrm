import { analyzeAudio } from './audioAnalysis';
import type { SampleSource } from './sampler/types';

self.onmessage = (event: MessageEvent<SampleSource>) => {
  self.postMessage(analyzeAudio(event.data));
};
