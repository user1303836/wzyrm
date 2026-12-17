<script lang="ts">
  import { fetchWorkspaceBundle } from '../lib/api';
  import { exportWorkspaceFolder, fileManagerRevealLabel, isTauri, revealInFinder } from '../lib/native';
  import { shelfTargets, type ShelfEntry } from '../lib/shelf';
  import { workspaceEntries, workspaceZipName, type ExportNotice } from '../lib/workspaceExport';
  import Icon from './Icon.svelte';

  let { entries, title = 'wzyrm Shelf', label = 'Export shelf', menu = false, onDone, onNotify }: {
    entries: ShelfEntry[];
    title?: string;
    label?: string;
    onNotify: ExportNotice;
    menu?: boolean;
    onDone?: () => void;
  } = $props();

  const desktop = isTauri();
  let exporting = $state(false);

  async function saveZip(name: string, selection: ShelfEntry[]) {
    const filename = workspaceZipName(name);
    const size = selection.reduce((total, entry) => total + (entry.attachment?.size_bytes ??
      entry.item.attachments?.reduce((sum, file) => sum + file.size_bytes, 0) ?? 0), 0);
    const { showSaveFilePicker } = window as Window & {
      showSaveFilePicker?: (options: { suggestedName: string }) => Promise<FileSystemFileHandle>;
    };
    const handle = size >= 64 * 1024 * 1024 && showSaveFilePicker
      ? await showSaveFilePicker.call(window, { suggestedName: filename }) : null;
    const response = await fetchWorkspaceBundle(name, shelfTargets(selection));
    if (handle && response.body) {
      await response.body.pipeTo(await handle.createWritable());
    } else {
      const link = document.createElement('a');
      link.download = filename;
      link.href = URL.createObjectURL(await response.blob());
      try {
        link.click();
      } finally {
        URL.revokeObjectURL(link.href);
      }
    }
    onNotify(handle ? 'ZIP saved' : 'ZIP download started');
  }

  async function run() {
    if (exporting || !entries.length) return;
    exporting = true;
    try {
      if (!desktop) return await saveZip(title, entries);
      const result = await exportWorkspaceFolder(title, workspaceEntries(entries));
      if (!result) return;
      const { folder_path, file_count, skipped_count } = result;
      const message = file_count ? `Exported ${file_count} ${file_count === 1 ? 'file' : 'files'} and INDEX.md` : 'Exported INDEX.md';
      onNotify(message + (skipped_count ? ` · ${skipped_count} skipped` : ''), {
        actionLabel: fileManagerRevealLabel(),
        durationMs: 7000,
        onAction: () => void revealInFinder(folder_path).catch(() => onNotify('Could not reveal the export folder.'))
      });
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      onNotify(err instanceof Error ? err.message : String(err));
    } finally {
      exporting = false;
      onDone?.();
    }
  }
</script>

<button type="button" aria-label={label} title={`${label} ${desktop ? 'to a folder' : 'as a ZIP'}`}
  aria-busy={exporting} disabled={exporting || !entries.length} onclick={run}>
  <Icon name="archive" size={14} /><span>{exporting ? 'Exporting…' : menu ? desktop ? 'Export folder' : 'Export ZIP' : 'Export'}</span>
</button>

<style>
  button {
    display: inline-flex;
    align-items: center;
    flex-shrink: 0;
    gap: 5px;
    height: 28px;
    padding: 0 7px;
    font-size: 12px;
    color: var(--ink-secondary);
    border-radius: var(--radius-control);
    cursor: pointer;
    transition: background-color 120ms;
  }
  button:enabled:hover { color: var(--ink-primary); background: var(--bg-hover); }
  button:disabled { color: var(--ink-muted); cursor: default; }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
</style>
