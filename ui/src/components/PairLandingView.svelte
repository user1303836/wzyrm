<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import {
    claimPairingSession,
    isSameHubOrigin,
    pollPairingSession,
    renameDevice,
    requestPairing,
    setAuthToken
  } from '../lib/api';
  import { setStoredLibraryId } from '../lib/offline';
  import Icon from './Icon.svelte';

  type PairPhase = 'submitting' | 'waiting' | 'claiming' | 'done' | 'denied' | 'expired' | 'error';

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
  const initialToken =
    typeof window !== 'undefined' ? new URLSearchParams(window.location.search).get('p')?.trim() || '' : '';

  let deviceName = $state(defaults.name);
  let submittedName = $state(defaults.name);
  let phase = $state<PairPhase>(initialToken ? 'submitting' : 'error');
  let sessionId = $state<string | null>(null);
  let verifyCode = $state('');
  let hubName = $state('');
  let errorMsg = $state<string | null>(initialToken ? null : 'Missing pairing token in link.');
  let pollTimer: ReturnType<typeof setInterval> | null = null;
  let claimingLock = false;

  function stopPolling() {
    if (pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  async function submitPairingRequest() {
    if (!initialToken) {
      phase = 'error';
      errorMsg = 'Missing pairing token in link.';
      return;
    }
    stopPolling();
    phase = 'submitting';
    errorMsg = null;
    const chosenName = deviceName.trim() || defaults.name;
    submittedName = chosenName;

    try {
      const res = await requestPairing({
        pair_token: initialToken,
        device_name: chosenName,
        device_kind: defaults.kind,
        device_platform: defaults.platform
      });
      sessionId = res.id;
      verifyCode = res.verify_code;
      hubName = res.hub_name || '';
      if (res.library_id) setStoredLibraryId(res.library_id);
      if (res.status === 'approved') {
        await completeClaim(res.id);
      } else if (res.status === 'denied') {
        phase = 'denied';
      } else if (res.status === 'expired') {
        phase = 'expired';
      } else {
        phase = 'waiting';
        startPolling(res.id);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Could not start pairing';
      if (/expired/i.test(msg)) {
        phase = 'expired';
      } else {
        phase = 'error';
        errorMsg = msg;
      }
    }
  }

  function startPolling(id: string) {
    stopPolling();
    pollTimer = setInterval(async () => {
      if (phase !== 'waiting') return;
      try {
        const res = await pollPairingSession(id, initialToken);
        if (res.verify_code) verifyCode = res.verify_code;
        if (res.status === 'approved') {
          stopPolling();
          await completeClaim(id);
        } else if (res.status === 'denied') {
          stopPolling();
          phase = 'denied';
        } else if (res.status === 'expired') {
          stopPolling();
          phase = 'expired';
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : '';
        if (/expired|404|410/i.test(msg)) {
          stopPolling();
          phase = 'expired';
        }
      }
    }, 1200);
  }

  async function completeClaim(id: string) {
    if (claimingLock) return;
    claimingLock = true;
    phase = 'claiming';
    try {
      const claimed = await claimPairingSession(id, initialToken);
      if (claimed.library_id) {
        setStoredLibraryId(claimed.library_id);
      }
      // Same-origin browser/PWA uses the HttpOnly wzyrm_session cookie set by /api/v1/pairing/claim.
      if (typeof window !== 'undefined' && isSameHubOrigin(window.location.href)) {
        setAuthToken(null);
      } else if (claimed.session_token) {
        setAuthToken(claimed.session_token);
      }

      const desiredName = deviceName.trim();
      if (desiredName && desiredName !== submittedName && claimed.device?.id) {
        await renameDevice(claimed.device.id, desiredName).catch(() => {});
      }

      phase = 'done';
      window.location.replace('/#channel/general');
    } catch (err) {
      phase = 'error';
      errorMsg = err instanceof Error ? err.message : 'Could not finish pairing';
    } finally {
      claimingLock = false;
    }
  }

  onMount(() => {
    if (initialToken) {
      void submitPairingRequest();
    }
  });

  onDestroy(() => {
    stopPolling();
  });
</script>

<main
  data-pair-landing="true"
  class="min-h-screen w-screen bg-[var(--bg-frame)] text-[var(--ink-primary)] flex items-center justify-center p-4"
>
  <div
    class="w-full max-w-[400px] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] p-6 space-y-5"
    style="box-shadow: var(--shadow-popover);"
  >
    <div class="flex items-center gap-2.5">
      <div class="w-8 h-8 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-primary)] shrink-0">
        <svg class="w-5 h-5" viewBox="0 0 128 128" aria-hidden="true">
          <path d="M91 30 C76 18, 55 15, 31 22 C51 24, 67 27, 79 34 Z" fill="currentColor" />
          <path d="M72 36 C56 29, 40 29, 23 37 C40 36, 53 38, 63 44 Z" fill="currentColor" />
          <path d="M112 38 C105 30, 94 28, 83 31 C68 35, 50 40, 35 48 C21 56, 19 68, 33 75 C46 82, 70 79, 82 85 C89 89, 86 96, 73 99 C57 103, 38 99, 20 87 C31 104, 54 112, 77 106 C97 101, 103 85, 88 74 C74 65, 49 67, 42 61 C36 57, 42 51, 56 47 C70 43, 85 44, 98 46 C105 45, 109 42, 112 38 Z M92.5 34.8 L100.5 37.6 L92.5 40.2 L89 37.4 Z" fill="currentColor" fill-rule="evenodd" />
          <path d="M96 49 C85 54, 72 56, 57 55 C71 60, 86 58, 98 51 Z" fill="currentColor" />
          <circle cx="57" cy="90" r="5" fill="var(--accent)" />
        </svg>
      </div>
      <div class="min-w-0">
        <h1 class="text-[15.5px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)] truncate">
          Pair with wzyrm
        </h1>
        {#if hubName}
          <div class="font-mono-meta text-[11px] text-[var(--ink-muted)] truncate">{hubName}</div>
        {/if}
      </div>
    </div>

    {#if phase === 'submitting'}
      <div class="py-8 flex flex-col items-center gap-2.5 text-center">
        <svg class="w-4 h-4 wzyrm-spin text-[var(--ink-muted)]" viewBox="0 0 16 16" fill="none" aria-hidden="true">
          <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.2" stroke-width="1.5" />
          <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
        </svg>
        <div class="text-xs text-[var(--ink-muted)]">Requesting pairing…</div>
      </div>
    {:else if phase === 'waiting' || phase === 'claiming' || phase === 'done'}
      <div class="space-y-4">
        <div class="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-5 text-center space-y-2">
          <div class="text-xs text-[var(--ink-secondary)]">
            {phase === 'claiming' || phase === 'done'
              ? 'Approved! Opening your library…'
              : 'Confirm this code on your wzyrm hub'}
          </div>
          <div
            data-pair-verify-code="true"
            class="font-mono-meta text-[30px] font-semibold tracking-[0.14em] text-[var(--ink-primary)] tabular-nums"
          >
            {verifyCode}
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
      </div>
    {:else if phase === 'denied'}
      <div class="rounded-lg border border-[var(--status-danger)]/30 bg-[var(--status-danger-soft)] p-4 text-center space-y-1.5">
        <div class="text-[13.5px] font-medium text-[var(--status-danger)]">Pairing denied</div>
        <p class="text-xs text-[var(--ink-secondary)]">
          This request was declined on the hub. Scan a new QR code if you meant to connect.
        </p>
      </div>
    {:else if phase === 'expired'}
      <div class="rounded-lg border border-[var(--status-warn)]/30 bg-[var(--status-warn-soft)] p-4 text-center space-y-1.5">
        <div class="text-[13.5px] font-medium text-[var(--status-warn)]">Pairing link expired</div>
        <p class="text-xs text-[var(--ink-secondary)]">
          Pairing codes expire after 5 minutes. Open Add a device on your hub to generate a fresh QR code.
        </p>
      </div>
    {:else}
      <div class="rounded-lg border border-[var(--status-danger)]/30 bg-[var(--status-danger-soft)] p-4 space-y-2.5">
        <div class="text-xs font-medium text-[var(--status-danger)]">{errorMsg || 'Unable to pair'}</div>
        {#if initialToken}
          <button
            type="button"
            onclick={submitPairingRequest}
            class="h-7 px-3 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] text-xs font-medium cursor-pointer"
          >
            Try again
          </button>
        {/if}
      </div>
    {/if}

    {#if sessionId && phase === 'waiting'}
      <div class="text-center font-mono-meta text-[10.5px] text-[var(--ink-faint)]">
        Private session · revocable anytime
      </div>
    {/if}
  </div>
</main>
