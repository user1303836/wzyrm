<script lang="ts">
  import { onMount, untrack, type Snippet } from 'svelte';
  import { resolveAssetUrl } from '../lib/api';
  import { exclusiveVideo, pauseActiveMedia, videoFullscreen } from '../lib/mediaPlayback';
  import { formatDurationPrecise as time } from '../lib/format';
  import { regionAttachment, type MediaPiece, type Region } from '../lib/pieces';
  import type { Attachment } from '../lib/types';
  import {
    adjustTrim, clipRange, DEFAULT_FPS, estimateFpsFromDelta, frameStepMs, handleBounds, markClip, playbackMs,
    resolveVideoFps, sliderKeyMs, stepVideoFrameSeconds, timelineMs, timelinePercent, videoDurationMs,
    type TrimHandle
  } from '../lib/videoTimeline';
  import Icon from './Icon.svelte';
  import MediaToolsPrompt from './MediaToolsPrompt.svelte';

  let {
    att, initial, initialTimestampMs, src, corsMode, trimming = $bindable(), stage, clipActions, onReady, onError, onNotice
  }: {
    att: Attachment;
    initial?: MediaPiece;
    initialTimestampMs?: number;
    src: string;
    corsMode?: 'anonymous';
    trimming: boolean;
    stage: Snippet<[Snippet]>;
    clipActions: Snippet<[Attachment | null, Region]>;
    onReady: (node: HTMLVideoElement) => void;
    onError: () => void;
    onNotice: (message: string) => void;
  } = $props();

  let player: HTMLDivElement;
  let prompt: ReturnType<typeof MediaToolsPrompt>;
  export function showMediaTools() { prompt.show(); }
  let video: HTMLVideoElement;
  let timeline: HTMLDivElement;
  let seconds = $state(0);
  let current = $state(0);
  let playing = $state(false);
  let buffering = $state(false);
  let loop = $state(false);
  let muted = $state(false);
  let volume = $state(1);
  let fullscreen = $state(false);
  let fullscreenAction = $state<ReturnType<typeof videoFullscreen>>();
  let selection = $state.raw<Region | null>(untrack(() => initial?.derived_kind === 'video_clip' ? initial : null));
  let hover = $state<number | null>(null);
  let spriteFailed = $state(false);
  let measuredFps = $state<number | null>(null);
  let drag = $state.raw<{
    id: number; handle?: TrimHandle; rect: DOMRect; x: number;
    range: Region; time: number; resume: boolean;
  }>();

  let lastFrameMediaTime: number | null = null;
  let lastPresentedFrames: number | null = null;
  let minFrameDelta = Infinity;
  let stepCheckFrame = 0;
  let pendingStep: {
    targetSec: number;
    direction: -1 | 1;
    fromMediaTime: number | null;
    retries: number;
  } | null = null;

  const sprite = $derived(resolveAssetUrl(att.sprite_url));
  const frames = $derived(att.sprite_frames ?? 0);
  const duration = $derived(videoDurationMs(seconds, att.duration_ms));
  const range = $derived(clipRange(duration, selection));
  const bounds = $derived(trimming ? range : clipRange(duration));
  const changed = $derived(range.start_ms > 0 || range.end_ms < duration);
  const clip = $derived(trimming && changed && !drag && !att.source_offline ? regionAttachment(att, range) : null);
  const length = $derived(range.end_ms - range.start_ms);
  const knownFps = $derived(resolveVideoFps(att.metadata, measuredFps));
  const effectiveFps = $derived(knownFps ?? DEFAULT_FPS);

  function cancelStepCheck() {
    if (stepCheckFrame) {
      cancelAnimationFrame(stepCheckFrame);
      stepCheckFrame = 0;
    }
  }

  function clearPendingStep() {
    cancelStepCheck();
    pendingStep = null;
  }

  function recordFrameDelta(deltaSec: number) {
    if (!(deltaSec > 0.001 && deltaSec <= 1)) return;
    if (deltaSec < minFrameDelta) {
      minFrameDelta = deltaSec;
      const estimated = estimateFpsFromDelta(minFrameDelta);
      if (estimated) measuredFps = estimated;
    }
  }

  onMount(() => {
    const node = video;
    fullscreenAction = videoFullscreen(player, node);
    pauseActiveMedia(node);
    let rvfcId: number | undefined;
    const observeFrame = (_now: number, meta: VideoFrameCallbackMetadata) => {
      if (!node.paused && lastFrameMediaTime !== null && lastPresentedFrames !== null &&
          meta.presentedFrames === lastPresentedFrames + 1) {
        const dt = meta.mediaTime - lastFrameMediaTime;
        if (dt > 0.001 && dt <= 1) recordFrameDelta(dt);
      }
      lastFrameMediaTime = meta.mediaTime;
      lastPresentedFrames = meta.presentedFrames;
      if (pendingStep) {
        const moved = pendingStep.fromMediaTime === null || Math.abs(meta.mediaTime - pendingStep.fromMediaTime) > 1e-4;
        if (moved) {
          if (!knownFps && pendingStep.fromMediaTime !== null) {
            const dt = Math.abs(meta.mediaTime - pendingStep.fromMediaTime);
            if (dt > 0.001 && dt <= 1) {
              const estimated = estimateFpsFromDelta(dt);
              if (estimated) measuredFps = estimated;
            }
          }
          clearPendingStep();
        }
      }
      if (typeof node.requestVideoFrameCallback === 'function') {
        rvfcId = node.requestVideoFrameCallback(observeFrame);
      }
    };
    if (typeof node.requestVideoFrameCallback === 'function') {
      rvfcId = node.requestVideoFrameCallback(observeFrame);
    }
    return () => {
      clearPendingStep();
      if (rvfcId !== undefined && typeof node.cancelVideoFrameCallback === 'function') {
        node.cancelVideoFrameCallback(rvfcId);
      }
      node.pause();
    };
  });

  $effect(() => {
    if (!playing || buffering) return;
    function update() {
      if (video.paused) return;
      syncTime();
      frame = requestAnimationFrame(update);
    }
    let frame = requestAnimationFrame(update);
    return () => cancelAnimationFrame(frame);
  });

  $effect(() => {
    const active = trimming;
    untrack(() => {
      if (active) prompt.show();
      if (drag) cancelDrag();
      hover = null;
      if (active && duration && (current < range.start_ms || current > range.end_ms)) seek(range.start_ms);
    });
  });

  function load() {
    clearPendingStep();
    seconds = video.duration;
    if (initial) {
      video.pause();
      seek(initial.derived_kind === 'video_frame' ? initial.timestamp_ms : range.start_ms);
    } else if (initialTimestampMs != null) {
      seek(initialTimestampMs);
    }
  }

  function syncTime() {
    if (!duration || drag) return;
    const at = Math.round(video.currentTime * 1000);
    const previewing = trimming && !video.paused;
    current = playbackMs(at, bounds, previewing);
    if (previewing && current !== at && !video.seeking) video.currentTime = current / 1000;
  }

  function seek(ms: number) {
    clearPendingStep();
    current = playbackMs(ms, bounds, false);
    if (Math.round(video.currentTime * 1000) !== current) video.currentTime = current / 1000;
  }

  function seekBoundsSec() {
    const durationSec = Number.isFinite(video.duration) && video.duration > 0 ? video.duration : duration / 1000;
    const minSec = bounds.start_ms / 1000;
    const maxSec = Math.min(durationSec, bounds.end_ms / 1000);
    return { minSec, maxSec, durationSec };
  }

  function seekSeconds(sec: number) {
    const { minSec, maxSec } = seekBoundsSec();
    const clamped = Math.max(minSec, Math.min(maxSec, sec));
    current = playbackMs(Math.round(clamped * 1000), bounds, false);
    if (Math.abs(video.currentTime - clamped) > 1e-6) video.currentTime = clamped;
  }

  function nudgePendingStep() {
    const step = pendingStep;
    if (!step || !video.paused || video.seeking) return;
    if (step.retries >= 6) {
      clearPendingStep();
      return;
    }
    const { minSec, maxSec } = seekBoundsSec();
    const hitEdge = step.direction > 0 ? step.targetSec >= maxSec - 1e-4 : step.targetSec <= minSec + 1e-4;
    if (hitEdge) {
      clearPendingStep();
      return;
    }
    const increment = knownFps ? Math.max(0.002, 0.35 / effectiveFps) : 1 / effectiveFps;
    const nextSec = Math.max(minSec, Math.min(maxSec, step.targetSec + step.direction * increment));
    if (Math.abs(nextSec - step.targetSec) < 1e-6) {
      clearPendingStep();
      return;
    }
    cancelStepCheck();
    step.targetSec = nextSec;
    step.retries++;
    seekSeconds(nextSec);
  }

  function onVideoSeeked() {
    syncTime();
    const step = pendingStep;
    if (!step || !video.paused) return;
    if (typeof video.requestVideoFrameCallback !== 'function') {
      clearPendingStep();
      return;
    }
    if (step.fromMediaTime !== null && lastFrameMediaTime !== null &&
        Math.abs(lastFrameMediaTime - step.fromMediaTime) > 1e-4) {
      clearPendingStep();
      return;
    }
    // Wait two paint frames so rVFC fires for any newly presented frame before deciding the frame did not change.
    cancelStepCheck();
    stepCheckFrame = requestAnimationFrame(() => {
      stepCheckFrame = requestAnimationFrame(() => {
        stepCheckFrame = 0;
        if (pendingStep === step && !video.seeking && video.paused) nudgePendingStep();
      });
    });
  }

  function stepFrame(direction: -1 | 1) {
    if (!duration || !video.paused) return;
    const limits = seekBoundsSec();
    const frameDur = 1 / effectiveFps;
    const useLastFrame = !pendingStep && !video.seeking && lastFrameMediaTime !== null &&
      Math.abs(video.currentTime - lastFrameMediaTime) < frameDur * 1.5;
    const baseSec = pendingStep ? pendingStep.targetSec : (useLastFrame ? lastFrameMediaTime! : video.currentTime);
    const nextSec = stepVideoFrameSeconds(baseSec, direction, effectiveFps, limits);
    if (Math.abs(nextSec - baseSec) < 1e-6 && !pendingStep) return;
    cancelStepCheck();
    pendingStep = {
      targetSec: nextSec,
      direction,
      fromMediaTime: pendingStep ? pendingStep.fromMediaTime : lastFrameMediaTime,
      retries: 0
    };
    seekSeconds(nextSec);
  }

  function play() {
    clearPendingStep();
    if (video.ended || (trimming && current >= range.end_ms)) seek(bounds.start_ms);
    void video.play().catch((err) => {
      if (err.name !== 'AbortError') onNotice('Could not play this video.');
    });
  }

  function togglePlay() {
    if (video.paused) play();
    else video.pause();
  }

  function setVolume(value: number) {
    muted = value === 0;
    if (value > 0) volume = value;
  }

  export async function toggleFullscreen() {
    try {
      await fullscreenAction?.();
    } catch {
      onNotice('Fullscreen is unavailable.');
    }
  }

  function cut(handle: TrimHandle, selection: Region) {
    return handle === 'end' ? selection.end_ms : selection.start_ms;
  }

  function edit(handle: TrimHandle, next: Region) {
    if (!video.paused) video.pause();
    selection = next;
    seek(cut(handle, next));
  }

  function beginDrag(e: PointerEvent) {
    if (!duration || e.button !== 0 || !e.isPrimary || drag) return;
    const target = e.target as HTMLElement;
    e.preventDefault();
    target.focus({ preventScroll: true });
    timeline.setPointerCapture(e.pointerId);
    const handle = target.dataset.handle as TrimHandle | undefined;
    drag = {
      id: e.pointerId, handle, rect: timeline.getBoundingClientRect(), x: e.clientX,
      range, time: current, resume: !handle && !video.paused
    };
    video.pause();
    move(e);
  }

  function move(e: PointerEvent) {
    if (!duration) return;
    if (!drag) {
      const handle = (e.target as HTMLElement).dataset.handle as TrimHandle | undefined;
      hover = handle ? cut(handle, range) : timelineMs(e.clientX, timeline.getBoundingClientRect(), duration);
      return;
    }
    if (drag.id !== e.pointerId) return;
    const { handle, rect } = drag;
    if (handle) {
      // Measure from the initial grab point so a wide grip never jumps under the pointer.
      const delta = (e.clientX - drag.x) / rect.width * duration;
      const at = cut(handle, drag.range) + delta;
      edit(handle, adjustTrim(drag.range, handle, at, duration));
    } else {
      seek(timelineMs(e.clientX, rect, duration));
    }
    hover = current;
  }

  function cancelDrag() {
    if (!drag) return;
    selection = drag.range;
    seek(drag.time);
    if (timeline.hasPointerCapture(drag.id)) timeline.releasePointerCapture(drag.id);
    drag = undefined;
    hover = null;
  }

  function endDrag(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    if (e.type !== 'pointerup') return cancelDrag();
    move(e);
    const resume = drag.resume;
    drag = undefined;
    hover = null;
    if (resume) play();
  }

  export function handleKey(e: KeyboardEvent) {
    const key = e.key.toLowerCase();
    if (drag) return key !== 'tab';
    const at = Math.round(video.currentTime * 1000);
    if (key === ' ') {
      if (!e.repeat) togglePlay();
    } else if (key === 'm') {
      if (!e.repeat) muted = !muted;
    } else if (!duration) return false;
    else if (key === 'i' || key === 'o') {
      trimming = true;
      selection = markClip(range, key, at, duration);
      seek(key === 'i' ? range.start_ms : range.end_ms);
    } else if (key === ',' || key === '.') {
      if (video.paused) stepFrame(key === ',' ? -1 : 1);
    } else if (key === 'j' || key === 'l') {
      seek(at + (key === 'j' ? -5000 : 5000));
    } else {
      const target = e.target as HTMLElement;
      if (target instanceof HTMLInputElement) return false;
      if (!trimming && !fullscreen && !timeline.contains(target) && !e.shiftKey) return false;
      const handle = target.dataset.handle as TrimHandle | undefined;
      const limits = handle ? handleBounds(range, handle, duration) : bounds;
      const next = sliderKeyMs(e.key, e.shiftKey, handle ? cut(handle, range) : at, limits, frameStepMs(effectiveFps));
      if (next === null) return false;
      if (handle) {
        edit(handle, adjustTrim(range, handle, next, duration));
      } else seek(next);
    }
    return true;
  }
</script>

<svelte:document onfullscreenchange={() => fullscreen = document.fullscreenElement === player} />

{#snippet picture()}
  <button type="button" class="picture" data-lightbox-slide tabindex="-1" aria-label="Toggle video playback" onclick={togglePlay}>
    <!-- svelte-ignore a11y_media_has_caption -->
    <video bind:this={video} use:exclusiveVideo crossorigin={corsMode} {src} poster={resolveAssetUrl(att.thumb_url) || undefined}
      playsinline autoplay={!initial} loop={loop && !trimming} bind:volume bind:muted
      onloadedmetadata={load} ondurationchange={() => seconds = video.duration}
      onloadeddata={() => onReady(video)} onerror={onError}
      onplay={() => playing = true} onpause={() => { playing = false; syncTime(); }}
      onwaiting={() => buffering = true} onplaying={() => buffering = false}
      ontimeupdate={syncTime} onseeked={onVideoSeeked}
      onended={() => { if (trimming && !drag) play(); }}></video>
    {#if !playing && !trimming && !drag}
      <span class="paused"><Icon name="play" size={22} /></span>
    {/if}
  </button>
{/snippet}

{#snippet handle(kind: TrimHandle, label: string)}
  {@const limits = handleBounds(range, kind, duration)}
  {@const value = cut(kind, range)}
  <div class="handle" data-handle={kind} role="slider" tabindex="0" aria-label={label}
    aria-valuemin={limits.start_ms} aria-valuemax={limits.end_ms} aria-valuenow={value}
    aria-valuetext={value / 1000 + ' seconds'}></div>
{/snippet}

<div class="player" bind:this={player} data-wzyrm-part="video-player">
  {@render stage(picture)}
  <footer class:trimming aria-label="Video tools">
    <div class="transport">
      <button type="button" class="play" aria-label={playing ? 'Pause' : 'Play'} title={playing ? 'Pause (Space)' : 'Play (Space)'}
        onclick={togglePlay}>
        <Icon name={playing ? 'pause' : 'play'} size={18} />
      </button>
      <span class="time">{time(current)} <span>/ {time(duration)}</span></span>
    </div>

    <div class="timeline" bind:this={timeline} role="group" aria-label="Video timeline"
      style:--start={timelinePercent(range.start_ms, duration) + '%'}
      style:--end={timelinePercent(range.end_ms, duration) + '%'}
      style:--position={timelinePercent(current, duration) + '%'}
      onpointerdown={beginDrag} onpointermove={move} onpointerup={endDrag}
      onpointerleave={() => { if (!drag) hover = null; }} onpointercancel={endDrag} onlostpointercapture={endDrag}>
      <div class="track">
        {#if sprite && frames > 0 && !spriteFailed}
          {#each Array(frames) as _, i}
            <span class="tile">
              <img src={sprite} alt="" draggable="false" onerror={() => spriteFailed = true}
                style:width={frames * 100 + '%'} style:left={-i * 100 + '%'}
                style:object-position={(i + 0.5) / frames * 100 + '% center'} />
            </span>
          {/each}
        {/if}
      </div>
      <div class="scrub" role="slider" tabindex="0" aria-label="Seek video"
        aria-valuemin={bounds.start_ms} aria-valuemax={bounds.end_ms}
        aria-valuenow={current} aria-valuetext={time(current)}></div>
      {#if trimming}
        <div class="selection"></div>
        {@render handle('start', 'Clip start')}
        {#if changed}{@render handle('move', 'Move clip')}{/if}
        {@render handle('end', 'Clip end')}
      {/if}
      <span class="playhead"></span>
      {#if hover !== null}
        <span class="preview" style:--hover={timelinePercent(hover, duration) + '%'}
          style:--digits={time(duration).length + 2 + 'ch'}>{time(hover)}{String(hover % 100).padStart(2, '0')}</span>
      {/if}
    </div>

    <div class="sound">
      <button type="button" aria-label={muted ? 'Unmute' : 'Mute'} title={muted ? 'Unmute (M)' : 'Mute (M)'}
        onclick={() => muted = !muted}>
        <Icon name={muted ? 'volume-off' : 'volume'} />
      </button>
      <input type="range" aria-label="Volume" min="0" max="1" step="0.01" value={muted ? 0 : volume}
        oninput={(e) => setVolume(e.currentTarget.valueAsNumber)} />
      <button type="button" aria-label="Loop" aria-pressed={trimming || loop} disabled={trimming}
        title={trimming ? 'Trim preview loops automatically' : 'Loop'} onclick={() => loop = !loop}>
        <Icon name="repeat" />
      </button>
      {#if fullscreenAction}
        <button type="button" aria-label={fullscreen ? 'Exit fullscreen' : 'Fullscreen'}
          title={fullscreen ? 'Exit fullscreen' : 'Fullscreen'} onclick={toggleFullscreen}>
          <Icon name={fullscreen ? 'exit-fullscreen' : 'fullscreen'} />
        </button>
      {/if}
    </div>

    {#if trimming}
      <div class="tools">
        <span class="time" data-range data-start-ms={range.start_ms} data-end-ms={range.end_ms}>
          {time(range.start_ms)} – {time(range.end_ms)} <span>· {length < 60000 ? (length / 1000).toFixed(1) + 's' : time(length)}</span>
        </span>
        <button type="button" class="reset" disabled={!changed || !!drag} onclick={(e) => {
          const fromReset = document.activeElement === e.currentTarget;
          edit('start', clipRange(duration));
          if (fromReset) timeline?.querySelector<HTMLElement>('[data-handle="start"]')?.focus({ preventScroll: true });
        }}>Reset</button>
        {@render clipActions(clip, range)}
      </div>
    {/if}
  </footer>
  <MediaToolsPrompt bind:this={prompt} foreground
    missingPreview={!att.source_offline && (!att.thumb_url || !sprite || !frames || spriteFailed)} />
</div>

<style>
  .player { display: flex; flex-direction: column; flex: 1; min-width: 0; min-height: 0; background: var(--bg-media); user-select: none; overscroll-behavior: none; }
  .picture { display: grid; place-items: center; position: relative; cursor: pointer; touch-action: none; }
  video { max-width: 100cqw; max-height: 100cqh; }
  .player:fullscreen video { width: 100cqw; height: 100cqh; object-fit: contain; }
  .paused { display: grid; place-items: center; position: absolute; width: 44px; height: 44px; padding-left: 2px; border-radius: 50%; color: var(--crop-line); background: var(--crop-mask); pointer-events: none; }

  footer, .transport, .sound, .tools { display: flex; align-items: center; }
  footer { flex: none; gap: 12px; padding: 12px 16px; background: var(--bg-elevated); overscroll-behavior: none; touch-action: none; }
  .trimming { flex-wrap: wrap; padding-block: 16px 10px; }
  .transport { gap: 10px; }
  .sound { gap: 2px; }
  .tools { margin-left: auto; gap: 4px; flex-wrap: wrap; justify-content: center; }
  .time, .preview { white-space: nowrap; font: 11.5px var(--font-mono); font-variant-numeric: tabular-nums; }
  .time span { color: var(--ink-secondary); }
  .tools .time { margin-right: 6px; }
  footer button { display: grid; place-items: center; width: 30px; height: 30px; border-radius: var(--radius-control); color: var(--ink-secondary); cursor: pointer; }
  .play { width: 32px; height: 32px; color: var(--ink-primary); border-radius: 50%; background: var(--bg-subtle); }
  footer button:enabled:hover { color: var(--ink-primary); background: var(--bg-selected); }
  footer button[aria-pressed="true"] { color: var(--accent); background: var(--accent-soft); }
  footer button:disabled { cursor: default; }
  .reset { width: auto; padding-inline: 8px; }
  .reset:disabled { opacity: .55; }
  input { width: 68px; height: 28px; margin-right: 6px; cursor: pointer; touch-action: pan-x; }
  @media (forced-colors: none) {
    input { appearance: none; }
    input::-webkit-slider-runnable-track { height: 3px; border-radius: 2px; background: var(--ink-muted); }
    input::-moz-range-track { height: 3px; border-radius: 2px; background: var(--ink-muted); }
    input::-webkit-slider-thumb {
      appearance: none; margin-top: -4px; width: 11px; height: 11px; border-radius: 50%;
      background: var(--ink-primary); outline: 1px solid var(--bg-elevated);
    }
    input::-moz-range-thumb {
      border: 0; width: 11px; height: 11px; border-radius: 50%;
      background: var(--ink-primary); outline: 1px solid var(--bg-elevated);
    }
  }
  :focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }

  .timeline {
    --grip: 20px;
    position: relative;
    flex: 1;
    height: 26px;
    margin-inline: 6px;
    touch-action: none;
    cursor: pointer;
  }
  .trimming .timeline { order: -1; flex: 1 0 calc(100% - 2 * var(--grip)); margin-inline: var(--grip); height: 44px; }
  .track, .scrub { position: absolute; inset: 0; border-radius: 4px; }
  .track { display: flex; overflow: hidden; isolation: isolate; background: var(--bg-selected); pointer-events: none; }
  .tile { flex: 1; min-width: 0; overflow: hidden; }
  .tile img { position: relative; max-width: none; height: 100%; object-fit: cover; }
  .track::after, .trimming .track::before { content: ''; position: absolute; inset: 0 0 0 var(--position); background: var(--crop-mask); z-index: 1; }
  .trimming .track::before { inset: 0 calc(100% - var(--start)) 0 0; }
  .trimming .track::after { left: var(--end); }
  .selection, [data-handle="move"] { position: absolute; left: var(--start); right: calc(100% - var(--end)); }
  .selection { inset-block: -2px; border-block: 3px solid var(--accent); pointer-events: none; }
  .handle { position: absolute; inset-block: -2px; display: grid; place-items: center; width: var(--grip); background: var(--accent); cursor: ew-resize; }
  [data-handle="start"], [data-handle="end"] { border-inline: 1px solid color-mix(in srgb, var(--accent-fg) 55%, transparent); }
  .handle::after { content: ''; width: 2px; height: 16px; border-radius: 2px; background: var(--accent-fg); }
  .handle:focus-visible { outline-color: var(--ink-primary); }
  [data-handle="start"] { right: calc(100% - var(--start)); border-radius: 6px 0 0 6px; }
  [data-handle="end"] { left: var(--end); border-radius: 0 6px 6px 0; }
  [data-handle="move"] { top: -9px; bottom: auto; height: 14px; width: auto; background: none; cursor: grab; }
  [data-handle="move"]:active { cursor: grabbing; }
  [data-handle="move"]::after { width: min(32px, 100%); height: 7px; border: 3px solid var(--accent); border-radius: 4px; }
  .playhead { position: absolute; inset-block: -4px; left: var(--position); width: 4px; transform: translateX(-50%); border: 1px solid var(--crop-outline); border-radius: 2px; background: var(--crop-line); pointer-events: none; }
  .preview {
    --bubble: min(100%, var(--digits) + 14px);
    position: absolute; bottom: calc(100% + 12px); width: var(--bubble);
    left: clamp(var(--bubble) / 2, var(--hover), 100% - var(--bubble) / 2); transform: translateX(-50%);
    padding-block: 4px; text-align: center; border-radius: var(--radius-control); pointer-events: none;
    color: var(--action-primary-ink); background: var(--action-primary-bg);
  }

  @media (pointer: coarse) {
    .timeline { --grip: 28px; height: 32px; }
    footer button { min-width: 36px; height: 38px; }
  }
  @media (max-width: 820px) {
    footer { padding-inline: 10px; column-gap: 6px; }
    .transport { gap: 6px; }
    .tools { gap: 2px; }
    input { width: 54px; margin-right: 2px; }
    .time { font-size: 11px; }
  }
  @media (max-width: 735px) {
    .trimming .sound { margin-left: auto; }
    .tools { flex: 1 0 100%; }
  }
  @media (max-width: 520px) {
    footer { flex-wrap: wrap; }
    .timeline { order: -1; flex-basis: 90%; margin-inline: 12px; }
    .sound { margin-left: auto; }
    .tools .time { flex-basis: 100%; text-align: center; margin: 0 0 3px; }
  }
  @media (max-width: 360px) {
    input { width: 34px; }
    .sound { gap: 0; }
  }
</style>
