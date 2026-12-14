import { createEnvelope } from './envelope.ts';
import { getTimeStretchAlgorithm } from './registry.ts';
import { createVoice } from './voice.ts';

// Only self-contained JS factories cross realms. No module URLs, imports, or bundler-specific globals.
export function workletSource(id = 'akai-s950'): string {
  const algorithm = getTimeStretchAlgorithm(id);
  return `
const createKernel = ${algorithm.create.toString()};
const createEnvelope = ${createEnvelope.toString()};
const createVoice = ${createVoice.toString()};
class SamplerProcessor extends AudioWorkletProcessor {
  constructor() {
    super();
    this.alive = true;
    this.voice = null;
    this.port.onmessage = ({ data }) => {
      if (data.type === 'load') {
        const kernel = createKernel(data.source, sampleRate);
        this.voice = createVoice(kernel, createEnvelope(), data.source.sampleRate, sampleRate, data.settings);
      } else if (data.type === 'dispose') {
        this.alive = false;
        this.voice = null;
        this.port.close();
      } else if (this.voice) {
        switch (data.type) {
          case 'configure': this.voice.configure(data.settings); break;
          case 'trigger': this.voice.trigger(data.hold, data.offset); break;
          case 'release': this.voice.release(); break;
          case 'stop': this.voice.stop(); break;
          case 'measure': this.port.postMessage(this.voice.measure()); break;
        }
      }
    };
  }
  process(inputs, outputs) {
    const out = outputs[0];
    if (this.voice && out.length === 2) this.voice.renderBlock(out[0], out[1], out[0].length);
    return this.alive;
  }
}
registerProcessor('wzyrm-${algorithm.id}', SamplerProcessor);`;
}
