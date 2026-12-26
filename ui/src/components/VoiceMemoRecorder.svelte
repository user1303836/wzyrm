<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import { prefersReducedMotion } from 'svelte/motion';
  import { devicePixelRatio } from 'svelte/reactivity/window';
  import { formatDuration } from '../lib/format';
  import { dismissLayer } from '../lib/layerStack';
  import { minMemoMs, recordVoiceMemo, slideToCancel, WaveHistory, type VoiceSession } from '../lib/voiceMemo';
  import Icon from './Icon.svelte';

  let {
    active = $bindable(false), showMic, attach, offline, disabled, onStart
  }: {
    active: boolean;
    showMic: boolean;
    attach: boolean;
    offline: boolean;
    disabled: boolean;
    onStart: () => (file?: File, preserve?: boolean) => void;
  } = $props();

  let controller: AbortController | undefined;
  let onFinish: ReturnType<typeof onStart>;
  let destroyed = false;
  let session = $state.raw<VoiceSession>();
  let hold = $state.raw<{ id: number; slide: ReturnType<typeof slideToCancel> }>();
  let progress = $state(0);
  const armed = $derived(progress === 1);
  let paused = $state(false);
  let finishing = $state(false);
  let seconds = $state(0);
  let canvas = $state<HTMLCanvasElement>();
  let mic = $state<HTMLButtonElement>();
  let cancelButton = $state<HTMLButtonElement>();
  let notice = $state('');
  let noticeTimer: ReturnType<typeof setTimeout>;
  let history: WaveHistory;
  let lastSample: number;

  function finish(file?: File, message = '', keep = false) {
    if (!controller) return;
    controller.abort();
    controller = undefined;
    session = undefined;
    if (hold && mic?.hasPointerCapture(hold.id)) mic.releasePointerCapture(hold.id);
    hold = undefined;
    if (!destroyed) active = false;
    if (!destroyed && message) {
      notice = message;
      noticeTimer = setTimeout(() => notice = '', message === 'Hold to record' ? 1800 : 4500);
    }
    onFinish(file, keep || destroyed);
  }

  function cancel() {
    const returnToMic = !hold && showMic;
    finish();
    if (returnToMic) void tick().then(() => mic?.focus({ preventScroll: true }));
  }

  export function preserve() {
    if (!controller || finishing) return;
    if (!session) return finish();
    finishing = true;
    session.preserve();
  }

  export async function start() {
    if (active || disabled) return;
    onFinish = onStart();
    active = true;
    progress = seconds = 0;
    paused = finishing = false;
    history = new WaveHistory(1024);
    lastSample = -1;
    clearTimeout(noticeTimer);
    notice = '';
    controller = new AbortController();
    const { signal } = controller;
    if (!hold) void tick().then(() => cancelButton?.focus({ preventScroll: true }));
    const memo = await recordVoiceMemo(signal, (file, keep) => finish(file, '', keep), message => finish(undefined, message));
    if (!signal.aborted) session = memo;
  }

  function startHold(event: PointerEvent & { currentTarget: HTMLButtonElement }) {
    if (active || disabled || !event.isPrimary || event.button !== 0) return;
    event.preventDefault();
    const button = event.currentTarget;
    button.setPointerCapture(event.pointerId);
    const width = button.parentElement!.clientWidth;
    hold = { id: event.pointerId, slide: slideToCancel(event.clientX, width) };
    void start();
    navigator.vibrate?.(12);
  }

  function release(event: PointerEvent) {
    if (!hold || event.pointerId !== hold.id || finishing) return;
    const action = hold.slide.release(event.clientX, session?.elapsed() ?? 0);
    if (action === 'send') send();
    else finish(undefined, action === 'hint' ? 'Hold to record' : '');
  }

  function lostPointer(event: PointerEvent) {
    if (hold?.id === event.pointerId) preserve();
  }

  function send() {
    if (!session || finishing) return;
    if (session.elapsed() < minMemoMs) return finish(undefined, 'Recording too short. Try again.');
    finishing = true;
    session.send();
  }

  function togglePause() {
    if (!session?.togglePause) return;
    try {
      paused = session.togglePause();
    } catch {
      preserve();
    }
  }

  $effect(() => {
    if (!active) return;
    function keydown(e: KeyboardEvent) {
      if (e.key !== 'Escape' || document.querySelector('dialog[open], [role="dialog"], [data-wzyrm-context-menu]')) return;
      // A pointer hold leaves focus elsewhere. Keyboard recordings belong to their own composer.
      if (!hold && (!(e.target instanceof Node) || !cancelButton?.closest('[data-wzyrm-part="composer"]')?.contains(e.target))) return;
      dismissLayer(e, [cancel]);
    }
    window.addEventListener('keydown', keydown, true);
    return () => window.removeEventListener('keydown', keydown, true);
  });

  onDestroy(() => {
    destroyed = true;
    clearTimeout(noticeTimer);
    preserve();
  });

  $effect(() => {
    if (!canvas || !session || finishing) return;
    const node = canvas;
    const ctx = node.getContext('2d');
    if (!ctx) return;
    const memo = session;
    const frozen = paused;
    const reduced = prefersReducedMotion.current;
    const scale = devicePixelRatio.current ?? 1;
    const snap = (value: number) => Math.round(value * scale) / scale;
    const token = armed ? '--wave-clip' : '--wave-played';
    const tokenFallback = armed ? '--status-danger' : '--ink-primary';
    let frame = 0;
    let width = 0;
    let height = 0;
    let ink = '';
    let idle = '';

    const draw = (refresh = false) => {
      const ms = memo.elapsed();
      seconds = Math.floor(ms / 1000);
      const sample = Math.floor(ms / 60);
      if (sample !== lastSample) {
        history.push(memo.level());
        lastSample = sample;
      } else if (reduced && !refresh) return;
      ctx.clearRect(0, 0, width, height);
      const offset = reduced ? 0 : (ms % 60) / 60 * 4;
      for (let i = 0, x = width - 2 - offset; x > -2; i++, x -= 4) {
        ctx.fillStyle = i < history.length ? ink : idle;
        const h = Math.max(2, history.fromRight(i) * height);
        const left = snap(x), top = snap((height - h) / 2);
        ctx.fillRect(left, top, snap(x + 2) - left, snap((height + h) / 2) - top);
      }
    };
    const refresh = () => {
      const style = getComputedStyle(node);
      ink = style.getPropertyValue(token).trim() || style.getPropertyValue(tokenFallback).trim();
      idle = style.getPropertyValue('--wave-idle').trim()
        || style.getPropertyValue('--wzyrm-wave-rest').trim()
        || style.getPropertyValue('--wave-rest').trim();
      const box = node.getBoundingClientRect();
      const w = Math.round(box.width * scale), h = Math.round(box.height * scale);
      if (node.width !== w) node.width = w;
      if (node.height !== h) node.height = h;
      width = w / scale;
      height = h / scale;
      ctx.setTransform(scale, 0, 0, scale, 0, 0);
      draw(true);
    };
    function animate() {
      draw();
      frame = requestAnimationFrame(animate);
    }

    const resize = new ResizeObserver(refresh);
    resize.observe(node);
    const theme = new MutationObserver(refresh);
    theme.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    window.addEventListener('wzyrm-theme-changed', refresh);
    refresh();
    if (!frozen) frame = requestAnimationFrame(animate);
    return () => {
      cancelAnimationFrame(frame);
      resize.disconnect();
      theme.disconnect();
      window.removeEventListener('wzyrm-theme-changed', refresh);
    };
  });
</script>

{#if notice}
  <div class="notice" role="status">{notice}</div>
{/if}
{#if active}
  <div class="meter" class:paused>
    <span class="sr-only" role="status">{!session ? 'Starting voice memo' : paused ? 'Recording paused' : 'Recording voice memo'}</span>
    <span class="dot" class:waiting={!session}></span>
    <span class="timer font-mono-meta">{formatDuration(seconds * 1000)}</span>
    {#if session}
      <canvas bind:this={canvas} aria-hidden="true"></canvas>
    {:else}
      <span class="starting">Starting…</span>
    {/if}
  </div>
  {#if hold}
    <div class="slide" class:armed style:--slide={progress}>
      {#if armed}
        <span role="status">Release to cancel</span>
      {:else}
        <span><Icon name="arrow-left" size={14} />Slide to cancel</span>
      {/if}
    </div>
  {:else}
    {#if session?.togglePause}
      <button type="button" disabled={finishing} onclick={togglePause}
        title={paused ? 'Resume recording' : 'Pause recording'} aria-label={paused ? 'Resume recording' : 'Pause recording'}>
        <Icon name={paused ? 'play' : 'pause'} size={15} />
      </button>
    {/if}
    <button type="button" bind:this={cancelButton} class="discard" onclick={cancel}
      title="Discard recording (Esc)" aria-label="Discard recording">
      <Icon name="trash" />
    </button>
    <button type="button" class="primary" onclick={send} disabled={!session || finishing}
      aria-label={attach ? 'Attach voice memo' : offline ? 'Queue voice memo' : 'Send voice memo'}>
      {attach ? 'Attach' : offline ? 'Queue' : 'Send'}
    </button>
  {/if}
{/if}
{#if hold || (showMic && !active)}
  <button type="button" bind:this={mic} class="mic" class:holding={!!hold} class:armed={!!hold && armed}
    style:--slide={hold ? progress : 0}
    {disabled} title="Hold to record a voice memo" aria-label="Hold to record a voice memo"
    onpointerdown={startHold}
    onpointermove={e => { if (hold?.id === e.pointerId && !finishing) progress = hold.slide.progress(e.clientX); }}
    onpointerup={release} onpointercancel={lostPointer} onlostpointercapture={lostPointer}
    oncontextmenu={e => e.preventDefault()}
    onclick={e => { if (e.detail === 0) void start(); }}>
    <Icon name={hold && armed ? 'trash' : 'mic'} size={19} />
  </button>
{/if}

<style>
  .meter, button, .slide span { display: flex; align-items: center; justify-content: center; }
  .meter { flex: 1; min-width: 0; gap: 8px; align-self: center; color: var(--ink-primary); }
  .dot { width: 7px; height: 7px; flex: none; border-radius: 50%; background: var(--status-danger); }
  .paused .dot, .dot.waiting { background: var(--ink-muted); }
  .timer { font-size: 12.5px; }
  canvas, .starting { flex: 1; min-width: 0; height: 28px; margin-inline: 4px; }
  .starting { color: var(--ink-secondary); font-size: 12px; line-height: 28px; }
  .paused canvas { opacity: .65; }
  button {
    align-self: center;
    width: 32px;
    height: 32px;
    flex: none;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background-color 120ms;
  }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
  button:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .discard:hover { background: var(--status-danger-soft); color: var(--status-danger); }
  button:disabled { opacity: .5; cursor: default; }
  .primary {
    width: auto;
    padding-inline: 12px;
    font-size: 12px;
    font-weight: 500;
    border-radius: var(--radius-card);
  }
  .primary, .mic.holding { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .primary:hover { background: var(--action-primary-hover); }
  .mic {
    border-radius: 50%;
    background: var(--bg-subtle);
    color: var(--ink-primary);
    touch-action: none;
    user-select: none;
    -webkit-user-select: none;
    -webkit-touch-callout: none;
    transform: translateX(calc(-112px * var(--slide)));
  }
  .mic.holding.armed { background: var(--status-danger-soft); color: var(--status-danger); }
  .slide {
    width: 104px;
    flex: none;
    font-size: 12px;
    color: var(--ink-secondary);
    align-self: center;
    user-select: none;
    white-space: nowrap;
  }
  .slide span { gap: 4px; }
  .slide:not(.armed) span {
    transform: translateX(calc(-12px * var(--slide)));
    opacity: calc(1 - 3 * var(--slide));
  }
  .slide.armed { transform: translateX(48px); color: var(--status-danger); font-weight: 500; }
  .notice {
    position: absolute;
    bottom: calc(100% + 6px);
    z-index: 10;
    left: 0;
    width: max-content;
    max-width: 100%;
    background: var(--bg-elevated);
    color: var(--ink-primary);
    box-shadow: var(--shadow-toolbar);
    border: 1px solid var(--border-subtle);
    padding: 7px 10px;
    border-radius: var(--radius-card);
    font-size: 12px;
  }
  @media (max-width: 767px), (pointer: coarse) and (width < 64rem) and (height < 32rem) {
    button { width: 44px; height: 44px; }
    .mic:not(.holding) { animation: fadeSlideUp 120ms ease-out; }
  }
</style>
