<script lang="ts">
  import Icon from './Icon.svelte';

  let { name }: { name: string } = $props();
</script>

<span class="inline-flex items-center gap-1 max-w-full min-w-0 align-middle" data-tag-label>
  <Icon name="tag" size={12} class="shrink-0" />
  <span class="sr-only" data-search-ignore>Tag </span><span class="truncate">{name}</span>
</span>
