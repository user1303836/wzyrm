<script lang="ts">
  import { tick } from 'svelte';
  import { resolveApiUrl, sameOriginAuthHeaders } from '../lib/api';
  import { previewBlob } from '../lib/filesView';
  import { formatBytes } from '../lib/format';
  import type { Attachment } from '../lib/types';

  let { attachment, type, large = false, onLoaded }: {
    attachment: Attachment;
    type: 'pdf' | 'text';
    large?: boolean;
    onLoaded?: (file: Attachment) => void;
  } = $props();

  const textLimit = 64 * 1024;
  let text = $state('');
  let pdf = $state('');
  let message = $state('');
  $effect(() => {
    const file = attachment;
    const kind = type;
    text = pdf = message = '';
    const limit = kind === 'pdf' ? 16 * 1024 * 1024 : textLimit;
    if (file.size_bytes === 0) {
      message = 'Empty file';
      return;
    }
    if (kind === 'pdf' && (!navigator.pdfViewerEnabled || file.size_bytes > limit)) {
      if (file.extracted_text) text = file.extracted_text.slice(0, textLimit);
      else message = file.size_bytes > limit ? 'This PDF is too large for inline preview.' : 'PDF preview is unavailable in this browser.';
      return;
    }
    const controller = new AbortController();
    const url = resolveApiUrl(file.content_url);
    let objectUrl = '';
    message = 'Loading preview…';
    async function load() {
      const response = await fetch(url, {
        headers: { ...sameOriginAuthHeaders(url), Range: `bytes=0-${limit - 1}` }, signal: controller.signal
      });
      const blob = await previewBlob(response, limit);
      if (kind === 'pdf') {
        // Hub responses are sandboxed. Only pass a verified PDF to the built-in viewer.
        if (await blob.slice(0, 5).text() !== '%PDF-') throw new Error();
        if (controller.signal.aborted) return;
        pdf = objectUrl = URL.createObjectURL(blob.slice(0, blob.size, 'application/pdf'));
      } else {
        const contents = await blob.text();
        if (controller.signal.aborted) return;
        text = contents;
      }
      message = kind === 'text' && !text ? 'Empty file' : '';
      await tick();
      if (!controller.signal.aborted) onLoaded?.(file);
    }
    void load().catch(() => { if (!controller.signal.aborted) message = 'Could not load preview.'; });
    return () => {
      controller.abort();
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  });
</script>

<div class:large data-document-scroll={large ? '' : undefined}>
  {#if message}
    <p role="status">{message}</p>
  {:else if pdf}
    <object type="application/pdf" data={pdf + '#toolbar=0&navpanes=0'} aria-label={attachment.filename}>
      <p>PDF preview is unavailable in this browser.</p>
    </object>
  {:else if text}
    <pre>{text}</pre>
    {#if type === 'text' && attachment.size_bytes > textLimit}
      <p>Showing the first {formatBytes(textLimit)}.</p>
    {/if}
  {/if}
</div>

<style>
  .large {
    width: min(1100px, 88%);
    height: 96%;
    color: var(--ink-primary);
    background: var(--bg-canvas);
    overflow: auto;
    overscroll-behavior: contain;
    touch-action: pan-y;
    border-radius: var(--radius-card);
  }
  p { font-size: 12px; color: var(--ink-secondary); margin-top: 3px; }
  .large p { padding: 18px; }
  object { height: min(42vh, 360px); width: 100%; display: block; }
  .large object { height: 100%; }
  .large pre { max-height: none; padding: 18px; }
  pre {
    max-height: min(32vh, 260px);
    overflow: auto;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    tab-size: 2;
    font: 12.5px/1.6 var(--font-mono);
    user-select: text;
  }
</style>
