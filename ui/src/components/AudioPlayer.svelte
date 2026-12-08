<script lang="ts">
  import type { Attachment } from '../lib/types';
  import { formatBytes, formatDuration } from '../lib/format';

  let { attachment }: { attachment: Attachment } = $props();

  let audioEl: HTMLAudioElement | undefined = $state();
  let canvasEl: HTMLCanvasElement | undefined = $state();
  let playing = $state(false);
  let currentTime = $state(0);
  let loadedDuration = $state<number | null>(null);
  let hoverRatio = $state<number | null>(null);

  const duration = $derived(
    loadedDuration ?? (attachment.duration_ms ? attachment.duration_ms / 1000 : 0)
  );

  const peaks = $derived(
    attachment.waveform && attachment.waveform.length > 0
      ? attachment.waveform
      : Array.from({ length: 72 }, (_, i) => 0.25 + 0.55 * Math.abs(Math.sin(i * 0.42 + 0.8)))
  );

  const progress = $derived(duration > 0 ? Math.min(1, currentTime / duration) : 0);

  $effect(() => {
    const canvas = canvasEl;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const dpr = window.devicePixelRatio || 1;
    const rect = canvas.getBoundingClientRect();
    const w = Math.max(1, Math.floor(rect.width));
    const h = Math.max(1, Math.floor(rect.height));
    if (canvas.width !== w * dpr || canvas.height !== h * dpr) {
      canvas.width = w * dpr;
      canvas.height = h * dpr;
    }

    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);

    const n = peaks.length;
    const gap = 2;
    const barW = Math.max(1.5, (w - gap * (n - 1)) / n);
    const progX = progress * w;
    const hovX = hoverRatio !== null ? hoverRatio * w : -1;

    for (let i = 0; i < n; i++) {
      const amp = Math.max(0.08, Math.min(1, peaks[i]));
      const barH = Math.max(3, amp * (h - 6));
      const x = i * (barW + gap);
      const y = (h - barH) / 2;

      if (x + barW <= progX) {
        ctx.fillStyle = '#7c8aff';
      } else if (hovX >= 0 && x <= hovX) {
        ctx.fillStyle = 'rgba(124, 138, 255, 0.45)';
      } else {
        ctx.fillStyle = 'rgba(255, 255, 255, 0.20)';
      }

      ctx.beginPath();
      ctx.roundRect(x, y, barW, barH, 1.5);
      ctx.fill();
    }
  });

  function togglePlay() {
    if (!audioEl) return;
    if (playing) {
      audioEl.pause();
    } else {
      audioEl.play().catch(() => {});
    }
  }

  function seek(e: MouseEvent) {
    if (!canvasEl || !audioEl) return;
    const rect = canvasEl.getBoundingClientRect();
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const targetDur = audioEl.duration || duration;
    if (targetDur > 0 && Number.isFinite(targetDur)) {
      audioEl.currentTime = ratio * targetDur;
      currentTime = audioEl.currentTime;
      if (!playing) audioEl.play().catch(() => {});
    }
  }

  function handleMouseMove(e: MouseEvent) {
    if (!canvasEl) return;
    const rect = canvasEl.getBoundingClientRect();
    hoverRatio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
  }
</script>

<div class="rounded-lg border border-white/[0.07] bg-[#12151d] p-3 flex flex-col gap-2 max-w-xl">
  <div class="flex items-center gap-3">
    <button
      type="button"
      onclick={togglePlay}
      class="w-9 h-9 rounded-full bg-[#7c8aff]/18 hover:bg-[#7c8aff]/30 text-[#a5b0ff] flex items-center justify-center shrink-0 transition cursor-pointer"
      aria-label={playing ? 'Pause audio' : 'Play audio'}
    >
      {#if playing}
        <svg class="w-4 h-4" viewBox="0 0 24 24" fill="currentColor">
          <rect x="6" y="5" width="4" height="14" rx="1" />
          <rect x="14" y="5" width="4" height="14" rx="1" />
        </svg>
      {:else}
        <svg class="w-4 h-4 ml-0.5" viewBox="0 0 24 24" fill="currentColor">
          <path d="M7 5.5v13l11-6.5z" />
        </svg>
      {/if}
    </button>

    <div class="flex-1 min-w-0">
      <div class="flex items-center justify-between gap-2 mb-1">
        <span class="text-xs font-medium text-[#e4e7f0] truncate">{attachment.filename}</span>
        <div class="flex items-center gap-2 shrink-0 font-mono-meta text-[11px] text-[#7a8296]">
          {#if attachment.sample_rate}
            <span>{(attachment.sample_rate / 1000).toFixed(1).replace(/\.0$/, '')}kHz</span>
          {/if}
          <span>{formatBytes(attachment.size_bytes)}</span>
        </div>
      </div>

      <canvas
        bind:this={canvasEl}
        onclick={seek}
        onmousemove={handleMouseMove}
        onmouseleave={() => (hoverRatio = null)}
        class="w-full h-9 cursor-pointer block"
      ></canvas>
    </div>

    <a
      href={`${attachment.content_url}?download=1`}
      download={attachment.filename}
      class="p-1.5 rounded-md text-[#7a8296] hover:text-[#e4e7f0] hover:bg-white/[0.06] transition shrink-0"
      title="Download raw audio"
    >
      <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
        <path d="M12 3v12m0 0l-4-4m4 4l4-4M4 17v2a2 2 0 002 2h12a2 2 0 002-2v-2" />
      </svg>
    </a>
  </div>

  <div class="flex items-center justify-between font-mono-meta text-[10px] text-[#6a7285] pl-12">
    <span>{formatDuration(currentTime * 1000)}</span>
    <span>{formatDuration(duration * 1000)}</span>
  </div>

  <audio
    bind:this={audioEl}
    src={attachment.content_url}
    preload="metadata"
    onplay={() => (playing = true)}
    onpause={() => (playing = false)}
    onended={() => {
      playing = false;
      currentTime = 0;
    }}
    ontimeupdate={() => {
      if (audioEl) currentTime = audioEl.currentTime;
    }}
    onloadedmetadata={() => {
      if (audioEl && Number.isFinite(audioEl.duration)) loadedDuration = audioEl.duration;
    }}
  ></audio>
</div>
