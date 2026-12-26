<script lang="ts">
  import {
    computeMirrorDestinationPreview,
    computeTriState,
    ensureCustomMappingOverrides,
    groupGuildChannels,
    slugifyDiscordName,
    toggleTriStateGroup,
    type DiscordChannel,
    type ImportChannelMapping,
    type ImportMapping,
    type ImportOptions,
    type TriState
  } from '../../lib/discordImport';
  import type { DiscordImportState } from '../../lib/discordImportState.svelte';
  import { safeExternalLink } from '../../lib/externalLink';
  import { openExternalUrl } from '../../lib/native';
  import type { Category, Channel } from '../../lib/types';
  import Icon from '../Icon.svelte';

  let {
    state: imp,
    existingChannels,
    existingCategories,
    onBack,
    onContinue
  }: {
    state: DiscordImportState;
    existingChannels: Channel[];
    existingCategories: Category[];
    onBack: () => void;
    onContinue: () => void;
  } = $props();

  let search = $state('');
  let expandedGuilds = $state<Set<string>>(new Set());
  let expandedCategories = $state<Set<string>>(new Set());
  let expandedDMs = $state(true);
  let moreOptionsOpen = $state(false);

  // Auto-expand the first guild when entering Step 2.
  $effect(() => {
    if (imp.guilds.length > 0 && expandedGuilds.size === 0) {
      const firstId = imp.guilds[0].id;
      expandedGuilds = new Set([firstId]);
      if (imp.mode !== 'archive_json') {
        void imp.loadGuildSources(firstId);
      }
    }
  });

  const selectedChannelsSet = $derived(new Set(imp.scope.channel_ids));
  const selectedThreadsSet = $derived(new Set(imp.scope.thread_ids));
  const selectedDMsSet = $derived(new Set(imp.scope.dm_channel_ids));

  const query = $derived(search.trim().toLowerCase());

  function guildStructure(guildId: string) {
    const detail = imp.guildDetails[guildId];
    const grouped = groupGuildChannels(guildId, detail?.channels ?? [], detail?.categories ?? []);

    const filteredGroups = query
      ? grouped.groups
          .map((g) => ({
            ...g,
            channels: g.channels.filter((ch) => {
              if (ch.name.toLowerCase().includes(query) || g.name.toLowerCase().includes(query)) return true;
              const ths = grouped.threadsByParent.get(ch.id) ?? [];
              return ths.some((t) => t.name.toLowerCase().includes(query));
            })
          }))
          .filter((g) => g.channels.length > 0)
      : grouped.groups;

    return {
      detail,
      groups: filteredGroups,
      allTopChannels: grouped.topChannels,
      orphanThreadIds: grouped.orphanThreadIds,
      threadsByParent: grouped.threadsByParent,
      catById: grouped.catById
    };
  }

  function guildSelectableIds(guildId: string): { channelIds: string[]; threadIds: string[]; orphanIds: string[] } {
    const struct = guildStructure(guildId);
    const channelIds: string[] = [];
    const orphanIds: string[] = [];
    const threadIds: string[] = [];
    for (const ch of struct.allTopChannels) {
      if (struct.orphanThreadIds.has(ch.id)) {
        orphanIds.push(ch.id);
      } else {
        channelIds.push(ch.id);
      }
      for (const th of struct.threadsByParent.get(ch.id) ?? []) threadIds.push(th.id);
    }
    return { channelIds, threadIds, orphanIds };
  }

  function guildTriState(guildId: string): TriState {
    const { channelIds, threadIds, orphanIds } = guildSelectableIds(guildId);
    const combined = [...channelIds, ...orphanIds, ...(imp.scope.include_threads ? threadIds : [])];
    if (combined.length === 0) {
      return (imp.scope.guild_ids ?? []).includes(guildId) || imp.scope.guild_id === guildId ? 'checked' : 'unchecked';
    }
    const sel = new Set([...imp.scope.channel_ids, ...imp.scope.thread_ids]);
    return computeTriState(combined, sel);
  }

  function toggleExpandGuild(guildId: string) {
    const next = new Set(expandedGuilds);
    if (next.has(guildId)) {
      next.delete(guildId);
    } else {
      next.add(guildId);
      if (imp.mode !== 'archive_json') void imp.loadGuildSources(guildId);
    }
    expandedGuilds = next;
  }

  function toggleExpandCategory(key: string) {
    const next = new Set(expandedCategories);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    expandedCategories = next;
  }

  function commitScopeSets(nextCh: Set<string>, nextTh: Set<string>, nextDm: Set<string>) {
    const activeGuilds = new Set<string>();
    const selectedSources: Array<{ id: string; name: string }> = [];
    for (const g of imp.guilds) {
      const struct = guildStructure(g.id);
      const { channelIds, threadIds, orphanIds } = guildSelectableIds(g.id);
      if (
        channelIds.some((id) => nextCh.has(id)) ||
        orphanIds.some((id) => nextTh.has(id)) ||
        threadIds.some((id) => nextTh.has(id))
      ) {
        activeGuilds.add(g.id);
      }
      for (const ch of struct.allTopChannels) {
        const isOrphan = struct.orphanThreadIds.has(ch.id);
        if (isOrphan ? nextTh.has(ch.id) : nextCh.has(ch.id)) {
          selectedSources.push({ id: ch.id, name: ch.name });
        }
      }
    }
    for (const dm of imp.dms) {
      if (nextDm.has(dm.id)) selectedSources.push({ id: dm.id, name: dm.name });
    }
    const activeGuildArr = [...activeGuilds];
    imp.updateScope({
      ...imp.scope,
      guild_id: activeGuildArr[0] ?? '',
      guild_ids: activeGuildArr,
      channel_ids: [...nextCh],
      thread_ids: [...nextTh],
      dm_channel_ids: [...nextDm]
    });
    if (imp.mapping.mode === 'custom') {
      const nextMapping = ensureCustomMappingOverrides(imp.mapping, selectedSources);
      if (nextMapping !== imp.mapping) imp.updateMapping(nextMapping);
    }
  }

  function toggleGuild(guildId: string) {
    const detail = imp.guildDetails[guildId];
    if (!detail?.loaded && imp.mode !== 'archive_json') {
      const nextExp = new Set(expandedGuilds);
      nextExp.add(guildId);
      expandedGuilds = nextExp;
      void imp.loadGuildSources(guildId);
      return;
    }
    const { channelIds, threadIds, orphanIds } = guildSelectableIds(guildId);
    const state = guildTriState(guildId);
    const nextCh = new Set(imp.scope.channel_ids);
    const nextTh = new Set(imp.scope.thread_ids);
    if (state === 'checked') {
      for (const id of channelIds) nextCh.delete(id);
      for (const id of orphanIds) nextTh.delete(id);
      for (const id of threadIds) nextTh.delete(id);
    } else {
      for (const id of channelIds) nextCh.add(id);
      for (const id of orphanIds) nextTh.add(id);
      if (imp.scope.include_threads) {
        for (const id of threadIds) nextTh.add(id);
      }
    }
    commitScopeSets(nextCh, nextTh, new Set(imp.scope.dm_channel_ids));
  }

  function toggleCategoryGroup(
    channels: DiscordChannel[],
    threadsByParent: Map<string, DiscordChannel[]>,
    orphanThreadIds: Set<string>
  ) {
    const allIds = channels.map((c) => c.id);
    const sel = new Set([...imp.scope.channel_ids, ...imp.scope.thread_ids]);
    const current = computeTriState(allIds, sel);
    const nextCh = new Set(imp.scope.channel_ids);
    const nextTh = new Set(imp.scope.thread_ids);
    if (current === 'checked') {
      for (const ch of channels) {
        if (orphanThreadIds.has(ch.id)) nextTh.delete(ch.id);
        else nextCh.delete(ch.id);
        for (const th of threadsByParent.get(ch.id) ?? []) nextTh.delete(th.id);
      }
    } else {
      for (const ch of channels) {
        if (orphanThreadIds.has(ch.id)) nextTh.add(ch.id);
        else nextCh.add(ch.id);
        if (imp.scope.include_threads) {
          for (const th of threadsByParent.get(ch.id) ?? []) nextTh.add(th.id);
        }
      }
    }
    commitScopeSets(nextCh, nextTh, new Set(imp.scope.dm_channel_ids));
  }

  function toggleChannel(ch: DiscordChannel, childThreads: DiscordChannel[], isOrphanThread = false) {
    if (isOrphanThread) {
      toggleThread(ch.id);
      return;
    }
    const nextCh = new Set(imp.scope.channel_ids);
    const nextTh = new Set(imp.scope.thread_ids);
    if (nextCh.has(ch.id)) {
      nextCh.delete(ch.id);
      for (const th of childThreads) nextTh.delete(th.id);
    } else {
      nextCh.add(ch.id);
      if (imp.scope.include_threads) {
        for (const th of childThreads) nextTh.add(th.id);
      }
    }
    commitScopeSets(nextCh, nextTh, new Set(imp.scope.dm_channel_ids));
  }

  function toggleThread(thId: string) {
    const nextTh = new Set(imp.scope.thread_ids);
    if (nextTh.has(thId)) nextTh.delete(thId);
    else nextTh.add(thId);
    commitScopeSets(new Set(imp.scope.channel_ids), nextTh, new Set(imp.scope.dm_channel_ids));
  }

  function toggleDM(dmId: string) {
    const nextDm = new Set(imp.scope.dm_channel_ids);
    if (nextDm.has(dmId)) nextDm.delete(dmId);
    else nextDm.add(dmId);
    commitScopeSets(new Set(imp.scope.channel_ids), new Set(imp.scope.thread_ids), nextDm);
  }

  function toggleAllDMs() {
    const ids = filteredDMs.map((d) => d.id);
    const nextDm = toggleTriStateGroup(ids, selectedDMsSet);
    commitScopeSets(new Set(imp.scope.channel_ids), new Set(imp.scope.thread_ids), nextDm);
  }

  const filteredDMs = $derived(
    query ? imp.dms.filter((d) => d.name.toLowerCase().includes(query)) : imp.dms
  );

  // Selected source list for destination preview & custom mapping
  const selectedSourceEntries = $derived.by(() => {
    const entries: Array<{ id: string; name: string; categoryName?: string; isDM?: boolean; isThread?: boolean }> = [];
    for (const g of imp.guilds) {
      const struct = guildStructure(g.id);
      for (const ch of struct.allTopChannels) {
        const isOrphan = struct.orphanThreadIds.has(ch.id);
        if (isOrphan ? selectedThreadsSet.has(ch.id) : selectedChannelsSet.has(ch.id)) {
          const catId = ch.category_id || (!isOrphan ? ch.parent_id || '' : '');
          const catName = struct.catById.get(catId)?.name || g.name;
          entries.push({ id: ch.id, name: ch.name, categoryName: catName, isDM: false, isThread: isOrphan });
        }
      }
    }
    for (const dm of imp.dms) {
      if (selectedDMsSet.has(dm.id)) {
        entries.push({ id: dm.id, name: dm.name, categoryName: imp.mapping.dm_category_name || 'Discord DMs', isDM: true });
      }
    }
    return entries;
  });

  const mirrorPreview = $derived(
    computeMirrorDestinationPreview(
      selectedSourceEntries,
      existingChannels,
      existingCategories,
      imp.mapping.dm_category_name || 'Discord DMs'
    )
  );

  const nonScratchpadChannels = $derived(existingChannels.filter((c) => c.kind !== 'scratchpad'));

  function setMappingStrategy(mode: ImportMapping['mode']) {
    let next: ImportMapping = { ...imp.mapping, mode };
    if (mode === 'single' && !next.target_channel_id && nonScratchpadChannels.length > 0) {
      next.target_channel_id = nonScratchpadChannels[0].id;
      next.target_channel_slug = nonScratchpadChannels[0].slug;
    } else if (mode === 'custom') {
      next = ensureCustomMappingOverrides(next, selectedSourceEntries);
    }
    imp.updateMapping(next);
  }

  function setSingleChannel(channelId: string) {
    const found = existingChannels.find((c) => c.id === channelId);
    imp.updateMapping({
      ...imp.mapping,
      mode: 'single',
      target_channel_id: found?.id ?? null,
      target_channel_slug: found?.slug ?? ''
    });
  }

  function customOverrideValue(sourceId: string): string {
    const ov = imp.mapping.channel_overrides?.[sourceId];
    if (!ov) return '__new__';
    if (typeof ov === 'string') return ov || '__new__';
    return ov.create_new || !ov.target_channel_id ? '__new__' : ov.target_channel_id;
  }

  function setCustomOverride(sourceId: string, sourceName: string, targetValue: string) {
    const overrides = { ...(imp.mapping.channel_overrides ?? {}) };
    if (targetValue === '__new__') {
      overrides[sourceId] = {
        source_channel_id: sourceId,
        source_name: sourceName,
        target_channel_id: null,
        target_channel_slug: slugifyDiscordName(sourceName),
        target_channel_name: sourceName,
        create_new: true
      } satisfies ImportChannelMapping;
    } else {
      const ch = existingChannels.find((c) => c.id === targetValue);
      overrides[sourceId] = {
        source_channel_id: sourceId,
        source_name: sourceName,
        target_channel_id: ch?.id ?? targetValue,
        target_channel_slug: ch?.slug ?? '',
        target_channel_name: ch?.name ?? '',
        create_new: false
      } satisfies ImportChannelMapping;
    }
    imp.updateMapping({ ...imp.mapping, channel_overrides: overrides });
  }

  function toggleOpt<K extends keyof ImportOptions>(key: K) {
    const next = { ...imp.options, [key]: !imp.options[key] };
    imp.updateOptions(next);
    if (key === 'preserve_threads') {
      const include = Boolean(next.preserve_threads);
      if (!include) {
        // Keep explicitly selected standalone/orphan threads, clear nested child threads.
        const orphanIds = new Set<string>();
        for (const g of imp.guilds) {
          for (const id of guildStructure(g.id).orphanThreadIds) orphanIds.add(id);
        }
        imp.updateScope({
          ...imp.scope,
          include_threads: false,
          thread_ids: imp.scope.thread_ids.filter((id) => orphanIds.has(id))
        });
      } else {
        imp.updateScope({ ...imp.scope, include_threads: true });
      }
    }
  }

  function triAria(state: TriState): 'true' | 'false' | 'mixed' {
    return state === 'checked' ? 'true' : state === 'mixed' ? 'mixed' : 'false';
  }

  function openInviteLink(url: string) {
    if (!safeExternalLink(url)) return;
    void openExternalUrl(url).catch(() => {});
  }

  const canProceed = $derived(
    imp.selectedContainerCount > 0 &&
      (imp.mapping.mode !== 'single' || Boolean(imp.mapping.target_channel_id))
  );
</script>

<div class="flex flex-col h-full min-h-0">
  <div class="flex-1 min-h-0 grid grid-cols-1 md:grid-cols-[minmax(0,1fr)_minmax(0,1.05fr)] divide-y md:divide-y-0 md:divide-x divide-[var(--border-hairline)] overflow-hidden">
    <!-- Left Pane: Tri-State Source Tree -->
    <div class="flex flex-col min-h-0 overflow-hidden">
      <div class="px-4 py-2.5 border-b border-[var(--border-hairline)] flex items-center gap-2 shrink-0">
        <div class="relative flex-1 min-w-0">
          <Icon name="search" size={13} class="absolute left-2.5 top-1/2 -translate-y-1/2 text-[var(--ink-muted)] pointer-events-none" />
          <input
            type="text"
            bind:value={search}
            placeholder="Filter channels, threads, DMs…"
            class="w-full h-7 pl-7 pr-2.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] focus:border-[var(--accent)] text-[11.5px] text-[var(--ink-primary)] outline-none"
          />
        </div>
        <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] tabular-nums shrink-0">
          {imp.selectedContainerCount} selected
        </span>
      </div>

      <div class="flex-1 overflow-y-auto px-3 py-2 space-y-1">
        {#if imp.sourcesLoading && imp.guilds.length === 0 && imp.dms.length === 0}
          <div class="py-8 text-center text-[11.5px] text-[var(--ink-muted)]">Loading servers and channels…</div>
        {:else if imp.sourcesError}
          <div role="alert" class="p-3 rounded-lg bg-[var(--status-danger-soft)] text-[11.5px] text-[var(--status-danger-ink)] space-y-2">
            <div>{imp.sourcesError}</div>
            <button type="button" onclick={() => void imp.loadRootSources()} class="underline cursor-pointer">Try again</button>
          </div>
        {:else if imp.guilds.length === 0 && imp.dms.length === 0}
          <div class="py-8 px-4 text-center space-y-3">
            <div class="space-y-1">
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">No servers found yet</div>
              <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed">
                {#if imp.mode === 'api_bot'}
                  Add your bot to the Discord server you want to import from, then click Refresh servers.
                {:else}
                  No Discord servers or conversations were found for this source.
                {/if}
              </p>
            </div>
            {#if imp.mode !== 'archive_json'}
              <div class="flex flex-wrap items-center justify-center gap-2">
                {#if imp.session?.invite_url}
                  <button
                    type="button"
                    onclick={() => openInviteLink(imp.session!.invite_url!)}
                    class="min-h-7 px-2.5 py-1 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium leading-tight inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer"
                  >
                    <span>Add bot to your server</span>
                    <Icon name="external-link" size={12} />
                  </button>
                {/if}
                <button
                  type="button"
                  disabled={imp.sourcesLoading}
                  onclick={() => void imp.loadRootSources()}
                  class="min-h-7 px-2.5 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium leading-tight text-[var(--ink-primary)] inline-flex items-center gap-1 transition-colors duration-100 cursor-pointer disabled:opacity-50"
                >
                  <Icon name="refresh" size={12} />
                  <span>{imp.sourcesLoading ? 'Checking…' : 'Refresh servers'}</span>
                </button>
              </div>
            {/if}
          </div>
        {:else}
          {#each imp.guilds as guild (guild.id)}
            {@const expanded = expandedGuilds.has(guild.id)}
            {@const gState = guildTriState(guild.id)}
            {@const struct = guildStructure(guild.id)}
            <div class="space-y-0.5">
              <div class="flex items-center gap-1 px-1.5 py-1.5 rounded-md hover:bg-[var(--bg-hover)] transition-colors duration-100">
                <button
                  type="button"
                  onclick={() => toggleExpandGuild(guild.id)}
                  aria-expanded={expanded}
                  aria-label={`Toggle ${guild.name}`}
                  class="p-0.5 text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer shrink-0"
                >
                  <Icon name={expanded ? 'chevron-down' : 'chevron-right'} size={13} />
                </button>
                <button
                  type="button"
                  role="checkbox"
                  aria-checked={triAria(gState)}
                  onclick={() => toggleGuild(guild.id)}
                  class="flex items-center gap-2 min-w-0 flex-1 text-left cursor-pointer"
                >
                  <span
                    class={`w-3.5 h-3.5 rounded-xs border flex items-center justify-center shrink-0 ${
                      gState === 'checked'
                        ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)]'
                        : gState === 'mixed'
                          ? 'bg-[var(--accent-soft)] border-[var(--accent)] text-[var(--accent)]'
                          : 'bg-[var(--bg-canvas)] border-[var(--border-strong)]'
                    }`}
                  >
                    {#if gState === 'checked'}
                      <Icon name="check" size={10} strokeWidth={2.4} />
                    {:else if gState === 'mixed'}
                      <Icon name="minus" size={10} strokeWidth={2.4} />
                    {/if}
                  </span>
                  <Icon name="server" size={13} class="text-[var(--ink-muted)] shrink-0" />
                  <span class="text-[12.5px] font-medium text-[var(--ink-primary)] truncate" title={guild.name}>{guild.name}</span>
                </button>
              </div>

              {#if expanded}
                <div class="pl-5 space-y-1">
                  {#if struct.detail?.loading}
                    <div class="py-2 px-2 text-[11px] text-[var(--ink-muted)]">Loading channels…</div>
                  {:else if struct.detail?.error}
                    <div class="py-1.5 px-2 text-[11px] text-[var(--status-danger-ink)] flex items-center gap-2">
                      <span>{struct.detail.error}</span>
                      <button type="button" onclick={() => void imp.loadGuildSources(guild.id, true)} class="underline cursor-pointer">
                        Retry
                      </button>
                    </div>
                  {:else if struct.groups.length === 0}
                    <div class="py-1.5 px-2 text-[11px] text-[var(--ink-muted)]">No matching channels.</div>
                  {:else}
                    {#each struct.groups as group (group.id)}
                      {@const catCollapsed = expandedCategories.has(group.id)}
                      {@const catState = computeTriState(
                        group.channels.map((c) => c.id),
                        new Set([...imp.scope.channel_ids, ...imp.scope.thread_ids])
                      )}
                      <div class="space-y-0.5">
                        <div class="flex items-center gap-1 px-1 py-1 rounded-md hover:bg-[var(--bg-hover)] transition-colors duration-100">
                          <button
                            type="button"
                            onclick={() => toggleExpandCategory(group.id)}
                            aria-expanded={!catCollapsed}
                            class="p-0.5 text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer shrink-0"
                          >
                            <Icon name={catCollapsed ? 'chevron-right' : 'chevron-down'} size={12} />
                          </button>
                          <button
                            type="button"
                            role="checkbox"
                            aria-checked={triAria(catState)}
                            onclick={() => toggleCategoryGroup(group.channels, struct.threadsByParent, struct.orphanThreadIds)}
                            class="flex items-center gap-2 min-w-0 flex-1 text-left cursor-pointer"
                          >
                            <span
                              class={`w-3.5 h-3.5 rounded-xs border flex items-center justify-center shrink-0 ${
                                catState === 'checked'
                                  ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)]'
                                  : catState === 'mixed'
                                    ? 'bg-[var(--accent-soft)] border-[var(--accent)] text-[var(--accent)]'
                                    : 'bg-[var(--bg-canvas)] border-[var(--border-strong)]'
                              }`}
                            >
                              {#if catState === 'checked'}
                                <Icon name="check" size={10} strokeWidth={2.4} />
                              {:else if catState === 'mixed'}
                                <Icon name="minus" size={10} strokeWidth={2.4} />
                              {/if}
                            </span>
                            <span class="text-[11px] font-medium text-[var(--ink-muted)] truncate" title={group.name}>{group.name}</span>
                          </button>
                        </div>

                        {#if !catCollapsed}
                          <div class="pl-5 space-y-0.5">
                            {#each group.channels as ch (ch.id)}
                              {@const chThreads = struct.threadsByParent.get(ch.id) ?? []}
                              {@const isOrphan = struct.orphanThreadIds.has(ch.id)}
                              {@const checked = isOrphan ? selectedThreadsSet.has(ch.id) : selectedChannelsSet.has(ch.id)}
                              <div>
                                <button
                                  type="button"
                                  role="checkbox"
                                  aria-checked={checked ? 'true' : 'false'}
                                  onclick={() => toggleChannel(ch, chThreads, isOrphan)}
                                  class="w-full flex items-center justify-between gap-2 px-2 py-1 rounded-md hover:bg-[var(--bg-hover)] text-left transition-colors duration-100 cursor-pointer"
                                >
                                  <span class="flex items-center gap-2 min-w-0">
                                    <span
                                      class={`w-3.5 h-3.5 rounded-xs border flex items-center justify-center shrink-0 ${
                                        checked
                                          ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)]'
                                          : 'bg-[var(--bg-canvas)] border-[var(--border-strong)]'
                                      }`}
                                    >
                                      {#if checked}<Icon name="check" size={10} strokeWidth={2.4} />{/if}
                                    </span>
                                    <Icon name={isOrphan ? 'reply' : 'hash'} size={12} class="text-[var(--ink-muted)] shrink-0" />
                                    <span class="text-[12px] text-[var(--ink-primary)] truncate" title={ch.name}>{ch.name}</span>
                                  </span>
                                  {#if (ch.message_count ?? ch.message_count_estimate ?? 0) > 0}
                                    <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] tabular-nums shrink-0">
                                      {(ch.message_count ?? ch.message_count_estimate ?? 0).toLocaleString()}
                                    </span>
                                  {/if}
                                </button>

                                {#if chThreads.length > 0}
                                  <div class="pl-6 space-y-0.5">
                                    {#each chThreads as th (th.id)}
                                      {@const thChecked = selectedThreadsSet.has(th.id)}
                                      <button
                                        type="button"
                                        role="checkbox"
                                        aria-checked={thChecked ? 'true' : 'false'}
                                        onclick={() => toggleThread(th.id)}
                                        class="w-full flex items-center justify-between gap-2 px-2 py-1 rounded-md hover:bg-[var(--bg-hover)] text-left transition-colors duration-100 cursor-pointer"
                                      >
                                        <span class="flex items-center gap-2 min-w-0">
                                          <span
                                            class={`w-3.5 h-3.5 rounded-xs border flex items-center justify-center shrink-0 ${
                                              thChecked
                                                ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)]'
                                                : 'bg-[var(--bg-canvas)] border-[var(--border-strong)]'
                                            }`}
                                          >
                                            {#if thChecked}<Icon name="check" size={10} strokeWidth={2.4} />{/if}
                                          </span>
                                          <Icon name="reply" size={11} class="text-[var(--ink-muted)] shrink-0" />
                                          <span class="text-[11.5px] text-[var(--ink-secondary)] truncate" title={th.name}>{th.name}</span>
                                        </span>
                                        {#if th.archived}
                                          <span class="font-mono-meta text-[10px] text-[var(--ink-muted)] shrink-0">archived</span>
                                        {/if}
                                      </button>
                                    {/each}
                                  </div>
                                {/if}
                              </div>
                            {/each}
                          </div>
                        {/if}
                      </div>
                    {/each}
                  {/if}
                </div>
              {/if}
            </div>
          {/each}

          <!-- DMs section -->
          {#if filteredDMs.length > 0}
            {@const dmState = computeTriState(filteredDMs.map((d) => d.id), selectedDMsSet)}
            <div class="pt-1 space-y-0.5">
              <div class="flex items-center gap-1 px-1.5 py-1.5 rounded-md hover:bg-[var(--bg-hover)] transition-colors duration-100">
                <button
                  type="button"
                  onclick={() => (expandedDMs = !expandedDMs)}
                  aria-expanded={expandedDMs}
                  class="p-0.5 text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer shrink-0"
                >
                  <Icon name={expandedDMs ? 'chevron-down' : 'chevron-right'} size={13} />
                </button>
                <button
                  type="button"
                  role="checkbox"
                  aria-checked={triAria(dmState)}
                  onclick={toggleAllDMs}
                  class="flex items-center gap-2 min-w-0 flex-1 text-left cursor-pointer"
                >
                  <span
                    class={`w-3.5 h-3.5 rounded-xs border flex items-center justify-center shrink-0 ${
                      dmState === 'checked'
                        ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)]'
                        : dmState === 'mixed'
                          ? 'bg-[var(--accent-soft)] border-[var(--accent)] text-[var(--accent)]'
                          : 'bg-[var(--bg-canvas)] border-[var(--border-strong)]'
                    }`}
                  >
                    {#if dmState === 'checked'}
                      <Icon name="check" size={10} strokeWidth={2.4} />
                    {:else if dmState === 'mixed'}
                      <Icon name="minus" size={10} strokeWidth={2.4} />
                    {/if}
                  </span>
                  <Icon name="users" size={13} class="text-[var(--ink-muted)] shrink-0" />
                  <span class="text-[12.5px] font-medium text-[var(--ink-primary)] truncate">Direct Messages</span>
                </button>
              </div>

              {#if expandedDMs}
                <div class="pl-6 space-y-0.5">
                  {#each filteredDMs as dm (dm.id)}
                    {@const checked = selectedDMsSet.has(dm.id)}
                    <button
                      type="button"
                      role="checkbox"
                      aria-checked={checked ? 'true' : 'false'}
                      onclick={() => toggleDM(dm.id)}
                      class="w-full flex items-center justify-between gap-2 px-2 py-1 rounded-md hover:bg-[var(--bg-hover)] text-left transition-colors duration-100 cursor-pointer"
                    >
                      <span class="flex items-center gap-2 min-w-0">
                        <span
                          class={`w-3.5 h-3.5 rounded-xs border flex items-center justify-center shrink-0 ${
                            checked
                              ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)]'
                              : 'bg-[var(--bg-canvas)] border-[var(--border-strong)]'
                          }`}
                        >
                          {#if checked}<Icon name="check" size={10} strokeWidth={2.4} />{/if}
                        </span>
                        <Icon name={dm.type === 3 || dm.kind === 'group_dm' ? 'users' : 'user'} size={12} class="text-[var(--ink-muted)] shrink-0" />
                        <span class="text-[12px] text-[var(--ink-primary)] truncate" title={dm.name}>{dm.name}</span>
                      </span>
                      {#if dm.message_count_estimate != null && dm.message_count_estimate > 0}
                        <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] tabular-nums shrink-0">
                          {dm.message_count_estimate.toLocaleString()}
                        </span>
                      {/if}
                    </button>
                  {/each}
                </div>
              {/if}
            </div>
          {/if}
          {#if imp.mode === 'api_bot' && imp.dms.length === 0 && !imp.sourcesLoading && !imp.sourcesError}
            <div class="mt-2 pt-2.5 px-2 border-t border-[var(--border-hairline)] flex items-start gap-2 text-[11px] text-[var(--ink-muted)] leading-relaxed">
              <Icon name="info" size={13} class="shrink-0 mt-0.5 text-[var(--ink-faint)]" />
              <span>
                Discord bots cannot read personal Direct Messages. To import DMs, use
                <strong class="font-medium text-[var(--ink-secondary)]">Import Archive File</strong>{#if imp.userModeEnabled}{' '}or <strong class="font-medium text-[var(--ink-secondary)]">Direct Account Session</strong>{/if}.
              </span>
            </div>
          {/if}
        {/if}
      </div>
    </div>

    <!-- Right Pane: Destination Mapping & "What to include" -->
    <div class="overflow-y-auto px-5 py-4 space-y-5">
      <!-- Destination Mapping -->
      <div class="space-y-2.5">
        <div class="text-[12px] font-medium text-[var(--ink-primary)]">Destination in wzyrm</div>
        <div class="grid grid-cols-3 gap-1 p-0.5 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)]" role="radiogroup" aria-label="Destination strategy">
          {#each [
            { id: 'mirror', label: 'Mirror structure' },
            { id: 'single', label: 'One channel' },
            { id: 'custom', label: 'Custom' }
          ] as opt (opt.id)}
            <button
              type="button"
              role="radio"
              aria-checked={imp.mapping.mode === opt.id}
              onclick={() => setMappingStrategy(opt.id as ImportMapping['mode'])}
              class={`min-h-7 px-2 py-1 rounded-md text-[11.5px] font-medium leading-tight text-center transition-colors duration-100 cursor-pointer ${
                imp.mapping.mode === opt.id
                  ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] border border-[var(--border-subtle)]'
                  : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
              }`}
            >
              {opt.label}
            </button>
          {/each}
        </div>

        {#if imp.mapping.mode === 'mirror'}
          {#if mirrorPreview.length === 0}
            <p class="text-[11.5px] text-[var(--ink-muted)]">
              Select channels on the left to preview which wzyrm channels will be reused or created.
            </p>
          {:else}
            <div class="max-h-[140px] overflow-y-auto rounded-lg border border-[var(--border-hairline)] divide-y divide-[var(--border-hairline)] text-[11.5px]">
              {#each mirrorPreview as entry (entry.sourceId)}
                <div class="px-2.5 py-1.5 flex items-center justify-between gap-2 min-w-0">
                  <span
                    class="min-w-0 truncate text-[var(--ink-secondary)]"
                    title={entry.isDM ? entry.sourceName : `#${entry.sourceName}`}
                  >
                    {entry.isDM ? entry.sourceName : `#${entry.sourceName}`}
                  </span>
                  <span class="inline-flex items-center gap-1.5 shrink-0 font-mono-meta text-[11px]">
                    <Icon name="arrow-right" size={11} class="text-[var(--ink-faint)] shrink-0" />
                    <span class="text-[var(--ink-primary)] max-w-[160px] truncate" title={`#${entry.slug}`}>#{entry.slug}</span>
                    <span
                      class={`px-1.5 py-px rounded-sm text-[10px] shrink-0 ${
                        entry.existingChannel
                          ? 'bg-[var(--bg-subtle)] text-[var(--ink-secondary)]'
                          : 'bg-[var(--accent-soft)] text-[var(--accent)]'
                      }`}
                    >
                      {entry.existingChannel ? 'existing' : 'new'}
                    </span>
                  </span>
                </div>
              {/each}
            </div>
          {/if}
        {:else if imp.mapping.mode === 'single'}
          <label class="block space-y-1">
            <span class="text-[11px] text-[var(--ink-muted)]">Import all selected messages into</span>
            <select
              value={imp.mapping.target_channel_id ?? ''}
              onchange={(e) => setSingleChannel((e.currentTarget as HTMLSelectElement).value)}
              class="w-full h-8 px-2.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent)]"
            >
              {#each nonScratchpadChannels as ch (ch.id)}
                <option value={ch.id}>#{ch.slug} — {ch.name}</option>
              {/each}
            </select>
          </label>
        {:else}
          {#if selectedSourceEntries.length === 0}
            <p class="text-[11.5px] text-[var(--ink-muted)]">Select channels on the left to map each one.</p>
          {:else}
            <div class="max-h-[160px] overflow-y-auto rounded-lg border border-[var(--border-hairline)] divide-y divide-[var(--border-hairline)]">
              {#each selectedSourceEntries as src (src.id)}
                <div class="px-2.5 py-1.5 flex items-center justify-between gap-2 text-[11.5px] min-w-0">
                  <span
                    class="min-w-0 truncate text-[var(--ink-primary)]"
                    title={src.isDM || src.isThread ? src.name : `#${src.name}`}
                  >
                    {src.isDM || src.isThread ? src.name : `#${src.name}`}
                  </span>
                  <select
                    value={customOverrideValue(src.id)}
                    onchange={(e) => setCustomOverride(src.id, src.name, (e.currentTarget as HTMLSelectElement).value)}
                    class="h-7 max-w-[180px] px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-[11px] text-[var(--ink-primary)] outline-none shrink-0"
                  >
                    <option value="__new__">Create new #{slugifyDiscordName(src.name)}</option>
                    {#each nonScratchpadChannels as ch (ch.id)}
                      <option value={ch.id}>#{ch.slug} (existing)</option>
                    {/each}
                  </select>
                </div>
              {/each}
            </div>
          {/if}
        {/if}
      </div>

      <!-- What to include (User-Selectable Metadata Picker) -->
      <div class="pt-4 border-t border-[var(--border-hairline)] space-y-2.5">
        <div class="text-[12px] font-medium text-[var(--ink-primary)]">What to include</div>
        <div class="space-y-2 text-[12px]">
          <label class="flex items-start gap-2.5 cursor-pointer">
            <input
              type="checkbox"
              checked={imp.options.preserve_timestamps}
              onchange={() => toggleOpt('preserve_timestamps')}
              class="mt-0.5 accent-[var(--accent)] cursor-pointer shrink-0"
            />
            <span class="text-[var(--ink-primary)]">Preserve original timestamps</span>
          </label>

          <label class="flex items-start gap-2.5 cursor-pointer">
            <input
              type="checkbox"
              checked={imp.options.preserve_threads}
              onchange={() => toggleOpt('preserve_threads')}
              class="mt-0.5 accent-[var(--accent)] cursor-pointer shrink-0"
            />
            <span class="text-[var(--ink-primary)]">Keep Discord threads as threads</span>
          </label>

          <label class="flex items-start gap-2.5 cursor-pointer">
            <input
              type="checkbox"
              checked={imp.options.download_attachments}
              onchange={() => toggleOpt('download_attachments')}
              class="mt-0.5 accent-[var(--accent)] cursor-pointer shrink-0"
            />
            <span class="text-[var(--ink-primary)]">Download attachments locally</span>
          </label>

          <label class="flex items-start gap-2.5 cursor-pointer">
            <input
              type="checkbox"
              checked={imp.options.include_author_names}
              onchange={() => toggleOpt('include_author_names')}
              class="mt-0.5 accent-[var(--accent)] cursor-pointer shrink-0"
            />
            <div class="min-w-0">
              <div class="text-[var(--ink-primary)]">Include author names</div>
              <div class="text-[11px] text-[var(--ink-muted)]">Uncheck for clean content-only cards on solo personal servers.</div>
            </div>
          </label>

          <label class="flex items-start gap-2.5 cursor-pointer">
            <input
              type="checkbox"
              checked={imp.options.include_reply_context}
              onchange={() => toggleOpt('include_reply_context')}
              class="mt-0.5 accent-[var(--accent)] cursor-pointer shrink-0"
            />
            <span class="text-[var(--ink-primary)]">Include reply context</span>
          </label>

          <label class="flex items-start gap-2.5 cursor-pointer">
            <input
              type="checkbox"
              checked={imp.options.skip_duplicates}
              onchange={() => toggleOpt('skip_duplicates')}
              class="mt-0.5 accent-[var(--accent)] cursor-pointer shrink-0"
            />
            <span class="text-[var(--ink-primary)]">Skip already-imported messages</span>
          </label>

          <label class="flex items-start gap-2.5 cursor-pointer">
            <input
              type="checkbox"
              checked={imp.options.exhaustive_scan}
              onchange={() => toggleOpt('exhaustive_scan')}
              class="mt-0.5 accent-[var(--accent)] cursor-pointer shrink-0"
            />
            <div class="min-w-0">
              <div class="text-[var(--ink-primary)]">Exhaustive scan (reactions &amp; full metadata — slower)</div>
              <div class="text-[11px] text-[var(--ink-muted)]">Scans full channel history instead of Discord&apos;s fast Search index.</div>
            </div>
          </label>
        </div>

        <!-- Collapsed More options (default OFF for bulk safety) -->
        <div class="pt-1">
          <button
            type="button"
            aria-expanded={moreOptionsOpen}
            onclick={() => (moreOptionsOpen = !moreOptionsOpen)}
            class="inline-flex items-center gap-1 text-[11.5px] font-medium text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
          >
            <Icon name={moreOptionsOpen ? 'chevron-down' : 'chevron-right'} size={13} />
            <span>More options</span>
          </button>

          {#if moreOptionsOpen}
            <div class="mt-2.5 pl-4 space-y-2 border-l border-[var(--border-hairline)] text-[12px]">
              <label class="flex items-start gap-2.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={imp.options.unfurl_links}
                  onchange={() => toggleOpt('unfurl_links')}
                  class="mt-0.5 accent-[var(--accent)] cursor-pointer shrink-0"
                />
                <span class="text-[var(--ink-secondary)]">Archive linked pages (slow)</span>
              </label>

              <label class="flex items-start gap-2.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={imp.options.download_linked_media}
                  onchange={() => toggleOpt('download_linked_media')}
                  class="mt-0.5 accent-[var(--accent)] cursor-pointer shrink-0"
                />
                <span class="text-[var(--ink-secondary)]">Download media links (yt-dlp)</span>
              </label>

              <label class="flex items-start gap-2.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={imp.options.apply_routing_rules}
                  onchange={() => toggleOpt('apply_routing_rules')}
                  class="mt-0.5 accent-[var(--accent)] cursor-pointer shrink-0"
                />
                <span class="text-[var(--ink-secondary)]">Apply auto-routing rules</span>
              </label>

              <label class="block space-y-1 pt-1">
                <span class="text-[11px] text-[var(--ink-muted)]">Add batch tag (optional)</span>
                <input
                  type="text"
                  value={imp.options.batch_tag ?? ''}
                  oninput={(e) =>
                    imp.updateOptions({
                      ...imp.options,
                      batch_tag: (e.currentTarget as HTMLInputElement).value
                    })}
                  placeholder="e.g. discord-archive"
                  class="w-full h-7 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] font-mono-meta text-[11.5px] text-[var(--ink-primary)] outline-none"
                />
              </label>
            </div>
          {/if}
        </div>
      </div>
    </div>
  </div>

  <!-- Footer -->
  <div class="px-6 py-3 border-t border-[var(--border-hairline)] flex items-center justify-between gap-3 shrink-0 bg-[var(--bg-elevated)]">
    <button
      type="button"
      onclick={onBack}
      class="min-h-8 px-3 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium leading-tight text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer"
    >
      <Icon name="arrow-left" size={13} />
      <span>Source</span>
    </button>

    <button
      type="button"
      disabled={!canProceed}
      onclick={onContinue}
      class="min-h-8 px-3.5 py-1.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium leading-tight inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-45"
    >
      <span>Filters</span>
      <Icon name="arrow-right" size={13} />
    </button>
  </div>
</div>
