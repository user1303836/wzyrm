<script lang="ts">
  import PairingCode from './PairingCode.svelte';
  import { onDestroy, onMount, tick } from 'svelte';
  import { renameDevice, setAuthToken, setHubBaseUrl, testHubConnection } from '../lib/api';
  import {
    formatPairingCodeInput,
    formatShortHubAddress,
    normalizePairingCode,
    parsePairingLink
  } from '../lib/pairing';
  import { canRetryPairingLink, joinPairing, PairingError, type PairingTarget } from '../lib/pairingClient';
  import { setStoredLibraryId } from '../lib/offline';
  import Icon from './Icon.svelte';

  let { onAuthenticated }: { onAuthenticated?: () => void } = $props();

  type PairPhase = 'ready' | 'submitting' | 'waiting' | 'claiming' | 'done' | 'error';

  function detectDeviceDefaults(): { name: string; kind: string; platform: string } {
    const ua = typeof navigator !== 'undefined' ? navigator.userAgent || '' : '';
    if (/iPhone/i.test(ua)) return { name: 'iPhone', kind: 'ios', platform: 'iOS Safari' };
    if (/iPad/i.test(ua)) return { name: 'iPad', kind: 'ios', platform: 'iPadOS' };
    if (/Android/i.test(ua)) return { name: 'Android', kind: 'android', platform: 'Android' };
    if (/Macintosh|Mac OS/i.test(ua)) return { name: 'Mac', kind: 'web', platform: 'macOS Browser' };
    if (/Windows/i.test(ua)) return { name: 'Windows PC', kind: 'web', platform: 'Windows Browser' };
    if (/Linux/i.test(ua)) return { name: 'Linux', kind: 'web', platform: 'Linux Browser' };
    return { name: 'Browser', kind: 'web', platform: 'Web Browser' };
  }

  const defaults = detectDeviceDefaults();
  const isMobile = defaults.kind === 'ios' || defaults.kind === 'android';
  const initialLink = parsePairingLink(window.location.href);
  let link = $state(initialLink);
  const shortHost = formatShortHubAddress(window.location.origin);

  let deviceName = $state(defaults.name);
  let phase = $state<PairPhase>(initialLink ? 'submitting' : 'ready');
  let verifyCode = $state('');
  let hubName = $state('');
  let pairingCode = $state('');
  let showTokenForm = $state(false);
  let apiToken = $state('');
  let tokenBusy = $state(false);
  let errorMsg = $state<string | null>(null);
  let codeInput: HTMLInputElement | undefined = $state();
  let tokenInput: HTMLInputElement | undefined = $state();
  let controller: AbortController | undefined;

  function completeSignIn() {
    if (onAuthenticated && window.location.pathname !== '/pair' && window.location.pathname !== '/pair/') {
      onAuthenticated();
      return;
    }
    window.location.replace('/');
  }

  async function submitPairingRequest(target?: PairingTarget) {
    const effective = target ?? link;
    if (!effective) return;
    if (navigator.cookieEnabled === false) {
      link = null;
      phase = 'ready';
      errorMsg = 'Allow cookies for this site to stay paired, then open your link or enter the code.';
      return;
    }
    controller?.abort();
    controller = new AbortController();
    const { signal } = controller;
    phase = 'submitting';
    errorMsg = null;
    const submittedName = deviceName.trim() || defaults.name;
    try {
      const claimed = await joinPairing(effective, {
        device_name: submittedName,
        device_kind: defaults.kind,
        device_platform: defaults.platform
      }, signal, (step) => {
        phase = step.approved ? 'claiming' : 'waiting';
        verifyCode = step.code;
        if (step.name) hubName = step.name;
      });
      if (signal.aborted) return;
      // The landing page always claims its own origin's HttpOnly cookie.
      setHubBaseUrl('');
      setAuthToken(null);
      if (claimed.library_id) setStoredLibraryId(claimed.library_id);
      const desiredName = deviceName.trim();
      if (desiredName && desiredName !== submittedName) {
        await renameDevice(claimed.device.id, desiredName).catch(() => {});
      }
      if (signal.aborted) return;
      phase = 'done';
      completeSignIn();
    } catch (err) {
      if (signal.aborted) return;
      const msg = err instanceof Error ? err.message : 'Could not finish pairing.';
      errorMsg = msg;
      if (link && canRetryPairingLink(err)) {
        phase = 'error';
      } else {
        link = null;
        phase = 'ready';
        if (err instanceof PairingError && err.status === 403) {
          await tick();
          codeInput?.focus();
        }
      }
    }
  }

  function cancelWaiting() {
    controller?.abort();
    controller = undefined;
    verifyCode = '';
    errorMsg = null;
    phase = link ? 'error' : 'ready';
  }

  async function handleRequestAccess() {
    await submitPairingRequest({ hubUrl: window.location.origin });
  }

  async function handleCodeSubmit(e: SubmitEvent) {
    e.preventDefault();
    const digits = normalizePairingCode(pairingCode);
    if (!digits) {
      errorMsg = 'Enter the 6-digit code shown in Add a device.';
      return;
    }
    await submitPairingRequest({ hubUrl: window.location.origin, verifyCode: digits });
  }

  async function handleTokenSubmit(e: SubmitEvent) {
    e.preventDefault();
    const tok = apiToken.trim();
    if (!tok || tokenBusy) return;
    tokenBusy = true;
    errorMsg = null;
    try {
      const check = await testHubConnection(window.location.origin, tok);
      if (!check.ok) {
        errorMsg = 'That API token wasn’t accepted. Check the token and try again.';
        return;
      }
      setHubBaseUrl('');
      setAuthToken(tok);
      if (check.status?.hub?.library_id) setStoredLibraryId(check.status.hub.library_id);
      phase = 'done';
      completeSignIn();
    } catch {
      errorMsg = 'Could not verify the API token. Check your connection and try again.';
    } finally {
      tokenBusy = false;
    }
  }

  onMount(() => {
    if (link) {
      window.history.replaceState(null, '', '/pair');
      void submitPairingRequest(link);
      return;
    }
    const health = new AbortController();
    fetch('/api/v1/health', { cache: 'no-store', signal: health.signal })
      .then((res) => (res.ok ? res.json() : null))
      .then((data: { hub_name?: string } | null) => {
        if (data?.hub_name && !hubName) hubName = data.hub_name;
      })
      .catch(() => {});
    return () => health.abort();
  });

  onDestroy(() => controller?.abort());
</script>

<main
  data-pair-landing="true"
  class="h-dvh w-screen overflow-y-auto bg-[var(--bg-frame)] text-[var(--ink-primary)] flex justify-center p-4"
>
  <div
    class="my-auto w-full max-w-[408px] rounded-[var(--radius-overlay)] bg-[var(--bg-elevated)] border border-[var(--border-subtle)] p-6 space-y-5"
    style="box-shadow: var(--shadow-popover);"
  >
    <div class="flex items-center gap-2.5">
      <span class="brand-mark size-8" aria-hidden="true"></span>
      <div class="min-w-0">
        <h1 class="text-[15.5px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)] truncate">
          {link ? 'Pair with wzyrm' : 'Connect to wzyrm'}
        </h1>
        <div class="font-mono-meta text-[11px] text-[var(--ink-muted)] truncate">
          {#if hubName && hubName.toLowerCase() !== shortHost.toLowerCase()}
            {hubName} · {shortHost}
          {:else}
            {hubName || shortHost}
          {/if}
        </div>
      </div>
    </div>

    {#if phase === 'ready'}
      <div class="space-y-4">
        <label class="block space-y-1">
          <span class="text-[11.5px] font-medium text-[var(--ink-secondary)]">Device name</span>
          <input
            type="text"
            data-pair-device-name="true"
            bind:value={deviceName}
            placeholder={defaults.name}
            class="w-full h-9 px-3 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] text-xs text-[var(--ink-primary)] outline-none"
          />
        </label>

        <div class="space-y-2">
          <button
            type="button"
            data-pair-request-access="true"
            onclick={handleRequestAccess}
            class="w-full h-9 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium inline-flex items-center justify-center gap-1.5 transition cursor-pointer"
          >
            <Icon name="shield" size={14} />
            <span>{isMobile ? 'Request access' : 'Request access on this computer'}</span>
          </button>
          <p class="text-[11px] text-[var(--ink-muted)] leading-relaxed">
            Sends an approval prompt to your library computer.
          </p>
        </div>

        <div class="flex items-center gap-2.5 text-[11px] text-[var(--ink-muted)]">
          <div class="flex-1 h-px bg-[var(--border-hairline)]"></div>
          <span>or enter a 6-digit code</span>
          <div class="flex-1 h-px bg-[var(--border-hairline)]"></div>
        </div>

        <form onsubmit={handleCodeSubmit} data-pair-code-form="true" class="space-y-2">
          <div class="flex items-center gap-2">
            <input
              bind:this={codeInput}
              data-pair-code-input="true"
              type="text"
              inputmode="numeric"
              autocomplete="one-time-code"
              maxlength={7}
              value={pairingCode}
              oninput={(e) => {
                pairingCode = formatPairingCodeInput(e.currentTarget.value);
                errorMsg = null;
              }}
              placeholder="482 910"
              aria-label="6-digit pairing code"
              class="flex-1 h-9 px-3 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[13px] tracking-[0.12em] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none"
            />
            <button
              type="submit"
              data-pair-code-submit="true"
              disabled={!normalizePairingCode(pairingCode)}
              class="h-9 px-3.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] hover:bg-[var(--bg-hover)] text-xs font-medium text-[var(--ink-primary)] transition cursor-pointer disabled:opacity-45 shrink-0"
            >
              Pair
            </button>
          </div>
          <p class="text-[11px] text-[var(--ink-muted)]">
            Open <span class="text-[var(--ink-secondary)] font-medium">Add a device</span> on your library computer to see the code.
          </p>
        </form>

        {#if errorMsg}
          <div role="alert" class="rounded-lg border border-[var(--status-danger)]/30 bg-[var(--status-danger-soft)] px-3 py-2.5 text-xs text-[var(--status-danger-ink)]">
            {errorMsg}
          </div>
        {/if}

        <div class="pt-3 border-t border-[var(--border-hairline)]">
          {#if !showTokenForm}
            <button
              type="button"
              data-pair-token-toggle="true"
              onclick={async () => {
                showTokenForm = true;
                errorMsg = null;
                await tick();
                tokenInput?.focus();
              }}
              class="text-[11.5px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1.5 cursor-pointer"
            >
              <Icon name="key" size={12} />
              <span>Sign in with an API token</span>
            </button>
          {:else}
            <form onsubmit={handleTokenSubmit} class="space-y-2">
              <div class="flex items-center justify-between">
                <label for="pair-api-token" class="text-[11.5px] font-medium text-[var(--ink-secondary)]">API token</label>
                <button
                  type="button"
                  onclick={() => { showTokenForm = false; apiToken = ''; }}
                  class="text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
                >
                  Cancel
                </button>
              </div>
              <div class="flex items-center gap-2">
                <input
                  id="pair-api-token"
                  bind:this={tokenInput}
                  data-pair-token-input="true"
                  type="password"
                  bind:value={apiToken}
                  placeholder="wzyrm_..."
                  class="flex-1 h-8 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-xs text-[var(--ink-primary)] outline-none"
                />
                <button
                  type="submit"
                  data-pair-token-submit="true"
                  disabled={!apiToken.trim() || tokenBusy}
                  class="h-8 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium cursor-pointer disabled:opacity-45 shrink-0"
                >
                  {tokenBusy ? 'Checking…' : 'Sign in'}
                </button>
              </div>
            </form>
          {/if}
        </div>
      </div>
    {:else if phase === 'submitting'}
      <div class="py-8 flex flex-col items-center gap-2.5 text-center">
        <Icon name="clock" size={16} />
        <div class="text-xs text-[var(--ink-muted)]">Requesting pairing…</div>
      </div>
    {:else if phase === 'waiting' || phase === 'claiming' || phase === 'done'}
      <div class="space-y-4" aria-live="polite">
        <div class="rounded-lg border border-[var(--border-hairline)] bg-[var(--bg-subtle)] p-5 text-center space-y-2">
          <div class="text-xs text-[var(--ink-secondary)]">
            {phase === 'claiming' || phase === 'done'
              ? 'Approved. Opening your library…'
              : 'Check this code on the computer with your library.'}
          </div>
          <div
            data-pair-verify-code="true"
            class="text-[30px] font-semibold font-mono-meta text-[var(--ink-primary)]"
          >
            <PairingCode code={verifyCode} />
          </div>
          <div class="text-[11px] text-[var(--ink-muted)]">
            {#if phase === 'waiting'}
              Waiting for approval…
            {:else}
              Connecting…
            {/if}
          </div>
        </div>

        <label class="block space-y-1">
          <span class="text-[11.5px] font-medium text-[var(--ink-secondary)]">Device name</span>
          <input
            type="text"
            data-pair-device-name="true"
            bind:value={deviceName}
            disabled={phase !== 'waiting'}
            placeholder="My iPhone"
            class="w-full h-9 px-3 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] text-xs text-[var(--ink-primary)] outline-none"
          />
        </label>

        {#if phase === 'waiting' && !link}
          <div class="flex justify-center">
            <button
              type="button"
              onclick={cancelWaiting}
              class="h-7 px-3 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-xs text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer"
            >
              Cancel
            </button>
          </div>
        {/if}
      </div>
    {:else}
      <div class="rounded-lg border border-[var(--status-danger)]/30 bg-[var(--status-danger-soft)] p-4 space-y-2.5">
        <div class="text-xs font-medium text-[var(--status-danger-ink)]">{errorMsg || 'Unable to pair'}</div>
        {#if link}
          <button
            type="button"
            onclick={() => void submitPairingRequest()}
            class="h-7 px-3 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] text-xs font-medium cursor-pointer"
          >
            Try again
          </button>
        {/if}
      </div>
    {/if}
  </div>
</main>
