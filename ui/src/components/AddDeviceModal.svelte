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
  import { pairingCodes, pairingState } from '../lib/pairing';
  import { generateQrCode } from '../lib/qr';
  import PairingCode from './PairingCode.svelte';
  import PairingReady from './PairingReady.svelte';
  import Icon from './Icon.svelte';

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
  let session = $state.raw<PairingPollResponse | null>(null);
  let connected = $state.raw<PairedDevice | null>(null);
  let loading = $state(false);
  let deciding = $state(false);
  let error = $state('');
  let action = $state('');
  let copied = $state(false);
  let manualCopy = $state(false);
  let remaining = $state(0);
  let lanEnabled = $state(false);
  let updatingLan = $state(false);
  let watchingTailscale = $state(false);
  let consent = $state('');
  let offerBackground = $state(false);
  let savingBackground = $state(false);
  let revision = 0;
  let lanRevision = 0;
  let copyTimer: ReturnType<typeof setTimeout>;

  const phase = $derived(connected ? 'connected' : session && pairingState(session.status));
  const watchingId = $derived(open && (phase === 'waiting' || phase === 'approved') ? session?.id : null);
  const deadline = $derived(watchingId && session?.expires_at ? Date.parse(session.expires_at) : 0);
  const browserUrl = $derived(consent || status?.tailscale?.auth_url);
  const computer = $derived(session?.device_kind === 'desktop');
  const choosing = $derived(!connected && (!session || session.status === 'waiting'));
  const qr = $derived.by(() => {
    if (!link || session?.status !== 'waiting') return null;
    try { return generateQrCode(link.pair_url); } catch { return null; }
  });

  function reset(revoke = false) {
    revision++;
    codes.clear(revoke);
    clearTimeout(copyTimer);
    manualCopy = copied = loading = deciding = watchingTailscale = false;
    action = error = consent = '';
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

  async function choose(next: PairingMethod) {
    reset(true);
    const run = revision;
    method = next;
    loading = true;
    try {
      if (next === 'lan' && !lanEnabled) await setLAN(true);
      if (revision !== run) return;
      const created = await codes.next(next);
      if (!created || revision !== run) return;
      link = created;
      session = { id: created.id, status: 'waiting', expires_at: created.expires_at, verify_code: created.verify_code };
    } catch (err) {
      if (revision !== run) return;
      const problem = err instanceof HttpError ? err.data : null;
      action = String(problem?.action ?? 'retry');
      if (action === 'enable_lan') lanEnabled = false;
      if (typeof problem?.message === 'string') error = problem.message;
      else if (err instanceof Error && !(err instanceof HttpError || err instanceof TypeError)) error = err.message;
      else error = 'Couldn’t prepare a pairing link. Check the connection and try again.';
    } finally {
      if (revision === run) loading = false;
    }
  }

  async function enableTailscale() {
    const run = revision;
    loading = true;
    error = '';
    try {
      const result = action === 'enable_serve' ? await enableTailscaleServe() : await startEmbeddedTailscale();
      if (revision !== run) return;
      const info = result.status && 'tailscale' in result.status ? result.status.tailscale : result.status;
      consent = result.consent_url || result.auth_url || result.tailscale?.auth_url || info?.auth_url || '';
      if (consent) void openExternalUrl(consent).catch(() => {});
      if (!result.ok && !consent) {
        error = 'Couldn’t start private access. Check that Tailscale is connected and try again.';
        return;
      }
      watchingTailscale = true;
      await onRefreshStatus(true);
    } catch {
      if (revision === run) error = 'Couldn’t start Tailscale. Check your connection and try again.';
    } finally {
      if (revision === run) loading = false;
    }
  }

  $effect(() => {
    if (!open || !watchingTailscale || method !== 'tailscale') return;
    if (status?.tailscale?.serve_active && status.tailscale.serve_url) {
      untrack(() => void choose('tailscale'));
      return;
    }
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    async function check() {
      await onRefreshStatus(true);
      if (!stopped) timer = setTimeout(check, 3000);
    }
    timer = setTimeout(check, 3000);
    return () => { stopped = true; clearTimeout(timer); };
  });

  function acceptRequest(request: PairingRequestedEvent) {
    if (connected || deciding || phase === 'approved') return;
    if (session?.id !== request.id) {
      if (method && (method !== 'lan' || session?.status !== 'waiting')) return;
      reset(true);
    }
    session = {
      ...request, status: request.approved_device ? 'approved' : 'requested',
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
    if (session.status !== next.status) {
      session = next;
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

  async function copyLink() {
    if (!link) return;
    const id = link.id;
    try {
      await navigator.clipboard.writeText(link.pair_url);
      if (id !== link?.id) return;
      copied = true;
      clearTimeout(copyTimer);
      copyTimer = setTimeout(() => copied = false, 1500);
    } catch {
      if (id === link?.id) manualCopy = true;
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
    <div class="panel" data-wzyrm-part="modal" data-add-device-modal="true" tabindex="-1" use:focusPanel use:escape={onClose}>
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
          <h3>{phase === 'expired' ? 'This link has expired.' : 'Pairing cancelled.'}</h3>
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
        {:else if watchingTailscale}
          <section role="status">
            <h3>Finish setup in Tailscale</h3>
            <p>Sign in on both devices with the same account. We’ll check the connection here.</p>
            <div class="actions">
              {#if browserUrl}
                <button type="button" class="primary" onclick={() => openExternalUrl(browserUrl!)}>
                  Open Tailscale <Icon name="external-link" size={14} />
                </button>
              {/if}
              <button type="button" class="secondary" onclick={() => choose('tailscale')}>Check again</button>
            </div>
          </section>
        {:else if link}
          <section class="scan">
            {#if qr}
              <svg data-pair-qr="true" role="img" aria-label="Scan to pair this device" width={qr.viewBoxSize * 4}
                viewBox={'0 0 ' + qr.viewBoxSize + ' ' + qr.viewBoxSize} shape-rendering="crispEdges">
                <rect width="100%" height="100%" fill="var(--media-light)" />
                <path d={qr.path} fill="var(--bg-media)" />
              </svg>
            {/if}
            <div>
              <h3 role="status">Waiting for phone…</h3>
              <p>{qr ? 'Scan with your phone camera.' : 'Open the link on your phone.'}
                {method === 'lan' ? 'Use the same Wi-Fi.' : 'Keep Tailscale on.'}</p>
              <p>On another computer, paste the link into Hub Address.</p>
              <div class="actions">
                <button type="button" class="secondary" data-copy-pair-link="true" onclick={copyLink}>
                  <Icon name={copied ? 'check' : 'copy'} size={14} /> {copied ? 'Copied' : 'Copy link'}
                </button>
                <button type="button" class="quiet" title="Get a new link" aria-label="Get a new link" onclick={() => method && choose(method)}>
                  <Icon name="refresh" size={14} />
                </button>
                <time class="font-mono-meta" title="Time remaining">{Math.floor(remaining / 60)}:{String(remaining % 60).padStart(2, '0')}</time>
              </div>
              {#if manualCopy}
                <input readonly aria-label="Pairing link" value={link.pair_url} onfocus={(event) => event.currentTarget.select()} />
              {/if}
            </div>
          </section>
        {/if}
      {/if}

      {#if error}
        <section>
          <p role="alert">{error}</p>
          {#if choosing && method}
            <div class="actions">
              {#if action === 'enable_serve'}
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
    width: min(100%, 484px);
    max-height: 90dvh;
    overflow-y: auto;
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-overlay);
    box-shadow: var(--shadow-popover);
    padding: 16px 20px;
    font-size: 13px;
    color: var(--ink-primary);
    line-height: 1.45;
  }
  header, .actions, .scan, .access { display: flex; align-items: center; gap: 8px; }
  header, .access { justify-content: space-between; }
  header { margin: 0 -6px 12px 0; }
  h2 { font-size: 16px; font-weight: 600; letter-spacing: -0.02em; }
  h3 { font-size: 14px; font-weight: 600; letter-spacing: -0.015em; overflow-wrap: anywhere; }
  p { color: var(--ink-secondary); }
  p, .choices span { text-wrap: pretty; }
  p + p, h3 + p { margin-top: 6px; }
  section { margin-top: 16px; }
  .progress, .background, section > button, .actions { margin-top: 12px; }
  .actions { flex-wrap: wrap; gap: 6px; }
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
  .secondary { border: 1px solid var(--border-subtle); }
  .choices { display: grid; gap: 6px; }
  .choices button {
    display: grid;
    grid-template-columns: auto 1fr auto;
    gap: 12px;
    padding: 10px 12px;
    text-align: left;
    color: var(--ink-secondary);
    font-weight: 400;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
  }
  .choices button[aria-pressed=true] { border-color: var(--accent); background: var(--accent-soft); }
  .choices strong { display: block; font-size: 13px; font-weight: 500; color: var(--ink-primary); margin-bottom: 2px; }
  .scan { gap: 16px; font-size: 12px; }
  .scan > div { flex: 1; min-width: 0; }
  .scan input { width: 100%; margin-top: 6px; padding: 5px 8px; border-radius: var(--radius-card); background: var(--bg-subtle); }
  .scan svg { flex-shrink: 0; max-width: 48%; height: auto; }
  time { color: var(--ink-secondary); margin-left: auto; }
  .code { text-align: center; font-size: 28px; margin: 24px 0; }
  footer { margin-top: 16px; padding-top: 12px; border-top: 1px solid var(--border-hairline); color: var(--ink-secondary); font-size: 12px; }
  .access { margin-bottom: 10px; }
  .access button { white-space: nowrap; text-decoration: underline; }
  @media (max-width: 460px) {
    .panel { padding: 12px 16px; }
    .scan { flex-direction: column; }
    .scan svg { max-width: 100%; }
  }
</style>
