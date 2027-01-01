<script lang="ts">
  import { onDestroy, untrack, type Snippet } from 'svelte';
  import { selectAttachmentClick } from '../lib/feed';
  import { channelLabel } from '../lib/channels';
  import { formatTimeExact } from '../lib/format';
  import { autofocus, focusPanel, rovingList } from '../lib/focus';
  import { preventRepeatedEnter } from '../lib/hotkeys';
  import {
    capturePinnedFocus,
    planLoadMoreFocusTarget,
    planPinnedFocusRecovery,
    restoreLoadMoreFocus,
    restorePinnedFocus,
    sortPinnedItems,
    type PinnedFocusPlan
  } from '../lib/pinnedDrawer';
  import type { Attachment, Channel, Item } from '../lib/types';
  import { fileExtension, formatBytes, formatRelativeDate } from '../lib/format';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import {
    attachmentDragTargets,
    beginNativePointerDrag,
    isTauri,
    prewarmDragAttachments,
    setBrowserAttachmentDragData
  } from '../lib/native';
  import Icon from './Icon.svelte';
  import EditableMessage from './EditableMessage.svelte';
  import { canEditMessage } from '../lib/editRecent';
  import { useMessageEdits } from '../lib/messageEdits.svelte';
  import RichText from './RichText.svelte';

  let {
    open,
    channel,
    items,
    total = null,
    onMore,
    loading = false,
    error = null,
    selectedIds = new Set<string>(),
    selectedAttachments = [],
    selection,
    onClose,
    onRetry,
    onJumpItem,
    onClickTag,
    onJumpChannel,
    onItemContextMenu,
    onAttachmentContextMenu,
    onUnpin,
    onOpenLightbox,
    onToggleSelectAttachment,
    onRangeSelectAttachment,
    onDownloadAttachment,
    onDragError
  }: {
    open: boolean;
    channel: Channel | null;
    items: Item[];
    total?: number | null;
    onMore?: () => void;
    loading?: boolean;
    error?: string | null;
    selectedIds?: Set<string>;
    selectedAttachments?: Attachment[];
    selection?: Snippet;
    onClose: () => void;
    onRetry?: () => void;
    onJumpItem: (item: Item) => void;
    onClickTag: (tag: string) => void;
    onJumpChannel: (slug: string) => void;
    onItemContextMenu: (e: MouseEvent, item: Item) => void;
    onAttachmentContextMenu: (e: MouseEvent, att: Attachment, item: Item) => void;
    onUnpin: (item: Item) => void;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onToggleSelectAttachment?: (att: Attachment) => void;
    onRangeSelectAttachment?: (att: Attachment, scope: Attachment[]) => void;
    onDownloadAttachment?: (att: Attachment) => void;
    onDragError?: (msg: string) => void;
  } = $props();

  const edits = useMessageEdits();
  const inTauri = isTauri();
  const selectionMode = $derived(selectedIds.size > 0);

  const sortedItems = $derived(sortPinnedItems(items));

  let asideEl = $state<HTMLElement>();
  let closeButtonEl = $state<HTMLButtonElement>();
  let loadMoreButtonEl = $state<HTMLButtonElement>();
  let previousItemIds: string[] = [];
  let lastChannelId: string | null = null;
  let pendingFocus: PinnedFocusPlan | null = null;
  let pendingLoadMore: { previousIds: Set<string>; anchorId: string | null; sawLoading: boolean } | null = null;
  let clearLoadMoreListeners: (() => void) | null = null;

  function cancelPendingLoadMore() {
    pendingLoadMore = null;
    clearLoadMoreListeners?.();
    clearLoadMoreListeners = null;
  }

  function beginPendingLoadMore(previousIds: Set<string>, anchorId: string | null) {
    cancelPendingLoadMore();
    pendingLoadMore = { previousIds, anchorId, sawLoading: false };
    const onFocusIn = (e: FocusEvent) => {
      const target = e.target;
      if (target !== asideEl && target !== loadMoreButtonEl) {
        cancelPendingLoadMore();
      }
    };
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target;
      if (!(target instanceof Node && loadMoreButtonEl?.contains(target))) {
        cancelPendingLoadMore();
      }
    };
    document.addEventListener('focusin', onFocusIn, true);
    document.addEventListener('pointerdown', onPointerDown, true);
    clearLoadMoreListeners = () => {
      document.removeEventListener('focusin', onFocusIn, true);
      document.removeEventListener('pointerdown', onPointerDown, true);
    };
  }

  function handleLoadMore() {
    if (!onMore || loading) return;
    if (document.activeElement === loadMoreButtonEl && asideEl) {
      const previousIds = new Set(sortedItems.map((it) => it.id));
      const anchorId = sortedItems.at(-1)?.id ?? null;
      asideEl.focus({ preventScroll: true });
      beginPendingLoadMore(previousIds, anchorId);
    }
    onMore();
  }

  $effect.pre(() => {
    const channelId = open && channel ? channel.id : null;
    if (!channelId) {
      previousItemIds = [];
      lastChannelId = null;
      pendingFocus = null;
      cancelPendingLoadMore();
      return;
    }
    if (lastChannelId && lastChannelId !== channelId) {
      cancelPendingLoadMore();
    }
    lastChannelId = channelId;

    const nextIds = sortedItems.map((it) => it.id);
    const drawer = untrack(() => asideEl);
    if (drawer) {
      const snapshot = capturePinnedFocus(document.activeElement, drawer);
      pendingFocus = planPinnedFocusRecovery(previousItemIds, nextIds, snapshot);
    } else {
      pendingFocus = null;
    }
    previousItemIds = nextIds;
  });

  $effect(() => {
    if (!open || !channel) {
      cancelPendingLoadMore();
      return;
    }
    const currentItems = sortedItems;
    const isLoading = loading;
    const hasMore = Boolean(onMore);
    const drawer = untrack(() => asideEl);
    const closeBtn = untrack(() => closeButtonEl);
    const loadMoreBtn = untrack(() => loadMoreButtonEl);

    if (pendingLoadMore) {
      if (isLoading) {
        pendingLoadMore.sawLoading = true;
      } else if (pendingLoadMore.sawLoading || currentItems.some((it) => !pendingLoadMore!.previousIds.has(it.id))) {
        const pending = pendingLoadMore;
        cancelPendingLoadMore();
        const target = planLoadMoreFocusTarget(
          pending.previousIds,
          pending.anchorId,
          currentItems.map((it) => it.id),
          hasMore
        );
        restoreLoadMoreFocus(target, drawer, loadMoreBtn, closeBtn);
      }
    }

    const plan = pendingFocus;
    if (!plan) return;
    pendingFocus = null;
    restorePinnedFocus(plan, drawer, closeBtn);
  });

  onDestroy(() => {
    cancelPendingLoadMore();
  });

  function dragTargetsFor(att: Attachment): Attachment[] {
    return attachmentDragTargets(att, selectedIds.has(att.id), selectedAttachments);
  }

  function handleAttachmentPointerDown(e: PointerEvent, att: Attachment) {
    if (!inTauri || att.source_offline) return;
    beginNativePointerDrag(e, () => dragTargetsFor(att), {
      onError: (msg) => onDragError?.(msg)
    });
  }
</script>

{#if open && channel}
  <aside
    bind:this={asideEl}
    tabindex="-1"
    use:focusPanel={'drawer'}
    use:rovingList={'article'}
    data-wzyrm-part="pinned-drawer"
    class="workspace-drawer w-[360px] lg:w-[380px]"
    aria-label={`Pinned items in ${channelLabel(channel.slug)}`}
  >
    <div class="workspace-header px-3.5">
      <div class="flex items-center gap-2 min-w-0">
        <Icon name="pin" size={14} class="text-[var(--ink-secondary)]" />
        <span class="text-[13.5px] font-semibold tracking-[-0.01em] text-[var(--ink-primary)] truncate">
          Pinned
        </span>
        {#if sortedItems.length}
          <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)]">
            {Math.max(total ?? 0, sortedItems.length)}
          </span>
        {/if}
      </div>
      <button
        bind:this={closeButtonEl}
        type="button"
        onclick={onClose}
        class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
        use:autofocus
        aria-label="Close pinned drawer"
        data-shortcut="Esc"
      >
        <Icon name="x" size={14} />
      </button>
    </div>

    <div class="flex-1 overflow-y-auto p-3 space-y-2.5">
      {#if loading && sortedItems.length === 0}
        <div class="py-12 flex items-center justify-center gap-2 text-xs text-[var(--ink-muted)] wzyrm-loading-delayed">
          <svg class="w-3 h-3 wzyrm-spin shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.2" stroke-width="1.5" />
            <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
          </svg>
          <span class="font-mono-meta text-[11.5px]">Loading pinned items…</span>
        </div>
      {:else if error && sortedItems.length === 0}
        <div class="py-14 px-6 flex flex-col items-center justify-center text-center">
          <div class="w-9 h-9 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-muted)] mb-2.5">
            <Icon name="alert-circle" size={16} />
          </div>
          <div class="text-[13px] font-medium text-[var(--ink-primary)]">Couldn't load pinned items</div>
          <p class="font-mono-meta text-[11px] text-[var(--ink-muted)] mt-1 max-w-[240px]">{error}</p>
          {#if onRetry}
            <button
              type="button"
              onclick={onRetry}
              class="mt-3 h-7 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] transition cursor-pointer"
            >
              Retry
            </button>
          {/if}
        </div>
      {:else if !loading && !error && sortedItems.length === 0}
        <div class="py-14 px-6 flex flex-col items-center justify-center text-center">
          <div class="w-10 h-10 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-muted)] mb-3">
            <Icon name="pin" size={18} />
          </div>
          <div class="text-[13px] font-medium text-[var(--ink-primary)]">No pinned items</div>
        </div>
      {:else}
        {#each sortedItems as it (it.id)}
          <article tabindex="-1" data-pinned-id={it.id} oncontextmenu={(e) => {
            if (e.target instanceof Element && !e.target.closest('[data-message-editor]')) onItemContextMenu(e, it);
          }} class="group/pin rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)] p-2.5 transition space-y-2">
            <div class="flex items-center justify-between gap-2">
              <time class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]"
                datetime={it.pinned_at || it.created_at} title={formatTimeExact(it.pinned_at || it.created_at)}>
                pinned {formatRelativeDate(it.pinned_at || it.created_at)}
              </time>
              <div class="pin-actions flex items-center gap-0.5">
                <button
                  type="button"
                  data-pinned-action="jump"
                  onclick={() => onJumpItem(it)}
                  class="px-1.5 py-0.5 rounded-sm text-[11px] font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
                  title="Jump to item in channel"
                >
                  Jump
                </button>
                <button
                  type="button"
                  data-pinned-action="unpin"
                  onkeydown={preventRepeatedEnter}
                  onclick={() => onUnpin(it)}
                  class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] hover:bg-[var(--status-danger-soft)] transition cursor-pointer"
                  data-tip
                  aria-label="Unpin item"
                >
                  <Icon name="x" size={13} />
                </button>
                {#if canEditMessage(it) && !edits.editing(it.id, 'pinned')}
                  <button type="button" data-edit-message onclick={() => edits.start(it.id, 'pinned')}
                    class="header-button" aria-label="Edit message" data-tip data-shortcut="E">
                    <Icon name="pencil" size={14} />
                  </button>
                {/if}
              </div>
            </div>

            <EditableMessage item={it} surface="pinned">
              {#if it.body && (it.attachments?.length || it.body.trim() !== it.links?.[0]?.url)}
                <div role="presentation" onclick={(e) => {
                  if (e.target instanceof Element && e.target.closest('a, button, pre')) return;
                  if (window.getSelection()?.isCollapsed === false) return;
                  e.currentTarget.closest('article')?.focus({ preventScroll: true });
                  onJumpItem(it);
                }}>
                  <RichText body={it.body} itemId={it.id} {onClickTag} {onJumpChannel} />
                </div>
              {/if}
            </EditableMessage>

            {#if it.links && it.links.length > 0 && !it.attachments?.length}
              {@const lk = it.links[0]}
              <a
                href={lk.canonical_url || lk.url}
                target="_blank"
                rel="noopener noreferrer"
                class="flex items-center gap-2 px-2 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] hover:border-[var(--border-subtle)] text-xs transition"
              >
                <Icon name="link" size={13} class="text-[var(--ink-muted)]" />
                <div class="min-w-0 flex-1">
                  <div class="text-[var(--ink-primary)] truncate">{lk.title || lk.domain}</div>
                  <div class="font-mono-meta text-[10px] text-[var(--ink-muted)] truncate">{lk.domain}</div>
                </div>
              </a>
            {/if}

            {#if it.attachments && it.attachments.length > 0}
              <div class="space-y-1.5">
                {#each it.attachments as att (att.id)}
                  {@const isSel = selectedIds.has(att.id)}
                  <!-- svelte-ignore a11y_no_static_element_interactions -->
                  <div
                    data-pinned-file={att.id}
                    draggable={!inTauri && !att.source_offline}
                    onpointerenter={() => inTauri && prewarmDragAttachments([att], { eager: true })}
                    onpointerdown={(e) => handleAttachmentPointerDown(e, att)}
                    oncontextmenu={(e) => onAttachmentContextMenu(e, att, it)}
                    ondragstart={(e) => !inTauri && setBrowserAttachmentDragData(e, dragTargetsFor(att))}
                    class={`group/patt flex items-center gap-2 p-1.5 rounded-md border transition select-none cursor-grab ${
                      isSel
                        ? 'border-[var(--accent)] ring-1 ring-[var(--accent)] bg-[var(--accent-soft)]'
                        : 'border-[var(--border-hairline)] bg-[var(--bg-subtle)] hover:border-[var(--border-subtle)]'
                    }`}
                    title={inTauri ? 'Drag directly out into another app' : att.filename}
                  >
                    {#if onToggleSelectAttachment}
                      <button
                        type="button"
                        onpointerdown={(e) => e.stopPropagation()}
                        onclick={(e) => selectAttachmentClick(e, att, it.attachments ?? [], onToggleSelectAttachment, onRangeSelectAttachment, true)}
                        class={`w-4 h-4 rounded-[4px] border flex items-center justify-center shrink-0 transition cursor-pointer ${
                          isSel
                            ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
                            : selectionMode
                              ? 'border-[var(--ink-muted)] bg-[var(--bg-canvas)] text-transparent opacity-100'
                              : 'border-[var(--ink-muted)] bg-[var(--bg-canvas)] text-transparent opacity-0 group-hover/patt:opacity-100 focus:opacity-100'
                        }`}
                        data-attachment-select={selectionMode}
                        aria-pressed={isSel}
                        aria-label={isSel ? `Deselect ${att.filename}` : `Select ${att.filename}`}
                      >
                        <Icon name="check" size={10} strokeWidth={2.4} />
                      </button>
                    {/if}

                    {#if att.kind === 'image' || att.thumb_url}
                      <button
                        type="button"
                        onclick={(e) => {
                          if (!selectAttachmentClick(e, att, it.attachments ?? [], onToggleSelectAttachment, onRangeSelectAttachment)) {
                            onOpenLightbox(att, it);
                          }
                        }}
                        aria-label={`Preview ${att.filename}`}
                        class="w-9 h-9 rounded-sm overflow-hidden border border-[var(--border-hairline)] bg-[var(--bg-canvas)] shrink-0 cursor-zoom-in"
                      >
                        <AssetThumbnail item={it} attachment={att} size={36} fill />
                      </button>
                    {:else}
                      <div class="w-9 h-9 rounded-sm border border-[var(--border-hairline)] bg-[var(--bg-canvas)] flex items-center justify-center text-[var(--ink-secondary)] shrink-0">
                        <Icon name={att.kind === 'audio' ? 'music' : att.kind === 'video' ? 'video' : 'file-text'} size={15} />
                      </div>
                    {/if}

                    <div class="min-w-0 flex-1">
                      <div class="text-xs font-medium text-[var(--ink-primary)] truncate">{att.filename}</div>
                      <div class="font-mono-meta text-[10px] text-[var(--ink-muted)]">
                        {fileExtension(att.filename)} · {formatBytes(att.size_bytes)}
                      </div>
                    </div>

                    {#if !att.source_offline && onDownloadAttachment}
                      <button
                        type="button"
                        onpointerdown={(e) => e.stopPropagation()}
                        onclick={() => onDownloadAttachment(att)}
                        class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
                        title={`Download ${att.filename}`}
                        aria-label={`Download ${att.filename}`}
                      >
                        <Icon name="download" size={13} />
                      </button>
                    {/if}
                    <div class="text-[var(--ink-faint)] group-hover/patt:text-[var(--ink-secondary)] pr-0.5 shrink-0">
                      <Icon name="grip" size={13} />
                    </div>
                  </div>
                {/each}
              </div>
            {/if}
          </article>
        {/each}
        {#if error}<p class="text-xs text-[var(--status-danger-ink)]" role="alert">{error}</p>{/if}
        {#if onMore}
          <button
            bind:this={loadMoreButtonEl}
            class="header-button w-full justify-center"
            type="button"
            disabled={loading}
            onkeydown={preventRepeatedEnter}
            onclick={handleLoadMore}
          >
            {loading ? 'Loading pins…' : 'Load more pins'}
          </button>
        {/if}
      {/if}
    </div>
    {@render selection?.()}
  </aside>
{/if}

<style>
  @media (pointer: coarse) {
    .pin-actions button, [data-pinned-file] button:not([data-attachment-select]) {
      display: grid;
      place-items: center;
      min-width: 44px;
      min-height: 44px;
    }
  }
  aside > :global([data-wzyrm-part="selection-bar"]) {
    position: static;
    translate: none;
    align-self: center;
    flex: none;
    margin-bottom: 12px;
  }
</style>
