<script lang="ts">
  import PairingCode from './PairingCode.svelte';
  import { autofocus, escape, focusPanel, overlayDrag } from '../lib/focus';
  import PairingReady from './PairingReady.svelte';
  import type { Item, PairedDevice } from '../lib/types';
  import { onDestroy, tick } from 'svelte';
  import type { NearbyHub, StatusResponse } from '../lib/types';
  import {
    discoverNearbyHubs,
    getAuthToken,
    getEffectiveHubUrl,
    getHubBaseUrl,
    isLoopbackHub,
    normalizeHubUrl,
    setAuthToken,
    setHubBaseUrl,
    testHubConnection
  } from '../lib/api';
  import {
    formatPairingCodeInput,
    formatShortHubAddress,
    mergeDiscoveredHubs,
    normalizePairingCode,
    parsePairingLink
  } from '../lib/pairing';
  import {
    joinPairing,
    PairingError,
    probeTailscaleUpgrade,
    type PairingConfirmation,
    type PairingTarget
  } from '../lib/pairingClient';
  import { detectDefaultDevice } from '../lib/format';
  import {
    checkLocalHub,
    copyNativeText,
    discoverTailscaleHubs,
    isTauri,
    revealInFinder,
    setHubConfig,
    startLocalHub,
    type LocalHubStatus
  } from '../lib/native';
  import {
    extractErrorMessage,
    formatLocalHubException,
    formatLocalHubStatusError,
    localHubLogRevealLabel,
    localHubPresentation,
    verifyLocalHubConnection
  } from '../lib/localHub';
  import Icon from './Icon.svelte';

  let {
    open,
    pairedDevice,
    firstDrop,
    onShow,
    initialMode = null,
    initialNearbyHub = null,
    localItemCount = 0,
    currentLibraryId = null,
    status,
    wsConnected,
    onTransferLocalItems,
    onOpenAddDevice,
    onClose,
    onConnected
  }: {
    open: boolean;
    pairedDevice: PairedDevice | null;
    firstDrop: Item | null;
    onShow: (item: Item) => void;
    initialMode?: 'local' | 'remote' | null;
    initialNearbyHub?: NearbyHub | null;
    localItemCount?: number;
    currentLibraryId?: string | null;
    status: StatusResponse | null;
    wsConnected: boolean;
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
  const revealLogLabel = localHubLogRevealLabel();
  let mode = $state<SetupMode>('local');
  let urlInput: HTMLInputElement | undefined = $state();
  let tokenInput: HTMLInputElement | undefined = $state();
  let codeInput: HTMLInputElement | undefined = $state();
  let errorEl: HTMLDivElement | undefined = $state();
  let remoteUrl = $state('');
  let remoteToken = $state('');
  let pairingCode = $state('');
  let showTokenField = $state(false);
  let showCodeField = $state(false);
  let approvalTargetUrl = $state<string | null>(null);
  let bringLocalItems = $state(false);
  let busy = $state(false);
  let startingLocal = $state(false);
  let slowStart = $state(false);
  let errorMsg = $state<string | null>(null);
  let errorDetail = $state<string | null>(null);
  let errorLogPath = $state<string | null>(null);
  let logActionFeedback = $state<string | null>(null);
  let successMsg = $state<string | null>(null);
  let localProbe = $state<LocalHubStatus | null>(null);

  let nearbyHubs = $state<NearbyHub[]>([]);
  let scanningNearby = $state(false);
  let confirmation = $state<PairingConfirmation | null>(null);
  let pairing: AbortController | null = null;
  let localAbort: AbortController | null = null;
  let probeSeq = 0;
  let localActionSeq = 0;
  let closeTimer: ReturnType<typeof setTimeout> | undefined;
  let slowStartTimer: ReturnType<typeof setTimeout> | undefined;
  let startingPollTimer: ReturnType<typeof setTimeout> | undefined;
  let logFeedbackTimer: ReturnType<typeof setTimeout> | undefined;

  function clearError() {
    errorMsg = null;
    errorDetail = null;
    errorLogPath = null;
    logActionFeedback = null;
    clearTimeout(logFeedbackTimer);
  }

  function stopLocalWork() {
    probeSeq++;
    localActionSeq++;
    localAbort?.abort();
    localAbort = null;
    clearTimeout(slowStartTimer);
    clearTimeout(startingPollTimer);
    startingLocal = false;
    slowStart = false;
  }

  function stopPairing() {
    pairing?.abort();
    pairing = null;
    confirmation = null;
    busy = false;
  }

  onDestroy(() => {
    stopLocalWork();
    stopPairing();
    clearTimeout(closeTimer);
    clearTimeout(logFeedbackTimer);
  });

  $effect(() => {
    if (open && errorMsg && errorEl) {
      errorEl.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    }
  });

  function detectClientPlatform(): string {
    if (typeof navigator === 'undefined') return 'Desktop';
    const ua = navigator.userAgent || '';
    if (/Mac/i.test(ua)) return 'macOS';
    if (/Win/i.test(ua)) return 'Windows';
    if (/Linux/i.test(ua)) return 'Linux';
    return 'Desktop';
  }

  async function scanNearbyHubs() {
    if (scanningNearby) return;
    scanningNearby = true;
    try {
      const [apiRes, nativeTsHubs] = await Promise.all([
        discoverNearbyHubs().catch(() => null),
        inTauri ? discoverTailscaleHubs(currentLibraryId).catch(() => []) : Promise.resolve([])
      ]);
      nearbyHubs = mergeDiscoveredHubs(apiRes?.hubs ?? [], nativeTsHubs, currentLibraryId);
    } catch {
      nearbyHubs = [];
    } finally {
      scanningNearby = false;
    }
  }

  async function finishRemoteConnection(
    sourceBaseUrl: string,
    sourceToken: string | null,
    differentLibrary: boolean,
    hubName?: string,
    upgradedToTailscale = false
  ) {
    const transfer = bringLocalItems && canBringLocalItems && differentLibrary ? onTransferLocalItems : undefined;
    await onConnected();
    const baseMsg = upgradedToTailscale
      ? 'Connected over Tailscale — works anywhere'
      : hubName
        ? `Connected to ${hubName}`
        : 'Connected';
    try {
      const count = await transfer?.({ sourceBaseUrl, sourceToken });
      successMsg = count
        ? `${baseMsg}, and brought ${count} local ${count === 1 ? 'item' : 'items'} along.`
        : `${baseMsg}.`;
      closeTimer = setTimeout(onClose, upgradedToTailscale ? 1100 : 450);
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Could not copy local items.';
    }
  }

  async function startPairing(target: PairingTarget) {
    stopPairing();
    const ctrl = new AbortController();
    pairing = ctrl;
    busy = true;
    clearError();
    successMsg = null;
    remoteUrl = target.hubUrl;
    remoteToken = '';
    showTokenField = false;
    try {
      const claimed = await joinPairing(target, {
        device_name: detectDefaultDevice(),
        device_kind: inTauri ? 'desktop' : 'web',
        device_platform: detectClientPlatform()
      }, ctrl.signal, (step) => {
        confirmation = step;
        busy = step.approved;
      });
      if (ctrl.signal.aborted) return;

      const upgradedUrl = await probeTailscaleUpgrade(
        target.hubUrl,
        claimed.tailscale_url,
        claimed.library_id,
        claimed.session_token,
        ctrl.signal
      );
      if (ctrl.signal.aborted) return;

      const finalUrl = upgradedUrl ?? target.hubUrl;
      await connectRemote(
        finalUrl,
        claimed.session_token,
        confirmation?.name,
        ctrl.signal,
        claimed.library_id,
        Boolean(upgradedUrl)
      );
    } catch (err) {
      if (!ctrl.signal.aborted) {
        if (err instanceof PairingError && err.status === 403) {
          approvalTargetUrl = normalizeHubUrl(target.hubUrl);
          showCodeField = true;
          errorMsg = err.message;
          await tick();
          if (codeInput) autofocus(codeInput);
        } else {
          errorMsg = err instanceof Error ? err.message : 'Could not connect to the hub.';
        }
      }
    } finally {
      if (pairing === ctrl) stopPairing();
    }
  }

  function pasteAddress(event: ClipboardEvent) {
    const raw = event.clipboardData?.getData('text/plain');
    if (!raw) return;
    const link = parsePairingLink(normalizeHubUrl(raw));
    if (!link) return;
    event.preventDefault();
    event.stopPropagation();
    if (!busy) void startPairing(link);
  }

  const isCurrentlyLocal = $derived(open && isLoopbackHub(getEffectiveHubUrl()));
  const localAddressDisplay = $derived(
    localProbe?.url || (isCurrentlyLocal ? getEffectiveHubUrl() : 'http://127.0.0.1:7433')
  );
  const localView = $derived(
    localHubPresentation({
      inTauri,
      probe: localProbe,
      wsConnected,
      isCurrentlyLocal,
      starting: startingLocal,
      connecting: busy && mode === 'local',
      slowStart
    })
  );

  const canBringLocalItems = $derived(
    isCurrentlyLocal && localItemCount >= 1 && localItemCount <= 50 && Boolean(onTransferLocalItems)
  );

  async function refreshLocalProbe() {
    if (!open || !inTauri || !isCurrentlyLocal || busy) return;
    clearTimeout(startingPollTimer);
    const seq = ++probeSeq;
    const res = await checkLocalHub();
    if (!open || seq !== probeSeq || busy || !isCurrentlyLocal) return;
    if (res && !isLoopbackHub(res.url)) return;
    localProbe = res;
    if (res?.reachable && mode === 'local') clearError();
    if (res && !res.reachable && res.running_managed) {
      startingPollTimer = setTimeout(() => {
        if (open && seq === probeSeq && !busy && isCurrentlyLocal) void refreshLocalProbe();
      }, 1000);
    }
  }

  async function handleRevealLog() {
    if (!errorLogPath) return;
    const path = errorLogPath;
    try {
      await revealInFinder(path);
    } catch {
      try {
        await copyNativeText(path);
        logActionFeedback = 'Copied log path';
        clearTimeout(logFeedbackTimer);
        logFeedbackTimer = setTimeout(() => { logActionFeedback = null; }, 2200);
      } catch {
        logActionFeedback = path;
      }
    }
  }

  let wasOpen = false;
  let prevLiveLocal = false;
  $effect(() => {
    if (open && !wasOpen) {
      wasOpen = true;
      prevLiveLocal = wsConnected && isCurrentlyLocal;
      clearError();
      successMsg = null;
      bringLocalItems = false;
      approvalTargetUrl = null;
      pairingCode = '';
      showCodeField = false;
      stopLocalWork();
      stopPairing();
      mode = initialMode ?? (isCurrentlyLocal ? 'local' : 'remote');
      remoteUrl = isCurrentlyLocal ? '' : getHubBaseUrl();
      remoteToken = remoteUrl ? getAuthToken() || '' : '';
      showTokenField = Boolean(remoteToken);

      localProbe = null;
      if (inTauri && isCurrentlyLocal) {
        void refreshLocalProbe();
      }
      void scanNearbyHubs();
      if (initialNearbyHub) {
        mode = 'remote';
        void startPairing({ hubUrl: initialNearbyHub.url, transport: initialNearbyHub.transport });
      }
    } else if (!open && wasOpen) {
      wasOpen = false;
      prevLiveLocal = false;
      clearTimeout(closeTimer);
      clearError();
      stopLocalWork();
      stopPairing();
    }
  });

  $effect(() => {
    const liveLocal = open && wsConnected && isCurrentlyLocal;
    if (liveLocal && !prevLiveLocal && wasOpen && mode === 'local' && !busy) {
      clearError();
      void refreshLocalProbe();
    }
    prevLiveLocal = liveLocal;
  });

  async function handleUseThisComputer() {
    if (busy) return;
    probeSeq++;
    clearTimeout(startingPollTimer);
    clearTimeout(slowStartTimer);
    localAbort?.abort();
    const ctrl = new AbortController();
    localAbort = ctrl;
    const seq = ++localActionSeq;
    const needsStart = inTauri && !localProbe?.reachable && !(isCurrentlyLocal && wsConnected);

    busy = true;
    startingLocal = needsStart;
    slowStart = false;
    clearError();
    successMsg = null;

    if (needsStart) {
      slowStartTimer = setTimeout(() => {
        if (open && seq === localActionSeq && startingLocal) slowStart = true;
      }, 3500);
    }

    try {
      if (inTauri) {
        const probe = await startLocalHub();
        if (!open || seq !== localActionSeq || ctrl.signal.aborted) return;
        localProbe = probe;
        startingLocal = false;
        slowStart = false;
        clearTimeout(slowStartTimer);

        if (!probe.reachable) {
          const formatted = formatLocalHubStatusError(probe);
          errorMsg = formatted.summary;
          errorDetail = formatted.detail;
          errorLogPath = formatted.logPath;
          if (probe.running_managed && isCurrentlyLocal) {
            const pollSeq = ++probeSeq;
            startingPollTimer = setTimeout(() => {
              if (open && pollSeq === probeSeq && !busy && isCurrentlyLocal) void refreshLocalProbe();
            }, 1000);
          }
          return;
        }

        const localCheck = await verifyLocalHubConnection(probe.url, testHubConnection, {
          signal: ctrl.signal
        });
        if (!open || seq !== localActionSeq || ctrl.signal.aborted) return;
        if (!localCheck.ok) {
          errorMsg = localCheck.error || 'Could not open your local library.';
          errorDetail = null;
          errorLogPath = probe.log_path?.trim() || null;
          return;
        }

        const libraryId = localCheck.status?.hub?.library_id ?? probe.library_id ?? null;
        await setHubConfig(probe.url, null, true, libraryId, null);
        if (!open || seq !== localActionSeq || ctrl.signal.aborted) return;
        setHubBaseUrl(probe.url);
      } else {
        setHubBaseUrl('');
      }

      setAuthToken(null);
      await onConnected();
      if (!open || seq !== localActionSeq || ctrl.signal.aborted) return;
      successMsg = 'Connected to your local hub.';
      closeTimer = setTimeout(onClose, 450);
    } catch (err) {
      if (!open || seq !== localActionSeq || ctrl.signal.aborted) return;
      const formatted = formatLocalHubException(err, localProbe?.log_path);
      errorMsg = formatted.summary;
      errorDetail = formatted.detail;
      errorLogPath = formatted.logPath;
    } finally {
      clearTimeout(slowStartTimer);
      if (seq === localActionSeq) {
        localAbort = null;
        busy = false;
        startingLocal = false;
        slowStart = false;
      }
    }
  }

  async function connectRemote(
    cleaned: string,
    token: string | null,
    name?: string,
    signal?: AbortSignal,
    expectedLibrary?: string,
    upgradedToTailscale = false
  ) {
    const prevBaseUrl = getEffectiveHubUrl();
    const prevToken = getAuthToken();
    const check = await testHubConnection(cleaned, token, signal);
    if (signal?.aborted || !open) return;
    if (!check.ok) {
      if (check.needsApproval && !token) {
        approvalTargetUrl = cleaned;
        clearError();
        return;
      }
      errorMsg = check.error || 'Could not reach the computer at that address.';
      return;
    }

    const targetLibraryId = check.status?.hub?.library_id ?? null;
    if (expectedLibrary && targetLibraryId !== expectedLibrary) {
      errorMsg = 'The library changed during pairing. Ask for a fresh link.';
      return;
    }
    const isDifferentLibrary =
      Boolean(targetLibraryId && currentLibraryId && targetLibraryId !== currentLibraryId) ||
      Boolean(!currentLibraryId && prevBaseUrl !== cleaned);

    if (inTauri) await setHubConfig(cleaned, token, false, targetLibraryId, null);
    setHubBaseUrl(cleaned);
    setAuthToken(token);
    confirmation = null;
    approvalTargetUrl = null;
    await finishRemoteConnection(prevBaseUrl, prevToken, isDifferentLibrary, name, upgradedToTailscale);
  }

  function validateHubAddress(raw: string): string | null {
    const cleaned = normalizeHubUrl(raw);
    try {
      const url = new URL(cleaned);
      if (/^[a-z][\w+.-]*:\/\//i.test(raw.trim()) && !/^https?:\/\//i.test(raw.trim())) return null;
      if (
        !/^https?:$/.test(url.protocol) ||
        url.username ||
        url.password ||
        url.search ||
        url.hash ||
        url.pathname === '/pair' ||
        url.port === '0' ||
        /\\|\s/.test(cleaned)
      ) {
        return null;
      }
      return cleaned;
    } catch {
      return null;
    }
  }

  async function handleConnectRemote(e: SubmitEvent) {
    e.preventDefault();
    if (busy) return;
    const normalized = normalizeHubUrl(remoteUrl);
    const link = parsePairingLink(normalized);
    if (link) return startPairing(link);

    const cleaned = validateHubAddress(remoteUrl);
    if (!cleaned) {
      errorMsg = 'Enter a hub address or paste a complete pairing link.';
      return;
    }

    if ((showCodeField || approvalTargetUrl) && pairingCode.trim()) {
      const digits = normalizePairingCode(pairingCode);
      if (!digits) {
        errorMsg = 'Enter the 6-digit code shown in Add a device.';
        return;
      }
      return startPairing({ hubUrl: cleaned, verifyCode: digits });
    }

    busy = true;
    clearError();
    successMsg = null;
    try {
      await connectRemote(cleaned, remoteToken.trim() || null);
    } catch (err) {
      errorMsg = extractErrorMessage(err, 'Connection failed');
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
    <button type="button" aria-label="Close" onclick={onClose} use:overlayDrag class="fixed inset-0 cursor-default"></button>

    <div
      data-wzyrm-part="modal"
      data-wzyrm-kind="onboarding"
      data-onboarding-modal="true"
      tabindex="-1"
      use:focusPanel
      use:escape={onClose}
      class="relative z-10 w-full max-w-[500px] rounded-[var(--radius-overlay)] bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden flex flex-col max-h-[88vh] animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <div data-tauri-drag-region class="px-5 pt-5 pb-3 flex items-start justify-between gap-3">
        <span class="brand-mark size-8" aria-hidden="true"></span>
        <div class="min-w-0 flex-1">
          <h2 class="text-[17px] font-semibold tracking-[-0.02em] text-[var(--ink-primary)]">
            Connect Your Hub
          </h2>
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
            disabled={busy}
            onclick={() => {
              stopPairing();
              mode = 'local';
              clearError();
            }}
            class={`p-3 rounded-lg border text-left transition cursor-pointer disabled:opacity-60 ${
              mode === 'local'
                ? 'border-[var(--accent)] bg-[var(--accent-soft)]'
                : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)]'
            }`}
          >
            <div class="flex items-center justify-between mb-1.5">
              <Icon name="server" size={16} class={mode === 'local' ? 'text-[var(--accent)]' : 'text-[var(--ink-secondary)]'} />
              {#if localView.showGreenDot}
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
            disabled={busy}
            onclick={() => {
              if (mode === 'remote' && urlInput) autofocus(urlInput, 'select');
              mode = 'remote';
              clearError();
            }}
            class={`p-3 rounded-lg border text-left transition cursor-pointer disabled:opacity-60 ${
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
              Pair over Tailscale or Local Wi-Fi
            </div>
          </button>
        </div>

        {#if mode === 'local'}
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3.5 space-y-3">
            <div class="flex items-center justify-between gap-2 text-xs">
              <span class="text-[var(--ink-secondary)]">Local hub address</span>
              <code class="font-mono-meta text-[11px] text-[var(--ink-primary)]">{localAddressDisplay}</code>
            </div>

            {#if localView.statusText}
              <div class="text-[11.5px] text-[var(--ink-muted)] space-y-1" aria-live="polite">
                <div class="flex items-center gap-1.5">
                  {#if localView.state === 'starting'}
                    <svg class="w-3 h-3 wzyrm-spin shrink-0 text-[var(--ink-secondary)]" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                      <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.25" stroke-width="1.6" />
                      <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
                    </svg>
                  {:else}
                    <Icon
                      name={localView.state === 'ready' ? 'check-circle' : 'alert-circle'}
                      size={13}
                      class={localView.state === 'ready' ? 'text-[var(--status-ok-ink)]' : 'text-[var(--status-warn-ink)]'}
                    />
                  {/if}
                  <span>{localView.statusText}</span>
                </div>
                {#if localView.hintText}
                  <div class="pl-[18px] text-[11px] text-[var(--ink-muted)]">
                    {localView.hintText}
                  </div>
                {/if}
              </div>
            {/if}

            <button
              type="button"
              disabled={busy}
              onclick={handleUseThisComputer}
              class="w-full py-2 px-3 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
            >
              {localView.buttonLabel}
            </button>
          </div>
        {:else}
          {#if confirmation}
            <div
              data-nearby-verify-card="true"
              aria-live="polite"
              class="rounded-lg border border-[var(--border-hairline)] bg-[var(--bg-subtle)] p-4 text-center space-y-2.5"
            >
              <div class="text-[13.5px] font-semibold text-[var(--ink-primary)]">
                {confirmation.approved ? 'Connecting to' : 'Confirm on'} {confirmation.name}
              </div>
              <p class="text-[11.5px] text-[var(--ink-secondary)]">
                Check that both computers show this code before you approve.
              </p>
              <div
                data-nearby-verify-code="true"
                class="font-mono-meta text-[24px] font-semibold text-[var(--ink-primary)]"
              >
                <PairingCode code={confirmation.code} />
              </div>
              <div class="flex items-center justify-center gap-2 text-[11px] font-mono-meta text-[var(--ink-muted)]">
                <Icon name="clock" size={14} />
                <span>{confirmation.approved ? 'Approved. Opening your library…' : 'Waiting for approval…'}</span>
              </div>
              <div class="pt-1">
                <button
                  type="button"
                  disabled={busy}
                  onclick={stopPairing}
                  class="h-7 px-3 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-xs text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer"
                >
                  Cancel
                </button>
              </div>
            </div>
          {:else}
            {#if scanningNearby || nearbyHubs.length > 0}
              <div
                data-nearby-hubs="true"
                class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3 space-y-2"
              >
                <div class="flex items-center justify-between gap-2">
                  <span class="text-xs font-medium text-[var(--ink-primary)]">Available hubs</span>
                  <button
                    type="button"
                    disabled={scanningNearby}
                    onclick={() => void scanNearbyHubs()}
                    class="text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
                  >
                    <Icon name="refresh" size={11} />
                    <span>{scanningNearby ? 'Scanning…' : 'Scan'}</span>
                  </button>
                </div>

                {#if nearbyHubs.length > 0}
                  <div class="space-y-1.5">
                    {#each nearbyHubs as hub (hub.library_id || hub.url)}
                      {@const isTs = hub.transport === 'tailscale'}
                      <div
                        data-discovered-hub={hub.transport || 'lan'}
                        class="px-2.5 py-2 rounded-md border border-[var(--border-hairline)] bg-[var(--bg-canvas)] flex items-center justify-between gap-2"
                      >
                        <div class="flex items-center gap-2.5 min-w-0 flex-1">
                          <Icon
                            name={hub.role === 'nas' ? 'server' : 'laptop'}
                            size={15}
                            class="text-[var(--ink-secondary)] shrink-0"
                          />
                          <div class="min-w-0 flex-1">
                            <div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
                              <span class="text-xs font-medium text-[var(--ink-primary)] break-words">
                                {hub.name}
                              </span>
                              <span
                                class={`inline-flex items-center gap-1 font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm shrink-0 ${
                                  isTs
                                    ? 'bg-[var(--accent-soft)] text-[var(--accent)]'
                                    : 'bg-[var(--bg-subtle)] text-[var(--ink-muted)]'
                                }`}
                              >
                                <Icon name={isTs ? 'globe' : 'wifi'} size={10} />
                                <span>{hub.role === 'nas' ? (isTs ? 'NAS · Tailscale' : 'NAS · Local Wi-Fi') : (isTs ? 'Tailscale' : 'Local Wi-Fi')}</span>
                              </span>
                            </div>
                            <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate mt-0.5">
                              {formatShortHubAddress(hub.tailscale_url || hub.url)}
                            </div>
                          </div>
                        </div>
                        <button
                          type="button"
                          data-connect-nearby-hub={hub.library_id || hub.url}
                          disabled={busy}
                          onclick={() => void startPairing({ hubUrl: hub.url, transport: hub.transport })}
                          class="h-7 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11px] font-medium transition cursor-pointer disabled:opacity-50 shrink-0"
                        >
                          Connect
                        </button>
                      </div>
                    {/each}
                  </div>
                {:else}
                  <div class="text-[11px] text-[var(--ink-muted)]">
                    Checking Tailscale and Local Wi-Fi…
                  </div>
                {/if}
              </div>
            {/if}

            <form onsubmit={handleConnectRemote} class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3.5 space-y-3">
              <div class="space-y-1">
                <div class="flex items-center justify-between gap-2">
                  <label for="remote-hub-url" class="block text-xs font-medium text-[var(--ink-primary)]">
                    Hub Address
                  </label>
                  {#if !scanningNearby && nearbyHubs.length === 0}
                    <button
                      type="button"
                      onclick={() => void scanNearbyHubs()}
                      class="text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer"
                    >
                      <Icon name="refresh" size={11} />
                      <span>Scan</span>
                    </button>
                  {/if}
                </div>
                <input
                  id="remote-hub-url"
                  bind:this={urlInput}
                  use:autofocus={'select'}
                  bind:value={remoteUrl}
                  disabled={busy}
                  onpaste={pasteAddress}
                  oninput={() => {
                    if (remoteToken && remoteToken === getAuthToken()) remoteToken = '';
                    approvalTargetUrl = null;
                    clearError();
                  }}
                  autocomplete="off"
                  spellcheck="false"
                  placeholder="mac-mini.tailnet.ts.net or link"
                  required
                  class="w-full px-2.5 py-2 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none focus:border-[var(--accent-border)] machine-id"
                />
              </div>

              {#if approvalTargetUrl}
                <div
                  data-hub-approval-options="true"
                  class="rounded-md border border-[var(--border-hairline)] bg-[var(--bg-canvas)] p-3 space-y-2.5"
                >
                  <div class="text-xs text-[var(--ink-secondary)] leading-snug">
                    <span class="font-medium text-[var(--ink-primary)]">{formatShortHubAddress(approvalTargetUrl)}</span> requires approval on your library computer.
                  </div>

                  <button
                    type="button"
                    data-request-hub-access="true"
                    disabled={busy}
                    onclick={() => approvalTargetUrl && void startPairing({ hubUrl: approvalTargetUrl })}
                    class="w-full py-2 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
                  >
                    Request access
                  </button>

                  <div class="pt-2 border-t border-[var(--border-hairline)] space-y-1.5">
                    <label for="remote-pairing-code" class="block text-[11px] text-[var(--ink-muted)]">
                      Or enter the 6-digit code shown in <span class="text-[var(--ink-secondary)] font-medium">Add a device</span>
                    </label>
                    <div class="flex items-center gap-2">
                      <input
                        id="remote-pairing-code"
                        bind:this={codeInput}
                        data-pairing-code-input="true"
                        type="text"
                        inputmode="numeric"
                        autocomplete="one-time-code"
                        maxlength={7}
                        value={pairingCode}
                        disabled={busy}
                        oninput={(e) => {
                          pairingCode = formatPairingCodeInput(e.currentTarget.value);
                          clearError();
                        }}
                        placeholder="482 910"
                        class="flex-1 h-8 px-2.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-xs tracking-[0.1em] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none"
                      />
                      <button
                        type="submit"
                        data-pair-with-code-btn="true"
                        disabled={busy || !normalizePairingCode(pairingCode)}
                        class="h-8 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] transition cursor-pointer disabled:opacity-45 shrink-0"
                      >
                        Pair
                      </button>
                    </div>
                  </div>
                  {#if errorMsg}
                    <div
                      bind:this={errorEl}
                      role="alert"
                      class="p-2.5 rounded-md bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-xs text-[var(--status-danger-ink)]"
                    >
                      {errorMsg}
                    </div>
                  {/if}
                </div>
              {:else}
                {#if showCodeField}
                  <div class="space-y-1">
                    <label for="remote-pairing-code-direct" class="block text-xs font-medium text-[var(--ink-primary)]">
                      6-digit code <span class="text-[var(--ink-muted)] font-normal">(from Add a device)</span>
                    </label>
                    <input
                      id="remote-pairing-code-direct"
                      bind:this={codeInput}
                      data-pairing-code-input="true"
                      type="text"
                      inputmode="numeric"
                      autocomplete="one-time-code"
                      maxlength={7}
                      value={pairingCode}
                      disabled={busy}
                      oninput={(e) => {
                        pairingCode = formatPairingCodeInput(e.currentTarget.value);
                        clearError();
                      }}
                      placeholder="482 910"
                      class="w-full px-2.5 py-1.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-xs tracking-[0.1em] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none"
                    />
                  </div>
                {/if}

                {#if showTokenField}
                  <div class="space-y-1">
                    <label for="remote-hub-token" class="block text-xs font-medium text-[var(--ink-primary)]">
                      Access Token <span class="text-[var(--ink-muted)] font-normal">(optional)</span>
                    </label>
                    <input
                      id="remote-hub-token"
                      bind:this={tokenInput}
                      type="password"
                      bind:value={remoteToken}
                      placeholder="wzyrm_..."
                      class="w-full px-2.5 py-1.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)] machine-id"
                    />
                  </div>
                {/if}

                <div class="flex items-center gap-3 text-[11.5px]">
                  {#if !showCodeField}
                    <button
                      type="button"
                      data-toggle-pairing-code="true"
                      onclick={async () => {
                        showCodeField = true;
                        showTokenField = false;
                        await tick();
                        if (codeInput) autofocus(codeInput);
                      }}
                      class="text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
                    >
                      Enter 6-digit code
                    </button>
                  {/if}
                  {#if !showTokenField}
                    <button
                      type="button"
                      onclick={async () => {
                        showTokenField = true;
                        showCodeField = false;
                        await tick();
                        if (tokenInput) autofocus(tokenInput);
                      }}
                      class="text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
                    >
                      Use access token
                    </button>
                  {/if}
                </div>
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

              {#if !approvalTargetUrl}
                <button
                  type="submit"
                  disabled={busy}
                  class="w-full py-2 px-3 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
                >
                  {busy
                    ? 'Connecting…'
                    : showCodeField && pairingCode.trim()
                      ? 'Pair with code'
                      : 'Connect'}
                </button>
              {/if}
            </form>
          {/if}
        {/if}

        {#if errorMsg && !(mode === 'remote' && !confirmation && approvalTargetUrl)}
          <div bind:this={errorEl} role="alert" class="p-2.5 rounded-lg bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-xs text-[var(--status-danger-ink)] space-y-1.5">
            <div>{errorMsg}</div>
            {#if errorDetail}
              <div class="font-mono-meta text-[11px] opacity-85 break-words">{errorDetail}</div>
            {/if}
            {#if inTauri && errorLogPath}
              <div class="pt-0.5 flex items-center gap-2 text-[11px]">
                <button
                  type="button"
                  onclick={() => void handleRevealLog()}
                  class="font-medium underline underline-offset-2 hover:opacity-80 cursor-pointer"
                >
                  {revealLogLabel}
                </button>
                {#if logActionFeedback}
                  <span class="font-mono-meta opacity-80 truncate">{logActionFeedback}</span>
                {/if}
              </div>
            {/if}
          </div>
        {/if}

        {#if successMsg}
          <div class="p-2.5 rounded-lg bg-[var(--status-ok-soft)] border border-[var(--status-ok)]/30 text-xs text-[var(--status-ok-ink)]">
            {successMsg}
          </div>
        {/if}

        {#if mode === 'local' && isCurrentlyLocal && wsConnected && onOpenAddDevice}
          <div class="pt-3 border-t border-[var(--border-hairline)] space-y-3">
            {#if pairedDevice}
              <PairingReady device={pairedDevice} {firstDrop} {onShow} />
            {/if}
            <button type="button" onclick={() => { onClose(); onOpenAddDevice?.(); }}
              class="h-8 px-3 rounded-md border border-[var(--border-subtle)] hover:bg-[var(--bg-hover)] text-xs font-medium inline-flex items-center gap-2 cursor-pointer">
              <Icon name="qr-code" size={14} />{pairedDevice ? 'Pair another device' : 'Pair a phone or computer'}
            </button>
          </div>
        {/if}
      </div>
    </div>
  </div>
{/if}
