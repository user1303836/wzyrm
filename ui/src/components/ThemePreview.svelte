<script lang="ts">
  import Icon from './Icon.svelte';
  import { formatBytes } from '../lib/format';
  import { BUILTIN_THEMES, type CustomThemeMeta, type ThemeValidationResult } from '../lib/theme';

  let {
    slug,
    name,
    author,
    description,
    appearance = 'light',
    swatches = [],
    css,
    sizeBytes,
    validation,
    existingTheme = null,
    submitting = false,
    error = null,
    onKeep,
    onCancel
  }: {
    slug: string;
    name: string;
    author?: string;
    description?: string;
    appearance: 'light' | 'dark';
    swatches?: string[];
    css: string;
    sizeBytes: number;
    validation: ThemeValidationResult;
    existingTheme?: CustomThemeMeta | null;
    submitting?: boolean;
    error?: string | null;
    onKeep: (opts: { replace: boolean }) => Promise<void> | void;
    onCancel: () => void;
  } = $props();

  let confirmReplace = $state(false);

  $effect(() => {
    void slug;
    void css;
    void existingTheme?.id;
    confirmReplace = false;
  });

  const displaySwatches = $derived(
    swatches.length > 0
      ? swatches.slice(0, 4)
      : (BUILTIN_THEMES.find((t) => t.id === appearance) ?? BUILTIN_THEMES[0]).swatches
  );

  const canKeep = $derived(
    !submitting &&
      Boolean(slug) &&
      validation.valid &&
      validation.errors.length === 0 &&
      (!existingTheme || confirmReplace)
  );

  function escapeAttr(value: string): string {
    return value
      .replace(/&/g, '&amp;')
      .replace(/"/g, '&quot;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;');
  }

  // Build an isolated, script-free HTML document representing core wzyrm surfaces.
  const previewSrcdoc = $derived.by(() => {
    const safeSlug = escapeAttr(slug || 'preview');
    const safeApp = appearance === 'dark' ? 'dark' : 'light';
    const safeCss = css.replace(/<\/style/gi, '<\\/style');
    return `<!doctype html>
<html lang="en" data-theme="${safeApp}" data-custom-theme="${safeSlug}" class="${safeApp === 'dark' ? 'dark' : ''}">
<head>
<meta charset="utf-8" />
<style>
:where(:root), :where(:root[data-theme="light"]) {
  color-scheme: light;
  --font-sans: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif;
  --font-mono: ui-monospace, "SF Mono", "JetBrains Mono", Menlo, Consolas, monospace;
  --radius-control: 6px;
  --radius-card: 8px;
  --radius-overlay: 12px;
  --bg-frame: #f4f4f6;
  --bg-sidebar: #f6f6f8;
  --bg-canvas: #ffffff;
  --bg-subtle: #f2f2f5;
  --bg-hover: #ececf0;
  --bg-selected: #e6e6ec;
  --bg-elevated: #ffffff;
  --border-hairline: #eaeaef;
  --border-subtle: #dfdfe6;
  --border-strong: #ccccd6;
  --ink-primary: #18181b;
  --ink-secondary: #52525b;
  --ink-muted: #666670;
  --ink-faint: #a1a1aa;
  --syntax-keyword: #743c86;
  --syntax-name: #22549a;
  --syntax-string: #23634c;
  --syntax-comment: #60606c;
  --action-primary-bg: #1f1f23;
  --action-primary-hover: #2e2e34;
  --action-primary-ink: #ffffff;
  --accent: #2b4bf2;
  --accent-hover: #203cd4;
  --accent-fg: #ffffff;
  --accent-soft: rgba(43, 75, 242, 0.09);
  --accent-soft-hover: rgba(43, 75, 242, 0.15);
  --accent-border: rgba(43, 75, 242, 0.32);
  --status-ok: #15803d;
  --status-ok-soft: rgba(21, 128, 61, 0.1);
  --status-ok-ink: color-mix(in srgb, var(--status-ok) 70%, var(--ink-primary));
  --status-warn: #b45309;
  --status-warn-soft: rgba(180, 83, 9, 0.11);
  --status-warn-ink: color-mix(in srgb, var(--status-warn) 70%, var(--ink-primary));
  --status-danger: #c32121;
  --status-danger-soft: rgba(220, 38, 38, 0.1);
  --status-danger-ink: color-mix(in srgb, var(--status-danger) 70%, var(--ink-primary));
  --wave-idle: #d4d4dc;
  --wave-played: #1f1f23;
  --tint-sage-bg: rgba(42, 125, 72, 0.08);
  --tint-sage-ink: #22663a;
  --tint-amber-bg: rgba(180, 114, 16, 0.085);
  --tint-amber-ink: #8f5306;
}
:where(:root[data-theme="dark"]) {
  color-scheme: dark;
  --bg-frame: #0f1013;
  --bg-sidebar: #121317;
  --bg-canvas: #16181d;
  --bg-subtle: #1c1f26;
  --bg-hover: #22252e;
  --bg-selected: #282c37;
  --bg-elevated: #1d2028;
  --border-hairline: rgba(255, 255, 255, 0.065);
  --border-subtle: rgba(255, 255, 255, 0.1);
  --border-strong: rgba(255, 255, 255, 0.18);
  --ink-primary: #eceef2;
  --ink-secondary: #a5abb9;
  --ink-muted: #8c93a4;
  --ink-faint: #565c6b;
  --syntax-keyword: #c2aff6;
  --syntax-name: #9bbff3;
  --syntax-string: #96d2b4;
  --syntax-comment: #979eaf;
  --action-primary-bg: #eceef2;
  --action-primary-hover: #d8dce4;
  --action-primary-ink: #121317;
  --accent: #8ea3ff;
  --accent-hover: #a7b8ff;
  --accent-fg: #0f1013;
  --accent-soft: rgba(142, 163, 255, 0.16);
  --accent-soft-hover: rgba(142, 163, 255, 0.24);
  --accent-border: rgba(142, 163, 255, 0.42);
  --status-ok: #34d399;
  --status-ok-soft: rgba(52, 211, 153, 0.14);
  --status-warn: #f59e0b;
  --status-warn-soft: rgba(245, 158, 11, 0.14);
  --status-danger: #f87171;
  --status-danger-soft: rgba(248, 113, 113, 0.14);
  --wave-idle: rgba(255, 255, 255, 0.22);
  --wave-played: #eceef2;
  --tint-sage-bg: rgba(108, 201, 138, 0.09);
  --tint-sage-ink: #72cf90;
  --tint-amber-bg: rgba(229, 168, 75, 0.095);
  --tint-amber-ink: #e5ad54;
}
* { box-sizing: border-box; }
html, body {
  margin: 0;
  padding: 0;
  height: 100%;
  background: var(--bg-canvas);
  color: var(--ink-primary);
  font-family: var(--font-sans);
  font-size: 11px;
  line-height: 1.4;
  overflow: hidden;
}
.shell { display: flex; flex-direction: column; height: 100%; background: var(--bg-canvas); }
.main { flex: 1; min-height: 0; display: flex; }
.rail {
  width: 132px;
  flex-shrink: 0;
  background: var(--bg-sidebar);
  border-right: 1px solid var(--border-hairline);
  padding: 8px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.brand { font-size: 11.5px; font-weight: 600; letter-spacing: -0.015em; color: var(--ink-primary); padding: 0 2px; }
.lenses { display: grid; grid-template-columns: 1fr 1fr; gap: 4px; }
.lens {
  padding: 4px 6px;
  border-radius: var(--radius-control);
  border: 1px solid var(--border-hairline);
  background: var(--bg-canvas);
  color: var(--ink-secondary);
  font-size: 10px;
  font-weight: 500;
}
.lens[aria-current="page"] {
  border-color: var(--accent-border);
  background: var(--accent-soft);
  color: var(--accent);
}
.lens.wide { grid-column: 1 / -1; display: flex; justify-content: space-between; }
.group-label { font-size: 9.5px; color: var(--ink-muted); padding: 2px 4px 0; }
.ch {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 3px 6px;
  border-radius: var(--radius-control);
  color: var(--ink-secondary);
  font-size: 10.5px;
}
.ch.active { background: var(--bg-selected); color: var(--ink-primary); font-weight: 500; }
.ch[data-row-tint="sage"] { background: var(--tint-sage-bg); color: var(--tint-sage-ink); }
.ch[data-row-tint="amber"] { background: var(--tint-amber-bg); color: var(--tint-amber-ink); }
.mono { font-family: var(--font-mono); font-variant-numeric: tabular-nums; font-size: 9.5px; }
.content { flex: 1; min-width: 0; display: flex; flex-direction: column; background: var(--bg-canvas); }
.header {
  height: 30px;
  padding: 0 10px;
  border-bottom: 1px solid var(--border-hairline);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.header-title { font-size: 11.5px; font-weight: 600; color: var(--ink-primary); }
.tabs { display: flex; gap: 3px; }
.tab {
  padding: 2px 6px;
  border-radius: var(--radius-control);
  font-size: 10px;
  color: var(--ink-muted);
}
.tab.active { background: var(--bg-selected); color: var(--ink-primary); font-weight: 500; }
.feed { flex: 1; min-height: 0; padding: 8px 10px; display: flex; flex-direction: column; gap: 7px; overflow: hidden; }
.card {
  padding: 6px 8px;
  border-radius: var(--radius-card);
  border-left: 2px solid var(--accent);
  background: var(--bg-canvas);
}
.meta { display: flex; align-items: center; gap: 6px; color: var(--ink-muted); font-size: 9.5px; margin-bottom: 2px; }
.body-text { color: var(--ink-primary); font-size: 11px; margin-bottom: 5px; }
.code {
  padding: 4px 6px;
  border-radius: var(--radius-control);
  background: var(--bg-subtle);
  border: 1px solid var(--border-hairline);
  font-family: var(--font-mono);
  font-size: 9.5px;
  color: var(--ink-primary);
  margin-bottom: 5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.kw { color: var(--syntax-keyword); }
.fn { color: var(--syntax-name); }
.str { color: var(--syntax-string); }
.pills { display: flex; gap: 4px; flex-wrap: wrap; }
.pill { padding: 1px 5px; border-radius: 4px; font-size: 9.5px; font-weight: 500; }
.pill-tag { background: var(--bg-subtle); color: var(--ink-secondary); border: 1px solid var(--border-subtle); }
.pill-ok { background: var(--status-ok-soft); color: var(--status-ok-ink); }
.pill-warn { background: var(--status-warn-soft); color: var(--status-warn-ink); }
.pill-danger { background: var(--status-danger-soft); color: var(--status-danger-ink); }
.audio {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 5px 8px;
  border-radius: var(--radius-card);
  background: var(--bg-subtle);
  border: 1px solid var(--border-subtle);
}
.play {
  width: 20px;
  height: 20px;
  border-radius: 9999px;
  background: var(--action-primary-bg);
  color: var(--action-primary-ink);
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.waves { flex: 1; display: flex; align-items: center; gap: 2px; height: 16px; }
.bar { width: 3px; border-radius: 1px; background: var(--wzyrm-wave-rest, var(--wave-rest, var(--wave-idle))); }
.bar.played { background: var(--wave-played); }
.composer-wrap { padding: 0 10px 7px; }
.composer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 5px 7px;
  border-radius: var(--wzyrm-composer-radius, var(--radius-overlay));
  border: 1px solid var(--border-subtle);
  background: var(--bg-elevated);
}
.placeholder { color: var(--ink-muted); font-size: 10.5px; }
.save-btn {
  padding: 2px 8px;
  border-radius: var(--radius-control);
  background: var(--action-primary-bg);
  color: var(--action-primary-ink);
  font-size: 10px;
  font-weight: 500;
}
.status {
  height: 21px;
  padding: 0 10px;
  background: var(--bg-frame);
  border-top: 1px solid var(--border-hairline);
  display: flex;
  align-items: center;
  justify-content: space-between;
  color: var(--ink-muted);
  font-size: 9.5px;
}
.dot { display: inline-block; width: 6px; height: 6px; border-radius: 9999px; background: var(--status-ok); margin-right: 4px; }
</style>
<style id="wzyrm-custom-theme">${safeCss}</style>
</head>
<body>
  <div class="shell">
    <div class="main">
      <aside class="rail" data-wzyrm-part="rail">
        <div class="brand">wzyrm</div>
        <div class="lenses" data-wzyrm-part="lenses">
          <div class="lens wide" data-lens="everything" aria-current="page"><span>Everything</span><span class="mono">42</span></div>
          <div class="lens" data-lens="media">Media</div>
          <div class="lens" data-lens="audio">Audio</div>
        </div>
        <div class="group-label">Channels</div>
        <div class="ch active"><span># design</span><span class="mono">12</span></div>
        <div class="ch" data-row-tint="sage"><span># notes</span><span class="mono">8</span></div>
        <div class="ch" data-row-tint="amber"><span># loops</span><span class="mono">5</span></div>
      </aside>
      <div class="content">
        <header class="header" data-wzyrm-part="header">
          <span class="header-title"># design</span>
          <div class="tabs">
            <span class="tab active">Stream</span>
            <span class="tab">Grid</span>
            <span class="tab">Map</span>
          </div>
        </header>
        <main class="feed" data-wzyrm-part="feed">
          <article class="card" data-wzyrm-part="card">
            <div class="meta"><span>Pinned</span><span class="mono">2m ago</span></div>
            <div class="body-text">Check contrast on muted labels and active channel rows.</div>
            <div class="code" data-wzyrm-part="code-block"><span class="kw">const</span> <span class="fn">theme</span> = <span class="str">"${safeSlug}"</span>;</div>
            <div class="pills">
              <span class="pill pill-tag">palette</span>
              <span class="pill pill-ok">Synced</span>
              <span class="pill pill-warn">Warning</span>
              <span class="pill pill-danger">Error</span>
            </div>
          </article>
          <div class="audio">
            <div class="play"><svg width="9" height="9" viewBox="0 0 24 24" fill="currentColor"><polygon points="6,4 20,12 6,20"/></svg></div>
            <div class="waves">
              <span class="bar played" style="height:6px"></span>
              <span class="bar played" style="height:13px"></span>
              <span class="bar played" style="height:10px"></span>
              <span class="bar played" style="height:15px"></span>
              <span class="bar played" style="height:8px"></span>
              <span class="bar" style="height:12px"></span>
              <span class="bar" style="height:16px"></span>
              <span class="bar" style="height:9px"></span>
              <span class="bar" style="height:11px"></span>
              <span class="bar" style="height:6px"></span>
            </div>
            <span class="mono" style="color:var(--ink-muted)">0:18</span>
          </div>
        </main>
        <div class="composer-wrap">
          <div class="composer" data-wzyrm-part="composer">
            <span class="placeholder">Drop anything...</span>
            <span class="save-btn">Save</span>
          </div>
        </div>
      </div>
    </div>
    <footer class="status" data-wzyrm-part="status-strip">
      <span><span class="dot"></span>Local hub</span>
      <span class="mono">142 MB</span>
    </footer>
  </div>
</body>
</html>`;
  });
</script>

<div
  class="rounded-lg border border-[var(--border-strong)] bg-[var(--bg-subtle)]/70 p-3 space-y-2.5"
  data-wzyrm-theme-preview="true"
>
  <div class="flex items-start justify-between gap-2 flex-wrap">
    <div class="flex items-start gap-2 min-w-0">
      <div class="flex items-center -space-x-1 pt-0.5 shrink-0">
        {#each displaySwatches as sw}
          <span class="w-3.5 h-3.5 rounded-full border swatch" style={`background:${sw};`}></span>
        {/each}
      </div>
      <div class="min-w-0">
        <div class="flex items-center gap-1.5 flex-wrap">
          <span class="text-[12px] font-medium text-[var(--ink-primary)] truncate">{name || slug || 'Untitled theme'}</span>
          {#if slug}
            <code class="px-1.5 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-[10px] font-mono-meta text-[var(--ink-secondary)]">
              custom:{slug}
            </code>
          {/if}
        </div>
        <div class="text-[10.5px] text-[var(--ink-muted)] truncate mt-0.5">
          {author ? `${author} · ` : ''}{appearance} · {formatBytes(sizeBytes)}
          {#if validation.source === 'client'} · local check{/if}
        </div>
        {#if description}
          <div class="text-[11px] text-[var(--ink-secondary)] mt-0.5">{description}</div>
        {/if}
      </div>
    </div>

    <span
      class={`px-2 py-0.5 rounded-sm text-[10.5px] font-medium shrink-0 ${
        validation.errors.length > 0
          ? 'bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)]'
          : validation.warnings.length > 0
            ? 'bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)]'
            : 'bg-[var(--status-ok-soft)] text-[var(--status-ok-ink)]'
      }`}
    >
      {#if validation.errors.length > 0}
        {validation.errors.length} {validation.errors.length === 1 ? 'error' : 'errors'}
      {:else if validation.warnings.length > 0}
        {validation.warnings.length} {validation.warnings.length === 1 ? 'warning' : 'warnings'}
      {:else}
        Ready to install
      {/if}
    </span>
  </div>

  <div class="rounded-md border border-[var(--border-subtle)] overflow-hidden bg-[var(--bg-canvas)]">
    <iframe
      title={`Sandboxed preview of ${name || slug || 'custom theme'}`}
      sandbox=""
      srcdoc={previewSrcdoc}
      class="w-full h-[212px] block border-0"
    ></iframe>
  </div>

  <div class="text-[10.5px] text-[var(--ink-muted)]">
    Sandboxed preview only — scripts are disabled and nothing is saved to your hub until you click Keep.
  </div>

  {#if validation.errors.length > 0}
    <div
      role="alert"
      class="p-2 rounded-md bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)] text-[11px] space-y-1"
    >
      <div class="font-medium">Fix these errors before installing:</div>
      <ul class="list-disc pl-4 space-y-0.5">
        {#each validation.errors as diag}
          <li>
            {#if diag.line}
              <span class="font-mono-meta">L{diag.line}{diag.column ? `:${diag.column}` : ''}</span> —
            {/if}
            {diag.message}
            {#if diag.suggestion}
              <span class="opacity-85"> ({diag.suggestion})</span>
            {/if}
          </li>
        {/each}
      </ul>
    </div>
  {/if}

  {#if validation.warnings.length > 0}
    <div
      role="status"
      class="p-2 rounded-md bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)] text-[11px] space-y-1"
    >
      <div class="font-medium">Warnings:</div>
      <ul class="list-disc pl-4 space-y-0.5">
        {#each validation.warnings as diag}
          <li>
            {#if diag.line}
              <span class="font-mono-meta">L{diag.line}{diag.column ? `:${diag.column}` : ''}</span> —
            {/if}
            {diag.message}
          </li>
        {/each}
      </ul>
    </div>
  {/if}

  {#if existingTheme}
    <div class="p-2 rounded-md bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)] text-[11px] space-y-1.5">
      <div>
        A theme named <strong>{existingTheme.name}</strong> (<code class="font-mono-meta">{existingTheme.id}</code>) is already installed.
      </div>
      <label class="inline-flex items-center gap-1.5 cursor-pointer font-medium">
        <input type="checkbox" bind:checked={confirmReplace} class="cursor-pointer" />
        <span>Replace existing "{existingTheme.id}" theme</span>
      </label>
    </div>
  {/if}

  {#if error}
    <div role="alert" class="p-2 rounded-md bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)] text-[11px]">
      {error}
    </div>
  {/if}

  <div class="flex items-center justify-end gap-2 pt-0.5">
    <button
      type="button"
      onclick={onCancel}
      disabled={submitting}
      class="px-2.5 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer disabled:opacity-50"
    >
      Cancel
    </button>
    <button
      type="button"
      disabled={!canKeep}
      onclick={() => void onKeep({ replace: Boolean(existingTheme) })}
      class="px-3 py-1 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium inline-flex items-center gap-1 cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed"
    >
      <Icon name="check" size={12} />
      <span>{submitting ? 'Saving...' : existingTheme ? 'Replace & Keep' : 'Keep'}</span>
    </button>
  </div>
</div>
