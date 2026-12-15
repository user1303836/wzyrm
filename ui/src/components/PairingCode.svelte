<script lang="ts">
  let { code }: { code: string } = $props();
</script>

<span class="machine-id">{#if /^[0-9]{6}$/.test(code)}{code.slice(0, 3)}<span>{code.slice(3)}</span>{:else}{code}{/if}</span>

<style>
  .machine-id { display: inline-block; letter-spacing: .12em; margin-inline-end: -.12em; white-space: nowrap; }
  .machine-id span { margin-inline-start: .22em; }
</style>
