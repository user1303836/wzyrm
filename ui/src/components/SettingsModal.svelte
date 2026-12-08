<script lang="ts">
  import type { APIToken, ServerInfo } from '../lib/types';
  import { createToken, listTokens, revokeToken } from '../lib/api';
  import { detectDefaultDevice } from '../lib/format';

  let {
    open,
    serverInfo,
    onClose
  }: {
    open: boolean;
    serverInfo: ServerInfo | null;
    onClose: () => void;
  } = $props();

  let deviceName = $state(detectDefaultDevice());
  let tokens = $state<APIToken[]>([]);
  let newTokName = $state('');
  let newTokScopes = $state('channels:read,search:read,attachments:read,items:write:*');
  let revealedToken = $state<string | null>(null);
  let savedMsg = $state(false);

  $effect(() => {
    if (open) {
      deviceName = detectDefaultDevice();
      revealedToken = null;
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
</script>

{#if open}
  <div class="fixed inset-0 z-50 bg-black/70 backdrop-blur-xs flex items-center justify-center p-4" role="dialog" aria-modal="true">
    <button type="button" aria-label="Close" onclick={onClose} class="fixed inset-0 cursor-default"></button>

    <div class="relative z-10 w-full max-w-lg rounded-2xl bg-[#12151e] border border-white/[0.11] shadow-2xl overflow-hidden flex flex-col max-h-[82vh]">
      <div class="h-12 px-4 border-b border-white/[0.07] flex items-center justify-between shrink-0">
        <span class="text-sm font-semibold text-[#eceef4]">Hub Settings & Agent Tokens</span>
        <button type="button" onclick={onClose} class="p-1 text-[#828a9e] hover:text-white cursor-pointer">✕</button>
      </div>

      <div class="p-4 overflow-y-auto space-y-5 text-xs">
        {#if serverInfo}
          <div class="rounded-xl bg-[#0d0f15] border border-white/[0.07] p-3 grid grid-cols-2 gap-2 font-mono-meta text-[11px]">
            <div><span class="text-[#697185]">version:</span> {serverInfo.version}</div>
            <div><span class="text-[#697185]">storage:</span> {serverInfo.storage_backend}</div>
            <div><span class="text-[#697185]">tailscale:</span> {serverInfo.tailscale_mode}</div>
            <div><span class="text-[#697185]">ffmpeg:</span> {serverInfo.ffmpeg_enabled ? 'ready' : 'off'}</div>
          </div>
        {/if}

        <!-- Device Label -->
        <div class="space-y-1.5">
          <label for="device-name" class="block text-[11px] font-medium text-[#a3abc0]">
            This Device Label (stamped on your drops)
          </label>
          <div class="flex gap-2">
            <input
              id="device-name"
              bind:value={deviceName}
              placeholder="e.g. s25, mac-mini, mbp, win-pc"
              class="flex-1 px-2.5 py-1.5 rounded-lg bg-[#0c0e13] border border-white/[0.09] text-xs text-white outline-none focus:border-[#7c8aff]"
            />
            <button
              type="button"
              onclick={saveDevice}
              class="px-3 py-1.5 rounded-lg bg-[#7c8aff] text-[#0b0c0f] font-medium cursor-pointer"
            >
              {savedMsg ? 'Saved ✓' : 'Save'}
            </button>
          </div>
        </div>

        <!-- Scoped API Tokens for Hermes / CLI / Plugins -->
        <div class="space-y-2.5 border-t border-white/[0.07] pt-4">
          <div class="text-[11px] font-semibold uppercase tracking-wider text-[#788096]">
            Scoped API Tokens (CLI / Hermes / Plugins)
          </div>

          <form onsubmit={handleCreateToken} class="space-y-2">
            <input
              bind:value={newTokName}
              placeholder="Token name (e.g. hermes, yt-dlp, laptop-cli)"
              required
              class="w-full px-2.5 py-1.5 rounded-lg bg-[#0c0e13] border border-white/[0.09] text-xs text-white outline-none focus:border-[#7c8aff]"
            />
            <input
              bind:value={newTokScopes}
              placeholder="Scopes (comma-separated)"
              class="w-full font-mono-meta px-2.5 py-1.5 rounded-lg bg-[#0c0e13] border border-white/[0.09] text-[11px] text-[#b4bac9] outline-none focus:border-[#7c8aff]"
            />
            <button
              type="submit"
              class="px-3 py-1.5 rounded-lg bg-white/[0.09] hover:bg-white/[0.15] text-white font-medium cursor-pointer"
            >
              Mint Token
            </button>
          </form>

          {#if revealedToken}
            <div class="p-2.5 rounded-lg bg-emerald-500/10 border border-emerald-500/30 space-y-1">
              <div class="text-[11px] text-emerald-300 font-medium">Copy now — shown once:</div>
              <div class="font-mono-meta text-[11px] break-all text-white select-all">{revealedToken}</div>
            </div>
          {/if}

          {#if tokens.length > 0}
            <div class="space-y-1.5">
              {#each tokens as t (t.id)}
                <div class="flex items-center justify-between gap-2 px-2.5 py-2 rounded-lg bg-[#0c0e13] border border-white/[0.06]">
                  <div class="min-w-0">
                    <div class="font-medium text-[#e4e7f0] flex items-center gap-2">
                      <span>{t.name}</span>
                      <span class="font-mono-meta text-[10px] text-[#70788d]">{t.prefix}…</span>
                      {#if t.revoked_at}
                        <span class="text-[10px] text-rose-400">revoked</span>
                      {/if}
                    </div>
                    <div class="font-mono-meta text-[10px] text-[#6d7589] truncate">{t.scopes.join(', ')}</div>
                  </div>
                  {#if !t.revoked_at}
                    <button
                      type="button"
                      onclick={() => handleRevoke(t.id)}
                      class="text-[11px] px-2 py-0.5 rounded bg-rose-500/15 hover:bg-rose-500/25 text-rose-300 cursor-pointer shrink-0"
                    >
                      Revoke
                    </button>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}
        </div>
      </div>
    </div>
  </div>
{/if}
