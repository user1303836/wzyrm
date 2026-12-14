<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { autofocus } from '../lib/focus';
  import type { Channel } from '../lib/types';
  import { fetchBootstrap, postItem, setAuthToken, setHubBaseUrl } from '../lib/api';
  import { fileExtension, formatBytes } from '../lib/format';
  import {
    formatComboDisplay,
    isEditing,
    loadSavedHotkeys,
    matchesHotkey,
    mergeHotkeys,
    type HotkeyMap
  } from '../lib/hotkeys';
  import { getHubConfig, hideQuickCapture, isTauri, listenTauriEvent } from '../lib/native';
  import Icon from './Icon.svelte';

  let channels = $state<Channel[]>([]);
  let selectedSlug = $state('general');
  let body = $state('');
  let stagedFiles = $state<File[]>([]);
  let previews = $state<Map<File, string>>(new Map());
  let sending = $state(false);
  let errorMsg = $state<string | null>(null);
  let postedFlash = $state(false);
  let flashTimer: ReturnType<typeof setTimeout>;
  let hubReady = Promise.resolve();
  let refreshId = 0;
  let textareaEl: HTMLTextAreaElement | undefined = $state();
  let fileInput: HTMLInputElement | undefined = $state();
  let dragOver = $state(false);

  let hotkeys = $state<HotkeyMap>(loadSavedHotkeys());
  let pickerOpen = $state(false);
  let pickerQuery = $state('');
  let pickerIndex = $state(0);
  let pickerInputEl: HTMLInputElement | undefined = $state();

  const inTauri = isTauri();
  const channelHotkey = $derived(hotkeys.quick_capture_channel || 'Mod+J');

  const availableChannels = $derived(
    channels.length > 0
      ? channels
      : [
          {
            id: 'general',
            slug: 'general',
            name: 'general',
            icon: '',
            position: 0,
            kind: 'stream' as const,
            default_view: 'stream' as const,
            item_count: 0,
            created_at: ''
          }
        ]
  );

  function fuzzyScore(haystack: string, needle: string): number {
    if (!needle) return 1;
    const h = haystack.toLowerCase();
    const n = needle.toLowerCase();
    if (h === n) return 1000;
    if (h.startsWith(n)) return 500 - (h.length - n.length);
    const subIdx = h.indexOf(n);
    if (subIdx >= 0) return 300 - subIdx * 2 - (h.length - n.length);

    let hi = 0;
    let streak = 0;
    let score = 0;
    for (let ni = 0; ni < n.length; ni++) {
      const idx = h.indexOf(n[ni], hi);
      if (idx < 0) return -1;
      if (idx === hi) {
        streak++;
        score += 12 + streak * 4;
      } else {
        streak = 0;
        score += Math.max(1, 10 - (idx - hi));
      }
      hi = idx + 1;
    }
    return score;
  }

  const filteredChannels = $derived.by(() => {
    const q = pickerQuery.trim().replace(/^#/, '');
    if (!q) return availableChannels;
    return availableChannels
      .map((ch) => ({
        ch,
        score: Math.max(fuzzyScore(ch.slug, q), fuzzyScore(ch.name, q))
      }))
      .filter((x) => x.score >= 0)
      .sort((a, b) => b.score - a.score)
      .map((x) => x.ch);
  });

  $effect(() => {
    if (pickerIndex >= filteredChannels.length) {
      pickerIndex = Math.max(0, filteredChannels.length - 1);
    }
  });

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
    clearTimeout(flashTimer);
    for (const url of previews.values()) URL.revokeObjectURL(url);
  });

  function focusInput() {
    if (!pickerOpen) textareaEl?.focus();
  }

  function openPicker() {
    pickerQuery = '';
    const idx = availableChannels.findIndex((c) => c.slug === selectedSlug);
    pickerIndex = idx >= 0 ? idx : 0;
    pickerOpen = true;
  }

  $effect(() => {
    if (!pickerOpen || !pickerInputEl) return;
    const options = pickerInputEl.closest('[role="listbox"]')?.querySelectorAll('[role="option"]');
    options?.[pickerIndex]?.scrollIntoView({ block: 'nearest' });
  });

  function closePicker(refocusTextarea = true) {
    pickerOpen = false;
    pickerQuery = '';
    if (refocusTextarea) focusInput();
  }

  function pickChannel(slug: string) {
    selectedSlug = slug;
    closePicker(true);
  }

  function cycleChannel(delta: number) {
    if (availableChannels.length <= 1) return;
    const cur = availableChannels.findIndex((c) => c.slug === selectedSlug);
    const next = (Math.max(0, cur) + delta + availableChannels.length) % availableChannels.length;
    selectedSlug = availableChannels[next].slug;
  }

  function addFiles(list: FileList | File[]) {
    const incoming = Array.from(list);
    if (incoming.length > 0) {
      stagedFiles = [...stagedFiles, ...incoming];
      focusInput();
    }
  }

  function removeFile(idx: number) {
    stagedFiles = stagedFiles.filter((_, i) => i !== idx);
    focusInput();
  }

  async function submit() {
    if (sending) return;
    const destination = selectedSlug;
    const submittedBody = body;
    const text = submittedBody.trim();
    const files = [...stagedFiles];
    if (!text && files.length === 0) return;

    body = '';
    stagedFiles = [];
    focusInput();
    sending = true;
    errorMsg = null;
    try {
      // Reopening the window can supersede a pending lookup of the desktop hub URL.
      let ready: Promise<void>;
      do {
        ready = hubReady;
        await ready;
      } while (ready !== hubReady);
      await postItem(destination, {
        body: text,
        files: files.map((f) => ({ file: f, name: f.name, type: f.type }))
      });
      if (inTauri && !pickerOpen && !body && !stagedFiles.length) {
        await hideQuickCapture().catch(() => {});
      } else {
        postedFlash = true;
        clearTimeout(flashTimer);
        flashTimer = setTimeout(() => (postedFlash = false), 1200);
      }
    } catch (err) {
      body = [submittedBody, body].filter(Boolean).join('\n');
      stagedFiles = [...files, ...stagedFiles];
      errorMsg = err instanceof Error ? err.message : 'Failed to post';
    } finally {
      sending = false;
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (e.defaultPrevented || e.isComposing) return;
    if (matchesHotkey(e, channelHotkey, true)) {
      e.preventDefault();
      if (pickerOpen) {
        closePicker(true);
      } else {
        openPicker();
      }
      return;
    }

    if (e.altKey && !e.metaKey && !e.ctrlKey && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      e.preventDefault();
      cycleChannel(e.key === 'ArrowDown' ? 1 : -1);
      return;
    }

    if (e.key === 'Escape') {
      e.preventDefault();
      if (pickerOpen) {
        closePicker(true);
      } else {
        hideQuickCapture();
      }
    }
  }

  function handlePickerKeydown(e: KeyboardEvent) {
    if (e.isComposing || e.metaKey || e.altKey || e.shiftKey) return;
    if (e.key === 'ArrowDown' || (e.ctrlKey && e.key === 'n')) {
      e.preventDefault();
      if (filteredChannels.length > 0) {
        pickerIndex = (pickerIndex + 1) % filteredChannels.length;
      }
      return;
    }
    if (e.key === 'ArrowUp' || (e.ctrlKey && e.key === 'p')) {
      e.preventDefault();
      if (filteredChannels.length > 0) {
        pickerIndex = (pickerIndex - 1 + filteredChannels.length) % filteredChannels.length;
      }
      return;
    }
    if (e.key === 'Enter' || e.key === 'Tab') {
      e.preventDefault();
      const target = filteredChannels[pickerIndex] ?? filteredChannels[0];
      if (target) pickChannel(target.slug);
      else closePicker(true);
      return;
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      closePicker(true);
    }
  }

  function handleTextareaKeydown(e: KeyboardEvent) {
    if (e.isComposing) return;
    if (
      e.key === 'Tab' &&
      !e.shiftKey &&
      !e.metaKey &&
      !e.ctrlKey &&
      !e.altKey &&
      (body.length === 0 || (textareaEl?.selectionStart === 0 && textareaEl?.selectionEnd === 0))
    ) {
      e.preventDefault();
      openPicker();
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
    if (e.defaultPrevented || isEditing(e)) return;
    const files = extractClipboardFiles(e.clipboardData);
    if (files.length > 0) {
      e.preventDefault();
      addFiles(files);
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
    const current = ++refreshId;
    hotkeys = loadSavedHotkeys();
    if (inTauri) {
      hubReady = getHubConfig().then((cfg) => {
        if (current !== refreshId || !cfg?.url) return;
        setHubBaseUrl(cfg.url);
        setAuthToken(cfg.token ?? null);
      });
      await hubReady;
      if (current !== refreshId) return;
    }
    try {
      const boot = await fetchBootstrap();
      if (current !== refreshId) return;
      channels = boot.channels;
      if (boot.prefs?.hotkeys && typeof boot.prefs.hotkeys === 'object') {
        hotkeys = mergeHotkeys(boot.prefs.hotkeys);
      }
      if (!channels.some((c) => c.slug === selectedSlug) && channels.length > 0) {
        const fallback = channels.find((c) => c.slug === 'general') ?? channels.find((c) => c.kind !== 'scratchpad') ?? channels[0];
        selectedSlug = fallback.slug;
      }
    } catch {}
  }

  onMount(() => {
    focusInput();
    void refreshHubAndChannels();
    const unlisten = listenTauriEvent('wzyrm://quick-capture-shown', () => {
      errorMsg = null;
      closePicker();
      void refreshHubAndChannels();
    });

    const onWinFocus = () => {
      hotkeys = loadSavedHotkeys();
      if (pickerOpen) pickerInputEl?.focus();
      else focusInput();
    };
    const onStorage = (e: StorageEvent) => {
      if (e.key === 'wzyrm_hotkeys_v1') hotkeys = loadSavedHotkeys();
    };
    window.addEventListener('focus', onWinFocus);
    window.addEventListener('storage', onStorage);
    return () => {
      refreshId++;
      window.removeEventListener('focus', onWinFocus);
      window.removeEventListener('storage', onStorage);
      void unlisten.then((remove) => remove());
    };
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} onpaste={handleWindowPaste} />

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
  class={`relative h-screen w-screen flex flex-col bg-[var(--bg-elevated)] text-[var(--ink-primary)] border transition ${
    dragOver ? 'border-[var(--accent)]' : 'border-[var(--border-subtle)]'
  }`}
>
  <div
    data-tauri-drag-region
    class="h-9 px-3 border-b border-[var(--border-hairline)] flex items-center justify-between gap-2 shrink-0 select-none"
  >
    <div class="relative flex items-center gap-1.5 min-w-0">
      <div class="w-5 h-5 rounded-[5px] bg-[var(--bg-canvas)] border border-[var(--border-subtle)] flex items-center justify-center shrink-0">
        <svg class="w-4 h-4 text-[var(--ink-primary)]" viewBox="0 0 128 128" aria-hidden="true">
          <path d="M91 30 C76 18, 55 15, 31 22 C51 24, 67 27, 79 34 Z" fill="currentColor" />
          <path d="M72 36 C56 29, 40 29, 23 37 C40 36, 53 38, 63 44 Z" fill="currentColor" />
          <path d="M112 38 C105 30, 94 28, 83 31 C68 35, 50 40, 35 48 C21 56, 19 68, 33 75 C46 82, 70 79, 82 85 C89 89, 86 96, 73 99 C57 103, 38 99, 20 87 C31 104, 54 112, 77 106 C97 101, 103 85, 88 74 C74 65, 49 67, 42 61 C36 57, 42 51, 56 47 C70 43, 85 44, 98 46 C105 45, 109 42, 112 38 Z M92.5 34.8 L100.5 37.6 L92.5 40.2 L89 37.4 Z" fill="currentColor" fill-rule="evenodd" />
          <path d="M96 49 C85 54, 72 56, 57 55 C71 60, 86 58, 98 51 Z" fill="currentColor" />
          <circle cx="57" cy="90" r="5" fill="var(--accent)" />
        </svg>
      </div>

      <button
        type="button"
        onclick={() => (pickerOpen ? closePicker(true) : openPicker())}
        aria-haspopup="listbox"
        aria-expanded={pickerOpen}
        aria-label="Switch target channel"
        title={`Switch channel (${formatComboDisplay(channelHotkey)} or ⌥↑/↓)`}
        class={`inline-flex items-center gap-1 font-mono-meta text-[11.5px] font-medium px-2 py-0.5 rounded-md border transition cursor-pointer ${
          pickerOpen
            ? 'bg-[var(--bg-selected)] border-[var(--accent-border)] text-[var(--ink-primary)]'
            : 'bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border-[var(--border-hairline)] text-[var(--ink-primary)]'
        }`}
      >
        <span class="truncate max-w-[180px]">#{selectedSlug}</span>
        <Icon name="chevron-down" size={11} class="text-[var(--ink-muted)]" />
      </button>

      {#if pickerOpen}
        <button
          type="button"
          aria-label="Close channel picker"
          onclick={() => closePicker(true)}
          class="fixed inset-0 z-20 cursor-default"
        ></button>

        <div
          role="listbox"
          aria-label="Target channels"
          class="absolute left-0 top-[calc(100%+6px)] z-30 w-[236px] rounded-lg bg-[var(--bg-elevated)] border border-[var(--border-strong)] overflow-hidden animate-item-in"
          style="box-shadow: var(--shadow-popover);"
        >
          <div class="px-2 py-1.5 border-b border-[var(--border-hairline)] flex items-center gap-1.5">
            <Icon name="hash" size={12} class="text-[var(--ink-muted)]" />
            <input
              bind:this={pickerInputEl}
              use:autofocus
              bind:value={pickerQuery}
              onkeydown={handlePickerKeydown}
              oninput={() => (pickerIndex = 0)}
              placeholder="Switch channel…"
              class="w-full bg-transparent text-[12px] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none font-mono-meta"
            />
          </div>

          <div class="max-h-[168px] overflow-y-auto py-1">
            {#if filteredChannels.length === 0}
              <div class="px-2.5 py-2 text-[11px] text-[var(--ink-muted)]">No matching channel</div>
            {:else}
              {#each filteredChannels as ch, idx (ch.id)}
                {@const active = idx === pickerIndex}
                {@const current = ch.slug === selectedSlug}
                <button
                  type="button"
                  role="option"
                  aria-selected={current}
                  onpointermove={() => (pickerIndex = idx)}
                  onclick={() => pickChannel(ch.slug)}
                  class={`w-full px-2.5 py-1.5 text-left flex items-center justify-between gap-2 text-[12px] transition cursor-pointer ${
                    active
                      ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)]'
                      : 'text-[var(--ink-secondary)] hover:bg-[var(--bg-hover)]'
                  }`}
                >
                  <span class="font-mono-meta truncate">#{ch.slug}</span>
                  {#if current}
                    <Icon name="check" size={12} class="text-[var(--accent)]" />
                  {:else if ch.name && ch.name.toLowerCase() !== ch.slug.toLowerCase()}
                    <span class="text-[10.5px] text-[var(--ink-muted)] truncate">{ch.name}</span>
                  {/if}
                </button>
              {/each}
            {/if}
          </div>
        </div>
      {/if}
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
      onkeydown={handleTextareaKeydown}
      onpaste={handlePaste}
      placeholder={`Drop into #${selectedSlug}... (paste screenshot, link, or type a note)`}
      class="flex-1 w-full bg-transparent resize-none outline-none text-[13.5px] leading-[1.55] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]"
    ></textarea>
  </div>

  <div class="h-9 px-3 border-t border-[var(--border-hairline)] bg-[var(--bg-frame)] flex items-center justify-between gap-2 shrink-0 select-none">
    <div class="flex items-center gap-2 min-w-0">
      <button
        type="button"
        onclick={() => fileInput?.click()}
        class="p-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer shrink-0"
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
        oncancel={focusInput}
        onchange={(e) => {
          if (e.currentTarget.files) addFiles(e.currentTarget.files);
          e.currentTarget.value = '';
        }}
      />
      <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
        {formatComboDisplay(channelHotkey)} channel · ↵ Save · Esc Hide
      </span>
    </div>

    <button
      type="button"
      disabled={sending || (!body.trim() && stagedFiles.length === 0)}
      onclick={submit}
      class="h-6 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium inline-flex items-center gap-1 transition cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed shrink-0"
    >
      <Icon name="arrow-up" size={12} />
      <span>{sending ? 'Saving...' : 'Drop'}</span>
    </button>
  </div>
</div>
