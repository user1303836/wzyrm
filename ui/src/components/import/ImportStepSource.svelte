<script lang="ts">
  import { type ImportMode } from '../../lib/discordImport';
  import type { DiscordImportState } from '../../lib/discordImportState.svelte';
  import { safeExternalLink } from '../../lib/externalLink';
  import { isTauri, openExternalUrl, pickFolder } from '../../lib/native';
  import Icon from '../Icon.svelte';
  import ProgressFill from '../ProgressFill.svelte';

  let {
    state: imp,
    onContinue
  }: {
    state: DiscordImportState;
    onContinue: () => void;
  } = $props();

  const DEV_PORTAL_URL = 'https://discord.com/developers/applications';
  const localDesktop = $derived(isTauri() && imp.localPathAllowed);

  let botToken = $state('');
  let userToken = $state('');
  let refreshToken = $state('');
  let showRefreshBot = $state(false);
  let showPrivateThreadNote = $state(false);
  let localPathInput = $state('');
  let mediaDirInput = $state('');
  let showLocalPathForm = $state(false);
  $effect(() => {
    if (!imp.localPathAllowed && showLocalPathForm) showLocalPathForm = false;
  });
  let dragOver = $state(false);
  let dragDepth = 0;
  let fileInput = $state<HTMLInputElement>();
  let folderInput = $state<HTMLInputElement>();

  function openLink(url: string) {
    if (!safeExternalLink(url)) return;
    void openExternalUrl(url).catch(() => {});
  }

  async function handleConnectBot(e?: Event) {
    e?.preventDefault();
    const ok = await imp.connectSession(botToken, 'api_bot');
    if (ok) botToken = '';
  }

  async function handleConnectUser(e?: Event) {
    e?.preventDefault();
    const ok = await imp.connectSession(userToken, 'api_user');
    if (ok) userToken = '';
  }

  async function handleConnectRefresh(e?: Event) {
    e?.preventDefault();
    const ok = await imp.connectRefreshBotToken(refreshToken);
    if (ok) refreshToken = '';
  }

  function handleFilesSelected(list: FileList | null) {
    if (!list || list.length === 0) return;
    void imp.ingestArchiveFiles(Array.from(list));
  }

  function handleDragEnter(e: DragEvent) {
    e.preventDefault();
    e.stopPropagation();
    dragDepth++;
    dragOver = true;
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
  }

  function handleDragOver(e: DragEvent) {
    e.preventDefault();
    e.stopPropagation();
    dragOver = true;
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
  }

  function handleDragLeave(e: DragEvent) {
    e.preventDefault();
    e.stopPropagation();
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0) dragOver = false;
  }

  function handleDrop(e: DragEvent) {
    e.preventDefault();
    e.stopPropagation();
    dragDepth = 0;
    dragOver = false;
    const files = e.dataTransfer?.files;
    if (files && files.length > 0) {
      void imp.ingestArchiveFiles(Array.from(files));
    }
  }

  async function handlePickLocalFolder() {
    const picked = await pickFolder('Select Discord export folder');
    if (picked) {
      localPathInput = picked;
      void imp.ingestLocalArchivePath(picked);
    }
  }

  function formatArchiveType(format: string): string {
    switch (format) {
      case 'dce_json':
        return 'DiscordChatExporter JSON';
      case 'discrub_zip':
        return 'Discrub ZIP';
      case 'discrub_json':
        return 'Discrub JSON';
      case 'discord_data_package':
      case 'discord_package':
        return 'Discord Data Package';
      case 'second_skin':
        return 'second-skin JSON';
      default:
        return format || 'Discord archive';
    }
  }

  function selectTab(next: ImportMode) {
    imp.selectMode(next);
  }
</script>

<div class="flex flex-col h-full min-h-0">
  <div class="flex-1 overflow-y-auto px-6 py-5 space-y-5">
    <!-- Source Mode Selector -->
    <div class="space-y-2">
      <div class="text-[12px] font-medium text-[var(--ink-secondary)]">Choose how to read from Discord</div>
      <div class="grid grid-cols-1 sm:grid-cols-3 gap-2" role="tablist" aria-label="Discord import mode">
        {#if imp.botModeEnabled}
          <button
            type="button"
            role="tab"
            aria-selected={imp.mode === 'api_bot'}
            onclick={() => selectTab('api_bot')}
            class={`text-left px-3.5 py-2.5 rounded-lg border transition-colors duration-100 cursor-pointer ${
              imp.mode === 'api_bot'
                ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:bg-[var(--bg-hover)]'
            }`}
          >
            <div class="flex items-center justify-between gap-2">
              <span class="inline-flex items-center gap-1.5 text-[12.5px] font-medium text-[var(--ink-primary)]">
                <Icon name="server" size={14} />
                <span>Connect Your Server</span>
              </span>
              <span class="px-1.5 py-px rounded-sm bg-[var(--status-ok-soft)] text-[var(--status-ok-ink)] font-mono-meta text-[9.5px]">
                Recommended
              </span>
            </div>
            <p class={`text-[11px] mt-1 leading-snug ${imp.mode === 'api_bot' ? 'text-[var(--ink-secondary)]' : 'text-[var(--ink-muted)]'}`}>
              Your own private Discord bot. Official API, fast search filters, zero account risk.
            </p>
          </button>
        {/if}

        {#if imp.archiveModeEnabled}
          <button
            type="button"
            role="tab"
            aria-selected={imp.mode === 'archive_json'}
            onclick={() => selectTab('archive_json')}
            class={`text-left px-3.5 py-2.5 rounded-lg border transition-colors duration-100 cursor-pointer ${
              imp.mode === 'archive_json'
                ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:bg-[var(--bg-hover)]'
            }`}
          >
            <div class="flex items-center justify-between gap-2">
              <span class="inline-flex items-center gap-1.5 text-[12.5px] font-medium text-[var(--ink-primary)]">
                <Icon name="archive" size={14} />
                <span>Import Archive File</span>
              </span>
              <span class="px-1.5 py-px rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-secondary)] font-mono-meta text-[9.5px]">
                Offline
              </span>
            </div>
            <p class={`text-[11px] mt-1 leading-snug ${imp.mode === 'archive_json' ? 'text-[var(--ink-secondary)]' : 'text-[var(--ink-muted)]'}`}>
              DiscordChatExporter JSON + media, Discrub ZIP/JSON, Discord Data Package, or second-skin. Includes DMs.
            </p>
          </button>
        {/if}

        {#if imp.userModeEnabled}
          <button
            type="button"
            role="tab"
            aria-selected={imp.mode === 'api_user'}
            onclick={() => selectTab('api_user')}
            class={`text-left px-3.5 py-2.5 rounded-lg border transition-colors duration-100 cursor-pointer ${
              imp.mode === 'api_user'
                ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:bg-[var(--bg-hover)]'
            }`}
          >
            <div class="flex items-center justify-between gap-2">
              <span class="inline-flex items-center gap-1.5 text-[12.5px] font-medium text-[var(--ink-primary)]">
                <Icon name="user" size={14} />
                <span>Direct Account Session</span>
              </span>
              <span class="px-1.5 py-px rounded-sm bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)] font-mono-meta text-[9.5px]">
                Caution
              </span>
            </div>
            <p class={`text-[11px] mt-1 leading-snug ${imp.mode === 'api_user' ? 'text-[var(--ink-secondary)]' : 'text-[var(--ink-muted)]'}`}>
              Live DMs, group chats, or servers you don&apos;t administer using a temporary token.
            </p>
          </button>
        {/if}
      </div>
    </div>

    <!-- MODE 1: Bring-Your-Own-Bot -->
    {#if imp.mode === 'api_bot'}
      <div class="space-y-4">
        {#if imp.session && imp.session.mode === 'api_bot'}
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/50 p-4 space-y-3">
            <div class="flex items-center justify-between gap-3">
              <div class="flex items-center gap-2.5 min-w-0">
                <span class="w-2 h-2 rounded-full bg-[var(--status-ok)] shrink-0"></span>
                <div class="min-w-0">
                  <div class="text-[13px] font-medium text-[var(--ink-primary)] truncate">
                    Connected as {imp.session.account.global_name || imp.session.account.username}
                    <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] ml-1">
                      @{imp.session.account.username}
                    </span>
                  </div>
                  <div class="text-[11px] text-[var(--ink-muted)]">
                    Token kept in memory only · Message Content Intent verified · {imp.guilds.length} {imp.guilds.length === 1 ? 'server' : 'servers'} accessible
                  </div>
                </div>
              </div>
              <button
                type="button"
                onclick={() => void imp.disconnectSession()}
                class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer shrink-0"
              >
                Disconnect
              </button>
            </div>

            {#if imp.session.invite_url}
              <div class="pt-3 border-t border-[var(--border-hairline)] space-y-2">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="text-[11.5px] text-[var(--ink-secondary)]">
                    {imp.guilds.length === 0
                      ? 'Add this bot to the Discord server you want to import from, then refresh servers.'
                      : 'Need to import from another server you own or manage?'}
                  </div>
                  <div class="flex items-center gap-2 shrink-0">
                    <button
                      type="button"
                      onclick={() => openLink(imp.session!.invite_url!)}
                      class="h-7 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer"
                    >
                      <span>Add bot to your server</span>
                      <Icon name="external-link" size={12} />
                    </button>
                    <button
                      type="button"
                      disabled={imp.sourcesLoading}
                      onclick={() => void imp.loadRootSources()}
                      class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] text-[var(--ink-primary)] inline-flex items-center gap-1 transition-colors duration-100 cursor-pointer disabled:opacity-50"
                    >
                      <Icon name="refresh" size={12} />
                      <span>{imp.sourcesLoading ? 'Checking…' : 'Refresh servers'}</span>
                    </button>
                  </div>
                </div>

                {#if imp.session.invite_url_private_threads}
                  <div>
                    <button
                      type="button"
                      aria-expanded={showPrivateThreadNote}
                      onclick={() => (showPrivateThreadNote = !showPrivateThreadNote)}
                      class="inline-flex items-center gap-1 text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
                    >
                      <Icon name={showPrivateThreadNote ? 'chevron-down' : 'chevron-right'} size={12} />
                      <span>Need private archived threads too?</span>
                    </button>
                    {#if showPrivateThreadNote}
                      <div class="mt-1.5 pl-4 text-[11px] text-[var(--ink-muted)] flex flex-wrap items-center gap-2">
                        <span>Discord requires the Manage Threads permission to list private archived threads.</span>
                        <button
                          type="button"
                          onclick={() => openLink(imp.session!.invite_url_private_threads!)}
                          class="text-[var(--accent)] hover:underline inline-flex items-center gap-1 cursor-pointer"
                        >
                          <span>Invite with private-thread access</span>
                          <Icon name="external-link" size={11} />
                        </button>
                      </div>
                    {/if}
                  </div>
                {/if}
              </div>
            {/if}
          </div>
        {:else}
          <!-- Crystal-clear 4-step Bring-Your-Own-Bot walkthrough -->
          <div class="rounded-lg border border-[var(--border-hairline)] bg-[var(--bg-subtle)]/40 p-4 space-y-3">
            <div class="flex items-center justify-between gap-2">
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">
                Quick 60-second private bot setup
              </div>
              <button
                type="button"
                onclick={() => openLink(DEV_PORTAL_URL)}
                class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium text-[var(--accent)] inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer shrink-0"
              >
                <span>Open Developer Portal</span>
                <Icon name="external-link" size={12} />
              </button>
            </div>

            <ol class="space-y-2 text-[12px] text-[var(--ink-secondary)] leading-relaxed">
              <li class="flex items-start gap-2.5">
                <span class="w-5 h-5 rounded-full bg-[var(--bg-canvas)] border border-[var(--border-subtle)] font-mono-meta text-[11px] font-medium text-[var(--ink-primary)] flex items-center justify-center shrink-0 mt-0.5">1</span>
                <span>
                  Open the <button type="button" onclick={() => openLink(DEV_PORTAL_URL)} class="text-[var(--accent)] hover:underline cursor-pointer">Discord Developer Portal</button>, click <strong class="font-medium text-[var(--ink-primary)]">New Application</strong>, and give it any name (for example, “My wzyrm Importer”).
                </span>
              </li>
              <li class="flex items-start gap-2.5">
                <span class="w-5 h-5 rounded-full bg-[var(--bg-canvas)] border border-[var(--border-subtle)] font-mono-meta text-[11px] font-medium text-[var(--ink-primary)] flex items-center justify-center shrink-0 mt-0.5">2</span>
                <span>
                  Click <strong class="font-medium text-[var(--ink-primary)]">Bot</strong> in the left sidebar, scroll down to turn ON <strong class="font-medium text-[var(--ink-primary)]">Message Content Intent</strong>, and click <strong class="font-medium text-[var(--ink-primary)]">Save Changes</strong>.
                </span>
              </li>
              <li class="flex items-start gap-2.5">
                <span class="w-5 h-5 rounded-full bg-[var(--bg-canvas)] border border-[var(--border-subtle)] font-mono-meta text-[11px] font-medium text-[var(--ink-primary)] flex items-center justify-center shrink-0 mt-0.5">3</span>
                <span>
                  Scroll back up and click <strong class="font-medium text-[var(--ink-primary)]">Reset Token</strong> (or <strong class="font-medium text-[var(--ink-primary)]">Copy</strong>) to copy your bot token.
                </span>
              </li>
              <li class="flex items-start gap-2.5">
                <span class="w-5 h-5 rounded-full bg-[var(--bg-canvas)] border border-[var(--border-subtle)] font-mono-meta text-[11px] font-medium text-[var(--ink-primary)] flex items-center justify-center shrink-0 mt-0.5">4</span>
                <span>
                  Paste the token below and click <strong class="font-medium text-[var(--ink-primary)]">Connect</strong>. wzyrm verifies your bot and gives you a 1-click <strong class="font-medium text-[var(--ink-primary)]">Add bot to your server</strong> link automatically.
                </span>
              </li>
            </ol>

            <div class="pt-1">
              <button
                type="button"
                aria-expanded={showPrivateThreadNote}
                onclick={() => (showPrivateThreadNote = !showPrivateThreadNote)}
                class="inline-flex items-center gap-1 text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
              >
                <Icon name={showPrivateThreadNote ? 'chevron-down' : 'chevron-right'} size={12} />
                <span>Note about private archived threads &amp; privacy</span>
              </button>
              {#if showPrivateThreadNote}
                <p class="mt-1.5 pl-4 text-[11px] text-[var(--ink-muted)] leading-relaxed">
                  Your private bot runs locally from your machine with read-only permissions (no server hosts your token, and wzyrm never writes tokens to disk or backups). After connecting, you can optionally choose the invite link that includes private archived threads.
                </p>
              {/if}
            </div>
          </div>

          <form onsubmit={handleConnectBot} class="space-y-2.5">
            <label class="block space-y-1">
              <span class="text-[11.5px] font-medium text-[var(--ink-primary)]">Discord Bot Token</span>
              <div class="flex flex-col sm:flex-row sm:items-center gap-2">
                <input
                  type="password"
                  autocomplete="off"
                  spellcheck="false"
                  bind:value={botToken}
                  placeholder="Paste bot token…"
                  class="min-w-0 sm:flex-1 h-11 sm:h-9 px-3 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] font-mono-meta text-xs text-[var(--ink-primary)] outline-none"
                />
                <button
                  type="submit"
                  disabled={imp.connecting || !botToken.trim()}
                  class="h-11 sm:h-9 justify-center px-4 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-50 shrink-0"
                >
                  <span>{imp.connecting ? 'Connecting…' : 'Connect'}</span>
                </button>
              </div>
            </label>
            <div class="text-[11px] text-[var(--ink-muted)]">
              Kept in memory only for this session (30-minute idle expiry) — never saved to your database, config, or backups.
            </div>
          </form>

          {#if imp.intentError}
            <div role="alert" class="rounded-lg bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 p-3.5 space-y-2.5">
              <div class="flex items-start gap-2">
                <Icon name="alert-circle" size={15} class="text-[var(--status-warn)] shrink-0 mt-0.5" />
                <div class="min-w-0 space-y-1">
                  <div class="text-[12.5px] font-medium text-[var(--status-warn-ink)]">
                    Turn on Message Content Intent in Discord first
                  </div>
                  <p class="text-[11.5px] text-[var(--status-warn-ink)] leading-relaxed">
                    Without this toggle, Discord sends blank message text to bots. Open your bot&apos;s settings below, turn ON <strong>Message Content Intent</strong>, click <strong>Save Changes</strong>, then click <strong>Re-check connection</strong>.
                  </p>
                </div>
              </div>
              <div class="flex flex-wrap items-center gap-2 pl-6">
                <button
                  type="button"
                  onclick={() => openLink(imp.intentError?.developer_portal_url || DEV_PORTAL_URL)}
                  class="h-7 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer"
                >
                  <span>Open Bot Settings</span>
                  <Icon name="external-link" size={12} />
                </button>
                <button
                  type="button"
                  disabled={imp.connecting || !botToken.trim()}
                  onclick={() => void handleConnectBot()}
                  class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)] text-[11.5px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1 transition-colors duration-100 cursor-pointer disabled:opacity-50"
                >
                  <Icon name="refresh" size={12} />
                  <span>{imp.connecting ? 'Checking…' : 'Re-check connection'}</span>
                </button>
              </div>
            </div>
          {:else if imp.connectError}
            <div role="alert" class="rounded-lg bg-[var(--status-danger-soft)] p-3 text-[11.5px] text-[var(--status-danger-ink)] flex items-start gap-2">
              <Icon name="alert-circle" size={14} class="shrink-0 mt-0.5" />
              <span>{imp.connectError}</span>
            </div>
          {/if}
        {/if}
      </div>

    <!-- MODE 2: Offline Archive File -->
    {:else if imp.mode === 'archive_json'}
      <div class="space-y-4">
        <input
          bind:this={fileInput}
          type="file"
          multiple
          accept=".json,.zip,.csv,application/json,application/zip"
          class="hidden"
          onchange={(e) => {
            const input = e.currentTarget as HTMLInputElement;
            handleFilesSelected(input.files);
            input.value = '';
          }}
        />
        <input
          bind:this={folderInput}
          type="file"
          multiple
          webkitdirectory
          class="hidden"
          onchange={(e) => {
            const input = e.currentTarget as HTMLInputElement;
            handleFilesSelected(input.files);
            input.value = '';
          }}
        />

        {#if imp.archive}
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/50 p-4 space-y-3">
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0 space-y-0.5">
                <div class="flex items-center gap-2 min-w-0">
                  <span class="w-2 h-2 rounded-full bg-[var(--status-ok)] shrink-0"></span>
                  <span class="text-[13px] font-medium text-[var(--ink-primary)] truncate">{imp.archive.label}</span>
                  <span class="px-1.5 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-hairline)] font-mono-meta text-[10px] text-[var(--ink-secondary)] shrink-0">
                    {formatArchiveType(imp.archive.format)}
                  </span>
                </div>
                <div class="font-mono-meta text-[11px] text-[var(--ink-muted)] tabular-nums">
                  {imp.archive.message_count_estimate.toLocaleString()} {imp.archive.message_count_estimate === 1 ? 'message' : 'messages'} ·
                  {(imp.archive.channels?.length ?? 0).toLocaleString()} {(imp.archive.channels?.length ?? 0) === 1 ? 'channel' : 'channels'} ·
                  {(imp.archive.dms?.length ?? 0).toLocaleString()} {(imp.archive.dms?.length ?? 0) === 1 ? 'DM' : 'DMs'} ·
                  {imp.archive.has_local_media ? 'local media bundled' : 'remote attachment links'}
                </div>
              </div>
              <button
                type="button"
                onclick={() => imp.clearArchive()}
                class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer shrink-0"
              >
                Choose another
              </button>
            </div>

            {#if imp.archive.warnings?.length}
              <div class="rounded-md bg-[var(--status-warn-soft)] p-2.5 space-y-1 text-[11.5px] text-[var(--status-warn-ink)]">
                {#each imp.archive.warnings as warning}
                  <div class="flex items-start gap-1.5">
                    <Icon name="alert-circle" size={13} class="shrink-0 mt-0.5" />
                    <span>{warning}</span>
                  </div>
                {/each}
              </div>
            {/if}

            {#if imp.archive.expired_attachment_estimate > 0}
              <div class="pt-3 border-t border-[var(--border-hairline)] space-y-2.5">
                <div class="flex flex-wrap items-start justify-between gap-3">
                  <div class="text-[11.5px] text-[var(--ink-secondary)] leading-relaxed">
                    <strong class="font-medium text-[var(--ink-primary)] tabular-nums">
                      {imp.archive.expired_attachment_estimate.toLocaleString()}
                    </strong>
                    remote Discord attachment {imp.archive.expired_attachment_estimate === 1 ? 'link looks' : 'links look'} expired (Discord attachment links expire after ~24h).
                  </div>
                  {#if !imp.refreshSession}
                    <button
                      type="button"
                      onclick={() => (showRefreshBot = !showRefreshBot)}
                      class="min-h-7 px-2.5 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium leading-tight text-left text-[var(--ink-primary)] inline-flex items-center gap-1 transition-colors duration-100 cursor-pointer"
                    >
                      <Icon name={showRefreshBot ? 'chevron-down' : 'chevron-right'} size={12} class="shrink-0" />
                      <span>Attach Bot token to refresh expired server attachments</span>
                    </button>
                  {/if}
                </div>

                {#if imp.refreshSession}
                  <div class="flex items-center justify-between gap-2 px-3 py-2 rounded-md bg-[var(--status-ok-soft)] text-[11.5px] text-[var(--status-ok-ink)]">
                    <span>
                      Attachment refresh active via bot @{imp.refreshSession.account.username} (kept in memory only).
                    </span>
                    <button
                      type="button"
                      onclick={() => imp.disconnectRefreshSession()}
                      class="underline cursor-pointer shrink-0"
                    >
                      Remove
                    </button>
                  </div>
                {:else if showRefreshBot}
                  <form onsubmit={handleConnectRefresh} class="space-y-2">
                    <div class="flex items-center gap-2">
                      <input
                        type="password"
                        autocomplete="off"
                        spellcheck="false"
                        bind:value={refreshToken}
                        placeholder="Paste Bot token (member of the exported server)…"
                        class="flex-1 h-8 px-2.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] font-mono-meta text-[11.5px] text-[var(--ink-primary)] outline-none"
                      />
                      <button
                        type="submit"
                        disabled={imp.refreshConnecting || !refreshToken.trim()}
                        class="h-8 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium transition-colors duration-100 cursor-pointer disabled:opacity-50"
                      >
                        {imp.refreshConnecting ? 'Verifying…' : 'Attach'}
                      </button>
                    </div>
                    {#if imp.refreshIntentError}
                      <div class="text-[11px] text-[var(--status-warn-ink)]">
                        {imp.refreshIntentError.message}
                        <button
                          type="button"
                          onclick={() => openLink(imp.refreshIntentError?.developer_portal_url || DEV_PORTAL_URL)}
                          class="underline ml-1 cursor-pointer"
                        >
                          Open Bot Settings
                        </button>
                      </div>
                    {:else if imp.refreshError}
                      <div class="text-[11px] text-[var(--status-danger-ink)]">{imp.refreshError}</div>
                    {/if}
                  </form>
                {/if}
              </div>
            {/if}
          </div>
        {:else}
          <!-- Dropzone -->
          <div
            role="region"
            aria-label="Upload Discord archive"
            data-wzyrm-dropzone="discord-archive"
            ondragenter={handleDragEnter}
            ondragover={handleDragOver}
            ondragleave={handleDragLeave}
            ondrop={handleDrop}
            class={`rounded-lg border border-dashed p-6 text-center space-y-3 transition-colors duration-100 ${
              dragOver
                ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                : 'border-[var(--border-strong)] bg-[var(--bg-subtle)]/35'
            }`}
          >
            <div class="w-9 h-9 mx-auto rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-secondary)]">
              <Icon name="upload" size={18} />
            </div>
            <div class="space-y-1">
              <div class="text-[13px] font-medium text-[var(--ink-primary)]">
                Drop a Discord export here
              </div>
              <p class={`text-[11.5px] max-w-[460px] mx-auto leading-relaxed ${dragOver ? 'text-[var(--ink-secondary)]' : 'text-[var(--ink-muted)]'}`}>
                Supports DiscordChatExporter <code class="font-mono-meta">.json</code> (with optional <code class="font-mono-meta">--media</code> folder), Discrub <code class="font-mono-meta">.zip</code> / <code class="font-mono-meta">.json</code>, Discord Official Data Package <code class="font-mono-meta">.zip</code>, and <code class="font-mono-meta">second-skin</code> JSON.
              </p>
            </div>

            <div class="flex flex-wrap items-center justify-center gap-2 pt-1">
              <button
                type="button"
                disabled={imp.uploading}
                onclick={() => fileInput?.click()}
                class="min-h-8 px-3.5 py-1.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium leading-tight inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-50"
              >
                <Icon name="file" size={13} class="shrink-0" />
                <span>Choose .json or .zip</span>
              </button>
              <button
                type="button"
                disabled={imp.uploading}
                onclick={() => folderInput?.click()}
                class="min-h-8 px-3 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium leading-tight text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-50"
              >
                <Icon name="folder-open" size={13} class="shrink-0" />
                <span>Choose export folder (with media)</span>
              </button>
              {#if localDesktop}
                <button
                  type="button"
                  disabled={imp.uploading}
                  onclick={() => void handlePickLocalFolder()}
                  class="min-h-8 px-3 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium leading-tight text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-50"
                >
                  <Icon name="hard-drive" size={13} class="shrink-0" />
                  <span>Read local folder directly</span>
                </button>
              {/if}
            </div>

            {#if imp.localPathAllowed}
              <div class="pt-1">
                <button
                  type="button"
                  onclick={() => (showLocalPathForm = !showLocalPathForm)}
                  class={`inline-flex items-center gap-1 text-[11px] hover:text-[var(--ink-primary)] cursor-pointer ${dragOver ? 'text-[var(--ink-secondary)]' : 'text-[var(--ink-muted)]'}`}
                >
                  <Icon name={showLocalPathForm ? 'chevron-down' : 'chevron-right'} size={12} />
                  <span>Read a large archive by local file path (no upload copy)</span>
                </button>
              </div>
            {/if}
          </div>

          {#if showLocalPathForm && imp.localPathAllowed}
            <form
              onsubmit={(e) => {
                e.preventDefault();
                void imp.ingestLocalArchivePath(localPathInput, mediaDirInput);
              }}
              class="rounded-lg border border-[var(--border-hairline)] bg-[var(--bg-subtle)]/40 p-3.5 space-y-2.5"
            >
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <label class="space-y-1">
                  <span class="text-[11px] font-medium text-[var(--ink-secondary)]">Archive file or folder path</span>
                  <input
                    type="text"
                    bind:value={localPathInput}
                    placeholder="/Users/you/Downloads/discord-export.zip"
                    class="w-full h-8 px-2.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] font-mono-meta text-[11.5px] text-[var(--ink-primary)] outline-none"
                  />
                </label>
                <label class="space-y-1">
                  <span class="text-[11px] font-medium text-[var(--ink-secondary)]">Media folder (optional, DiscordChatExporter --media)</span>
                  <input
                    type="text"
                    bind:value={mediaDirInput}
                    placeholder="Auto-detected beside JSON if omitted"
                    class="w-full h-8 px-2.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] font-mono-meta text-[11.5px] text-[var(--ink-primary)] outline-none"
                  />
                </label>
              </div>
              <div class="flex justify-end">
                <button
                  type="submit"
                  disabled={imp.uploading || !localPathInput.trim()}
                  class="h-7 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium transition-colors duration-100 cursor-pointer disabled:opacity-50"
                >
                  Inspect local archive
                </button>
              </div>
            </form>
          {/if}

          {#if imp.uploading}
            <div class="space-y-1.5">
              <div class="flex items-center justify-between text-[11.5px] text-[var(--ink-secondary)] font-mono-meta tabular-nums">
                <span>Uploading &amp; scanning archive…</span>
                <span>{imp.uploadProgress ?? 0}%</span>
              </div>
              <div class="h-1.5 rounded-full bg-[var(--bg-selected)] overflow-hidden">
                <ProgressFill percent={imp.uploadProgress ?? 10} minimum={6} />
              </div>
            </div>
          {/if}

          {#if imp.uploadError}
            <div role="alert" class="rounded-lg bg-[var(--status-danger-soft)] p-3 text-[11.5px] text-[var(--status-danger-ink)] flex items-start gap-2">
              <Icon name="alert-circle" size={14} class="shrink-0 mt-0.5" />
              <span>{imp.uploadError}</span>
            </div>
          {/if}
        {/if}
      </div>

    <!-- MODE 3: Direct Account Session (User Token — capability-gated) -->
    {:else if imp.mode === 'api_user' && imp.userModeEnabled}
      <div class="space-y-4">
        <div class="rounded-lg bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 p-3.5 flex items-start gap-2.5">
          <Icon name="alert-circle" size={15} class="text-[var(--status-warn)] shrink-0 mt-0.5" />
          <p class="text-[12px] text-[var(--status-warn-ink)] leading-relaxed">
            Discord does not officially support using a personal account token here. Automating your account carries a risk of suspension, especially when pulling DMs or servers you don&apos;t own. wzyrm paces requests conservatively and keeps your token in memory only (never saved to disk).
          </p>
        </div>

        {#if imp.session && imp.session.mode === 'api_user'}
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/50 p-4 flex items-center justify-between gap-3">
            <div class="flex items-center gap-2.5 min-w-0">
              <span class="w-2 h-2 rounded-full bg-[var(--status-ok)] shrink-0"></span>
              <div class="min-w-0">
                <div class="text-[13px] font-medium text-[var(--ink-primary)] truncate">
                  Signed in as {imp.session.account.global_name || imp.session.account.username}
                  <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] ml-1">
                    @{imp.session.account.username}
                  </span>
                </div>
                <div class="text-[11px] text-[var(--ink-muted)]">
                  Kept in memory only · {imp.guilds.length} {imp.guilds.length === 1 ? 'server' : 'servers'} · {imp.dms.length} {imp.dms.length === 1 ? 'DM' : 'DMs'}
                </div>
              </div>
            </div>
            <button
              type="button"
              onclick={() => void imp.disconnectSession()}
              class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer shrink-0"
            >
              Disconnect
            </button>
          </div>
        {:else}
          <form onsubmit={handleConnectUser} class="space-y-2.5">
            <label class="block space-y-1">
              <span class="text-[11.5px] font-medium text-[var(--ink-primary)]">Temporary Discord Account Token</span>
              <div class="flex flex-col sm:flex-row sm:items-center gap-2">
                <input
                  type="password"
                  autocomplete="off"
                  spellcheck="false"
                  bind:value={userToken}
                  placeholder="Paste account token…"
                  class="min-w-0 sm:flex-1 h-11 sm:h-9 px-3 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] font-mono-meta text-xs text-[var(--ink-primary)] outline-none"
                />
                <button
                  type="submit"
                  disabled={imp.connecting || !userToken.trim()}
                  class="h-11 sm:h-9 justify-center px-4 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition-colors duration-100 cursor-pointer disabled:opacity-50 shrink-0"
                >
                  {imp.connecting ? 'Connecting…' : 'Connect'}
                </button>
              </div>
            </label>
            <div class="text-[11px] text-[var(--ink-muted)]">
              Never stored on disk, in your database, or in backups. Cleared automatically when the session ends or wzyrm closes.
            </div>
          </form>

          {#if imp.connectError}
            <div role="alert" class="rounded-lg bg-[var(--status-danger-soft)] p-3 text-[11.5px] text-[var(--status-danger-ink)] flex items-start gap-2">
              <Icon name="alert-circle" size={14} class="shrink-0 mt-0.5" />
              <span>{imp.connectError}</span>
            </div>
          {/if}
        {/if}
      </div>
    {/if}
  </div>

  <!-- Footer -->
  <div class="px-6 py-3 border-t border-[var(--border-hairline)] flex flex-col sm:flex-row sm:items-center justify-between gap-2 sm:gap-3 shrink-0 bg-[var(--bg-elevated)]">
    <div class="text-[11.5px] text-[var(--ink-muted)] sm:truncate">
      {#if imp.mode === 'api_bot' && imp.sourceReady && !imp.sourcesLoading && imp.guilds.length === 0}
        Add your bot to a Discord server above, then click Refresh servers.
      {:else if imp.sourceReady}
        Ready to choose servers, channels, and what metadata to keep.
      {:else if imp.mode === 'archive_json'}
        Select or drop a Discord archive to continue.
      {:else}
        Connect a token above to inspect your servers.
      {/if}
    </div>
    <button
      type="button"
      disabled={!imp.sourceReady || imp.connecting || imp.uploading}
      onclick={onContinue}
      class="h-11 sm:h-8 px-3.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium inline-flex items-center justify-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-45 shrink-0"
    >
      <span>Choose Channels</span>
      <Icon name="arrow-right" size={13} />
    </button>
  </div>
</div>
