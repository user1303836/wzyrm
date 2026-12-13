<script lang="ts">
  import type { Attachment, Item, LinkEmbed } from '../lib/types';
  import ItemCard from './ItemCard.svelte';
  import Composer from './Composer.svelte';
  import Icon from './Icon.svelte';

  let {
    parentItem,
    replies,
    sending,
    offline,
    selectedIds = new Set<string>(),
    selectedAttachments = [],
    themeKey = 'light',
    activeDownloads = {},
    onClose,
    onSendReply,
    onOpenLightbox,
    onOpenReader,
    onJumpChannel,
    onClickTag,
    onTogglePin,
    onShareItem,
    onAddTag,
    onRemoveTag,
    onDelete,
    onRetryMedia,
    onToggleSelectAttachment,
    onDownloadAttachment,
    onDragError
  }: {
    parentItem: Item | null;
    replies: Item[];
    sending: boolean;
    offline: boolean;
    selectedIds?: Set<string>;
    selectedAttachments?: Attachment[];
    themeKey?: string;
    activeDownloads?: Record<string, { platformLabel: string; status: 'downloading' | 'failed'; error?: string }>;
    onClose: () => void;
    onSendReply: (body: string, files: File[]) => Promise<void>;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onOpenReader?: (link: LinkEmbed) => void;
    onJumpChannel: (slug: string) => void;
    onClickTag: (tag: string) => void;
    onTogglePin: (item: Item) => void;
    onShareItem?: (item: Item) => void;
    onAddTag: (item: Item, tag: string) => void;
    onRemoveTag: (item: Item, tag: string) => void;
    onDelete: (item: Item) => void;
    onRetryMedia?: (item: Item) => void;
    onToggleSelectAttachment?: (att: Attachment) => void;
    onDownloadAttachment?: (att: Attachment) => void;
    onDragError?: (msg: string) => void;
  } = $props();

  let composerRef:
    | { focus: () => void; appendText: (text: string) => Promise<void>; appendFiles: (files: File[]) => void }
    | undefined = $state();

  export function pasteFiles(files: File[]) {
    composerRef?.appendFiles(files);
  }

  export function pasteText(text: string) {
    composerRef?.appendText(text);
  }
</script>

{#if parentItem}
  <aside
    data-wzyrm-part="thread-drawer"
    class="fixed inset-0 z-40 sm:static sm:z-auto w-full sm:w-[380px] lg:w-[400px] shrink-0 border-l border-[var(--border-hairline)] bg-[var(--bg-canvas)] flex flex-col h-full"
  >
    <div class="h-[44px] px-3.5 border-b border-[var(--border-hairline)] flex items-center justify-between shrink-0">
      <div class="flex items-center gap-2 min-w-0">
        <Icon name="reply" size={14} class="text-[var(--ink-secondary)]" />
        <span class="text-[13.5px] font-semibold tracking-[-0.01em] text-[var(--ink-primary)]">Thread</span>
        {#if parentItem.channel_slug}
          <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] truncate">#{parentItem.channel_slug}</span>
        {/if}
      </div>
      <button
        type="button"
        onclick={onClose}
        class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
        aria-label="Close thread"
      >
        <Icon name="x" size={14} />
      </button>
    </div>

    <div class="flex-1 overflow-y-auto p-3 space-y-2">
      <div class="pb-2.5 border-b border-[var(--border-hairline)]">
        <ItemCard
          item={parentItem}
          {selectedIds}
          {selectedAttachments}
          {themeKey}
          downloadState={activeDownloads[parentItem.id] ?? null}
          {onOpenLightbox}
          {onOpenReader}
          onOpenThread={() => {}}
          {onJumpChannel}
          {onClickTag}
          {onTogglePin}
          {onShareItem}
          {onAddTag}
          {onRemoveTag}
          {onDelete}
          {onRetryMedia}
          {onToggleSelectAttachment}
          {onDownloadAttachment}
          {onDragError}
        />
      </div>

      {#if replies.length === 0}
        <div class="py-10 text-center text-xs text-[var(--ink-muted)]">
          No replies yet. Drop a follow-up note or file below.
        </div>
      {:else}
        {#each replies as r (r.id)}
          <ItemCard
            item={r}
            {selectedIds}
            {selectedAttachments}
            {themeKey}
            downloadState={activeDownloads[r.id] ?? null}
            {onOpenLightbox}
            {onOpenReader}
            onOpenThread={() => {}}
            {onJumpChannel}
            {onClickTag}
            {onTogglePin}
            {onShareItem}
            {onAddTag}
            {onRemoveTag}
            {onDelete}
            {onRetryMedia}
            {onToggleSelectAttachment}
            {onDownloadAttachment}
            {onDragError}
          />
        {/each}
      {/if}
    </div>

    <Composer
      bind:this={composerRef}
      placeholder="Reply in thread..."
      {sending}
      {offline}
      onSubmit={onSendReply}
    />
  </aside>
{/if}
