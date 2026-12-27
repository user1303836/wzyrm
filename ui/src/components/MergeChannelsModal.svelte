<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { mergeChannels, previewMergeChannels } from '../lib/api';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { channelLabel } from '../lib/channels';
  import { normalizeChannelDisplayName, validateMergeName } from '../lib/channelMerge';
  import type { MergeDraftPreview } from '../lib/drafts';
  import { autofocus, escape, focusPanel, overlayDrag } from '../lib/focus';
  import { preventRepeatedEnter } from '../lib/hotkeys';
  import { formatTTL } from '../lib/format';
  import type {
    Channel,
    MergeChannelsPreviewResponse,
    MergeChannelsResponse,
    MergeChannelSourceSummary
  } from '../lib/types';
  import ChannelSymbol from './ChannelSymbol.svelte';
  import Icon from './Icon.svelte';

  let {
    sourceChannels,
    allChannels,
    draftPreview = null,
    onClose,
    onMerged
  }: {
    sourceChannels: Channel[];
    allChannels: Channel[];
    draftPreview?: MergeDraftPreview | null;
    onClose: () => void;
    onMerged: (result: MergeChannelsResponse) => void | Promise<void>;
  } = $props();

  const initialSourceIds = untrack(() => sourceChannels.map((ch) => ch.id));
  const initialSnapshots = untrack(() => new Map(sourceChannels.map((ch) => [ch.id, ch])));

  let nameInput = $state('');
  let step = $state<'configure' | 'confirm'>('configure');
  let response = $state.raw<MergeChannelsPreviewResponse | null>(null);
  let previewSources = $state('');
  let previewTargetName = $state<string | null>(null);
  let loadingPreview = $state(true);
  let previewError = $state<string | null>(null);
  let submitting = $state(false);
  let submitError = $state<string | null>(null);
  let copiedDraft = $state<'copied' | 'failed' | null>(null);
  let disposed = false;

  async function copyCombinedDraft() {
    if (!draftPreview?.combinedBody) return;
    copiedDraft = (await copyTextWithFallback(draftPreview.combinedBody)) ? 'copied' : 'failed';
  }

  onDestroy(() => {
    disposed = true;
  });

  export function isSubmitting(): boolean {
    return submitting;
  }

  const liveById = $derived(new Map(allChannels.map((ch) => [ch.id, ch])));
  const missingSourceChannels = $derived(
    initialSourceIds
      .filter((id) => !liveById.has(id))
      .map((id) => initialSnapshots.get(id))
      .filter((ch): ch is Channel => !!ch)
  );
  const liveSources = $derived(
    initialSourceIds
      .map((id) => liveById.get(id) ?? initialSnapshots.get(id))
      .filter((ch): ch is Channel => !!ch)
  );
  const sourcesStale = $derived(!submitting && (missingSourceChannels.length > 0 || liveSources.length < 2));
  const sourceVersion = $derived(JSON.stringify(liveSources));
  const preview = $derived(previewSources === sourceVersion ? response : null);

  const validation = $derived(validateMergeName(nameInput, liveSources, allChannels));
  const normalizedName = $derived(normalizeChannelDisplayName(nameInput));

  // A live change to a selected channel invalidates counts on both steps.
  $effect(() => {
    const ids = initialSourceIds;
    const targetName = normalizedName;
    const version = sourceVersion;
    if (submitting || sourcesStale) {
      loadingPreview = false;
      return;
    }
    const controller = new AbortController();
    const hasInitialPreview = untrack(() => response !== null);
    loadingPreview = true;
    previewError = null;
    const timer = setTimeout(() => {
      void previewMergeChannels(
        { source_channel_ids: ids, name: targetName, dry_run: true },
        controller.signal
      )
        .then((res) => {
          if (controller.signal.aborted) return;
          response = res;
          previewSources = version;
          previewTargetName = targetName;
          loadingPreview = false;
        })
        .catch((err) => {
          if (controller.signal.aborted) return;
          loadingPreview = false;
          previewError = err instanceof Error ? err.message : 'Could not load merge preview.';
        });
    }, hasInitialPreview ? 140 : 0);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  });

  const serverPreviewMatches = $derived(
    Boolean(preview) && previewTargetName === normalizedName && !loadingPreview
  );
  const resolvedSlug = $derived(
    (serverPreviewMatches && preview?.target_slug) || validation.slug
  );
  const effectiveError = $derived.by(() => {
    if (sourcesStale) {
      return 'One or more selected channels changed on another device. Close and reselect to continue.';
    }
    if (!normalizedName) return null;
    if (!validation.valid) return validation.error ?? 'Enter a valid channel name.';
    if (serverPreviewMatches && preview && !preview.name_valid) {
      return preview.name_error || 'This channel name cannot be used.';
    }
    return null;
  });
  const reusingChannel = $derived.by(() => {
    if (serverPreviewMatches && preview) {
      return preview.reusing_channel_id
        ? liveSources.find((ch) => ch.id === preview!.reusing_channel_id)
        : undefined;
    }
    return validation.reusingChannel;
  });
  const canReview = $derived(
    !sourcesStale &&
    !submitting &&
    Boolean(normalizedName) &&
    validation.valid &&
    !effectiveError &&
    (
      (serverPreviewMatches && Boolean(preview?.name_valid)) ||
      (Boolean(previewError) && !loadingPreview && !validation.nonLatinFallback && (!response || Boolean(preview)))
    )
  );

  const sourceSummaries = $derived.by((): MergeChannelSourceSummary[] => {
    if (preview?.sources?.length) return preview.sources;
    return liveSources.map((ch) => ({
      id: ch.id,
      slug: ch.slug,
      name: ch.name,
      icon: ch.icon,
      top_level_items: ch.item_count || 0,
      reply_items: 0,
      threads: ch.threads?.length ?? 0,
      archived_threads: 0,
      pinned_items: ch.pinned_count ?? 0,
      deleted_items: 0,
      deleted_attachments: 0,
      attachments: 0,
      default_ttl_sec: ch.default_ttl_sec
    }));
  });

  const totals = $derived.by(() => {
    if (preview?.counts) return preview.counts;
    const top = sourceSummaries.reduce((n, s) => n + s.top_level_items, 0);
    const threads = sourceSummaries.reduce((n, s) => n + s.threads, 0);
    const pinned = sourceSummaries.reduce((n, s) => n + s.pinned_items, 0);
    return {
      top_level_items: top,
      reply_items: 0,
      total_live_items: top,
      threads,
      archived_threads: 0,
      pinned_items: pinned,
      deleted_items: 0,
      deleted_attachments: 0,
      attachments: 0
    };
  });

  const hasEphemeralToPermanent = $derived(
    Boolean(preview?.has_ephemeral_sources && !preview.target_default_ttl_sec)
  );
  const targetTtl = $derived(preview?.target_default_ttl_sec ?? null);

  function plural(n: number, one: string, many = `${one}s`) {
    return `${n.toLocaleString()} ${n === 1 ? one : many}`;
  }

  function sourceMeta(src: MergeChannelSourceSummary): string {
    const parts: string[] = [plural(src.top_level_items, 'post')];
    if (src.reply_items > 0) parts.push(plural(src.reply_items, 'reply', 'replies'));
    const allThreads = src.threads + src.archived_threads;
    if (allThreads > 0) parts.push(plural(allThreads, 'thread'));
    if (src.pinned_items > 0) parts.push(`${src.pinned_items} pinned`);
    if (src.deleted_items > 0) parts.push(`${src.deleted_items} in Trash`);
    return parts.join(' · ');
  }

  function pickSourceName(ch: Channel) {
    nameInput = ch.name || ch.slug;
    submitError = null;
  }

  export function handleEscape() {
    if (submitting) return;
    if (step === 'confirm') {
      step = 'configure';
      submitError = null;
      return;
    }
    onClose();
  }

  function goToConfirm(e?: SubmitEvent) {
    e?.preventDefault();
    if (!canReview) return;
    submitError = null;
    step = 'confirm';
  }

  async function executeMerge() {
    if (submitting || sourcesStale || !canReview) return;
    submitting = true;
    submitError = null;
    try {
      const result = await mergeChannels({
        source_channel_ids: initialSourceIds,
        name: normalizedName
      });
      if (!disposed) await onMerged(result);
    } catch (err) {
      if (!disposed) {
        submitError = err instanceof Error ? err.message : 'Could not merge channels. Try again.';
      }
    } finally {
      if (!disposed) submitting = false;
    }
  }
</script>

<div
  class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-4"
  role="dialog"
  aria-modal="true"
  aria-label={step === 'confirm' ? `Confirm merge into #${resolvedSlug || normalizedName}` : `Merge ${liveSources.length} channels`}
  data-merge-channels-modal="true"
>
  <button
    type="button"
    aria-label="Close dialog"
    onclick={() => !submitting && onClose()}
    use:overlayDrag
    class="fixed inset-0 cursor-default"
  ></button>

  <div
    data-wzyrm-part="modal"
    data-wzyrm-kind="merge"
    use:focusPanel
    tabindex="-1"
    use:escape={handleEscape}
    class="modal-panel relative z-10 w-full max-w-[500px] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden"
    style="box-shadow: var(--shadow-popover);"
  >
    <header
      data-tauri-drag-region
      class="h-11 px-4 border-b border-[var(--border-hairline)] flex items-center justify-between gap-2"
    >
      <div class="flex items-center gap-2 min-w-0">
        <Icon name="merge" size={16} class="text-[var(--ink-secondary)] shrink-0" />
        <h2 class="text-[14.5px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)] truncate">
          {step === 'confirm'
            ? `Confirm merge into #${resolvedSlug || normalizedName}`
            : `Merge ${liveSources.length} channels`}
        </h2>
      </div>
      <button
        type="button"
        disabled={submitting}
        onclick={onClose}
        aria-label="Close"
        class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer disabled:opacity-40"
      >
        <Icon name="x" size={14} />
      </button>
    </header>

    {#if step === 'configure'}
      <form onsubmit={goToConfirm} class="p-4 space-y-4">
        {#if sourcesStale}
          <div role="alert" class="px-3 py-2 rounded-lg bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)] text-[12px] leading-snug flex items-start gap-2">
            <Icon name="alert-circle" size={14} class="shrink-0 mt-0.5" />
            <span>{effectiveError}</span>
          </div>
        {/if}

        <!-- Selected sources & accurate counts -->
        <div class="rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] divide-y divide-[var(--border-hairline)]">
          <div class="px-3 py-2 space-y-1.5 max-h-[156px] overflow-y-auto">
            {#each sourceSummaries as src (src.id)}
              <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-0.5 text-[12.5px]">
                <span class="flex items-center gap-1.5 min-w-0 max-w-full text-[var(--ink-primary)] font-medium">
                  <ChannelSymbol channel={src} size={14} class="text-[var(--ink-muted)] shrink-0" />
                  <span class="break-words min-w-0">{src.name || src.slug}</span>
                  {#if src.default_ttl_sec}
                    <span class="font-mono-meta text-[10.5px] font-normal px-1 py-0.2 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-hairline)] text-[var(--ink-muted)] shrink-0">
                      {formatTTL(src.default_ttl_sec)}
                    </span>
                  {/if}
                </span>
                <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] tabular-nums">
                  {sourceMeta(src)}
                </span>
              </div>
            {/each}
          </div>
          <div class="px-3 py-2 flex items-baseline justify-between gap-3 text-[11.5px] text-[var(--ink-secondary)]">
            <span class="shrink-0 whitespace-nowrap">Total</span>
            <span class="font-mono-meta tabular-nums text-[var(--ink-primary)] text-right flex flex-wrap justify-end gap-x-1.5">
              <span class="whitespace-nowrap">{plural(totals.top_level_items, 'post')}</span>
              {#if totals.reply_items > 0}
                <span class="whitespace-nowrap">· {plural(totals.reply_items, 'reply', 'replies')}</span>
              {/if}
              {#if totals.threads + totals.archived_threads > 0}
                <span class="whitespace-nowrap">· {plural(totals.threads + totals.archived_threads, 'thread')}</span>
              {/if}
              {#if totals.pinned_items > 0}
                <span class="whitespace-nowrap">· {totals.pinned_items} pinned</span>
              {/if}
              {#if totals.deleted_items > 0}
                <span class="whitespace-nowrap">· {totals.deleted_items} in Trash</span>
              {/if}
            </span>
          </div>
        </div>

        {#if previewError}
          <div role="alert" class="text-[11.5px] text-[var(--status-warn-ink)]">
            {previewError}
          </div>
        {/if}

        {#if draftPreview?.exceedsLimit}
          <div
            role="alert"
            data-merge-draft-warning="true"
            class="px-3 py-2.5 rounded-lg bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 text-[var(--status-warn-ink)] text-[12px] leading-snug space-y-2"
          >
            <div class="flex items-start gap-2">
              <Icon name="alert-circle" size={14} class="shrink-0 mt-0.5" />
              <span>
                Combined unsent drafts total <strong>{draftPreview.length.toLocaleString()}</strong> characters (over the {draftPreview.limit.toLocaleString()}-character autosave limit). The full text stays in the merged composer while this tab stays open, but only the first {draftPreview.limit.toLocaleString()} characters can be saved across a reload.
              </span>
            </div>
            <div class="flex items-center justify-end">
              <button
                type="button"
                onclick={copyCombinedDraft}
                class="h-7 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[11.5px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
              >
                {copiedDraft === 'copied' ? 'Copied combined draft' : copiedDraft === 'failed' ? 'Could not copy' : 'Copy combined draft'}
              </button>
            </div>
          </div>
        {/if}

        <!-- Merged channel name input + one-click keep chips -->
        <div class="space-y-2">
          <label for="merge-channel-name" class="block text-[12px] font-medium text-[var(--ink-primary)]">
            Merged channel name
          </label>
          <div class="relative flex items-center">
            <span class="absolute left-2.5 text-[var(--ink-muted)] pointer-events-none">
              <ChannelSymbol size={14} />
            </span>
            <input
              id="merge-channel-name"
              type="text"
              use:autofocus
              bind:value={nameInput}
              onkeydown={preventRepeatedEnter}
              disabled={sourcesStale || submitting}
              placeholder="Choose a new name or pick one below"
              autocomplete="off"
              spellcheck="false"
              aria-invalid={Boolean(effectiveError) || undefined}
              style="--focus-offset: 0px;"
              class={`w-full h-9 pl-8 pr-3 rounded-lg bg-[var(--bg-canvas)] border text-[13px] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none transition-colors duration-100 ${
                effectiveError
                  ? 'border-[var(--status-danger)]'
                  : 'border-[var(--border-subtle)] focus:border-[var(--accent-border)]'
              }`}
            />
          </div>

          <!-- Keep existing source name chips -->
          <div class="flex items-center gap-1.5 flex-wrap" role="group" aria-label="Keep an existing channel name">
            <span class="text-[11px] text-[var(--ink-muted)] mr-0.5">Keep name:</span>
            {#each liveSources as src (src.id)}
              {@const activeChip = normalizedName.toLowerCase() === normalizeChannelDisplayName(src.name || src.slug).toLowerCase()}
              <button
                type="button"
                disabled={sourcesStale || submitting}
                onclick={() => pickSourceName(src)}
                aria-pressed={activeChip}
                class={`h-6 px-2 rounded-md text-[11.5px] font-medium inline-flex items-center gap-1 border transition cursor-pointer disabled:opacity-40 ${
                  activeChip
                    ? 'bg-[var(--accent-soft)] border-[var(--accent-border)] text-[var(--ink-primary)]'
                    : 'bg-[var(--bg-subtle)] border-[var(--border-hairline)] text-[var(--ink-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--ink-primary)]'
                }`}
              >
                <span>{channelLabel(src)}</span>
              </button>
            {/each}
          </div>

          <!-- Live slug preview / validation message -->
          {#if effectiveError && !sourcesStale}
            <p role="alert" class="text-[11.5px] text-[var(--status-danger-ink)] leading-snug">
              {effectiveError}
            </p>
          {:else if normalizedName}
            <p class="text-[11.5px] text-[var(--ink-muted)] leading-snug font-mono-meta" data-merge-slug-preview>
              {#if reusingChannel}
                Reuses <span class="text-[var(--ink-primary)]">#{resolvedSlug || reusingChannel.slug}</span> · other selected channels merge into it
              {:else if resolvedSlug}
                Creates <span class="text-[var(--ink-primary)]">#{resolvedSlug}</span> · all {liveSources.length} channels merge into it
              {:else if loadingPreview}
                Checking channel name…
              {/if}
            </p>
          {/if}
        </div>

        <!-- Plain-English guarantees -->
        <ul class="space-y-1 text-[12px] text-[var(--ink-secondary)] leading-relaxed">
          <li class="flex items-start gap-2">
            <Icon name="check" size={13} class="text-[var(--ink-muted)] shrink-0 mt-1" />
            <span>Chronological message order, threads, replies, pins, and post references are preserved.</span>
          </li>
          <li class="flex items-start gap-2">
            <Icon name="check" size={13} class="text-[var(--ink-muted)] shrink-0 mt-1" />
            <span>Shelf items, saved views, unsent drafts, and Recently Deleted entries follow the merged channel.</span>
          </li>
          {#if hasEphemeralToPermanent}
            <li class="flex items-start gap-2">
              <Icon name="info" size={13} class="text-[var(--ink-muted)] shrink-0 mt-1" />
              <span>Expiring posts from temporary channels become permanent in the merged channel.</span>
            </li>
          {:else if targetTtl}
            <li class="flex items-start gap-2">
              <Icon name="clock" size={13} class="text-[var(--ink-muted)] shrink-0 mt-1" />
              <span>Merged channel keeps automatic expiry ({formatTTL(targetTtl)}).</span>
            </li>
          {/if}
        </ul>

        <footer class="pt-2 border-t border-[var(--border-hairline)] flex items-center justify-end gap-2">
          <button
            type="button"
            disabled={submitting}
            onclick={onClose}
            class="h-8 px-3 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[12.5px] font-medium text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer"
          >
            Cancel
          </button>
          <button
            type="submit"
            onkeydown={preventRepeatedEnter}
            disabled={!canReview}
            class="h-8 px-3.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[12.5px] font-medium transition-colors duration-100 cursor-pointer disabled:opacity-40 disabled:cursor-default"
          >
            Review merge
          </button>
        </footer>
      </form>
    {:else}
      <!-- Step 2: Explicit confirmation -->
      <div class="p-4 space-y-4">
        {#if sourcesStale}
          <div role="alert" class="px-3 py-2 rounded-lg bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)] text-[12px] leading-snug flex items-start gap-2">
            <Icon name="alert-circle" size={14} class="shrink-0 mt-0.5" />
            <span>{effectiveError}</span>
          </div>
        {/if}

        <div class="rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] p-3 space-y-2.5">
          <div class="flex items-center gap-1.5 flex-wrap text-[12px]">
            {#each liveSources as src, i (src.id)}
              <span class="px-2 py-0.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-hairline)] text-[var(--ink-secondary)] font-mono-meta">
                {channelLabel(src)}
              </span>
              {#if i < liveSources.length - 1}
                <span class="text-[var(--ink-muted)]">+</span>
              {/if}
            {/each}
            <Icon name="arrow-right" size={13} class="text-[var(--ink-muted)] mx-0.5 shrink-0" />
            <span class="px-2 py-0.5 rounded-md bg-[var(--accent-soft)] border border-[var(--accent-border)] text-[var(--ink-primary)] font-mono-meta font-medium">
              #{resolvedSlug || normalizedName}
            </span>
          </div>

          <p class="text-[12.5px] text-[var(--ink-primary)] leading-relaxed">
            <strong>{plural(totals.top_level_items, 'post')}</strong>{#if totals.reply_items > 0}, <strong>{plural(totals.reply_items, 'reply', 'replies')}</strong>{/if}{#if totals.threads + totals.archived_threads > 0}, <strong>{plural(totals.threads + totals.archived_threads, 'thread')}</strong>{/if}{#if totals.pinned_items > 0}, and <strong>{plural(totals.pinned_items, 'pinned item')}</strong>{/if} from {liveSources.length} channels will be combined into <strong>#{resolvedSlug || normalizedName}</strong> in chronological order.
          </p>

          <p class="text-[12px] text-[var(--ink-muted)] leading-relaxed">
            {#if reusingChannel}
              Other source channels will be removed after merging. This cannot be automatically undone.
            {:else}
              All {liveSources.length} source channels will be replaced by #{resolvedSlug || normalizedName}. This cannot be automatically undone.
            {/if}
          </p>
        </div>

        {#if draftPreview?.exceedsLimit}
          <div
            role="alert"
            data-merge-draft-warning="true"
            class="px-3 py-2.5 rounded-lg bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 text-[var(--status-warn-ink)] text-[12px] leading-snug space-y-2"
          >
            <div class="flex items-start gap-2">
              <Icon name="alert-circle" size={14} class="shrink-0 mt-0.5" />
              <span>
                Combined unsent drafts total <strong>{draftPreview.length.toLocaleString()}</strong> characters (over the {draftPreview.limit.toLocaleString()}-character autosave limit). Copy before merging if you plan to reload before sending.
              </span>
            </div>
            <div class="flex items-center justify-end">
              <button
                type="button"
                onclick={copyCombinedDraft}
                class="h-7 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[11.5px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
              >
                {copiedDraft === 'copied' ? 'Copied combined draft' : copiedDraft === 'failed' ? 'Could not copy' : 'Copy combined draft'}
              </button>
            </div>
          </div>
        {/if}

        {#if previewError || submitError}
          <div role="alert" class="px-3 py-2 rounded-lg bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)] text-[12px] leading-snug flex items-start gap-2">
            <Icon name="alert-circle" size={14} class="shrink-0 mt-0.5" />
            <span>{submitError || previewError}</span>
          </div>
        {/if}

        <footer class="pt-2 border-t border-[var(--border-hairline)] flex items-center justify-end gap-2">
          <button
            type="button"
            use:autofocus
            onkeydown={preventRepeatedEnter}
            disabled={submitting}
            onclick={() => { step = 'configure'; submitError = null; }}
            class="h-8 px-3 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[12.5px] font-medium text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer disabled:opacity-40"
          >
            Back
          </button>
          <button
            type="button"
            onkeydown={preventRepeatedEnter}
            disabled={submitting || sourcesStale || !canReview}
            onclick={executeMerge}
            data-confirm-merge-channels="true"
            class="h-8 px-3.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[12.5px] font-medium inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-40 disabled:cursor-default"
          >
            {#if submitting}
              <svg class="w-3.5 h-3.5 wzyrm-spin" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.25" stroke-width="1.6" />
                <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
              </svg>
              <span>Merging…</span>
            {:else}
              <Icon name="merge" size={13} />
              <span>Merge {liveSources.length} channels</span>
            {/if}
          </button>
        </footer>
      </div>
    {/if}
  </div>
</div>
