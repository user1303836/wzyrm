<script module lang="ts">
  import { writable } from 'svelte/store';

  export const activeRecordings = writable(0);
</script>

<script lang="ts">
  import { consumeCaptureEnter, preventRepeatedEnter } from '../lib/hotkeys';
  import { isEditRecentKey } from '../lib/editRecent';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { stripFade } from '../lib/stripFade';
  import { preserveSuffix } from '../lib/filename';
  import ProgressFill from './ProgressFill.svelte';
  import { onDestroy, tick } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import { composerHeights, phoneLayout, visualViewportBounds } from '../lib/mobile';
  import type { UploadProgress } from '../lib/api';
  import { escape } from '../lib/focus';
  import { formatMissingAttachments, type Draft } from '../lib/drafts';
  import type { DraftRecovery } from '../lib/composerDrafts';
  import type { Channel } from '../lib/types';
  import { clipboardFiles, isStagedImage, nameClipboardImages, type SavePosts } from '../lib/stagedFiles';
  import { fileExtension, formatBytes, formatDuration } from '../lib/format';
  import { shouldIgnoreFileDrop } from '../lib/native';
  import ChannelDestPicker from './ChannelDestPicker.svelte';
  import DraftRecoveryRow from './DraftRecoveryRow.svelte';
  import StagedAttachments from './StagedAttachments.svelte';
  import Icon from './Icon.svelte';

  let {
    draft,
    reply = false,
    replyChannel,
    focusShortcut,
    channels = [],
    channel,
    recovery,
    onPick,
    sending = false,
    progress = null,
    offline = false,
    onRestoreShelf,
    onOpenShelf,
    onEditRecent,
    onSubmit
  }: {
    draft: Draft;
    reply?: boolean;
    replyChannel?: Pick<Channel, 'id' | 'slug'>;
    focusShortcut?: string;
    channels?: Channel[];
    channel?: Channel;
    recovery?: DraftRecovery;
    onPick?: (channel: Channel) => void;
    sending?: boolean;
    progress?: UploadProgress | null;
    offline?: boolean;
    onRestoreShelf?: () => void;
    onOpenShelf?: () => void;
    onEditRecent?: () => boolean;
    onSubmit: SavePosts;
  } = $props();

  interface PreviewMeta {
    kind: 'image' | 'video' | 'audio' | 'file';
    objectUrl?: string;
    videoThumb?: string;
    durationMs?: number;
    cancel?: () => void;
  }

  const body = $derived($draft.body);
  const draftWarning = $derived(draft.warning);
  const missingFiles = $derived(draft.missingFiles);
  let copyResult = $state<{ body: string; copied: boolean }>();
  const stagedFiles = $derived($draft.files);
  const placeholder = $derived(reply ? 'Write a reply...' : 'Drop anything...');
  const action = $derived(reply ? 'Reply' : 'Save');
  let composerEl: HTMLDivElement | undefined = $state();
  let recoveryEl: HTMLElement | undefined = $state();
  let progressEl: HTMLDivElement | undefined = $state();
  let stagedEl: HTMLDivElement | undefined = $state();
  let warningEl: HTMLDivElement | undefined = $state();
  let missingFilesEl: HTMLDivElement | undefined = $state();
  let fileInput: HTMLInputElement | undefined = $state();
  let textareaEl: HTMLTextAreaElement | undefined = $state();
  let textareaWidth = $state(0);
  let compactMobile = $state(false);
  let stagedMaxHeight = $state<number | null>(null);
  let textareaMaxHeight = $state<number | null>(null);
  let previewMap = $state<Map<File, PreviewMeta>>(new Map());
  const mobile = new MediaQuery(phoneLayout);
  const hasDraft = $derived(!!body.trim() || stagedFiles.length > 0);
  const recovering = $derived(recovery?.drafts.find(row => row.draft === draft));
  const blocked = $derived(!channel && !reply && !!recovering);
  let attempted = $state(false);
  let picker = $state<ReturnType<typeof ChannelDestPicker>>();
  $effect(() => { if (!blocked) attempted = false; });
  let choosing = $state(false);
  let recording = $state(false);
  type Recorder = typeof import('./VoiceMemoRecorder.svelte').default;
  let VoiceMemoRecorder = $state.raw<Recorder>();
  let MobileAttachSheet = $state.raw<typeof import('./MobileAttachSheet.svelte').default>();
  let recorder = $state<ReturnType<Recorder>>();
  let sheetUnavailable = $state(false);
  let recorderUnavailable = $state(false);
  let loadingRecorder: Promise<void> | undefined;
  let attachButton: HTMLButtonElement;
  let menu = $state<HTMLDivElement>();

  function loadRecorder() {
    return loadingRecorder ??= import('./VoiceMemoRecorder.svelte')
      .then(m => { VoiceMemoRecorder = m.default; })
      .catch(() => { recorderUnavailable = true; });
  }

  $effect(() => {
    if (!mobile.current) return;
    void loadRecorder();
    import('./MobileAttachSheet.svelte')
      .then(m => { MobileAttachSheet = m.default; })
      .catch(() => { sheetUnavailable = true; choosing = false; });
  });

  function menuRows() {
    return Array.from(menu?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? []);
  }

  async function openAttachments(last = false) {
    if (mobile.current && sheetUnavailable) return pickFiles();
    if (!mobile.current) void loadRecorder();
    attachButton.focus({ preventScroll: true });
    choosing = true;
    await tick();
    menuRows().at(last ? -1 : 0)?.focus({ preventScroll: true });
  }

  function closeAttachments() {
    choosing = false;
    attachButton.focus({ preventScroll: true });
  }

  async function recordFromMenu() {
    const opener = menu;
    if (!recorder) {
      await loadRecorder();
      await tick();
    }
    if (!choosing || menu !== opener || !recorder) return;
    closeAttachments();
    void recorder.start();
  }

  function pickFiles(accept = '') {
    closeAttachments();
    if (!fileInput) return;
    fileInput.accept = accept;
    fileInput.click();
  }

  function menuKeydown(e: KeyboardEvent) {
    if (e.key === 'Tab') {
      closeAttachments();
      return;
    }
    if (!menu || !['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) return;
    e.preventDefault();
    const rows = menuRows();
    const index = rows.findIndex(row => row === document.activeElement);
    const next = e.key === 'Home' ? 0 : e.key === 'End' ? rows.length - 1 :
      (index + (e.key === 'ArrowDown' ? 1 : -1) + rows.length) % rows.length;
    rows[next]?.focus({ preventScroll: true });
  }

  $effect(() => {
    if (!choosing || mobile.current) return;
    function outside(e: Event) {
      if (e.target instanceof Node && !menu?.contains(e.target) && !attachButton.contains(e.target)) choosing = false;
    }
    document.addEventListener('pointerdown', outside, true);
    document.addEventListener('focusin', outside);
    return () => {
      document.removeEventListener('pointerdown', outside, true);
      document.removeEventListener('focusin', outside);
    };
  });

  let memoDraft: Draft;
  let memoChannel: string | undefined;
  $effect(() => {
    if (recording && (memoDraft !== draft || memoChannel !== (channel ?? replyChannel)?.id)) recorder?.preserve();
  });

  function startMemo() {
    const origin = draft;
    memoDraft = origin;
    const destination = channel ?? replyChannel;
    memoChannel = destination?.id;
    activeRecordings.update(count => count + 1);
    return (file?: File, preserve = false) => {
      activeRecordings.update(count => count - 1);
      if (file && (preserve || origin !== draft || origin.hasContent || !destination || destination.id !== (channel ?? replyChannel)?.id)) {
        void origin.keepMemo(file, destination);
      } else if (file) {
        addFiles([file]);
        void handleSubmit();
      }
      if (!preserve && origin === draft && !mobile.current) {
        void tick().then(() => file ? focus() : attachButton?.focus({ preventScroll: true }));
      }
    };
  }

  export function focus() {
    textareaEl?.focus();
    if (textareaEl) {
      const len = textareaEl.value.length;
      textareaEl.setSelectionRange(len, len);
    }
  }

  export function appendFiles(files: File[], clipboard = false) {
    addFiles(clipboard ? nameClipboardImages(stagedFiles, files) : files);
    void tick().then(focus);
  }

  export async function appendText(text: string) {
    if (!text) return;
    $draft.body = body && !/\s$/.test(body) ? `${body} ${text}` : `${body}${text}`;
    await tick();
    focus();
  }

  function classifyFile(f: File): 'image' | 'video' | 'audio' | 'file' {
    const t = (f.type || '').toLowerCase();
    const ext = fileExtension(f.name).toLowerCase();
    if (isStagedImage(f)) return 'image';
    if (t.startsWith('audio/')) return 'audio';
    if (t.startsWith('video/') || ['mp4', 'mov', 'webm', 'mkv', 'm4v'].includes(ext)) {
      return 'video';
    }
    if (['wav', 'mp3', 'flac', 'ogg', 'm4a', 'aiff', 'aif', 'aac', 'opus'].includes(ext)) {
      return 'audio';
    }
    return 'file';
  }

  function imagePreviewFailed(file: File, url: string | null) {
    if (!url || previewMap.get(file)?.objectUrl !== url) return;
    URL.revokeObjectURL(url);
    previewMap = new Map(previewMap).set(file, { kind: 'file' });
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
    return cleanup;
  }

  $effect(() => {
    const currentSet = new Set(stagedFiles);
    let changed = false;
    const next = new Map(previewMap);

    for (const [file, meta] of next.entries()) {
      if (!currentSet.has(file)) {
        if (meta.objectUrl) URL.revokeObjectURL(meta.objectUrl);
        meta.cancel?.();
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
          const cancel = captureVideoFrame(file, (thumb, durationMs) => {
            if (!stagedFiles.includes(file)) return;
            const updated = new Map(previewMap);
            const cur = updated.get(file);
            if (cur) {
              updated.set(file, { ...cur, videoThumb: thumb, durationMs });
              previewMap = updated;
            }
          });
          next.set(file, { kind, cancel });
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
      meta.cancel?.();
    }
  });

  function autoResize() {
    if (!textareaEl) return;
    textareaEl.style.height = 'auto';
    if (body) textareaEl.style.height = textareaEl.scrollHeight + 'px';
  }

  $effect(() => {
    if (textareaWidth) autoResize();
  });

  function updateMobileBudget() {
    if (!mobile.current || !composerEl) {
      compactMobile = false;
      stagedMaxHeight = null;
      textareaMaxHeight = null;
      return;
    }
    const { viewportHeight } = visualViewportBounds(composerEl);
    const composeContainer = composerEl.parentElement?.classList.contains('compose-area')
      ? composerEl.parentElement : composerEl;
    const host = composeContainer.parentElement;
    if (!host) return;
    let fixedChrome = 0;
    for (const child of Array.from(host.children)) {
      if (child === composeContainer || child.classList.contains('flex-1')) continue;
      const pos = getComputedStyle(child).position;
      if (pos === 'absolute' || pos === 'fixed') continue;
      fixedChrome += (child as HTMLElement).offsetHeight;
    }
    if (composeContainer !== composerEl) {
      for (const child of Array.from(composeContainer.children)) {
        if (child === composerEl) continue;
        const pos = getComputedStyle(child).position;
        if (pos === 'absolute' || pos === 'fixed') continue;
        fixedChrome += (child as HTMLElement).offsetHeight;
      }
    }
    const available = Math.max(0, host.clientHeight - fixedChrome);
    const compact = viewportHeight < 420;
    const outerPad = compact ? 8 : 18;
    const recoveryChrome = recoveryEl ? recoveryEl.offsetHeight + 4 : 0;
    const progressChrome = progressEl ? progressEl.offsetHeight + 8 : 0;
    const warningChrome = (warningEl ? warningEl.offsetHeight : 0) + (missingFilesEl ? missingFilesEl.offsetHeight : 0);
    const stagedChild = stagedEl?.firstElementChild as HTMLElement | null;
    const stagedHeight = stagedChild ? stagedChild.offsetHeight : stagedEl?.scrollHeight ?? 0;
    const prevMax = textareaMaxHeight;
    const next = composerHeights({
      available,
      viewportHeight,
      outerChrome: outerPad + 2 + recoveryChrome + progressChrome + warningChrome,
      stagedHeight,
      hasStaged: stagedFiles.length > 0
    });
    compactMobile = next.compact;
    stagedMaxHeight = next.stagedMax;
    textareaMaxHeight = next.textareaMax;
    if (textareaEl && prevMax !== null && next.textareaMax < prevMax &&
        document.activeElement === textareaEl && textareaEl.selectionStart === textareaEl.value.length) {
      void tick().then(() => {
        if (textareaEl) textareaEl.scrollTop = textareaEl.scrollHeight;
      });
    }
  }

  $effect(() => {
    const isMobile = mobile.current;
    void recovery?.drafts.length;
    void stagedFiles.length;
    void progress;
    void $draftWarning;
    void $missingFiles.length;
    void body;
    if (!isMobile || !composerEl) {
      compactMobile = false;
      stagedMaxHeight = null;
      textareaMaxHeight = null;
      return;
    }
    updateMobileBudget();
    const frame = composerEl.closest<HTMLElement>('.app-viewport');
    const composeContainer = composerEl.parentElement?.classList.contains('compose-area')
      ? composerEl.parentElement : composerEl;
    const host = composeContainer.parentElement;
    const viewport = window.visualViewport;
    const observer = new ResizeObserver(updateMobileBudget);
    if (frame) observer.observe(frame);
    if (host) observer.observe(host);
    if (stagedEl?.firstElementChild) observer.observe(stagedEl.firstElementChild);
    viewport?.addEventListener('resize', updateMobileBudget);
    viewport?.addEventListener('scroll', updateMobileBudget);
    window.addEventListener('resize', updateMobileBudget);
    window.addEventListener('orientationchange', updateMobileBudget);
    return () => {
      observer.disconnect();
      viewport?.removeEventListener('resize', updateMobileBudget);
      viewport?.removeEventListener('scroll', updateMobileBudget);
      window.removeEventListener('resize', updateMobileBudget);
      window.removeEventListener('orientationchange', updateMobileBudget);
    };
  });

  function addFiles(list: FileList | File[]) {
    const incoming = Array.from(list);
    if (incoming.length > 0) {
      $draft.files = [...stagedFiles, ...incoming];
    }
  }

  function removeFile(idx: number) {
    $draft.files = stagedFiles.filter((_, i) => i !== idx);
    textareaEl?.focus();
  }

  async function copyDraft() {
    const text = body;
    const copied = await copyTextWithFallback(text);
    if (body !== text) return;
    copyResult = { body: text, copied };
    if (!copied) {
      textareaEl?.focus();
      textareaEl?.select();
    }
  }

  async function handleSubmit() {
    textareaEl?.focus();
    if (blocked) {
      attempted = true;
      return;
    }
    await draft.submit(onSubmit, true);
  }

  function handleKeydown(e: KeyboardEvent) {
    if (isEditRecentKey(e, body, stagedFiles.length > 0 || $missingFiles.length > 0) &&
        !recording && !recovering && onEditRecent?.()) {
      e.preventDefault();
      return;
    }
    if (consumeCaptureEnter(e)) void handleSubmit();
  }

  function handlePaste(e: ClipboardEvent) {
    const dt = e.clipboardData;
    if (!dt) return;
    const files = clipboardFiles(dt);
    if (files.length > 0) {
      e.preventDefault();
      addFiles(nameClipboardImages(stagedFiles, files));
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

<svelte:window onpagehide={() => draft.flush()} />

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  bind:this={composerEl}
  data-wzyrm-part="composer"
  class:mobile={mobile.current}
  class:compact={compactMobile}
  ondragover={handleComposerDragOver}
  ondrop={handleComposerDrop}
  class="bg-[var(--bg-canvas)] px-3 sm:px-5 pb-3 pt-1.5 flex flex-col min-h-0"
>
  {#if recovery?.drafts.length}
    <section bind:this={recoveryEl} class="recovery" aria-label="Unsent drafts">
      {#each recovering ? [recovering] : recovery.drafts as row (row.draft)}
        <DraftRecoveryRow {row} {recovery} {channel} {reply} active={!!recovering} {attempted}
          onFocus={async choose => {
            await tick();
            if (choose) picker?.show();
            else focus();
          }} />
      {/each}
    </section>
  {/if}
  {#if progress}
    {@const percent = progress.total > 0 ? Math.round((progress.loaded / progress.total) * 100) : 0}
    <div bind:this={progressEl} class="mb-2 px-3 py-1.5 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-subtle)] flex items-center justify-between gap-3 text-xs shrink-0">
      <span class="truncate text-[var(--ink-primary)]">Uploading {progress.filename}</span>
      <div class="flex items-center gap-2 shrink-0">
        <div class="w-28 h-1.5 rounded-full bg-[var(--bg-selected)] overflow-hidden">
          {#key progress.filename}<ProgressFill {percent} />{/key}
        </div>
        <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] w-[4ch] text-end">
          {percent}%
        </span>
      </div>
    </div>
  {/if}

  <div
    class={`composer-face border transition flex flex-col min-h-0 ${
      offline
        ? 'bg-[var(--status-warn-soft)] border-[var(--status-warn)]/40'
        : 'bg-[var(--bg-canvas)] border-[var(--border-subtle)] focus-within:border-[var(--accent-border)]'
    }`}
  >
    {#if stagedFiles.length > 0}
      <div bind:this={stagedEl} class="staged-scroll" style:max-height={stagedMaxHeight !== null ? `${stagedMaxHeight}px` : undefined}>
      <StagedAttachments bind:files={$draft.files} bind:split={$draft.split}>
        {#snippet children(f, idx)}
          {@const meta = previewMap.get(f)}
          {#if meta?.kind === 'image' && meta.objectUrl}
            <div
              class="group/prev relative w-16 h-16 rounded-lg overflow-hidden border border-[var(--border-subtle)] bg-[var(--bg-subtle)] shrink-0"
              title={`${f.name} (${formatBytes(f.size)})`}
            >
              <img use:stripFade src={meta.objectUrl} alt={f.name} draggable="false" class="w-full h-full object-cover"
                onerror={(event) => imagePreviewFailed(f, event.currentTarget.getAttribute('src'))} />
              <div class="absolute inset-x-0 bottom-0 px-1 py-0.5 bg-[var(--media-badge-bg)] text-[9px] font-mono-meta text-[var(--media-badge-ink)] truncate opacity-0 group-hover/prev:opacity-100 transition">
                {f.name}
              </div>
              <button
                type="button"
                onclick={() => removeFile(idx)}
                class="absolute top-1 right-1 w-[18px] h-[18px] rounded-full bg-[var(--media-badge-bg)] hover:bg-[var(--bg-media)] text-[var(--media-control-ink)] flex items-center justify-center transition cursor-pointer"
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
                <img use:stripFade src={meta.videoThumb} alt={f.name} draggable="false" class="w-full h-full object-cover" />
              {:else}
                <div class="w-full h-full flex flex-col items-center justify-center text-[var(--ink-muted)] px-1.5">
                  <Icon name="video" size={16} />
                  <span class="text-[9px] truncate max-w-full mt-1">{f.name}</span>
                </div>
              {/if}
              <div class="pointer-events-none absolute inset-0 flex items-center justify-center">
                <span class="w-6 h-6 rounded-full bg-[var(--media-badge-bg)] text-[var(--media-control-ink)] flex items-center justify-center">
                  <Icon name="play" size={10} />
                </span>
              </div>
              <span class="pointer-events-none absolute bottom-1 left-1 px-1 py-0.2 rounded-sm bg-[var(--media-badge-bg)] font-mono-meta text-[9px] text-[var(--media-badge-ink)]">
                {meta.durationMs ? formatDuration(meta.durationMs) : formatBytes(f.size)}
              </span>
              <button
                type="button"
                onclick={() => removeFile(idx)}
                class="absolute top-1 right-1 w-[18px] h-[18px] rounded-full bg-[var(--media-badge-bg)] hover:bg-[var(--bg-media)] text-[var(--media-control-ink)] flex items-center justify-center transition cursor-pointer"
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
                <div class="text-xs font-medium text-[var(--ink-primary)] truncate" use:preserveSuffix={f.name}>{f.name}</div>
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
        {/snippet}
      </StagedAttachments>
      </div>
    {/if}

    {#if $missingFiles.length > 0 && stagedFiles.length === 0}
      <div bind:this={missingFilesEl} class="draft-warning" data-missing-attachments role="status">
        <span>{formatMissingAttachments($missingFiles)}</span>
        <button type="button" onclick={() => draft.dismissMissingFiles()}>Dismiss</button>
      </div>
    {/if}

    {#if $draftWarning && body}
      <div bind:this={warningEl} class="draft-warning" data-draft-warning={$draftWarning} role="alert">
        <span>
          {#if $draftWarning === 'conflict'}Another window saved a different draft. Copy this text before leaving.
          {:else if $draftWarning === 'limit'}This draft is too long to recover in full. Copy it before leaving.
          {:else if $draftWarning === 'evicted'}This draft is only in this tab because newer drafts used local storage. Copy it before leaving.
          {:else}Couldn’t save this draft on this device. Copy it before leaving.{/if}
        </span>
        <button type="button" onclick={copyDraft}>
          {copyResult?.body === body ? (copyResult.copied ? 'Copied' : 'Copy manually') : 'Copy text'}
        </button>
      </div>
    {/if}

    <div class="composer-row">
      <input
        bind:this={fileInput}
        type="file"
        multiple
        class="hidden"
        oncancel={() => attachButton.focus({ preventScroll: true })}
        onchange={(e) => {
          const target = e.currentTarget;
          if (target.files?.length) {
            addFiles(target.files);
            if (!mobile.current) focus();
          }
          target.value = '';
        }}
      />
      <div class="draft" hidden={recording}>
        <button type="button" class="attach" bind:this={attachButton}
          aria-haspopup={mobile.current ? 'dialog' : 'menu'} aria-expanded={choosing}
          data-tip aria-label="Attach files"
          onclick={() => choosing ? closeAttachments() : openAttachments()}
          onkeydown={e => {
            if (!mobile.current && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
              e.preventDefault();
              void openAttachments(e.key === 'ArrowUp');
            }
          }}>
          <Icon name="plus" size={mobile.current ? 19 : 16} />
        </button>

        {#if choosing}
          {#if mobile.current && MobileAttachSheet}
            <MobileAttachSheet onClose={closeAttachments} onChoose={pickFiles} />
          {:else if !mobile.current}
            <div bind:this={menu} use:escape={closeAttachments} class="attach-menu menu-surface"
              data-wzyrm-context-menu role="menu" aria-label="Attachments" tabindex="-1" onkeydown={menuKeydown}>
              <button type="button" role="menuitem" tabindex="-1" onclick={() => pickFiles()}>
                <Icon name="upload" /> Upload a File
              </button>
              <button type="button" role="menuitem" tabindex="-1" disabled={recorderUnavailable}
                onclick={recordFromMenu}>
                <Icon name="mic" /> {recorderUnavailable ? 'Recorder unavailable' : 'Record Voice Memo'}
              </button>
            </div>
          {/if}
        {/if}

        {#if onRestoreShelf || onOpenShelf}
          {@const shelfAction = onRestoreShelf ? 'Restore shelf' : 'Open shelf window'}
          <button type="button" onclick={onRestoreShelf ?? onOpenShelf} data-tip aria-label={shelfAction}
            class="attach -ml-1">
            <Icon name="layers" size={16} />
          </button>
        {/if}

        <textarea
          bind:this={textareaEl}
          bind:clientWidth={textareaWidth}
          bind:value={$draft.body}
          rows="1"
          {placeholder}
          data-tip={focusShortcut ? 'Focus composer' : undefined} data-shortcut={focusShortcut}
          aria-label={reply ? 'Write a reply' : 'Drop anything'}
          onkeydown={handleKeydown}
          onpaste={handlePaste}
          style:max-height={mobile.current && textareaMaxHeight !== null ? `${textareaMaxHeight}px` : undefined}
          class="flex-1 min-w-0 bg-transparent resize-none outline-none text-[13.5px] leading-6 text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] placeholder-shown:whitespace-nowrap placeholder-shown:overflow-hidden placeholder-shown:text-ellipsis max-h-44 py-1"
        ></textarea>

        {#if onPick && !reply}
          <ChannelDestPicker bind:this={picker} {channels} {channel} onPick={(ch) => { onPick(ch); void tick().then(focus); }} />
        {/if}
        {#if !mobile.current || (hasDraft && !blocked)}
          <button type="button" class="send" disabled={!hasDraft || blocked} onclick={handleSubmit} onkeydown={preventRepeatedEnter}
            data-tip={offline && !reply ? 'Save to Outbox' : action} data-shortcut="Enter" aria-label={action} aria-busy={sending && !hasDraft}>
            {action}
          </button>
        {/if}
      </div>
      {#if VoiceMemoRecorder}
        <VoiceMemoRecorder bind:this={recorder} bind:active={recording} showMic={mobile.current && !hasDraft}
          attach={hasDraft} {offline} disabled={false} onStart={startMemo} />
      {/if}
    </div>
  </div>
</div>

<style>
  .staged-scroll {
    flex: 0 1 auto;
    min-height: 0;
    overflow-y: auto;
    overscroll-behavior: contain;
  }
  .recovery {
    flex: none;
    max-height: min(9rem, 25dvh);
    overflow-y: auto;
    margin-bottom: 4px;
    container-type: inline-size;
  }
  .draft-warning {
    display: flex;
    flex: none;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 10px 0;
    font-size: 12px;
    color: var(--ink-secondary);
  }
  .draft-warning span {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .draft-warning button {
    flex: none;
    color: var(--accent);
    cursor: pointer;
    font-weight: 500;
  }
  .composer-row {
    display: flex;
    align-items: flex-end;
    gap: 8px;
    padding: 8px 10px;
    position: relative;
  }
  .draft:not([hidden]) { display: contents; }
  .composer-row button {
    display: flex;
    align-items: center;
    justify-content: center;
    flex: none;
    height: 32px;
    border-radius: var(--radius-control);
    cursor: pointer;
    transition: background-color 120ms;
  }
  .composer-row button:disabled { opacity: .4; cursor: default; }
  .composer-row button:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
  .composer-face { border-radius: var(--wzyrm-composer-radius, var(--radius-overlay)); }
  .attach { width: 32px; color: var(--ink-secondary); }
  .attach:hover, .attach[aria-expanded="true"] { background: var(--bg-hover); color: var(--ink-primary); }
  .attach-menu {
    position: absolute;
    bottom: calc(100% + 7px);
    left: 0;
    padding: 4px;
    min-width: 204px;
    z-index: 30;
    --menu-origin: left bottom;
    border-radius: var(--radius-overlay);
  }
  .attach-menu button {
    justify-content: flex-start;
    width: 100%;
    gap: 10px;
    padding-inline: 10px;
    color: var(--ink-primary);
    font-size: 13px;
    letter-spacing: -.005em;
  }
  .attach-menu button :global(svg) { color: var(--ink-secondary); }
  .attach-menu button:is(:hover, :focus-visible):enabled { background: var(--bg-hover); outline: none; }
  .send {
    padding-inline: 12px;
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
    font-size: 12px;
    font-weight: 500;
  }
  .send:hover:enabled { background: var(--action-primary-hover); }
  .composer-row .send:disabled { opacity: 1; color: var(--ink-secondary); background: var(--bg-subtle); }
  .mobile .composer-row { padding: 4px; gap: 4px; }
  .mobile .composer-row textarea { margin-bottom: 6px; font-size: 16px; max-height: min(11rem, 30dvh); }
  .mobile .composer-face:has(.composer-row textarea:focus-visible) {
    outline: 2px solid var(--accent);
    outline-offset: -1px;
    & .composer-row textarea:focus-visible { outline: none !important; }
  }
  .mobile .composer-row .attach { width: 44px; height: 44px; border-radius: 50%; padding: 0; }
  .mobile .composer-row .send { height: 44px; }
  @media (prefers-reduced-motion: no-preference) {
    .mobile .composer-row .send { animation: fadeSlideUp 120ms ease-out; }
  }
  .mobile.compact { padding-block: 3px 5px; }
  .mobile.compact :global([data-wzyrm-part="staged-attachments"] .modes) { margin: 5px 10px 0; }
  .mobile.compact :global([data-wzyrm-part="staged-attachments"] .strip) { padding: 5px 10px; }
  @media (height < 420px) {
    .mobile { padding-block: 3px 5px; }
  }
  @media (max-width: 359px) {
    .composer-row { gap: 4px; }
    .composer-row textarea::placeholder { font-size: 13px; }
  }
</style>
