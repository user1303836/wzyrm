// Isolated WAV audition engine for Take… with its own bounded AudioContext and 2-slot LRU cache.
import { resolveApiUrl, sameOriginAuthHeaders, type TakeAttachment, type TakeMatchedPost } from './api.ts';

export const MAX_AUDITION_INPUT_BYTES = 2_880_044;
export const MAX_AUDITION_DURATION_MS = 10_000;
export const MAX_AUDITION_FLOAT_BYTES = 7_680_000;
export const MAX_AUDITION_CACHE_SLOTS = 2;
export const DEFAULT_AUDITION_START_MS = 0;
export const DEFAULT_AUDITION_END_MS = 500;
export const AUDITION_MONITOR_GAIN = 1.0;
export const AUDITION_FETCH_TIMEOUT_MS = 10_000;

const ALLOWED_SAMPLE_RATES = new Set([44100, 48000]);
const SHA256_HEX_RE = /^[0-9a-f]{64}$/;
const defaultFetch: typeof fetch = (input, init) => globalThis.fetch(input, init);

export type WavRejectReason =
  | 'file_too_large'
  | 'invalid_header'
  | 'unsupported_format'
  | 'unsupported_channels'
  | 'unsupported_sample_rate'
  | 'unsupported_bit_depth'
  | 'misaligned_data'
  | 'truncated_data'
  | 'duration_exceeded'
  | 'memory_cap_exceeded'
  | 'integrity_mismatch'
  | 'http_error';

export class TakeAuditionError extends Error {
  readonly reason: WavRejectReason;

  constructor(reason: WavRejectReason, message: string) {
    super(message);
    this.name = 'TakeAuditionError';
    this.reason = reason;
  }
}

export interface WavInspection {
  channels: 1 | 2;
  sampleRate: 44100 | 48000;
  bitsPerSample: 16 | 24;
  blockAlign: number;
  dataOffset: number;
  dataSize: number;
  frameCount: number;
  durationMs: number;
  floatBytes: number;
}

export interface DecodedWav extends WavInspection {
  channelData: Float32Array[];
}

// F16: require affirmative server-confirmed audition_eligible === true (never infer from extension alone).
export function isEligibleWavCandidate(
  att: Pick<TakeAttachment, 'id' | 'filename' | 'mime_type' | 'size' | 'duration_ms' | 'audition_eligible'>,
  demotedIds?: ReadonlySet<string>
): boolean {
  if (demotedIds?.has(att.id)) return false;
  if (att.audition_eligible !== true) return false;
  if (!Number.isFinite(att.size) || att.size <= 44 || att.size > MAX_AUDITION_INPUT_BYTES) {
    return false;
  }
  if (att.duration_ms != null && att.duration_ms > 0 && att.duration_ms > MAX_AUDITION_DURATION_MS) {
    return false;
  }
  return true;
}

export function hasEligibleWavCompanions(
  posts: readonly TakeMatchedPost[],
  demotedIds?: ReadonlySet<string>
): boolean {
  for (const post of posts) {
    for (const att of post.companions) {
      if (isEligibleWavCandidate(att, demotedIds)) return true;
    }
  }
  return false;
}

export function normalizeAuditionWindow(
  startMs: number,
  endMs: number
): { startMs: number; endMs: number } | null {
  if (!Number.isFinite(startMs) || !Number.isFinite(endMs)) return null;
  const start = Math.max(0, startMs);
  const end = Math.max(0, endMs);
  if (end <= start) return null;
  return { startMs: start, endMs: end };
}

function toUint8View(input: Uint8Array | ArrayBuffer): Uint8Array {
  return input instanceof Uint8Array ? input : new Uint8Array(input);
}

function readFourCC(bytes: Uint8Array, offset: number): string {
  return String.fromCharCode(bytes[offset], bytes[offset + 1], bytes[offset + 2], bytes[offset + 3]);
}

function hexFromBytes(bytes: Uint8Array): string {
  let out = '';
  for (let i = 0; i < bytes.length; i++) {
    out += bytes[i].toString(16).padStart(2, '0');
  }
  return out;
}

// Validates RIFF/WAVE header, fmt-before-data order, odd-byte padding (including EOF), exact cursor end, frame alignment, and duration BEFORE any Float32Array allocation.
export function inspectCanonicalWav(input: Uint8Array | ArrayBuffer): WavInspection {
  const bytes = toUint8View(input);
  if (bytes.byteLength > MAX_AUDITION_INPUT_BYTES) {
    throw new TakeAuditionError('file_too_large', 'WAV exceeds maximum audition size.');
  }
  if (bytes.byteLength < 44) {
    throw new TakeAuditionError('invalid_header', 'WAV header is incomplete.');
  }

  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  if (readFourCC(bytes, 0) !== 'RIFF' || readFourCC(bytes, 8) !== 'WAVE') {
    throw new TakeAuditionError('invalid_header', 'Not a RIFF/WAVE file.');
  }

  const riffSize = view.getUint32(4, true);
  if (riffSize < 36 || 8 + riffSize !== bytes.byteLength) {
    throw new TakeAuditionError('truncated_data', 'RIFF chunk size does not match file length.');
  }
  const riffEnd = 8 + riffSize;

  let fmtFound = false;
  let audioFormat = 0;
  let channels = 0;
  let sampleRate = 0;
  let byteRate = 0;
  let blockAlign = 0;
  let bitsPerSample = 0;

  let dataFound = false;
  let dataOffset = 0;
  let dataSize = 0;

  let offset = 12;
  while (offset + 8 <= riffEnd) {
    const chunkId = readFourCC(bytes, offset);
    const chunkSize = view.getUint32(offset + 4, true);
    const chunkDataStart = offset + 8;
    const chunkDataEnd = chunkDataStart + chunkSize;
    const pad = chunkSize % 2;
    if (chunkDataEnd > riffEnd || chunkDataEnd + pad > riffEnd) {
      throw new TakeAuditionError('truncated_data', `Chunk "${chunkId}" is truncated or missing padding.`);
    }

    if (chunkId === 'fmt ') {
      if (fmtFound || dataFound || chunkSize < 16) {
        throw new TakeAuditionError('invalid_header', 'Invalid fmt chunk.');
      }
      audioFormat = view.getUint16(chunkDataStart, true);
      channels = view.getUint16(chunkDataStart + 2, true);
      sampleRate = view.getUint32(chunkDataStart + 4, true);
      byteRate = view.getUint32(chunkDataStart + 8, true);
      blockAlign = view.getUint16(chunkDataStart + 12, true);
      bitsPerSample = view.getUint16(chunkDataStart + 14, true);
      if (chunkSize !== 16 && !(chunkSize === 18 && view.getUint16(chunkDataStart + 16, true) === 0)) {
        throw new TakeAuditionError('unsupported_format', 'Only canonical PCM WAV headers are supported.');
      }
      fmtFound = true;
    } else if (chunkId === 'data') {
      if (!fmtFound) {
        throw new TakeAuditionError('invalid_header', 'data chunk appeared before fmt chunk.');
      }
      if (dataFound) {
        throw new TakeAuditionError('invalid_header', 'Duplicate data chunk.');
      }
      dataOffset = chunkDataStart;
      dataSize = chunkSize;
      dataFound = true;
    }

    offset = chunkDataEnd + pad;
  }

  if (offset !== riffEnd) {
    throw new TakeAuditionError('truncated_data', 'Dangling bytes inside RIFF container.');
  }
  if (!fmtFound || !dataFound) {
    throw new TakeAuditionError('invalid_header', 'Missing fmt or data chunk.');
  }
  if (audioFormat !== 1) {
    throw new TakeAuditionError('unsupported_format', 'Only PCM WAV audio is supported.');
  }
  if (channels !== 1 && channels !== 2) {
    throw new TakeAuditionError('unsupported_channels', 'Only mono or stereo WAV files are supported.');
  }
  if (!ALLOWED_SAMPLE_RATES.has(sampleRate)) {
    throw new TakeAuditionError('unsupported_sample_rate', 'Only 44.1 kHz or 48 kHz WAV files are supported.');
  }
  if (bitsPerSample !== 16 && bitsPerSample !== 24) {
    throw new TakeAuditionError('unsupported_bit_depth', 'Only 16-bit or 24-bit PCM WAV files are supported.');
  }

  const expectedBlockAlign = channels * (bitsPerSample / 8);
  const expectedByteRate = sampleRate * expectedBlockAlign;
  if (blockAlign !== expectedBlockAlign || byteRate !== expectedByteRate) {
    throw new TakeAuditionError('invalid_header', 'Inconsistent WAV block alignment or byte rate.');
  }
  if (dataSize === 0 || dataOffset + dataSize > bytes.byteLength) {
    throw new TakeAuditionError('truncated_data', 'WAV data chunk is empty or out of bounds.');
  }
  if (dataSize % blockAlign !== 0) {
    throw new TakeAuditionError('misaligned_data', 'WAV data chunk is not frame-aligned.');
  }

  const frameCount = dataSize / blockAlign;
  if (frameCount > sampleRate * (MAX_AUDITION_DURATION_MS / 1000)) {
    throw new TakeAuditionError('duration_exceeded', 'WAV exceeds 10 second audition limit.');
  }

  const durationMs = (frameCount / sampleRate) * 1000;
  const floatBytes = frameCount * channels * Float32Array.BYTES_PER_ELEMENT;
  if (floatBytes > MAX_AUDITION_FLOAT_BYTES) {
    throw new TakeAuditionError('memory_cap_exceeded', 'Decoded audio exceeds audition memory cap.');
  }

  return {
    channels: channels as 1 | 2,
    sampleRate: sampleRate as 44100 | 48000,
    bitsPerSample: bitsPerSample as 16 | 24,
    blockAlign,
    dataOffset,
    dataSize,
    frameCount,
    durationMs,
    floatBytes
  };
}

// Writes decoded PCM16 / packed PCM24 directly into pre-allocated target channel arrays with sample-0 intact and unity gain.
export function decodeCanonicalWavInto(
  input: Uint8Array | ArrayBuffer,
  targets: readonly Float32Array[],
  inspection: WavInspection
): void {
  const bytes = toUint8View(input);
  const { channels, bitsPerSample, dataOffset, frameCount } = inspection;
  let pos = dataOffset;
  if (bitsPerSample === 16) {
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    const inv16 = 1 / 32768;
    for (let f = 0; f < frameCount; f++) {
      for (let ch = 0; ch < channels; ch++) {
        targets[ch][f] = view.getInt16(pos, true) * inv16;
        pos += 2;
      }
    }
  } else {
    const inv24 = 1 / 8388608;
    for (let f = 0; f < frameCount; f++) {
      for (let ch = 0; ch < channels; ch++) {
        const raw = ((bytes[pos] | (bytes[pos + 1] << 8) | (bytes[pos + 2] << 16)) << 8) >> 8;
        targets[ch][f] = raw * inv24;
        pos += 3;
      }
    }
  }
}

export function decodeCanonicalWav(
  input: Uint8Array | ArrayBuffer,
  opts?: { onBeforeAllocate?: (inspection: WavInspection) => void }
): DecodedWav {
  const bytes = toUint8View(input);
  const inspection = inspectCanonicalWav(bytes);
  opts?.onBeforeAllocate?.(inspection);

  const channelData: Float32Array[] = [];
  for (let ch = 0; ch < inspection.channels; ch++) {
    channelData.push(new Float32Array(inspection.frameCount));
  }
  decodeCanonicalWavInto(bytes, channelData, inspection);
  return {
    ...inspection,
    channelData
  };
}

export interface AuditionCacheStats {
  slotCount: number;
  totalFloatBytes: number;
  keys: string[];
}

export class AuditionBufferCache<T extends { floatBytes: number } = DecodedWav> {
  private readonly maxSlots: number;
  private readonly maxFloatBytes: number;
  private readonly onEvict?: (key: string, value: T) => void;
  private readonly entries = new Map<string, T>();
  private totalFloatBytes = 0;

  constructor(
    maxSlots = MAX_AUDITION_CACHE_SLOTS,
    maxFloatBytes = MAX_AUDITION_FLOAT_BYTES,
    onEvict?: (key: string, value: T) => void
  ) {
    this.maxSlots = maxSlots;
    this.maxFloatBytes = maxFloatBytes;
    this.onEvict = onEvict;
  }

  get(key: string): T | undefined {
    const existing = this.entries.get(key);
    if (!existing) return undefined;
    this.entries.delete(key);
    this.entries.set(key, existing);
    return existing;
  }

  // Must be called BEFORE allocating a new playback buffer so resident + incoming never exceed caps.
  prepareForAllocation(neededFloatBytes: number, incomingKey?: string): string[] {
    if (neededFloatBytes > this.maxFloatBytes) {
      throw new TakeAuditionError('memory_cap_exceeded', 'Decoded audio exceeds audition memory cap.');
    }
    const evicted: string[] = [];
    if (incomingKey && this.entries.has(incomingKey)) {
      const existing = this.entries.get(incomingKey)!;
      this.entries.delete(incomingKey);
      this.totalFloatBytes -= existing.floatBytes;
      this.onEvict?.(incomingKey, existing);
      evicted.push(incomingKey);
    }
    while (
      this.entries.size > 0 &&
      (this.entries.size >= this.maxSlots || this.totalFloatBytes + neededFloatBytes > this.maxFloatBytes)
    ) {
      const oldestKey = this.entries.keys().next().value;
      if (oldestKey === undefined) break;
      const oldest = this.entries.get(oldestKey)!;
      this.entries.delete(oldestKey);
      this.totalFloatBytes -= oldest.floatBytes;
      this.onEvict?.(oldestKey, oldest);
      evicted.push(oldestKey);
    }
    return evicted;
  }

  set(key: string, value: T): void {
    if (this.entries.has(key)) {
      const existing = this.entries.get(key)!;
      this.entries.delete(key);
      this.totalFloatBytes -= existing.floatBytes;
      this.onEvict?.(key, existing);
    }
    this.prepareForAllocation(value.floatBytes);
    this.entries.set(key, value);
    this.totalFloatBytes += value.floatBytes;
  }

  clear(): void {
    if (this.onEvict) {
      for (const [key, value] of this.entries) {
        this.onEvict(key, value);
      }
    }
    this.entries.clear();
    this.totalFloatBytes = 0;
  }

  stats(): AuditionCacheStats {
    return {
      slotCount: this.entries.size,
      totalFloatBytes: this.totalFloatBytes,
      keys: [...this.entries.keys()]
    };
  }
}

export interface AuditionAudioBufferLike {
  numberOfChannels: number;
  length: number;
  sampleRate: number;
  getChannelData: (channel: number) => Float32Array;
  copyToChannel?: (source: Float32Array, channelNumber: number) => void;
  release?: () => void;
}

export interface AuditionSourceNodeLike {
  buffer: AuditionAudioBufferLike | null;
  onended: (() => void) | null;
  connect: (destination: unknown) => void;
  disconnect?: () => void;
  start: (when?: number, offset?: number, duration?: number) => void;
  stop: (when?: number) => void;
}

export interface AuditionGainNodeLike {
  gain: { value: number };
  connect: (destination: unknown) => void;
  disconnect?: () => void;
}

export interface AuditionAudioContextLike {
  state?: string;
  destination: unknown;
  resume?: () => Promise<void>;
  close: () => Promise<void>;
  createBuffer: (channels: number, length: number, sampleRate: number) => AuditionAudioBufferLike;
  createBufferSource: () => AuditionSourceNodeLike;
  createGain: () => AuditionGainNodeLike;
}

export type TakeAuditionState = 'idle' | 'loading' | 'playing' | 'shorter' | 'unavailable';

export interface TakeAuditionStatus {
  state: TakeAuditionState;
  mode?: 'window' | 'full';
  entryId?: string;
  message: string;
}

export interface TakeAuditionControllerOptions {
  fetchBytes?: (entry: TakeAttachment, signal: AbortSignal) => Promise<Uint8Array>;
  fetchFn?: typeof fetch;
  subtle?: Pick<SubtleCrypto, 'digest'> | null;
  timeoutMs?: number;
  createAudioContext?: () => AuditionAudioContextLike;
  onStatus?: (status: TakeAuditionStatus) => void;
  onBeforeDecodeAllocate?: (inspection: WavInspection, cacheStats: AuditionCacheStats) => void;
  onCandidateInvalid?: (entryId: string, reason: WavRejectReason) => void;
  isEntryCurrent?: (entryId: string) => boolean;
}

export interface TakeAuditionController {
  playWindow: (entry: TakeAttachment, startMs: number, endMs: number) => Promise<TakeAuditionStatus>;
  playFull: (entry: TakeAttachment) => Promise<TakeAuditionStatus>;
  stop: () => void;
  clearCache: () => void;
  dispose: () => void;
  getStatus: () => TakeAuditionStatus;
  getCacheStats: () => AuditionCacheStats;
}

interface CachedPlaybackSlot {
  audioBuffer: AuditionAudioBufferLike;
  inspection: WavInspection;
  floatBytes: number;
}

async function verifyEntryBytesIntegrity(
  entry: TakeAttachment,
  bytes: Uint8Array,
  subtleOverride?: Pick<SubtleCrypto, 'digest'> | null
): Promise<void> {
  if (bytes.byteLength !== entry.size) {
    throw new TakeAuditionError('integrity_mismatch', 'Audition bytes did not match expected file size.');
  }
  if (!SHA256_HEX_RE.test(entry.sha256)) {
    throw new TakeAuditionError('integrity_mismatch', 'Missing expected SHA-256 hash.');
  }
  const subtle = subtleOverride !== undefined ? subtleOverride : globalThis.crypto?.subtle;
  if (!subtle || typeof subtle.digest !== 'function') {
    throw new TakeAuditionError('integrity_mismatch', 'WebCrypto SHA-256 is unavailable.');
  }
  const owned = new Uint8Array(new ArrayBuffer(bytes.byteLength));
  owned.set(bytes);
  const digestBuf = await subtle.digest('SHA-256', owned);
  const actual = hexFromBytes(new Uint8Array(digestBuf));
  if (actual !== entry.sha256) {
    throw new TakeAuditionError('integrity_mismatch', 'Audition bytes did not match expected SHA-256.');
  }
}

async function fetchBoundedWavBytes(
  entry: TakeAttachment,
  signal: AbortSignal,
  fetchFn: typeof fetch,
  timeoutMs: number
): Promise<Uint8Array> {
  const controller = new AbortController();
  let timedOut = false;
  const onParentAbort = () => controller.abort();
  signal.addEventListener('abort', onParentAbort, { once: true });
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, timeoutMs);

  try {
    signal.throwIfAborted();
    const url = resolveApiUrl(`/api/v1/attachments/${encodeURIComponent(entry.id)}/content`);
    const resp = await fetchFn(url, {
      method: 'GET',
      headers: sameOriginAuthHeaders(url),
      credentials: 'same-origin',
      cache: 'no-store',
      redirect: 'error',
      signal: controller.signal
    });
    if (resp.status !== 200) {
      throw new TakeAuditionError('http_error', `Expected HTTP 200, got ${resp.status}`);
    }
    const maxAllowed = Math.min(MAX_AUDITION_INPUT_BYTES, entry.size);
    const contentLengthHeader = resp.headers?.get('content-length');
    if (contentLengthHeader !== null && contentLengthHeader !== undefined) {
      const parsedLength = Number(contentLengthHeader);
      if (!Number.isInteger(parsedLength) || parsedLength !== entry.size || parsedLength > MAX_AUDITION_INPUT_BYTES) {
        throw new TakeAuditionError('integrity_mismatch', 'WAV content length mismatch.');
      }
    }
    if (resp.body && typeof resp.body.getReader === 'function') {
      const reader = resp.body.getReader();
      const onStreamAbort = () => {
        void reader.cancel().catch(() => {});
      };
      controller.signal.addEventListener('abort', onStreamAbort, { once: true });
      const chunks: Uint8Array[] = [];
      let total = 0;
      try {
        while (true) {
          if (controller.signal.aborted) {
            await reader.cancel().catch(() => {});
            throw new DOMException('Aborted', 'AbortError');
          }
          const { done, value } = await reader.read();
          if (done) {
            if (controller.signal.aborted) {
              throw new DOMException('Aborted', 'AbortError');
            }
            break;
          }
          if (!value || value.byteLength === 0) continue;
          total += value.byteLength;
          if (total > maxAllowed) {
            await reader.cancel().catch(() => {});
            throw new TakeAuditionError(
              total > MAX_AUDITION_INPUT_BYTES ? 'file_too_large' : 'integrity_mismatch',
              'WAV exceeded expected byte length.'
            );
          }
          chunks.push(value);
        }
      } finally {
        controller.signal.removeEventListener('abort', onStreamAbort);
        reader.releaseLock();
      }
      const merged = new Uint8Array(total);
      let offset = 0;
      for (const chunk of chunks) {
        merged.set(chunk, offset);
        offset += chunk.byteLength;
      }
      return merged;
    }
    const buf = await resp.arrayBuffer();
    if (buf.byteLength > MAX_AUDITION_INPUT_BYTES) {
      throw new TakeAuditionError('file_too_large', 'WAV exceeds maximum audition size.');
    }
    return new Uint8Array(buf);
  } catch (err) {
    if (timedOut && !signal.aborted) {
      throw new TakeAuditionError('http_error', 'Audition fetch timed out.');
    }
    throw err;
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', onParentAbort);
  }
}

function defaultCreateAudioContext(): AuditionAudioContextLike {
  const Ctor = (globalThis as unknown as {
    AudioContext?: new () => AuditionAudioContextLike;
    webkitAudioContext?: new () => AuditionAudioContextLike;
  }).AudioContext ?? (globalThis as unknown as {
    webkitAudioContext?: new () => AuditionAudioContextLike;
  }).webkitAudioContext;
  if (!Ctor) {
    throw new Error('AudioContext is unavailable.');
  }
  return new Ctor();
}

const FORMAT_DEMOTION_REASONS = new Set<WavRejectReason>([
  'file_too_large',
  'invalid_header',
  'unsupported_format',
  'unsupported_channels',
  'unsupported_sample_rate',
  'unsupported_bit_depth',
  'misaligned_data',
  'truncated_data',
  'duration_exceeded',
  'memory_cap_exceeded'
]);

export function createTakeAuditionController(
  opts: TakeAuditionControllerOptions = {}
): TakeAuditionController {
  const fetchFn = !opts.fetchFn || opts.fetchFn === globalThis.fetch ? defaultFetch : opts.fetchFn;
  const timeoutMs = opts.timeoutMs ?? AUDITION_FETCH_TIMEOUT_MS;
  const fetchBytes = opts.fetchBytes ?? ((entry, signal) => fetchBoundedWavBytes(entry, signal, fetchFn, timeoutMs));
  const createCtx = opts.createAudioContext ?? defaultCreateAudioContext;
  const cache = new AuditionBufferCache<CachedPlaybackSlot>(
    MAX_AUDITION_CACHE_SLOTS,
    MAX_AUDITION_FLOAT_BYTES,
    (_key, slot) => {
      slot.audioBuffer.release?.();
    }
  );

  let audioCtx: AuditionAudioContextLike | null = null;
  let gainNode: AuditionGainNodeLike | null = null;
  let activeSource: AuditionSourceNodeLike | null = null;
  let activeAbort: AbortController | null = null;
  let playToken = 0;
  let disposed = false;
  let status: TakeAuditionStatus = { state: 'idle', message: '' };

  function setStatus(next: TakeAuditionStatus): TakeAuditionStatus {
    status = next;
    opts.onStatus?.(next);
    return next;
  }

  function stopActivePlayback(resetToIdle = false): void {
    if (activeAbort) {
      activeAbort.abort();
      activeAbort = null;
    }
    if (activeSource) {
      activeSource.onended = null;
      try {
        activeSource.stop();
      } catch {}
      try {
        activeSource.disconnect?.();
      } catch {}
      activeSource = null;
    }
    if (resetToIdle) {
      setStatus({ state: 'idle', message: '' });
    }
  }

  function ensureContext(): { ctx: AuditionAudioContextLike; gain: AuditionGainNodeLike } {
    if (!audioCtx) {
      audioCtx = createCtx();
      gainNode = audioCtx.createGain();
      gainNode.gain.value = AUDITION_MONITOR_GAIN;
      gainNode.connect(audioCtx.destination);
    }
    return { ctx: audioCtx, gain: gainNode! };
  }

  // Decodes directly into a single cached Web Audio buffer (zero duplicate Float32Array copy on play).
  async function loadCachedSlot(entry: TakeAttachment, signal: AbortSignal): Promise<CachedPlaybackSlot> {
    const key = `${entry.id}:${entry.sha256}`;
    const cached = cache.get(key);
    if (cached) return cached;

    const bytes = await fetchBytes(entry, signal);
    signal.throwIfAborted();
    await verifyEntryBytesIntegrity(entry, bytes, opts.subtle);
    signal.throwIfAborted();

    const inspection = inspectCanonicalWav(bytes);
    cache.prepareForAllocation(inspection.floatBytes, key);
    opts.onBeforeDecodeAllocate?.(inspection, cache.stats());

    const { ctx } = ensureContext();
    const audioBuffer = ctx.createBuffer(inspection.channels, inspection.frameCount, inspection.sampleRate);
    const channelArrays: Float32Array[] = [];
    for (let ch = 0; ch < inspection.channels; ch++) {
      channelArrays.push(audioBuffer.getChannelData(ch));
    }
    decodeCanonicalWavInto(bytes, channelArrays, inspection);

    const slot: CachedPlaybackSlot = {
      audioBuffer,
      inspection,
      floatBytes: inspection.floatBytes
    };
    cache.set(key, slot);
    return slot;
  }

  async function startPlayback(
    entry: TakeAttachment,
    slot: CachedPlaybackSlot,
    token: number,
    mode: 'window' | 'full',
    offsetSec: number,
    durationSec?: number
  ): Promise<TakeAuditionStatus> {
    if (disposed || token !== playToken) {
      return status;
    }
    if (opts.isEntryCurrent && !opts.isEntryCurrent(entry.id)) {
      return status;
    }
    const { ctx, gain } = ensureContext();
    if (ctx.state === 'suspended' && typeof ctx.resume === 'function') {
      await ctx.resume();
    }
    if (disposed || token !== playToken) {
      return status;
    }
    if (opts.isEntryCurrent && !opts.isEntryCurrent(entry.id)) {
      return status;
    }

    gain.gain.value = AUDITION_MONITOR_GAIN;
    const source = ctx.createBufferSource();
    source.buffer = slot.audioBuffer;
    source.connect(gain);
    activeSource = source;

    source.onended = () => {
      if (activeSource === source) {
        activeSource = null;
        if (token === playToken && !disposed) {
          setStatus({ state: 'idle', message: '' });
        }
      }
    };

    if (durationSec !== undefined) {
      source.start(0, offsetSec, durationSec);
      const startLabel = Math.round(offsetSec * 1000);
      const endLabel = Math.round((offsetSec + durationSec) * 1000);
      return setStatus({
        state: 'playing',
        mode,
        entryId: entry.id,
        message: `Playing ${startLabel}–${endLabel} ms`
      });
    }

    source.start(0, 0);
    return setStatus({
      state: 'playing',
      mode,
      entryId: entry.id,
      message: 'Playing full file'
    });
  }

  return {
    async playWindow(entry: TakeAttachment, startMs: number, endMs: number): Promise<TakeAuditionStatus> {
      const token = ++playToken;
      stopActivePlayback(false);
      if (disposed) return status;

      const win = normalizeAuditionWindow(startMs, endMs);
      if (!win) {
        return setStatus({ state: 'unavailable', entryId: entry.id, message: 'Set To greater than From' });
      }
      if (!isEligibleWavCandidate(entry)) {
        return setStatus({ state: 'unavailable', entryId: entry.id, message: 'Audition unavailable' });
      }

      const abort = new AbortController();
      activeAbort = abort;
      setStatus({ state: 'loading', mode: 'window', entryId: entry.id, message: 'Loading WAV…' });

      try {
        const slot = await loadCachedSlot(entry, abort.signal);
        if (disposed || token !== playToken) return status;
        if (opts.isEntryCurrent && !opts.isEntryCurrent(entry.id)) return status;

        if (win.startMs >= slot.inspection.durationMs) {
          stopActivePlayback(false);
          return setStatus({ state: 'shorter', entryId: entry.id, message: 'Shorter than window' });
        }
        const clippedEndMs = Math.min(win.endMs, slot.inspection.durationMs);
        const offsetSec = win.startMs / 1000;
        const durationSec = (clippedEndMs - win.startMs) / 1000;
        if (durationSec <= 0) {
          stopActivePlayback(false);
          return setStatus({ state: 'shorter', entryId: entry.id, message: 'Shorter than window' });
        }
        return await startPlayback(entry, slot, token, 'window', offsetSec, durationSec);
      } catch (err) {
        if (disposed || token !== playToken || (err instanceof Error && err.name === 'AbortError')) {
          return status;
        }
        if (err instanceof TakeAuditionError && FORMAT_DEMOTION_REASONS.has(err.reason)) {
          opts.onCandidateInvalid?.(entry.id, err.reason);
        }
        stopActivePlayback(false);
        return setStatus({ state: 'unavailable', entryId: entry.id, message: 'Audition unavailable' });
      }
    },

    async playFull(entry: TakeAttachment): Promise<TakeAuditionStatus> {
      const token = ++playToken;
      stopActivePlayback(false);
      if (disposed) return status;

      if (!isEligibleWavCandidate(entry)) {
        return setStatus({ state: 'unavailable', entryId: entry.id, message: 'Audition unavailable' });
      }

      const abort = new AbortController();
      activeAbort = abort;
      setStatus({ state: 'loading', mode: 'full', entryId: entry.id, message: 'Loading WAV…' });

      try {
        const slot = await loadCachedSlot(entry, abort.signal);
        if (disposed || token !== playToken) return status;
        if (opts.isEntryCurrent && !opts.isEntryCurrent(entry.id)) return status;
        return await startPlayback(entry, slot, token, 'full', 0);
      } catch (err) {
        if (disposed || token !== playToken || (err instanceof Error && err.name === 'AbortError')) {
          return status;
        }
        if (err instanceof TakeAuditionError && FORMAT_DEMOTION_REASONS.has(err.reason)) {
          opts.onCandidateInvalid?.(entry.id, err.reason);
        }
        stopActivePlayback(false);
        return setStatus({ state: 'unavailable', entryId: entry.id, message: 'Audition unavailable' });
      }
    },

    stop() {
      playToken++;
      stopActivePlayback(true);
    },

    clearCache() {
      playToken++;
      stopActivePlayback(true);
      cache.clear();
    },

    dispose() {
      disposed = true;
      playToken++;
      stopActivePlayback(false);
      cache.clear();
      try {
        gainNode?.disconnect?.();
      } catch {}
      gainNode = null;
      if (audioCtx) {
        const ctx = audioCtx;
        audioCtx = null;
        void ctx.close().catch(() => {});
      }
      status = { state: 'idle', message: '' };
    },

    getStatus() {
      return status;
    },

    getCacheStats() {
      return cache.stats();
    }
  };
}
