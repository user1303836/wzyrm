<script lang="ts">
  import type { Attachment } from '../lib/types';
  import { formatBytes, formatDuration } from '../lib/format';
  import { getDownloadUrl, resolveAssetUrl } from '../lib/api';
  import {
    beginNativePointerDrag,
    isTauri,
    prewarmDragAttachments,
    setBrowserAttachmentDragData
  } from '../lib/native';
  import Icon from './Icon.svelte';

  let {
    attachment,
    selected = false,
    selectionMode = false,
    selectedGroup = [],
    themeKey = 'light',
    onToggleSelect,
    onDownload,
    onDragError
  }: {
    attachment: Attachment;
    selected?: boolean;
    selectionMode?: boolean;
    selectedGroup?: Attachment[];
    themeKey?: string;
    onToggleSelect?: (att: Attachment) => void;
    onDownload?: (att: Attachment) => void;
    onDragError?: (msg: string) => void;
  } = $props();

  let audioEl: HTMLAudioElement | undefined = $state();
  let canvasEl: HTMLCanvasElement | undefined = $state();
  let playing = $state(false);
  let currentTime = $state(0);
  let loadedDuration = $state<number | null>(null);
  let hoverRatio = $state<number | null>(null);
  let preparingDrag = $state(false);

  const inTauri = isTauri();
  const audioSrc = $derived(resolveAssetUrl(attachment.content_url));

  const duration = $derived(
    loadedDuration ?? (attachment.duration_ms ? attachment.duration_ms / 1000 : 0)
  );

  const peaks = $derived(
    attachment.waveform && attachment.waveform.length > 0
      ? attachment.waveform
      : Array.from({ length: 72 }, (_, i) => 0.25 + 0.55 * Math.abs(Math.sin(i * 0.42 + 0.8)))
  );

  const progress = $derived(duration > 0 ? Math.min(1, currentTime / duration) : 0);

  $effect(() => {
    void themeKey;
    const canvas = canvasEl;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const styles = getComputedStyle(document.documentElement);
    const playedColor = playing
      ? styles.getPropertyValue('--accent').trim() || '#2b4bf2'
      : styles.getPropertyValue('--wave-played').trim() || '#1f1f23';
    const hoverColor = styles.getPropertyValue('--wave-hover').trim() || '#9ca8f8';
    const idleColor = styles.getPropertyValue('--wave-idle').trim() || '#d4d4dc';

    const dpr = window.devicePixelRatio || 1;
    const rect = canvas.getBoundingClientRect();
    const w = Math.max(1, Math.floor(rect.width));
    const h = Math.max(1, Math.floor(rect.height));
    if (canvas.width !== w * dpr || canvas.height !== h * dpr) {
      canvas.width = w * dpr;
      canvas.height = h * dpr;
    }

    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);

    const n = peaks.length;
    const gap = 2;
    const barW = Math.max(1.5, (w - gap * (n - 1)) / n);
    const progX = progress * w;
    const hovX = hoverRatio !== null ? hoverRatio * w : -1;

    for (let i = 0; i < n; i++) {
      const amp = Math.max(0.08, Math.min(1, peaks[i]));
      const barH = Math.max(3, amp * (h - 6));
      const x = i * (barW + gap);
      const y = (h - barH) / 2;

      if (x + barW <= progX) {
        ctx.fillStyle = playedColor;
      } else if (hovX >= 0 && x <= hovX) {
        ctx.fillStyle = hoverColor;
      } else {
        ctx.fillStyle = idleColor;
      }

      ctx.beginPath();
      ctx.roundRect(x, y, barW, barH, 1.5);
      ctx.fill();
    }
  });

  function togglePlay() {
    if (!audioEl) return;
    if (playing) {
      audioEl.pause();
    } else {
      audioEl.play().catch(() => {});
    }
  }

  function seek(e: MouseEvent) {
    if (!canvasEl || !audioEl) return;
    const rect = canvasEl.getBoundingClientRect();
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const targetDur = audioEl.duration || duration;
    if (targetDur > 0 && Number.isFinite(targetDur)) {
      audioEl.currentTime = ratio * targetDur;
      currentTime = audioEl.currentTime;
      if (!playing) audioEl.play().catch(() => {});
    }
  }

  function handleMouseMove(e: MouseEvent) {
    if (!canvasEl) return;
    const rect = canvasEl.getBoundingClientRect();
    hoverRatio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
  }

  function dragTargets(): Attachment[] {
    if (selected && selectedGroup.length > 0) {
      return selectedGroup;
    }
    return [attachment];
  }

  function handleHandlePointerDown(e: PointerEvent) {
    if (!inTauri || attachment.source_offline) return;
    e.stopPropagation();
    beginNativePointerDrag(e, dragTargets, {
      onPreparingChange: (p) => (preparingDrag = p),
      onError: (msg) => onDragError?.(msg)
    });
  }

  function handleCardClick(e: MouseEvent) {
    if ((e.metaKey || e.ctrlKey) && onToggleSelect) {
      e.preventDefault();
      e.stopPropagation();
      onToggleSelect(attachment);
    }
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div
  onclick={handleCardClick}
  onpointerenter={() => inTauri && prewarmDragAttachments([attachment])}
  class={`group/aud relative rounded-lg border p-2.5 flex flex-col gap-1.5 max-w-[520px] transition ${
    selected
      ? 'border-[var(--accent)] ring-2 ring-[var(--accent)] bg-[var(--accent-soft)]'
      : 'border-[var(--border-subtle)] bg-[var(--bg-subtle)] hover:border-[var(--border-strong)]'
  }`}
>
  <div class="flex items-center gap-2">
    {#if onToggleSelect}
      <button
        type="button"
        onclick={(e) => {
          e.stopPropagation();
          onToggleSelect(attachment);
        }}
        class={`w-[18px] h-[18px] rounded-[5px] border flex items-center justify-center shrink-0 transition cursor-pointer ${
          selected
            ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
            : selectionMode
              ? 'border-[var(--border-strong)] bg-[var(--bg-canvas)] text-transparent opacity-100'
              : 'border-[var(--border-strong)] bg-[var(--bg-canvas)] text-transparent opacity-0 group-hover/aud:opacity-100 focus:opacity-100'
        }`}
        aria-label={selected ? `Deselect ${attachment.filename}` : `Select ${attachment.filename}`}
        title="Select file (⌘/Ctrl+Click)"
      >
        <Icon name="check" size={11} strokeWidth={2.3} />
      </button>
    {/if}

    {#if !attachment.source_offline}
      <div
        role="button"
        tabindex="0"
        draggable={!inTauri}
        onpointerdown={handleHandlePointerDown}
        ondragstart={(e) => !inTauri && setBrowserAttachmentDragData(e, attachment)}
        class={`p-1 rounded-md text-[var(--ink-faint)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-grab active:cursor-grabbing shrink-0 transition ${
          preparingDrag ? 'text-[var(--accent)]' : ''
        }`}
        title={inTauri
          ? selected && selectedGroup.length > 1
            ? `Drag ${selectedGroup.length} selected files into DAW or Finder`
            : 'Drag audio file into Ableton Live, REAPER, or Finder'
          : 'Drag audio file to export'}
        aria-label={`Drag ${attachment.filename} to export`}
      >
        <Icon name="grip" size={14} />
      </div>
    {/if}

    <button
      type="button"
      onclick={(e) => {
        e.stopPropagation();
        togglePlay();
      }}
      class="w-8 h-8 rounded-full bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] flex items-center justify-center shrink-0 transition cursor-pointer"
      aria-label={playing ? 'Pause audio' : 'Play audio'}
    >
      {#if playing}
        <Icon name="pause" size={12} />
      {:else}
        <Icon name="play" size={12} class="ml-0.5" />
      {/if}
    </button>

    <div class="flex-1 min-w-0">
      <div class="flex items-center justify-between gap-2 mb-0.5">
        <span class="text-[12.5px] font-medium text-[var(--ink-primary)] truncate">{attachment.filename}</span>
        <div class="flex items-center gap-2 shrink-0 font-mono-meta text-[11px] text-[var(--ink-muted)]">
          {#if attachment.sample_rate}
            <span>{(attachment.sample_rate / 1000).toFixed(1).replace(/\.0$/, '')}kHz</span>
          {/if}
          <span>{formatBytes(attachment.size_bytes)}</span>
        </div>
      </div>

      <canvas
        bind:this={canvasEl}
        onclick={(e) => {
          e.stopPropagation();
          seek(e);
        }}
        onmousemove={handleMouseMove}
        onmouseleave={() => (hoverRatio = null)}
        class="w-full h-8 cursor-pointer block"
      ></canvas>
    </div>

    {#if onDownload}
      <button
        type="button"
        onclick={(e) => {
          e.stopPropagation();
          onDownload(attachment);
        }}
        class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition shrink-0 cursor-pointer"
        title="Download raw audio"
        aria-label={`Download ${attachment.filename}`}
      >
        <Icon name="download" size={14} />
      </button>
    {:else}
      <a
        href={getDownloadUrl(attachment.content_url)}
        download={attachment.filename}
        onclick={(e) => e.stopPropagation()}
        class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition shrink-0"
        title="Download raw audio"
        aria-label={`Download ${attachment.filename}`}
      >
        <Icon name="download" size={14} />
      </a>
    {/if}
  </div>

  <div class="flex items-center justify-between font-mono-meta text-[10.5px] text-[var(--ink-muted)] pl-[66px] pr-1">
    <span>{formatDuration(currentTime * 1000)}</span>
    <span>{formatDuration(duration * 1000)}</span>
  </div>

  <audio
    bind:this={audioEl}
    src={audioSrc}
    preload="metadata"
    onplay={() => (playing = true)}
    onpause={() => (playing = false)}
    onended={() => {
      playing = false;
      currentTime = 0;
    }}
    ontimeupdate={() => {
      if (audioEl) currentTime = audioEl.currentTime;
    }}
    onloadedmetadata={() => {
      if (audioEl && Number.isFinite(audioEl.duration)) loadedDuration = audioEl.duration;
    }}
  ></audio>
</div>
