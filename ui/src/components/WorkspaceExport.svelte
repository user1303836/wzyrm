<script lang="ts">
  import { fetchWorkspaceBundle, getEffectiveHubUrl } from '../lib/api';
  import { getStoredLibraryId } from '../lib/offline';
  import { exportWorkspaceFolder, fileManagerRevealLabel, isTauri, revealInFinder, saveAttachmentToDownloads } from '../lib/native';
  import { shelfTargets, type ShelfEntry } from '../lib/shelf';
  import { workspaceEntries, workspaceZipName, type ExportNotice } from '../lib/workspaceExport';
  import Icon from './Icon.svelte';

  let { entries, title = 'wzyrm Shelf', label = 'Export shelf', menu = false, exporting = $bindable(false), onDone, onNotify, onRequireTools }: {
    entries: ShelfEntry[];
    title?: string;
    label?: string;
    onNotify: ExportNotice;
    menu?: boolean;
    exporting?: boolean;
    onRequireTools?: () => void;
    onDone?: () => void;
  } = $props();

  const desktop = isTauri();
  const cutsOnly = $derived(!!entries.length && entries.every(entry => entry.region));
  const format = $derived(cutsOnly ? 'clips to Downloads' : desktop ? 'to a folder' : 'as a ZIP');

  async function saveZip(name: string, selection: ShelfEntry[], checkLibrary: () => void) {
    const filename = workspaceZipName(name);
    const size = selection.reduce((total, entry) => total + (entry.attachment?.size_bytes ??
      entry.item.attachments?.reduce((sum, file) => sum + file.size_bytes, 0) ?? 0), 0);
    const { showSaveFilePicker } = window as Window & {
      showSaveFilePicker?: (options: { suggestedName: string }) => Promise<FileSystemFileHandle>;
    };
    const handle = size >= 64 * 1024 * 1024 && showSaveFilePicker
      ? await showSaveFilePicker.call(window, { suggestedName: filename }) : null;
    checkLibrary();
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
    return handle ? 'ZIP saved' : 'ZIP download started';
  }

  async function run() {
    if (exporting || !entries.length) return;
    const library = getStoredLibraryId();
    const hub = getEffectiveHubUrl();
    const checkLibrary = () => {
      if (getStoredLibraryId() !== library || getEffectiveHubUrl() !== hub) throw new Error('Library changed. Export again.');
    };
    // Folder and ZIP exports resolve stored attachments only. Render virtual cuts through their bounded slice URLs.
    const cuts = entries.flatMap(entry => entry.region ? [entry.region] : []);
    const originals = cuts.length ? entries.filter(entry => !entry.region) : entries;
    if (cuts.length && onRequireTools) { onDone?.(); onRequireTools(); return; }
    exporting = true;
    try {
      if (cuts.some(cut => cut.source_offline)) throw new Error('A clip source is offline. Reconnect the drive to export.');
      let message = '';
      let folder = '';
      if (originals.length) {
        if (desktop) {
          const result = await exportWorkspaceFolder(title, workspaceEntries(originals));
          if (!result) return;
          const { folder_path, file_count, skipped_count } = result;
          folder = folder_path;
          message = file_count ? `Exported ${file_count} ${file_count === 1 ? 'file' : 'files'} and INDEX.md` : 'Exported INDEX.md';
          if (skipped_count) message += ` · ${skipped_count} skipped`;
        } else message = await saveZip(title, originals, checkLibrary);
      }
      for (const cut of cuts) {
        checkLibrary();
        await saveAttachmentToDownloads(cut);
      }
      if (cuts.length) {
        const clips = cuts.length === 1 ? '1 clip' : `${cuts.length} clips`;
        message += (message ? ' · ' : '') + (desktop ? `Saved ${clips} to Downloads` : `Downloading ${clips}`) +
          (originals.length ? ' separately' : '');
      }
      checkLibrary();
      onNotify(message, folder ? {
        actionLabel: fileManagerRevealLabel(), durationMs: 7000,
        onAction: () => void revealInFinder(folder).catch(() => onNotify('Could not reveal the export folder.'))
      } : undefined);
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      onNotify(err instanceof Error ? err.message : String(err));
    } finally {
      exporting = false;
      onDone?.();
    }
  }
</script>

<button type="button" aria-label={label} title={`${label} ${format}`}
  aria-busy={exporting} disabled={exporting || !entries.length} onclick={run}>
  <Icon name="archive" size={14} /><span>{exporting ? 'Exporting…' : cutsOnly ? 'Export clips' : menu ? desktop ? 'Export folder' : 'Export ZIP' : 'Export'}</span>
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
