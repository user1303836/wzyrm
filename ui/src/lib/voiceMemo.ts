export const attachmentChoices = [
  { label: 'Photos', icon: 'image', accept: 'image/*' },
  { label: 'Videos', icon: 'video', accept: 'video/*' },
  { label: 'Audio', icon: 'music', accept: 'audio/*' },
  {
    label: 'Documents', icon: 'file-text',
    accept: '.pdf,.doc,.docx,.txt,.md,.rtf,.csv,.xls,.xlsx,.ppt,.pptx,.epub,.pages,.numbers,.key,application/pdf,text/*'
  },
  { label: 'Files', icon: 'folder-open', accept: '*/*' }
] as const;

export function voiceMemoMime(supports: (type: string) => boolean) {
  return ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4', 'audio/ogg;codecs=opus'].find(supports);
}

export function voiceMemoFilename(mime: string, date = new Date()) {
  const type = mime.split(';')[0].trim().toLowerCase();
  const ext = ['audio/mp4', 'audio/x-m4a', 'audio/m4a'].includes(type) ? 'm4a' : type === 'audio/ogg' ? 'ogg' : 'webm';
  const pad = (n: number) => String(n).padStart(2, '0');
  const day = [date.getFullYear(), pad(date.getMonth() + 1), pad(date.getDate())].join('-');
  const time = [date.getHours(), date.getMinutes(), date.getSeconds()].map(pad).join('');
  return `voice-memo-${day}-${time}.${ext}`;
}

// WebKit emits streaming WebM without Duration. Only extend its unindexed, millisecond
// Segment Info layout. Leave other muxers' sizes, checksums and seek offsets intact.
export async function withWebmDuration(file: File, durationMs: number): Promise<File> {
  const head = new DataView(await file.slice(0, 320).arrayBuffer());
  if (head.byteLength < 5 || head.getUint32(0) !== 0x1a45dfa3 || head.getUint8(4) < 0x80) return file;
  const segment = 5 + (head.getUint8(4) & 0x7f);
  const sizeAt = segment + 16;
  if (head.byteLength < sizeAt + 8 ||
      head.getUint32(segment) !== 0x18538067 || head.getBigUint64(segment + 4) !== 0x01ffffffffffffffn ||
      head.getUint32(segment + 12) !== 0x1549a966 || head.getUint8(sizeAt) < 0x80 ||
      head.getUint32(sizeAt + 1) !== 0x2ad7b183 || head.getUint32(sizeAt + 4) !== 0x830f4240) return file;

  const size = head.getUint8(sizeAt) & 0x7f;
  const end = sizeAt + 1 + size;
  if (end + 4 > head.byteLength || head.getUint32(end) !== 0x1654ae6b) return file;
  let offset = sizeAt + 8;
  for (const app of [0x4d80, 0x5741]) {
    if (offset + 3 > end || head.getUint16(offset) !== app || head.getUint8(offset + 2) < 0x80) return file;
    offset += 3 + (head.getUint8(offset + 2) & 0x7f);
  }
  const duration = new DataView(new ArrayBuffer(11));
  if (offset !== end || size + duration.byteLength >= 127) return file;
  duration.setUint16(0, 0x4489);
  duration.setUint8(2, 0x88);
  duration.setFloat64(3, durationMs);
  head.setUint8(sizeAt, 0x80 | (size + duration.byteLength));
  return new File([new Uint8Array(head.buffer, 0, end), duration, file.slice(end)], file.name, { type: file.type });
}

export class WaveHistory {
  private bars: Float32Array;
  private head = 0;
  length = 0;

  constructor(capacity: number) {
    this.bars = new Float32Array(capacity);
  }

  push(level: number) {
    this.bars[this.head] = Math.max(0, Math.min(level, 1));
    this.head = (this.head + 1) % this.bars.length;
    this.length = Math.min(this.length + 1, this.bars.length);
  }

  fromRight(offset: number) {
    return offset < this.length ? this.bars[(this.head - 1 - offset + this.bars.length) % this.bars.length] : 0;
  }
}

export const minMemoMs = 350;

export function slideToCancel(startX: number, barWidth: number) {
  const threshold = Math.max(100, Math.min(140, barWidth * 0.38));
  const progress = (x: number) => Math.max(0, Math.min(1, (startX - x) / threshold));
  return {
    progress,
    release(x: number, elapsedMs: number) {
      if (progress(x) === 1) return 'cancel';
      return elapsedMs < minMemoMs ? 'hint' : 'send';
    }
  };
}

export interface VoiceSession {
  level: () => number;
  elapsed: () => number;
  togglePause?: () => boolean;
  send: () => void;
  preserve: () => void;
}

export async function recordVoiceMemo(
  signal: AbortSignal, onFile: (file: File, preserve: boolean) => void, onError: (message: string) => void
): Promise<VoiceSession | undefined> {
  if (signal.aborted) return;
  if (!navigator.mediaDevices?.getUserMedia || !window.MediaRecorder || !window.AudioContext) {
    onError(window.isSecureContext
      ? 'Voice recording is unavailable in this browser.'
      : 'Connect to your hub over HTTPS to record voice memos.');
    return;
  }

  let stream: MediaStream | undefined;
  let context: AudioContext | undefined;
  let recorder: MediaRecorder | undefined;
  const chunks: Blob[] = [];
  const lifecycle = new AbortController();

  function releaseMic() {
    stream?.getTracks().forEach(track => {
      track.onended = null;
      track.stop();
    });
    stream = undefined;
    void context?.close()?.catch(() => {});
    context = undefined;
  }

  function dispose() {
    lifecycle.abort();
    signal.removeEventListener('abort', dispose);
    if (recorder) {
      recorder.ondataavailable = recorder.onstop = recorder.onerror = null;
      if (recorder.state !== 'inactive') {
        try { recorder.stop(); } catch {}
      }
    }
    releaseMic();
    chunks.length = 0;
  }

  function fail(message: string) {
    dispose();
    if (!signal.aborted) onError(message);
  }

  signal.addEventListener('abort', dispose, { once: true });
  try {
    // Unlock Web Audio in the original user gesture, before the permission prompt.
    context = new AudioContext();
    if (context.state === 'suspended') void context.resume()?.catch(() => {});
    stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    // getUserMedia can resolve long after a finger was lifted or the view closed.
    if (signal.aborted) {
      releaseMic();
      return;
    }
    const analyser = context.createAnalyser();
    analyser.fftSize = 1024;
    context.createMediaStreamSource(stream).connect(analyser);
    const samples = new Uint8Array(analyser.fftSize);
    const mimeType = voiceMemoMime(type => MediaRecorder.isTypeSupported?.(type));
    const media = mimeType ? new MediaRecorder(stream, { mimeType }) : new MediaRecorder(stream);
    recorder = media;
    media.ondataavailable = ({ data }) => {
      if (data.size > 0) chunks.push(data);
    };
    let keep = true;
    let duration: number | undefined;
    async function save(duration: number) {
      if (!chunks.length) return fail('No audio captured. Try recording again.');
      const type = (media.mimeType || chunks[0].type || mimeType || 'audio/webm').replace(/^video\//, 'audio/');
      const file = new File(chunks, voiceMemoFilename(type), { type });
      dispose();
      const memo = type.startsWith('audio/webm') ? await withWebmDuration(file, duration).catch(() => file) : file;
      if (!signal.aborted) onFile(memo, keep);
    }

    media.start();
    let started = performance.now();
    let pausedAt: number | undefined;
    const elapsed = () => (pausedAt ?? performance.now()) - started;

    function stop(preserve: boolean) {
      if (duration !== undefined || media.state === 'inactive') return;
      duration = elapsed();
      keep = preserve;
      try {
        media.stop();
        releaseMic();
      } catch {
        keep = true;
        void save(duration);
      }
    }
    const preserve = () => stop(true);
    // Even an involuntary stop delivers its last dataavailable before stop.
    media.onstop = () => void save(duration ?? elapsed());
    media.onerror = preserve;
    for (const track of stream.getTracks()) track.onended = preserve;
    const options = { signal: lifecycle.signal };
    document.addEventListener('visibilitychange', () => { if (document.hidden) preserve(); }, options);
    window.addEventListener('pagehide', preserve, options);
    window.addEventListener('beforeunload', preserve, options);
    if (document.hidden) preserve();

    function togglePause() {
      if (pausedAt === undefined) {
        media.pause();
        pausedAt = performance.now();
      } else {
        media.resume();
        started += performance.now() - pausedAt;
        pausedAt = undefined;
      }
      for (const track of stream?.getTracks() ?? []) track.enabled = pausedAt === undefined;
      return pausedAt !== undefined;
    }

    return {
      elapsed,
      level() {
        analyser.getByteTimeDomainData(samples);
        let sum = 0;
        for (const sample of samples) sum += ((sample - 128) / 128) ** 2;
        return Math.min(1, 2.5 * Math.pow(sum / samples.length, 0.25));
      },
      togglePause: typeof media.pause === 'function' && typeof media.resume === 'function' ? togglePause : undefined,
      send: () => stop(false),
      preserve
    };
  } catch (error) {
    const denied = error instanceof DOMException && ['NotAllowedError', 'SecurityError'].includes(error.name);
    fail(denied ? 'Allow microphone access to record voice memos.' : 'Could not start recording. Check your microphone.');
  }
}
