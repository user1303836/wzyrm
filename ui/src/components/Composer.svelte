<script lang="ts">
  import type { UploadProgress } from '../lib/api';
  import { formatBytes } from '../lib/format';

  let {
    placeholder = 'Drop files, paste screenshots/URLs, or type a note... (#tags supported)',
    sending = false,
    progress = null,
    offline = false,
    stagedFiles = $bindable<File[]>([]),
    onSubmit
  }: {
    placeholder?: string;
    sending?: boolean;
    progress?: UploadProgress | null;
    offline?: boolean;
    stagedFiles?: File[];
    onSubmit: (body: string, files: File[]) => Promise<void>;
  } = $props();

  let body = $state('');
  let fileInput: HTMLInputElement | undefined = $state();
  let textareaEl: HTMLTextAreaElement | undefined = $state();

  function autoResize() {
    if (!textareaEl) return;
    textareaEl.style.height = 'auto';
    textareaEl.style.height = Math.min(textareaEl.scrollHeight, 180) + 'px';
  }

  function addFiles(list: FileList | File[]) {
    const incoming = Array.from(list);
    if (incoming.length > 0) {
      stagedFiles = [...stagedFiles, ...incoming];
    }
  }

  function removeFile(idx: number) {
    stagedFiles = stagedFiles.filter((_, i) => i !== idx);
  }

  async function handleSubmit() {
    if (sending) return;
    const text = body.trim();
    const files = [...stagedFiles];
    if (!text && files.length === 0) return;

    body = '';
    stagedFiles = [];
    if (textareaEl) textareaEl.style.height = 'auto';
    await onSubmit(text, files);
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      handleSubmit();
    }
  }

  function handlePaste(e: ClipboardEvent) {
    const items = e.clipboardData?.items;
    if (!items) return;
    const files: File[] = [];
    for (const item of items) {
      if (item.kind === 'file') {
        const f = item.getAsFile();
        if (f) files.push(f);
      }
    }
    if (files.length > 0) {
      e.preventDefault();
      addFiles(files);
    }
  }
</script>

<div class="border-t border-white/[0.065] bg-[#0d0f14] px-3 sm:px-5 py-2.5 shrink-0">
  {#if progress}
    <div class="mb-2 px-3 py-1.5 rounded-lg bg-[#141824] border border-[#7c8aff]/25 flex items-center justify-between gap-3 text-xs">
      <span class="truncate text-[#cdd3ff]">Uploading {progress.filename}</span>
      <div class="flex items-center gap-2 shrink-0">
        <div class="w-28 h-1.5 rounded-full bg-white/10 overflow-hidden">
          <div
            class="h-full bg-[#7c8aff] transition-all duration-100"
            style={`width: ${progress.total > 0 ? Math.round((progress.loaded / progress.total) * 100) : 0}%`}
          ></div>
        </div>
        <span class="font-mono-meta text-[11px] text-[#98a2bd]">
          {progress.total > 0 ? Math.round((progress.loaded / progress.total) * 100) : 0}%
        </span>
      </div>
    </div>
  {/if}

  {#if stagedFiles.length > 0}
    <div class="mb-2 flex flex-wrap gap-1.5">
      {#each stagedFiles as f, idx (f.name + idx)}
        <div class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md bg-[#161a24] border border-white/[0.09] text-xs text-[#dce0ec]">
          <span class="max-w-[180px] truncate">{f.name}</span>
          <span class="font-mono-meta text-[10px] text-[#7a8296]">{formatBytes(f.size)}</span>
          <button
            type="button"
            onclick={() => removeFile(idx)}
            class="text-[#6f778c] hover:text-rose-400 cursor-pointer"
            aria-label="Remove staged file"
          >
            ×
          </button>
        </div>
      {/each}
    </div>
  {/if}

  <div
    class={`flex items-end gap-2 rounded-xl border px-2.5 py-2 transition ${
      offline
        ? 'bg-amber-500/[0.05] border-amber-500/30'
        : 'bg-[#141720] border-white/[0.08] focus-within:border-[#7c8aff]/50'
    }`}
  >
    <button
      type="button"
      onclick={() => fileInput?.click()}
      class="w-8 h-8 rounded-lg text-[#878fa3] hover:text-white hover:bg-white/[0.07] flex items-center justify-center shrink-0 transition cursor-pointer"
      title="Attach files (supports multi-GB chunked upload)"
    >
      <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
        <path d="M12 5v14M5 12h14" />
      </svg>
    </button>

    <input
      bind:this={fileInput}
      type="file"
      multiple
      class="hidden"
      onchange={(e) => {
        const target = e.currentTarget;
        if (target.files) addFiles(target.files);
        target.value = '';
      }}
    />

    <textarea
      bind:this={textareaEl}
      bind:value={body}
      rows="1"
      {placeholder}
      oninput={autoResize}
      onkeydown={handleKeydown}
      onpaste={handlePaste}
      class="flex-1 bg-transparent resize-none outline-none text-[13.5px] leading-6 text-[#eceef4] placeholder:text-[#5c6375] max-h-44 py-1"
    ></textarea>

    <button
      type="button"
      disabled={sending || (!body.trim() && stagedFiles.length === 0)}
      onclick={handleSubmit}
      class={`h-8 px-3 rounded-lg text-xs font-medium shrink-0 transition cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed ${
        offline
          ? 'bg-amber-400 text-[#0b0c0f] hover:bg-amber-300'
          : 'bg-[#7c8aff] text-[#0b0c0f] hover:bg-[#939fff]'
      }`}
    >
      {sending ? 'Sending...' : offline ? 'Queue' : 'Send'}
    </button>
  </div>
</div>
