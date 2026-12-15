<script lang="ts">
  import { tick } from 'svelte';
  import { resolveApiUrl, sameOriginAuthHeaders } from '../lib/api';
  import { formatBytes, formatRelativeDate, formatTimeExact } from '../lib/format';
  import {
    extensionFilters, fileColumns, fileRows, nextFileSort, previewBlob, previewKind,
    selectVisible, sortFileRows, type FileColumn, type FileRow, type FileSort
  } from '../lib/filesView';
  import {
    beginNativePointerDrag, isTauri, prewarmDragAttachments, setBrowserAttachmentDragData
  } from '../lib/native';
  import type { Attachment, Item, TypeFilter } from '../lib/types';
  import AssetPreview from './AssetPreview.svelte';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import AttachmentTags from './AttachmentTags.svelte';
  import FileTypeIcon from './FileTypeIcon.svelte';
  import Icon from './Icon.svelte';

  let {
    items, quietMode, sort, onSort, typeFilter, scrollContainer, selectedAttachments, selectedIds, onFocusItem, onSelectFiles,
    onToggleSelectAttachment, onRangeSelectAttachment, onInspectAttachment, onDownloadAttachment,
    onAttachmentContextMenu, onJumpChannel, onClickTag, onRemoveAttachmentTag, onDragError
  }: {
    items: Item[];
    quietMode: boolean;
    sort: FileSort;
    onSort: (next: FileSort) => void;
    typeFilter: TypeFilter;
    scrollContainer: HTMLElement | null;
    selectedAttachments: Attachment[];
    selectedIds: Set<string>;
    onFocusItem: (item: Item) => void;
    onSelectFiles: (files: Attachment[]) => void;
    onToggleSelectAttachment: (att: Attachment) => void;
    onRangeSelectAttachment: (att: Attachment, files: Attachment[]) => void;
    onInspectAttachment: (att: Attachment, item: Item) => void;
    onDownloadAttachment: (att: Attachment) => void;
    onAttachmentContextMenu: (e: MouseEvent, att: Attachment, item: Item) => void;
    onJumpChannel: (slug: string) => void;
    onClickTag: (tag: string) => void;
    onRemoveAttachmentTag: (item: Item, file: Attachment, tag: string) => void;
    onDragError: (message: string) => void;
  } = $props();

  const native = isTauri();
  let table: HTMLTableElement;
  let extension = $state<string | null>(null);
  let focused = $state('');
  let expanded = $state('');
  let anchor = '';
  let rangeBase: Attachment[] | undefined;
  let dragged = false;
  const all = $derived(fileRows(items, typeFilter));
  const filters = $derived(extensionFilters(all));
  const rows = $derived(sortFileRows(extension === null ? all : all.filter(row => row.extension === extension), sort));
  const visible = $derived(rows.map(row => row.file));
  const checked = $derived(visible.filter(file => selectedIds.has(file.id)).length);
  const preview = $derived(rows.find(row => row.file.id === expanded));
  const focusIndex = $derived(rows.findIndex(row => row.file.id === focused));

  $effect(() => {
    if (extension !== null && !filters.some(filter => filter.extension === extension)) extension = null;
    if (expanded && !preview) expanded = '';
  });

  function sortBy(column: FileColumn) {
    onSort(nextFileSort(sort, column));
    focused = anchor = '';
    scrollContainer?.scrollTo({ top: 0 });
  }

  function filterBy(ext: string | null) {
    extension = ext;
    expanded = focused = anchor = '';
    scrollContainer?.scrollTo({ top: 0 });
  }

  function focusRow(row: FileRow) {
    focused = row.file.id;
    onFocusItem(row.item);
  }

  export function focusedFile() {
    return rows[focusIndex]?.file ?? preview?.file ?? visible.find(file => selectedIds.has(file.id)) ?? visible[0];
  }

  export function count() {
    return rows.length;
  }

  function reveal(file: Attachment) {
    const row = table?.querySelector<HTMLElement>(`[data-file-row="${CSS.escape(file.id)}"]`);
    if (!row) return;
    row.focus({ preventScroll: true });
    const target = file.id === expanded ? row.nextElementSibling : row;
    target?.scrollIntoView({ block: 'nearest' });
    row.scrollIntoView({ block: 'nearest' });
  }

  function togglePreview(file: Attachment) {
    expanded = file.id === expanded ? '' : file.id;
    anchor = file.id;
    void tick().then(() => reveal(file));
  }

  function toggle(file: Attachment, range: boolean, base = selectedAttachments) {
    if (range) {
      const start = visible.findIndex(att => att.id === anchor);
      if (start === -1) onRangeSelectAttachment(file, visible);
      else {
        const end = visible.indexOf(file);
        onSelectFiles(selectVisible(base, visible.slice(Math.min(start, end), Math.max(start, end) + 1), false));
      }
    } else {
      anchor = file.id;
      onToggleSelectAttachment(file);
    }
  }

  export function escapeLayer() {
    return expanded && !selectedIds.size ? () => { expanded = ''; } : undefined;
  }

  export function handleKey(e: KeyboardEvent) {
    const row = rows[focusIndex];
    if (row && (e.key === ' ' || e.key === 'x' || e.key === 'Enter')) {
      if (!e.repeat) {
        if (e.key === 'x' || (e.key === ' ' && e.shiftKey)) toggle(row.file, false);
        else if (e.key === 'Enter') onInspectAttachment(row.file, row.item);
        else togglePreview(row.file);
      }
      return true;
    }
    if (!rows.length || !['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) return false;
    const last = rows.length - 1;
    const next = e.key === 'End' ? last : e.key === 'Home' ? 0 :
      Math.max(0, Math.min(last, focusIndex + (e.key === 'ArrowUp' ? -1 : 1)));
    const file = visible[next];
    if (e.shiftKey && row) {
      if (!rangeBase) {
        rangeBase = selectedAttachments;
        anchor = row.file.id;
      }
      toggle(file, true, rangeBase);
    } else anchor = file.id;
    if (expanded) expanded = file.id;
    void tick().then(() => reveal(file));
    return true;
  }

  function clickRow(e: MouseEvent, row: FileRow) {
    if (dragged || (e.target instanceof Element && e.target.closest('button, input'))) return;
    if (e.shiftKey || e.metaKey || e.ctrlKey) toggle(row.file, e.shiftKey);
    else if (e.detail === 2) {
      expanded = '';
      onInspectAttachment(row.file, row.item);
    }
    else togglePreview(row.file);
  }

  function targets(file: Attachment) {
    return selectedIds.has(file.id) ? selectedAttachments : [file];
  }

  function pointerDown(e: PointerEvent, row: FileRow) {
    dragged = false;
    if (e.target instanceof Element && e.target.closest('button, input')) return;
    (e.currentTarget as HTMLElement).focus({ preventScroll: true });
    if (!native || row.file.source_offline || e.shiftKey || e.metaKey || e.ctrlKey) return;
    beginNativePointerDrag(e, () => targets(row.file), {
      onDragStart: () => dragged = true, onError: onDragError
    });
  }

  const textLimit = 64 * 1024;
  let text = $state('');
  let pdf = $state('');
  let message = $state('');
  $effect(() => {
    const row = preview;
    text = pdf = message = '';
    if (!row) return;
    const kind = previewKind(row);
    if (kind !== 'pdf' && kind !== 'text') return;
    const { file } = row;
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
      if (!controller.signal.aborted && document.activeElement?.getAttribute('data-file-row') === file.id) {
        reveal(file);
      }
    }
    void load().catch(() => { if (!controller.signal.aborted) message = 'Could not load preview.'; });
    return () => {
      controller.abort();
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  });
</script>

<svelte:window onkeyup={e => { if (e.key === 'Shift') rangeBase = undefined; }}
  onblur={() => rangeBase = undefined} />

<div class="files" data-wzyrm-part="files-list" class:filtered={!quietMode && filters.length > 0}>
  {#if !quietMode && filters.length}
    <div role="group" aria-label="File extensions" class="extensions" data-browse-nav>
      {#each filters as filter (filter.extension)}
        <button type="button" aria-pressed={extension === filter.extension}
          onclick={() => filterBy(filter.extension)}>
          <span>{filter.label}</span><span class="font-mono-meta">{filter.count}</span>
        </button>
      {/each}
    </div>
  {/if}

  <table bind:this={table} role="grid" aria-label="Files" aria-multiselectable="true">
    <thead data-browse-nav>
      <tr>
        <th class="check" scope="col">
          <input type="checkbox" aria-label="Select all visible files" disabled={!visible.length}
            checked={visible.length > 0 && checked === visible.length}
            indeterminate={checked > 0 && checked < visible.length}
            onchange={() => onSelectFiles(selectVisible(selectedAttachments, visible, checked === visible.length))} />
        </th>
        {#each fileColumns as column}
          <th class={column.toLowerCase()} scope="col"
            aria-sort={sort.column === column ? sort.direction === 'asc' ? 'ascending' : 'descending' : undefined}>
            <button type="button" onclick={() => sortBy(column)}>
              {column}
              {#if column === sort.column}
                <Icon name={sort.direction === 'asc' ? 'chevron-up' : 'chevron-down'} size={13} />
              {/if}
            </button>
          </th>
        {/each}
      </tr>
    </thead>
    <tbody>
      {#each rows as row, i (row.file.id)}
        {@const { file, item } = row}
        {@const open = preview === row}
        {@const visual = !file.source_offline && (file.kind === 'image' || file.kind === 'video')}
        {@const [amount, unit] = formatBytes(file.size_bytes).split(' ')}
        <tr class="file" data-file-row={file.id} data-item-id={item.id} data-browse-target
          data-preview-id={visual ? file.id : undefined}
          tabindex={i === Math.max(0, focusIndex) ? 0 : -1}
          aria-selected={selectedIds.has(file.id)} aria-expanded={open}
          draggable={!native && !file.source_offline}
          onfocusin={() => focusRow(row)}
          onpointerenter={() => native && !file.source_offline && prewarmDragAttachments([file], { eager: true })}
          onpointerdown={(e) => pointerDown(e, row)}
          ondragstart={(e) => {
            if (native || file.source_offline) e.preventDefault();
            else setBrowserAttachmentDragData(e, targets(file));
          }}
          onclick={(e) => clickRow(e, row)}
          oncontextmenu={(e) => onAttachmentContextMenu(e, file, item)}>
          <td class="check">
            <input type="checkbox" aria-label={`Select ${file.filename}`} checked={selectedIds.has(file.id)}
              onclick={(e) => toggle(file, e.shiftKey)} />
          </td>
          <td class="name">
            <div class="identity">
              <button type="button" class="disclosure" aria-label={`Preview ${file.filename}`} aria-expanded={open}
                title={visual ? 'Inline preview' : 'Preview (Space)'} onclick={() => togglePreview(file)}>
                <Icon name={open ? 'chevron-down' : 'chevron-right'} size={14} />
              </button>
              <div class="icon">
                {#if visual}
                  <AssetThumbnail {item} attachment={file} size={22} edge={!selectedIds.has(file.id)} />
                {:else}
                  <FileTypeIcon filename={file.filename} localPath={file.linked_path} size={22} compact />
                {/if}
              </div>
              <span class="filename" title={file.filename}>{file.filename}</span>
              <AttachmentTags {item} {file} {onClickTag} {onInspectAttachment} {onRemoveAttachmentTag} />
            </div>
          </td>
          <td class="kind"><span title={file.metadata?.friendly_type || file.mime_type}>{row.kind}</span></td>
          <td class="size font-mono-meta" title={`${file.size_bytes.toLocaleString()} bytes`}>
            {amount}{' '}<span>{unit}</span>
          </td>
          <td class="channel">
            {#if item.channel_slug}
              <button type="button" onclick={() => onJumpChannel(item.channel_slug!)}>{row.channel}</button>
            {/if}
          </td>
          <td class="saved font-mono-meta">
            <time datetime={row.saved} title={formatTimeExact(row.saved)}>{formatRelativeDate(row.saved)}</time>
          </td>
        </tr>
        {#if open}
          {@const kind = previewKind(row)}
          <tr data-file-preview={file.id}>
            <td colspan="6">
              <section class="preview" aria-label={`Preview of ${file.filename}`}>
                <div class="actions">
                  <span>{file.metadata?.friendly_type || file.mime_type}</span>
                  <button type="button" onclick={() => onInspectAttachment(file, item)}>
                    <Icon name="info" size={14} />Inspect
                  </button>
                  {#if !file.source_offline}
                    <button type="button" onclick={() => onDownloadAttachment(file)}>
                      <Icon name="download" size={14} />Download
                    </button>
                  {/if}
                  <button type="button" aria-label="Close preview" onclick={() => togglePreview(file)}>
                    <Icon name="x" size={14} />
                  </button>
                </div>
                {#if kind === 'offline'}
                  <p>Linked source is offline</p>
                {:else if kind === 'media'}
                  <div class="media">
                    <AssetPreview {item} attachment={file} onError={onDragError} onDownload={onDownloadAttachment} />
                  </div>
                {:else if message}
                  <p role="status">{message}</p>
                {:else if pdf}
                  <object type="application/pdf" data={pdf + '#toolbar=0&navpanes=0'} aria-label={file.filename}>
                    <p>PDF preview is unavailable in this browser.</p>
                  </object>
                {:else if text || file.extracted_text}
                  <pre>{text || file.extracted_text?.slice(0, textLimit)}</pre>
                  {#if kind === 'text' && file.size_bytes > textLimit}<p>Showing the first {formatBytes(textLimit)}.</p>{/if}
                {:else}
                  <div class="details">
                    <FileTypeIcon filename={file.filename} localPath={file.linked_path} size={46} />
                    <div>
                      <strong>{file.filename}</strong>
                      <p>{row.channel} · {formatTimeExact(row.saved)}</p>
                      {#if item.body}<p>{item.body}</p>{/if}
                    </div>
                  </div>
                {/if}
              </section>
            </td>
          </tr>
        {/if}
      {/each}
    </tbody>
  </table>
</div>

<style>
  .files { --filters: 0px; color: var(--ink-primary); font-size: 13px; padding-bottom: 16px; }
  .filtered { --filters: 42px; }
  button, input { cursor: pointer; }
  button { display: inline-flex; align-items: center; gap: 5px; border-radius: var(--radius-control); }
  :is(button, input):focus-visible { outline: 2px solid var(--accent); outline-offset: -1px; }
  .extensions, thead {
    position: sticky;
    background: var(--bg-canvas);
    z-index: 2;
    user-select: none;
  }
  .extensions {
    top: 0;
    display: flex;
    align-items: center;
    gap: 4px;
    height: var(--filters);
    padding: 0 14px;
    overflow-x: auto;
    scrollbar-width: none;
    border-bottom: 1px solid var(--border-hairline);
  }
  .extensions::-webkit-scrollbar { display: none; }
  .extensions button, .actions button {
    font-size: 12px;
    font-weight: 500;
    height: 26px;
    padding-inline: 8px;
    white-space: nowrap;
    color: var(--ink-secondary);
  }
  .extensions button { flex: none; gap: 7px; }
  .extensions span:first-child { max-width: 16ch; overflow: hidden; text-overflow: ellipsis; }
  .extensions .font-mono-meta { font-size: 11px; font-weight: 400; color: var(--ink-muted); }
  .extensions button:hover, .actions button:hover, .disclosure:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .extensions button[aria-pressed="true"] { background: var(--bg-selected); color: var(--ink-primary); }
  .extensions button[aria-pressed="true"] span { color: inherit; }
  table { width: 100%; table-layout: fixed; border-spacing: 0; border-collapse: separate; }
  thead { top: var(--filters); z-index: 1; }
  th, td { border-bottom: 1px solid var(--border-hairline); text-align: left; padding-inline: 8px; }
  th { height: 32px; color: var(--ink-secondary); background: var(--bg-sidebar); }
  th button { width: 100%; height: 28px; font-size: 12px; font-weight: 500; gap: 4px; }
  th[aria-sort] button, th button:hover { color: var(--ink-primary); }
  .check { width: 42px; text-align: right; }
  .check input { width: 15px; height: 15px; accent-color: var(--accent); vertical-align: middle; }
  .kind { width: 12%; }
  .size { width: 98px; text-align: right; }
  .size button { flex-direction: row-reverse; }
  .channel { width: 19%; padding-left: 26px; }
  .saved { width: 112px; }
  .file {
    cursor: pointer;
    user-select: none;
    scroll-margin-block: calc(var(--filters) + 34px) 4px;
    transition: background-color 90ms;
  }
  .file:hover, .file[aria-expanded="true"] { background: var(--bg-subtle); }
  .file[aria-selected="true"] { background: var(--accent-soft); }
  .file[aria-selected="true"]:hover { background: var(--accent-soft-hover); }
  .file:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  .file td { height: 41px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .name { padding-left: 2px; }
  th.name button { padding-left: 28px; }
  .identity { display: flex; align-items: center; gap: 8px; }
  .disclosure { width: 20px; height: 24px; justify-content: center; color: var(--ink-muted); flex: none; }
  .filename, td.channel button, .actions span, td.kind span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .identity :global(.file-tags) { margin: 0; max-width: 38%; flex: none; }
  td.kind span {
    display: block;
    max-width: 100%;
    width: fit-content;
    padding: 2px 5px;
    line-height: 15px;
    font-size: 11px;
    font-weight: 500;
    border-radius: 4px;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
  }
  td.size, td.saved { color: var(--ink-secondary); font-size: 11.5px; }
  td.size span {
    display: inline-block;
    width: min(2ch, 100% - 5ch);
    min-width: min-content;
    text-align: start;
  }
  .file[aria-selected="false"]:is(:hover, [aria-expanded="true"]) td.kind span { background: var(--bg-canvas); }
  .file[aria-selected="false"] td.saved { color: var(--ink-muted); }
  td.channel button { display: block; max-width: 100%; font-size: 12.5px; color: var(--ink-secondary); }
  td.channel button:hover { text-decoration: underline; color: var(--accent-hover); }
  [data-file-preview] td { padding: 0; }
  .preview { padding: 8px 18px 14px 72px; }
  .actions, .details { display: flex; align-items: center; gap: 6px; }
  .actions { margin-bottom: 8px; font-size: 12px; color: var(--ink-secondary); }
  .actions span { margin-right: auto; }
  .actions button { flex: none; padding: 0 5px; }
  .details { gap: 12px; overflow-wrap: anywhere; }
  .details strong { font-weight: 500; }
  p { font-size: 12px; color: var(--ink-secondary); margin-top: 3px; }
  .media, object { height: min(42vh, 360px); width: 100%; display: block; }
  pre {
    max-height: min(32vh, 260px);
    overflow: auto;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    tab-size: 2;
    font: 12.5px/1.6 var(--font-mono);
    user-select: text;
  }
  @container feed (width < 740px) {
    .channel { display: none; }
    .kind { width: 82px; }
    .size { width: 84px; }
    .saved { width: 100px; padding-left: 14px; }
  }
  @container feed (width < 565px) {
    .saved { display: none; }
    .check { width: 35px; }
    th, td { padding-inline: 4px; }
    .identity { gap: 5px; }
    .identity :global(.file-tags) { display: none; }
    .preview { padding: 8px 12px 12px; }
    .kind { width: 65px; }
    .size { width: 78px; padding-right: 10px; }
    .extensions { padding: 0 8px; }
  }
  @container feed (width < 395px) {
    .icon { display: none; }
    .check { width: 30px; }
    .kind { width: 56px; }
    .size { width: 72px; }
    .identity { gap: 2px; }
    th.name button { padding-left: 22px; }
  }
</style>
