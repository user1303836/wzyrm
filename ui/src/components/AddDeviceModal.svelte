<script lang="ts">
  import { untrack } from 'svelte';
  import { escape, focusPanel, overlayDrag } from '../lib/focus';
  import type {
    Item, PairedDevice, PairingMethod, PairingPollResponse, PairingRequestedEvent, PairingSessionCreated, StatusResponse
  } from '../lib/types';
  import {
    HttpError, approvePairingSession, createPairingSession, denyPairingSession, enableTailscaleServe,
    getDiscoveryConfig, getHubBaseUrl, getPairingSession, isLoopbackHub, startEmbeddedTailscale, updateDiscoveryConfig
  } from '../lib/api';
  import { getHostSettings, isTauri, openExternalUrl, setHostSettings } from '../lib/native';
  import { formatShortHubAddress, pairingCodes, pairingState, retryTailscalePairing } from '../lib/pairing';
  import { generateQrCode } from '../lib/qr';
  import PairingCode from './PairingCode.svelte';
  import PairingReady from './PairingReady.svelte';
  import Icon from './Icon.svelte';

  type ModalSession = PairingPollResponse & {
    transport?: string;
    tailscale_user?: string;
  };

  let {
    open, pairedDevice, firstDrop, onShow, status, pendingRequest = null, onClose, onRefreshStatus,
    onPaired, onDismissPendingRequest, onToast
  }: {
    open: boolean;
    pairedDevice: PairedDevice | null;
    firstDrop: Item | null;
    onShow: (item: Item) => void;
    status: StatusResponse | null;
    pendingRequest?: PairingRequestedEvent | null;
    onClose: () => void;
    onRefreshStatus: (force?: boolean) => Promise<void>;
    onPaired: (device: PairedDevice) => void;
    onDismissPendingRequest: (id: string) => void;
    onToast: (msg: string) => void;
  } = $props();

  const desktop = isTauri();
  const codes = pairingCodes(createPairingSession, denyPairingSession);
  let method = $state<PairingMethod | null>(null);
  let link = $state.raw<PairingSessionCreated | null>(null);
  let session = $state.raw<ModalSession | null>(null);
  let connected = $state.raw<PairedDevice | null>(null);
  let loading = $state(false);
  let deciding = $state(false);
  let error = $state('');
  let action = $state('');
  let copiedField = $state<'link' | 'address' | 'code' | null>(null);
  let manualCopy = $state(false);
  let remaining = $state(0);
  let lanEnabled = $state(false);
  let updatingLan = $state(false);
  let progress = $state('');
  let consent = $state('');
  let offerBackground = $state(false);
  let savingBackground = $state(false);
  let revision = 0;
  let lanRevision = 0;
  let copyTimer: ReturnType<typeof setTimeout>;
  let retryTimer: ReturnType<typeof setTimeout>;

  const phase = $derived(connected ? 'connected' : session && pairingState(session.status));
  const watchingId = $derived(open && (phase === 'waiting' || phase === 'approved') ? session?.id : null);
  const deadline = $derived(watchingId && session?.expires_at ? Date.parse(session.expires_at) : 0);
  const browserUrl = $derived(action === 'connect_tailscale' ? consent || status?.tailscale?.auth_url :
    action === 'enable_serve' ? consent : '');
  const computer = $derived(session?.device_kind === 'desktop');
  const choosing = $derived(!connected && (!session || session.status === 'waiting'));
  const shortAddress = $derived(link ? formatShortHubAddress(link.pair_url) : '');
  const peerContext = $derived.by(() => {
    if (!session) return null;
    const parts: string[] = [];
    if (session.transport === 'tailscale' || session.tailscale_user) {
      parts.push(session.tailscale_user ? `Tailscale · ${session.tailscale_user}` : 'Tailscale');
    } else if (session.transport === 'lan') {
      parts.push('Local Wi-Fi');
    } else if (session.transport === 'code') {
      parts.push('6-digit code');
    }
    if (session.device_platform) parts.push(session.device_platform);
    return parts.length ? parts.join(' · ') : null;
  });
  const peerIcon = $derived.by((): 'globe' | 'wifi' | 'shield' | null => {
    if (!session) return null;
    if (session.transport === 'tailscale' || session.tailscale_user) return 'globe';
    if (session.transport === 'lan') return 'wifi';
    if (session.transport === 'code') return 'shield';
    return null;
  });
  const qr = $derived.by(() => {
    if (!link || session?.status !== 'waiting') return null;
    try { return generateQrCode(link.pair_url); } catch { return null; }
  });

  function reset(revoke = false) {
    revision++;
    codes.clear(revoke);
    clearTimeout(copyTimer);
    clearTimeout(retryTimer);
    copiedField = null;
    manualCopy = loading = deciding = false;
    action = error = consent = progress = '';
    link = session = connected = method = null;
  }

  $effect(() => {
    if (!open) return;
    reset();
    const config = new AbortController();
    const initial = lanRevision;
    untrack(() => void onRefreshStatus(true));
    getDiscoveryConfig(config.signal).then(result => {
      if (initial === lanRevision) lanEnabled = result.lan_discovery_enabled;
    }).catch(() => {});
    offerBackground = false;
    if (desktop && isLoopbackHub(getHubBaseUrl())) {
      getHostSettings().then(settings => {
        if (!config.signal.aborted) offerBackground = !settings.keep_running_in_background;
      });
    }
    return () => { config.abort(); reset(); };
  });

  async function setLAN(enabled: boolean) {
    lanRevision++;
    updatingLan = true;
    try {
      const res = await updateDiscoveryConfig(enabled);
      lanEnabled = res.lan_discovery_enabled;
    } finally {
      updatingLan = false;
    }
  }

  async function disableLAN() {
    if (method === 'lan') reset(true);
    try {
      await setLAN(false);
    } catch {
      onToast('Couldn’t turn off Local Wi-Fi. Try again on the computer with your library.');
    }
  }

  function choose(next: PairingMethod) {
    reset(true);
    method = next;
    loading = true;
    return prepare(next);
  }

  async function prepare(next: PairingMethod, setup = '', started = Date.now()) {
    const run = revision;
    try {
      if (next === 'lan' && !lanEnabled) await setLAN(true);
      if (revision !== run) return;
      const created = await codes.next(next);
      if (!created || revision !== run) return;
      progress = '';
      link = created;
      session = { id: created.id, status: 'waiting', expires_at: created.expires_at, verify_code: created.verify_code };
      if (next === 'tailscale') void onRefreshStatus(true);
    } catch (err) {
      if (revision !== run) return;
      const problem = err instanceof HttpError ? err.data : null;
      action = String(problem?.action ?? 'retry');
      if (action === 'enable_lan') lanEnabled = false;
      if (next === 'tailscale' && retryTailscalePairing(action, setup, Date.now() - started)) {
        if (action === 'connect_tailscale' && !browserUrl) void onRefreshStatus(true);
        progress = typeof problem?.message === 'string' ? problem.message : 'Checking Tailscale…';
        retryTimer = setTimeout(() => void prepare(next, setup, started), 3000);
        return;
      }
      progress = '';
      if (typeof problem?.message === 'string') error = problem.message;
      else if (err instanceof HttpError && err.status === 403) error = 'Open Add a device on the computer with your library.';
      else if (err instanceof Error && err.name === 'Error') error = err.message;
      else error = 'Couldn’t prepare a pairing link. Check the connection and try again.';
    } finally {
      if (revision === run) loading = false;
    }
  }

  async function enableTailscale() {
    const run = revision;
    const setup = action;
    clearTimeout(retryTimer);
    loading = true;
    error = progress = '';
    try {
      const result = setup === 'enable_serve' ? await enableTailscaleServe() : await startEmbeddedTailscale();
      if (revision !== run) return;
      const info = result.status && 'tailscale' in result.status ? result.status.tailscale : result.status;
      consent = result.consent_url || result.auth_url || result.tailscale?.auth_url || info?.auth_url || '';
      if (consent) void openExternalUrl(consent).catch(() => {});
      // Only the pairing endpoint checks the selected route to this library.
      await prepare('tailscale', result.ok || consent ? setup : '');
    } catch (err) {
      if (revision === run) {
        error = err instanceof HttpError && err.status === 403
          ? 'Start private access on the computer with your library.'
          : 'Couldn’t start Tailscale. Check your connection and try again.';
      }
    } finally {
      if (revision === run) loading = false;
    }
  }

  function acceptRequest(request: PairingRequestedEvent) {
    if (connected || deciding || phase === 'approved') return;
    if (session?.id !== request.id) {
      // Allow incoming 1-click Tailscale or LAN pairing requests whenever we are waiting for a device.
      if (session && session.status !== 'waiting') return;
      reset(true);
    }
    session = {
      ...request,
      status: request.approved_device ? 'approved' : 'requested',
      issued_device_id: request.approved_device?.id
    };
    if (request.approved_device) onDismissPendingRequest(request.id);
  }

  $effect(() => {
    const request = pendingRequest;
    if (open && request) untrack(() => acceptRequest(request));
  });

  function finish(device: PairedDevice) {
    codes.clear(false);
    connected = device;
    error = '';
    link = null;
    if (session) onDismissPendingRequest(session.id);
    if (pairedDevice?.id !== device.id) onPaired(device);
  }

  $effect(() => {
    if (open && phase === 'approved' && pairedDevice && session?.issued_device_id === pairedDevice.id) {
      finish(pairedDevice);
    }
  });

  function updateSession(next: PairingPollResponse) {
    if (next.id !== watchingId || !session) return;
    const state = pairingState(next.status);
    if (state === 'waiting' && session.status !== 'waiting') return;
    if (state === 'connected' && next.issued_device_id) {
      finish(pairedDevice?.id === next.issued_device_id ? pairedDevice : {
        id: next.issued_device_id, name: next.device_name || 'Device', kind: next.device_kind || 'web',
        created_at: next.created_at || '', platform: next.device_platform
      });
      return;
    }
    if (state !== 'waiting') onDismissPendingRequest(next.id);
    const nextTransport = (next as ModalSession).transport || session.transport;
    const nextTsUser = (next as ModalSession).tailscale_user || session.tailscale_user;
    if (
      session.status !== next.status ||
      nextTransport !== session.transport ||
      nextTsUser !== session.tailscale_user
    ) {
      session = {
        ...next,
        transport: nextTransport,
        tailscale_user: nextTsUser
      };
      error = '';
    }
  }

  $effect(() => {
    const id = watchingId;
    if (!id) return;
    const poller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      try {
        const next = await getPairingSession(id!, poller.signal);
        if (!poller.signal.aborted) updateSession(next);
      } catch (err) {
        if (poller.signal.aborted) return;
        if (err instanceof HttpError && [404, 410].includes(err.status) && session) {
          updateSession({ ...session, status: 'expired' });
        }
      }
      if (!poller.signal.aborted) timer = setTimeout(poll, 1500);
    }
    timer = setTimeout(poll, 1500);
    return () => { poller.abort(); clearTimeout(timer); };
  });

  $effect(() => {
    const at = deadline;
    if (!at) return;
    const tick = () => {
      remaining = Math.max(0, Math.ceil((at - Date.now()) / 1000));
      if (!remaining && session) updateSession({ ...session, status: 'expired' });
    };
    untrack(tick);
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  });

  async function decide(allow: boolean) {
    if (!session || deciding) return;
    const current = session;
    const run = revision;
    deciding = true;
    error = '';
    try {
      if (allow) {
        const res = await approvePairingSession(current.id);
        if (run === revision && !connected) {
          updateSession({ ...current, status: 'approved', issued_device_id: res.device.id });
        }
      } else {
        await denyPairingSession(current.id);
        if (run === revision) updateSession({ ...current, status: 'denied' });
      }
    } catch {
      if (run === revision) error = 'Couldn’t update this request. Check the connection and try again.';
    } finally {
      if (run === revision) deciding = false;
    }
  }

  async function copyText(field: 'link' | 'address' | 'code', value: string) {
    if (!link || !value) return;
    const id = link.id;
    try {
      await navigator.clipboard.writeText(value);
      if (id !== link?.id) return;
      copiedField = field;
      clearTimeout(copyTimer);
      copyTimer = setTimeout(() => { copiedField = null; }, 1500);
    } catch {
      if (id === link?.id && field === 'link') manualCopy = true;
    }
  }

  async function keepRunning() {
    savingBackground = true;
    try {
      await setHostSettings({ keepRunningInBackground: true, launchAtLogin: true });
      offerBackground = false;
      onToast('wzyrm will stay open in the background and start at login.');
    } catch {
      onToast('Couldn’t change background settings. Try again in Settings.');
    } finally {
      savingBackground = false;
    }
  }
</script>

{#if open}
  <div class="overlay" role="dialog" aria-modal="true" aria-label="Add a device">
    <button type="button" aria-label="Close" onclick={onClose} use:overlayDrag class="backdrop"></button>
    <div class="panel" data-wzyrm-part="modal" data-wzyrm-kind="add-device" data-add-device-modal="true" tabindex="-1" use:focusPanel use:escape={onClose}>
      <header data-tauri-drag-region>
        <h2>{choosing ? 'Where do you want to use wzyrm?' : 'Add a device'}</h2>
        <button type="button" class="quiet" onclick={onClose} aria-label="Close"><Icon name="x" size={15} /></button>
      </header>

      {#if connected}
        <PairingReady device={connected} firstDrop={pairedDevice?.id === connected.id ? firstDrop : null} {onShow} onError={onToast} />
        {#if offerBackground}
          <button type="button" class="secondary background" disabled={savingBackground} onclick={keepRunning}>
            Run in the background and start at login
          </button>
        {/if}
        <div class="actions end">
          <button type="button" class="quiet" onclick={() => reset()}>Pair another device</button>
          <button type="button" class="primary" onclick={onClose}>Done</button>
        </div>
      {:else if session?.status === 'requested'}
        <section data-pairing-approval="true">
          <h3>Allow {session.device_name || 'this device'} to open your library?</h3>
          {#if peerContext}
            <div class="peer-meta font-mono-meta" data-pairing-peer-meta="true">
              {#if peerIcon}<Icon name={peerIcon} size={12} />{/if}
              <span>{peerContext}</span>
            </div>
          {/if}
          <p>Only approve if you see the same code on your other device.</p>
          <div class="code font-mono-meta" data-pairing-code="true"><PairingCode code={session.verify_code} /></div>
          <div class="actions end">
            <button type="button" class="secondary" data-pairing-deny="true" disabled={deciding} onclick={() => decide(false)}>Deny</button>
            <button type="button" class="primary" data-pairing-allow="true" disabled={deciding} onclick={() => decide(true)}>Approve</button>
          </div>
        </section>
      {:else if phase === 'approved'}
        <section role="status">
          <h3>Approved</h3>
          <p>Finishing setup on your {computer ? 'other computer' : 'phone'}… Keep wzyrm open there.</p>
          <button type="button" class="secondary" disabled={deciding} onclick={() => decide(false)}>Cancel pairing</button>
        </section>
      {:else if phase === 'expired' || phase === 'denied'}
        <section role="status">
          <h3>{phase === 'expired' ? 'This code has expired.' : 'Pairing cancelled.'}</h3>
          <button type="button" class="secondary" onclick={() => method ? choose(method) : reset()}>Start again</button>
        </section>
      {:else}
        <div class="choices" data-pair-transport-tabs="true">
          <button type="button" data-pair-mode-wifi="true" aria-pressed={method === 'lan'} disabled={updatingLan}
            onclick={() => method !== 'lan' && choose('lan')}>
            <Icon name="wifi" size={16} />
            <span><strong>At home or in the studio</strong>Connect devices on the same Wi-Fi network.</span>
            <Icon name={method === 'lan' ? 'check' : 'chevron-right'} size={14} />
          </button>
          <button type="button" data-pair-mode-tailscale="true" aria-pressed={method === 'tailscale'}
            onclick={() => method !== 'tailscale' && choose('tailscale')}>
            <Icon name="globe" size={16} />
            <span><strong>Anywhere</strong>Access your library when you're away from home. Uses Tailscale.</span>
            <Icon name={method === 'tailscale' ? 'check' : 'chevron-right'} size={14} />
          </button>
        </div>
        {#if loading}
          <p class="progress" role="status">{method === 'lan' ? 'Checking Local Wi-Fi…' : 'Checking Tailscale…'}</p>
        {:else if progress}
          <section role="status">
            <p>{action === 'enable_serve' ? 'Approve private access in Tailscale.' : progress} We’ll check again automatically.</p>
            <div class="actions">
              {#if browserUrl}
                <button type="button" class="primary" onclick={() => openExternalUrl(browserUrl!).catch(() => onToast('Couldn’t open Tailscale.'))}>
                  Open Tailscale <Icon name="external-link" size={14} />
                </button>
              {/if}
              <button type="button" class="secondary" onclick={() => choose('tailscale')}>Check again</button>
            </div>
          </section>
        {:else if link}
          <section class="scan">
            {#if qr}
              <div class="qr-frame">
                <svg data-pair-qr="true" role="img" aria-label="Scan to pair this device" width={qr.viewBoxSize * 3.5}
                  viewBox={'0 0 ' + qr.viewBoxSize + ' ' + qr.viewBoxSize} shape-rendering="crispEdges">
                  <rect width="100%" height="100%" fill="var(--qr-ground, #ffffff)" />
                  <path d={qr.path} fill="var(--qr-ink, #111113)" />
                </svg>
              </div>
            {/if}
            <div class="scan-copy">
              <div class="scan-head">
                <h3 role="status">Waiting for device…</h3>
                <time class="font-mono-meta" title="Time remaining">{Math.floor(remaining / 60)}:{String(remaining % 60).padStart(2, '0')}</time>
              </div>
              <p>{qr ? 'Scan with your phone camera.' : 'Open the link on your phone.'}
                {method === 'lan' ? 'Use the same Wi-Fi.' : 'Keep Tailscale on.'}</p>
              {#if method === 'tailscale' && status?.tailscale?.issue === 'network'}
                <p>Tailscale reports connection trouble. If the link won’t open, check your internet connection and any other VPN.</p>
              {/if}
              <div class="actions">
                <button type="button" class="secondary" data-copy-pair-link="true" onclick={() => link && copyText('link', link.pair_url)}>
                  <Icon name={copiedField === 'link' ? 'check' : 'copy'} size={13} />
                  {copiedField === 'link' ? 'Copied' : 'Copy pairing link'}
                </button>
                <button type="button" class="quiet" title="Get a new code" aria-label="Get a new code" onclick={() => method && choose(method)}>
                  <Icon name="refresh" size={13} />
                </button>
              </div>
              {#if manualCopy}
                <input readonly aria-label="Pairing link" value={link.pair_url} onfocus={(event) => event.currentTarget.select()} />
              {/if}
            </div>
          </section>

          <section class="computer-pair" data-computer-pairing-guide="true">
            <div class="computer-head">
              <Icon name="laptop" size={14} />
              <span>Another Mac or PC</span>
            </div>
            <p>
              Open wzyrm and choose <strong>Connect Existing Hub</strong> to find this computer automatically, or enter this address and code.
            </p>
            <div class="ref-rows">
              <div class="ref-row">
                <span class="ref-label">Address</span>
                <span class="ref-value font-mono-meta" data-pair-short-address="true" title={shortAddress}>{shortAddress}</span>
                <button
                  type="button"
                  class="ref-copy"
                  data-copy-hub-address="true"
                  onclick={() => copyText('address', shortAddress)}
                >
                  <Icon name={copiedField === 'address' ? 'check' : 'copy'} size={12} />
                  <span>{copiedField === 'address' ? 'Copied' : 'Copy'}</span>
                </button>
              </div>
              <div class="ref-row">
                <span class="ref-label">6-digit code</span>
                <span class="ref-code font-mono-meta" data-pair-short-code="true"><PairingCode code={link.verify_code} /></span>
                <button
                  type="button"
                  class="ref-copy"
                  data-copy-pair-code="true"
                  onclick={() => link && copyText('code', link.verify_code.replace(/\s+/g, ''))}
                >
                  <Icon name={copiedField === 'code' ? 'check' : 'copy'} size={12} />
                  <span>{copiedField === 'code' ? 'Copied' : 'Copy'}</span>
                </button>
              </div>
            </div>
          </section>
        {/if}
      {/if}

      {#if error}
        <section>
          <p role="alert">{error}</p>
          {#if choosing && method}
            <div class="actions">
              {#if action === 'enable_https'}
                <a href="https://login.tailscale.com/admin/dns" target="_blank" rel="noopener noreferrer">
                  Open Tailscale DNS settings <Icon name="external-link" size={14} />
                </a>
              {:else if action === 'enable_serve'}
                <button type="button" class="primary" data-enable-private-access="true" onclick={enableTailscale}>Turn on private access</button>
              {:else if action === 'connect_tailscale'}
                <button type="button" class="primary" data-start-builtin-tailscale="true" onclick={enableTailscale}>Sign in to Tailscale</button>
              {/if}
              <button type="button" class="secondary" onclick={() => method && choose(method)}>Try again</button>
            </div>
          {/if}
        </section>
      {/if}

      <footer>
        {#if choosing && lanEnabled}
          <div class="access" data-wifi-discovery-bar="true">
            <span>Local Wi-Fi is enabled. Use it only on trusted networks because it’s unencrypted.</span>
            <button type="button" class="quiet" data-lan-discovery-toggle="true" disabled={updatingLan} onclick={disableLAN}>Turn off</button>
          </div>
        {/if}
        <p>Keep the library computer awake and online. You can close the window if wzyrm runs in the background, but quitting or sleep pauses access.</p>
      </footer>
    </div>
  </div>
{/if}

<style>
  .overlay, .backdrop { position: fixed; inset: 0; }
  .overlay { z-index: 50; display: grid; place-items: center; padding: 16px; background: var(--bg-overlay); }
  .panel {
    position: relative;
    width: min(100%, 496px);
    max-height: 90dvh;
    overflow-y: auto;
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-overlay);
    box-shadow: var(--shadow-popover);
    padding: 14px 18px;
    font-size: 13px;
    color: var(--ink-primary);
    line-height: 1.45;
  }
  header, .actions, .scan, .scan-head, .access, .computer-head, .peer-meta { display: flex; align-items: center; gap: 8px; }
  header, .access, .scan-head { justify-content: space-between; }
  header { margin: 0 -6px 10px 0; }
  h2 { font-size: 16px; font-weight: 600; letter-spacing: -0.02em; }
  h3 { font-size: 14px; font-weight: 600; letter-spacing: -0.015em; overflow-wrap: anywhere; }
  p { color: var(--ink-secondary); }
  p, .choices span { text-wrap: pretty; }
  h3 + p { margin-top: 6px; }
  section { margin-top: 12px; }
  .progress, .background, section > button, .actions { margin-top: 10px; }
  .actions { flex-wrap: wrap; gap: 6px; }
  .actions a { display: inline-flex; align-items: center; gap: 4px; color: var(--accent); padding: 7px 6px 7px 0; }
  .actions a:hover { text-decoration: underline; }
  .end { justify-content: flex-end; margin-top: 18px; }
  .panel button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    border-radius: var(--radius-control);
    padding: 7px 12px;
  }
  .panel button:hover { background: var(--bg-hover); }
  .panel button:disabled { opacity: .65; cursor: default; }
  .panel .quiet { padding: 7px; color: var(--ink-secondary); }
  .panel .primary { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .panel .primary:hover { background: var(--action-primary-hover); }
  .secondary { border: 1px solid var(--border-subtle); color: var(--ink-primary); }
  .choices { display: grid; gap: 6px; }
  .choices button {
    display: grid;
    grid-template-columns: auto 1fr auto;
    gap: 12px;
    padding: 8px 11px;
    text-align: left;
    color: var(--ink-secondary);
    font-weight: 400;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
  }
  .choices button[aria-pressed=true] { border-color: var(--accent); background: var(--accent-soft); }
  .choices strong { display: block; font-size: 13px; font-weight: 500; color: var(--ink-primary); margin-bottom: 1px; }
  .scan { gap: 14px; font-size: 12px; align-items: flex-start; }
  .qr-frame {
    flex-shrink: 0;
    padding: 5px;
    background: var(--qr-ground, #ffffff);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
  }
  .qr-frame svg { display: block; width: 114px; height: 114px; }
  .scan-copy { flex: 1; min-width: 0; }
  .scan-copy p { margin-top: 5px; }
  .scan-copy input {
    width: 100%;
    margin-top: 8px;
    padding: 5px 8px;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
    color: var(--ink-primary);
  }
  time { color: var(--ink-muted); font-size: 11.5px; }
  .computer-pair {
    margin-top: 11px;
    padding-top: 11px;
    border-top: 1px solid var(--border-hairline);
    font-size: 12px;
  }
  .computer-head {
    gap: 6px;
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
    letter-spacing: -0.01em;
    margin-bottom: 3px;
  }
  .computer-pair p strong { color: var(--ink-primary); font-weight: 500; }
  .ref-rows {
    margin-top: 8px;
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-card);
    overflow: hidden;
  }
  .ref-row {
    display: grid;
    grid-template-columns: 76px minmax(0, 1fr) auto;
    align-items: center;
    gap: 8px;
    padding: 6px 10px;
  }
  .ref-row + .ref-row { border-top: 1px solid var(--border-hairline); }
  .ref-label { font-size: 11px; color: var(--ink-muted); }
  .ref-value {
    font-size: 11.5px;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    user-select: all;
  }
  .ref-code {
    font-size: 16px;
    font-weight: 600;
    color: var(--ink-primary);
    user-select: all;
  }
  .panel button.ref-copy {
    padding: 4px 8px;
    font-size: 11px;
    color: var(--ink-secondary);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
  }
  .panel button.ref-copy:hover { color: var(--ink-primary); background: var(--bg-hover); }
  .peer-meta {
    margin: 6px 0 8px;
    gap: 5px;
    font-size: 11.5px;
    color: var(--ink-muted);
  }
  .code { text-align: center; font-size: 28px; margin: 22px 0; }
  footer { margin-top: 12px; padding-top: 10px; border-top: 1px solid var(--border-hairline); color: var(--ink-secondary); font-size: 11.5px; line-height: 1.4; }
  .access { margin-bottom: 6px; }
  .access button { white-space: nowrap; text-decoration: underline; }
  @media (max-width: 460px) {
    .panel { padding: 12px 16px; }
    .scan { flex-direction: column; align-items: center; }
    .scan-copy { width: 100%; }
    .ref-row { grid-template-columns: 1fr auto; }
    .ref-label { grid-column: 1 / -1; margin-bottom: -4px; }
  }
</style>
