<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import type { Channel } from '../lib/types';
  import { fetchBootstrap, postItem, setAuthToken, setHubBaseUrl } from '../lib/api';
  import { fileExtension, formatBytes } from '../lib/format';
  import { isEditableTarget } from '../lib/hotkeys';
  import { getHubConfig, hideQuickCapture, isTauri, listenTauriEvent } from '../lib/native';
  import Icon from './Icon.svelte';

  let channels = $state<Channel[]>([]);
  let selectedSlug = $state('_');
  let body = $state('');
  let stagedFiles = $state<File[]>([]);
  let previews = $state<Map<File, string>>(new Map());
  let sending = $state(false);
  let errorMsg = $state<string | null>(null);
  let postedFlash = $state(false);
  let textareaEl: HTMLTextAreaElement | undefined = $state();
  let fileInput: HTMLInputElement | undefined = $state();
  let dragOver = $state(false);

  const inTauri = isTauri();

  $effect(() => {
    const current = new Set(stagedFiles);
    let changed = false;
    const next = new Map(previews);

    for (const [f, url] of next.entries()) {
      if (!current.has(f)) {
        URL.revokeObjectURL(url);
        next.delete(f);
        changed = true;
      }
    }

    for (const f of stagedFiles) {
      if (!next.has(f) && f.type.startsWith('image/')) {
        next.set(f, URL.createObjectURL(f));
        changed = true;
      }
    }

    if (changed) previews = next;
  });

  onDestroy(() => {
    for (const url of previews.values()) URL.revokeObjectURL(url);
  });

  function focusInput() {
    requestAnimationFrame(() => textareaEl?.focus());
  }

  function addFiles(list: FileList | File[]) {
    const incoming = Array.from(list);
    if (incoming.length > 0) stagedFiles = [...stagedFiles, ...incoming];
  }

  function removeFile(idx: number) {
    stagedFiles = stagedFiles.filter((_, i) => i !== idx);
  }

  async function submit() {
    if (sending) return;
    const text = body.trim();
    const files = [...stagedFiles];
    if (!text && files.length === 0) return;

    sending = true;
    errorMsg = null;
    try {
      await postItem(selectedSlug, {
        body: text,
        files: files.map((f) => ({ file: f, name: f.name, type: f.type }))
      });
      body = '';
      stagedFiles = [];
      if (inTauri) {
        await hideQuickCapture();
      } else {
        postedFlash = true;
        setTimeout(() => (postedFlash = false), 1200);
      }
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Failed to post';
    } finally {
      sending = false;
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      hideQuickCapture();
      return;
    }
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      submit();
    }
  }

  function extractClipboardFiles(dt: DataTransfer | null): File[] {
    if (!dt) return [];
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
    return files;
  }

  function handlePaste(e: ClipboardEvent) {
    const files = extractClipboardFiles(e.clipboardData);
    if (files.length > 0) {
      e.preventDefault();
      addFiles(files);
    }
  }

  function handleWindowPaste(e: ClipboardEvent) {
    if (isEditableTarget(e.target) || isEditableTarget(document.activeElement)) return;
    const files = extractClipboardFiles(e.clipboardData);
    if (files.length > 0) {
      e.preventDefault();
      addFiles(files);
      focusInput();
      return;
    }
    const text = e.clipboardData?.getData('text/plain') || '';
    if (text) {
      e.preventDefault();
      body = body && !/\s$/.test(body) ? `${body} ${text}` : `${body}${text}`;
      focusInput();
    }
  }

  async function refreshHubAndChannels() {
    if (inTauri) {
      const cfg = await getHubConfig();
      if (cfg?.url) {
        setHubBaseUrl(cfg.url);
        setAuthToken(cfg.token ?? null);
      }
    }
    try {
      const boot = await fetchBootstrap();
      channels = boot.channels;
      if (!channels.some((c) => c.slug === selectedSlug) && channels[0]) {
        selectedSlug = channels[0].slug;
      }
    } catch {}
  }

  onMount(() => {
    let unlisten: (() => void) | null = null;

    (async () => {
      await refreshHubAndChannels();
      focusInput();
      unlisten = await listenTauriEvent('wzyrm://quick-capture-shown', () => {
        errorMsg = null;
        focusInput();
        refreshHubAndChannels();
      });
    })();

    const onWinFocus = () => focusInput();
    window.addEventListener('focus', onWinFocus);
    return () => {
      window.removeEventListener('focus', onWinFocus);
      unlisten?.();
    };
  });
</script>

<svelte:window onpaste={handleWindowPaste} />

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  data-wzyrm-part="quick-capture"
  ondragover={(e) => {
    if (e.dataTransfer?.types.includes('Files')) {
      e.preventDefault();
      dragOver = true;
    }
  }}
  ondragleave={() => (dragOver = false)}
  ondrop={(e) => {
    dragOver = false;
    if (e.dataTransfer?.files?.length) {
      e.preventDefault();
      addFiles(e.dataTransfer.files);
    }
  }}
  class={`h-screen w-screen flex flex-col bg-[var(--bg-elevated)] text-[var(--ink-primary)] border transition ${
    dragOver ? 'border-[var(--accent)]' : 'border-[var(--border-subtle)]'
  }`}
>
  <div
    data-tauri-drag-region
    class="h-9 px-3 border-b border-[var(--border-hairline)] flex items-center justify-between gap-2 shrink-0 select-none"
  >
    <div class="flex items-center gap-1.5 min-w-0">
      <div class="w-5 h-5 rounded-[5px] bg-[var(--bg-canvas)] border border-[var(--border-subtle)] flex items-center justify-center shrink-0">
        <svg class="w-4 h-4 text-[var(--ink-primary)]" viewBox="0 0 128 128" aria-hidden="true">
          <path d="M91 30 C76 18, 55 15, 31 22 C51 24, 67 27, 79 34 Z" fill="currentColor" />
          <path d="M72 36 C56 29, 40 29, 23 37 C40 36, 53 38, 63 44 Z" fill="currentColor" />
          <path d="M112 38 C105 30, 94 28, 83 31 C68 35, 50 40, 35 48 C21 56, 19 68, 33 75 C46 82, 70 79, 82 85 C89 89, 86 96, 73 99 C57 103, 38 99, 20 87 C31 104, 54 112, 77 106 C97 101, 103 85, 88 74 C74 65, 49 67, 42 61 C36 57, 42 51, 56 47 C70 43, 85 44, 98 46 C105 45, 109 42, 112 38 Z M92.5 34.8 L100.5 37.6 L92.5 40.2 L89 37.4 Z" fill="currentColor" fill-rule="evenodd" />
          <path d="M96 49 C85 54, 72 56, 57 55 C71 60, 86 58, 98 51 Z" fill="currentColor" />
          <circle cx="57" cy="90" r="5" fill="var(--accent)" />
        </svg>
      </div>
      <div class="flex items-center gap-1 overflow-x-auto">
        <select
          bind:value={selectedSlug}
          aria-label="Target channel"
          class="font-mono-meta text-[11.5px] font-medium px-2 py-0.5 rounded-md bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border border-[var(--border-hairline)] text-[var(--ink-primary)] outline-none cursor-pointer"
        >
          {#if channels.length === 0}
            <option value="_">#_</option>
          {:else}
            {#each channels as ch (ch.id)}
              <option value={ch.slug}>#{ch.slug}</option>
            {/each}
          {/if}
        </select>
      </div>
    </div>

    <div class="flex items-center gap-1.5 shrink-0">
      {#if postedFlash}
        <span class="text-[11px] text-[var(--status-ok)] font-medium">Saved</span>
      {:else if errorMsg}
        <span class="text-[11px] text-[var(--status-danger)] truncate max-w-[200px]">{errorMsg}</span>
      {/if}
      <button
        type="button"
        onclick={() => hideQuickCapture()}
        class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
        title="Close (Esc)"
        aria-label="Close quick capture"
      >
        <Icon name="x" size={13} />
      </button>
    </div>
  </div>

  <div class="flex-1 min-h-0 flex flex-col px-3 pt-2.5 pb-2">
    {#if stagedFiles.length > 0}
      <div class="mb-2 flex items-center gap-1.5 overflow-x-auto shrink-0">
        {#each stagedFiles as f, idx (`${f.name}-${idx}`)}
          {@const imgUrl = previews.get(f)}
          {#if imgUrl}
            <div class="relative w-11 h-11 rounded-md overflow-hidden border border-[var(--border-subtle)] shrink-0">
              <img src={imgUrl} alt={f.name} class="w-full h-full object-cover" />
              <button
                type="button"
                onclick={() => removeFile(idx)}
                class="absolute top-0.5 right-0.5 w-4 h-4 rounded-full bg-black/70 text-white flex items-center justify-center cursor-pointer"
                aria-label={`Remove ${f.name}`}
              >
                <Icon name="x" size={9} strokeWidth={2.2} />
              </button>
            </div>
          {:else}
            <div class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11px] shrink-0">
              <Icon name="file" size={12} class="text-[var(--ink-muted)]" />
              <span class="max-w-[120px] truncate">{f.name}</span>
              <span class="font-mono-meta text-[10px] text-[var(--ink-muted)]">
                {fileExtension(f.name)} · {formatBytes(f.size)}
              </span>
              <button
                type="button"
                onclick={() => removeFile(idx)}
                class="text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
                aria-label={`Remove ${f.name}`}
              >
                <Icon name="x" size={11} />
              </button>
            </div>
          {/if}
        {/each}
      </div>
    {/if}

    <textarea
      bind:this={textareaEl}
      bind:value={body}
      onkeydown={handleKeydown}
      onpaste={handlePaste}
      placeholder={`Drop into #${selectedSlug}... (paste screenshot, link, or type a note)`}
      class="flex-1 w-full bg-transparent resize-none outline-none text-[13.5px] leading-[1.55] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]"
    ></textarea>
  </div>

  <div class="h-9 px-3 border-t border-[var(--border-hairline)] bg-[var(--bg-frame)] flex items-center justify-between gap-2 shrink-0 select-none">
    <div class="flex items-center gap-2">
      <button
        type="button"
        onclick={() => fileInput?.click()}
        class="p-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
        title="Attach files"
        aria-label="Attach files"
      >
        <Icon name="plus" size={14} />
      </button>
      <input
        bind:this={fileInput}
        type="file"
        multiple
        class="hidden"
        onchange={(e) => {
          if (e.currentTarget.files) addFiles(e.currentTarget.files);
          e.currentTarget.value = '';
        }}
      />
      <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">↵ Save · Esc Hide</span>
    </div>

    <button
      type="button"
      disabled={sending || (!body.trim() && stagedFiles.length === 0)}
      onclick={submit}
      class="h-6 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium inline-flex items-center gap-1 transition cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed"
    >
      <Icon name="arrow-up" size={12} />
      <span>{sending ? 'Saving...' : 'Drop'}</span>
    </button>
  </div>
</div>
