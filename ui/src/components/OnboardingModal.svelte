<script lang="ts">
  import type { StatusResponse } from '../lib/types';
  import {
    enableTailscaleServe,
    getAuthToken,
    getEffectiveHubUrl,
    getHubBaseUrl,
    normalizeHubUrl,
    setAuthToken,
    setHubBaseUrl,
    testHubConnection
  } from '../lib/api';
  import {
    checkLocalHub,
    isTauri,
    openExternalUrl,
    setHubConfig,
    startLocalHub,
    type LocalHubStatus
  } from '../lib/native';
  import Icon from './Icon.svelte';

  let {
    open,
    initialMode = null,
    localItemCount = 0,
    currentLibraryId = null,
    status,
    wsConnected,
    installingYtdlp = false,
    ytdlpInstallError = null,
    onInstallYtdlp,
    onTransferLocalItems,
    onOpenAddDevice,
    onRefreshStatus,
    onClose,
    onConnected
  }: {
    open: boolean;
    initialMode?: 'local' | 'remote' | null;
    localItemCount?: number;
    currentLibraryId?: string | null;
    status: StatusResponse | null;
    wsConnected: boolean;
    installingYtdlp?: boolean;
    ytdlpInstallError?: string | null;
    onInstallYtdlp?: () => Promise<void>;
    onTransferLocalItems?: (opts: {
      sourceBaseUrl: string;
      sourceToken: string | null;
    }) => Promise<number>;
    onOpenAddDevice?: () => void;
    onRefreshStatus?: (force?: boolean) => Promise<void>;
    onClose: () => void;
    onConnected: () => Promise<void>;
  } = $props();

  type SetupMode = 'local' | 'remote';

  const inTauri = isTauri();
  let mode = $state<SetupMode>('local');
  let remoteUrl = $state('');
  let remoteToken = $state('');
  let showTokenField = $state(false);
  let bringLocalItems = $state(false);
  let busy = $state(false);
  let errorMsg = $state<string | null>(null);
  let successMsg = $state<string | null>(null);
  let localProbe = $state<LocalHubStatus | null>(null);
  let copiedKey = $state<string | null>(null);
  let enablingServe = $state(false);

  async function handleEnableServeDirect() {
    if (enablingServe) return;
    enablingServe = true;
    errorMsg = null;
    try {
      const res = await enableTailscaleServe();
      await onRefreshStatus?.(true);
      const url = res.consent_url || res.auth_url;
      if (url) {
        openExternalUrl(url).catch(() => {});
        successMsg = 'Approve private HTTPS in your browser to finish setup.';
      } else if (res.error && !res.ok) {
        errorMsg = res.error;
      }
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Could not enable private access';
    } finally {
      enablingServe = false;
    }
  }

  const isCurrentlyLocal = $derived.by(() => {
    const cur = getHubBaseUrl();
    return !cur || cur.includes('127.0.0.1') || cur.includes('localhost');
  });

  const canBringLocalItems = $derived(
    isCurrentlyLocal && localItemCount >= 1 && localItemCount <= 50 && Boolean(onTransferLocalItems)
  );

  const shareUrl = $derived.by(() => {
    if (status?.tailscale?.serve_active && status?.tailscale?.serve_url) {
      return status.tailscale.serve_url;
    }
    return null;
  });

  $effect(() => {
    if (open) {
      errorMsg = null;
      successMsg = null;
      bringLocalItems = false;
      const current = getHubBaseUrl();
      if (initialMode === 'remote' || initialMode === 'local') {
        mode = initialMode;
        remoteUrl = current && !current.includes('127.0.0.1') && !current.includes('localhost') ? current : '';
      } else if (current && !current.includes('127.0.0.1') && !current.includes('localhost')) {
        mode = 'remote';
        remoteUrl = current;
      } else {
        mode = 'local';
        remoteUrl = current && !current.includes('127.0.0.1') ? current : '';
      }
      remoteToken = getAuthToken() || '';
      showTokenField = Boolean(remoteToken);

      if (inTauri) {
        checkLocalHub().then((res) => (localProbe = res));
      }
    }
  });

  async function copyText(text: string, key: string) {
    try {
      await navigator.clipboard.writeText(text);
      copiedKey = key;
      setTimeout(() => {
        if (copiedKey === key) copiedKey = null;
      }, 1400);
    } catch {}
  }

  async function handleUseThisComputer() {
    busy = true;
    errorMsg = null;
    successMsg = null;

    try {
      const localUrl = 'http://127.0.0.1:7433';
      if (inTauri) {
        let probe = await checkLocalHub();
        if (!probe?.reachable) {
          probe = await startLocalHub();
        }
        localProbe = probe;
        if (!probe.reachable) {
          errorMsg = probe.error || 'Could not start local wzyrmd hub. Make sure wzyrmd is installed.';
          return;
        }
        const localCheck = await testHubConnection(localUrl, null);
        await setHubConfig(localUrl, null, true, localCheck.status?.hub?.library_id ?? null, null);
        setHubBaseUrl(localUrl);
      } else {
        // In browser served by wzyrmd, clear custom base URL to use same-origin
        setHubBaseUrl('');
      }

      setAuthToken(null);
      await onConnected();
      successMsg = 'Connected to your local hub.';
      setTimeout(() => onClose(), 450);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Failed to connect to local hub';
    } finally {
      busy = false;
    }
  }

  async function handleConnectRemote(e: SubmitEvent) {
    e.preventDefault();
    const cleaned = normalizeHubUrl(remoteUrl);
    if (!cleaned) {
      errorMsg = 'Enter your hub URL (e.g. https://mac-mini.your-tailnet.ts.net)';
      return;
    }

    busy = true;
    errorMsg = null;
    successMsg = null;

    try {
      const prevBaseUrl = getEffectiveHubUrl();
      const prevToken = getAuthToken();
      const tok = remoteToken.trim() || null;
      const check = await testHubConnection(cleaned, tok);
      if (!check.ok) {
        errorMsg = check.error || 'Could not reach hub at that address';
        return;
      }

      const targetLibraryId = check.status?.hub?.library_id ?? null;
      const isDifferentLibrary =
        Boolean(targetLibraryId && currentLibraryId && targetLibraryId !== currentLibraryId) ||
        Boolean(!currentLibraryId && prevBaseUrl !== cleaned);

      setHubBaseUrl(cleaned);
      setAuthToken(tok);
      if (inTauri) {
        await setHubConfig(cleaned, tok, false, targetLibraryId, null);
      }

      let movedCount = 0;
      if (bringLocalItems && canBringLocalItems && isDifferentLibrary && onTransferLocalItems) {
        movedCount = await onTransferLocalItems({
          sourceBaseUrl: prevBaseUrl,
          sourceToken: prevToken
        });
      }

      await onConnected();
      successMsg =
        movedCount > 0
          ? `Connected and brought ${movedCount} local ${movedCount === 1 ? 'item' : 'items'} along.`
          : 'Connected.';
      setTimeout(() => onClose(), 450);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Connection failed';
    } finally {
      busy = false;
    }
  }
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-4"
    role="dialog"
    aria-modal="true"
    aria-label="Connect to your wzyrm Hub"
  >
    <button type="button" aria-label="Close" onclick={onClose} class="fixed inset-0 cursor-default"></button>

    <div
      data-wzyrm-part="modal"
      class="relative z-10 w-full max-w-[500px] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden flex flex-col max-h-[88vh] animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <div class="px-5 pt-5 pb-3 flex items-start justify-between gap-3">
        <div>
          <h2 class="text-[17px] font-semibold tracking-[-0.02em] text-[var(--ink-primary)]">
            Connect Your Hub
          </h2>
          <p class="text-xs text-[var(--ink-muted)] mt-0.5 leading-relaxed">
            Your files stay on your own computer. Pick where your hub lives.
          </p>
        </div>
        <button
          type="button"
          onclick={onClose}
          class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
          aria-label="Close"
        >
          <Icon name="x" size={15} />
        </button>
      </div>

      <div class="px-5 pb-5 overflow-y-auto space-y-4">
        <!-- Two calm choice cards -->
        <div class="grid grid-cols-2 gap-2.5">
          <button
            type="button"
            onclick={() => {
              mode = 'local';
              errorMsg = null;
            }}
            class={`p-3 rounded-lg border text-left transition cursor-pointer ${
              mode === 'local'
                ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)]'
            }`}
          >
            <div class="flex items-center justify-between mb-1.5">
              <Icon name="server" size={16} class={mode === 'local' ? 'text-[var(--accent)]' : 'text-[var(--ink-secondary)]'} />
              {#if localProbe?.reachable || (wsConnected && !getHubBaseUrl().includes('.ts.net'))}
                <span class="w-2 h-2 rounded-full bg-[var(--status-ok)]" title="Running"></span>
              {/if}
            </div>
            <div class="text-[13px] font-medium text-[var(--ink-primary)]">Use This Computer</div>
            <div class="text-[11px] text-[var(--ink-muted)] mt-0.5">
              Store files locally on this machine
            </div>
          </button>

          <button
            type="button"
            onclick={() => {
              mode = 'remote';
              errorMsg = null;
            }}
            class={`p-3 rounded-lg border text-left transition cursor-pointer ${
              mode === 'remote'
                ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)]'
            }`}
          >
            <div class="flex items-center justify-between mb-1.5">
              <Icon name="globe" size={16} class={mode === 'remote' ? 'text-[var(--accent)]' : 'text-[var(--ink-secondary)]'} />
            </div>
            <div class="text-[13px] font-medium text-[var(--ink-primary)]">Connect Existing Hub</div>
            <div class="text-[11px] text-[var(--ink-muted)] mt-0.5">
              Link via Tailscale or LAN URL
            </div>
          </button>
        </div>

        {#if mode === 'local'}
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3.5 space-y-3">
            <div class="flex items-center justify-between gap-2 text-xs">
              <span class="text-[var(--ink-secondary)]">Local hub address</span>
              <code class="font-mono-meta text-[11px] text-[var(--ink-primary)]">http://127.0.0.1:7433</code>
            </div>

            {#if inTauri && localProbe}
              <div class="text-[11.5px] text-[var(--ink-muted)] flex items-center gap-1.5">
                <Icon
                  name={localProbe.reachable ? 'check-circle' : 'alert-circle'}
                  size={13}
                  class={localProbe.reachable ? 'text-[var(--status-ok)]' : 'text-[var(--status-warn)]'}
                />
                <span>
                  {localProbe.reachable
                    ? 'Local hub is already running and ready.'
                    : 'Local hub is not running yet — click below to start it automatically.'}
                </span>
              </div>
            {/if}

            <button
              type="button"
              disabled={busy}
              onclick={handleUseThisComputer}
              class="w-full py-2 px-3 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
            >
              {#if busy}
                Connecting...
              {:else if inTauri && localProbe && !localProbe.reachable}
                Start &amp; Use Local Hub
              {:else}
                Use This Computer
              {/if}
            </button>
          </div>
        {:else}
          <form onsubmit={handleConnectRemote} class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3.5 space-y-3">
            <div class="space-y-1">
              <label for="remote-hub-url" class="block text-xs font-medium text-[var(--ink-primary)]">
                Hub Address
              </label>
              <input
                id="remote-hub-url"
                bind:value={remoteUrl}
                placeholder="https://mac-mini.your-tailnet.ts.net"
                required
                class="w-full px-2.5 py-2 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none focus:border-[var(--accent-border)] font-mono-meta"
              />
            </div>

            {#if showTokenField}
              <div class="space-y-1">
                <label for="remote-hub-token" class="block text-xs font-medium text-[var(--ink-primary)]">
                  Access Token <span class="text-[var(--ink-muted)] font-normal">(optional)</span>
                </label>
                <input
                  id="remote-hub-token"
                  type="password"
                  bind:value={remoteToken}
                  placeholder="wzyrm_..."
                  class="w-full px-2.5 py-1.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)] font-mono-meta"
                />
              </div>
            {:else}
              <button
                type="button"
                onclick={() => (showTokenField = true)}
                class="text-[11.5px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
              >
                + Add access token (optional)
              </button>
            {/if}

            {#if canBringLocalItems}
              <label class="flex items-start gap-2 pt-1 cursor-pointer select-none">
                <input
                  type="checkbox"
                  data-bring-local-items="true"
                  bind:checked={bringLocalItems}
                  class="mt-0.5 accent-[var(--accent)]"
                />
                <span class="text-[11.5px] text-[var(--ink-secondary)] leading-snug">
                  <span class="font-medium text-[var(--ink-primary)]">
                    Bring {localItemCount} local {localItemCount === 1 ? 'item' : 'items'} along
                  </span>
                  <span class="block text-[10.5px] text-[var(--ink-muted)] mt-0.5">
                    Copies your local notes &amp; files when connecting to a different library.
                  </span>
                </span>
              </label>
            {/if}

            <button
              type="submit"
              disabled={busy}
              class="w-full py-2 px-3 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
            >
              {busy ? 'Testing connection...' : 'Test & Connect'}
            </button>
          </form>
        {/if}

        {#if errorMsg}
          <div class="p-2.5 rounded-lg bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-xs text-[var(--status-danger)]">
            {errorMsg}
          </div>
        {/if}

        {#if successMsg}
          <div class="p-2.5 rounded-lg bg-[var(--status-ok-soft)] border border-[var(--status-ok)]/30 text-xs text-[var(--status-ok)]">
            {successMsg}
          </div>
        {/if}

        {#if wsConnected && status?.hub && !status.hub.ytdlp_enabled && onInstallYtdlp}
          <div class="pt-3 border-t border-[var(--border-hairline)]">
            <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 px-3 py-2.5 flex items-center justify-between gap-3">
              <div class="min-w-0">
                <div class="text-xs font-medium text-[var(--ink-primary)]">
                  Save YouTube, SoundCloud &amp; X media automatically
                </div>
                <div class="text-[11px] text-[var(--ink-muted)] mt-0.5">
                  Optional 1-click SHA-256 verified <span class="font-mono-meta">yt-dlp</span> download.
                </div>
                {#if ytdlpInstallError}
                  <div class="text-[11px] text-[var(--status-danger)] mt-1">{ytdlpInstallError}</div>
                {/if}
              </div>
              <button
                type="button"
                disabled={installingYtdlp || Boolean(status.hub.ytdlp_installing)}
                onclick={onInstallYtdlp}
                class="px-2.5 py-1.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium inline-flex items-center gap-1.5 transition cursor-pointer disabled:opacity-50 shrink-0"
              >
                <Icon name="download" size={12} />
                <span>{installingYtdlp || status.hub.ytdlp_installing ? 'Installing…' : 'Install yt-dlp'}</span>
              </button>
            </div>
          </div>
        {/if}

        <!-- Phone & Multi-device Tailscale Card -->
        <div class="pt-3 border-t border-[var(--border-hairline)] space-y-2">
          <div class="flex items-center gap-1.5 text-xs font-medium text-[var(--ink-primary)]">
            <Icon name="smartphone" size={14} class="text-[var(--ink-secondary)]" />
            <span>Access from Phone &amp; Other Computers</span>
          </div>

          {#if status?.tailscale?.serve_active && shareUrl}
            <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed">
              Your hub is privately reachable across your Tailscale devices. Open this link on your phone and tap <strong>Add to Home Screen</strong>.
            </p>
            <div class="flex items-center gap-2">
              <code class="flex-1 px-2.5 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] font-mono-meta text-[11px] text-[var(--ink-primary)] truncate select-all">
                {shareUrl}
              </code>
              <button
                type="button"
                onclick={() => copyText(shareUrl!, 'share')}
                class="px-2.5 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer shrink-0"
              >
                <Icon name={copiedKey === 'share' ? 'check' : 'copy'} size={12} />
                <span>{copiedKey === 'share' ? 'Copied' : 'Copy'}</span>
              </button>
            </div>
          {:else if status?.tailscale?.connected}
            <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed">
              Tailscale is connected{status.tailscale.dns_name ? ` (${status.tailscale.dns_name})` : ''}. Turn on private HTTPS access in one click so your phone or laptop can pair with a QR code.
            </p>
            <div class="flex flex-wrap items-center gap-2">
              <button
                type="button"
                disabled={enablingServe}
                onclick={handleEnableServeDirect}
                class="h-8 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium inline-flex items-center gap-1.5 transition cursor-pointer disabled:opacity-50"
              >
                <Icon name="globe" size={12} />
                <span>{enablingServe ? 'Enabling…' : 'Enable private access'}</span>
              </button>
              {#if onOpenAddDevice}
                <button
                  type="button"
                  onclick={() => {
                    onClose();
                    onOpenAddDevice();
                  }}
                  class="h-8 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition cursor-pointer"
                >
                  <Icon name="qr-code" size={12} />
                  <span>Open Add a Device</span>
                </button>
              {/if}
            </div>
          {:else}
            <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed">
              Working locally right now. Pair a phone or another laptop anytime using built-in private Tailscale — no terminal required.
            </p>
            {#if onOpenAddDevice}
              <button
                type="button"
                onclick={() => {
                  onClose();
                  onOpenAddDevice();
                }}
                class="h-8 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition cursor-pointer"
              >
                <Icon name="qr-code" size={12} />
                <span>Open Add a Device</span>
              </button>
            {/if}
          {/if}
        </div>
      </div>
    </div>
  </div>
{/if}
