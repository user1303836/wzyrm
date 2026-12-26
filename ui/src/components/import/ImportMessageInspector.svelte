<script lang="ts">
  import {
    importPreviewMediaUrl,
    isExcludedByRule,
    isMessageIncluded,
    messageDomains,
    resolvePreviewAttachmentDisplay,
    type PreviewMessage,
    type SelectionSpec
  } from '../../lib/discordImport';
  import { safeExternalLink } from '../../lib/externalLink';
  import { formatBytes, formatTimeExact } from '../../lib/format';
  import { isTauri, openExternalUrl } from '../../lib/native';
  import Icon from '../Icon.svelte';
  import RichText from '../RichText.svelte';

  let {
    batchId,
    message,
    selection,
    canRefreshCdn = false,
    onClose,
    onToggleMessage,
    onExcludeAuthor,
    onRestoreAuthor,
    onExcludeDomain,
    onRestoreDomain
  }: {
    batchId: string;
    message: PreviewMessage | null;
    selection: SelectionSpec;
    canRefreshCdn?: boolean;
    onClose?: () => void;
    onToggleMessage: () => void;
    onExcludeAuthor: (authorId: string) => void;
    onRestoreAuthor: (authorId: string) => void;
    onExcludeDomain: (domain: string) => void;
    onRestoreDomain: (domain: string) => void;
  } = $props();

  let failedRefs = $state<Set<string>>(new Set());

  $effect(() => {
    void message?.id;
    void canRefreshCdn;
    failedRefs = new Set();
  });

  const included = $derived(message ? isMessageIncluded(message, selection) : false);
  const rule = $derived(message ? isExcludedByRule(message, selection) : null);
  const domains = $derived(message ? messageDomains(message) : []);
  const safeJumpUrl = $derived(
    message?.jump_url && safeExternalLink(message.jump_url) ? message.jump_url : ''
  );
  const totalAttachmentBytes = $derived(
    (message?.attachments ?? []).reduce((sum, a) => sum + (a.size_bytes ?? 0), 0)
  );
  const authorExcluded = $derived(
    Boolean(message?.author_id && selection.excluded_author_ids.includes(message.author_id))
  );

  function markFailed(ref: string) {
    if (failedRefs.has(ref)) return;
    const next = new Set(failedRefs);
    next.add(ref);
    failedRefs = next;
  }
</script>

<aside class="w-full md:w-[320px] flex-1 md:flex-none shrink-0 flex flex-col h-full min-h-0 overflow-hidden bg-[var(--bg-canvas)] border-t md:border-t-0 md:border-l border-[var(--border-hairline)]">
  {#if onClose}
    <div class="md:hidden px-3.5 py-2 border-b border-[var(--border-hairline)] bg-[var(--bg-subtle)]/35 flex items-center justify-between shrink-0">
      <button
        type="button"
        onclick={onClose}
        class="inline-flex items-center gap-1.5 text-[11.5px] font-medium text-[var(--ink-primary)] hover:text-[var(--accent)] cursor-pointer"
      >
        <Icon name="arrow-left" size={13} />
        <span>Back to list</span>
      </button>
      <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">Message details</span>
    </div>
  {/if}
  {#if !message}
    <div class="flex-1 flex flex-col items-center justify-center text-center px-5 text-[11.5px] text-[var(--ink-muted)] space-y-1">
      <Icon name="info" size={16} class="text-[var(--ink-faint)]" />
      <span>Select a message to inspect its full text and attachments.</span>
    </div>
  {:else}
    <!-- Header -->
    <div class="px-3.5 py-3 border-b border-[var(--border-hairline)] space-y-1 shrink-0">
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-1.5 min-w-0">
          <span class="text-[12.5px] font-medium text-[var(--ink-primary)] truncate">
            {message.author_name}
          </span>
          {#if message.author_username && message.author_username !== message.author_name}
            <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
              @{message.author_username}
            </span>
          {/if}
          {#if message.author_is_bot}
            <span class="px-1 py-px rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] font-mono-meta text-[9.5px] uppercase text-[var(--ink-muted)] shrink-0">
              bot
            </span>
          {/if}
        </div>
        {#if safeJumpUrl}
          <a
            href={safeJumpUrl}
            target="_blank"
            rel="noopener noreferrer"
            onclick={(e) => {
              if (isTauri()) {
                e.preventDefault();
                void openExternalUrl(safeJumpUrl).catch(() => {});
              }
            }}
            class="inline-flex items-center gap-1 text-[11px] text-[var(--accent)] hover:underline shrink-0"
            title="Open original message in Discord"
          >
            <span>Open</span>
            <Icon name="external-link" size={11} />
          </a>
        {/if}
      </div>

      <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] tabular-nums truncate">
        {#if message.channel_name}#{message.channel_name} ·{' '}{/if}{formatTimeExact(message.timestamp)}
      </div>
    </div>

    <!-- Scrollable body -->
    <div class="flex-1 overflow-y-auto px-3.5 py-3 space-y-3.5 min-h-0">
      {#if message.reply_to}
        <div class="flex items-center gap-1.5 text-[11px] text-[var(--ink-muted)] pb-2 border-b border-[var(--border-hairline)]">
          <Icon name="reply" size={12} class="shrink-0" />
          <span class="truncate">
            Replying to <strong class="font-medium text-[var(--ink-secondary)]">{message.reply_to.author_name || 'a message'}</strong>{#if message.reply_to.excerpt}{' '}— {message.reply_to.excerpt}{/if}
          </span>
        </div>
      {/if}

      {#if message.content?.trim()}
        <RichText body={message.content} />
      {:else if !message.stickers?.length && !message.attachments?.length && !message.embeds?.length && !message.poll}
        <div class="text-[11.5px] text-[var(--ink-muted)] italic">No text body</div>
      {/if}

      {#if message.poll}
        <div class="rounded-lg border border-[var(--border-hairline)] bg-[var(--bg-subtle)]/40 p-2.5 space-y-1.5 text-[11.5px]">
          <div class="font-mono-meta text-[10px] uppercase text-[var(--ink-muted)]">Poll</div>
          <div class="font-medium text-[var(--ink-primary)]">{message.poll.question}</div>
          {#if message.poll.answers?.length}
            <ul class="space-y-1 pt-0.5">
              {#each message.poll.answers as ans, aIdx (`${ans.id ?? aIdx}-${ans.text}`)}
                <li class="flex items-center justify-between gap-2 text-[var(--ink-secondary)]">
                  <span class="truncate">{ans.emoji ? `${ans.emoji} ` : ''}{ans.text}</span>
                  {#if ans.count != null}
                    <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] tabular-nums shrink-0">{ans.count}</span>
                  {/if}
                </li>
              {/each}
            </ul>
          {/if}
        </div>
      {/if}

      {#if message.stickers?.length}
        <div class="flex flex-wrap gap-1.5 pt-1">
          {#each message.stickers as sticker (sticker.id)}
            <span class="inline-flex items-center gap-1 px-2 py-0.5 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11px] text-[var(--ink-secondary)]">
              <span class="font-mono-meta text-[10px] text-[var(--ink-muted)]">sticker</span>
              <span>{sticker.name}</span>
            </span>
          {/each}
        </div>
      {/if}

      {#if message.embeds?.length}
        <div class="space-y-1.5 pt-1">
          {#each message.embeds as emb, idx (`${emb.url || emb.title}-${idx}`)}
            <div class="pl-2.5 border-l-2 border-[var(--border-strong)] space-y-1 text-[11.5px]">
              {#if emb.author_name || emb.site_name || emb.domain}
                <div class="font-mono-meta text-[10px] text-[var(--ink-muted)]">{emb.author_name || emb.site_name || emb.domain}</div>
              {/if}
              {#if emb.title}
                <div class="font-medium text-[var(--ink-primary)]">{emb.title}</div>
              {/if}
              {#if emb.description}
                <div class="text-[var(--ink-secondary)] line-clamp-4">{emb.description}</div>
              {/if}
              {#if emb.fields?.length}
                <div class="grid grid-cols-1 gap-1 pt-0.5">
                  {#each emb.fields as field, fIdx (`${field.name}-${fIdx}`)}
                    <div class="text-[11px]">
                      {#if field.name}
                        <span class="font-medium text-[var(--ink-primary)]">{field.name}: </span>
                      {/if}
                      <span class="text-[var(--ink-secondary)]">{field.value}</span>
                    </div>
                  {/each}
                </div>
              {/if}
              {#if emb.footer}
                <div class="font-mono-meta text-[10px] text-[var(--ink-muted)] pt-0.5">{emb.footer}</div>
              {/if}
            </div>
          {/each}
        </div>
      {/if}

      {#if message.attachments?.length}
        <div class="pt-2 border-t border-[var(--border-hairline)] space-y-2">
          <div class="text-[11px] font-medium text-[var(--ink-muted)] font-mono-meta tabular-nums">
            Attachments ({message.attachments.length}{totalAttachmentBytes > 0 ? ` · ${formatBytes(totalAttachmentBytes)}` : ''})
          </div>
          <div class="space-y-1.5">
            {#each message.attachments as att, idx (`${att.ref || att.filename}-${idx}`)}
              {@const display = resolvePreviewAttachmentDisplay(att, canRefreshCdn, Boolean(att.ref && failedRefs.has(att.ref)))}
              <div class="flex items-center gap-2.5 p-1.5 rounded-lg bg-[var(--bg-subtle)]/55 border border-[var(--border-hairline)]">
                {#if display.showImage}
                  <img
                    src={importPreviewMediaUrl(batchId, att.ref, att.media_proxy_url)}
                    alt={att.alt_text || att.filename}
                    loading="lazy"
                    decoding="async"
                    draggable="false"
                    onerror={() => markFailed(att.ref)}
                    class="w-10 h-10 rounded-md object-cover bg-[var(--bg-canvas)] border border-[var(--border-hairline)] shrink-0"
                  />
                {:else}
                  <div class="w-10 h-10 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-muted)] shrink-0">
                    <Icon name={display.showExpired || display.showUnavailable ? 'alert-circle' : display.isImage ? 'image' : (att.kind === 'audio' ? 'waveform' : att.kind === 'video' ? 'video' : 'file')} size={15} />
                  </div>
                {/if}
                <div class="min-w-0 flex-1">
                  <div class="text-[11.5px] font-medium text-[var(--ink-primary)] truncate" title={att.filename}>
                    {att.filename}
                  </div>
                  <div class="font-mono-meta text-[10px] text-[var(--ink-muted)] tabular-nums">
                    {#if display.showExpired}
                      <span class="text-[var(--status-warn-ink)]">Attachment expired</span>
                    {:else if display.showUnavailable}
                      <span class="text-[var(--ink-muted)]">Preview unavailable</span>
                    {:else}
                      {att.size_bytes ? formatBytes(att.size_bytes) : (att.mime_type || att.content_type || 'File')}
                    {/if}
                  </div>
                </div>
              </div>
            {/each}
          </div>
        </div>
      {/if}

      {#if message.reactions?.length}
        <div class="pt-2 border-t border-[var(--border-hairline)] flex flex-wrap gap-1">
          {#each message.reactions as r, idx (`${r.emoji || r.name}-${idx}`)}
            <span class="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11px] text-[var(--ink-primary)]">
              <span>{r.emoji || r.name}</span>
              <span class="font-mono-meta text-[10px] text-[var(--ink-secondary)] tabular-nums">{r.count}</span>
            </span>
          {/each}
        </div>
      {/if}
    </div>

    <!-- Curate Actions -->
    <div class="px-3.5 py-2.5 border-t border-[var(--border-hairline)] space-y-1.5 shrink-0 bg-[var(--bg-subtle)]/30">
      {#if !rule}
        <button
          type="button"
          onclick={onToggleMessage}
          class="w-full h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium text-[var(--ink-primary)] text-left flex items-center justify-between transition-colors duration-100 cursor-pointer"
        >
          <span>{included ? 'Exclude this message' : 'Include this message'}</span>
          <kbd>Space</kbd>
        </button>
      {:else}
        <div class="px-2.5 py-1.5 rounded-md bg-[var(--bg-subtle)] text-[11px] text-[var(--ink-muted)]">
          Excluded by rule ({rule.kind}: {rule.value})
        </div>
      {/if}

      {#if selection.mode === 'exclude' && message.author_id}
        {#if authorExcluded}
          <button
            type="button"
            onclick={() => onRestoreAuthor(message.author_id)}
            class="w-full h-7 px-2.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:bg-[var(--bg-hover)] text-[11.5px] text-[var(--accent)] text-left truncate transition-colors duration-100 cursor-pointer"
          >
            Restore all from @{message.author_username || message.author_name}
          </button>
        {:else}
          <button
            type="button"
            onclick={() => onExcludeAuthor(message.author_id)}
            class="w-full h-7 px-2.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:bg-[var(--bg-hover)] text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] text-left truncate transition-colors duration-100 cursor-pointer"
          >
            Exclude all from @{message.author_username || message.author_name}
          </button>
        {/if}
      {/if}

      {#if selection.mode === 'exclude' && domains.length > 0}
        {#each domains.slice(0, 2) as dom (dom)}
          {@const domExcluded = selection.excluded_domains.includes(dom)}
          <button
            type="button"
            onclick={() => (domExcluded ? onRestoreDomain(dom) : onExcludeDomain(dom))}
            class="w-full h-7 px-2.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:bg-[var(--bg-hover)] text-[11.5px] text-left truncate transition-colors duration-100 cursor-pointer"
            class:text-[var(--accent)]={domExcluded}
            class:text-[var(--ink-secondary)]={!domExcluded}
          >
            {domExcluded ? `Restore ${dom}` : `Exclude all from ${dom}`}
          </button>
        {/each}
      {/if}
    </div>
  {/if}
</aside>
