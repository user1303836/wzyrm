<script lang="ts">
  import type { SavedLink } from '../lib/saveFeedback';

  let { notice }: { notice: SavedLink | string } = $props();
</script>

{#if typeof notice === 'string'}
  {notice}
{:else}
  <span class="truncate">{notice.message}</span>
  <button type="button" class="shrink-0 px-1.5 font-medium underline underline-offset-2 cursor-pointer"
    onclick={notice.show}>Show</button>
{/if}
