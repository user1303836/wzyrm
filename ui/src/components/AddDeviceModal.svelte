<script lang="ts">
  import { escape, focusPanel } from '../lib/focus';
  import PairingReady from './PairingReady.svelte';
  import type { Item, PairedDevice } from '../lib/types';
  import { onDestroy } from 'svelte';
  import type {
    PairingRequestedEvent,
    PairingSessionCreated,
    StatusResponse
  } from '../lib/types';
  import {
    approvePairingSession,
    createPairingSession,
    denyPairingSession,
    discoverNearbyHubs,
    enableTailscaleServe,
    getPairingSession,
    startEmbeddedTailscale,
    updateDiscoveryConfig
  } from '../lib/api';
  import {
    getHostSettings,
    isTauri,
    openExternalUrl,
    setHostSettings,
    type HostSettings
  } from '../lib/native';
  import { generateQrCode, type QrSvgData } from '../lib/qr';
  import Icon from './Icon.svelte';

  let {
    open,
    pairedDevice,
    firstDrop,
    onShow,
    status,
    pendingRequest = null,
    onClose,
    onRefreshStatus,
    onPaired,
    onDismissPendingRequest,
    onToast
  }: {
    open: boolean;
    pairedDevice: PairedDevice | null;
    firstDrop: Item | null;
    onShow: (item: Item) => void;
    status: StatusResponse | null;
    pendingRequest?: PairingRequestedEvent | null;
    onClose: () => void;
    onRefreshStatus: (force?: boolean) => Promise<void>;
    onPaired?: (deviceName: string) => void;
    onDismissPendingRequest?: (id: string) => void;
    onToast?: (msg: string) => void;
  } = $props();

  type TargetKind = 'phone' | 'computer';
  type PairTransport = 'tailscale' | 'wifi';

  const inTauri = isTauri();
  let targetKind = $state<TargetKind>('phone');
  let pairTransport = $state<PairTransport>('tailscale');
  let lanDiscoveryEnabled = $state(false);
  let localLanUrl = $state<string | null>(null);
  let togglingLanDiscovery = $state(false);
  let session = $state<PairingSessionCreated | null>(null);
  let qrData = $state<QrSvgData | null>(null);
  let loadingSession = $state(false);
  let sessionError = $state<string | null>(null);

  let tailscaleBusy = $state(false);
  let tailscaleError = $state<string | null>(null);
  let pendingBrowserUrl = $state<string | null>(null);
  let pendingBrowserLabel = $state<string>('Continue in browser');

  let activeRequest = $state<PairingRequestedEvent | null>(null);
  let approvalBusy = $state(false);
  let previousPair = $state<string | undefined>();
  let pairedDeviceName = $state<string | null>(null);
  let copiedLink = $state(false);
  let remainingSec = $state(300);

  let hostSettings = $state<HostSettings>({
    keep_running_in_background: false,
    launch_at_login: false
  });
  let backgroundPromptDismissed = $state(false);
  let savingBackgroundHost = $state(false);

  let sessionPollTimer: ReturnType<typeof setInterval> | null = null;
  let countdownTimer: ReturnType<typeof setInterval> | null = null;
  let tailscalePollTimer: ReturnType<typeof setInterval> | null = null;

  const tsStatus = $derived(status?.tailscale ?? null);
  const tailscaleReady = $derived(Boolean(tsStatus?.serve_active && tsStatus?.serve_url));
  const tailscaleConnectedServeOff = $derived(Boolean(tsStatus?.connected && !tsStatus?.serve_active));
  const canShowQrMode = $derived(tailscaleReady || pairTransport === 'wifi');

  const effectiveRequest = $derived.by(() => {
    if (pendingRequest) {
      return pendingRequest;
    }
    return activeRequest;
  });

  function stopTimers() {
    if (sessionPollTimer) {
      clearInterval(sessionPollTimer);
      sessionPollTimer = null;
    }
    if (countdownTimer) {
      clearInterval(countdownTimer);
      countdownTimer = null;
    }
    if (tailscalePollTimer) {
      clearInterval(tailscalePollTimer);
      tailscalePollTimer = null;
    }
  }

  onDestroy(() => {
    stopTimers();
  });

  async function startNewPairingSession() {
    if (loadingSession) return;
    loadingSession = true;
    sessionError = null;
    pairedDeviceName = null;
    activeRequest = null;

    try {
      const created = await createPairingSession();
      session = created;
      try {
        qrData = generateQrCode(created.pair_url);
      } catch {
        qrData = null;
      }
      updateCountdown(created.expires_at);
      startSessionTimers(created);
    } catch (err) {
      sessionError = err instanceof Error ? err.message : 'Could not create pairing link';
    } finally {
      loadingSession = false;
    }
  }

  function updateCountdown(expiresAt: string) {
    const ms = Date.parse(expiresAt) - Date.now();
    remainingSec = Number.isFinite(ms) ? Math.max(0, Math.ceil(ms / 1000)) : 300;
  }

  function startSessionTimers(created: PairingSessionCreated) {
    if (countdownTimer) clearInterval(countdownTimer);
    countdownTimer = setInterval(() => {
      updateCountdown(created.expires_at);
    }, 1000);

    if (sessionPollTimer) clearInterval(sessionPollTimer);
    sessionPollTimer = setInterval(async () => {
      if (!open || !session || session.id !== created.id || pairedDeviceName) return;
      try {
        const res = await getPairingSession(created.id);
        if (res.status === 'requested' && !activeRequest) {
          activeRequest = {
            id: res.id,
            verify_code: res.verify_code,
            device_name: res.device_name || 'New device',
            device_kind: res.device_kind,
            device_platform: res.device_platform,
            expires_at: res.expires_at
          };
        } else if (res.status === 'expired') {
          remainingSec = 0;
        }
      } catch {}
    }, 2000);
  }

  function startTailscaleReadinessPoll() {
    if (tailscalePollTimer) clearInterval(tailscalePollTimer);
    tailscalePollTimer = setInterval(async () => {
      if (!open) {
        if (tailscalePollTimer) clearInterval(tailscalePollTimer);
        tailscalePollTimer = null;
        return;
      }
      await onRefreshStatus(true);
    }, 2500);
  }

  function extractTailscaleFromAction(res: {
    consent_url?: string;
    auth_url?: string;
    tailscale?: { auth_url?: string; serve_active?: boolean };
    status?: { auth_url?: string; serve_active?: boolean; tailscale?: { auth_url?: string; serve_active?: boolean } };
  }) {
    const ts = res.tailscale ?? res.status?.tailscale ?? res.status;
    return {
      url: res.consent_url || res.auth_url || ts?.auth_url || null,
      serveActive: Boolean(ts?.serve_active)
    };
  }

  async function handleEnablePrivateAccess() {
    if (tailscaleBusy) return;
    tailscaleBusy = true;
    tailscaleError = null;
    try {
      const res = await enableTailscaleServe();
      await onRefreshStatus(true);
      const parsed = extractTailscaleFromAction(res);
      if (parsed.url) {
        pendingBrowserUrl = parsed.url;
        pendingBrowserLabel = 'Continue in browser';
        openExternalUrl(parsed.url).catch(() => {});
        startTailscaleReadinessPoll();
      } else if (res.error && !res.ok) {
        tailscaleError = res.error;
      } else if (!parsed.serveActive) {
        startTailscaleReadinessPoll();
      }
    } catch (err) {
      tailscaleError = err instanceof Error ? err.message : 'Could not enable private access';
    } finally {
      tailscaleBusy = false;
    }
  }

  async function handleStartBuiltInTailscale() {
    if (tailscaleBusy) return;
    tailscaleBusy = true;
    tailscaleError = null;
    try {
      const res = await startEmbeddedTailscale();
      await onRefreshStatus(true);
      const parsed = extractTailscaleFromAction(res);
      if (parsed.url) {
        pendingBrowserUrl = parsed.url;
        pendingBrowserLabel = 'Sign in with Tailscale in browser';
        openExternalUrl(parsed.url).catch(() => {});
        startTailscaleReadinessPoll();
      } else if (res.error && !res.ok) {
        tailscaleError = res.error;
      } else {
        startTailscaleReadinessPoll();
      }
    } catch (err) {
      tailscaleError = err instanceof Error ? err.message : 'Could not start built-in Tailscale';
    } finally {
      tailscaleBusy = false;
    }
  }

  async function handleApprove() {
    const req = effectiveRequest;
    if (!req || approvalBusy) return;
    approvalBusy = true;
    try {
      const res = await approvePairingSession(req.id);
      const name = res?.device?.name || req.device_name || 'Device';
      stopTimers();
      pairedDeviceName = name;
      activeRequest = null;
      onDismissPendingRequest?.(req.id);
      onPaired?.(name);
      if (inTauri) {
        hostSettings = await getHostSettings();
      }
    } catch (err) {
      sessionError = err instanceof Error ? err.message : 'Could not approve device';
    } finally {
      approvalBusy = false;
    }
  }

  async function handleDeny() {
    const req = effectiveRequest;
    if (!req || approvalBusy) return;
    approvalBusy = true;
    try {
      await denyPairingSession(req.id);
      activeRequest = null;
      onDismissPendingRequest?.(req.id);
      onToast?.('Pairing request denied');
      if (canShowQrMode) {
        await startNewPairingSession();
      }
    } catch (err) {
      sessionError = err instanceof Error ? err.message : 'Could not deny request';
    } finally {
      approvalBusy = false;
    }
  }

  async function handleEnableBackgroundHost() {
    if (savingBackgroundHost) return;
    savingBackgroundHost = true;
    try {
      hostSettings = await setHostSettings({
        keepRunningInBackground: true,
        launchAtLogin: true
      });
      backgroundPromptDismissed = true;
      onToast?.('Background host & launch at login enabled');
    } catch (err) {
      onToast?.(err instanceof Error ? err.message : 'Could not update background host setting');
    } finally {
      savingBackgroundHost = false;
    }
  }

  async function copyPairingLink() {
    if (!session?.pair_url) return;
    try {
      await navigator.clipboard.writeText(session.pair_url);
      copiedLink = true;
      setTimeout(() => (copiedLink = false), 1500);
    } catch {}
  }

  function formatCountdown(sec: number): string {
    const m = Math.floor(sec / 60);
    const s = sec % 60;
    return `${m}:${String(s).padStart(2, '0')}`;
  }

  async function refreshDiscoveryState() {
    try {
      const res = await discoverNearbyHubs();
      lanDiscoveryEnabled = Boolean(res.lan_discovery_enabled);
      localLanUrl = res.local_lan_url?.trim() || null;
    } catch {}
  }

  async function handleToggleLanDiscovery(nextEnabled: boolean) {
    if (togglingLanDiscovery) return;
    togglingLanDiscovery = true;
    try {
      const res = await updateDiscoveryConfig(nextEnabled);
      lanDiscoveryEnabled = Boolean(res.lan_discovery_enabled);
      if (res.local_lan_url) localLanUrl = res.local_lan_url;
      onToast?.(
        lanDiscoveryEnabled
          ? 'Discoverable on local Wi-Fi'
          : 'Hidden from local Wi-Fi discovery'
      );
    } catch (err) {
      onToast?.(err instanceof Error ? err.message : 'Could not update local Wi-Fi discovery');
    } finally {
      togglingLanDiscovery = false;
    }
  }

  async function selectWifiTransport() {
    pairTransport = 'wifi';
    if (!lanDiscoveryEnabled) {
      await handleToggleLanDiscovery(true);
    }
  }

  let wasOpen = false;
  $effect(() => {
    if (open && !wasOpen) {
      wasOpen = true;
      previousPair = pairedDevice?.id;
      session = null;
      qrData = null;
      sessionError = null;
      tailscaleError = null;
      pendingBrowserUrl = tsStatus?.auth_url ?? null;
      pairTransport = 'tailscale';
      activeRequest = null;
      pairedDeviceName = null;
      backgroundPromptDismissed = false;
      void onRefreshStatus(true);
      void refreshDiscoveryState();
      if (inTauri) {
        getHostSettings().then((s) => (hostSettings = s));
      }
    } else if (!open && wasOpen) {
      wasOpen = false;
      stopTimers();
    }
  });

  $effect(() => {
    if (!open || !pairedDevice || pairedDevice.id === previousPair) return;
    previousPair = pairedDevice.id;
    pairedDeviceName = pairedDevice.name;
    activeRequest = null;
    stopTimers();
  });

  // Automatically create a QR pairing session as soon as private access is ready (or local pairing chosen).
  $effect(() => {
    if (open && canShowQrMode && !session && !loadingSession && !sessionError && !pairedDeviceName) {
      if (tailscaleReady && tailscalePollTimer) {
        clearInterval(tailscalePollTimer);
        tailscalePollTimer = null;
        pendingBrowserUrl = null;
      }
      void startNewPairingSession();
    }
  });

  // Surface live auth_url from status polling if embedded Tailscale enters NeedsLogin.
  $effect(() => {
    if (open && !tailscaleReady && tsStatus?.auth_url && !pendingBrowserUrl) {
      pendingBrowserUrl = tsStatus.auth_url;
      pendingBrowserLabel = 'Sign in with Tailscale in browser';
    }
  });
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-4"
    role="dialog"
    aria-modal="true"
    aria-label="Add a device"
  >
    <button type="button" aria-label="Close" onclick={onClose} class="fixed inset-0 cursor-default"></button>

    <div
      data-wzyrm-part="modal"
      tabindex="-1"
      use:focusPanel
      use:escape={onClose}
      data-add-device-modal="true"
      class="relative z-10 w-full max-w-[468px] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden flex flex-col max-h-[90vh] animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <div class="px-5 pt-5 pb-3 flex items-start justify-between gap-3">
        <div>
          <h2 class="text-[16.5px] font-semibold tracking-[-0.02em] text-[var(--ink-primary)]">
            Add a device
          </h2>
          <p class="text-xs text-[var(--ink-muted)] mt-0.5 leading-relaxed">
            Pair a phone, tablet, or laptop with a short-lived code. Revoke anytime.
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
        {#if pairedDeviceName}
          <PairingReady name={pairedDeviceName} firstDrop={pairedDevice?.name === pairedDeviceName ? firstDrop : null}
            {onShow} onError={onToast} />

          {#if inTauri && !hostSettings.keep_running_in_background && !backgroundPromptDismissed}
            <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/65 p-3.5 space-y-2.5">
              <div>
                <div class="text-xs font-medium text-[var(--ink-primary)]">
                  Keep wzyrm available in the background?
                </div>
                <p class="text-[11px] text-[var(--ink-muted)] mt-0.5 leading-relaxed">
                  Closing the window will keep your hub running quietly in the menu bar and start automatically at login.
                </p>
              </div>
              <div class="flex items-center gap-2">
                <button
                  type="button"
                  disabled={savingBackgroundHost}
                  onclick={handleEnableBackgroundHost}
                  class="h-7 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
                >
                  {savingBackgroundHost ? 'Enabling…' : 'Enable'}
                </button>
                <button
                  type="button"
                  onclick={() => (backgroundPromptDismissed = true)}
                  class="h-7 px-2.5 rounded-md text-xs text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
                >
                  Later
                </button>
              </div>
            </div>
          {/if}

          <div class="flex items-center justify-end gap-2">
            <button
              type="button"
              onclick={() => {
                pairedDeviceName = null;
                session = null;
                void startNewPairingSession();
              }}
              class="h-8 px-3 rounded-lg border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] transition cursor-pointer"
            >
              Pair another
            </button>
            <button
              type="button"
              onclick={onClose}
              class="h-8 px-3.5 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer"
            >
              Done
            </button>
          </div>
        {:else if effectiveRequest}
          <div
            data-pairing-approval="true"
            class="rounded-xl border border-[var(--accent-border)] bg-[var(--accent-soft)]/50 p-5 text-center space-y-3"
          >
            <div class="text-[15px] font-semibold text-[var(--ink-primary)]">
              Allow {effectiveRequest.device_name}?
            </div>
            <p class="text-xs text-[var(--ink-secondary)]">
              Confirm both devices show the same 6-digit code
            </p>
            <div
              data-pairing-code="true"
              class="inline-block px-5 py-2.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] font-mono-meta text-[24px] font-semibold tracking-[0.12em] text-[var(--ink-primary)] tabular-nums"
            >
              {effectiveRequest.verify_code}
            </div>
            {#if effectiveRequest.device_platform}
              <div class="font-mono-meta text-[11px] text-[var(--ink-muted)]">
                {effectiveRequest.device_platform}
              </div>
            {/if}
            <div class="pt-1 flex items-center justify-center gap-2">
              <button
                type="button"
                data-pairing-deny="true"
                disabled={approvalBusy}
                onclick={handleDeny}
                class="h-8 px-4 rounded-lg border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer disabled:opacity-50"
              >
                Deny
              </button>
              <button
                type="button"
                data-pairing-allow="true"
                disabled={approvalBusy}
                onclick={handleApprove}
                class="h-8 px-5 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
              >
                {approvalBusy ? 'Allowing…' : 'Allow'}
              </button>
            </div>
          </div>
        {:else}
          <div class="grid grid-cols-2 gap-2">
            <button
              type="button"
              onclick={() => (targetKind = 'phone')}
              class={`p-2.5 rounded-lg border text-left transition cursor-pointer flex items-center gap-2.5 ${
                targetKind === 'phone'
                  ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                  : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)]'
              }`}
            >
              <Icon
                name="smartphone"
                size={15}
                class={targetKind === 'phone' ? 'text-[var(--accent)]' : 'text-[var(--ink-secondary)]'}
              />
              <span class="text-[12.5px] font-medium text-[var(--ink-primary)]">Phone or tablet</span>
            </button>

            <button
              type="button"
              onclick={() => (targetKind = 'computer')}
              class={`p-2.5 rounded-lg border text-left transition cursor-pointer flex items-center gap-2.5 ${
                targetKind === 'computer'
                  ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                  : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)]'
              }`}
            >
              <Icon
                name="laptop"
                size={15}
                class={targetKind === 'computer' ? 'text-[var(--accent)]' : 'text-[var(--ink-secondary)]'}
              />
              <span class="text-[12.5px] font-medium text-[var(--ink-primary)]">Another computer</span>
            </button>
          </div>

          <div
            data-pair-transport-tabs="true"
            class="grid grid-cols-2 gap-1 p-1 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-xs"
          >
            <button
              type="button"
              data-pair-mode-tailscale="true"
              onclick={() => (pairTransport = 'tailscale')}
              class={`h-7 rounded-md font-medium transition cursor-pointer flex items-center justify-center gap-1.5 ${
                pairTransport === 'tailscale'
                  ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] border border-[var(--border-subtle)]'
                  : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
              }`}
            >
              <Icon name="globe" size={12} />
              <span>Anywhere (Tailscale)</span>
            </button>
            <button
              type="button"
              data-pair-mode-wifi="true"
              onclick={() => void selectWifiTransport()}
              class={`h-7 rounded-md font-medium transition cursor-pointer flex items-center justify-center gap-1.5 ${
                pairTransport === 'wifi'
                  ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] border border-[var(--border-subtle)]'
                  : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
              }`}
            >
              <Icon name="server" size={12} />
              <span>Local Wi-Fi</span>
            </button>
          </div>

          {#if pairTransport === 'wifi'}
            <div
              data-wifi-discovery-bar="true"
              class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 px-3 py-2.5 space-y-2"
            >
              <div class="flex items-center justify-between gap-2">
                <div class="min-w-0">
                  <div class="text-xs font-medium text-[var(--ink-primary)] flex items-center gap-1.5">
                    <span
                      class={`w-1.5 h-1.5 rounded-full shrink-0 ${
                        lanDiscoveryEnabled ? 'bg-[var(--status-ok)]' : 'bg-[var(--ink-muted)]'
                      }`}
                    ></span>
                    <span>Discoverable on local Wi-Fi</span>
                  </div>
                  <div class="text-[11px] text-[var(--ink-muted)] mt-0.5">
                    {#if lanDiscoveryEnabled}
                      Open wzyrm on your {targetKind === 'phone' ? 'phone' : 'other computer'} on the same Wi-Fi to pair in one tap — no Tailscale required.
                    {:else}
                      Turn on so nearby devices on your Wi-Fi can discover this hub.
                    {/if}
                  </div>
                </div>
                <input
                  type="checkbox"
                  data-lan-discovery-toggle="true"
                  disabled={togglingLanDiscovery}
                  checked={lanDiscoveryEnabled}
                  onchange={() => void handleToggleLanDiscovery(!lanDiscoveryEnabled)}
                  class="accent-[var(--accent)] cursor-pointer shrink-0"
                  aria-label="Discoverable on local Wi-Fi"
                />
              </div>
              {#if localLanUrl}
                <div class="font-mono-meta text-[10.5px] text-[var(--ink-secondary)] truncate">
                  Local address: {localLanUrl}
                </div>
              {/if}
            </div>
          {/if}

          {#if !canShowQrMode}
            <div class="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-4 space-y-3">
              {#if tailscaleConnectedServeOff}
                <div>
                  <div class="text-[13px] font-medium text-[var(--ink-primary)]">
                    Turn on private access for your devices
                  </div>
                  <p class="text-[11.5px] text-[var(--ink-muted)] mt-1 leading-relaxed">
                    Tailscale is connected on this hub. Enable private HTTPS so your {targetKind === 'phone' ? 'phone' : 'other computer'} can reach your library from anywhere.
                  </p>
                </div>

                <div class="flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    data-enable-private-access="true"
                    disabled={tailscaleBusy}
                    onclick={handleEnablePrivateAccess}
                    class="h-8 px-3.5 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium inline-flex items-center gap-1.5 transition cursor-pointer disabled:opacity-50"
                  >
                    <Icon name="globe" size={13} />
                    <span>{tailscaleBusy ? 'Enabling…' : 'Enable private access'}</span>
                  </button>

                  {#if pendingBrowserUrl}
                    <button
                      type="button"
                      onclick={() => openExternalUrl(pendingBrowserUrl!)}
                      class="h-8 px-3 rounded-lg border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition cursor-pointer"
                    >
                      <Icon name="external-link" size={12} />
                      <span>{pendingBrowserLabel}</span>
                    </button>
                  {/if}
                </div>
              {:else}
                <div>
                  <div class="text-[13px] font-medium text-[var(--ink-primary)]">
                    Connect securely across your devices
                  </div>
                  <p class="text-[11.5px] text-[var(--ink-muted)] mt-1 leading-relaxed">
                    Start wzyrm's built-in private Tailscale link so your {targetKind === 'phone' ? 'phone' : 'laptop'} can pair without opening router ports or touching a terminal.
                  </p>
                </div>

                <div class="flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    data-start-builtin-tailscale="true"
                    disabled={tailscaleBusy}
                    onclick={handleStartBuiltInTailscale}
                    class="h-8 px-3.5 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium inline-flex items-center gap-1.5 transition cursor-pointer disabled:opacity-50"
                  >
                    <Icon name="globe" size={13} />
                    <span>{tailscaleBusy ? 'Starting…' : 'Continue with built-in Tailscale'}</span>
                  </button>

                  {#if pendingBrowserUrl}
                    <button
                      type="button"
                      onclick={() => openExternalUrl(pendingBrowserUrl!)}
                      class="h-8 px-3 rounded-lg border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition cursor-pointer"
                    >
                      <Icon name="external-link" size={12} />
                      <span>{pendingBrowserLabel}</span>
                    </button>
                  {/if}
                </div>

                <div class="flex items-center justify-between gap-2 pt-1 text-[11px] text-[var(--ink-muted)]">
                  <a
                    href="https://tailscale.com/download"
                    target="_blank"
                    rel="noopener noreferrer"
                    class="hover:text-[var(--ink-primary)] hover:underline inline-flex items-center gap-1"
                  >
                    <span>Or install Tailscale app</span>
                    <Icon name="external-link" size={10} />
                  </a>
                  <button
                    type="button"
                    data-pair-local-fallback="true"
                    onclick={() => void selectWifiTransport()}
                    class="hover:text-[var(--ink-primary)] hover:underline cursor-pointer"
                  >
                    Pair on local Wi-Fi
                  </button>
                </div>
              {/if}

              {#if tailscaleConnectedServeOff}
                <div class="pt-1 flex justify-end">
                  <button
                    type="button"
                    data-pair-local-fallback="true"
                    onclick={() => void selectWifiTransport()}
                    class="text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:underline cursor-pointer"
                  >
                    Pair on local Wi-Fi instead
                  </button>
                </div>
              {/if}

              {#if tailscaleError}
                <div class="p-2 rounded-md bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-[11.5px] text-[var(--status-danger)]">
                  {tailscaleError}
                </div>
              {/if}
            </div>
          {:else}
            <div class="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/45 p-4 flex flex-col items-center text-center space-y-3">
              {#if loadingSession && !session}
                <div class="py-12 flex items-center gap-2 text-xs text-[var(--ink-muted)]">
                  <svg class="w-3.5 h-3.5 wzyrm-spin" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.2" stroke-width="1.5" />
                    <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                  </svg>
                  <span class="font-mono-meta">Creating pairing code…</span>
                </div>
              {:else if session && qrData}
                <div class="p-2.5 rounded-xl bg-white border border-[var(--border-subtle)]">
                  <svg
                    data-pair-qr="true"
                    viewBox={`0 0 ${qrData.viewBoxSize} ${qrData.viewBoxSize}`}
                    width="184"
                    height="184"
                    shape-rendering="crispEdges"
                    role="img"
                    aria-label="QR code to pair a new device"
                    class="block"
                  >
                    <rect width={qrData.viewBoxSize} height={qrData.viewBoxSize} fill="#ffffff" />
                    <path d={qrData.path} fill="#111111" />
                  </svg>
                </div>

                <div class="space-y-1">
                  <div class="text-[13px] font-medium text-[var(--ink-primary)]">
                    {targetKind === 'phone'
                      ? 'Scan with your phone camera'
                      : 'Open this link on your other computer'}
                  </div>
                  <div class="font-mono-meta text-[11px] text-[var(--ink-muted)]">
                    {#if remainingSec > 0}
                      Waiting for your {targetKind === 'phone' ? 'phone' : 'computer'}… · expires in {formatCountdown(remainingSec)}
                    {:else}
                      Pairing link expired
                    {/if}
                  </div>
                </div>

                <div class="w-full flex items-center justify-center gap-2 pt-0.5">
                  <button
                    type="button"
                    data-copy-pair-link="true"
                    onclick={copyPairingLink}
                    class="h-8 px-3 rounded-lg border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition cursor-pointer"
                  >
                    <Icon name={copiedLink ? 'check' : 'copy'} size={12} />
                    <span>{copiedLink ? 'Copied pairing link' : 'Copy pairing link'}</span>
                  </button>

                  <button
                    type="button"
                    disabled={loadingSession}
                    onclick={startNewPairingSession}
                    class="h-8 px-2.5 rounded-lg border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1 transition cursor-pointer disabled:opacity-50"
                    title="Generate a fresh QR code"
                  >
                    <Icon name="refresh" size={12} />
                    <span>Refresh</span>
                  </button>
                </div>
              {/if}

              {#if pairTransport === 'wifi' && !tailscaleReady}
                <div class="w-full pt-2 border-t border-[var(--border-hairline)] flex items-center justify-between text-[11px]">
                  <span class="text-[var(--ink-muted)]">Want access away from home?</span>
                  <button
                    type="button"
                    data-upgrade-to-tailscale="true"
                    onclick={() => (pairTransport = 'tailscale')}
                    class="text-[var(--accent)] hover:text-[var(--accent-hover)] hover:underline font-medium cursor-pointer"
                  >
                    Enable access from anywhere
                  </button>
                </div>
              {/if}

              {#if sessionError}
                <div class="w-full p-2.5 rounded-md bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-xs text-[var(--status-danger)] flex items-center justify-between gap-2">
                  <span class="text-left">{sessionError}</span>
                  <button
                    type="button"
                    onclick={startNewPairingSession}
                    class="px-2 py-0.5 rounded-sm bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium cursor-pointer shrink-0"
                  >
                    Retry
                  </button>
                </div>
              {/if}
            </div>
          {/if}
        {/if}
      </div>
    </div>
  </div>
{/if}
