<script lang="ts">
  import { isPlainKey } from '../lib/hotkeys';
  import { isBrowseFocus, isPostClick } from '../lib/inspector';
  import { onDestroy, tick } from 'svelte';
  import type { Attachment, Item } from '../lib/types';
  import { fetchLibraryPage, getDownloadUrl, resolveAssetUrl } from '../lib/api';
  import { recordFiles } from '../lib/usage';
  import { clearLibrarySearch, createLibraryPager, type LibraryScope, type PageChanged } from '../lib/library';
  import { audioAnalyses, audioEngine, analyzeFile, sampleEditor, type AudioTarget } from '../lib/audioEngine';
  import { audioEstimates, audioRows, type AudioRow } from '../lib/audioMetadata';
  import { attachmentDragTargets, beginNativePointerDrag, isTauri, prewarmDragAttachments, setBrowserAttachmentDragData } from '../lib/native';
  import { channelLabel } from '../lib/channels';
  import { formatDurationPrecise } from '../lib/format';
  import AudioVolume from './AudioVolume.svelte';
  import AudioWave from './AudioWave.svelte';
  import Icon from './Icon.svelte';
  import LibraryStatus from './LibraryStatus.svelte';
  import RegionChip from './RegionChip.svelte';
  import MediaToolsPrompt from './MediaToolsPrompt.svelte';
  let prompt: ReturnType<typeof MediaToolsPrompt>;

  let { libraryScope, onLibraryPage, selectedIds, selectedAttachments, onSelect, onRange, onFocus, onJump, onMenu, onToast }: {
    libraryScope: LibraryScope;
    onLibraryPage: PageChanged;
    selectedIds: Set<string>;
    selectedAttachments: Attachment[];
    onSelect: (file: Attachment) => void;
    onRange: (file: Attachment, files: Attachment[]) => void;
    onFocus: (item: Item, attachmentId: string) => void;
    onJump: (item: Item) => void;
    onMenu: (event: MouseEvent, file: Attachment, item: Item) => void;
    onToast: (message: string) => void;
  } = $props();

  const native = isTauri();
  const pager = createLibraryPager(fetchLibraryPage, page => onLibraryPage(page));
  let container: HTMLElement;
  let headerHeight = $state(0);
  let query = $state('');
  let minimum = $state<number>();
  let maximum = $state<number>();
  let key = $state('');
  let channel = $state('');
  let sort = $state('date_desc');
  let focused = $state<string>();
  let analyzing = $state('');
  let analysis: AbortController | undefined;
  const estimates = $derived(audioEstimates($audioAnalyses));
  const keys = $derived(Object.keys($pager.page?.keys ?? {}).sort());
  const channels = $derived(Object.keys($pager.page?.channels ?? {}).sort());
  const rows = $derived(audioRows($pager.page));
  const filtered = $derived(query || key || channel || minimum != null || maximum != null);
  const activeId = $derived($audioEngine.current?.file.id);
  const currentRow = $derived(activeId && rows.find(row => row.file.id === activeId));
  const cursor = $derived(focused ?? activeId);
  const slots = ['a', 'b'] as const;

  const restore = $derived(libraryScope.restore?.audio);
  const source = $derived(libraryScope.source);
  $effect.pre(() => {
    void source;
    query = restore?.query ?? '';
    minimum = restore?.minimum;
    maximum = restore?.maximum;
    key = restore?.key ?? '';
    channel = restore?.channel ?? '';
    sort = restore?.sort ?? 'date_desc';
  });

  export function libraryHistory() {
    return { rows: rows.length, audio: { query, minimum, maximum, key, channel, sort } };
  }

  export function focusedFile() {
    return rows.find(row => row.file.id === cursor)?.file;
  }

  export function hasPreviewControls() {
    return !!currentRow && !currentRow.file.source_offline;
  }

  $effect.pre(() => pager.open({ lens: 'audio', scope: libraryScope, text: query, sort, minimum, maximum, key, channel, estimates }));

  $effect(() => {
    if ($pager.loading || $pager.error || !$pager.page) return;
    const complete = !filtered && libraryScope.kind === 'all' && !libraryScope.after &&
      !libraryScope.before && !libraryScope.search && !$pager.page.has_more;
    audioEngine.reconcileAudioPage(rows, complete);
  });

  onDestroy(() => analysis?.abort());

  async function analyze(file: Attachment) {
    analysis?.abort();
    const controller = analysis = new AbortController();
    analyzing = file.id;
    try {
      const result = await analyzeFile(file, controller.signal);
      const rms = result.rms ? (20 * Math.log10(result.rms)).toFixed(1) + ' dBFS RMS' : 'Silent';
      onToast([file.filename, result.bpm && result.bpm + ' BPM', result.key, rms].filter(Boolean).join(' · '));
    } catch (e) {
      if (!controller.signal.aborted) onToast(e instanceof Error ? e.message : 'Could not analyze this file.');
    } finally {
      if (analysis === controller) analyzing = '';
    }
  }

  function choose(row: AudioTarget, reveal = false) {
    focused = row.file.id;
    onFocus(row.item, row.file.id);
    if (reveal) void tick().then(() => {
      const el = container?.querySelector<HTMLElement>('[data-audio-row="' + CSS.escape(row.file.id) + '"]');
      el?.querySelector<HTMLButtonElement>('button.sample-name')?.focus({ preventScroll: true });
      el?.scrollIntoView({ block: 'nearest' });
    });
  }

  function compare(slot: 'a' | 'b') {
    const target = $audioEngine[slot];
    if (!target) return;
    choose(target, true);
    audioEngine.compare(slot);
  }

  export function handleKey(e: KeyboardEvent): boolean {
    if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return false;
    const target = e.target instanceof Element ? e.target : null;
    if (target?.closest('[data-library-status]')) return false;
    const k = e.key.toLowerCase();
    if (k === ' ' && target?.closest('button:not(.sample-name), a[href], [role="button"]')) return false;
    if (k === 'l') {
      if (!e.repeat) audioEngine.setOption('loop');
      return true;
    }
    if ((k === 'a' || k === 'b') && $audioEngine[k]) {
      if (!e.repeat) compare(k);
      return true;
    }
    const rowId = target?.closest<HTMLElement>('[data-audio-row]')?.dataset.audioRow ?? cursor;
    const index = rows.findIndex(row => row.file.id === rowId);
    if (k === ' ' && index < 0 && activeId && !hasPreviewControls()) {
      if (!e.repeat) audioEngine.toggle();
      return true;
    }
    if (!rows.length) return false;
    if (k === 'arrowdown' || k === 'arrowup') {
      const next = index < 0 ? k === 'arrowdown' ? 0 : rows.length - 1
        : Math.max(0, Math.min(rows.length - 1, index + (k === 'arrowdown' ? 1 : -1)));
      const row = rows[next];
      choose(row, true);
      if ($audioEngine.auto && !row.file.source_offline && next !== index) void audioEngine.play(row);
      return true;
    }
    if (k === ' ') {
      const row = rows[Math.max(0, index)];
      if (!e.repeat && !row.file.source_offline) {
        choose(row);
        audioEngine.toggle(row);
      }
      return true;
    }
    return false;
  }

  function select(row: AudioRow, e: MouseEvent) {
    if (e.shiftKey) onRange(row.file, rows.map(r => r.file));
    else if (e.metaKey || e.ctrlKey) onSelect(row.file);
    else {
      choose(row);
      if ($audioEngine.auto && !row.file.source_offline) void audioEngine.play(row);
    }
  }

  function dragTargets(file: Attachment) {
    return attachmentDragTargets(file, selectedIds.has(file.id), selectedAttachments);
  }
</script>

<section class="audio-browser" data-wzyrm-part="audio-browser" aria-label="Audio samples" bind:this={container}
  style:--header-height={headerHeight + 'px'}>
  <div class="browser-top" bind:clientHeight={headerHeight}>
    <div class="tools">
      <label class="search field">
        <Icon name="search" size={14} />
        <input type="search" aria-label="Search audio" placeholder="Search audio" bind:value={query}
          onkeydown={e => {
            if (clearLibrarySearch(e, query)) query = '';
            else if (isPlainKey(e) && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
              e.preventDefault();
              pager.whenReady(() => {
                if (document.activeElement === e.target) handleKey(e);
              });
            }
          }} />
      </label>
      <div class="field range">
        <span>BPM</span>
        <input type="number" aria-label="Minimum BPM" min="20" max="400" placeholder="Min" bind:value={minimum} />
        <span class="dash"></span>
        <input type="number" aria-label="Maximum BPM" min="20" max="400" placeholder="Max" bind:value={maximum} />
      </div>
      <select class="field" aria-label="Filter by key" bind:value={key}>
        <option value="">Key</option>
        {#if key && !keys.includes(key)}<option value={key}>{key}</option>{/if}
        {#each keys as name}<option value={name}>{name} ({$pager.page?.keys?.[name]})</option>{/each}
      </select>
      <select class="field" aria-label="Filter by channel" bind:value={channel}>
        <option value="">Channel</option>
        {#if channel && !channels.includes(channel)}<option value={channel}>{channelLabel(channel)}</option>{/if}
        {#each channels as slug}<option value={slug}>{channelLabel(slug)} ({$pager.page?.channels?.[slug]})</option>{/each}
      </select>
      <select class="field" aria-label="Sort audio" bind:value={sort}>
        <option value="date_desc">Newest</option>
        <option value="date_asc">Oldest</option>
        <option value="name_asc">Name</option>
        <option value="bpm_asc">BPM</option>
        <option value="key_asc">Key</option>
      </select>
      <div class="transport">
        <button type="button" class="header-button" class:active={$audioEngine.match} aria-pressed={$audioEngine.match}
          aria-label="Match loudness" title="Match integrated RMS with a safe peak ceiling" onclick={() => audioEngine.setOption('match')}>
          <Icon name="waveform" size={14} /><span class="match-label">Match loudness</span>
        </button>
        <button type="button" class="header-button" class:active={$audioEngine.loop} aria-pressed={$audioEngine.loop}
          aria-label="Loop" title="Loop playback (L)" onclick={() => audioEngine.setOption('loop')}>
          <Icon name="repeat" size={14} /><span class="loop-label">Loop</span>
        </button>
        <AudioVolume />
        <button type="button" class="header-button preview" aria-label="Auto-preview" aria-pressed={$audioEngine.auto}
          title="Preview samples with the arrow keys" onclick={() => audioEngine.setOption('auto')}>
          <span class="switch"></span>Preview {$audioEngine.auto ? 'on' : 'off'}
        </button>
      </div>
    </div>
    <MediaToolsPrompt bind:this={prompt} missingPreview={rows.some(r => !r.file.source_offline && !r.file.waveform?.length)} />
    {#if $audioEngine.a || $audioEngine.b}
      <div class="compare">
        {#each slots as slot}
          {@const pinned = $audioEngine[slot]}
          {#if pinned}
            <button type="button" class="header-button" class:active={activeId === pinned.file.id}
              title={'Audition ' + pinned.file.filename} onclick={() => compare(slot)}>
              <kbd>{slot.toUpperCase()}</kbd><span>{pinned.file.filename}</span>
            </button>
            <button class="header-button" type="button" aria-label={'Unpin ' + slot.toUpperCase()} onclick={() => audioEngine.pin(slot, pinned)}>
              <Icon name="x" size={12} />
            </button>
          {/if}
        {/each}
        {#if $audioEngine.a && $audioEngine.b}
          <button type="button" class="header-button" aria-pressed={$audioEngine.sync} class:active={$audioEngine.sync}
            onclick={() => audioEngine.setOption('sync')}><Icon name="clock" size={13} />Sync position</button>
        {/if}
      </div>
    {/if}
    {#if $audioEngine.error}
      <div class="error">
        <span role="alert">{$audioEngine.error}</span>
        {#if $audioEngine.errorRetryable}
          <button type="button" class="header-button" onclick={() => audioEngine.toggle()}>Retry</button>
        {/if}
        {#if $audioEngine.errorKind === 'unsupported' && $audioEngine.current && !$audioEngine.current.file.source_offline && $audioEngine.current.file.content_url}
          {@const original = $audioEngine.current.file}
          <a class="header-button" href={resolveAssetUrl(original.content_url)} target="_blank" rel="noopener noreferrer">Open original</a>
          <a class="header-button" href={getDownloadUrl(original.content_url)} download={original.filename}
            onclick={() => recordFiles('download', [original])}>Download original</a>
        {/if}
      </div>
    {/if}
    <div class="columns labels" aria-hidden="true">
      <span></span><span>Name</span><span class="wave">Waveform</span><span class="length">Length</span>
      <span>BPM</span><span>Key</span><span class="format">Format</span><span class="channel">Channel</span><span></span>
    </div>
  </div>
  {#each rows as row (row.file.id)}
    {@const file = row.file}
    {@const current = activeId === file.id}
    {@const playing = current && $audioEngine.playing}
    {@const selected = selectedIds.has(file.id)}
    {@const duration = (current && $audioEngine.duration) || (file.duration_ms ?? 0) / 1000}
    {@const credit = [file.metadata?.source_creator, file.metadata?.source_license].filter(Boolean).join(' · ')}
    {@const format = [file.sample_rate && (file.sample_rate / 1000) + ' kHz', file.bit_depth && file.bit_depth + '-bit'].filter(Boolean).join(' · ')}
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions (the filename is the keyboard target) -->
    <div class="sample" data-audio-row={file.id} data-item-id={row.item.id} class:focused={cursor === file.id}
      class:selected class:playing role="group" aria-label={file.filename}
      onclick={e => { if (isPostClick(e)) choose(row); }}
      oncontextmenu={e => onMenu(e, file, row.item)}>
      <div class="columns">
        <div class="controls">
          <button type="button" class="check" class:visible={selectedIds.size > 0}
            aria-pressed={selected} aria-label={(selected ? 'Deselect ' : 'Select ') + file.filename}
            onclick={e => e.shiftKey ? onRange(file, rows.map(r => r.file)) : onSelect(file)}>
            {#if selected}<Icon name="check" size={11} />{/if}
          </button>
          <button type="button" class="header-button grip" disabled={file.source_offline} draggable={!native}
            aria-label={'Drag ' + file.filename} title="Drag audio file into DAW or Finder"
            onpointerenter={() => native && prewarmDragAttachments(dragTargets(file), { eager: true })}
            onpointerdown={e => native && beginNativePointerDrag(e, () => dragTargets(file), { onError: onToast })}
            ondragstart={e => !native && setBrowserAttachmentDragData(e, dragTargets(file))}>
            <Icon name="grip" size={14} />
          </button>
          <button type="button" class="play" disabled={file.source_offline}
            aria-label={(playing ? 'Pause ' : 'Play ') + file.filename}
            onclick={() => { focused = file.id; audioEngine.toggle(row); }}>
            <Icon name={playing ? 'pause' : 'play'} size={12} />
          </button>
        </div>
        <button type="button" class="sample-name" title={[file.filename, credit].filter(Boolean).join('\n')}
          onfocus={e => { if (isBrowseFocus(e)) choose(row); }} onclick={e => select(row, e)}>
          <span>{file.filename}</span>
          {#if file.source_offline}<small>Source offline</small>
          {:else if credit}<small class="credit">{credit}</small>
          {:else}<small class="compact-format">{format || file.mime_type}</small>
            <small class="compact-channel">{channelLabel(row.item.channel_slug)}</small>{/if}
        </button>
        <div class="wave">
          <AudioWave peaks={file.waveform} {duration} name={file.filename} active={current} disabled={file.source_offline}
            onSeek={seconds => { focused = file.id; void audioEngine.play(row, seconds); }} />
        </div>
        <span class="number length">{duration ? formatDurationPrecise(duration * 1000) : '—'}</span>
        <span class="number">{row.bpm ?? '—'}</span>
        <span class="number">{row.key || '—'}</span>
        <span class="format number" title={format}>{format || file.metadata?.audio_codec || '—'}</span>
        <div class="channel"><button type="button" title="Jump to source" onclick={() => onJump(row.item)}>
          {channelLabel(row.item.channel_slug)}
        </button></div>
        <div class="actions">
          {#each slots as slot}
            {@const pinned = $audioEngine[slot]?.file.id === file.id}
            <button type="button" class="header-button pin" class:active={pinned} disabled={file.source_offline}
              aria-label={'Pin ' + file.filename + ' as ' + slot.toUpperCase()} aria-pressed={pinned}
              title={'Compare as ' + slot.toUpperCase()} onclick={() => audioEngine.pin(slot, row)}>{slot.toUpperCase()}</button>
          {/each}
          <button type="button" class="header-button" class:active={!!$audioAnalyses[file.id]} disabled={file.source_offline || analyzing === file.id}
            aria-label={'Analyze ' + file.filename} title="Analyze tempo, key and RMS locally" onclick={() => analyze(file)}>
            <Icon name={analyzing === file.id ? 'clock' : 'waveform'} size={15} />
          </button>
          <button type="button" class="header-button edit" disabled={file.source_offline} title="Open Sample Editor"
            aria-label={'Open Sample Editor for ' + file.filename} onclick={() => { focused = file.id; sampleEditor.set(row); }}>
            <Icon name="sliders" size={15} />
          </button>
        </div>
      </div>
      {#if row.regions.length}
        <div class="regions">
          {#each row.regions as region (region.id)}
            {@const active = playing && region.id === $audioEngine.region?.id}
            <RegionChip {file} {region} {active} onError={onToast} onNeedsTools={() => prompt.show()}
              onAudition={() => { focused = file.id; if (active) audioEngine.pause(); else void audioEngine.play(row, region.start_ms / 1000, region); }} />
          {/each}
        </div>
      {/if}
    </div>
  {/each}
  {#if !$pager.loading && !$pager.error && !rows.length}
    <div class="empty">
      <Icon name="waveform" size={18} />
      {#if filtered || libraryScope.kind !== 'all' || libraryScope.after || libraryScope.before}
        <span role="status">No matching samples</span>
        {#if filtered}
          <button type="button" class="header-button" onclick={() => { query = key = channel = ''; minimum = maximum = undefined; }}>Clear filters</button>
        {/if}
      {:else}<span role="status">No audio files yet</span>{/if}
    </div>
  {/if}
  <LibraryStatus {pager} label="audio files" />
</section>

<style>
  .audio-browser {
    container: samples / inline-size;
    min-height: 100%;
    font-size: 12px;
    color: var(--ink-primary);
  }
  .browser-top { position: sticky; top: 0; z-index: 1; background: var(--bg-canvas); }
  .tools, .compare, .transport, .field, .controls, .regions, .actions { display: flex; align-items: center; }
  .tools { gap: 8px; flex-wrap: wrap; padding: 12px 18px; }
  .field {
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    gap: 6px;
    background: var(--bg-canvas);
    height: 29px;
    padding: 0 8px;
  }
  .field:focus-within { border-color: var(--accent); }
  .search { flex: 1 1 136px; max-width: 340px; min-width: 105px; }
  input { color: var(--ink-primary); outline: none; min-width: 0; }
  input::placeholder { color: var(--ink-muted); }
  input[type=search] { width: 100%; }
  input[type=number] { width: 29px; text-align: center; appearance: textfield; font: 11px var(--font-mono); }
  input::-webkit-inner-spin-button, input::-webkit-outer-spin-button { appearance: none; margin: 0; }
  .dash { height: 1px; width: 7px; background: var(--ink-faint); }
  select { cursor: pointer; min-width: 58px; max-width: min(100%, 150px); }
  .transport { margin-left: auto; gap: 8px; flex-wrap: wrap; }
  .preview { margin-left: 3px; }
  .switch { width: 23px; height: 14px; background: var(--ink-muted); padding: 2px; border-radius: 8px; }
  .switch::after { display: block; content: ''; width: 10px; height: 10px; border-radius: 50%; background: var(--bg-canvas); transition: transform 100ms; }
  .preview[aria-pressed=true] .switch { background: var(--accent); }
  .preview[aria-pressed=true] .switch::after { transform: translateX(9px); background: var(--accent-fg); }
  .compare { gap: 2px; padding: 0 15px 8px; flex-wrap: wrap; }
  .compare button:has(kbd) { max-width: 28%; }
  .compare button span, .sample-name span, .format, .channel button, small { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  kbd { font: 11px var(--font-mono); padding: 1px 4px; border: 1px solid var(--border-strong); border-radius: 4px; }
  .columns, .regions {
    --inset: 13px;
    --controls: 64px;
    --column-gap: clamp(6px, 1.2%, 20px);
  }
  .columns {
    /* Resolve the gap in grid layout, including both insets, without restyling every row on resize. */
    --column-gap: clamp(6px, 1.2% + var(--inset) * 0.024, 20px);
    display: grid;
    grid-template-columns: var(--controls) minmax(130px, 1.12fr) minmax(115px, 1fr) 53px 40px 35px 112px minmax(68px, 0.47fr) 102px;
    column-gap: var(--column-gap);
    align-items: center;
    padding-inline: var(--inset);
    min-height: 43px;
  }
  .labels {
    background: var(--bg-sidebar);
    font-size: 11px;
    min-height: 30px;
    font-weight: 500;
    color: var(--ink-secondary);
    border-block: 1px solid var(--border-hairline);
  }
  .sample { border-bottom: 1px solid var(--border-hairline); scroll-margin-top: var(--header-height); }
  .sample:hover { background: var(--bg-subtle); }
  .sample.focused { background: var(--accent-soft); box-shadow: inset 2px 0 var(--accent); }
  .sample.selected { outline: 2px solid var(--accent); outline-offset: -2px; }
  .sample-name { cursor: pointer; text-align: left; font-size: 12.5px; font-weight: 500; min-width: 0; height: 100%; }
  .controls { gap: 2px; }
  .check {
    width: 16px; height: 16px; flex: none; display: grid; place-items: center; border-radius: 4px;
    border: 1px solid var(--border-strong); opacity: 0; cursor: pointer;
  }
  .check.visible, .sample:hover .check, .sample:focus-within .check { opacity: 1; }
  .selected .check { background: var(--accent); border-color: var(--accent); color: var(--accent-fg); }
  .grip { width: 18px; padding: 0; cursor: grab; color: var(--ink-muted); }
  .play {
    border-radius: 50%; background: var(--bg-subtle); color: var(--ink-primary);
    display: grid; place-items: center; width: 25px; height: 25px; flex: none; cursor: pointer;
  }
  .sample:hover .play, .focused .play { color: var(--action-primary-ink); background: var(--action-primary-bg); }
  .playing .play { background: var(--accent); color: var(--accent-fg); }
  .wave { display: flex; align-items: center; min-width: 0; }
  small, .number { color: var(--ink-secondary); font: 11.5px var(--font-mono); font-variant-numeric: tabular-nums; }
  .format, small { color: var(--ink-muted); font-size: 10.5px; }
  .credit { font: inherit; font-weight: 400; font-size: 11px; color: var(--ink-secondary); }
  .focused .format, .focused small { color: var(--ink-secondary); }
  .compact-format, .compact-channel { display: none; }
  .channel button { max-width: 100%; font-size: 11px; color: var(--ink-secondary); padding: 2px 5px; border-radius: 4px; background: var(--bg-subtle); cursor: pointer; }
  .channel button:hover { color: var(--ink-primary); background: var(--bg-selected); }
  .actions { justify-content: flex-end; }
  .actions button { padding: 0; width: 27px; }
  .actions .pin { font: 11px var(--font-mono); width: 23px; }
  .focused .pin.active { color: var(--accent-hover); }
  .actions .edit { color: var(--ink-primary); }
  button:disabled { cursor: default; opacity: 0.45; }
  .regions { padding: 0 12px 7px calc(var(--inset) + var(--controls) + var(--column-gap)); gap: 5px; flex-wrap: wrap; }
  .empty { display: flex; flex-direction: column; align-items: center; gap: 10px; margin-top: 12vh; color: var(--ink-secondary); }
  .error { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; padding: 4px 18px; color: var(--status-danger); }
  @container samples (width < 910px) {
    .columns { grid-template-columns: var(--controls) minmax(115px, 1.12fr) minmax(100px, 1fr) 50px 37px 32px minmax(60px, .5fr) 100px; }
    .format { display: none; }
    .compact-format { display: block; }
    .tools { gap: 6px; }
    .transport { gap: 3px; }
  }
  @container samples (width < 780px) {
    .tools { padding: 8px 12px; }
    .search { max-width: none; }
    .transport { width: 100%; gap: 8px; }
    .preview { margin-left: auto; }
  }
  @container samples (width < 680px) {
    .columns, .regions { --inset: 6px; }
    .columns { grid-template-columns: var(--controls) minmax(95px, 1.3fr) minmax(62px, 1fr) 45px 32px 26px 100px; }
    .channel, .compact-format { display: none; }
    .compact-channel { display: block; }
    .number { font-size: 10.5px; }
  }
  @container samples (width < 365px) {
    .loop-label { display: none; }
    .tools { padding-inline: 6px; }
    .search { flex-basis: 90px; min-width: 80px; }
  }
  @container samples (width < 495px) {
    .columns, .regions { --controls: 55px; --column-gap: 4px; }
    .columns { grid-template-columns: var(--controls) minmax(65px, 1fr) 30px 22px 95px; row-gap: 4px; padding-block: 4px; }
    .labels .length, .labels .wave, .match-label { display: none; }
    .length { grid-area: 2 / 1 / 3 / 2; text-align: center; }
    .wave { grid-area: 2 / 2 / 3 / -1; }
    .controls { margin-left: -2px; }
    .check { width: 14px; height: 14px; }
    .grip { width: 15px; }
    .transport { gap: 3px; }
    .compare button:has(kbd) { max-width: 62%; }
    .actions button { width: 24px; }
  }
</style>
