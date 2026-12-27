<script lang="ts">
  import { isCompositionKey } from '../lib/hotkeys';
  import { tabDumpCount } from '../lib/tabResume';
  import { thumbnailSource } from '../lib/imagePreview';
  import { preserveSuffix } from '../lib/filename';
  import { copyFeedback } from '../lib/copyFeedback';
  import { channelLabel } from '../lib/channels';
  import { audioEngine, sampleEditor } from '../lib/audioEngine';
  import AudioWave from './AudioWave.svelte';
  import { onDestroy, tick } from 'svelte';
  import { SvelteMap } from 'svelte/reactivity';
  import { autofocus, escape, focusPanel, rovingList } from '../lib/focus';
  import { browserNoteStorage, createNoteEditor, noteDraftKey, type NoteEditor } from '../lib/noteEditor';
  import TagInput from './TagInput.svelte';
  import { fileTags, hasTag, matchedAttachments } from '../lib/tags';
  import type {
    Attachment,
    AttachmentMetadataResponse,
    AttachmentMetadata,
    Item
  } from '../lib/types';
  import { fetchAttachmentMetadata, resolveAssetUrl } from '../lib/api';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { extractNormalizedExt } from '../lib/fileIcons';
  import { fileExtension, formatBytes, formatDuration, formatTimeExact } from '../lib/format';
  import { openButtonMenu } from '../lib/contextMenu';
  import type { HubPinControl } from '../lib/hubPins';
  import { openWithActions } from '../lib/openWith';
  import { attachmentDragProps, fileManagerRevealLabel, isTauri, openExternalUrl } from '../lib/native';
  import FileTypeIcon from './FileTypeIcon.svelte';
  import Icon from './Icon.svelte';
  import RenameAttachment, { type RenameDraft } from './RenameAttachment.svelte';
  import TagLabel from './TagLabel.svelte';
  import { postActionLabels } from '../lib/actionLabels';
  import { getImportMeta } from '../lib/discordImport';
  import { safeExternalLink } from '../lib/externalLink';

  let {
    item,
    libraryId,
    selectedAttachments,
    selectedAttId,
    onSelectAttachment,
    edit,
    editor,
    getHubPin,
    onClose,
    onTogglePin,
    onSaveNote,
    onAddTag,
    onRemoveTag,
    onAddAttachmentTag,
    onRemoveAttachmentTag,
    onJumpChannel,
    onAroundTime,
    onClickTag,
    onSearchExtension,
    onSearchColor,
    onOpenLightbox,
    onOpenTabDump,
    onDownloadAttachment,
    onRevealAttachment,
    onRemoveFile,
    onRenameAttachment,
    onDeletePost,
    onShareFile,
    onToast
  }: {
    item: Item | null;
    libraryId: string | null;
    selectedAttachments: Attachment[];
    selectedAttId: string | null;
    onSelectAttachment: (attachmentId: string) => void;
    edit?: { field: 'tag' | 'note' };
    editor?: NoteEditor;
    getHubPin: (item: Item, att: Attachment) => HubPinControl | null;
    onClose: () => void;
    onTogglePin: (item: Item) => void;
    onSaveNote: (item: Item, nextBody: string, expected: string) => Promise<{ conflict: string } | 'superseded' | void>;
    onAddTag: (item: Item, tags: string[]) => void;
    onRemoveTag: (item: Item, tag: string) => void;
    onAddAttachmentTag: (item: Item, file: Attachment, tags: string[]) => void;
    onRemoveAttachmentTag: (item: Item, file: Attachment, tag: string) => void;
    onJumpChannel: (slug: string) => void;
    onAroundTime: (item: Item) => void;
    onClickTag: (tag: string) => void;
    onSearchExtension: (ext: string) => void;
    onSearchColor: (hex: string) => void;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onOpenTabDump?: (item: Item) => void;
    onDownloadAttachment: (att: Attachment) => void;
    onRevealAttachment: (att: Attachment) => void;
    onRemoveFile: (att: Attachment, item: Item) => void;
    onRenameAttachment: (id: string, name: string, itemId: string) => Promise<void>;
    onDeletePost: (item: Item) => void;
    onShareFile: (att: Attachment) => void;
    onToast?: (msg: string) => void;
  } = $props();

  let scroller = $state<HTMLDivElement>();
  let failedThumb = $state('');
  let switcher = $state<HTMLDivElement>();
  const fallbackNote = createNoteEditor({ storage: browserNoteStorage() });
  const note = $derived(editor ?? fallbackNote);
  const noteKey = $derived(item ? noteDraftKey(libraryId, item.id) : '');
  const drafts = $derived.by(() => ({
    libraryId, names: new Map<string, RenameDraft>(), tags: new SvelteMap<string, string>()
  }));
  const tagKey = $derived(JSON.stringify([item?.id, selectedAttId]));
  let disposed = false;
  let noteSavedFlash = $state(false);
  let addingTag = $state(false);
  let noteInput: HTMLTextAreaElement | undefined = $state();
  let tagInput: TagInput | undefined = $state();
  let savedTimer: ReturnType<typeof setTimeout>;

  let loadingMeta = $state(false);
  let details = $state.raw<AttachmentMetadataResponse>();

  let ocrExpanded = $state(false);

  const attachments = $derived(item?.attachments ?? []);
  const activeAttachment = $derived.by((): Attachment | null => {
    if (attachments.length === 0) return null;
    if (selectedAttId) {
      const found = attachments.find((a) => a.id === selectedAttId);
      return found ?? null;
    }
    return item ? matchedAttachments(item)[0] ?? null : null;
  });

  const effectiveAtt = $derived(
    details && activeAttachment && details.attachment.id === activeAttachment.id
      ? { ...details.attachment, ...activeAttachment }
      : activeAttachment
  );
  const fileTarget = $derived(selectedAttId ? effectiveAtt : null);
  const showFileTags = $derived(!!fileTarget || !!effectiveAtt?.tags?.length);
  const activeId = $derived(activeAttachment?.id);
  const audioActive = $derived($audioEngine.current?.file.id === activeId);
  const audioPlaying = $derived(audioActive && $audioEngine.playing);

  $effect(() => {
    if (activeId) switcher?.querySelector('[aria-pressed="true"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  });

  const effectiveMeta = $derived<AttachmentMetadata>(
    details?.metadata ?? effectiveAtt?.metadata ?? {}
  );

  const firstLink = $derived(item?.links?.find(link => link.id === effectiveMeta.source_link_id) ?? item?.links?.[0] ?? null);
  const credits = $derived([
    ['Title', effectiveMeta.source_title],
    ['Creator', effectiveMeta.source_creator],
    ['Details', effectiveMeta.source_detail],
    ['License', effectiveMeta.source_license]
  ].filter(([, value]) => !!value));
  const isTabDump = $derived(item?.metadata?.kind === 'tab_dump');
  const attExt = $derived(
    effectiveAtt?.filename.includes('.')
      ? extractNormalizedExt(effectiveAtt.filename)
      : ''
  );
  const locData = $derived(details?.location);
  const effectiveLocalPath = $derived(
    (locData?.exists_on_hub && locData.local_path) || effectiveAtt?.linked_path || null
  );

  $effect(() => note.open(noteKey, item?.body ?? ''));

  $effect(() => {
    if (!noteKey) return;
    void selectedAttId;
    addingTag = noteSavedFlash = ocrExpanded = false;
    failedThumb = '';
    if (scroller) scroller.scrollTop = 0;
  });

  $effect(() => {
    const request = edit;
    if (!request) return;
    if (request.field === 'tag') addingTag = true;
    void tick().then(() => {
      if (edit !== request) return;
      if (request.field === 'tag') tagInput?.focus();
      else if (noteInput) autofocus(noteInput, 'end');
    });
  });

  const metadataKey = $derived(activeId && JSON.stringify([libraryId, activeId, item?.seq, item?.channel_slug, activeAttachment?.filename]));
  $effect(() => {
    const id = activeId;
    details = undefined;
    loadingMeta = !!id;
    if (!id || !metadataKey) return;
    const request = new AbortController();
    fetchAttachmentMetadata(id, request.signal)
      .then(result => { if (!request.signal.aborted) details = result; })
      .catch(() => {}) // The post still supplies basic file details while offline.
      .finally(() => { if (!request.signal.aborted) loadingMeta = false; });
    return () => request.abort();
  });

  onDestroy(() => {
    disposed = true;
    clearTimeout(savedTimer);
  });

  function auditionAudio(seconds?: number) {
    if (!item || !effectiveAtt) return;
    const target = { item, file: effectiveAtt };
    if (seconds === undefined) audioEngine.toggle(target);
    else void audioEngine.play(target, seconds);
  }

  async function saveNoteIfChanged(replace = false) {
    const target = item;
    const library = libraryId;
    if (!target || $note.key !== noteKey) return;
    try {
      let superseded = false;
      const saved = await note.save(async (body, expected) => {
        if (library !== libraryId) throw new Error('Library changed');
        const result = await onSaveNote(target, body, expected);
        superseded = result === 'superseded';
        if (result !== 'superseded') return result;
      }, replace);
      if (superseded && !disposed && item?.id === target.id && library === libraryId) {
        note.open(noteKey, item.body);
        return;
      }
      if (!saved || disposed) return;
      noteSavedFlash = true;
      clearTimeout(savedTimer);
      savedTimer = setTimeout(() => (noteSavedFlash = false), 1400);
    } catch {
      if (!disposed) onToast?.('Note not saved. Your edits are still in Inspector.');
    }
  }

  function cancelNote() {
    note.cancel($note.conflict ?? item?.body ?? '');
    noteInput?.blur();
  }

  async function copyVal(event: MouseEvent, value: string) {
    const done = copyFeedback(event);
    if (value && await copyTextWithFallback(value, item?.id, effectiveAtt?.id)) done();
    else onToast?.('Copy failed');
  }

  function formatFullDate(iso?: string): string {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '';
    return d.toLocaleString(undefined, {
      month: 'short',
      day: 'numeric',
      year: 'numeric',
      hour: 'numeric',
      minute: '2-digit'
    });
  }

  function formatSampleRate(hz?: number): string {
    if (!hz || hz <= 0) return '';
    const khz = hz / 1000;
    return Number.isInteger(khz) ? `${khz} kHz` : `${khz.toFixed(1)} kHz`;
  }

  function formatBitrate(bps?: number): string {
    if (!bps || bps <= 0) return '';
    if (bps >= 1_000_000) return `${(bps / 1_000_000).toFixed(1)} Mbps`;
    return `${Math.round(bps / 1000)} kbps`;
  }

  function formatChannels(ch?: number): string {
    if (!ch || ch <= 0) return '';
    if (ch === 1) return 'Mono';
    if (ch === 2) return 'Stereo';
    return `${ch} ch`;
  }

  function formatFps(fps?: number): string {
    if (!fps || fps <= 0) return '';
    const rounded = Math.round(fps * 100) / 100;
    return `${Number.isInteger(rounded) ? rounded : rounded.toFixed(2).replace(/0$/, '')} fps`;
  }

  function storageLabel(att: Attachment): string {
    if (att.storage_backend === 's3') return 'S3 / R2';
    if (att.storage_mode === 'linked') return att.source_offline ? 'Linked (offline)' : 'Linked';
    if (att.storage_mode === 'cow_clone') return 'Local · CoW';
    return 'Local';
  }

  const friendlyTypeLabel = $derived.by(() => {
    if (!effectiveAtt) return '';
    const ft = typeof effectiveMeta.friendly_type === 'string' ? effectiveMeta.friendly_type.trim() : '';
    if (ft && attExt) return `${ft} (.${attExt})`;
    if (ft) return ft;
    if (effectiveMeta.format && attExt) return `${effectiveMeta.format} (.${attExt})`;
    if (attExt) return `.${attExt.toUpperCase()} File`;
    return effectiveAtt.mime_type || '';
  });

  const dominantColors = $derived.by((): string[] => {
    const raw = effectiveMeta.dominant_colors;
    if (!Array.isArray(raw)) return [];
    return raw.filter((c): c is string => typeof c === 'string' && /^#[0-9a-fA-F]{6}$/.test(c));
  });

  const sampleRateVal = $derived(effectiveMeta.sample_rate || effectiveAtt?.sample_rate || 0);
  const bitDepthVal = $derived(effectiveMeta.bit_depth || effectiveAtt?.bit_depth || 0);
  const channelsVal = $derived(effectiveMeta.channels || effectiveAtt?.audio_channels || 0);
  const importMeta = $derived(getImportMeta(item));
  const importSourceLabel = $derived.by(() => {
    if (!importMeta) return '';
    const parts: string[] = [];
    if (importMeta.guild_name) parts.push(importMeta.guild_name);
    if (importMeta.channel_name) parts.push(`#${importMeta.channel_name}`);
    if (importMeta.thread_name) parts.push(importMeta.thread_name);
    if (parts.length) return `Discord · ${parts.join(' / ')}`;
    return importMeta.provider === 'discord' ? 'Discord' : importMeta.provider || 'Import';
  });
  const importJumpUrl = $derived.by(() => {
    const raw = (importMeta?.jump_url || importMeta?.original_url || '').trim();
    return raw && safeExternalLink(raw) ? raw : '';
  });
  const importReactions = $derived(
    (importMeta?.reactions ?? []).filter((r) => Boolean(r && (r.emoji || r.name) && r.count > 0))
  );
  const hasSourceSection = $derived(
    Boolean(credits.length || firstLink || item?.source_device || importMeta || (item && item.author_kind !== 'user'))
  );
  const hubPin = $derived(effectiveAtt && item ? getHubPin(item, effectiveAtt) : null);
  const tauriActive = $derived(isTauri());
</script>

{#snippet fileTitle(file: Attachment)}
  {#if item?._queued}
    <span class="text-[12.5px] font-medium break-all">{file.filename}</span>
  {:else}
    {#key JSON.stringify([libraryId, file.id])}
      {@const cache = drafts}
      <RenameAttachment {file} inline onSave={onRenameAttachment} drafts={cache.names}
        onBackgroundError={message => { if (!disposed && cache.libraryId === libraryId) onToast?.(message); }} />
    {/key}
  {/if}
{/snippet}

{#if item}
  <aside
    tabindex="-1"
    use:focusPanel={'drawer'}
    use:rovingList={'button, a[href]'}
    data-wzyrm-part="inspector-drawer"
    class="workspace-drawer w-[348px] lg:w-[364px]"
    aria-label="Item inspector"
  >
    <div class="workspace-header px-3.5 gap-2" data-tauri-drag-region>
      <div class="flex items-center gap-2 min-w-0">
        <Icon name="info" size={14} class="text-[var(--ink-secondary)]" />
        <span class="text-[13.5px] font-semibold tracking-[-0.01em] text-[var(--ink-primary)] truncate">
          Inspector
        </span>
      </div>

      <div class="flex items-center gap-0.5 shrink-0">
        {#if !item._queued}
          <button
            type="button"
            onclick={() => onTogglePin(item)}
            class={`p-1.5 rounded-md hover:bg-[var(--bg-hover)] transition cursor-pointer ${
              item.pinned ? 'text-[var(--accent)]' : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
            }`}
            data-tip
            aria-label={postActionLabels(attachments.length, item.pinned).pin}
          >
            <Icon name={item.pinned ? 'pin-filled' : 'pin'} size={14} />
          </button>
        {/if}

        {#if effectiveAtt && !item._queued}
          <button type="button" onclick={() => onShareFile(effectiveAtt)}
            class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
            title="Share this file" aria-label="Share this file"><Icon name="share" size={14} /></button>
        {/if}
        {#if effectiveAtt && !effectiveAtt.source_offline}
          {#if tauriActive}
            {#if !item._queued}
              {@const editor = openWithActions(effectiveAtt, onToast)}
              <button type="button" aria-label={editor.labels.menu} aria-haspopup="menu" data-tip={editor.labels.description}
                onclick={(e) => openButtonMenu(e.currentTarget, [editor.editors])}
                class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer">
                <Icon name="app-window" size={14} />
              </button>
            {/if}
            <button
              type="button"
              onclick={() => onRevealAttachment(effectiveAtt)}
              class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
              data-tip
              aria-label={fileManagerRevealLabel()}
            >
              <Icon name="folder-open" size={14} />
            </button>
          {/if}
          <button
            type="button"
            onclick={() => onDownloadAttachment(effectiveAtt)}
            class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
            data-tip="Download to this device"
            aria-label={`Download ${effectiveAtt.filename} to this device`}
          >
            <Icon name="download" size={14} />
          </button>
        {/if}

        <button
          type="button"
          onclick={onClose}
          class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
          data-shortcut="Esc"
          aria-label="Close inspector"
        >
          <Icon name="x" size={14} />
        </button>
      </div>
    </div>

    <div bind:this={scroller} class="flex-1 overflow-y-auto p-3.5 space-y-4 text-xs">
      <!-- Attachment switcher when item has >1 attachment -->
      {#if attachments.length > 1}
        <div bind:this={switcher} class="flex items-center gap-1 overflow-x-auto pb-0.5">
          {#each attachments as att (att.id)}
            <button
              type="button"
              onclick={() => onSelectAttachment(att.id)}
              aria-pressed={activeId === att.id}
              class={`shrink-0 px-2 py-1 rounded-md border font-mono-meta text-[10.5px] transition cursor-pointer whitespace-nowrap max-w-[140px] truncate ${
                activeId === att.id
                  ? 'border-[var(--accent-border)] bg-[var(--accent-soft)] text-[var(--ink-primary)] font-medium'
                  : 'border-[var(--border-hairline)] bg-[var(--bg-subtle)] text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
              }`}
            >
              <span class="block truncate" use:preserveSuffix={att.filename}>{att.filename}</span>
            </button>
          {/each}
        </div>
      {/if}

      <!-- Top Preview Header -->
      {#if effectiveAtt}
        {#if effectiveAtt.kind === 'image'}
          {@const thumbnail = thumbnailSource(effectiveAtt)}
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)] overflow-hidden relative group">
            <button
              type="button"
              {...attachmentDragProps(effectiveAtt, onToast, selectedAttachments)}
              onclick={() => onOpenLightbox(effectiveAtt, item)}
              class="w-full block cursor-zoom-in"
              aria-label={`Open ${effectiveAtt.filename} in Lightbox`}
            >
              {#if thumbnail && thumbnail !== failedThumb}
                <img
                  src={resolveAssetUrl(thumbnail)}
                  alt={effectiveAtt.filename}
                  draggable="false"
                  onerror={() => failedThumb = thumbnail}
                  class="w-full max-h-[210px] object-contain bg-[var(--bg-subtle)] block"
                />
              {:else}
                <span class="flex h-24 items-center justify-center"><Icon name="image" size={18} /></span>
              {/if}
            </button>
            <span class="pointer-events-none absolute top-2 right-2 font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--media-badge-bg)] text-[var(--media-badge-ink)] uppercase">
              {effectiveMeta.format || fileExtension(effectiveAtt.filename)}
            </span>
          </div>
          <div class="-mt-2">{@render fileTitle(effectiveAtt)}</div>
        {:else if effectiveAtt.kind === 'video'}
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-media)] overflow-hidden relative">
            <button
              type="button"
              {...attachmentDragProps(effectiveAtt, onToast, selectedAttachments)}
              onclick={() => onOpenLightbox(effectiveAtt, item)}
              class="w-full block cursor-zoom-in relative"
              aria-label={`Preview ${effectiveAtt.filename}`}
            >
              {#if effectiveAtt.thumb_url}
                <img
                  src={resolveAssetUrl(effectiveAtt.thumb_url)}
                  alt={effectiveAtt.filename}
                  draggable="false"
                  class="w-full max-h-[196px] object-contain bg-[var(--bg-media)] block"
                />
              {:else}
                <div class="h-32 flex items-center justify-center text-[var(--media-control-ink)] opacity-60">
                  <Icon name="video" size={24} />
                </div>
              {/if}
              <div class="pointer-events-none absolute inset-0 flex items-center justify-center">
                <span class="w-9 h-9 rounded-full bg-[var(--media-badge-bg)] border border-[var(--media-badge-border)] text-[var(--media-control-ink)] flex items-center justify-center">
                  <Icon name="play" size={14} />
                </span>
              </div>
              <div class="pointer-events-none absolute top-2 right-2 flex items-center gap-1">
                {#if effectiveAtt.duration_ms}
                  <span class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--media-badge-bg)] text-[var(--media-badge-ink)]">
                    {formatDuration(effectiveAtt.duration_ms)}
                  </span>
                {/if}
                <span class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--media-badge-bg)] text-[var(--media-badge-ink)] uppercase">
                  {fileExtension(effectiveAtt.filename)}
                </span>
              </div>
            </button>
          </div>
          <div class="-mt-2">{@render fileTitle(effectiveAtt)}</div>
        {:else if effectiveAtt.kind === 'audio'}
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/70 p-3 space-y-2.5">
            <div class="flex items-center gap-2.5 min-w-0">
              <button
                type="button"
                disabled={effectiveAtt.source_offline}
                onclick={() => auditionAudio()}
                class="w-9 h-9 rounded-full bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] flex items-center justify-center shrink-0 transition cursor-pointer disabled:opacity-40"
                aria-label={audioPlaying ? 'Pause audio' : 'Play audio'}
              >
                <Icon name={audioPlaying ? 'pause' : 'play'} size={14} />
              </button>
              <div class="min-w-0 flex-1">
                {@render fileTitle(effectiveAtt)}
                <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] mt-0.5">
                  {#if effectiveAtt.duration_ms}{formatDuration(effectiveAtt.duration_ms)} · {/if}
                  {effectiveMeta.audio_codec || fileExtension(effectiveAtt.filename)}
                </div>
              </div>
              <button type="button" class="header-button" disabled={effectiveAtt.source_offline}
                title="Open Sample Editor" aria-label="Open Sample Editor" onclick={() => {
                  if (effectiveAtt && item) sampleEditor.set({ file: effectiveAtt, item });
                }}>
                <Icon name="sliders" size={15} />
              </button>
            </div>

            <AudioWave peaks={effectiveAtt.waveform} name={effectiveAtt.filename} active={audioActive}
              duration={audioActive ? $audioEngine.duration : (effectiveAtt.duration_ms ?? 0) / 1000}
              disabled={effectiveAtt.source_offline} onSeek={auditionAudio} />
          </div>
        {:else}
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3.5 flex items-center gap-3">
            <FileTypeIcon
              filename={effectiveAtt.filename}
              localPath={effectiveLocalPath}
              size={48}
            />
            <div class="min-w-0 flex-1">
              {@render fileTitle(effectiveAtt)}
              <div class="font-mono-meta text-[11px] text-[var(--ink-muted)] mt-0.5 truncate">
                {effectiveMeta.friendly_type || (attExt ? `.${attExt.toUpperCase()} File` : effectiveAtt.mime_type)}
              </div>
            </div>
          </div>
        {/if}
      {:else if isTabDump}
        <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3.5 flex items-center justify-between gap-2.5">
          <div class="flex items-center gap-2.5 min-w-0">
            <div class="w-9 h-9 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--accent)] shrink-0">
              <Icon name="app-window" size={16} />
            </div>
            <div class="min-w-0">
              <div class="text-[13px] font-medium text-[var(--ink-primary)] truncate">
                {item.body || 'Tab Dump'}
              </div>
              <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">
                {typeof item.metadata?.total_tabs === 'number' ? tabDumpCount(item).label : 'Tab Dump'}
              </div>
            </div>
          </div>
          {#if onOpenTabDump}
            <button
              type="button"
              onclick={() => onOpenTabDump(item)}
              class="h-7 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[11.5px] font-medium text-[var(--ink-primary)] transition cursor-pointer shrink-0"
            >
              Open
            </button>
          {/if}
        </div>
      {:else if firstLink}
        <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3 space-y-1.5">
          <div class="flex items-center justify-between gap-2 text-[11px] font-mono-meta text-[var(--ink-muted)]">
            <span class="flex items-center gap-1.5 min-w-0">
              {#if firstLink.favicon_url}
                <img src={resolveAssetUrl(firstLink.favicon_url)} alt="" class="favicon w-3.5 h-3.5 shrink-0" />
              {:else}
                <Icon name="globe" size={12} />
              {/if}
              <span class="truncate">{firstLink.site_name || firstLink.domain}</span>
            </span>
            <a
              href={firstLink.canonical_url || firstLink.url}
              target="_blank"
              rel="noopener noreferrer"
              class="text-[var(--accent)] hover:underline inline-flex items-center gap-1 shrink-0"
            >
              <span>Open</span>
              <Icon name="external-link" size={11} />
            </a>
          </div>
          {#if firstLink.title}
            <div class="text-[13px] font-medium text-[var(--ink-primary)] leading-snug">
              {firstLink.title}
            </div>
          {/if}
        </div>
      {/if}

      <!-- Editable Note -->
      {#if !isTabDump}
        <div class="space-y-1.5">
          <div class="flex items-center justify-between">
            <label for="inspector-note-input" class="text-[11px] font-medium text-[var(--ink-muted)]">Note</label>
            {#if $note.pending !== undefined}
              <span class="font-mono-meta text-[10px] text-[var(--ink-muted)]">Saving…</span>
            {:else if $note.failed && $note.conflict === undefined}
              <button type="button" class="text-[11px] font-medium text-[var(--accent)] cursor-pointer" onclick={() => saveNoteIfChanged()}>
                Retry save
              </button>
            {:else if $note.body !== $note.saved && $note.conflict === undefined}
              <button type="button" class="text-[11px] font-medium text-[var(--accent)] cursor-pointer" onclick={() => saveNoteIfChanged()}>
                Save
              </button>
            {:else if noteSavedFlash}
              <span class="font-mono-meta text-[10px] text-[var(--status-ok-ink)]">Saved</span>
            {/if}
          </div>
          <textarea
            id="inspector-note-input"
            data-inspector-note="1"
            bind:this={noteInput}
            value={$note.body}
            oninput={(e) => { noteSavedFlash = false; note.edit(e.currentTarget.value); }}
            use:escape={cancelNote}
            rows={3}
            disabled={item._queued}
            onblur={() => saveNoteIfChanged()}
            onkeydown={(e) => {
              if (!isCompositionKey(e) && (e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                e.preventDefault();
                e.stopPropagation();
                saveNoteIfChanged();
              }
            }}
            placeholder="Add a note…"
            class="w-full px-2.5 py-2 rounded-lg bg-[var(--bg-subtle)]/70 border border-[var(--border-hairline)] focus:border-[var(--accent-border)] focus:bg-[var(--bg-canvas)] text-[12.5px] leading-[1.5] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none resize-y transition"
          ></textarea>
          {#if $note.conflict !== undefined}
            <div class="space-y-1.5 text-xs">
              <p role="status" class="text-[var(--ink-secondary)]">This note changed elsewhere. Latest version</p>
              <p class="max-h-24 overflow-y-auto whitespace-pre-wrap break-words text-[var(--ink-primary)]" dir="auto">{$note.conflict || 'Empty note'}</p>
              <div class="flex gap-2">
                <button type="button" class="header-button" onclick={cancelNote}>Use latest</button>
                <button type="button" class="header-button" onclick={() => saveNoteIfChanged(true)}>Save my version</button>
              </div>
            </div>
          {/if}
        </div>
      {/if}

      {#if !item._queued}
        <button type="button" onclick={() => onAroundTime(item)}
          class="flex items-center gap-2 text-xs text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] rounded-md -ml-1.5 px-1.5 py-1 cursor-pointer">
          <Icon name="clock" size={14} /> Saved around this time
        </button>
      {/if}

      {#if !item._queued}
        <div class="flex items-center justify-between gap-2 border-t border-[var(--border-hairline)] pt-2 text-[var(--ink-secondary)]">
          {#if effectiveAtt}
            <button type="button" title={`Remove ${effectiveAtt.filename}`}
              class="py-1 hover:text-[var(--status-danger-ink)] cursor-pointer"
              onclick={() => onRemoveFile(effectiveAtt, item)}>Remove this file</button>
          {/if}
          <button type="button" class="py-1 hover:text-[var(--status-danger-ink)] cursor-pointer"
            onclick={() => onDeletePost(item)}>{postActionLabels(attachments.length, item.pinned).delete}</button>
        </div>
      {/if}

      <!-- Channel, Extension Pill & Tags -->
      <div class="space-y-2">
        <div class="text-[11px] font-medium text-[var(--ink-muted)]">Channel &amp; Tags</div>
        <div class="flex items-center flex-wrap gap-1.5">
          {#if item.channel_slug}
            <button
              type="button"
              onclick={() => onJumpChannel(item.channel_slug!)}
              class="font-mono-meta text-[11px] px-2 py-0.5 rounded-sm bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] text-[var(--ink-primary)] transition cursor-pointer"
            >
              {channelLabel(item.channel_slug)}
            </button>
          {/if}

          {#if attExt}
            <button
              type="button"
              data-inspector-ext-pill={attExt}
              onclick={() => onSearchExtension(attExt)}
              class="font-mono-meta text-[11px] px-2 py-0.5 rounded-sm bg-[var(--accent-soft)] hover:bg-[var(--accent-soft-hover)] text-[var(--accent)] hover:text-[var(--accent-hover-ink)] border border-[var(--accent-border)] transition cursor-pointer"
              title={`Find all .${attExt} files across all channels`}
            >
              .{attExt}
            </button>
          {/if}
        </div>

        {#each showFileTags && effectiveAtt ? [effectiveAtt, null] : [null] as file (file?.id ?? 'post')}
          {@const canAdd = !item._queued && file === fileTarget}
          {@const tags = file ? (attachments.length === 1 ? fileTags(item, file) : file.tags) : item.tags}
          {#if canAdd || tags?.length}
            <div class="flex items-baseline gap-2" role="group" aria-label={file ? 'This file' : 'Post'}>
              {#if showFileTags || attachments.length > 1}
                <span class="w-14 shrink-0 text-[11.5px] text-[var(--ink-secondary)]">{file ? 'This file' : 'Post'}</span>
              {/if}
              <div class="flex flex-wrap gap-1.5 min-w-0">
                {#each tags ?? [] as tg (tg.id)}
                  {@const shared = !file && attachments.length === 1 && hasTag(effectiveAtt?.tags, tg.name)}
                  <span class={`inline-flex items-center gap-1 max-w-full font-mono-meta text-[11px] px-1.5 py-0.5 rounded-sm ${
                    tg.source === 'auto'
                      ? 'border border-dashed border-[var(--border-subtle)] text-[var(--ink-secondary)]'
                      : 'bg-[var(--bg-subtle)] text-[var(--ink-secondary)]'
                  }`}>
                    <button type="button" onclick={() => onClickTag(tg.name)} title={`Tag ${tg.name}`}
                      class="min-w-0 hover:text-[var(--ink-primary)] cursor-pointer"><TagLabel name={tg.name} /></button>
                    {#if !item._queued}
                      {#if shared && effectiveAtt}
                        <button type="button" onclick={() => onRemoveAttachmentTag(item, effectiveAtt, tg.name)}
                          class="inline-flex items-center text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] cursor-pointer"
                          aria-label={`Remove tag ${tg.name} from this file`}>File<Icon name="x" size={12} /></button>
                      {/if}
                      <button type="button"
                        onclick={() => file ? onRemoveAttachmentTag(item, file, tg.name) : onRemoveTag(item, tg.name)}
                        class="inline-flex items-center text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] cursor-pointer"
                        aria-label={`Remove tag ${tg.name} from ${file ? 'this file' : 'post'}`}>
                        {#if shared}Post{/if}<Icon name="x" size={12} />
                      </button>
                    {/if}
                  </span>
                {/each}
                {#if canAdd}
                  {#if addingTag}
                    {#key tagKey}
                      {@const key = tagKey}
                      <TagInput bind:this={tagInput} variant="inspector"
                        bind:draft={() => drafts.tags.get(key) ?? '', text => {
                          if (text) drafts.tags.set(key, text);
                          else drafts.tags.delete(key);
                        }}
                        onAdd={(tags) => file ? onAddAttachmentTag(item, file, tags) : onAddTag(item, tags)}
                        onClose={() => { drafts.tags.delete(key); addingTag = false; }} />
                    {/key}
                  {:else}
                    <button type="button" aria-label={file ? 'Add tag to this file' : 'Add tag to post'}
                      onclick={() => addingTag = true}
                      class="inline-flex items-center gap-0.5 font-mono-meta text-[11px] px-1.5 py-0.5 rounded-sm border border-[var(--border-hairline)] hover:border-[var(--border-strong)] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer">
                      <Icon name="plus" size={12} />tag
                    </button>
                  {/if}
                {/if}
              </div>
            </div>
          {/if}
        {/each}
      </div>

      <!-- Source Section (only when source metadata exists) -->
      {#if hasSourceSection}
        <div class="pt-3 border-t border-[var(--border-hairline)] space-y-1.5">
          <div class="text-[11px] font-medium text-[var(--ink-muted)]">Source</div>
          <div class="rounded-lg border border-[var(--border-hairline)] divide-y divide-[var(--border-hairline)] text-[11.5px]">
            {#if credits.length}
              {#each credits as [label, value]}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">{label}</span>
                  <span class="min-w-0 text-right text-[var(--ink-primary)] [overflow-wrap:anywhere]">{value}</span>
                </div>
              {/each}
            {:else if firstLink?.title || firstLink?.site_name}
              <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                <span class="text-[var(--ink-muted)] shrink-0">Author / Site</span>
                <span class="text-[var(--ink-primary)] text-right truncate">
                  {firstLink.title || firstLink.site_name}
                </span>
              </div>
            {:else if !importMeta && item.author_kind !== 'user' && item.author_name}
              <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                <span class="text-[var(--ink-muted)] shrink-0">Author</span>
                <span class="font-mono-meta text-[var(--ink-primary)] truncate">{item.author_name}</span>
              </div>
            {/if}

            {#if firstLink}
              <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                <span class="text-[var(--ink-muted)] shrink-0">Source URL</span>
                <a
                  href={firstLink.canonical_url || firstLink.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  onclick={(e) => {
                    if (isTauri()) {
                      e.preventDefault();
                      openExternalUrl(firstLink.canonical_url || firstLink.url).catch(() => {});
                    }
                  }}
                  class="font-mono-meta text-[11px] text-[var(--accent)] hover:text-[var(--accent-hover)] hover:underline truncate text-right"
                >
                  {firstLink.domain}
                </a>
              </div>
            {/if}

            {#if importMeta}
              {#if item.author_name && !credits.length}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Author</span>
                  <span class="min-w-0 text-right text-[var(--ink-primary)] truncate">
                    {item.author_name}{#if importMeta.author_username && importMeta.author_username !== item.author_name}<span class="ml-1 font-mono-meta text-[10.5px] text-[var(--ink-muted)]">@{importMeta.author_username}</span>{/if}{#if item.author_kind !== 'user'}<span class="ml-1 px-1 py-px rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] font-mono-meta text-[9.5px] uppercase text-[var(--ink-muted)]">bot</span>{/if}
                  </span>
                </div>
              {/if}
              <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                <span class="text-[var(--ink-muted)] shrink-0">Imported from</span>
                <span class="min-w-0 text-right text-[var(--ink-primary)] truncate" title={importSourceLabel}>
                  {importSourceLabel}
                </span>
              </div>
              {#if importJumpUrl}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Original</span>
                  <a
                    href={importJumpUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    onclick={(e) => {
                      if (isTauri()) {
                        e.preventDefault();
                        openExternalUrl(importJumpUrl).catch(() => {});
                      }
                    }}
                    class="inline-flex items-center gap-1 font-mono-meta text-[11px] text-[var(--accent)] hover:text-[var(--accent-hover)] hover:underline shrink-0"
                  >
                    <span>Open in Discord</span>
                    <Icon name="external-link" size={11} />
                  </a>
                </div>
              {/if}
              {#if importReactions.length > 0}
                <div class="px-2.5 py-2 space-y-1">
                  <span class="text-[var(--ink-muted)]">Reactions</span>
                  <div class="flex flex-wrap gap-1">
                    {#each importReactions as reaction, idx (`${reaction.emoji || reaction.name}-${idx}`)}
                      <span class="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11px] text-[var(--ink-primary)]">
                        <span>{reaction.emoji || reaction.name}</span>
                        <span class="font-mono-meta text-[10.5px] text-[var(--ink-secondary)] tabular-nums">{reaction.count}</span>
                      </span>
                    {/each}
                  </div>
                </div>
              {/if}
            {/if}

            {#if item.source_device}
              <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                <span class="text-[var(--ink-muted)] shrink-0">Captured from</span>
                <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] truncate">
                  {item.source_device}
                </span>
              </div>
            {/if}

            <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
              <span class="text-[var(--ink-muted)] shrink-0">Date Added</span>
              <time datetime={item.created_at} title={formatTimeExact(item.created_at)}
                class="font-mono-meta text-[11px] text-[var(--ink-secondary)] text-right">
                {formatFullDate(item.created_at)}
              </time>
            </div>
          </div>
        </div>
      {/if}

      <!-- Type-Aware File Metadata Table -->
      {#if effectiveAtt}
        <div class="pt-3 border-t border-[var(--border-hairline)] space-y-1.5">
          <div class="flex items-center justify-between">
            <span class="text-[11px] font-medium text-[var(--ink-muted)]">Metadata</span>
            {#if loadingMeta}
              <span class="inline-flex items-center gap-1 font-mono-meta text-[10px] text-[var(--ink-muted)] wzyrm-loading-delayed">
                <svg class="w-2.5 h-2.5 wzyrm-spin" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                  <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.2" stroke-width="1.8" />
                  <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
                </svg>
                <span>Reading…</span>
              </span>
            {/if}
          </div>

          <div
            data-inspector-meta-table
            class="rounded-lg border border-[var(--border-hairline)] divide-y divide-[var(--border-hairline)] text-[11.5px]"
          >
            {#if friendlyTypeLabel}
              <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                <span class="text-[var(--ink-muted)] shrink-0">Type</span>
                <span class="text-[var(--ink-primary)] text-right truncate">{friendlyTypeLabel}</span>
              </div>
            {/if}

            {#if effectiveAtt.kind === 'image'}
              {#if effectiveAtt.width && effectiveAtt.height}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Dimensions</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] tabular-nums">
                    {effectiveAtt.width} × {effectiveAtt.height}
                  </span>
                </div>
              {/if}
              {#if effectiveMeta.format}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Format</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)]">{effectiveMeta.format}</span>
                </div>
              {/if}
              {#if dominantColors.length > 0}
                <div class="color-row px-2.5 py-2 flex items-center justify-between gap-3" style:--sample={dominantColors[0]}>
                  <span class="text-[var(--ink-muted)] shrink-0">Colors</span>
                  <div class="flex items-center gap-1.5 flex-wrap justify-end" data-inspector-colors>
                    {#each dominantColors as hex (hex)}
                      <button
                        type="button"
                        onclick={() => onSearchColor(hex)}
                        oncontextmenu={(e) => {
                          e.preventDefault();
                          e.stopPropagation();
                          void copyVal(e, hex);
                        }}
                        title={`Find images with ${hex}. Right-click to copy.`}
                        aria-label={`Find images with ${hex}`}
                        class="w-5 h-5 rounded-sm border border-[var(--sample-edge)] bg-clip-border cursor-pointer hover:ring-1 hover:ring-[var(--ink-primary)]"
                        style:background-color={hex}
                      ></button>
                    {/each}
                  </div>
                </div>
              {/if}
            {/if}

            {#if effectiveAtt.kind === 'audio'}
              {#if effectiveAtt.duration_ms}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Duration</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] tabular-nums">
                    {formatDuration(effectiveAtt.duration_ms)}
                  </span>
                </div>
              {/if}
              {#if effectiveMeta.audio_codec}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Encoding</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)]">{effectiveMeta.audio_codec}</span>
                </div>
              {/if}
              {#if sampleRateVal > 0}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Sample Rate</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] tabular-nums">
                    {formatSampleRate(sampleRateVal)}
                  </span>
                </div>
              {/if}
              {#if bitDepthVal > 0}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Bit Depth</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] tabular-nums">
                    {bitDepthVal}-bit
                  </span>
                </div>
              {/if}
              {#if effectiveMeta.bitrate && effectiveMeta.bitrate > 0}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Bitrate</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] tabular-nums">
                    {formatBitrate(effectiveMeta.bitrate)}
                  </span>
                </div>
              {/if}
              {#if channelsVal > 0}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Channels</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)]">
                    {formatChannels(channelsVal)}
                  </span>
                </div>
              {/if}
            {/if}

            {#if effectiveAtt.kind === 'video'}
              {#if effectiveAtt.duration_ms}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Duration</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] tabular-nums">
                    {formatDuration(effectiveAtt.duration_ms)}
                  </span>
                </div>
              {/if}
              {#if effectiveAtt.width && effectiveAtt.height}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Resolution</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] tabular-nums">
                    {effectiveAtt.width} × {effectiveAtt.height}
                  </span>
                </div>
              {/if}
              {#if effectiveMeta.fps && effectiveMeta.fps > 0}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Frame Rate</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] tabular-nums">
                    {formatFps(effectiveMeta.fps)}
                  </span>
                </div>
              {/if}
              {#if effectiveMeta.video_codec}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Video Codec</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)]">{effectiveMeta.video_codec}</span>
                </div>
              {/if}
              {#if effectiveMeta.audio_codec}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Audio Codec</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)]">{effectiveMeta.audio_codec}</span>
                </div>
              {/if}
              {#if effectiveMeta.bitrate && effectiveMeta.bitrate > 0}
                <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                  <span class="text-[var(--ink-muted)] shrink-0">Bitrate</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] tabular-nums">
                    {formatBitrate(effectiveMeta.bitrate)}
                  </span>
                </div>
              {/if}
            {/if}

            <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
              <span class="text-[var(--ink-muted)] shrink-0">Size</span>
              <span class="font-mono-meta text-[11px] text-[var(--ink-primary)] tabular-nums text-right">
                {formatBytes(effectiveAtt.size_bytes)} · {effectiveAtt.size_bytes.toLocaleString()} B
              </span>
            </div>

            <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
              <span class="text-[var(--ink-muted)] shrink-0">Date Added</span>
              <time datetime={effectiveAtt.created_at || item.created_at} title={formatTimeExact(effectiveAtt.created_at || item.created_at)}
                class="font-mono-meta text-[11px] text-[var(--ink-secondary)] text-right">
                {formatFullDate(effectiveAtt.created_at || item.created_at)}
              </time>
            </div>

            <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
              <span class="text-[var(--ink-muted)] shrink-0">Storage</span>
              <span class="font-mono-meta text-[11px] text-[var(--ink-secondary)]">
                {storageLabel(effectiveAtt)}
              </span>
            </div>

            {#if hubPin}
              {@const entry = hubPin.entry}
              <div class="px-2.5 py-1.5 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
                <span class="text-[var(--ink-secondary)] break-all" data-inspector-offline-pinned={hubPin.status ? true : undefined}>
                  {hubPin.status ?? 'Hub copy'}
                </span>
                <button type="button" data-inspector-offline-toggle="true"
                  aria-haspopup={entry.kind === 'submenu' ? 'menu' : undefined}
                  onclick={(e) => entry.kind === 'submenu' ? openButtonMenu(e.currentTarget, entry.items) : entry.onSelect(e)}
                  class="inline-flex items-center gap-1 min-w-0 text-[11.5px] font-medium text-[var(--ink-primary)] hover:underline cursor-pointer">
                  <span class="break-all">{entry.label}</span>
                  {#if entry.kind === 'submenu'}<Icon name="chevron-down" size={12} />{/if}
                </button>
              </div>
            {/if}

            {#if effectiveLocalPath}
              <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                <span class="text-[var(--ink-muted)] shrink-0">Location</span>
                <button
                  type="button"
                  onclick={(e) => {
                    if (tauriActive) {
                      onRevealAttachment(effectiveAtt);
                    } else {
                      copyVal(e, effectiveLocalPath);
                    }
                  }}
                  title={tauriActive ? `${fileManagerRevealLabel()}: ${effectiveLocalPath}` : `Copy path: ${effectiveLocalPath}`}
                  class="font-mono-meta text-[11px] text-[var(--accent)] hover:text-[var(--accent-hover)] hover:underline truncate text-right cursor-pointer min-w-0"
                >
                  {effectiveLocalPath}
                </button>
              </div>
            {/if}

            {#if effectiveAtt.blob_hash}
              <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
                <span class="text-[var(--ink-muted)] shrink-0">SHA-256</span>
                <button
                  type="button"
                  onclick={(e) => copyVal(e, effectiveAtt.blob_hash!)}
                  class="inline-flex items-center gap-1 machine-id text-[11px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer"
                  title={`Copy full SHA-256 (${effectiveAtt.blob_hash})`}
                >
                  <span>{effectiveAtt.blob_hash.slice(0, 10)}…{effectiveAtt.blob_hash.slice(-6)}</span>
                  <Icon name="copy" size={11} />
                </button>
              </div>
            {/if}
          </div>
        </div>

        {#if effectiveAtt.extracted_text?.trim()}
          <div class="pt-3 border-t border-[var(--border-hairline)] space-y-1.5">
            <div class="flex items-center justify-between gap-2">
              <button
                type="button"
                aria-expanded={ocrExpanded}
                onclick={() => (ocrExpanded = !ocrExpanded)}
                class="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
              >
                <Icon name={ocrExpanded ? 'chevron-down' : 'chevron-right'} size={12} />
                <span>{effectiveAtt.kind === 'image' ? 'Recognized text' : 'Extracted text'}</span>
              </button>
              <button
                type="button"
                aria-label={effectiveAtt.kind === 'image' ? 'Copy recognized text' : 'Copy extracted text'}
                onclick={(e) => copyVal(e, effectiveAtt.extracted_text!)}
                class="inline-flex items-center gap-1 font-mono-meta text-[10.5px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
              >
                <Icon name="copy" size={11} />
                <span>{effectiveAtt.kind === 'image' ? 'Copy recognized text' : 'Copy'}</span>
              </button>
            </div>
            {#if ocrExpanded}
              <div class="p-2.5 rounded-lg border border-[var(--border-hairline)] bg-[var(--bg-subtle)]/55 text-xs leading-[1.55] text-[var(--ink-primary)] whitespace-pre-wrap break-words select-text max-h-[200px] overflow-y-auto">{effectiveAtt.extracted_text}</div>
            {/if}
          </div>
        {/if}
      {:else if !hasSourceSection}
        <div class="pt-3 border-t border-[var(--border-hairline)]">
          <div class="rounded-lg border border-[var(--border-hairline)] divide-y divide-[var(--border-hairline)] text-[11.5px]">
            <div class="px-2.5 py-1.5 flex items-baseline justify-between gap-3">
              <span class="text-[var(--ink-muted)] shrink-0">Date Added</span>
              <time datetime={item.created_at} title={formatTimeExact(item.created_at)}
                class="font-mono-meta text-[11px] text-[var(--ink-secondary)] text-right">
                {formatFullDate(item.created_at)}
              </time>
            </div>
          </div>
        </div>
      {/if}
    </div>
  </aside>
{/if}

<style>
  @media (forced-colors: none) {
    .color-row { position: relative; }
    :global(:root:not([data-theme="mono"], [data-custom-theme])) .color-row:not(:first-child)::before {
      content: '';
      position: absolute;
      inset: -1px 0 auto;
      height: 1px;
      background: color-mix(in srgb, var(--sample) 5%, transparent);
      pointer-events: none;
    }
  }
</style>
