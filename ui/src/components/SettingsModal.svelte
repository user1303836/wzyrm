<script lang="ts">
  import type { APIToken, ServerInfo, StatusResponse } from '../lib/types';
  import type { ThemeMode } from '../lib/theme';
  import {
    comboFromKeyboardEvent,
    defaultHotkeyMap,
    findHotkeyConflict,
    formatComboDisplay,
    HOTKEY_DEFS,
    type HotkeyActionDef,
    type HotkeyActionId,
    type HotkeyMap
  } from '../lib/hotkeys';
  import { createToken, getEffectiveHubUrl, listTokens, revokeToken } from '../lib/api';
  import { detectDefaultDevice, formatBytes } from '../lib/format';
  import Icon, { type IconName } from './Icon.svelte';

  export type SettingsTab = 'general' | 'connection' | 'hotkeys' | 'tokens';

  let {
    open,
    initialTab = 'general',
    themeMode,
    autoDownloadXMedia,
    hotkeys,
    serverInfo,
    status,
    wsConnected,
    onClose,
    onChangeTheme,
    onToggleAutoDownloadXMedia,
    onUpdateHotkeys,
    onOpenSetup
  }: {
    open: boolean;
    initialTab?: SettingsTab;
    themeMode: ThemeMode;
    autoDownloadXMedia: boolean;
    hotkeys: HotkeyMap;
    serverInfo: ServerInfo | null;
    status: StatusResponse | null;
    wsConnected: boolean;
    onClose: () => void;
    onChangeTheme: (mode: ThemeMode) => void;
    onToggleAutoDownloadXMedia: (enabled: boolean) => void;
    onUpdateHotkeys: (next: HotkeyMap) => void;
    onOpenSetup: () => void;
  } = $props();

  let activeTab = $state<SettingsTab>('general');
  let deviceName = $state(detectDefaultDevice());
  let tokens = $state<APIToken[]>([]);
  let newTokName = $state('');
  let newTokScopes = $state('channels:read,search:read,attachments:read,items:write:*');
  let revealedToken = $state<string | null>(null);
  let savedMsg = $state(false);
  let copiedUrl = $state(false);
  let copiedToken = $state(false);

  // Hotkey recorder state
  let recordingAction = $state<HotkeyActionId | null>(null);
  let pendingConflict = $state<{
    action: HotkeyActionId;
    combo: string;
    conflictWith: HotkeyActionDef;
  } | null>(null);

  const tabs: { id: SettingsTab; label: string; icon: IconName }[] = [
    { id: 'general', label: 'General', icon: 'settings' },
    { id: 'connection', label: 'Connection', icon: 'globe' },
    { id: 'hotkeys', label: 'Hotkeys', icon: 'keyboard' },
    { id: 'tokens', label: 'Tokens & Agents', icon: 'key' }
  ];

  const themeOptions: { id: ThemeMode; label: string; icon: IconName }[] = [
    { id: 'light', label: 'Light', icon: 'sun' },
    { id: 'dark', label: 'Dark', icon: 'moon' },
    { id: 'system', label: 'System', icon: 'monitor' }
  ];

  const hotkeyGroups = $derived.by(() => {
    const categories: ('Navigation' | 'Workspace' | 'General')[] = ['Navigation', 'Workspace', 'General'];
    return categories.map((cat) => ({
      cat,
      items: HOTKEY_DEFS.filter((d) => d.category === cat)
    }));
  });

  const ytdlpDetected = $derived(
    status?.hub?.ytdlp_enabled ?? serverInfo?.ytdlp_enabled ?? null
  );

  const remoteShareUrl = $derived.by(() => {
    if (status?.tailscale?.serve_url) return status.tailscale.serve_url;
    if (status?.tailscale?.dns_name) {
      const clean = status.tailscale.dns_name.replace(/\.$/, '');
      return `https://${clean}`;
    }
    return null;
  });

  $effect(() => {
    if (open) {
      activeTab = initialTab;
      deviceName = detectDefaultDevice();
      revealedToken = null;
      recordingAction = null;
      pendingConflict = null;
      listTokens()
        .then((t) => (tokens = t))
        .catch(() => {});
    }
  });

  function saveDevice() {
    localStorage.setItem('wzyrm_device', deviceName.trim() || 'web');
    savedMsg = true;
    setTimeout(() => (savedMsg = false), 1400);
  }

  async function copyText(text: string, which: 'url' | 'token') {
    try {
      await navigator.clipboard.writeText(text);
      if (which === 'url') {
        copiedUrl = true;
        setTimeout(() => (copiedUrl = false), 1400);
      } else {
        copiedToken = true;
        setTimeout(() => (copiedToken = false), 1400);
      }
    } catch {}
  }

  async function handleCreateToken(e: SubmitEvent) {
    e.preventDefault();
    if (!newTokName.trim()) return;
    const scopes = newTokScopes
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    const res = await createToken(newTokName.trim(), scopes);
    revealedToken = res.token;
    newTokName = '';
    tokens = await listTokens();
  }

  async function handleRevoke(id: string) {
    await revokeToken(id);
    tokens = await listTokens();
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (!open || !recordingAction) return;
    e.preventDefault();
    e.stopPropagation();

    if (e.key === 'Escape' && recordingAction !== 'escape') {
      recordingAction = null;
      pendingConflict = null;
      return;
    }

    const combo = comboFromKeyboardEvent(e);
    if (!combo) return;

    const conflict = findHotkeyConflict(hotkeys, recordingAction, combo);
    if (conflict) {
      pendingConflict = {
        action: recordingAction,
        combo,
        conflictWith: conflict
      };
      recordingAction = null;
      return;
    }

    const next: HotkeyMap = { ...hotkeys, [recordingAction]: combo };
    onUpdateHotkeys(next);
    recordingAction = null;
    pendingConflict = null;
  }

  function applyConflictReplace() {
    if (!pendingConflict) return;
    const { action, combo, conflictWith } = pendingConflict;
    const next: HotkeyMap = {
      ...hotkeys,
      [action]: combo,
      [conflictWith.id]: ''
    };
    onUpdateHotkeys(next);
    pendingConflict = null;
  }

  function resetHotkeys() {
    recordingAction = null;
    pendingConflict = null;
    onUpdateHotkeys(defaultHotkeyMap());
  }
</script>

<svelte:window onkeydown={handleWindowKeydown} />

{#if open}
  <div
    class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-4"
    role="dialog"
    aria-modal="true"
    aria-label="Settings"
  >
    <button type="button" aria-label="Close" onclick={onClose} class="fixed inset-0 cursor-default"></button>

    <div
      class="relative z-10 w-full max-w-[580px] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden flex flex-col max-h-[84vh] animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <!-- Header -->
      <div class="h-12 px-4 border-b border-[var(--border-hairline)] flex items-center justify-between shrink-0">
        <span class="text-[14.5px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)]">Settings</span>
        <button
          type="button"
          onclick={onClose}
          class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
          aria-label="Close settings"
        >
          <Icon name="x" size={15} />
        </button>
      </div>

      <!-- Horizontal Tabs -->
      <div class="px-4 pt-2 border-b border-[var(--border-hairline)] flex items-center gap-1 overflow-x-auto shrink-0">
        {#each tabs as tab}
          <button
            type="button"
            onclick={() => {
              activeTab = tab.id;
              recordingAction = null;
              pendingConflict = null;
            }}
            class={`px-2.5 py-2 text-[12.5px] flex items-center gap-1.5 border-b-2 -mb-px transition whitespace-nowrap cursor-pointer ${
              activeTab === tab.id
                ? 'border-[var(--ink-primary)] text-[var(--ink-primary)] font-medium'
                : 'border-transparent text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
            }`}
          >
            <Icon name={tab.icon} size={13} />
            <span>{tab.label}</span>
          </button>
        {/each}
      </div>

      <!-- Tab Content -->
      <div class="p-4 overflow-y-auto flex-1 text-xs space-y-5">
        {#if activeTab === 'general'}
          <!-- Appearance -->
          <div class="space-y-2">
            <div>
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Appearance</div>
              <p class="text-[11.5px] text-[var(--ink-muted)] mt-0.5">
                Light theme is the default; synced across your devices.
              </p>
            </div>
            <div class="inline-flex items-center p-0.5 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)]">
              {#each themeOptions as opt}
                <button
                  type="button"
                  onclick={() => onChangeTheme(opt.id)}
                  class={`px-3 py-1.5 rounded-md text-xs flex items-center gap-1.5 transition cursor-pointer ${
                    themeMode === opt.id
                      ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium border border-[var(--border-hairline)]'
                      : 'text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] border border-transparent'
                  }`}
                >
                  <Icon name={opt.icon} size={13} />
                  <span>{opt.label}</span>
                </button>
              {/each}
            </div>
          </div>

          <!-- Media: Auto-download X / Twitter media -->
          <div class="pt-4 border-t border-[var(--border-hairline)] space-y-2">
            <div class="flex items-start justify-between gap-4">
              <div class="space-y-0.5">
                <div class="text-[12.5px] font-medium text-[var(--ink-primary)] flex items-center gap-2">
                  <span>Auto-download X / Twitter media</span>
                  {#if ytdlpDetected === true}
                    <span class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--status-ok-soft)] text-[var(--status-ok)]">
                      yt-dlp ready
                    </span>
                  {:else if ytdlpDetected === false}
                    <span class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)]">
                      yt-dlp not found
                    </span>
                  {/if}
                </div>
                <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed">
                  Automatically save videos and photos from X/Twitter links directly as native attachments (uses <span class="font-mono-meta">yt-dlp</span> when installed on your hub). Turn off to keep standard link embeds.
                </p>
              </div>

              <button
                type="button"
                role="switch"
                aria-checked={autoDownloadXMedia}
                aria-label="Auto-download X / Twitter media"
                onclick={() => onToggleAutoDownloadXMedia(!autoDownloadXMedia)}
                class={`relative w-9 h-5 rounded-full transition shrink-0 mt-0.5 cursor-pointer ${
                  autoDownloadXMedia ? 'bg-[var(--accent)]' : 'bg-[var(--border-strong)]'
                }`}
              >
                <span
                  class={`block w-4 h-4 rounded-full bg-white transition-transform ${
                    autoDownloadXMedia ? 'translate-x-[18px]' : 'translate-x-[2px]'
                  }`}
                ></span>
              </button>
            </div>
          </div>

          <!-- Device Label -->
          <div class="pt-4 border-t border-[var(--border-hairline)] space-y-2">
            <div>
              <label for="device-name" class="block text-[12.5px] font-medium text-[var(--ink-primary)]">
                Device Label
              </label>
              <p class="text-[11.5px] text-[var(--ink-muted)] mt-0.5">
                Quiet label stamped on items dropped from this device (e.g. mac-mini, mbp, s25).
              </p>
            </div>
            <div class="flex gap-2 max-w-sm">
              <input
                id="device-name"
                bind:value={deviceName}
                placeholder="e.g. mac-mini, s25, win-pc"
                class="flex-1 px-2.5 py-1.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
              />
              <button
                type="button"
                onclick={saveDevice}
                class="px-3 py-1.5 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] font-medium transition cursor-pointer"
              >
                {savedMsg ? 'Saved' : 'Save'}
              </button>
            </div>
          </div>
        {:else if activeTab === 'connection'}
          <!-- Hub Connection Summary -->
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/60 p-3.5 space-y-3">
            <div class="flex items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <span
                  class={`w-2 h-2 rounded-full ${wsConnected ? 'bg-[var(--status-ok)]' : 'bg-[var(--status-warn)]'}`}
                ></span>
                <span class="text-[12.5px] font-medium text-[var(--ink-primary)]">
                  {wsConnected ? 'Connected to Hub' : 'Hub Disconnected'}
                </span>
              </div>
              <button
                type="button"
                onclick={() => {
                  onClose();
                  onOpenSetup();
                }}
                class="px-2.5 py-1 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-xs font-medium text-[var(--ink-primary)] transition cursor-pointer"
              >
                Setup &amp; Switch Hub
              </button>
            </div>

            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2 font-mono-meta text-[11px]">
              <div class="px-2.5 py-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-hairline)]">
                <div class="text-[10px] text-[var(--ink-muted)] mb-0.5">Hub Address</div>
                <div class="text-[var(--ink-primary)] truncate">{getEffectiveHubUrl()}</div>
              </div>
              <div class="px-2.5 py-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-hairline)]">
                <div class="text-[10px] text-[var(--ink-muted)] mb-0.5">Tailscale</div>
                <div class="text-[var(--ink-primary)] truncate">
                  {#if status?.tailscale?.serve_active}
                    Serving · {status.tailscale.dns_name || 'active'}
                  {:else if status?.tailscale?.connected}
                    Connected · {status.tailscale.dns_name || 'ready'}
                  {:else if status?.tailscale?.installed}
                    Installed (not connected)
                  {:else}
                    Local only
                  {/if}
                </div>
              </div>
            </div>
          </div>

          <!-- Phone / Remote URL copy card -->
          {#if remoteShareUrl}
            <div class="rounded-lg border border-[var(--border-subtle)] p-3.5 space-y-2">
              <div class="flex items-center gap-1.5 text-[12.5px] font-medium text-[var(--ink-primary)]">
                <Icon name="smartphone" size={14} class="text-[var(--ink-secondary)]" />
                <span>Open on Your Phone or Laptop</span>
              </div>
              <p class="text-[11.5px] text-[var(--ink-muted)]">
                Open this private Tailscale address on any device signed into your Tailscale account.
              </p>
              <div class="flex items-center gap-2">
                <code class="flex-1 px-2.5 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] font-mono-meta text-[11.5px] text-[var(--ink-primary)] truncate select-all">
                  {remoteShareUrl}
                </code>
                <button
                  type="button"
                  onclick={() => copyText(remoteShareUrl!, 'url')}
                  class="px-2.5 py-1.5 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] font-medium text-xs inline-flex items-center gap-1.5 cursor-pointer shrink-0"
                >
                  <Icon name={copiedUrl ? 'check' : 'copy'} size={12} />
                  <span>{copiedUrl ? 'Copied' : 'Copy'}</span>
                </button>
              </div>
            </div>
          {/if}

          <!-- Storage summary -->
          {#if status?.storage}
            <div class="rounded-lg border border-[var(--border-subtle)] p-3.5 space-y-2">
              <div class="flex items-center gap-1.5 text-[12.5px] font-medium text-[var(--ink-primary)]">
                <Icon name="hard-drive" size={14} class="text-[var(--ink-secondary)]" />
                <span>Storage</span>
              </div>
              <div class="grid grid-cols-2 gap-2 font-mono-meta text-[11px] text-[var(--ink-secondary)]">
                <div>Backend: <span class="text-[var(--ink-primary)]">{status.storage.backend}</span></div>
                <div>Used: <span class="text-[var(--ink-primary)]">{formatBytes(status.storage.total_bytes)}</span></div>
                <div>Blobs: <span class="text-[var(--ink-primary)]">{status.storage.total_blobs}</span></div>
                <div>CoW clone: <span class="text-[var(--ink-primary)]">{status.storage.cow_enabled ? 'enabled' : 'off'}</span></div>
              </div>
            </div>
          {/if}
        {:else if activeTab === 'hotkeys'}
          <div class="flex items-center justify-between gap-2">
            <div>
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Keyboard Shortcuts</div>
              <p class="text-[11.5px] text-[var(--ink-muted)] mt-0.5">
                Click any shortcut to rebind it. Changes sync automatically.
              </p>
            </div>
            <button
              type="button"
              onclick={resetHotkeys}
              class="px-2.5 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer shrink-0"
            >
              Reset defaults
            </button>
          </div>

          {#if pendingConflict}
            <div class="p-3 rounded-lg bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/35 flex items-center justify-between gap-3">
              <div class="text-[11.5px] text-[var(--ink-primary)]">
                <kbd class="font-mono-meta px-1.5 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-subtle)] mr-1">
                  {formatComboDisplay(pendingConflict.combo)}
                </kbd>
                is already bound to <strong>{pendingConflict.conflictWith.label}</strong>.
              </div>
              <div class="flex items-center gap-1.5 shrink-0">
                <button
                  type="button"
                  onclick={() => (pendingConflict = null)}
                  class="px-2 py-1 rounded-md text-[11px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  onclick={applyConflictReplace}
                  class="px-2.5 py-1 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] text-[11px] font-medium cursor-pointer"
                >
                  Reassign
                </button>
              </div>
            </div>
          {/if}

          <div class="space-y-4">
            {#each hotkeyGroups as group}
              <div class="space-y-1">
                <div class="text-[11px] font-medium text-[var(--ink-muted)] pb-1 border-b border-[var(--border-hairline)]">
                  {group.cat}
                </div>
                {#each group.items as def (def.id)}
                  {@const isRecording = recordingAction === def.id}
                  {@const combo = hotkeys[def.id]}
                  <div class="py-1.5 flex items-center justify-between gap-3">
                    <div class="min-w-0">
                      <div class="text-[12.5px] text-[var(--ink-primary)]">{def.label}</div>
                      <div class="text-[11px] text-[var(--ink-muted)] truncate">{def.description}</div>
                    </div>
                    <button
                      type="button"
                      onclick={() => {
                        pendingConflict = null;
                        recordingAction = isRecording ? null : def.id;
                      }}
                      class={`min-w-[84px] px-2.5 py-1 rounded-md font-mono-meta text-[11px] font-medium border text-center transition cursor-pointer shrink-0 ${
                        isRecording
                          ? 'bg-[var(--accent-soft)] border-[var(--accent)] text-[var(--accent)]'
                          : 'bg-[var(--bg-subtle)] border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[var(--ink-primary)]'
                      }`}
                      title="Click then press a new key combination"
                    >
                      {#if isRecording}
                        Press keys...
                      {:else if combo}
                        {formatComboDisplay(combo)}
                      {:else}
                        Unbound
                      {/if}
                    </button>
                  </div>
                {/each}
              </div>
            {/each}
          </div>
        {:else if activeTab === 'tokens'}
          {#if serverInfo || status?.hub}
            <div class="rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] p-3 grid grid-cols-2 sm:grid-cols-3 gap-2 font-mono-meta text-[11px]">
              <div><span class="text-[var(--ink-muted)]">version:</span> {status?.hub?.version || serverInfo?.version}</div>
              <div><span class="text-[var(--ink-muted)]">storage:</span> {status?.storage?.backend || serverInfo?.storage_backend}</div>
              <div><span class="text-[var(--ink-muted)]">ffmpeg:</span> {(status?.hub?.ffmpeg_enabled ?? serverInfo?.ffmpeg_enabled) ? 'ready' : 'off'}</div>
              <div><span class="text-[var(--ink-muted)]">yt-dlp:</span> {ytdlpDetected === true ? 'ready' : ytdlpDetected === false ? 'off' : 'n/a'}</div>
              {#if status?.hub}
                <div><span class="text-[var(--ink-muted)]">items:</span> {status.hub.item_count}</div>
                <div><span class="text-[var(--ink-muted)]">pinned:</span> {status.hub.pinned_count}</div>
              {/if}
            </div>
          {/if}

          <div class="space-y-3">
            <div>
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Scoped API Tokens</div>
              <p class="text-[11.5px] text-[var(--ink-muted)] mt-0.5">
                Mint least-privilege tokens for the CLI, Hermes, MCP servers, or scripts.
              </p>
            </div>

            <form onsubmit={handleCreateToken} class="space-y-2">
              <input
                bind:value={newTokName}
                placeholder="Token name (e.g. hermes, laptop-cli)"
                required
                class="w-full px-2.5 py-1.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
              />
              <input
                bind:value={newTokScopes}
                placeholder="Scopes (comma-separated)"
                class="w-full font-mono-meta px-2.5 py-1.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-[11px] text-[var(--ink-secondary)] outline-none focus:border-[var(--accent-border)]"
              />
              <button
                type="submit"
                class="px-3 py-1.5 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] font-medium transition cursor-pointer"
              >
                Mint Token
              </button>
            </form>

            {#if revealedToken}
              <div class="p-3 rounded-lg bg-[var(--status-ok-soft)] border border-[var(--status-ok)]/30 space-y-1.5">
                <div class="flex items-center justify-between gap-2">
                  <span class="text-[11.5px] text-[var(--status-ok)] font-medium">Copy now — shown once</span>
                  <button
                    type="button"
                    onclick={() => copyText(revealedToken!, 'token')}
                    class="text-[11px] px-2 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-[var(--ink-primary)] cursor-pointer"
                  >
                    {copiedToken ? 'Copied' : 'Copy'}
                  </button>
                </div>
                <div class="font-mono-meta text-[11px] break-all text-[var(--ink-primary)] select-all">
                  {revealedToken}
                </div>
              </div>
            {/if}

            {#if tokens.length > 0}
              <div class="space-y-1.5">
                {#each tokens as t (t.id)}
                  <div class="flex items-center justify-between gap-2 px-3 py-2 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)]">
                    <div class="min-w-0">
                      <div class="font-medium text-[var(--ink-primary)] flex items-center gap-2">
                        <span>{t.name}</span>
                        <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">{t.prefix}…</span>
                        {#if t.revoked_at}
                          <span class="text-[10px] text-[var(--status-danger)]">revoked</span>
                        {/if}
                      </div>
                      <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
                        {t.scopes.join(', ')}
                      </div>
                    </div>
                    {#if !t.revoked_at}
                      <button
                        type="button"
                        onclick={() => handleRevoke(t.id)}
                        class="text-[11px] px-2 py-0.5 rounded-md bg-[var(--status-danger-soft)] text-[var(--status-danger)] hover:opacity-85 cursor-pointer shrink-0"
                      >
                        Revoke
                      </button>
                    {/if}
                  </div>
                {/each}
              </div>
            {/if}
          </div>
        {/if}
      </div>
    </div>
  </div>
{/if}
