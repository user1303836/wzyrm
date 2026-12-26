<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte';
  import { isActiveImportStatus, isDraftImportStatus, type ImportBatch } from '../../lib/discordImport';
  import { DiscordImportState, type ImportWizardStep } from '../../lib/discordImportState.svelte';
  import { focusPanel, overlayDrag } from '../../lib/focus';
  import type { Category, Channel } from '../../lib/types';
  import Icon from '../Icon.svelte';
  import ImportStepFilters from './ImportStepFilters.svelte';
  import ImportStepPreview from './ImportStepPreview.svelte';
  import ImportStepRun from './ImportStepRun.svelte';
  import ImportStepScope from './ImportStepScope.svelte';
  import ImportStepSource from './ImportStepSource.svelte';

  let {
    initialBatch = null,
    liveBatch = null,
    channels,
    categories,
    onClose,
    onBatchChange,
    onJumpChannel
  }: {
    initialBatch?: ImportBatch | null;
    liveBatch?: ImportBatch | null;
    channels: Channel[];
    categories: Category[];
    onClose: () => void;
    onBatchChange?: (batch: ImportBatch | null) => void;
    onJumpChannel?: (slug: string) => void;
  } = $props();

  const imp = new DiscordImportState();
  let previewStepRef = $state<ReturnType<typeof ImportStepPreview>>();

  const steps: Array<{ id: ImportWizardStep; num: number; label: string }> = [
    { id: 'source', num: 1, label: 'Source' },
    { id: 'scope', num: 2, label: 'Channels' },
    { id: 'filters', num: 3, label: 'Filters' },
    { id: 'preview', num: 4, label: 'Preview' },
    { id: 'run', num: 5, label: 'Import' }
  ];

  onMount(() => {
    void imp.init(initialBatch);
  });

  onDestroy(() => {
    const keepLive = Boolean(imp.batch && isActiveImportStatus(imp.batch.status));
    imp.dispose(!keepLive);
  });

  // Sync live WebSocket updates from App.svelte into the active modal state.
  $effect(() => {
    const next = liveBatch;
    if (next) untrack(() => imp.applyBatchUpdate(next));
  });

  // Propagate active/terminal batch changes up to App.svelte without letting drafts clobber a running background import.
  $effect(() => {
    if (imp.batch && !isDraftImportStatus(imp.batch.status)) {
      onBatchChange?.(imp.batch);
    }
  });

  const currentStepIdx = $derived(steps.findIndex((s) => s.id === imp.step));

  function canJumpToStep(stepId: ImportWizardStep): boolean {
    if (imp.step === 'run' && imp.batch && isActiveImportStatus(imp.batch.status)) return false;
    if (stepId === 'source') return imp.step !== 'run';
    if (stepId === 'scope') return imp.sourceReady && imp.step !== 'run';
    if (stepId === 'filters') return imp.sourceReady && imp.selectedContainerCount > 0 && imp.step !== 'run';
    if (stepId === 'preview') return imp.sourceReady && imp.selectedContainerCount > 0 && imp.step !== 'run';
    return stepId === 'run' && Boolean(imp.batch && !isDraftImportStatus(imp.batch.status));
  }

  function handleStepClick(stepId: ImportWizardStep) {
    if (!canJumpToStep(stepId)) return;
    if (imp.step === 'preview' && stepId !== 'preview') {
      void imp.flushSelection(false);
    }
    if (stepId === 'preview') {
      void imp.openPreview(false);
    } else {
      imp.step = stepId;
    }
  }

  async function handleStart(skipPreview: boolean) {
    const ok = await imp.startImport(skipPreview);
    if (ok && imp.batch && !isDraftImportStatus(imp.batch.status)) onBatchChange?.(imp.batch);
  }

  function swallowModalDrag(e: DragEvent) {
    if ((e.target as Element | null)?.closest('[data-wzyrm-dropzone]')) return;
    e.preventDefault();
    e.stopPropagation();
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'none';
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (e.defaultPrevented) return;
    if (imp.step === 'preview' && previewStepRef?.handleKeydown(e)) {
      return;
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      onClose();
    }
  }
</script>

<div
  class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-3 sm:p-4"
  role="dialog"
  aria-modal="true"
  aria-label="Import from Discord"
  tabindex="-1"
  onkeydown={handleWindowKeydown}
  ondragenter={swallowModalDrag}
  ondragover={swallowModalDrag}
  ondrop={swallowModalDrag}
>
  <button
    type="button"
    aria-label="Close"
    onclick={onClose}
    use:overlayDrag
    class="fixed inset-0 cursor-default"
  ></button>

  <div
    data-wzyrm-part="modal"
    data-wzyrm-kind="discord-import"
    tabindex="-1"
    use:focusPanel
    class="relative z-10 w-full max-w-[1040px] h-[min(88dvh,820px)] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden flex flex-col animate-item-in"
    style="box-shadow: var(--shadow-popover);"
  >
    <!-- Header + 5-Step Progress Stepper -->
    <div
      data-tauri-drag-region
      class="h-12 px-5 border-b border-[var(--border-hairline)] flex items-center justify-between gap-4 shrink-0"
    >
      <div class="flex items-center gap-3 min-w-0">
        <span class="text-[14.5px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)] shrink-0">
          Import from Discord
        </span>

        <nav aria-label="Import steps" class="hidden md:flex items-center gap-1 text-[11.5px]">
          {#each steps as s, idx (s.id)}
            {@const isCurrent = imp.step === s.id}
            {@const isPast = idx < currentStepIdx}
            {@const clickable = canJumpToStep(s.id)}
            {#if idx > 0}
              <Icon name="chevron-right" size={11} class="text-[var(--ink-faint)]" />
            {/if}
            <button
              type="button"
              disabled={!clickable && !isCurrent}
              aria-current={isCurrent ? 'step' : undefined}
              onclick={() => handleStepClick(s.id)}
              class={`inline-flex items-center gap-1.5 px-2 py-1 rounded-md transition-colors duration-100 ${
                isCurrent
                  ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)] font-medium'
                  : isPast && clickable
                    ? 'text-[var(--ink-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--ink-primary)] cursor-pointer'
                    : clickable
                      ? 'text-[var(--ink-muted)] hover:bg-[var(--bg-hover)] cursor-pointer'
                      : 'text-[var(--ink-faint)] cursor-default'
              }`}
            >
              <span class="font-mono-meta text-[10.5px] tabular-nums">{s.num}</span>
              <span>{s.label}</span>
            </button>
          {/each}
        </nav>
      </div>

      <button
        type="button"
        onclick={onClose}
        class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition-colors duration-100 cursor-pointer shrink-0"
        aria-label="Close Discord import"
      >
        <Icon name="x" size={15} />
      </button>
    </div>

    <!-- Step Content -->
    <div class="flex-1 min-h-0 flex flex-col overflow-hidden bg-[var(--bg-canvas)]">
      {#if imp.step === 'source'}
        <ImportStepSource
          state={imp}
          onContinue={() => {
            imp.step = 'scope';
          }}
        />
      {:else if imp.step === 'scope'}
        <ImportStepScope
          state={imp}
          existingChannels={channels}
          existingCategories={categories}
          onBack={() => (imp.step = 'source')}
          onContinue={() => (imp.step = 'filters')}
        />
      {:else if imp.step === 'filters'}
        <ImportStepFilters
          state={imp}
          onBack={() => (imp.step = 'scope')}
          onPreview={() => void imp.openPreview(false)}
          onSkipAndImport={() => void handleStart(true)}
        />
      {:else if imp.step === 'preview'}
        <ImportStepPreview
          bind:this={previewStepRef}
          state={imp}
          onEditFilters={() => {
            void imp.flushSelection(false);
            imp.step = 'filters';
          }}
          onStartImport={() => void handleStart(false)}
          onSkipAndImport={() => void handleStart(true)}
        />
      {:else if imp.step === 'run'}
        <ImportStepRun
          state={imp}
          onRunInBackground={onClose}
          onJumpChannel={(slug) => {
            onClose();
            onJumpChannel?.(slug);
          }}
          onDone={onClose}
        />
      {/if}
    </div>
  </div>
</div>
