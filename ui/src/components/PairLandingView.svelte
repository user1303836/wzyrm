<script lang="ts">
  import PairingCode from './PairingCode.svelte';
  import { onDestroy, onMount } from 'svelte';
  import { renameDevice, setAuthToken, setHubBaseUrl } from '../lib/api';
  import { parsePairingLink } from '../lib/pairing';
  import { joinPairing } from '../lib/pairingClient';
  import { setStoredLibraryId } from '../lib/offline';
  import Icon from './Icon.svelte';

  type PairPhase = 'submitting' | 'waiting' | 'claiming' | 'done' | 'error';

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
  const link = parsePairingLink(window.location.href);
  let deviceName = $state(defaults.name);
  let phase = $state<PairPhase>(link ? 'submitting' : 'error');
  let verifyCode = $state('');
  let hubName = $state('');
  let errorMsg = $state<string | null>(link ? null : 'Scan a complete pairing code to connect.');
  let controller: AbortController | undefined;

  async function submitPairingRequest() {
    if (!link) return;
    controller?.abort();
    controller = new AbortController();
    const { signal } = controller;
    phase = 'submitting';
    errorMsg = null;
    const submittedName = deviceName.trim() || defaults.name;
    try {
      const claimed = await joinPairing(link, {
        device_name: submittedName,
        device_kind: defaults.kind,
        device_platform: defaults.platform
      }, signal, (step) => {
        phase = step.approved ? 'claiming' : 'waiting';
        verifyCode = step.code;
        hubName = step.name;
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
      window.location.replace('/');
    } catch (err) {
      if (signal.aborted) return;
      phase = 'error';
      errorMsg = err instanceof Error ? err.message : 'Could not finish pairing.';
    }
  }

  onMount(() => {
    if (link) void submitPairingRequest();
  });

  onDestroy(() => controller?.abort());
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
      <span class="brand-mark size-8" aria-hidden="true"></span>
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
        <Icon name="clock" size={16} />
        <div class="text-xs text-[var(--ink-muted)]">Requesting pairing…</div>
      </div>
    {:else if phase === 'waiting' || phase === 'claiming' || phase === 'done'}
      <div class="space-y-4" aria-live="polite">
        <div class="rounded-lg bg-[var(--bg-subtle)] p-5 text-center space-y-2">
          <div class="text-xs text-[var(--ink-secondary)]">
            {phase === 'claiming' || phase === 'done'
              ? 'Approved. Opening your library…'
              : 'Check this code on the computer with your library.'}
          </div>
          <div
            data-pair-verify-code="true"
            class="text-[30px] font-mono-meta text-[var(--ink-primary)]"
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
      </div>
    {:else}
      <div class="rounded-lg border border-[var(--status-danger)]/30 bg-[var(--status-danger-soft)] p-4 space-y-2.5">
        <div class="text-xs font-medium text-[var(--status-danger-ink)]">{errorMsg || 'Unable to pair'}</div>
        {#if link}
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

  </div>
</main>
