<script lang="ts">
  import type { DeviceIdentity } from '../lib/transfers';
  import { channelLabel } from '../lib/channels';
  import { focusPanel, rovingList } from '../lib/focus';
  import { createFeedScroll } from '../lib/feedScroll';
  import { editRecent } from '../lib/editRecent';
  import { itemInViewport } from '../lib/saveFeedback';
  import type { Draft } from '../lib/drafts';
  import type { DraftRecovery } from '../lib/composerDrafts';
  import type { SavePosts } from '../lib/stagedFiles';
  import type { Attachment, Item, LinkEmbed } from '../lib/types';
  import type { Piece } from '../lib/pieces';
  import type { OpenArena } from '../lib/arena';
  import type { DownloadState } from '../lib/downloads';
  import ItemCard from './ItemCard.svelte';
  import Composer from './Composer.svelte';
  import Icon from './Icon.svelte';

  let {
    parentItem,
    threadId,
    draft,
    recovery,
    replies,
    onOlder,
    onNewer,
    loading = false,
    error = null,
    sending,
    offline,
    selectedIds = new Set<string>(),
    selectedAttachments = [],
    selectedPosts = [],
    themeKey = 'light',
    activeDownloads = {},
    storageAvailable = true,
    storageVolumeLabel = '',
    onReconnectStorage,
    onClose,
    onRetry,
    onOpenThread,
    onSendReply,
    onInspectItem,
    onInspectAttachment,
    onOpenArena,
    onOpenLightbox,
    onOpenReader,
    onItemUpdated,
    onProvenance,
    onJumpChannel,
    onClickTag,
    onTogglePin,
    onKeep,
    device,
    onAddTag,
    onRemoveTag,
    onRemoveAttachmentTag,
    onRetryMedia,
    onToggleSelectAttachment,
    onRangeSelectAttachment,
    onDownloadAttachment,
    onMoveItem,
    onItemContextMenu,
    onAttachmentContextMenu,
    onDragError
  }: {
    parentItem: Item | null;
    threadId?: string | null;
    draft: Draft | null;
    recovery?: DraftRecovery;
    replies: Item[];
    onOlder?: () => void;
    onNewer?: () => void;
    loading?: boolean;
    error?: string | null;
    sending: boolean;
    offline: boolean;
    selectedIds?: Set<string>;
    selectedAttachments?: Attachment[];
    selectedPosts?: Item[];
    themeKey?: string;
    activeDownloads?: Record<string, DownloadState>;
    storageAvailable?: boolean;
    storageVolumeLabel?: string;
    onReconnectStorage?: () => Promise<void> | void;
    onClose: () => void;
    onRetry?: () => void;
    onOpenThread: (item: Item) => void;
    onSendReply: SavePosts;
    onInspectItem?: (item: Item) => void;
    onInspectAttachment?: (att: Attachment, item: Item) => void;
    onOpenArena?: OpenArena;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onProvenance: (piece: Piece) => void;
    onOpenReader?: (link: LinkEmbed) => void;
    onItemUpdated?: (item: Item) => void;
    onJumpChannel: (slug: string) => void;
    onClickTag: (tag: string) => void;
    onTogglePin: (item: Item) => void;
    onKeep: (item: Item) => void;
    device: DeviceIdentity;
    onAddTag: (item: Item, tags: string[]) => void;
    onRemoveTag: (item: Item, tag: string) => void;
    onRemoveAttachmentTag: (item: Item, file: Attachment, tag: string) => void;
    onRetryMedia?: (item: Item) => void;
    onToggleSelectAttachment?: (att: Attachment) => void;
    onRangeSelectAttachment?: (att: Attachment, scope: Attachment[]) => void;
    onDownloadAttachment?: (att: Attachment) => void;
    onMoveItem?: (itemId: string, targetChannelSlug: string) => void | Promise<void>;
    onItemContextMenu?: (e: MouseEvent, item: Item, triggerEditTags?: () => void) => void;
    onAttachmentContextMenu?: (e: MouseEvent, att: Attachment, item: Item, triggerEditTags?: () => void) => void;
    onDragError?: (msg: string) => void;
  } = $props();

  let composerRef = $state<ReturnType<typeof Composer>>();

  const replyScroll = createFeedScroll();
  const parentId = $derived(parentItem?.id);
  let viewportEl = $state<HTMLDivElement>();
  let repliesEl = $state<HTMLDivElement>();

  export function showsItem(id: string) {
    return itemInViewport(viewportEl, id);
  }

  export function revealReply(id: string) {
    const card = repliesEl?.querySelector<HTMLElement>(`article[data-item-id="${CSS.escape(id)}"]`);
    if (card) replyScroll.center(card);
    return card;
  }

  $effect(() => {
    if (parentId && viewportEl && repliesEl) return replyScroll.attach(viewportEl, repliesEl);
  });

  const sendReply: SavePosts = async (posts) => {
    const id = parentId;
    const sent = await onSendReply(posts);
    if (sent && id === parentId) replyScroll.pin();
    return sent;
  };

  export function focus() {
    composerRef?.focus();
  }

  export function pasteFiles(files: File[], clipboard = false) {
    composerRef?.appendFiles(files, clipboard);
  }

  export function pasteText(text: string) {
    composerRef?.appendText(text);
  }
</script>

{#if parentItem && draft}
  <aside
    tabindex="-1"
    use:focusPanel={'drawer'}
    use:rovingList={'article[data-item-id]'}
    data-wzyrm-part="thread-drawer"
    data-drawer-parent={parentItem.id}
    data-drawer-thread={threadId ?? parentItem.reply_thread_id}
    data-channel-drop-id={parentItem.channel_id}
    class="workspace-drawer w-[380px] lg:w-[400px]"
  >
    <div class="workspace-header px-3.5">
      <div class="flex items-center gap-2 min-w-0">
        <Icon name="reply" size={14} class="text-[var(--ink-secondary)]" />
        <span class="text-[13.5px] font-semibold tracking-[-0.01em] text-[var(--ink-primary)]">Thread</span>
        {#if parentItem.channel_slug}
          <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] truncate">{channelLabel(parentItem.channel_slug)}</span>
        {/if}
      </div>
      <button
        type="button"
        onclick={onClose}
        class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
        aria-label="Close thread" data-shortcut="Esc"
      >
        <Icon name="x" size={14} />
      </button>
    </div>

    <div bind:this={viewportEl} data-drawer-scroll class="flex-1 overflow-y-auto p-3">
      <div bind:this={repliesEl} class="space-y-2">
        <div class="pb-2.5 border-b border-[var(--border-hairline)]">
          <ItemCard
            item={parentItem}
            thread
            {selectedIds}
            {selectedAttachments}
            {selectedPosts}
            {themeKey}
            {storageAvailable}
            {storageVolumeLabel}
            {onReconnectStorage}
            downloadState={activeDownloads[parentItem.id] ?? null}
            {onInspectItem}
            {onInspectAttachment}
            {onOpenArena}
            {onOpenLightbox}
            {onOpenReader}
            {onItemUpdated}
            onExpandEmbed={replyScroll.release}
            {onProvenance}
            onOpenThread={focus}
            {onJumpChannel}
            {onClickTag}
            {onTogglePin}
            {onKeep}
            {device}
            {onAddTag}
            {onRemoveTag}
            {onRemoveAttachmentTag}
            {onRetryMedia}
            {onToggleSelectAttachment}
            {onRangeSelectAttachment}
            {onDownloadAttachment}
            {onMoveItem}
            {onItemContextMenu}
            {onAttachmentContextMenu}
            {onDragError}
          />
        </div>

        {#if loading && replies.length === 0}
          <div class="py-10 flex items-center justify-center gap-2 text-xs text-[var(--ink-muted)] wzyrm-loading-delayed">
            <svg class="w-3 h-3 wzyrm-spin shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.2" stroke-width="1.5" />
              <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
            </svg>
            <span class="font-mono-meta text-[11.5px]">Loading replies…</span>
          </div>
        {:else if error && replies.length === 0}
          <div class="py-10 px-4 flex flex-col items-center justify-center text-center">
            <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Couldn't load replies</div>
            <p class="font-mono-meta text-[11px] text-[var(--ink-muted)] mt-1 min-w-0 [max-inline-size:min(100%,42ch)] [overflow-wrap:anywhere] leading-[1.45]">{error}</p>
            {#if onRetry}
              <button
                type="button"
                onclick={onRetry}
                class="mt-2.5 h-7 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] transition cursor-pointer"
              >
                Retry
              </button>
            {/if}
          </div>
        {:else if !loading && !error && replies.length === 0}
          <div class="py-10 text-center text-xs text-[var(--ink-muted)]">
            No replies yet.
          </div>
        {:else}
          {#if error}<p class="text-xs text-[var(--status-danger-ink)]" role="alert">{error}</p>{/if}
          {#if onOlder}
            <button class="header-button w-full justify-center" type="button" disabled={loading}
              onclick={() => { replyScroll.release(); onOlder?.(); }}>Load earlier replies</button>
          {/if}
          {#each replies as r (r.id)}
            <ItemCard
              item={r}
              thread
              {selectedIds}
              {selectedAttachments}
              {selectedPosts}
              {themeKey}
              {storageAvailable}
              {storageVolumeLabel}
              {onReconnectStorage}
              downloadState={activeDownloads[r.id] ?? null}
              {onInspectItem}
              {onInspectAttachment}
              {onOpenArena}
              {onOpenLightbox}
              {onOpenReader}
              {onItemUpdated}
              onExpandEmbed={replyScroll.release}
              {onProvenance}
              {onOpenThread}
              {onJumpChannel}
              {onClickTag}
              {onTogglePin}
            {onKeep}
              {device}
              {onAddTag}
              {onRemoveTag}
              {onRemoveAttachmentTag}
              {onRetryMedia}
              {onToggleSelectAttachment}
              {onRangeSelectAttachment}
              {onDownloadAttachment}
              {onMoveItem}
              {onItemContextMenu}
              {onAttachmentContextMenu}
              {onDragError}
            />
          {/each}
          {#if onNewer}
            <button class="header-button w-full justify-center" type="button" disabled={loading}
              onclick={() => { replyScroll.release(); onNewer?.(); }}>Load newer replies</button>
          {/if}
        {/if}
      </div>
    </div>

    <Composer
      bind:this={composerRef}
      {draft}
      {recovery}
      reply
      replyChannel={{ id: parentItem.channel_id, slug: parentItem.channel_slug ?? '' }}
      {sending}
      {offline}
      onEditRecent={() => !loading && !error && !onNewer && !!parentItem && editRecent(viewportEl, [parentItem, ...replies])}
      onSubmit={sendReply}
    />
  </aside>
{/if}
