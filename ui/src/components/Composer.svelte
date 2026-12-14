<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import type { UploadProgress } from '../lib/api';
  import { fileExtension, formatBytes, formatDuration } from '../lib/format';
  import { shouldIgnoreFileDrop } from '../lib/native';
  import Icon from './Icon.svelte';

  let {
    placeholder = 'Drop files, paste screenshots/URLs, or type a note... (#tags supported)',
    hint,
    sending = false,
    progress = null,
    offline = false,
    stagedFiles = $bindable<File[]>([]),
    onRestoreShelf,
    onOpenShelf,
    onSubmit
  }: {
    placeholder?: string;
    hint?: string;
    sending?: boolean;
    progress?: UploadProgress | null;
    offline?: boolean;
    stagedFiles?: File[];
    onRestoreShelf?: () => void;
    onOpenShelf?: () => void;
    onSubmit: (body: string, files: File[]) => Promise<boolean>;
  } = $props();

  interface PreviewMeta {
    kind: 'image' | 'video' | 'audio' | 'file';
    objectUrl?: string;
    videoThumb?: string;
    durationMs?: number;
  }

  let body = $state('');
  let fileInput: HTMLInputElement | undefined = $state();
  let textareaEl: HTMLTextAreaElement | undefined = $state();
  let textareaWidth = $state(0);
  let previewMap = $state<Map<File, PreviewMeta>>(new Map());

  export function focus() {
    textareaEl?.focus();
    if (textareaEl) {
      const len = textareaEl.value.length;
      textareaEl.setSelectionRange(len, len);
    }
  }

  export function appendFiles(files: File[]) {
    addFiles(files);
    focus();
  }

  export async function appendText(text: string) {
    if (!text) return;
    body = body && !/\s$/.test(body) ? `${body} ${text}` : `${body}${text}`;
    await tick();
    autoResize();
    focus();
  }

  function classifyFile(f: File): 'image' | 'video' | 'audio' | 'file' {
    const t = (f.type || '').toLowerCase();
    const ext = fileExtension(f.name).toLowerCase();
    if (t.startsWith('image/') || ['png', 'jpg', 'jpeg', 'webp', 'gif', 'avif', 'svg'].includes(ext)) {
      return 'image';
    }
    if (t.startsWith('video/') || ['mp4', 'mov', 'webm', 'mkv', 'm4v'].includes(ext)) {
      return 'video';
    }
    if (t.startsWith('audio/') || ['wav', 'mp3', 'flac', 'ogg', 'm4a', 'aiff', 'aif', 'aac', 'opus'].includes(ext)) {
      return 'audio';
    }
    return 'file';
  }

  function captureVideoFrame(file: File, onCaptured: (thumb: string, durationMs?: number) => void) {
    const tmpUrl = URL.createObjectURL(file);
    const video = document.createElement('video');
    video.muted = true;
    video.playsInline = true;
    video.preload = 'metadata';

    let settled = false;
    const cleanup = () => {
      if (settled) return;
      settled = true;
      clearTimeout(timeout);
      video.pause();
      video.removeAttribute('src');
      video.load();
      URL.revokeObjectURL(tmpUrl);
    };

    const drawFrame = () => {
      try {
        const vw = video.videoWidth;
        const vh = video.videoHeight;
        if (vw > 0 && vh > 0) {
          const maxDim = 180;
          const scale = Math.min(1, maxDim / Math.max(vw, vh));
          const canvas = document.createElement('canvas');
          canvas.width = Math.max(1, Math.round(vw * scale));
          canvas.height = Math.max(1, Math.round(vh * scale));
          const ctx = canvas.getContext('2d');
          if (ctx) {
            ctx.drawImage(video, 0, 0, canvas.width, canvas.height);
            const dataUrl = canvas.toDataURL('image/jpeg', 0.8);
            const durMs =
              Number.isFinite(video.duration) && video.duration > 0
                ? Math.round(video.duration * 1000)
                : undefined;
            onCaptured(dataUrl, durMs);
          }
        }
      } catch {}
      cleanup();
    };

    const timeout = setTimeout(cleanup, 3500);

    video.onloadedmetadata = () => {
      const targetTime =
        Number.isFinite(video.duration) && video.duration > 0.2 ? Math.min(0.25, video.duration * 0.1) : 0;
      if (targetTime > 0) {
        try {
          video.currentTime = targetTime;
        } catch {
          drawFrame();
        }
      }
    };

    video.onseeked = drawFrame;
    video.onloadeddata = () => {
      if (!Number.isFinite(video.duration) || video.duration <= 0.2) {
        drawFrame();
      }
    };
    video.onerror = cleanup;
    video.src = tmpUrl;
  }

  $effect(() => {
    const currentSet = new Set(stagedFiles);
    let changed = false;
    const next = new Map(previewMap);

    for (const [file, meta] of next.entries()) {
      if (!currentSet.has(file)) {
        if (meta.objectUrl) URL.revokeObjectURL(meta.objectUrl);
        next.delete(file);
        changed = true;
      }
    }

    for (const file of stagedFiles) {
      if (!next.has(file)) {
        const kind = classifyFile(file);
        if (kind === 'image') {
          next.set(file, { kind, objectUrl: URL.createObjectURL(file) });
        } else if (kind === 'video') {
          next.set(file, { kind });
          captureVideoFrame(file, (thumb, durationMs) => {
            if (!stagedFiles.includes(file)) return;
            const updated = new Map(previewMap);
            const cur = updated.get(file);
            if (cur) {
              updated.set(file, { ...cur, videoThumb: thumb, durationMs });
              previewMap = updated;
            }
          });
        } else {
          next.set(file, { kind });
        }
        changed = true;
      }
    }

    if (changed) {
      previewMap = next;
    }
  });

  onDestroy(() => {
    for (const meta of previewMap.values()) {
      if (meta.objectUrl) URL.revokeObjectURL(meta.objectUrl);
    }
  });

  function autoResize() {
    if (!textareaEl) return;
    textareaEl.style.height = 'auto';
    if (textareaEl.value) textareaEl.style.height = textareaEl.scrollHeight + 'px';
  }

  $effect(() => {
    if (textareaWidth) autoResize();
  });

  function addFiles(list: FileList | File[]) {
    const incoming = Array.from(list);
    if (incoming.length > 0) {
      stagedFiles = [...stagedFiles, ...incoming];
    }
  }

  function removeFile(idx: number) {
    stagedFiles = stagedFiles.filter((_, i) => i !== idx);
    textareaEl?.focus();
  }

  async function handleSubmit() {
    if (sending) return;
    const draft = body;
    const text = draft.trim();
    const files = [...stagedFiles];
    if (!text && files.length === 0) return;

    body = '';
    stagedFiles = [];
    if (textareaEl) textareaEl.style.height = 'auto';
    textareaEl?.focus();
    if (!await onSubmit(text, files)) {
      // Keep any new input entered while the request was in flight.
      body = draft && body ? draft + '\n' + body : draft || body;
      stagedFiles = [...files, ...stagedFiles];
      await tick();
      autoResize();
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
      e.preventDefault();
      handleSubmit();
    }
  }

  function handlePaste(e: ClipboardEvent) {
    const dt = e.clipboardData;
    if (!dt) return;
    const files: File[] = [];
    if (dt.items) {
      for (const item of dt.items) {
        if (item.kind === 'file') {
          const f = item.getAsFile();
          if (f) files.push(f);
        }
      }
    }
    if (files.length === 0 && dt.files?.length) {
      files.push(...Array.from(dt.files));
    }
    if (files.length > 0) {
      e.preventDefault();
      addFiles(files);
    }
  }
  function handleComposerDragOver(e: DragEvent) {
    if (shouldIgnoreFileDrop(e)) {
      e.preventDefault();
      e.stopPropagation();
      if (e.dataTransfer) e.dataTransfer.dropEffect = 'none';
    }
  }

  function handleComposerDrop(e: DragEvent) {
    if (shouldIgnoreFileDrop(e)) {
      e.preventDefault();
      e.stopPropagation();
    }
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  data-wzyrm-part="composer"
  ondragover={handleComposerDragOver}
  ondrop={handleComposerDrop}
  class="bg-[var(--bg-canvas)] px-3 sm:px-5 pb-3 pt-1.5 shrink-0"
>
  {#if progress}
    <div class="mb-2 px-3 py-1.5 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-subtle)] flex items-center justify-between gap-3 text-xs">
      <span class="truncate text-[var(--ink-primary)]">Uploading {progress.filename}</span>
      <div class="flex items-center gap-2 shrink-0">
        <div class="w-28 h-1.5 rounded-full bg-[var(--bg-selected)] overflow-hidden">
          <div
            class="h-full bg-[var(--accent)] transition-[width] duration-100"
            style={`width: ${progress.total > 0 ? Math.round((progress.loaded / progress.total) * 100) : 0}%`}
          ></div>
        </div>
        <span class="font-mono-meta text-[11px] text-[var(--ink-muted)]">
          {progress.total > 0 ? Math.round((progress.loaded / progress.total) * 100) : 0}%
        </span>
      </div>
    </div>
  {/if}

  <div
    class={`rounded-xl border transition ${
      offline
        ? 'bg-[var(--status-warn-soft)] border-[var(--status-warn)]/40'
        : 'bg-[var(--bg-canvas)] border-[var(--border-subtle)] focus-within:border-[var(--accent-border)]'
    }`}
  >
    {#if stagedFiles.length > 0}
      <div class="px-3 pt-2.5 pb-1.5 flex flex-wrap items-center gap-2 max-h-40 overflow-y-auto border-b border-[var(--border-hairline)]">
        {#each stagedFiles as f, idx (`${f.name}-${f.size}-${f.lastModified}-${idx}`)}
          {@const meta = previewMap.get(f)}
          {#if meta?.kind === 'image' && meta.objectUrl}
            <div
              class="group/prev relative w-16 h-16 rounded-lg overflow-hidden border border-[var(--border-subtle)] bg-[var(--bg-subtle)] shrink-0"
              title={`${f.name} (${formatBytes(f.size)})`}
            >
              <img src={meta.objectUrl} alt={f.name} class="w-full h-full object-cover" />
              <div class="absolute inset-x-0 bottom-0 px-1 py-0.5 bg-black/65 text-[9px] font-mono-meta text-white/95 truncate opacity-0 group-hover/prev:opacity-100 transition">
                {f.name}
              </div>
              <button
                type="button"
                onclick={() => removeFile(idx)}
                class="absolute top-1 right-1 w-[18px] h-[18px] rounded-full bg-black/70 hover:bg-black text-white flex items-center justify-center transition cursor-pointer"
                aria-label={`Remove ${f.name}`}
              >
                <Icon name="x" size={11} strokeWidth={2} />
              </button>
            </div>
          {:else if meta?.kind === 'video'}
            <div
              class="group/prev relative w-[88px] h-16 rounded-lg overflow-hidden border border-[var(--border-subtle)] bg-[var(--bg-subtle)] shrink-0"
              title={`${f.name} (${formatBytes(f.size)})`}
            >
              {#if meta.videoThumb}
                <img src={meta.videoThumb} alt={f.name} class="w-full h-full object-cover" />
              {:else}
                <div class="w-full h-full flex flex-col items-center justify-center text-[var(--ink-muted)] px-1.5">
                  <Icon name="video" size={16} />
                  <span class="text-[9px] truncate max-w-full mt-1">{f.name}</span>
                </div>
              {/if}
              <div class="pointer-events-none absolute inset-0 flex items-center justify-center">
                <span class="w-6 h-6 rounded-full bg-black/65 text-white flex items-center justify-center">
                  <Icon name="play" size={10} class="ml-0.5" />
                </span>
              </div>
              <span class="pointer-events-none absolute bottom-1 left-1 px-1 py-0.2 rounded-sm bg-black/70 font-mono-meta text-[9px] text-white">
                {meta.durationMs ? formatDuration(meta.durationMs) : formatBytes(f.size)}
              </span>
              <button
                type="button"
                onclick={() => removeFile(idx)}
                class="absolute top-1 right-1 w-[18px] h-[18px] rounded-full bg-black/70 hover:bg-black text-white flex items-center justify-center transition cursor-pointer"
                aria-label={`Remove ${f.name}`}
              >
                <Icon name="x" size={11} strokeWidth={2} />
              </button>
            </div>
          {:else}
            <div
              class="group/prev relative h-16 max-w-[205px] px-2.5 py-2 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)] flex items-center gap-2 pr-7 shrink-0"
              title={`${f.name} (${formatBytes(f.size)})`}
            >
              <div class="w-8 h-8 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-secondary)] shrink-0">
                <Icon name={meta?.kind === 'audio' ? 'music' : 'file'} size={15} />
              </div>
              <div class="min-w-0">
                <div class="text-xs font-medium text-[var(--ink-primary)] truncate">{f.name}</div>
                <div class="font-mono-meta text-[10px] text-[var(--ink-muted)] mt-0.5">
                  {fileExtension(f.name)} · {formatBytes(f.size)}
                </div>
              </div>
              <button
                type="button"
                onclick={() => removeFile(idx)}
                class="absolute top-1.5 right-1.5 w-5 h-5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] flex items-center justify-center transition cursor-pointer"
                aria-label={`Remove ${f.name}`}
              >
                <Icon name="x" size={12} />
              </button>
            </div>
          {/if}
        {/each}
      </div>
    {/if}

    <div class="flex items-end gap-2 px-2.5 py-2">
      <button
        type="button"
        onclick={() => fileInput?.click()}
        class="w-8 h-8 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] flex items-center justify-center shrink-0 transition cursor-pointer"
        title="Attach files (supports multi-GB chunked upload)"
        aria-label="Attach files"
      >
        <Icon name="plus" size={16} strokeWidth={1.6} />
      </button>

      {#if onRestoreShelf || onOpenShelf}
        {@const shelfAction = onRestoreShelf ? 'Restore shelf' : 'Open shelf window'}
        <button type="button" onclick={onRestoreShelf ?? onOpenShelf} title={shelfAction} aria-label={shelfAction}
          class="w-8 h-8 -ml-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] grid place-items-center shrink-0 cursor-pointer">
          <Icon name="layers" size={16} />
        </button>
      {/if}
      <input
        bind:this={fileInput}
        type="file"
        multiple
        class="hidden"
        oncancel={() => textareaEl?.focus()}
        onchange={(e) => {
          const target = e.currentTarget;
          if (target.files?.length) appendFiles(Array.from(target.files));
          target.value = '';
        }}
      />

      <textarea
        bind:this={textareaEl}
        bind:clientWidth={textareaWidth}
        bind:value={body}
        rows="1"
        placeholder={hint && textareaWidth >= 360 ? `${placeholder} ${hint}` : placeholder}
        oninput={autoResize}
        onkeydown={handleKeydown}
        onpaste={handlePaste}
        class="flex-1 min-w-0 bg-transparent resize-none outline-none text-[13.5px] leading-6 text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] placeholder-shown:whitespace-nowrap placeholder-shown:overflow-hidden placeholder-shown:text-ellipsis max-h-44 py-1"
      ></textarea>

      <button
        type="button"
        disabled={sending || (!body.trim() && stagedFiles.length === 0)}
        onclick={handleSubmit}
        class={`h-8 px-3 inline-flex items-center justify-center rounded-lg text-xs font-medium shrink-0 transition cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed ${
          offline
            ? 'bg-[var(--status-warn)] text-white'
            : 'bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)]'
        }`}
      >
        {sending ? 'Sending...' : offline ? 'Queue' : 'Send'}
      </button>
    </div>
  </div>
</div>
