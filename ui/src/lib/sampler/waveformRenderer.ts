import { envelope } from './dsp/envelope.ts';
import { limit, type SampleSource, type VoiceSettings } from './types.ts';
import { readWindow, type PeakLevel, type Pyramid, type RenderedWave } from './waveformData.ts';

export type WaveView = { from: number; span: number };
export type Handle = 'start' | 'end' | 'fadeIn' | 'fadeOut' | 'attack' | 'decay' | 'sustain' | 'release'
  | 'attackCurve' | 'decayCurve' | 'releaseCurve';
export type WaveNode = { id: Handle; x: number; y: number; label: string };

export function zoomView(view: WaveView, frames: number, factor: number, anchor: number, pan = 0): WaveView {
  const span = limit(view.span * factor, Math.min(12, frames), frames);
  return { from: limit(view.from + (view.span - span) * anchor + pan, 0, frames - span), span };
}

export function waveLayout(width: number, height: number, view: WaveView, p: VoiceSettings) {
  const left = 34, right = width - 14, top = 56, bottom = height - 17;
  const center = (top + bottom) / 2, amplitude = (bottom - top) / 2;
  const pixels = Math.max(1, right - left) / view.span;
  const x = (frame: number) => left + (frame - view.from) * pixels;
  const at = (seconds: number) => x(p.start + (p.end - p.start) * seconds / p.duration);
  const y = (level: number) => bottom - level * (bottom - top);
  const time = (px: number) => (px - x(p.start)) / (x(p.end) - x(p.start)) * p.duration;
  const start = x(p.start), end = x(p.end);
  return { width, height, left, right, top, bottom, center, amplitude, pixels, x, at, y, time, start, end, view };
}
export type WaveLayout = ReturnType<typeof waveLayout>;

export function waveNodes(g: WaveLayout, p: VoiceSettings, showAdsr: boolean): WaveNode[] {
  const { start, end, at, y, top } = g;
  const nodes: WaveNode[] = [
    { id: 'start', x: start, y: 31, label: 'Start' },
    { id: 'end', x: end, y: 31, label: 'End' },
    { id: 'fadeIn', x: at(p.fadeInSec), y: top - 6, label: 'Fade in' },
    { id: 'fadeOut', x: at(p.duration - p.fadeOutSec), y: top - 6, label: 'Fade out' }
  ];
  if (showAdsr) {
    const a = p.attackSec, d = a + p.decaySec, r = p.duration - p.releaseSec;
    const ax = at(a), dx = at(d), rx = at(r);
    const ay = y(1), dy = y(p.sustain);
    nodes.push(
      { id: 'attack', x: ax, y: ay, label: 'Attack' },
      { id: 'decay', x: dx, y: dy, label: 'Decay' },
      { id: 'release', x: rx, y: dy, label: 'Release' }
    );
    if (rx - dx > 28) nodes.push({ id: 'sustain', x: (dx + rx) / 2, y: dy, label: 'Sustain' });
    for (const [id, u, v, label] of [
      ['attackCurve', 0, a, 'Attack curve'], ['decayCurve', a, d, 'Decay curve'], ['releaseCurve', r, p.duration, 'Release curve']
    ] as const) {
      const mid = (u + v) / 2;
      if (at(v) - at(u) > 28) nodes.push({ id, x: at(mid), y: y(envelope.adsr(p, mid, r)), label });
    }
  }
  const visible: WaveNode[] = [];
  for (const node of nodes) {
    if (node.x < g.left - 1 || node.x > g.right + 1) continue;
    for (const other of visible) {
      if (Math.abs(other.x - node.x) < 13 && Math.abs(other.y - node.y) < 14) node.y = other.y + 16;
    }
    visible.push(node);
  }
  return visible;
}

function scaleStep(seconds: number) {
  const base = 10 ** Math.floor(Math.log10(seconds));
  const normalized = seconds / base;
  return base * (normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10);
}

function rulerTime(seconds: number, step: number) {
  if (step < 0.001) return (seconds * 1000).toFixed(Math.min(4, Math.ceil(-Math.log10(step)) - 3)) + ' ms';
  if (step < 0.1) return Math.round(seconds * 1000) + ' ms';
  if (step >= 1 && seconds >= 60) return Math.floor(seconds / 60) + ':' + String(Math.round(seconds % 60)).padStart(2, '0');
  return seconds.toFixed(step < 1 ? 1 : 0) + ' s';
}

type Samples = { left: Float32Array; right?: Float32Array; offset?: number };

function chooseLevel(pyramid: Pyramid, samplesPerPixel: number): PeakLevel | undefined {
  let level;
  for (const candidate of pyramid) {
    if (candidate.step > samplesPerPixel) break;
    level = candidate;
  }
  return level;
}

export function visibleSamples(g: WaveLayout, rendered?: RenderedWave) {
  if (!rendered || g.right <= g.left || g.start >= g.right || g.end <= g.left) return;
  const scale = rendered.frames / (g.end - g.start);
  if (scale / Math.min(window.devicePixelRatio || 1, 2) >= rendered.pyramid[0].step) return;
  return readWindow(rendered, (g.left - g.start) * scale, (g.right - g.start) * scale);
}

export function waveformPalette(canvas: HTMLCanvasElement) {
  const style = getComputedStyle(canvas);
  const token = (name: string) => style.getPropertyValue('--' + name).trim();
  return {
    accent: token('accent'), wash: token('wave-selection') || token('accent-soft'), muted: token('ink-muted'),
    canvasColor: token('bg-canvas'), sidebar: token('bg-sidebar'), font: token('font-mono'),
    ink: token('wave-played'), ghost: style.color, danger: token('wave-clip') || token('status-danger'),
    hairline: token('border-hairline'), grid: token('border-subtle'), tick: token('border-strong'),
    warm: token('sample-low'), bright: token('sample-high')
  };
}

export function drawWaveform(canvas: HTMLCanvasElement, palette: ReturnType<typeof waveformPalette>,
  source: SampleSource, pyramid: Pyramid, g: WaveLayout,
  p: VoiceSettings, showAdsr: boolean, rendered?: RenderedWave, visible?: Samples) {
  if (g.right <= g.left || g.bottom <= g.top) return;
  const context = canvas.getContext('2d');
  if (!context) return;
  const ctx = context;
  const dpr = window.devicePixelRatio || 1;
  const { width, height, left, right, top, bottom, center, amplitude, start, end, at, y, time, pixels, view } = g;
  const w = Math.round(width * dpr), h = Math.round(height * dpr);
  if (canvas.width !== w || canvas.height !== h) {
    canvas.width = w;
    canvas.height = h;
  }
  const { accent, muted, canvasColor, ink, ghost, danger, hairline, grid, warm, bright } = palette;
  const pixel = 1 / dpr;
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  // Clear before filling so translucent --bg-sidebar themes never ghost across redraws.
  ctx.clearRect(0, 0, width, height);
  ctx.fillStyle = palette.sidebar;
  ctx.fillRect(0, 0, width, height);
  ctx.fillStyle = canvasColor;
  const activeLeft = Math.max(left, start), activeRight = Math.min(right, end);
  if (activeRight > activeLeft) {
    ctx.fillRect(activeLeft, 21, activeRight - activeLeft, height - 21);
    ctx.globalAlpha = 0.35;
    ctx.fillStyle = palette.wash;
    ctx.fillRect(activeLeft, 21, activeRight - activeLeft, height - 21);
    ctx.globalAlpha = 1;
  }

  ctx.font = '10px ' + palette.font;
  ctx.textAlign = 'right';
  for (const db of [0, -6, -12]) {
    const dy = amplitude * 10 ** (db / 20);
    ctx.fillStyle = grid;
    for (const sign of [-1, 1]) ctx.fillRect(left, Math.round((center + sign * dy) * dpr) / dpr, right - left, 1);
    ctx.fillStyle = muted;
    ctx.fillText(String(db), left - 7, center - dy + 3);
  }
  ctx.fillText('dB', left - 7, bottom + 3);
  ctx.textAlign = 'left';
  const step = scaleStep(86 * (time(right) - time(left)) / (right - left));
  const minor = step / 5, origin = time(left);
  for (let tick = Math.ceil(origin / minor); tick * minor <= time(right); ++tick) {
    const pos = Math.round(at(tick * minor) * dpr) / dpr;
    if (tick % 5 === 0) {
      ctx.fillStyle = hairline;
      ctx.fillRect(pos, 21, 1, height - 21);
      ctx.fillStyle = muted;
      const label = rulerTime(tick * minor, step);
      if (pos + ctx.measureText(label).width + 3 < width) ctx.fillText(label, pos + 3, 13);
    }
    ctx.fillStyle = tick % 5 ? palette.tick : muted;
    ctx.fillRect(pos, tick % 5 ? 16 : 13, 1, tick % 5 ? 4 : 7);
  }
  ctx.fillStyle = grid;
  ctx.fillRect(0, 20, width, 1);
  ctx.save();
  ctx.beginPath();
  ctx.rect(left, 21, right - left, height - 21);
  ctx.clip();

  const hop = p.cycleMs * (1 - p.crossfadeRatio) / 1000;
  if (p.stretch && p.algorithm === 'akai-s950' && Math.abs(p.pitchRatio - 1 / p.stretchRatio) > 1e-9 && at(hop) - start > 4) {
    ctx.fillStyle = muted;
    for (let n = Math.max(1, Math.ceil(time(left) / hop)); n * hop < Math.min(p.duration, time(right)); ++n) {
      ctx.fillRect(at(n * hop), height - (n % 4 ? 6 : 10), 1, 5);
    }
  }

  // The source stays visible as a ghost. While a bounce is in flight, use the
  // analytical gain immediately, then substitute the rendered output.
  function layer(raw: boolean) {
    const output = raw ? undefined : rendered;
    const data: Samples | undefined = output ? visible : source;
    const frames = output ? output.frames : source.left.length;
    const origin = output ? start : left - view.from * pixels;
    const stride = output ? (end - start) / frames : pixels;
    const begin = raw ? left : activeLeft, stop = raw ? right : activeRight;
    if (stop <= begin) return;
    const offset = data?.offset ?? 0;
    const gainAt = (px: number) => raw || output ? 1 : envelope.gainAt(p, time(px));
    if (stride > 1 / 0.6 && data) {
      const first = Math.max(0, Math.floor((begin - origin) / stride) - 1 - offset);
      const last = Math.min(data.left.length, Math.ceil((stop - origin) / stride) + 1 - offset);
      const x = (i: number) => origin + (offset + i) * stride;
      ctx.save();
      ctx.beginPath();
      ctx.rect(begin, 21, stop - begin, height - 21);
      ctx.clip();
      for (const samples of data.right && source.right ? [data.right, data.left] : [data.left]) {
        const value = (i: number) => samples[i] * gainAt(x(i));
        const point = (i: number) => center - limit(value(i), -1, 1) * amplitude;
        ctx.strokeStyle = raw ? ghost : samples === data.left ? ink : accent;
        ctx.globalAlpha = raw ? 0.35 : samples === data.left ? 1 : 0.62;
        ctx.lineWidth = raw ? 1 : 1.4;
        ctx.beginPath();
        ctx.moveTo(x(first), point(first));
        for (let i = first; i < last - 1; ++i) {
          const a = point(i), b = point(i + 1);
          ctx.bezierCurveTo(x(i + 1 / 3), a + (b - point(Math.max(first, i - 1))) / 6,
            x(i + 2 / 3), b - (point(Math.min(last - 1, i + 2)) - a) / 6, x(i + 1), b);
        }
        ctx.stroke();
        if (!raw && stride >= 5) {
          for (let i = first; i < last; ++i) {
            ctx.fillStyle = Math.abs(value(i)) >= (output ? 1 - 2 ** (1 - output.bits) : 1) ? danger : ctx.strokeStyle;
            ctx.beginPath();
            ctx.arc(x(i), point(i), 2.4, 0, Math.PI * 2);
            ctx.fill();
          }
        }
      }
      ctx.restore();
      return;
    }

    const col = 1 / Math.min(dpr, 2);
    const spp = col / stride;
    const level = chooseLevel(output ? output.pyramid : pyramid, spp);
    for (let px = begin; px < stop; px += col) {
      const a = Math.max(0, (px - origin) / stride), b = Math.min(frames, a + spp);
      let min = 0, max = 0, energy = 0, low = 0, high = 0, n = 0;
      if (level) {
        const d = level.data;
        const last = b === frames ? d.length : Math.floor(b / level.step) * 5;
        for (let i = Math.floor(a / level.step) * 5; i < last; i += 5) {
          min = Math.min(min, d[i]);
          max = Math.max(max, d[i + 1]);
          energy += d[i + 2];
          low += d[i + 3];
          high += d[i + 4];
          n++;
        }
      } else if (data) {
        const right = data.right ?? data.left;
        for (let i = Math.floor(a) - offset; i < b - offset; ++i) {
          const l = data.left[i], r = right[i];
          min = Math.min(min, l, r);
          max = Math.max(max, l, r);
          energy += (l * l + r * r) * 0.5;
          n++;
        }
      }
      if (!n) continue;
      if (raw) {
        ctx.fillStyle = ghost;
        ctx.globalAlpha = px >= start && px < end ? 0.24 : 0.49;
        ctx.fillRect(px, center - amplitude * max, col, Math.max(pixel, amplitude * (max - min)));
        continue;
      }
      const gain = gainAt(px), rms = Math.sqrt(energy / n);
      const pos = Math.min(1, max * gain), neg = Math.max(-1, min * gain);
      ctx.fillStyle = energy && low / energy > 0.45 ? warm : energy && high / energy > 0.10 ? bright : ink;
      ctx.globalAlpha = 0.52;
      ctx.fillRect(px, center - amplitude * pos, col, amplitude * (pos - neg));
      ctx.globalAlpha = 0.91;
      const upper = Math.min(pos, rms * gain), lower = Math.max(neg, -rms * gain);
      ctx.fillRect(px, center - amplitude * upper, col, amplitude * (upper - lower));
      ctx.fillStyle = danger;
      if (max * gain > 1) ctx.fillRect(px, top, col, 3);
      if (-min * gain > 1) ctx.fillRect(px, bottom - 3, col, 3);
    }
  }
  layer(true);
  layer(false);
  ctx.globalAlpha = 1;
  ctx.fillStyle = muted;
  ctx.fillRect(left, Math.round(center * dpr) / dpr, right - left, pixel);

  if (p.fadeInSec || p.fadeOutSec) {
    ctx.setLineDash([4, 3]);
    ctx.strokeStyle = muted;
    ctx.lineWidth = 1.2;
    ctx.beginPath();
    ctx.moveTo(start, center);
    ctx.lineTo(at(p.fadeInSec), top - 6);
    ctx.moveTo(end, center);
    ctx.lineTo(at(p.duration - p.fadeOutSec), top - 6);
    ctx.stroke();
    ctx.setLineDash([]);
  }
  if (showAdsr && activeLeft < activeRight) {
    ctx.beginPath();
    for (let px = activeLeft; px <= activeRight; px += 0.5) {
      const value = envelope.adsr(p, Math.max(0, time(px)), p.duration - p.releaseSec);
      ctx.lineTo(px, y(value));
    }
    ctx.lineWidth = 3.75;
    ctx.strokeStyle = canvasColor;
    ctx.stroke();
    ctx.lineWidth = 1.75;
    ctx.strokeStyle = accent;
    ctx.stroke();
  }
  ctx.restore();
  ctx.fillStyle = accent;
  for (const pos of [start, end]) if (pos >= left && pos <= right) ctx.fillRect(pos - 0.75, 21, 1.5, height - 21);
}
