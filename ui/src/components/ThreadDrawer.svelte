<script lang="ts">
  import type { Attachment, Item } from '../lib/types';
  import ItemCard from './ItemCard.svelte';
  import Composer from './Composer.svelte';

  let {
    parentItem,
    replies,
    sending,
    offline,
    onClose,
    onSendReply,
    onOpenLightbox,
    onJumpChannel,
    onClickTag,
    onTogglePin,
    onAddTag,
    onRemoveTag,
    onDelete
  }: {
    parentItem: Item | null;
    replies: Item[];
    sending: boolean;
    offline: boolean;
    onClose: () => void;
    onSendReply: (body: string, files: File[]) => Promise<void>;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onJumpChannel: (slug: string) => void;
    onClickTag: (tag: string) => void;
    onTogglePin: (item: Item) => void;
    onAddTag: (item: Item, tag: string) => void;
    onRemoveTag: (item: Item, tag: string) => void;
    onDelete: (item: Item) => void;
  } = $props();
</script>

{#if parentItem}
  <aside class="w-full sm:w-[400px] lg:w-[440px] shrink-0 border-l border-white/[0.07] bg-[#0e1016] flex flex-col h-full">
    <div class="h-12 px-4 border-b border-white/[0.065] flex items-center justify-between shrink-0">
      <div class="flex items-center gap-2">
        <span class="text-xs font-semibold text-[#eceef4]">Thread</span>
        <span class="font-mono-meta text-[11px] text-[#7a8296]">#{parentItem.channel_slug}</span>
      </div>
      <button
        type="button"
        onclick={onClose}
        class="p-1.5 rounded-md text-[#7c8499] hover:text-white hover:bg-white/[0.06] cursor-pointer"
        aria-label="Close thread"
      >
        ✕
      </button>
    </div>

    <div class="flex-1 overflow-y-auto p-3 space-y-2.5">
      <div class="pb-2.5 border-b border-white/[0.07]">
        <ItemCard
          item={parentItem}
          {onOpenLightbox}
          onOpenThread={() => {}}
          {onJumpChannel}
          {onClickTag}
          {onTogglePin}
          {onAddTag}
          {onRemoveTag}
          {onDelete}
        />
      </div>

      {#if replies.length === 0}
        <div class="py-8 text-center text-xs text-[#697185]">
          No replies yet. Drop a follow-up note or file below.
        </div>
      {:else}
        {#each replies as r (r.id)}
          <ItemCard
            item={r}
            {onOpenLightbox}
            onOpenThread={() => {}}
            {onJumpChannel}
            {onClickTag}
            {onTogglePin}
            {onAddTag}
            {onRemoveTag}
            {onDelete}
          />
        {/each}
      {/if}
    </div>

    <Composer
      placeholder="Reply in thread..."
      {sending}
      {offline}
      onSubmit={onSendReply}
    />
  </aside>
{/if}
