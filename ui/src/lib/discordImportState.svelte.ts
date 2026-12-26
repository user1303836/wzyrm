import {
  addExcludedAuthor,
  addExcludedDomain,
  cancelImportBatch,
  createImportBatch,
  createImportSession,
  dateFilterToImportTimestamps,
  defaultImportFilters,
  defaultImportMapping,
  defaultImportOptions,
  defaultImportScope,
  defaultSelectionSpec,
  deleteArchive,
  deleteImportBatch,
  deleteImportSession,
  fetchImportPreview,
  formatAuthSessionError,
  formatImportError,
  getImportBatch,
  getImportProviders,
  isActiveImportStatus,
  isDraftImportStatus,
  isLocalHubConnection,
  isMessageContentIntentError,
  listImportSources,
  mergeActiveImportBatch,
  pauseImportBatch,
  registerLocalArchive,
  removeExcludedAuthor,
  removeExcludedDomain,
  resumeImportBatch,
  rollbackImportBatch,
  setRangeSelection,
  startImportBatch,
  switchSelectionMode,
  toggleMessageSelection,
  updateImportBatch,
  updateImportSelection,
  uploadArchiveFiles,
  type ArchiveSummary,
  type DiscordAuthor,
  type DiscordCategory,
  type DiscordChannel,
  type DiscordDMChannel,
  type DiscordGuild,
  type ImportBatch,
  type ImportFilters,
  type ImportMapping,
  type ImportMode,
  type ImportOptions,
  type ImportProviderMode,
  type ImportScope,
  type ImportSession,
  type MessageContentIntentError,
  type PreviewMessage,
  type SelectionSpec
} from './discordImport';
import type { DateFilterValue } from './dateFilter';

export type ImportWizardStep = 'source' | 'scope' | 'filters' | 'preview' | 'run';

export interface GuildSourcesState {
  categories: DiscordCategory[];
  channels: DiscordChannel[];
  authors: DiscordAuthor[];
  loading: boolean;
  loaded: boolean;
  error: string | null;
}

const DEFAULT_MODES: ImportProviderMode[] = [
  {
    id: 'archive_json',
    name: 'Archive File',
    enabled: true,
    supports_dms: true,
    supports_search_api: false,
    supports_cdn_refresh: true,
    supports_local_media: true,
    supports_retry_failed: false
  },
  {
    id: 'api_bot',
    name: 'Your Own Bot',
    enabled: true,
    supports_dms: false,
    supports_search_api: true,
    supports_cdn_refresh: true,
    supports_local_media: false,
    supports_retry_failed: true
  },
  {
    id: 'api_user',
    name: 'Direct Account Session',
    enabled: false,
    supports_dms: true,
    supports_search_api: true,
    supports_cdn_refresh: true,
    supports_local_media: false,
    supports_retry_failed: true
  }
];

function errMsg(err: unknown, fallback: string): string {
  return formatImportError(err, fallback);
}

export class DiscordImportState {
  step = $state<ImportWizardStep>('source');

  // Capabilities
  providersLoading = $state(false);
  providerModes = $state<ImportProviderMode[]>([...DEFAULT_MODES]);
  localPathAllowed = $state(isLocalHubConnection());

  // Step 1: Source & auth
  mode = $state<ImportMode>('api_bot');
  session = $state<ImportSession | null>(null);
  refreshSession = $state<ImportSession | null>(null);
  connecting = $state(false);
  connectError = $state<string | null>(null);
  intentError = $state<MessageContentIntentError | null>(null);
  refreshConnecting = $state(false);
  refreshError = $state<string | null>(null);
  refreshIntentError = $state<MessageContentIntentError | null>(null);

  archive = $state<ArchiveSummary | null>(null);
  uploading = $state(false);
  uploadProgress = $state<number | null>(null);
  uploadError = $state<string | null>(null);

  // Step 2: Scope, mapping, options
  sourcesLoading = $state(false);
  sourcesError = $state<string | null>(null);
  guilds = $state<DiscordGuild[]>([]);
  dms = $state<DiscordDMChannel[]>([]);
  guildDetails = $state<Record<string, GuildSourcesState>>({});
  knownAuthors = $state<Record<string, DiscordAuthor>>({});

  scope = $state<ImportScope>(defaultImportScope());
  mapping = $state<ImportMapping>(defaultImportMapping());
  options = $state<ImportOptions>(defaultImportOptions());
  batchLabel = $state('');

  // Step 3: Filters
  dateFilter = $state<DateFilterValue | null>(null);
  filters = $state<ImportFilters>(defaultImportFilters());

  // Batch & Step 4: Preview + Selection
  batch = $state<ImportBatch | null>(null);
  batchSyncing = $state(false);
  batchError = $state<string | null>(null);
  configDirty = $state(true);
  selectionResetNotice = $state(false);

  previewItems = $state<PreviewMessage[]>([]);
  previewCursor = $state<string | null>(null);
  previewHasMore = $state(false);
  previewLoading = $state(false);
  previewError = $state<string | null>(null);
  previewTotal = $state<number | null>(null);
  previewTotalApproximate = $state(false);
  previewScanned = $state(0);
  previewMatched = $state(0);
  previewPartialScan = $state(false);
  previewQueryEngine = $state('');
  indexingRetryUntil = $state<number | null>(null);
  rateLimitRetryUntil = $state<number | null>(null);

  selection = $state<SelectionSpec>(defaultSelectionSpec());
  selectionSaving = $state(false);
  autoLoadMore = $state(false);
  focusedIndex = $state(0);
  lastToggleAnchor = $state<number | null>(null);
  inspectedId = $state<string | null>(null);

  // Step 5: Run controls
  runBusy = $state(false);
  runError = $state<string | null>(null);
  pollOffline = $state(false);
  reauthBusy = $state(false);
  reauthError = $state<string | null>(null);
  rollbackBusy = $state(false);

  private controllers = new Set<AbortController>();
  private previewAbort: AbortController | null = null;
  private selectionAbort: AbortController | null = null;
  private selectionTimer: ReturnType<typeof setTimeout> | null = null;
  private retryTimer: ReturnType<typeof setTimeout> | null = null;
  private pollTimer: ReturnType<typeof setTimeout> | null = null;
  private disposed = false;
  private selectionVersion = 0;
  private syncedSelectionVersion = 0;
  private batchArchiveId: string | null = null;
  private customBatchLabel = false;
  private lastBatchNeedsPreviewReset = false;
  private sourcesMode: ImportMode | null = null;
  private modeSnapshots: Partial<
    Record<
      ImportMode,
      {
        guilds: DiscordGuild[];
        dms: DiscordDMChannel[];
        guildDetails: Record<string, GuildSourcesState>;
        scope: ImportScope;
      }
    >
  > = {};

  readonly modeInfo = $derived.by(() => {
    const map = new Map<ImportMode, ImportProviderMode>();
    for (const m of this.providerModes) map.set(m.id, m);
    return map;
  });

  readonly userModeEnabled = $derived(Boolean(this.modeInfo.get('api_user')?.enabled));
  readonly botModeEnabled = $derived(this.modeInfo.get('api_bot')?.enabled !== false);
  readonly archiveModeEnabled = $derived(this.modeInfo.get('archive_json')?.enabled !== false);

  readonly sourceReady = $derived(
    this.mode === 'archive_json'
      ? Boolean(this.archive?.archive_id)
      : Boolean(this.session?.session_id && this.session.mode === this.mode)
  );

  readonly allAuthors = $derived.by(() => {
    const byId = new Map<string, DiscordAuthor>();
    for (const a of Object.values(this.knownAuthors)) {
      if (a.id) byId.set(a.id, a);
    }
    for (const a of this.archive?.authors ?? []) {
      if (a.id) byId.set(a.id, a);
    }
    for (const detail of Object.values(this.guildDetails)) {
      for (const a of detail.authors) {
        if (a.id && !byId.has(a.id)) byId.set(a.id, a);
      }
    }
    for (const dm of this.dms) {
      for (const a of dm.recipients ?? []) {
        if (a.id && !byId.has(a.id)) byId.set(a.id, a);
      }
    }
    for (const msg of this.previewItems) {
      if (msg.author_id && !byId.has(msg.author_id)) {
        byId.set(msg.author_id, {
          id: msg.author_id,
          username: msg.author_username || msg.author_name,
          global_name: msg.author_name,
          is_bot: msg.author_is_bot
        });
      }
    }
    return [...byId.values()];
  });

  private rememberAuthors(authors: ReadonlyArray<DiscordAuthor>) {
    if (authors.length === 0) return;
    let next: Record<string, DiscordAuthor> | null = null;
    for (const a of authors) {
      if (!a.id) continue;
      const cur = (next ?? this.knownAuthors)[a.id];
      if (!cur || (!cur.global_name && a.global_name) || (!cur.display_name && a.display_name)) {
        if (!next) next = { ...this.knownAuthors };
        next[a.id] = cur ? { ...cur, ...a } : a;
      }
    }
    if (next) this.knownAuthors = next;
  }

  readonly authorsById = $derived.by(() => {
    const map = new Map<string, DiscordAuthor>();
    for (const a of this.allAuthors) map.set(a.id, a);
    return map;
  });

  readonly selectedContainerCount = $derived(
    this.scope.channel_ids.length + this.scope.thread_ids.length + this.scope.dm_channel_ids.length
  );

  private trackAbort(): AbortController {
    const c = new AbortController();
    this.controllers.add(c);
    return c;
  }

  private releaseAbort(c: AbortController) {
    this.controllers.delete(c);
  }

  async init(initialBatch?: ImportBatch | null): Promise<void> {
    void this.loadProviders();
    if (initialBatch) {
      this.batch = initialBatch;
      this.mode = initialBatch.mode;
      this.batchLabel = initialBatch.label || '';
      if (initialBatch.scope) this.scope = { ...defaultImportScope(), ...initialBatch.scope };
      if (initialBatch.mapping) this.mapping = { ...defaultImportMapping(), ...initialBatch.mapping };
      if (initialBatch.filters) this.filters = { ...defaultImportFilters(), ...initialBatch.filters };
      if (initialBatch.options) this.options = { ...defaultImportOptions(), ...initialBatch.options };
      if (initialBatch.selection) this.selection = { ...defaultSelectionSpec(), ...initialBatch.selection };
      this.configDirty = false;
      this.step = 'run';
      await this.refreshBatchStatus();
    }
  }

  async loadProviders(): Promise<void> {
    const ctrl = this.trackAbort();
    this.providersLoading = true;
    try {
      const res = await getImportProviders(ctrl.signal);
      if (this.disposed || ctrl.signal.aborted) return;
      if (typeof res.local_path_allowed === 'boolean') {
        this.localPathAllowed = res.local_path_allowed;
      }
      const discord = res.providers?.find((p) => p.id === 'discord');
      if (discord?.modes?.length) {
        this.providerModes = discord.modes;
        if (!this.modeInfo.get(this.mode)?.enabled) {
          const fallback = discord.modes.find((m) => m.enabled);
          if (fallback) this.mode = fallback.id;
        }
      }
    } catch {
      // Keep default capabilities if offline or endpoint temporarily unreachable.
    } finally {
      this.releaseAbort(ctrl);
      if (!this.disposed) this.providersLoading = false;
    }
  }

  private resetDraftBatch() {
    this.cancelRetryTimer();
    if (this.selectionTimer) {
      clearTimeout(this.selectionTimer);
      this.selectionTimer = null;
    }
    this.previewAbort?.abort();
    this.previewAbort = null;
    this.selectionAbort?.abort();
    this.selectionAbort = null;

    if (this.batch && isDraftImportStatus(this.batch.status)) {
      const oldId = this.batch.id;
      this.batch = null;
      this.batchArchiveId = null;
      void deleteImportBatch(oldId).catch(() => {});
    }
    this.batchError = null;
    this.runError = null;
    this.pollOffline = false;
    this.selectionResetNotice = false;
    this.previewItems = [];
    this.previewCursor = null;
    this.previewHasMore = false;
    this.previewLoading = false;
    this.previewError = null;
    this.previewTotal = null;
    this.previewTotalApproximate = false;
    this.previewScanned = 0;
    this.previewMatched = 0;
    this.previewPartialScan = false;
    this.previewQueryEngine = '';
    this.indexingRetryUntil = null;
    this.rateLimitRetryUntil = null;
    this.selection = defaultSelectionSpec();
    this.selectionVersion = 0;
    this.syncedSelectionVersion = 0;
    this.focusedIndex = 0;
    this.lastToggleAnchor = null;
    this.inspectedId = null;
    this.configDirty = true;
    this.lastBatchNeedsPreviewReset = true;
  }

  // Do not delete a draft archive batch just for peeking at another Step 1 tab;
  // ensureBatch() discards mismatched draft batches only when actually proceeding.
  // Keep each mode's discovered sources & scope isolated so archive channels never leak into Bot/User mode.
  selectMode(next: ImportMode) {
    if (this.mode === next) return;
    const prev = this.mode;
    if (this.sourcesMode === prev) {
      this.modeSnapshots[prev] = {
        guilds: this.guilds,
        dms: this.dms,
        guildDetails: this.guildDetails,
        scope: this.scope
      };
    }

    this.mode = next;
    this.connectError = null;
    this.intentError = null;
    this.uploadError = null;
    this.sourcesError = null;
    this.autoLoadMore = next === 'archive_json';
    if (!this.customBatchLabel) {
      this.batchLabel = next === 'archive_json' ? (this.archive?.label || '') : '';
    }

    const snap = this.modeSnapshots[next];
    const hasConnectedSource =
      next === 'archive_json'
        ? Boolean(this.archive?.archive_id)
        : Boolean(this.session?.session_id && this.session.mode === next);

    if (snap && hasConnectedSource) {
      this.guilds = snap.guilds;
      this.dms = snap.dms;
      this.guildDetails = snap.guildDetails;
      this.scope = snap.scope;
      this.sourcesMode = next;
    } else {
      this.guilds = [];
      this.dms = [];
      this.guildDetails = {};
      this.scope = defaultImportScope();
      this.sourcesMode = null;
      if (next === 'archive_json' && this.archive) {
        this.populateSourcesFromArchive(this.archive);
      } else if (next !== 'archive_json' && this.session?.session_id && this.session.mode === next) {
        void this.loadRootSources();
      }
    }

    this.configDirty = true;
  }

  setBatchLabel(label: string) {
    this.batchLabel = label;
    this.customBatchLabel = Boolean(label.trim());
    this.configDirty = true;
  }

  async connectSession(token: string, mode: 'api_bot' | 'api_user' = this.mode === 'api_user' ? 'api_user' : 'api_bot'): Promise<boolean> {
    const trimmed = token.trim();
    if (!trimmed) {
      this.connectError = 'Paste a Discord token to connect.';
      return false;
    }
    const ctrl = this.trackAbort();
    this.connecting = true;
    this.connectError = null;
    this.intentError = null;
    try {
      const prevId = this.session?.session_id;
      const next = await createImportSession({ provider: 'discord', mode, token: trimmed }, ctrl.signal);
      if (this.disposed || ctrl.signal.aborted) return false;
      if (prevId && prevId !== next.session_id) {
        void deleteImportSession(prevId).catch(() => {});
      }
      const prevArchiveId = this.archive?.archive_id;
      const prevBatchWasArchive = Boolean(
        this.batch && isDraftImportStatus(this.batch.status) && this.batch.mode === 'archive_json'
      );
      this.resetDraftBatch();
      if (prevArchiveId) {
        this.archive = null;
        if (!prevBatchWasArchive) {
          void deleteArchive(prevArchiveId).catch(() => {});
        }
      }
      this.mode = mode;
      this.session = next;
      delete this.modeSnapshots[mode];
      delete this.modeSnapshots.archive_json;
      this.guilds = [];
      this.dms = [];
      this.guildDetails = {};
      this.knownAuthors = {};
      this.scope = defaultImportScope();
      this.sourcesMode = null;
      if (!this.customBatchLabel) this.batchLabel = '';
      this.autoLoadMore = false;
      await this.loadRootSources();
      return true;
    } catch (err) {
      if (this.disposed || ctrl.signal.aborted) return false;
      const intent = isMessageContentIntentError(err);
      if (intent) {
        this.intentError = intent;
      } else {
        this.connectError = formatAuthSessionError(err, mode, 'Could not verify Discord token.');
      }
      return false;
    } finally {
      this.releaseAbort(ctrl);
      if (!this.disposed) this.connecting = false;
    }
  }

  async disconnectSession(): Promise<void> {
    const id = this.session?.session_id;
    const prevMode = this.session?.mode;
    if (!this.batch || this.batch.mode !== 'archive_json') {
      this.resetDraftBatch();
    }
    this.session = null;
    if (prevMode) delete this.modeSnapshots[prevMode];
    if (this.mode !== 'archive_json') {
      this.guilds = [];
      this.dms = [];
      this.guildDetails = {};
      this.knownAuthors = {};
      this.scope = defaultImportScope();
      this.sourcesMode = null;
    }
    if (!this.customBatchLabel) this.batchLabel = '';
    if (id) {
      void deleteImportSession(id).catch(() => {});
    }
  }

  async connectRefreshBotToken(token: string): Promise<boolean> {
    const trimmed = token.trim();
    if (!trimmed) {
      this.refreshError = 'Paste your Bot token to refresh expired server attachments.';
      return false;
    }
    const ctrl = this.trackAbort();
    this.refreshConnecting = true;
    this.refreshError = null;
    this.refreshIntentError = null;
    try {
      const prevId = this.refreshSession?.session_id;
      const next = await createImportSession({ provider: 'discord', mode: 'api_bot', token: trimmed }, ctrl.signal);
      if (this.disposed || ctrl.signal.aborted) return false;
      if (prevId && prevId !== next.session_id) {
        void deleteImportSession(prevId).catch(() => {});
      }
      this.refreshSession = next;
      this.configDirty = true;
      return true;
    } catch (err) {
      if (this.disposed || ctrl.signal.aborted) return false;
      const intent = isMessageContentIntentError(err);
      if (intent) {
        this.refreshIntentError = intent;
      } else {
        this.refreshError = formatAuthSessionError(err, 'api_bot', 'Could not connect Bot token for attachment refresh.');
      }
      return false;
    } finally {
      this.releaseAbort(ctrl);
      if (!this.disposed) this.refreshConnecting = false;
    }
  }

  disconnectRefreshSession(): void {
    const id = this.refreshSession?.session_id;
    this.refreshSession = null;
    this.refreshError = null;
    this.refreshIntentError = null;
    this.configDirty = true;
    if (id) void deleteImportSession(id).catch(() => {});
  }

  async ingestArchiveFiles(files: File[]): Promise<boolean> {
    if (!files.length) return false;
    const ctrl = this.trackAbort();
    this.uploading = true;
    this.uploadProgress = 0;
    this.uploadError = null;
    try {
      const prevId = this.archive?.archive_id;
      const summary = await uploadArchiveFiles(
        files,
        (pct) => {
          if (!this.disposed) this.uploadProgress = pct;
        },
        ctrl.signal
      );
      if (this.disposed || ctrl.signal.aborted) return false;
      if (prevId && prevId !== summary.archive_id) {
        void deleteArchive(prevId).catch(() => {});
      }
      this.applyArchiveSummary(summary);
      return true;
    } catch (err) {
      if (this.disposed || ctrl.signal.aborted) return false;
      this.uploadError = errMsg(err, 'Could not inspect archive file.');
      return false;
    } finally {
      this.releaseAbort(ctrl);
      if (!this.disposed) {
        this.uploading = false;
        this.uploadProgress = null;
      }
    }
  }

  async ingestLocalArchivePath(localPath: string, mediaDir?: string): Promise<boolean> {
    const trimmed = localPath.trim();
    if (!trimmed) {
      this.uploadError = 'Choose a local archive file or folder path.';
      return false;
    }
    const ctrl = this.trackAbort();
    this.uploading = true;
    this.uploadProgress = 30;
    this.uploadError = null;
    try {
      const prevId = this.archive?.archive_id;
      const summary = await registerLocalArchive(trimmed, mediaDir?.trim() || undefined, ctrl.signal);
      if (this.disposed || ctrl.signal.aborted) return false;
      if (prevId && prevId !== summary.archive_id) {
        void deleteArchive(prevId).catch(() => {});
      }
      this.applyArchiveSummary(summary);
      return true;
    } catch (err) {
      if (this.disposed || ctrl.signal.aborted) return false;
      this.uploadError = errMsg(err, 'Could not open local archive path.');
      return false;
    } finally {
      this.releaseAbort(ctrl);
      if (!this.disposed) {
        this.uploading = false;
        this.uploadProgress = null;
      }
    }
  }

  clearArchive(): void {
    const prevId = this.archive?.archive_id;
    this.resetDraftBatch();
    this.archive = null;
    delete this.modeSnapshots.archive_json;
    if (this.mode === 'archive_json') {
      this.guilds = [];
      this.dms = [];
      this.guildDetails = {};
      this.knownAuthors = {};
      this.scope = defaultImportScope();
      this.sourcesMode = null;
    }
    if (!this.customBatchLabel) this.batchLabel = '';
    this.uploadError = null;
    if (prevId) void deleteArchive(prevId).catch(() => {});
  }

  private applyArchiveSummary(summary: ArchiveSummary) {
    this.resetDraftBatch();
    this.mode = 'archive_json';
    this.archive = summary;
    delete this.modeSnapshots.archive_json;
    this.autoLoadMore = true;
    if (!this.customBatchLabel) this.batchLabel = summary.label || 'Discord archive';
    this.populateSourcesFromArchive(summary);
    this.configDirty = true;
  }

  private populateSourcesFromArchive(summary: ArchiveSummary) {
    this.guilds = summary.guilds ?? [];
    this.dms = summary.dms ?? [];
    this.rememberAuthors(summary.authors ?? []);

    const details: Record<string, GuildSourcesState> = {};
    const topCategories = summary.categories ?? [];
    const topChannels = summary.channels ?? [];

    if (this.guilds.length > 0) {
      for (const g of this.guilds) {
        const gChannels = g.channels?.length
          ? g.channels
          : topChannels.filter((c) => !c.guild_id || c.guild_id === g.id);
        const gCats = g.categories?.length
          ? g.categories
          : topCategories.filter((cat) => !cat.guild_id || cat.guild_id === g.id);
        details[g.id] = {
          categories: gCats,
          channels: gChannels,
          authors: summary.authors ?? [],
          loading: false,
          loaded: true,
          error: null
        };
      }
    } else if (topChannels.length > 0) {
      const syntheticId = 'archive';
      this.guilds = [{ id: syntheticId, name: summary.label || 'Exported channels' }];
      details[syntheticId] = {
        categories: topCategories,
        channels: topChannels,
        authors: summary.authors ?? [],
        loading: false,
        loaded: true,
        error: null
      };
    }
    this.guildDetails = details;

    // Pre-select archive channels/DMs so small exports are 1-click ready.
    const chIds: string[] = [];
    const thIds: string[] = [];
    for (const d of Object.values(details)) {
      for (const ch of d.channels) {
        if (ch.is_thread || ch.type === 10 || ch.type === 11 || ch.type === 12) {
          thIds.push(ch.id);
        } else {
          chIds.push(ch.id);
          for (const th of ch.threads ?? []) thIds.push(th.id);
        }
      }
    }
    this.scope = {
      guild_id: this.guilds[0]?.id ?? '',
      guild_ids: this.guilds.map((g) => g.id),
      channel_ids: chIds,
      thread_ids: thIds,
      dm_channel_ids: this.dms.map((dm) => dm.id),
      include_threads: true
    };
    this.sourcesMode = 'archive_json';
  }

  async loadRootSources(): Promise<void> {
    if (!this.session?.session_id) return;
    const sessionMode = this.session.mode;
    const ctrl = this.trackAbort();
    this.sourcesLoading = true;
    this.sourcesError = null;
    try {
      const res = await listImportSources(this.session.session_id, { includeThreads: this.scope.include_threads }, ctrl.signal);
      if (this.disposed || ctrl.signal.aborted || this.mode !== sessionMode) return;
      this.guilds = res.guilds ?? [];
      this.dms = res.dms ?? [];
      this.sourcesMode = sessionMode;
      for (const dm of this.dms) {
        if (dm.recipients?.length) this.rememberAuthors(dm.recipients);
      }
      if (this.guilds.length === 1 && !this.guildDetails[this.guilds[0].id]?.loaded) {
        void this.loadGuildSources(this.guilds[0].id);
      }
    } catch (err) {
      if (this.disposed || ctrl.signal.aborted || this.mode !== sessionMode) return;
      this.sourcesError = errMsg(err, 'Could not load Discord servers and channels.');
    } finally {
      this.releaseAbort(ctrl);
      if (!this.disposed) this.sourcesLoading = false;
    }
  }

  async loadGuildSources(guildId: string, force = false): Promise<void> {
    if (!this.session?.session_id || !guildId) return;
    const existing = this.guildDetails[guildId];
    if (existing?.loading || (existing?.loaded && !force)) return;
    const ctrl = this.trackAbort();
    this.guildDetails = {
      ...this.guildDetails,
      [guildId]: {
        categories: existing?.categories ?? [],
        channels: existing?.channels ?? [],
        authors: existing?.authors ?? [],
        loading: true,
        loaded: existing?.loaded ?? false,
        error: null
      }
    };
    try {
      const res = await listImportSources(
        this.session.session_id,
        { guildId, includeThreads: this.scope.include_threads },
        ctrl.signal
      );
      if (this.disposed || ctrl.signal.aborted) return;
      this.guildDetails = {
        ...this.guildDetails,
        [guildId]: {
          categories: res.categories ?? [],
          channels: res.channels ?? [],
          authors: res.authors ?? [],
          loading: false,
          loaded: true,
          error: null
        }
      };
      if (res.authors?.length) this.rememberAuthors(res.authors);
    } catch (err) {
      if (this.disposed || ctrl.signal.aborted) return;
      this.guildDetails = {
        ...this.guildDetails,
        [guildId]: {
          categories: existing?.categories ?? [],
          channels: existing?.channels ?? [],
          authors: existing?.authors ?? [],
          loading: false,
          loaded: false,
          error: errMsg(err, 'Could not load server channels.')
        }
      };
    } finally {
      this.releaseAbort(ctrl);
    }
  }

  updateScope(next: ImportScope) {
    this.scope = next;
    this.configDirty = true;
  }

  updateMapping(next: ImportMapping) {
    this.mapping = next;
    this.configDirty = true;
  }

  updateOptions(next: ImportOptions) {
    this.options = next;
    this.configDirty = true;
  }

  updateFilters(next: ImportFilters) {
    this.filters = next;
    this.configDirty = true;
  }

  setDateFilter(next: DateFilterValue | null) {
    this.dateFilter = next;
    const { after_ts, before_ts } = dateFilterToImportTimestamps(next);
    this.filters = { ...this.filters, after_ts, before_ts };
    this.configDirty = true;
  }

  resetFilters() {
    this.dateFilter = null;
    this.filters = defaultImportFilters();
    this.configDirty = true;
  }

  private deriveLabel(): string {
    if (this.batchLabel.trim()) return this.batchLabel.trim();
    if (this.mode === 'archive_json' && this.archive?.label) return this.archive.label;
    const gId = this.scope.guild_id || this.scope.guild_ids?.[0];
    if (gId) {
      const g = this.guilds.find((x) => x.id === gId);
      if (g) return g.name;
    }
    if (this.scope.dm_channel_ids.length > 0 && this.scope.channel_ids.length === 0) {
      return this.scope.dm_channel_ids.length === 1
        ? `DM: ${this.dms.find((d) => d.id === this.scope.dm_channel_ids[0])?.name || 'Direct Message'}`
        : `${this.scope.dm_channel_ids.length} Discord DMs`;
    }
    return 'Discord import';
  }

  async ensureBatch(): Promise<ImportBatch | null> {
    const sourceChanged = Boolean(
      this.batch &&
        isDraftImportStatus(this.batch.status) &&
        (this.batch.mode !== this.mode ||
          (this.mode === 'archive_json' && this.batchArchiveId !== (this.archive?.archive_id ?? null)))
    );
    if (sourceChanged) {
      const oldId = this.batch!.id;
      const oldMode = this.batch!.mode;
      this.resetDraftBatch();
      // If the old draft was an archive_json batch and we are now switching away to a live session,
      // clear the deleted archive reference too so switching back won't point at a deleted archive.
      if (oldMode === 'archive_json' && this.mode !== 'archive_json') {
        this.archive = null;
      }
      void oldId;
    }
    if (this.batch && !this.configDirty) {
      this.lastBatchNeedsPreviewReset = false;
      return this.batch;
    }
    const ctrl = this.trackAbort();
    this.batchSyncing = true;
    this.batchError = null;
    this.runError = null;
    this.pollOffline = false;
    this.selectionResetNotice = false;
    try {
      if (!this.batch) {
        const activeSessionId =
          this.session?.session_id && this.session.mode === this.mode ? this.session.session_id : undefined;
        const created = await createImportBatch(
          {
            provider: 'discord',
            mode: this.mode,
            ...(activeSessionId ? { session_id: activeSessionId } : {}),
            ...(this.refreshSession?.session_id ? { refresh_session_id: this.refreshSession.session_id } : {}),
            ...(this.mode === 'archive_json' && this.archive?.archive_id ? { archive_id: this.archive.archive_id } : {}),
            label: this.deriveLabel(),
            scope: this.scope,
            mapping: this.mapping,
            filters: this.filters,
            options: this.options
          },
          ctrl.signal
        );
        if (this.disposed || ctrl.signal.aborted) return null;
        this.batch = created;
        this.batchArchiveId = this.mode === 'archive_json' ? (this.archive?.archive_id ?? null) : null;
        this.selection = created.selection ? { ...defaultSelectionSpec(), ...created.selection } : defaultSelectionSpec();
        this.selectionVersion = 0;
        this.syncedSelectionVersion = 0;
        this.configDirty = false;
        this.lastBatchNeedsPreviewReset = true;
        return created;
      }

      const activeSessionId =
        this.session?.session_id && this.session.mode === this.mode ? this.session.session_id : undefined;
      const updated = await updateImportBatch(
        this.batch.id,
        {
          label: this.deriveLabel(),
          ...(activeSessionId ? { session_id: activeSessionId } : {}),
          ...(this.refreshSession?.session_id ? { refresh_session_id: this.refreshSession.session_id } : {}),
          scope: this.scope,
          mapping: this.mapping,
          filters: this.filters,
          options: this.options
        },
        ctrl.signal
      );
      if (this.disposed || ctrl.signal.aborted) return null;
      this.batch = updated.batch;
      this.lastBatchNeedsPreviewReset = Boolean(updated.selection_reset);
      if (updated.selection_reset) {
        this.selection = updated.batch.selection
          ? { ...defaultSelectionSpec(), ...updated.batch.selection }
          : defaultSelectionSpec();
        this.selectionVersion = 0;
        this.syncedSelectionVersion = 0;
        this.selectionResetNotice = true;
      }
      this.configDirty = false;
      return updated.batch;
    } catch (err) {
      if (this.disposed || ctrl.signal.aborted) return null;
      this.batchError = errMsg(err, 'Could not prepare import batch.');
      return null;
    } finally {
      this.releaseAbort(ctrl);
      if (!this.disposed) this.batchSyncing = false;
    }
  }

  async openPreview(forceReset = false): Promise<void> {
    this.step = 'preview';
    this.runError = null;
    this.previewError = null;
    const batch = await this.ensureBatch();
    if (!batch) return;
    const shouldReset = forceReset || this.lastBatchNeedsPreviewReset || this.previewItems.length === 0;
    this.lastBatchNeedsPreviewReset = false;
    if (shouldReset) {
      await this.loadPreviewPage(true);
    }
  }

  async loadPreviewPage(reset = false): Promise<void> {
    if (!this.batch) {
      const b = await this.ensureBatch();
      if (!b) return;
    }
    if (!this.batch) return;
    if (this.previewLoading && !reset) return;

    this.cancelRetryTimer();
    this.previewAbort?.abort();
    const ctrl = this.trackAbort();
    this.previewAbort = ctrl;
    this.previewLoading = true;
    this.previewError = null;

    if (reset) {
      this.previewItems = [];
      this.previewCursor = null;
      this.previewHasMore = false;
      this.previewTotal = null;
      this.previewTotalApproximate = false;
      this.previewScanned = 0;
      this.previewMatched = 0;
      this.previewPartialScan = false;
      this.indexingRetryUntil = null;
      this.rateLimitRetryUntil = null;
      this.focusedIndex = 0;
      this.lastToggleAnchor = null;
      this.inspectedId = null;
    }

    try {
      const page = await fetchImportPreview(
        this.batch.id,
        { cursor: reset ? null : this.previewCursor, limit: 25 },
        ctrl.signal
      );
      if (this.disposed || ctrl.signal.aborted) return;

      const incoming = page.items ?? [];
      if (incoming.length > 0) {
        this.rememberAuthors(
          incoming
            .filter((m) => Boolean(m.author_id))
            .map((m) => ({
              id: m.author_id,
              username: m.author_username || m.author_name,
              global_name: m.author_name,
              is_bot: m.author_is_bot
            }))
        );
      }
      if (reset) {
        this.previewItems = incoming;
      } else if (incoming.length > 0) {
        const seen = new Set(this.previewItems.map((m) => m.id));
        const merged = [...this.previewItems];
        for (const msg of incoming) {
          if (!seen.has(msg.id)) {
            seen.add(msg.id);
            merged.push(msg);
          }
        }
        this.previewItems = merged;
      }

      this.previewCursor = page.next_cursor ?? null;
      this.previewHasMore = Boolean(page.has_more);
      if (page.total_results !== undefined) this.previewTotal = page.total_results;
      if (page.total_is_approximate !== undefined) this.previewTotalApproximate = Boolean(page.total_is_approximate);
      if (typeof page.scanned_count === 'number') this.previewScanned = page.scanned_count;
      if (typeof page.matched_count === 'number') this.previewMatched = page.matched_count;
      this.previewPartialScan = Boolean(page.partial_scan);
      if (page.query_engine) this.previewQueryEngine = page.query_engine;

      if (!this.inspectedId && this.previewItems.length > 0) {
        this.inspectedId = this.previewItems[0].id;
      }

      if (page.indexing_retry_after_ms && page.indexing_retry_after_ms > 0) {
        const waitMs = Math.max(1500, page.indexing_retry_after_ms);
        this.indexingRetryUntil = Date.now() + waitMs;
        this.rateLimitRetryUntil = null;
        this.retryTimer = setTimeout(() => {
          this.indexingRetryUntil = null;
          if (!this.disposed && this.step === 'preview') {
            void this.loadPreviewPage(this.previewItems.length === 0);
          }
        }, waitMs);
      } else if (page.rate_limit_retry_after_ms && page.rate_limit_retry_after_ms > 0) {
        const waitMs = Math.max(1000, page.rate_limit_retry_after_ms);
        this.rateLimitRetryUntil = Date.now() + waitMs;
        this.indexingRetryUntil = null;
        this.retryTimer = setTimeout(() => {
          this.rateLimitRetryUntil = null;
        }, waitMs);
      } else {
        this.indexingRetryUntil = null;
        this.rateLimitRetryUntil = null;
      }
    } catch (err) {
      if (this.disposed || ctrl.signal.aborted) return;
      this.previewError = errMsg(err, 'Could not load preview messages.');
    } finally {
      this.releaseAbort(ctrl);
      if (this.previewAbort === ctrl) this.previewAbort = null;
      if (!this.disposed) this.previewLoading = false;
    }
  }

  private cancelRetryTimer() {
    if (this.retryTimer) {
      clearTimeout(this.retryTimer);
      this.retryTimer = null;
    }
  }

  private scheduleSelectionSync() {
    this.selectionVersion++;
    if (this.selectionTimer) clearTimeout(this.selectionTimer);
    this.selectionTimer = setTimeout(() => {
      this.selectionTimer = null;
      void this.flushSelection(false);
    }, 220);
  }

  async flushSelection(throwOnError = false): Promise<void> {
    if (this.selectionTimer) {
      clearTimeout(this.selectionTimer);
      this.selectionTimer = null;
    }
    if (!this.batch || this.selectionVersion === this.syncedSelectionVersion) return;
    const targetVersion = this.selectionVersion;
    const specSnapshot = this.selection;
    this.selectionAbort?.abort();
    const ctrl = this.trackAbort();
    this.selectionAbort = ctrl;
    this.selectionSaving = true;
    try {
      await updateImportSelection(this.batch.id, specSnapshot, ctrl.signal);
      if (!ctrl.signal.aborted && targetVersion > this.syncedSelectionVersion) {
        this.syncedSelectionVersion = targetVersion;
      }
    } catch (err) {
      if (throwOnError && !ctrl.signal.aborted) {
        throw err;
      }
    } finally {
      this.releaseAbort(ctrl);
      if (this.selectionAbort === ctrl) this.selectionAbort = null;
      if (!this.disposed) this.selectionSaving = false;
    }
  }

  toggleRow(index: number, shiftKey = false, list: PreviewMessage[] = this.previewItems) {
    const msg = list[index];
    if (!msg) return;
    if (shiftKey && this.lastToggleAnchor !== null && this.lastToggleAnchor !== index && this.lastToggleAnchor < list.length) {
      const targetInclude = this.selection.mode === 'exclude'
        ? this.selection.ids.includes(msg.id)
        : !this.selection.ids.includes(msg.id);
      this.selection = setRangeSelection(this.selection, list, this.lastToggleAnchor, index, targetInclude);
    } else {
      this.selection = toggleMessageSelection(this.selection, msg);
    }
    this.lastToggleAnchor = index;
    this.focusedIndex = index;
    this.inspectedId = msg.id;
    this.scheduleSelectionSync();
  }

  setSelectionMode(mode: 'exclude' | 'include') {
    this.selection = switchSelectionMode(this.selection, mode, this.previewItems);
    this.scheduleSelectionSync();
  }

  excludeAuthor(authorId: string) {
    this.selection = addExcludedAuthor(this.selection, authorId);
    this.scheduleSelectionSync();
  }

  restoreAuthor(authorId: string) {
    this.selection = removeExcludedAuthor(this.selection, authorId);
    this.scheduleSelectionSync();
  }

  excludeDomain(domain: string) {
    this.selection = addExcludedDomain(this.selection, domain);
    this.scheduleSelectionSync();
  }

  restoreDomain(domain: string) {
    this.selection = removeExcludedDomain(this.selection, domain);
    this.scheduleSelectionSync();
  }

  restoreAllSelections() {
    this.selection =
      this.selection.mode === 'exclude'
        ? defaultSelectionSpec()
        : { mode: 'include', ids: this.previewItems.map((m) => m.id), excluded_author_ids: [], excluded_domains: [] };
    this.scheduleSelectionSync();
  }

  async startImport(skipPreview = false): Promise<boolean> {
    this.runError = null;
    this.previewError = null;
    this.pollOffline = false;
    this.runBusy = true;
    try {
      const batch = await this.ensureBatch();
      if (!batch) {
        this.runError = this.batchError || 'Could not create import batch.';
        return false;
      }
      if (!skipPreview) {
        try {
          await this.flushSelection(true);
        } catch (err) {
          if (!this.disposed) {
            const msg = errMsg(err, 'Could not save your selection changes. Try again.');
            this.previewError = msg;
            this.runError = msg;
          }
          return false;
        }
      }
      const ctrl = this.trackAbort();
      try {
        const activeSessionId =
          this.session?.session_id && this.session.mode === batch.mode ? this.session.session_id : undefined;
        const started = await startImportBatch(
          batch.id,
          {
            ...(activeSessionId ? { session_id: activeSessionId } : {}),
            ...(this.refreshSession?.session_id ? { refresh_session_id: this.refreshSession.session_id } : {}),
            skip_preview: skipPreview
          },
          ctrl.signal
        );
        if (this.disposed || ctrl.signal.aborted) return false;
        this.batch = mergeActiveImportBatch(this.batch, started) ?? started;
        this.step = 'run';
        this.startStatusPollingIfNeeded();
        return true;
      } finally {
        this.releaseAbort(ctrl);
      }
    } catch (err) {
      if (!this.disposed) this.runError = errMsg(err, 'Could not start import.');
      return false;
    } finally {
      if (!this.disposed) this.runBusy = false;
    }
  }

  async pause(): Promise<void> {
    if (!this.batch || this.runBusy) return;
    this.runBusy = true;
    this.runError = null;
    try {
      this.batch = await pauseImportBatch(this.batch.id);
    } catch (err) {
      this.runError = errMsg(err, 'Could not pause import.');
    } finally {
      if (!this.disposed) this.runBusy = false;
    }
  }

  async resume(): Promise<void> {
    if (!this.batch || this.runBusy) return;
    this.runBusy = true;
    this.runError = null;
    try {
      const activeSessionId =
        this.session?.session_id && this.session.mode === this.batch.mode ? this.session.session_id : undefined;
      this.batch = await resumeImportBatch(this.batch.id, {
        ...(activeSessionId ? { session_id: activeSessionId } : {}),
        ...(this.refreshSession?.session_id ? { refresh_session_id: this.refreshSession.session_id } : {})
      });
      this.startStatusPollingIfNeeded();
    } catch (err) {
      this.runError = errMsg(err, 'Could not resume import.');
    } finally {
      if (!this.disposed) this.runBusy = false;
    }
  }

  async reauthAndResume(token: string): Promise<boolean> {
    if (!this.batch || this.reauthBusy) return false;
    const trimmed = token.trim();
    if (!trimmed) {
      this.reauthError = 'Paste your Discord token to resume.';
      return false;
    }
    this.reauthBusy = true;
    this.reauthError = null;
    const authMode: 'api_bot' | 'api_user' = this.batch.mode === 'api_user' ? 'api_user' : 'api_bot';
    const ctrl = this.trackAbort();
    try {
      const nextSession = await createImportSession(
        { provider: 'discord', mode: authMode, token: trimmed },
        ctrl.signal
      );
      if (this.disposed || ctrl.signal.aborted) return false;
      this.session = nextSession;
      this.batch = await resumeImportBatch(this.batch.id, { session_id: nextSession.session_id });
      this.startStatusPollingIfNeeded();
      return true;
    } catch (err) {
      if (this.disposed || ctrl.signal.aborted) return false;
      this.reauthError = formatAuthSessionError(err, authMode, 'Token verification failed.');
      return false;
    } finally {
      this.releaseAbort(ctrl);
      if (!this.disposed) this.reauthBusy = false;
    }
  }

  async cancel(): Promise<void> {
    if (!this.batch || this.runBusy) return;
    this.runBusy = true;
    this.runError = null;
    try {
      this.batch = await cancelImportBatch(this.batch.id);
    } catch (err) {
      this.runError = errMsg(err, 'Could not cancel import.');
    } finally {
      if (!this.disposed) this.runBusy = false;
    }
  }

  async rollback(): Promise<boolean> {
    if (!this.batch || this.rollbackBusy) return false;
    this.rollbackBusy = true;
    this.runError = null;
    try {
      this.batch = await rollbackImportBatch(this.batch.id);
      return true;
    } catch (err) {
      this.runError = errMsg(err, 'Could not undo this import.');
      return false;
    } finally {
      if (!this.disposed) this.rollbackBusy = false;
    }
  }

  applyBatchUpdate(next: ImportBatch) {
    if (!this.batch || this.batch.id !== next.id || this.batch === next) return;
    const merged = mergeActiveImportBatch(this.batch, next);
    if (!merged || merged === this.batch) return;
    this.batch = merged;
    this.pollOffline = false;
    if (isActiveImportStatus(merged.status)) {
      if (!this.pollTimer) this.startStatusPollingIfNeeded();
    } else {
      this.stopPolling();
    }
  }

  async refreshBatchStatus(): Promise<void> {
    if (!this.batch) return;
    const ctrl = this.trackAbort();
    try {
      const latest = await getImportBatch(this.batch.id, ctrl.signal);
      if (!this.disposed && !ctrl.signal.aborted) {
        const merged = mergeActiveImportBatch(this.batch, latest);
        if (merged && merged !== this.batch) this.batch = merged;
        this.pollOffline = false;
      }
    } catch {
      if (!this.disposed && !ctrl.signal.aborted && this.batch && isActiveImportStatus(this.batch.status)) {
        this.pollOffline = true;
      }
    } finally {
      this.releaseAbort(ctrl);
      if (!this.disposed && !ctrl.signal.aborted) {
        this.startStatusPollingIfNeeded();
      }
    }
  }

  private startStatusPollingIfNeeded() {
    this.stopPolling();
    if (this.disposed || !this.batch || !isActiveImportStatus(this.batch.status)) return;
    this.pollTimer = setTimeout(async () => {
      this.pollTimer = null;
      if (this.disposed || !this.batch || !isActiveImportStatus(this.batch.status)) return;
      await this.refreshBatchStatus();
    }, 2500);
  }

  private stopPolling() {
    if (this.pollTimer) {
      clearTimeout(this.pollTimer);
      this.pollTimer = null;
    }
  }

  dispose(cleanupUnusedResources = false) {
    this.disposed = true;
    if (this.selectionTimer) {
      clearTimeout(this.selectionTimer);
      this.selectionTimer = null;
    }
    this.cancelRetryTimer();
    this.stopPolling();
    for (const c of this.controllers) c.abort();
    this.controllers.clear();
    this.previewAbort = null;
    this.selectionAbort = null;

    if (cleanupUnusedResources && (!this.batch || isDraftImportStatus(this.batch.status))) {
      if (this.batch && isDraftImportStatus(this.batch.status)) {
        void deleteImportBatch(this.batch.id).catch(() => {});
      }
      if (this.session?.session_id) void deleteImportSession(this.session.session_id).catch(() => {});
      if (this.refreshSession?.session_id) void deleteImportSession(this.refreshSession.session_id).catch(() => {});
      if (this.archive?.archive_id && !this.batch) void deleteArchive(this.archive.archive_id).catch(() => {});
    }
  }
}
