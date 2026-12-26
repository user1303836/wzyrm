<script lang="ts">
  import { channelLabel } from '../lib/channels';
  import { sampleEditor } from '../lib/audioEngine';
  import { audioWave } from '../lib/audioWave';
  import { recordFiles } from '../lib/usage';
  import { onDestroy, onMount } from 'svelte';
  import { devicePixelRatio } from 'svelte/reactivity/window';
  import type { Attachment, Item } from '../lib/types';
  import {
    formatAudioChannels,
    formatBytes,
    formatDuration,
    formatMediaLength,
    formatDurationPrecise
  } from '../lib/format';
  import { mediaSource, regionAttachment, type Region } from '../lib/pieces';
  import { getDownloadUrl, resolveAssetUrl, savePiece } from '../lib/api';
  import {
    workspaceSelection,
    beginNativePointerDrag,
    isTauri,
    prewarmDragAttachments,
    setBrowserAttachmentDragData
  } from '../lib/native';
  import Icon from './Icon.svelte';
  import MediaToolsPrompt from './MediaToolsPrompt.svelte';
  import { useMediaTools } from '../lib/mediaTools.svelte';

  let {
    attachment,
    item,
    restoreLoop,
    compact = false,
    selected = false,
    selectionMode = false,
    selectedGroup = [],
    selectedPosts = [],
    themeKey = 'light',
    auditionActive = false,
    auditionNonce = 0,
    auditionToggleNonce = 0,
    onToggleSelect,
    onDownload,
    onDragError
  }: {
    attachment: Attachment;
    item: Item;
    restoreLoop?: Region | null;
    compact?: boolean;
    selected?: boolean;
    selectionMode?: boolean;
    selectedGroup?: Attachment[];
    selectedPosts?: Item[];
    themeKey?: string;
    auditionActive?: boolean;
    auditionNonce?: number;
    auditionToggleNonce?: number;
    onToggleSelect?: (att: Attachment, event: MouseEvent) => void;
    onDownload?: (att: Attachment) => void;
    onDragError?: (msg: string) => void;
  } = $props();

  let audioEl: HTMLAudioElement | undefined = $state();
  let canvasEl: HTMLCanvasElement | undefined = $state();
  let box = $state<DOMRectReadOnly>();
  let playing = $state(false);
  let playbackFailed = $state(false);
  let currentTime = $state(0);
  let loadedDuration = $state<number | null>(null);
  let hoverRatio = $state<number | null>(null);
  let preparingDrag = $state(false);
  let themeTick = $state(0);

  let trimMode = $state(false);
  let sliceStart = $state<number | null>(null);
  let sliceEnd = $state<number | null>(null);
  let loopSlice = $state(true);
  let draggingRegion = $state(false);
  let savingLoop = $state(false);
  let savedLoop = $state('');
  let restored: Region | null = null;

  $effect(() => {
    if (!restoreLoop || !audioEl || !duration || !loadedDuration || restored === restoreLoop) return;
    restored = restoreLoop;
    audioEl.pause();
    sliceStart = Math.min(1, restoreLoop.start_ms / (duration * 1000));
    sliceEnd = Math.min(1, restoreLoop.end_ms / (duration * 1000));
    currentTime = restoreLoop.start_ms / 1000;
    audioEl.currentTime = currentTime;
    trimMode = true;
    loopSlice = true;
  });

  async function saveLoop() {
    if (!sliceRangeMs || savingLoop) return;
    const { startMs, endMs } = sliceRangeMs;
    savingLoop = true;
    try {
      await savePiece(item.channel_id, { ...mediaSource(attachment), derived_kind: 'audio_loop', start_ms: startMs, end_ms: endMs });
      savedLoop = `${startMs}-${endMs}`;
    } catch (err) {
      onDragError?.(err instanceof Error ? err.message : 'Could not save loop.');
    } finally {
      savingLoop = false;
    }
  }

  let regionAnchor = 0;

  let lastAuditionNonce = 0;
  let lastToggleNonce = 0;

  const instanceId = Symbol('audio-player');
  const inTauri = isTauri();
  const tools = useMediaTools();
  let prompt: ReturnType<typeof MediaToolsPrompt>;
  const audioSrc = $derived(resolveAssetUrl(attachment.preview_url || attachment.content_url));

  const duration = $derived(
    loadedDuration ?? (attachment.duration_ms ? attachment.duration_ms / 1000 : 0)
  );

  const wave = $derived(audioWave(attachment.waveform, box, devicePixelRatio.current ?? 1));

  const progress = $derived(duration > 0 ? Math.min(1, currentTime / duration) : 0);

  const sliceRangeMs = $derived.by(() => {
    if (sliceStart === null || sliceEnd === null || duration <= 0) return null;
    const lo = Math.min(sliceStart, sliceEnd);
    const hi = Math.max(sliceStart, sliceEnd);
    const startMs = Math.round(lo * duration * 1000);
    const endMs = Math.round(hi * duration * 1000);
    if (endMs - startMs < 100) return null;
    return { lo, hi, startMs, endMs };
  });

  const sliceAttachment = $derived(sliceRangeMs && regionAttachment(attachment, {
    start_ms: sliceRangeMs.startMs, end_ms: sliceRangeMs.endMs
  }));

  const audioChannelLabel = $derived(formatAudioChannels(attachment.audio_channels));
  let facts = $state<DOMRectReadOnly>(), elapsed = $state<DOMRectReadOnly>();
  let durationBox = $state<DOMRectReadOnly>(), hint = $state<DOMRectReadOnly>();
  const width = (rect?: DOMRectReadOnly) => Math.round(rect?.width ?? 0);
  const showHint = $derived(trimMode && !sliceRangeMs);
  const clockWidth = $derived(width(elapsed) + width(durationBox) + (showHint ? width(hint) + 16 : 8));

  onMount(() => {
    const onThemeChanged = () => {
      themeTick += 1;
    };
    const onOtherAudioPlay = (ev: Event) => {
      const detail = (ev as CustomEvent<symbol>).detail;
      if (detail !== instanceId && audioEl && !audioEl.paused) {
        audioEl.pause();
      }
    };
    window.addEventListener('wzyrm-theme-changed', onThemeChanged);
    window.addEventListener('wzyrm-audio-play', onOtherAudioPlay);
    return () => {
      window.removeEventListener('wzyrm-theme-changed', onThemeChanged);
      window.removeEventListener('wzyrm-audio-play', onOtherAudioPlay);
    };
  });

  onDestroy(() => {
    audioEl?.pause();
  });

  $effect(() => {
    if (auditionActive && auditionNonce > 0 && auditionNonce !== lastAuditionNonce) {
      lastAuditionNonce = auditionNonce;
      if (audioEl) {
        audioEl.currentTime = sliceRangeMs ? sliceRangeMs.startMs / 1000 : 0;
        playAudio();
      }
    } else if (!auditionActive && playing && lastAuditionNonce > 0) {
      audioEl?.pause();
    }
  });

  $effect(() => {
    if (auditionActive && auditionToggleNonce > 0 && auditionToggleNonce !== lastToggleNonce) {
      lastToggleNonce = auditionToggleNonce;
      togglePlay();
    }
  });

  $effect(() => {
    if (inTauri && !tools.missing && !draggingRegion && sliceAttachment) {
      prewarmDragAttachments([sliceAttachment]);
    }
  });

  const palette = $derived.by(() => {
    void themeKey;
    void themeTick;
    void devicePixelRatio.current;
    if (!canvasEl || !box) return;
    const styles = getComputedStyle(canvasEl);
    const token = (name: string) => styles.getPropertyValue('--' + name).trim();
    return {
      rest: styles.color,
      hover: token('wave-hover') || token('ink-muted'),
      cursor: token('wave-cursor') || token('ink-primary'),
      baseline: token('wave-baseline') || token('border-strong'),
      accent: token('accent'),
      playing: token('wave-playing') || token('accent'),
      selection: token('wave-selection') || token('accent-soft'),
      played: token('wave-played')
    };
  });

  $effect(() => {
    const canvas = canvasEl, colors = palette;
    if (!canvas || !colors) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const { width: w, height: h, scale, bars } = wave;
    if (canvas.width !== w) canvas.width = w;
    if (canvas.height !== h) canvas.height = h;
    ctx.clearRect(0, 0, w, h);

    const played = playing ? colors.playing : colors.played;
    const progX = Math.round(progress * w);
    const hovX = hoverRatio !== null ? Math.round(hoverRatio * w) : -1;
    const line = Math.max(1, Math.round(scale));
    const slice = sliceRangeMs;
    const start = slice ? Math.round(slice.lo * w) : 0;
    const end = slice ? Math.round(slice.hi * w) : 0;
    if (slice) {
      ctx.fillStyle = colors.selection;
      ctx.beginPath();
      ctx.roundRect(start, 0, Math.max(2 * scale, end - start), h, 3 * scale);
      ctx.fill();
    }

    if (!bars.length) {
      const y = Math.round((h - line) / 2);
      ctx.fillStyle = colors.baseline;
      ctx.fillRect(0, y, w, line);
      if (hovX > 0) {
        ctx.fillStyle = colors.hover;
        ctx.fillRect(0, y, hovX, line);
      }
      if (slice) {
        ctx.fillStyle = colors.accent;
        ctx.fillRect(start, y, end - start, line);
      }
      ctx.fillStyle = played;
      ctx.fillRect(0, y, progX, line);
    }

    for (const { peak, left, right } of bars) {
      const amp = Math.max(0.08, Math.min(1, peak));
      const barH = Math.round(Math.max(3 * scale, amp * (h - 6 * scale)));
      const y = Math.round((h - barH) / 2);
      const center = (left + right) / 2;
      if (right <= progX) ctx.fillStyle = played;
      else if (slice && center >= start && center <= end) ctx.fillStyle = colors.accent;
      else if (left <= hovX) ctx.fillStyle = colors.hover;
      else ctx.fillStyle = colors.rest;
      ctx.beginPath();
      ctx.roundRect(left, y, right - left, barH, 1.5 * scale);
      ctx.fill();
    }

    if (hovX >= 0) {
      ctx.fillStyle = colors.cursor;
      ctx.fillRect(Math.min(hovX, w - line), 0, line, h);
    }
    if (slice) {
      const grip = Math.max(1, Math.round(1.5 * scale));
      ctx.fillStyle = colors.accent;
      ctx.fillRect(Math.min(start, w - grip), 0, grip, h);
      ctx.fillRect(Math.max(0, end - grip), 0, grip, h);
    }
  });

  function playAudio() {
    const el = audioEl;
    if (!el) return;
    playbackFailed = false;
    if (el.error) el.load();
    el.play().catch(error => {
      if (el === audioEl && error.name !== 'AbortError') playbackFailed = true;
    });
  }

  function togglePlay() {
    if (!audioEl) return;
    if (playing) {
      audioEl.pause();
    } else {
      if (sliceRangeMs) {
        const s = sliceRangeMs.startMs / 1000;
        const e = sliceRangeMs.endMs / 1000;
        if (audioEl.currentTime < s || audioEl.currentTime >= e) {
          audioEl.currentTime = s;
        }
      }
      playAudio();
    }
  }

  function ratioFromPointer(e: MouseEvent | PointerEvent): number {
    if (!canvasEl) return 0;
    const rect = canvasEl.getBoundingClientRect();
    return Math.max(0, Math.min(1, (e.clientX - rect.left) / Math.max(1, rect.width)));
  }

  function handleCanvasPointerDown(e: PointerEvent) {
    if (!canvasEl || e.button !== 0) return;
    e.stopPropagation();
    const ratio = ratioFromPointer(e);

    if (e.shiftKey || trimMode) {
      savedLoop = '';
      draggingRegion = true;
      regionAnchor = ratio;
      sliceStart = ratio;
      sliceEnd = ratio;
      try {
        canvasEl.setPointerCapture(e.pointerId);
      } catch {}
      return;
    }

    if (!audioEl) return;
    const targetDur = audioEl.duration || duration;
    if (targetDur > 0 && Number.isFinite(targetDur)) {
      audioEl.currentTime = ratio * targetDur;
      currentTime = audioEl.currentTime;
      if (!playing) playAudio();
    }
  }

  function handleCanvasPointerMove(e: PointerEvent) {
    const ratio = ratioFromPointer(e);
    hoverRatio = ratio;
    if (draggingRegion) {
      sliceStart = Math.min(regionAnchor, ratio);
      sliceEnd = Math.max(regionAnchor, ratio);
    }
  }

  function handleCanvasPointerUp(e: PointerEvent) {
    if (!draggingRegion) return;
    draggingRegion = false;
    try {
      canvasEl?.releasePointerCapture(e.pointerId);
    } catch {}

    if (sliceRangeMs && audioEl) {
      prompt.show();
      audioEl.currentTime = sliceRangeMs.startMs / 1000;
      currentTime = audioEl.currentTime;
      playAudio();
    } else {
      sliceStart = null;
      sliceEnd = null;
    }
  }

  function handleCanvasPointerCancel(e: PointerEvent) {
    draggingRegion = false;
    hoverRatio = null;
    try {
      canvasEl?.releasePointerCapture(e.pointerId);
    } catch {}
  }

  function clearSlice() {
    sliceStart = null;
    sliceEnd = null;
    trimMode = false;
  }

  function dragTargets() {
    return workspaceSelection(attachment, selected ? selectedGroup : [], selected ? selectedPosts : [], item?.thread_id);
  }

  function handleHandlePointerDown(e: PointerEvent) {
    if (!inTauri || attachment.source_offline) return;
    e.stopPropagation();
    const { files, workspace } = dragTargets();
    beginNativePointerDrag(e, () => files, {
      workspace,
      onPreparingChange: (p) => (preparingDrag = p),
      onError: (msg) => onDragError?.(msg)
    });
  }

  function handleSliceDragPointerDown(e: PointerEvent) {
    e.stopPropagation();
    if (tools.missing) return prompt.show();
    if (!inTauri || !sliceAttachment) return;
    beginNativePointerDrag(e, () => (sliceAttachment ? [sliceAttachment] : []), {
      onPreparingChange: (p) => (preparingDrag = p),
      onError: (msg) => onDragError?.(msg)
    });
  }

  function handleCardClick(e: MouseEvent) {
    if (e.target instanceof Element && e.target.closest('canvas, button, input, a')) return;
    if (e.metaKey || e.ctrlKey || e.shiftKey) onToggleSelect?.(attachment, e);
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div
  data-audio-id={attachment.id}
  onclick={handleCardClick}
  onpointerenter={() => inTauri && prewarmDragAttachments([attachment], { eager: true })}
  class={`group/aud relative rounded-lg border p-2.5 flex flex-col gap-1.5 max-w-[540px] transition ${
    selected
      ? 'border-[var(--accent)] ring-2 ring-[var(--accent)] bg-[var(--accent-soft)]'
      : auditionActive
        ? 'border-[var(--accent-border)] bg-[var(--bg-subtle)]'
        : 'border-[var(--border-subtle)] bg-[var(--bg-subtle)] hover:border-[var(--border-strong)]'
  }`}
>
  <div class="player-grid" class:selected class:narrow={box && box.width - width(facts) < 80}>
    <div class="controls flex items-center gap-2">
      {#if onToggleSelect}
        <button
          type="button"
          onclick={(e) => onToggleSelect(attachment, e)}
          class={`w-[18px] h-[18px] rounded-[5px] border flex items-center justify-center shrink-0 transition cursor-pointer ${
            selected
              ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
              : selectionMode
                ? 'border-[var(--border-strong)] bg-[var(--bg-canvas)] text-transparent opacity-100'
                : 'border-[var(--border-strong)] bg-[var(--bg-canvas)] text-transparent opacity-0 group-hover/aud:opacity-100 focus:opacity-100'
          }`}
          data-attachment-select={selectionMode}
          aria-pressed={selected}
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
          ondragstart={(e) => {
            if (inTauri) return e.preventDefault();
            const { files, workspace } = dragTargets();
            setBrowserAttachmentDragData(e, files, workspace);
          }}
          class={`p-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-grab active:cursor-grabbing shrink-0 transition ${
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
    </div>

    <div class="details flex min-w-0 items-center justify-between gap-2 mb-0.5">
      <span class="text-[12.5px] font-medium text-[var(--ink-primary)] truncate">{attachment.filename}</span>
      <div class="facts font-mono-meta text-[10.5px]" bind:contentRect={facts}>
        {#if !compact && attachment.sample_rate}
          <span>{(attachment.sample_rate / 1000).toFixed(1).replace(/\.0$/, '')} kHz</span>
        {/if}
        {#if !compact && attachment.bit_depth}
          <span>{attachment.bit_depth}-bit</span>
        {/if}
        {#if !compact && audioChannelLabel}
          <span class="hidden sm:inline">{audioChannelLabel}</span>
        {/if}
        <span>{formatBytes(attachment.size_bytes)}</span>
      </div>
    </div>

    <canvas
      bind:this={canvasEl}
      bind:contentRect={box}
      onpointerdown={handleCanvasPointerDown}
      onpointermove={handleCanvasPointerMove}
      onpointerup={handleCanvasPointerUp}
      onpointercancel={handleCanvasPointerCancel}
      onpointerleave={() => {
        if (!draggingRegion) hoverRatio = null;
      }}
      class={`w-full h-8 block touch-none ${trimMode ? 'cursor-crosshair' : 'cursor-pointer'}`}
      title={trimMode ? 'Select a slice' : 'Select a slice (Shift+drag)'}
    ></canvas>

    <div class="tools flex items-center gap-0.5 shrink-0">
      {#if !attachment.source_offline}
        <button type="button" class="header-button" title="Open Sample Editor"
          aria-label={'Open Sample Editor for ' + attachment.filename}
          onclick={(e) => {
            e.stopPropagation();
            audioEl?.pause();
            sampleEditor.set({ file: attachment });
          }}>
          <Icon name="sliders" size={14} />
        </button>
        <button
          type="button"
          onclick={(e) => {
            e.stopPropagation();
            trimMode = !trimMode;
            if (trimMode) prompt.show();
            if (!trimMode && !sliceRangeMs) {
              sliceStart = null;
              sliceEnd = null;
            }
          }}
          class={`p-1.5 rounded-md transition cursor-pointer ${
            trimMode || sliceRangeMs
              ? 'bg-[var(--accent-soft)] text-[var(--accent)]'
              : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
          }`}
          title="Slice audio (Shift+drag)"
          aria-label="Toggle slice selection"
        >
          <Icon name="scissors" size={13} />
        </button>
      {/if}

      {#if onDownload}
        <button
          type="button"
          onclick={(e) => {
            e.stopPropagation();
            onDownload(attachment);
          }}
          class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
          title="Download raw audio"
          aria-label={`Download ${attachment.filename}`}
        >
          <Icon name="download" size={14} />
        </button>
      {:else}
        <a
          href={getDownloadUrl(attachment.content_url)}
          download={attachment.filename}
          onclick={(e) => { e.stopPropagation(); recordFiles('download', [attachment]); }}
          class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition"
          title="Download raw audio"
          aria-label={`Download ${attachment.filename}`}
        >
          <Icon name="download" size={14} />
        </a>
      {/if}
    </div>
    <div class="clocks font-mono-meta text-[10.5px]" class:full={box && clockWidth > box.width}>
      <span bind:contentRect={elapsed}>{duration > 0 && duration < 1 ? Math.round(currentTime * 1000) + ' ms' : formatDuration(currentTime * 1000)}</span>
      {#if showHint}
        <span bind:contentRect={hint} class="text-[var(--accent)]">Select a region</span>
      {/if}
      <span bind:contentRect={durationBox}>{formatMediaLength(Math.round(duration * 1000)) || formatDuration(0)}</span>
    </div>
  </div>

  {#if playbackFailed}
    <div class="flex items-center gap-2 text-xs text-[var(--ink-secondary)]">
      <span role="alert">Couldn’t play this audio file.</span>
      <button type="button" class="header-button" onclick={e => { e.stopPropagation(); playAudio(); }}>Retry</button>
    </div>
  {/if}

  {#if sliceRangeMs && sliceAttachment}
    {@const alreadySaved = savedLoop === `${sliceRangeMs.startMs}-${sliceRangeMs.endMs}`}
    <div data-start-ms={sliceRangeMs.startMs} data-end-ms={sliceRangeMs.endMs}
      class="mt-0.5 pt-1.5 border-t border-[var(--border-hairline)] flex items-center justify-between gap-2 flex-wrap sm:pl-[38px]">
      <div class="flex items-center gap-2 font-mono-meta text-[11px] text-[var(--ink-primary)]">
        <span class="px-1.5 py-0.5 rounded-sm bg-[var(--accent-soft)] text-[var(--accent)] font-medium">
          {formatDurationPrecise(sliceRangeMs.startMs)} – {formatDurationPrecise(sliceRangeMs.endMs)}
        </span>
        <button
          type="button"
          onclick={(e) => {
            e.stopPropagation();
            loopSlice = !loopSlice;
          }}
          class={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded-sm text-[11px] transition cursor-pointer ${
            loopSlice
              ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)] font-medium'
              : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
          }`}
          title="Loop selected region"
        >
          <Icon name="repeat" size={11} />
          <span>Loop</span>
        </button>
      </div>

      <div class="flex items-center gap-1">
        <button
          type="button"
          draggable={!inTauri && !tools.missing}
          onpointerdown={handleSliceDragPointerDown}
          onclick={(e) => { e.stopPropagation(); prompt.show(); }}
          ondragstart={(e) => !inTauri && !tools.missing && sliceAttachment && setBrowserAttachmentDragData(e, sliceAttachment)}
          class="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11px] font-medium cursor-grab active:cursor-grabbing transition"
          title="Drag audio slice"
        >
          <Icon name="grip" size={11} />
          <span>{preparingDrag ? 'Trimming...' : 'Drag Slice'}</span>
        </button>

        <button type="button" title={item.channel_slug ? `Save loop in ${channelLabel(item.channel_slug)}` : 'Save loop'} disabled={savingLoop || alreadySaved}
          class="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-md text-[11px] text-[var(--ink-primary)] hover:bg-[var(--bg-selected)] cursor-pointer"
          onclick={(e) => { e.stopPropagation(); void saveLoop(); }}>
          <Icon name={alreadySaved ? 'check' : 'bookmark'} size={12} />
          {alreadySaved ? 'Loop saved' : 'Save Loop'}
        </button>

        <button
          type="button"
          onclick={(e) => {
            e.stopPropagation();
            if (tools.missing) return prompt.show();
            if (sliceAttachment && onDownload) onDownload(sliceAttachment);
            else if (sliceAttachment) {
              const a = document.createElement('a');
              a.href = getDownloadUrl(sliceAttachment.content_url);
              a.download = sliceAttachment.filename;
              a.click();
              recordFiles('download', [sliceAttachment]);
            }
          }}
          class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
          title="Download trimmed slice"
          aria-label="Download trimmed slice"
        >
          <Icon name="download" size={12} />
        </button>

        <button
          type="button"
          onclick={(e) => {
            e.stopPropagation();
            clearSlice();
          }}
          class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
          title="Clear slice"
          aria-label="Clear slice"
        >
          <Icon name="x" size={12} />
        </button>
      </div>
    </div>
  {/if}

  <MediaToolsPrompt bind:this={prompt} foreground={compact} missingPreview={!attachment.source_offline && !attachment.waveform?.length} />
  <audio
    data-keep-mounted={trimMode || !!sliceRangeMs || undefined}
    bind:this={audioEl}
    src={audioSrc}
    preload="metadata"
    onerror={() => {
      if (playing) playbackFailed = true;
      playing = false;
    }}
    onplay={() => {
      playing = true;
      window.dispatchEvent(new CustomEvent('wzyrm-audio-play', { detail: instanceId }));
    }}
    onpause={() => (playing = false)}
    onended={() => {
      playing = false;
      currentTime = 0;
    }}
    ontimeupdate={() => {
      if (!audioEl) return;
      currentTime = audioEl.currentTime;
      if (sliceRangeMs) {
        const endSec = sliceRangeMs.endMs / 1000;
        const startSec = sliceRangeMs.startMs / 1000;
        if (audioEl.currentTime >= endSec) {
          if (loopSlice) {
            audioEl.currentTime = startSec;
            currentTime = startSec;
          } else {
            audioEl.pause();
          }
        }
      }
    }}
    onloadedmetadata={() => {
      if (audioEl && Number.isFinite(audioEl.duration)) loadedDuration = audioEl.duration;
    }}
  ></audio>
</div>

<style>
  .player-grid {
    display: grid; grid-template-columns: auto minmax(0, 1fr) auto;
    align-items: center; column-gap: 8px;
  }
  .controls { grid-area: 1 / 1 / 3; }
  .tools { grid-area: 1 / 3 / 3; }
  .details { grid-area: 1 / 2; }
  .narrow .details { grid-column: 1 / -1; }
  .narrow .controls, .narrow .tools { grid-row: 2; }
  .facts, .clocks { display: flex; white-space: nowrap; color: var(--ink-muted); }
  .selected .facts, .selected .clocks { color: var(--ink-secondary); }
  .facts { align-items: baseline; }
  .facts span:not(:last-child)::after { content: '·'; margin-inline: 4px; }
  .clocks { grid-area: 3 / 2; justify-content: space-between; gap: 8px; margin-top: 6px; }
  .clocks.full { grid-column: 1 / -1; }
  canvas {
    grid-area: 2 / 2;
    color: var(--wzyrm-wave-rest, var(--wave-rest));
  }
</style>
