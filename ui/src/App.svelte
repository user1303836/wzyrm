<script lang="ts">
  import { preserveSuffix } from './lib/filename';
  import { articleSource, copyableText } from './lib/article';
  import PairingCode from './components/PairingCode.svelte';
  import { isPairingRoute, isSessionRejection, mergeDiscoveredHubs, pairingArrival, parsePairingLink } from './lib/pairing';
  import { onMount, tick, untrack } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import { autofocus, escape, focusNearest, focusPanel, gridNeighbor, navigationKey, overlayDrag, restoreFocus, showDialog } from './lib/focus';
  import { blocksWorkspaceInput, dismissLayer } from './lib/layerStack';
  import { installTooltips } from './lib/tooltip';
  import { installEdgeScroll } from './lib/edgeScroll';
  import { captureFeedAnchor, captureHistoryAnchors, createFeedScroll, drawerCursors, fetchAnchoredPage, historyCursor, historyPosition, mergeHistory, nearBottom, quietPosition, restoreAnchor, restoreFeedAnchor, visibleAnchor, type FeedAnchor, type HistoryDirection } from './lib/feedScroll';
  import { applyPinnedItemChange, emptyPinnedDrawerState, mergePinnedPage, recordPendingPinnedChange, removePinnedItem, type PinnedDrawerState, type PinnedMutationResult } from './lib/pinnedDrawer';
  import { browserNoteStorage, createNoteEditor, noteDraftKey } from './lib/noteEditor';
  import { provideMediaTools } from './lib/mediaTools.svelte';
  import { clearFileTypeIconCache } from './lib/fileIcons';
  import { clearLocalCache, loadLocalCache, saveLocalCache } from './lib/localCache';
  import { canPreviewWithSpace, createSpacePreview } from './lib/lightboxPeek';
  import { nameForm, submitName, unchangedForm, savedViewPatch } from './lib/nameForm';
  import { UndoStack, priorLocation, priorRoute, conditionalDelete, isUndoShortcut, type UndoAction } from './lib/undo';
  import {
    createNavHistory, draftSavedView, navFromHash, recordStreamReadingPosition, sameWorkspace, savedViewState, workspaceQuery, workspaceState,
    type NavSnapshot, type QuickFindState, type StreamReadingPosition, type TabDumpHistory, type WorkspaceState
  } from './lib/navHistory';
  import { sheetStorageKey, type SheetPreferences } from './lib/contactSheet';
  import { firstRun, firstRunKey, globalFindKeys, welcomeTitle } from './lib/firstRun';
  import { filesStorageKey, selectVisible, type FileSort } from './lib/filesView';
  import type { LibraryHistory, LibraryPage, LibraryScope } from './lib/library';
  import { rememberOpened, remapRecentSearches } from './lib/exploreMemory';
  import { matchedAttachments, type SelectionTagEditor } from './lib/tags';
  import type {
    Attachment,
    BackupStatus,
    BootstrapResponse,
    Category,
    Channel,
    ChannelMergedEvent,
    ChannelRedirects,
    GlobalLens,
    HandoffState,
    Item,
    LinkEmbed,
    MatchContext,
    NavTarget,
    NearbyHub,
    OfflinePin,
    OfflinePinTargetKind,
    PairedDevice,
    PairingRequestedEvent,
    PluginAction,
    QueuedDrop,
    RoutingRule,
    SavedView,
    SavedViewState,
    SemanticGridMode,
    SemanticGridResponse,
    ServerInfo,
    StatusResponse,
    StorageMigrationState,
    Tag,
    TrashEntry,
    TrashKind,
    TypeFilter,
    UserPrefs,
    WSEvent
  } from './lib/types';
  import {
    addOfflinePin,
    approvePairingSession,
    batchItems,
    clientId,
    connectEventSocket,
    createCategory,
    createChannel,
    createSavedView,
    createThread,
    copyItems,
    postShelfReference,
    deleteAttachment,
    renameAttachment,
    deleteCategory,
    deleteChannel,
    deleteSavedView,
    denyPairingSession,
    discoverNearbyHubs,
    fetchAttachmentLocation,
    fetchBootstrap,
    fetchChannels,
    fetchChannelThreads,
    fetchItemsPage,
    type PageCursor,
    fetchItem,
    fetchPrefs,
    fetchSemanticGrid,
    fetchStatus,
    fileLink,
    getAuthToken,
    getEffectiveHubUrl,
    getLibraryHandoffStatus,
    getStorageMigration,
    HttpError,
    installMediaTools,
    invokePluginAction,
    isLoopbackHub,
    isSameHubOrigin,
    listCustomThemes,
    listOfflinePins,
    listSavedViews,
    listTrash,
    purgeTrash,
    restoreDeleted,
    modifyAttachmentTags,
    modifyItemTags,
    normalizeHubUrl,
    postItem,
    reconnectStorage,
    reorderChannels,
    removeOfflinePin,
    renameDevice,
    retryItemMedia,
    sendToClipboard,
    setAuthToken,
    setHubBaseUrl,
    setLibraryRelocatedHandler,
    unretireLibrary,
    updateCategory,
    updateChannel,
    updateItem,
    updatePrefs,
    updateSavedView,
    type UploadProgress
  } from './lib/api';
  import {
    canRetryDrop,
    changeDestination,
    claimLegacyDropsForLibrary,
    duringUpload,
    editOfflineDrop,
    protectOutbox,
    enqueueOfflineDrop,
    formatMemoryOnlyNotice,
    outboxSignal,
    releaseUnusedDropUrls,
    getStoredLibraryId,
    listOfflineDrops,
    loadCachedBootstrap,
    loadCachedFeed,
    queuedDropToOptimisticItem,
    removeOfflineDrop,
    remapCachedChannels,
    renameCachedChannels,
    saveCachedBootstrap,
    saveCachedFeed,
    setOfflineStorageErrorHandler,
    setStoredLibraryId,
    updateOfflineDrop,
    withOutboxLock
  } from './lib/offline';
  import { detectDefaultDevice, formatDateDivider, formatTTL } from './lib/format';
  import {
    isDownloadInFlight,
    legacyMissingToolNotice,
    retryDownloadState,
    sanitizeDownloadError,
    sanitizeSetupError,
    updateDownloads,
    type DownloadState
  } from './lib/downloads';
  import {
    applyChannelMerge, channelIndex, channelLabel, clearSlugRedirect, defaultNavigation, displayChannels,
    mergeChannel, mergeChannelRedirects, permanentDestination, type ChannelUpdate
  } from './lib/channels';
  import { applyChannelMove, type ChannelMove } from './lib/channelOrder';
  import { deletedCaptureMessage, failedDrop, saveCaptures, sendDrop, unavailableDestination } from './lib/capture';
  import { itemInViewport, savedMessage, saveFeedback, type SavedLink } from './lib/saveFeedback';
  import { createComposerDrafts, partitionRecoveries } from './lib/composerDrafts';
  import { createRulesSync } from './lib/rulesSync';
  import type { Draft } from './lib/drafts';
  import { rememberChannel, remapRecentChannels } from './lib/destinations';
  import { clipboardFiles, type CapturePost } from './lib/stagedFiles';
  import { createLocalDayRollover, localDayKey, localYMDFromISO, matchesDateFilter, refreshDateFilter, resolveDateFilterParams, type DateFilterValue } from './lib/dateFilter';
  import {
    BUILTIN_THEMES,
    createThemeSyncController,
    enterSafeThemeMode,
    isCustomThemeMode,
    isSafeThemeActive,
    loadLastKnownGoodTheme,
    loadSavedTheme,
    paintTheme,
    setThemeStorageErrorHandler,
    watchSavedTheme,
    watchSystemTheme,
    type BuiltinThemeId,
    type CustomThemeMeta,
    type ThemeCacheEntry,
    type ThemeMode
  } from './lib/theme';
  import {
    createHotkeySync, focusedDrawerRow, focusedThreadItem,
    formatComboDisplay,
    hasAssignedShortcut,
    historyDirection,
    HOTKEY_DEFS,
    isCompositionKey,
    isEditableTarget,
    isEditing,
    isPlainKey,
    loadSavedHotkeys,
    matchesHotkey,
    mergeHotkeys,
    saveHotkeysLocal,
    selectsCollection,
    type HotkeyMap
  } from './lib/hotkeys';
  import {
    CONNECT_RETRY_DELAYS_MS,
    LOCAL_BIND_RETRY_DELAYS_MS,
    isRetryableConnectError,
    retryTransient
  } from './lib/retry';
  import {
    checkLocalHub,
    discoverTailscaleHubs,
    clearDragCache,
    downloadAttachments,
    fileManagerRevealLabel,
    getHubConfig,
    getQuickFindShortcutStatus,
    setDevicePreferences,
    getUiZoom,
    isTauri,
    isTauriMacOS,
    listenTauriEvent,
    nativeUpdater,
    openExternalUrl,
    openFloatWindow,
    openShelfWindow,
    shelfEvents,
    prewarmDragAttachments,
    reconcileDragFiles,
    revealInFinder,
    saveAttachmentToDownloads,
    setHubConfig,
    setUiZoom,
    subscribeNativeOutboundDragEvents,
    listenQuickFindResults,
    type StashEventPayload
  } from './lib/native';
  import { batchDownloadToastOptions, formatBatchDownloadFeedback } from './lib/batchDownload';
  import { createUpdates, hubUpdateNotice, type UpdateProgress } from './lib/updates';
  import { version as appVersion } from '../package.json';
  import { copyAttachments, copyResultToast, copyTextWithFallback, revealAttachment } from './lib/assetActions';
  import { copyFeedback, type CopySource } from './lib/copyFeedback';
  import CopyFeedback from './components/CopyFeedback.svelte';
  import { highlightPassage, isAggregatePostMatch, localAudioSeekTarget, verifyQuickFindTarget, youtubeAt } from './lib/quickFind';
  import { notifyUsageChanged, recordTargets, recordUsage, syncUsage } from './lib/usage';
  import { parseSearchFilters } from './lib/searchFilters';
  import { applyTimelineChange, compareCaptures, includeJumpTarget } from './lib/aroundTime';
  import { closeContextMenu, installLongPress, moreLikeThisAction, openButtonMenu, openContextMenu, renameFileAction, subscribeContextMenu, type ContextMenuAction, type ContextMenuEntry } from './lib/contextMenu';
  import { continuesCapture, matchFeedItem, sameFeedData } from './lib/feed';
  import { lenses, remapSidebarFavorites, sidebarStorageKey } from './lib/sidebar';
  import {
    allowedViewModes, fileTypeFilters, fileTypeMatches, filterQuery, matchesType, remapSavedViewModes,
    renameSavedViewMode, semanticSliceKeyFor, typeFilters, utilityActions, viewModeStorageKey, writeSavedViewMode, type UtilityId
  } from './lib/workspace';
  import ViewSwitcher from './components/ViewSwitcher.svelte';
  import { fitViewport, phoneLayout, positionActionToast } from './lib/mobile';
  import { inspectedPost, refreshInspection, type Inspection } from './lib/inspector';
  import { ItemWrites, olderItem } from './lib/itemWrites';
  import { TrashSync, itemDeleteTargets } from './lib/trashSync';
  import { sidebarSwipe } from './lib/swipe';
  import RightUtilityRail from './components/RightUtilityRail.svelte';

  import Icon from './components/Icon.svelte';
  import ChannelSymbol from './components/ChannelSymbol.svelte';
  import { normalizeRowTint } from './lib/symbols';
  import TagLabel from './components/TagLabel.svelte';
  import Sidebar from './components/Sidebar.svelte';
  import StreamWindow from './components/StreamWindow.svelte';
  import ItemCard from './components/ItemCard.svelte';
  import { arenaCollections, hasArenaLink, type ArenaCollection } from './lib/arena';
  import type ArenaCollectionView from './components/ArenaCollectionView.svelte';
  import { tabDumpActions } from './lib/tabActions';
  import TabDumpCard from './components/TabDumpCard.svelte';
  import DragPreview from './components/DragPreview.svelte';
  import ContextMenu from './components/ContextMenu.svelte';
  import RenameAttachment from './components/RenameAttachment.svelte';
  import { openWithActions } from './lib/openWith';
  import { hubLocation, hubPinControl, storageLocation } from './lib/hubPins';
  import { fileActionLabels, postActionLabels } from './lib/actionLabels';
  import MediaGrid from './components/MediaGrid.svelte';
  import AudioBrowser from './components/AudioBrowser.svelte';
  import PersistentAudioDock from './components/PersistentAudioDock.svelte';
  import { audioEngine, sampleEditor } from './lib/audioEngine';
  import FilesListView from './components/FilesListView.svelte';
  import Composer, { activeRecordings } from './components/Composer.svelte';
  import PointerDropPalette from './components/PointerDropPalette.svelte';
  import type { MediaPiece, Piece, Quote } from './lib/pieces';
  import { isWorkspaceDragActive, registerWorkspaceDrops } from './lib/dragPreview';
  import { dropAction, selectionEntries, selectionFiles, type Destination, type WorkspaceSource } from './lib/dragTargets';
  import { provideShelfMembership } from './lib/shelfMembership.svelte';
  import { addedMessage, hasShelfSource, shelfEntry, shelfSources, ShelfStore, type ShelfTarget } from './lib/shelf';
  import { acceptsHandoffs, handoffSetting, liveArrival, type DeviceIdentity } from './lib/transfers';
  import IncomingDeviceToast from './components/IncomingDeviceToast.svelte';
  import RecentDevices from './components/RecentDevices.svelte';
  import ShareDialog from './components/ShareDialog.svelte';
  import ShelfBar from './components/ShelfBar.svelte';
  import AroundTimeDrawer from './components/AroundTimeDrawer.svelte';
  import ThreadDrawer from './components/ThreadDrawer.svelte';
  import PinnedDrawer from './components/PinnedDrawer.svelte';
  import type MergeChannelsModal from './components/MergeChannelsModal.svelte';
  import Lightbox from './components/Lightbox.svelte';
  import BackupReminder from './components/BackupReminder.svelte';
  import { setMediaPlatforms } from './lib/mediaPlatforms';
  import type { SettingsTab } from './components/SettingsModal.svelte';
  import { applyImportWSEvent, collectRolledBackItemIds, fetchActiveImportBatch, mergeActiveImportBatch, type ImportBatch } from './lib/discordImport';
  import StatusStrip from './components/StatusStrip.svelte';
  import SelectionBar from './components/SelectionBar.svelte';

  const windowMode =
    typeof window !== 'undefined' ? new URLSearchParams(window.location.search).get('mode') : null;
  const auxiliaryWindow = ['quick-capture', 'quick-find', 'float', 'shelf'].includes(windowMode ?? '');
  const isPairRoute = typeof window !== 'undefined' && isPairingRoute(window.location);

  const inTauri = isTauri();
  const tauriMac = isTauriMacOS();
  let inactive = $state(false);

  onMount(() => {
    if (!tauriMac || auxiliaryWindow || isPairRoute) return;
    const syncFocus = () => { inactive = !document.hasFocus(); };
    syncFocus();
    window.addEventListener('focus', syncFocus);
    window.addEventListener('blur', syncFocus);
    return () => {
      window.removeEventListener('focus', syncFocus);
      window.removeEventListener('blur', syncFocus);
    };
  });

  const initialLibraryId = getStoredLibraryId();
  const initialHub = getEffectiveHubUrl();
  const cached = auxiliaryWindow || isPairRoute ? null : loadLocalCache(initialHub, initialLibraryId);
  const lastChannel = cached?.channels.find(c => c.id === cached.channelId);
  const requestedNav = navFromHash(location.hash, cached?.savedViews);
  let openingDefault = !requestedNav && !lastChannel;
  const startNav: NavTarget = requestedNav ?? (lastChannel
    ? { kind: 'channel', slug: lastChannel.slug } : defaultNavigation(cached?.channels ?? []));
  const warm = startNav.kind === 'channel' && !startNav.threadId && startNav.slug === lastChannel?.slug;

  let categories = $state<Category[]>(cached?.categories ?? []);
  let channels = $state<Channel[]>(cached?.channels ?? []);
  let channelsReady = $state(false);
  let channelRedirects = $state.raw<ChannelRedirects | undefined>(undefined);
  let channelHub = inTauri ? undefined : initialHub;
  const currentChannels = $derived(channelIndex(channels, [], channelRedirects));
  let channelRevision = 0;
  let channelOrderSeq = 0;
  let lastMergedSeq = 0;
  let sidebarRef = $state<ReturnType<typeof Sidebar>>();
  let mergeModalRef = $state<ReturnType<typeof MergeChannelsModal>>();
  let pendingMergeChannels = $state<Channel[] | null>(null);
  let folderChannel = $state<Channel | null>(null);
  let pendingMoves = $state.raw<ChannelMove[]>([]);
  const sidebarChannels = $derived(pendingMoves.reduce(applyChannelMove, channels));
  let tags = $state<Tag[]>(cached?.tags ?? []);
  let savedViews = $state<SavedView[]>(cached?.savedViews ?? []);
  let viewRevision = 0;
  let routingRules = $state<RoutingRule[]>([]);
  const rulesSync = createRulesSync((next) => (routingRules = next));
  let customThemes = $state<CustomThemeMeta[]>([]);
  let pluginActions = $state<PluginAction[]>([]);
  let serverInfo = $state<ServerInfo | null>(null);
  let statusInfo = $state<StatusResponse | null>(null);
  const mediaTools = provideMediaTools(() => statusInfo, next => statusInfo = next);
  let latestSeq = $state(0);
  const itemWrites = new ItemWrites(upsertLocalItem);
  const trashSync = new TrashSync();

  const initialSafeTheme = isSafeThemeActive();
  let safeThemeActive = $state<boolean>(initialSafeTheme);
  let lastKnownGoodTheme = $state<ThemeCacheEntry | null>(
    loadLastKnownGoodTheme({ hub: initialHub, libraryId: initialLibraryId ?? '' })
  );
  let recoveringTheme = $state(false);
  const initialThemeScope = { hub: initialHub, libraryId: initialLibraryId ?? '' };
  const initialTheme: ThemeMode = initialSafeTheme ? 'light' : loadSavedTheme(initialThemeScope);
  let themeMode = $state<ThemeMode>(initialTheme);
  let resolvedTheme = $state<BuiltinThemeId>(
    initialSafeTheme ? enterSafeThemeMode() : paintTheme(initialTheme, { scope: initialThemeScope })
  );
  const localHotkeys = loadSavedHotkeys();
  let hotkeys = $state<HotkeyMap>(localHotkeys);
  let hotkeyError = $state('');
  const hotkeySync = createHotkeySync(localHotkeys, (map, failed) => {
    hotkeys = map;
    saveHotkeysLocal(map);
    hotkeyError = failed ? 'Could not save shortcuts. Previous shortcuts restored. Try again.' : '';
    if (failed && !settingsOpen) showToast(hotkeyError);
  }, () => fetchPrefs().then(p => p.hotkeys ? mergeHotkeys(p.hotkeys) : null).catch(() => null));
  let mediaPrefsReady = $state(false);
  let autoDownloadMedia = $state<boolean>(true);
  let autoDownloadDirectFiles = $state(true);
  let mediaPlatforms = $state<Record<string, boolean>>({});
  let autoTagEnabled = $state<boolean>(true);
  let autoTagMax = $state<number>(2);
  let autoTagVocabularyOnly = $state<boolean>(false);
  let sidebarCollapsed = $state<boolean>(false);

  let activeNav = $state<NavTarget>(startNav);
  const initialWorkspace = workspaceState(startNav, warm ? lastChannel!.default_view : 'stream', initialLibraryId);
  let viewMode = $state<WorkspaceState['viewMode']>(initialWorkspace.viewMode);
  const viewModes = $derived<WorkspaceState['viewMode'][]>(allowedViewModes(activeNav));
  let browseRef = $state<{
    escapeLayer: () => (() => void) | undefined;
    handleKey: (e: KeyboardEvent) => boolean;
    focusedFile: () => Attachment | undefined;
    visibleMedia?: () => { att: Attachment; item: Item }[];
    count: () => number;
    libraryHistory?: () => LibraryHistory;
    selectAll: () => void;
  }>();
  let semanticRef = $state<{
    escapeLayer: () => (() => void) | undefined;
    handleKey: (e: KeyboardEvent) => boolean;
    selectItem: (itemId: string) => boolean;
    visibleMedia: () => { att: Attachment; item: Item }[];
    count: () => number;
  }>();
  let semanticMode = $state<SemanticGridMode>('semantic');
  let semanticData = $state.raw<SemanticGridResponse | null>(null);
  const semanticItems = $derived(semanticData?.cells.map((cell) => cell.item) ?? []);
  let semanticLoading = $state(false);
  let semanticError = $state<string | null>(null);
  let semanticUnsupported = $state(false);
  let semanticRequest: AbortController | undefined;
  let semanticRequestSeq = 0;
  let semanticRefreshTimer: ReturnType<typeof setTimeout> | undefined;
  let semanticRevision = $state(0);
  let semanticKey = '';
  let semanticSliceKey = '';
  let semanticLibraryId: string | null = null;
  let typeFilter = $state<TypeFilter>(initialWorkspace.typeFilter);
  let localDay = $state(localDayKey());
  let dateFilter = $state<DateFilterValue | null>(initialWorkspace.dateFilter);
  let sort = $state<WorkspaceState['sort']>(initialWorkspace.sort);
  let gridDensity = $state<WorkspaceState['gridDensity']>(initialWorkspace.gridDensity);
  let sheet = $state.raw(initialWorkspace.sheet);
  let filesSort = $state.raw(initialWorkspace.filesSort);
  const currentWorkspace = $derived({ viewMode, typeFilter, dateFilter, sort, gridDensity, sheet, filesSort });
  let navControls = $state({ canBack: false, canForward: false });
  const navigation = createNavHistory(captureNavigation, restoreNavigation, (controls) => navControls = controls);
  let overlayRequest: AbortController | undefined;
  let sampleEditorRef = $state<{ currentEdit: () => MediaPiece }>();
  let dateTarget = $state<HTMLButtonElement | null>(null);
  let menuAnchor = $state<Element>();
  let savingFilter = $state(false);
  let viewDraft = $state<{ name: string; query: string } | null>(null);

  onMount(installTooltips);
  onMount(() => subscribeContextMenu((menu) => menuAnchor = menu.anchor));

  let items = $state.raw<Item[]>(warm ? cached!.items : []);
  let loadingFeed = $state(!warm);
  let feedError = $state<string | null>(null);
  let feedRequestSeq = 0;
  let feedSearch: AbortController | undefined;
  let historyRequest: AbortController | undefined;
  let restoringAnchor = $state.raw<FeedAnchor>();
  let historyHeader = $state<string>();
  let historyChanges: Map<string, Item | null> | undefined;
  let countRequest: AbortController | undefined;
  let countTimer: ReturnType<typeof setTimeout>;
  let historyError = $state(false);
  let hasOlder = $state(false);
  let hasNewer = $state(false);
  let feedCount = $state<number | null>(null);
  let archiveCount = $state<number | null>(null);
  let awayFromLatest = $state(false);
  const readingPositions = new Map<string, StreamReadingPosition>();
  const noteEditor = createNoteEditor({ storage: browserNoteStorage() });
  const recentFeeds = new Map<string, Item[] | null>();
  let activeLibraryId = $state<string | null>(initialLibraryId);
  let feedHub = initialHub;
  let liveChannelId = $state<string>();
  let feedToken = getAuthToken();
  let feedLibraryId: string | null = initialLibraryId;
  let savedAfterReconnect: Set<string> | undefined;
  let pendingFeedChanges: Map<string, Item | null> | null = null;
  let saving = $state(0);
  let draggingFiles = $state(false);
  let uploadProgress = $state<UploadProgress | null>(null);
  const composerDrafts = createComposerDrafts((drop, keptMemo) => {
    if (drop.memoryOnly) warnMemoryOnly(drop);
    else if (keptMemo && !$recoveries.some(row => row.draft.owns(drop.id))) {
      showToast(drop.channelSlug ? `Voice memo kept in your ${channelLabel(drop.channelSlug)} draft.` : 'Voice memo kept in Transfers.');
    }
    void refreshOfflineDrops();
  });
  const { draftFor, transferDrafts, pickedCapture, pickedReply, recoveries } = composerDrafts;

  let wsConnected = $state(false);
  let isOffline = $state(typeof navigator !== 'undefined' ? !navigator.onLine : false);
  let offlineDrops = $state.raw<QueuedDrop[]>([]);
  const offlineCount = $derived(offlineDrops.length);
  let reconnectingStorage = $state(false);
  let storageMigration = $state<StorageMigrationState | null>(null);
  let liveBackupStatus = $state<BackupStatus | null>(null);
  let liveHandoff = $state<HandoffState | null>(null);
  let relocatedToOverride = $state<string | null>(null);
  let switchingRelocatedHub = $state(false);
  let unretiringHub = $state(false);
  let confirmSwitchWithOutbox = $state(false);
  let welcomeNearbyHubs = $state<NearbyHub[]>([]);
  let welcomeNearbyScanned = false;
  let onboardingInitialNearbyHub = $state<NearbyHub | null>(null);
  let offlinePins = $state<OfflinePin[]>([]);
  let offlineCachedBlobs = $state(0);
  let offlineCachedBytes = $state(0);
  let storageInitialAction = $state<'none' | 'restore'>('none');
  let flushingQueue = $state(false);
  let changingDrop = $state(false);

  const relocatedTargetUrl = $derived(
    relocatedToOverride || statusInfo?.hub?.relocated_to?.trim() || null
  );

  const storageAvailable = $derived(statusInfo?.storage?.available !== false);
  const storageVolumeLabel = $derived(statusInfo?.storage?.volume_label?.trim() || '');
  const pinHost = $derived(hubLocation(statusInfo?.hub?.host_name, tauriMac && isLoopbackHub(getEffectiveHubUrl())));
  const settingsStatus = $derived(statusInfo && {
    ...statusInfo,
    storage: {
      ...statusInfo.storage,
      volume_label: storageLocation(statusInfo.storage, pinHost, offlineCachedBlobs > 0)
    }
  });

  const narrowSidebar = new MediaQuery(phoneLayout);
  let mobileSidebar = $state<'action' | 'swipe' | null>(null);
  const mobileSidebarOpen = $derived(mobileSidebar !== null);
  let quickFind = $state.raw<QuickFindState>();
  let quickFindImage = $state.raw<Attachment | null>(null);
  let QuickFind = $state.raw<typeof import('./components/QuickFind.svelte').default>();
  let quickFindRef = $state<{ snapshot: () => QuickFindState }>();
  let settingsOpen = $state(false);
  let settingsTab = $state<SettingsTab>('general');
  let activeImport = $state<ImportBatch | null>(null);
  let importModal = $state<{ open: boolean; batch: ImportBatch | null }>({ open: false, batch: null });
  let updatesRequest = $state(0);
  const updates = createUpdates(inTauri ? nativeUpdater : undefined);
  const hubVersion = $derived(statusInfo?.hub?.version || serverInfo?.version);
  const desktopVersion = $derived(inTauri ? $updates.current || appVersion : undefined);
  const restartBlock = $derived(
    $activeRecordings ? 'Finish your voice recording before restarting.' :
    saving || flushingQueue || changingDrop || uploadProgress ? 'Wait for transfers to finish before restarting.' :
    offlineDrops.some(drop => drop.memoryOnly) ? 'Save the items held in this window before restarting. Check Transfers.' : ''
  );

  function checkAutomatically() {
    if (navigator.onLine) void updates.check(false);
  }

  $effect(() => {
    if (auxiliaryWindow || isPairRoute) return;
    updates.setHubVersion(hubVersion);
    checkAutomatically();
  });
  let device = $state.raw<DeviceIdentity>({ name: detectDefaultDevice() });
  let acceptHandoffs = $state(acceptsHandoffs());
  let incoming = $state<IncomingDeviceToast>();
  let freshDeviceSaves = $state.raw<Pick<Item, 'id' | 'channel_id' | 'thread_id'>[]>([]);
  let composeHeight = $state(0);
  let toastHeight = $state(0);
  let shelfHeight = $state(0);
  let connectionRevision = $state(0);
  const themeController = createThemeSyncController({
    getIdentity: () => ({
      hub: getEffectiveHubUrl(),
      libraryId: activeLibraryId ?? '',
      connectionRevision
    }),
    listThemes: (signal) => listCustomThemes(signal),
    persistThemePref: async (mode) => {
      await updatePrefs({ theme: mode });
    },
    onStateChange: (next) => {
      themeMode = next.themeMode;
      resolvedTheme = next.resolvedTheme;
      customThemes = next.customThemes;
      safeThemeActive = next.safeMode;
      lastKnownGoodTheme = next.lastKnownGood;
    },
    onError: (msg) => {
      if (!settingsOpen) showToast(msg, { durationMs: 5000 });
    }
  });
  const hubNotice = $derived.by(() => {
    void connectionRevision;
    return hubUpdateNotice(hubVersion, desktopVersion || $updates.androidAppVersion || undefined, isLoopbackHub(getEffectiveHubUrl()));
  });
  let connectionAttempt = 0;
  let recentRevision = $state(0);
  let pairedDevice = $state.raw<PairedDevice | null>(null);
  let firstDrop = $state.raw<Item | null>(null);
  let addDeviceOpen = $state(false);
  let pendingPairingRequest = $state<PairingRequestedEvent | null>(null);
  let browserNeedsPairing = $state(false);
  let globalPairingBusy = $state(false);
  let devicesRefreshNonce = $state(0);
  let onboardingOpen = $state(false);
  let onboardingInitialMode = $state<'local' | 'remote' | null>(null);
  let autoOpenedOnboarding = $state(false);
  let startingLocalHubOnBoot = $state(inTauri && isLoopbackHub(getEffectiveHubUrl()));
  let slowLocalBoot = $state(false);
  let threadForm = $state<ReturnType<typeof nameForm>>();

  type ToastOptions = {
    undoKey?: string;
    retryIds?: string[];
    actionLabel?: string;
    onAction?: () => void;
    secondary?: { label: string; run: () => void };
    durationMs?: number;
    wrap?: boolean;
  };
  let toast = $state<({ msg: string } & ToastOptions) | null>(null);
  const pendingSaves = new Map<() => void, ReturnType<typeof setTimeout> | undefined>();
  const undo = new UndoStack();
  let trashOpen = $state(false);
  let trashCount = $state(0);
  let trashEntries = $state.raw<TrashEntry[] | null>(null);
  let trashVersion = $state('');
  let trashError = $state('');
  let trashRequest: AbortController | undefined;
  let trashTimer: ReturnType<typeof setTimeout>;
  let toastTimer: ReturnType<typeof setTimeout> | null = null;
  let installingMediaTools = $state(false);
  let mediaToolsError = $state<string | null>(null);
  const downloads = $state<Record<string, DownloadState[]>>({});
  const activeDownloads = $derived(
    Object.fromEntries(Object.entries(downloads).map(([id, states]) => [id, states[0]] as const))
  );

  let activeArena = $state.raw<{
    parent: Item;
    collection: ArenaCollection;
    initialFocus?: string;
  } | null>(null);
  let arenaViewRef = $state<ReturnType<typeof ArenaCollectionView>>();
  const arenaParents = $derived.by(() => {
    const parents = new Map<string, Item>();
    for (const item of [...items, ...pinnedItems, activeArena?.parent]) {
      if (item?.reply_thread_id && arenaCollections(item).length) parents.set(item.reply_thread_id, item);
    }
    return parents;
  });
  let activeTabDumpId = $state<string | null>(null);
  let tabDumpRefreshNonce = $state(0);
  let actionsHeight = $state(0);
  let tabDumpRefreshTimer: ReturnType<typeof setTimeout> | null = null;
  let tabDumpViewRef: {
    clearSelection: () => boolean;
    snapshot: (id: string) => TabDumpHistory | undefined;
  } | undefined = $state();
  let tabDumpModalOpen = $state(false);
  let tabDumpModalChannelId = $state<string | null>(null);
  let pendingDeleteChannel = $state<Channel | null>(null);
  let deletingChannel = $state(false);
  let uiZoom = $state<number>(1.0);

  let aroundAnchor = $state.raw<Item | null>(null);
  let aroundDrawerRef = $state<ReturnType<typeof AroundTimeDrawer>>();
  let highlightedItemId = $state<string | null>(null);
  let highlightTimer: ReturnType<typeof setTimeout> | undefined;
  let focusedItemId = $state<string | null>(null);
  let auditionNonce = $state(0);
  let auditionToggleNonce = $state(0);
  let feedViewportEl: HTMLDivElement | undefined = $state();
  let pointToPreview = false;
  let streamEl: HTMLDivElement | undefined = $state();
  let feedScroll = $state.raw(createFeedScroll());
  let resumeFollowing = false;
  let composerRef = $state<ReturnType<typeof Composer>>();
  let threadDrawerRef = $state<ReturnType<typeof ThreadDrawer>>();

  let sharing = $state.raw<ShelfTarget[] | null>(null);
  let selectedAttachments = $state<Attachment[]>([]);
  let renameTarget = $state.raw<Attachment | null>(null);
  let selectedPosts = $state.raw<Item[]>([]);
  const selectedFiles = $derived(selectionFiles(selectedAttachments, selectedPosts));
  const selectedEntries = $derived(selectionEntries(selectedAttachments, selectedPosts));
  let lastSelectedAttId = $state<string | null>(null);
  const selectedIds = $derived(new Set([...selectedAttachments, ...selectedPosts].map(a => a.id)));
  let selectionTag = $state<SelectionTagEditor | null>(null);
  $effect(() => {
    if (!selectedIds.size) selectionTag = null;
  });

  let pinnedDrawerOpen = $state(false);
  let workspaceWidth = $state(0);
  let workspaceHeight = $state(0);
  let pinnedItems = $state.raw<Item[]>([]);
  let loadingPinned = $state(false);
  let pinnedError = $state<string | null>(null);
  let pinnedRequestSeq = 0;
  let pinPage = $state<PageCursor>({});
  let pinTotal = $state<number | null>(null);
  let pinLoad: AbortController | undefined;
  let pendingPinnedChanges: Map<string, Item | null> | undefined;

  let activeReplyParent = $state<Item | null>(null);
  let activeReplyThreadId = $state<string | null>(null);
  let threadReplies = $state.raw<Item[]>([]);
  let loadingReplies = $state(false);
  let repliesError = $state<string | null>(null);
  let repliesRequestSeq = 0;
  let replyPage = $state<PageCursor>({});
  let replyLoad: AbortController | undefined;
  $effect(() => {
    if (!pinnedDrawerOpen) pinLoad?.abort();
    if (!activeReplyParent) replyLoad?.abort();
  });
  let pendingReplyChanges: Set<string> | undefined;
  let sendingReplies = $state(0);

  let agentStatus = $state<{ agent: string; status: string; channel_id: string } | null>(null);
  let inspectedTarget = $state.raw<Inspection | null>(null);
  type Preview = { att: Attachment; item: Item; piece?: MediaPiece; match?: MatchContext; peek?: boolean; compareId?: string | null };
  let lightboxEntry = $state<Preview | null>(null);
  let lightboxRef = $state<ReturnType<typeof Lightbox>>();
  $effect(() => {
    const name = lightboxEntry?.att.filename;
    if (!name) return;
    const label = document.querySelector<HTMLElement>('[data-wzyrm-part="lightbox"] > header strong[title]');
    if (label) return preserveSuffix(label, name).destroy;
  });
  const spacePreview = createSpacePreview<Preview>(({ att, item }, peek) => {
    if (isEditableTarget(document.activeElement) || document.querySelector('dialog[open]') || lightboxEntry || readerLink) return;
    if (peek) lightboxEntry = { att, item, peek };
    else openLightbox(att, item);
  }, () => {
    if (lightboxEntry?.peek) lightboxEntry = null;
  });
  let restoreLoop = $state.raw<Extract<MediaPiece, { derived_kind: 'audio_loop' }> | null>(null);
  let readerQuote = $state.raw<Quote | null>(null);
  let readerMatch = $state.raw<MatchContext>();
  let noteMatch = $state.raw<{ id: string; match: MatchContext }>();
  let tabDumpInitial = $state.raw<TabDumpHistory>({});
  let readerLink = $state<LinkEmbed | null>(null);

  let disconnectWS: (() => void) | null = null;

  const resolvedDateFilter = $derived(resolveDateFilterParams(dateFilter, localDay));
  const localDayRollover = createLocalDayRollover({
    getDay: () => localDay,
    setDay: (day) => localDay = day,
    getDateFilter: () => dateFilter,
    onDayRollover: (_, at) => navigation.rewrite((snap) => ({ ...snap, dateFilter: refreshDateFilter(snap.dateFilter, at) })),
    onDateFilterRollover: (next, resolved) => {
      dateFilter = next;
      items = items.filter((it) => matchesDateFilter(it.created_at, resolved));
      invalidateFeeds();
      if (!auxiliaryWindow && !isPairRoute && !browserNeedsPairing) void loadFeed(activeNav);
    }
  });
  onMount(() => (auxiliaryWindow || isPairRoute ? undefined : localDayRollover.start()));

  const inspectedItem = $derived(inspectedTarget && inspectedPost(inspectedTarget, items, semanticItems, pinnedItems, threadReplies));

  let panels = $state.raw<typeof import('./components/panels')>();
  let loadingPanels = false;
  const panelRequested = $derived(
    trashOpen || !!pendingMergeChannels || !!folderChannel || settingsOpen || addDeviceOpen ||
    onboardingOpen || tabDumpModalOpen || !!dateTarget || !!activeArena || !!activeTabDumpId || !!readerLink || !!inspectedItem
  );

  async function loadPanels() {
    if (panels || loadingPanels) return;
    loadingPanels = true;
    try {
      panels = await import('./components/panels');
    } catch {
      if (panelRequested) {
        settingsOpen = addDeviceOpen = onboardingOpen = tabDumpModalOpen = trashOpen = false;
        pendingMergeChannels = folderChannel = dateTarget = activeTabDumpId = activeArena = readerLink = inspectedTarget = null;
        showToast('Could not load this view. Please reload and try again.');
      }
    } finally {
      loadingPanels = false;
    }
  }

  $effect(() => {
    if (!panels && panelRequested) loadPanels();
  });

  const activeChannel = $derived.by(() => {
    const nav = activeNav;
    return nav.kind === 'channel' ? channels.find((c) => c.slug === nav.slug) ?? null : null;
  });

  $effect(() => {
    if (!liveChannelId || liveChannelId !== activeChannel?.id || activeNav.kind !== 'channel' ||
        activeNav.threadId || typeFilter !== 'all' || dateFilter || loadingFeed || feedError ||
        activeLibraryId !== feedLibraryId || !activeLibraryId) return;
    const hub = feedHub;
    const library = activeLibraryId;
    const snapshot = { categories, channels, tags, savedViews, channelId: liveChannelId, items };
    function save() {
      if (hub === getEffectiveHubUrl() && library === activeLibraryId) saveLocalCache(hub, library, snapshot);
    }
    const timer = setTimeout(save, 180);
    window.addEventListener('pagehide', save);
    return () => {
      clearTimeout(timer);
      window.removeEventListener('pagehide', save);
    };
  });

  const activeThread = $derived.by(() => {
    const nav = activeNav;
    if (nav.kind !== 'channel' || !nav.threadId || !activeChannel) return null;
    return activeChannel.threads?.find((t) => t.id === nav.threadId) ?? null;
  });

  const activeChannelPinnedCount = $derived.by(() => {
    if (!activeChannel) return 0;
    if (typeof activeChannel.pinned_count === 'number') return activeChannel.pinned_count;
    if (pinnedDrawerOpen) return pinnedItems.length;
    return items.filter((it) => it.pinned).length;
  });

  const homeChannel = $derived(activeNav.kind === 'channel' ? activeChannel : permanentDestination(channels));
  const homeChannelId = $derived(homeChannel?.id);
  const defaultCapture = $derived(composerDrafts.home(activeLibraryId, activeNav, currentChannels.resolve(homeChannelId)));
  const baseReplyDraft = $derived(composerDrafts.reply(activeLibraryId, activeReplyParent, activeReplyThreadId));
  const activeReplyPick = $derived($pickedReply && activeReplyParent?.id === $pickedReply.parentId ? $pickedReply : undefined);
  const replyDraft = $derived(activeReplyPick?.draft ?? baseReplyDraft);
  const capture = $derived($pickedCapture ?? defaultCapture);
  const destination = $derived(currentChannels.resolve(capture.channelId));
  const discardDraft = (draft: Draft) => {
    if (draft.transferId) void editTransfer(draft.transferId, 'discard');
    else draft.discard();
  };
  const splitRecoveries = $derived(partitionRecoveries($recoveries, activeReplyParent?.id, capture.draft));
  const recovery = $derived({
    drafts: splitRecoveries.main, home: homeChannel ?? undefined, separate: capture.separate, resume: composerDrafts.resume,
    resumeInThread: resumeReplyInThread,
    move: (draft: Draft, channel: Channel) => composerDrafts.pick(channel, { draft, threadId: null }, defaultCapture),
    discard: discardDraft
  });
  const replyRecovery = $derived(activeReplyParent && splitRecoveries.thread.length ? {
    drafts: splitRecoveries.thread, separate: activeReplyPick?.separate,
    resume: (draft?: Draft) => draft && activeReplyParent ? composerDrafts.resumeReply(draft, activeReplyParent, activeReplyThreadId) : composerDrafts.clearReplyPick(),
    move: (draft: Draft, channel: Channel) => composerDrafts.pick(channel, { draft, threadId: null }, defaultCapture),
    discard: discardDraft
  } : undefined);

  const shelf = $derived(new ShelfStore(activeLibraryId, shelfEvents));
  provideShelfMembership(() => $shelf.entries);
  $effect(() => {
    if (auxiliaryWindow || !activeLibraryId) return;
    const revision = connectionRevision;
    return registerWorkspaceDrops((source, destination) => {
      if (revision === connectionRevision && channelsAreCurrent()) return dropInWorkspace(source, destination);
    });
  });
  let shelfUndoIds = new Set<string>();
  $effect(() => {
    const active = new Set($shelf.history.map(action => action.id));
    for (const id of shelfUndoIds) if (!active.has(id)) undo.forget('shelf:' + id);
    shelfUndoIds = active;
  });
  $effect(() => {
    if (!auxiliaryWindow && !isPairRoute && activeLibraryId && homeChannel) {
      void shelf.setChannel(homeChannel.slug, homeChannel.id).catch(() => {});
    }
  });

  const totalLibraryItems = $derived(
    channels.length > 0
      ? channels.reduce((sum, ch) => sum + (ch.item_count || 0), 0)
      : (statusInfo?.hub?.item_count ?? 0)
  );

  const isFreshEmptyWelcome = $derived(
    !loadingFeed &&
      !isOffline && storageAvailable &&
      !feedError &&
      items.length === 0 &&
      typeFilter === 'all' &&
      !resolvedDateFilter &&
      activeNav.kind === 'channel' &&
      !!activeChannel && activeChannel.id === permanentDestination(channels)?.id &&
      !activeNav.threadId &&
      totalLibraryItems === 0 &&
      offlineDrops.length === 0
  );

  let recallId = $state<string>();
  let globalFind = $state('');
  const emptyBeforeSave = $derived(totalLibraryItems === 0 && !items.some(item => !item._queued));

  function confirmedCapture(empty: boolean, item: Pick<Item, 'id' | '_queued'>) {
    if (firstRun.capture(empty, item)) recallId = item.id;
  }

  $effect(() => {
    if (quickFind && recallId) recallId = undefined;
  });

  $effect(() => {
    if (!inTauri || settingsOpen || !(isFreshEmptyWelcome || recallId)) return;
    let current = true;
    globalFind = '';
    void getQuickFindShortcutStatus().then(status => {
      if (current) globalFind = globalFindKeys(status, tauriMac);
    }).catch(() => {});
    return () => { current = false; };
  });

  const recentView = $derived(activeNav.kind === 'lens' && activeNav.lens === 'recent');
  const audioLens = $derived(activeNav.kind === 'lens' && activeNav.lens === 'audio');
  const semanticView = $derived(!audioLens && viewMode === 'semantic');
  const libraryView = $derived(audioLens || viewMode === 'list');
  let libraryRevision = $state(0);
  let libraryRestore = $state.raw<LibraryHistory>();
  const libraryScope = $derived<LibraryScope>({
    source: [activeLibraryId, connectionRevision, activeNav.kind === 'view' ? activeNav.view.id : ''].join(':'),
    revision: recentRevision + libraryRevision,
    restore: libraryRestore,
    kind: typeFilter, after: resolvedDateFilter?.after, before: resolvedDateFilter?.before,
    search: activeNav.kind === 'view' ? activeNav.view.query : undefined
  });

  function onLibraryPage(page: LibraryPage | null) {
    items = page?.items ?? [];
    archiveCount = feedCount = page?.total_count ?? null;
    if (page) finishPendingSaves();
  }

  let audioBrowser = $state<ReturnType<typeof AudioBrowser>>();
  const headAtTop = $derived(viewMode !== 'stream' || recentView || sort !== 'newest');
  const feedReady = $derived(libraryView ? feedCount !== null : semanticView ? !semanticLoading : !loadingFeed || items.length > 0);
  function atEnd(el: HTMLElement) {
    return el.scrollHeight - el.scrollTop - el.clientHeight <= 1;
  }
  $effect(() => {
    if (!feedViewportEl || !feedReady || semanticView) return;
    if (viewMode !== 'stream' || recentView || audioLens) {
      const viewport = feedViewportEl, scroll = feedScroll;
      // Wait for the contact sheet's first width measurement before restoring a history offset.
      void tick().then(() => { if (viewport.isConnected && scroll === feedScroll) scroll.attach(viewport); });
      return;
    }
    if (!streamEl) return;
    const detach = feedScroll.attach(feedViewportEl, streamEl, () => !hasNewer && !headAtTop);
    if (resumeFollowing && atEnd(feedViewportEl)) feedScroll.pin();
    resumeFollowing = false;
    return detach;
  });

  const filesLens = $derived(activeNav.kind === 'lens' && activeNav.lens === 'file');
  const filterOptions = $derived(filesLens || viewMode === 'list' ? fileTypeFilters : typeFilters);
  const filteredItems = $derived.by(() => {
    if (typeFilter === 'all') return items;
    const matches = items.filter(it => matchesType(it, typeFilter));
    return filesLens && !libraryView ? matches.map(it => fileTypeMatches(it, typeFilter)) : matches;
  });

  const browseFile = $derived(audioBrowser?.focusedFile() ?? browseRef?.focusedFile());
  const toolbarItem = $derived(
    (semanticView
      ? semanticItems.find((item) => item.id === focusedItemId) ?? semanticItems[0]
      : undefined) ??
    filteredItems.find((item) => item.id === (browseFile?.item_id ?? focusedItemId)) ??
    filteredItems.find((item) => item.id === selectedAttachments[0]?.item_id) ??
    filteredItems[0]
  );
  const toolbarFile = $derived(browseFile ?? selectedAttachments.find(att => att.item_id === toolbarItem?.id));
  const filterChip = $derived(filterOptions.find(option => option.id === typeFilter)?.chip ??
    [...typeFilters, ...fileTypeFilters].find(option => option.id === typeFilter)?.chip);
  const hasFilters = $derived(typeFilter !== 'all' || !!resolvedDateFilter || activeNav.kind === 'tag');
  const utilities = $derived(utilityActions({
    channel: !!activeChannel,
    pinned: pinnedDrawerOpen || (activeNav.kind === 'lens' && activeNav.lens === 'pinned'),
    pinCount: activeChannelPinnedCount,
    pinShortcut: formatComboDisplay(hotkeys.toggle_pinned),
    quietShortcut: formatComboDisplay(hotkeys.toggle_quiet),
    dateOpen: !!dateTarget,
    filteredByDate: !!resolvedDateFilter,
    threadOpen: !!threadForm,
    tabsOpen: tabDumpModalOpen,
    inspecting: !!inspectedTarget,
    plugins: pluginActions.length > 0,
    pluginsOpen: menuAnchor?.getAttribute('data-utility') === 'plugins'
  }));

  const streamItems = $derived(sort === 'newest' ? [...filteredItems].reverse() : filteredItems);
  const streamDays = $derived(streamItems.map((it) => formatDateDivider(it.created_at, localDay)));
  const latestAtTop = $derived(viewMode === 'grid' ? sort !== 'oldest' : recentView);
  let arrivals = $state.raw<string[]>([]);
  const newItemCount = $derived.by(() => {
    if (!arrivals.length) return 0;
    const ids = new Set(arrivals);
    return filteredItems.filter(item => ids.has(item.id)).length;
  });

  function atLatest(viewport: HTMLElement) {
    return latestAtTop ? viewport.scrollTop <= 24 : nearBottom(viewport);
  }

  function showLatest() {
    if (!feedViewportEl) return;
    arrivals = [];
    if (latestAtTop) feedViewportEl.scrollTop = 0;
    else if (streamEl) feedScroll.pin();
    else feedViewportEl.scrollTop = feedViewportEl.scrollHeight;
  }

  $effect.pre(() => {
    void filteredItems;
    // Only row mutations should restore this anchor. A view switch has its own target.
    untrack(() => {
      const viewport = feedViewportEl;
      const scroll = feedScroll;
      if (restoringAnchor || !viewport || (streamEl ? !scroll.reading : !viewport.scrollTop)) return;
      const anchor = captureFeedAnchor(viewport);
      if (!anchor) return;
      void tick().then(() => {
        if (scroll === feedScroll && viewport === feedViewportEl && (!streamEl || scroll.reading)) {
          restoreFeedAnchor(viewport, anchor);
        }
      });
    });
  });

  const drawer = $derived(pinnedDrawerOpen && activeChannel ? 'pinned' : activeReplyParent ? 'thread'
    : panels && inspectedItem ? 'inspector' : aroundAnchor ? 'around' : null);
  const pinnedCoversFeed = $derived(drawer === 'pinned' && workspaceWidth < 720);
  let quietSession = $state.raw<{
    position: ReturnType<typeof quietPosition>;
    focus: Element | null;
    drawer: typeof drawer;
  }>();
  const quietMode = $derived(!!quietSession);
  const sidebarCoversWorkspace = $derived(mobileSidebarOpen && !quietMode && narrowSidebar.current);
  const modalActive = $derived(!!(quickFind || settingsOpen || importModal.open || addDeviceOpen || onboardingOpen ||
    tabDumpModalOpen || folderChannel || pendingMergeChannels || pendingDeleteChannel || lightboxEntry || readerLink));
  const hiddenDrawer = $derived(!!drawer && quietSession?.drawer === drawer);
  const visibleInspection = $derived(hiddenDrawer ? null : inspectedTarget);
  let quietExitAwake = $state(false);

  $effect(() => {
    if (!quietMode) {
      quietExitAwake = false;
      return;
    }
    quietExitAwake = true;
    let settled = false;
    const timer = window.setTimeout(() => {
      settled = true;
      quietExitAwake = false;
    }, 2500);
    const onPointerMove = (e: PointerEvent) => {
      if (e.clientY <= 60) quietExitAwake = true;
      else if (settled) quietExitAwake = false;
    };
    window.addEventListener('pointermove', onPointerMove, { passive: true });
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener('pointermove', onPointerMove);
    };
  });

  function toggleQuietMode() {
    if (document.startViewTransition && CSS.supports('view-transition-name: match-element') &&
        CSS.supports('selector(:active-view-transition-type(quiet))') &&
        !matchMedia('(prefers-reduced-motion: reduce)').matches) {
      document.startViewTransition({ types: ['quiet'], update: changeQuietMode });
    } else void changeQuietMode();
  }

  async function changeQuietMode() {
    if (quietSession) {
      const { position, focus } = quietSession;
      quietSession = undefined;
      await tick();
      if (quietSession || position.viewport !== feedViewportEl || position.scroll !== feedScroll) return;
      position.restore();
      if (focus instanceof HTMLElement && focus.isConnected && document.activeElement === document.body) {
        focus.focus({ preventScroll: true });
      }
    } else if (feedViewportEl) {
      const following = !!streamEl && !feedScroll.reading && atEnd(feedViewportEl);
      const position = quietPosition(feedViewportEl, feedScroll, following);
      const session = { position, focus: document.activeElement, drawer } as const;
      quietSession = session;
      await tick();
      if (quietSession === session && position.scroll === feedScroll) position.enter();
    }
  }

  $effect.pre(() => {
    void drawer;
    void sidebarCollapsed;
    untrack(() => {
      const viewport = feedViewportEl;
      if (!viewport) return;
      const anchor = captureFeedAnchor(viewport);
      if (!anchor) return;
      const scroll = feedScroll;
      const following = !scroll.reading && atEnd(viewport);
      scroll.release();
      void tick().then(() => {
        if (viewport !== feedViewportEl || scroll !== feedScroll) return;
        restoreFeedAnchor(viewport, anchor);
        if (following && atEnd(viewport)) scroll.pin();
      });
    });
  });

  const isAudioAuditionContext = $derived(typeFilter === 'audio' && !audioLens);

  const previewFiles = $derived(lightboxEntry?.att.kind === 'file' || lightboxEntry?.att.kind === 'document');
  const lightboxList = $derived.by(() => {
    if ((viewMode === 'grid' || viewMode === 'semantic') && !activeArena && !previewFiles && lightboxEntry) {
      const visible = viewMode === 'semantic' ? semanticRef?.visibleMedia?.() : browseRef?.visibleMedia?.();
      if (visible?.some(({ att }) => att.id === lightboxEntry?.att.id)) return visible;
    }
    const list: { att: Attachment; item: Item }[] = [];
    const src = arenaViewRef?.visibleBlocks() ?? (semanticView ? semanticItems : viewMode === 'grid' || recentView ? filteredItems : streamItems);
    for (const it of src) {
      for (const att of it.attachments ?? []) {
        if (previewFiles ? att.kind === 'file' || att.kind === 'document' : att.kind === 'image' || att.kind === 'video') {
          list.push({ att, item: it });
        }
      }
    }
    return list;
  });

  const headerTitle = $derived.by(() => {
    if (activeNav.kind === 'channel') {
      const name = activeNav.slug === '_' ? channelLabel(activeNav.slug) : activeChannel?.name ?? activeNav.slug;
      return activeThread ? `${name} / ${activeThread.title}` : name;
    }
    if (activeNav.kind === 'tag') return lenses.everything.label;
    if (activeNav.kind === 'view') return activeNav.view.name;
    return lenses[activeNav.lens]?.label ?? 'Everything';
  });

  function feedCacheKey(nav: NavTarget, filterType?: string, dateKey?: string): string {
    const parts: string[] = [];
    if (filterType) parts.push(`type=${filterType}`);
    if (dateKey) parts.push(`date=${dateKey}`);
    const suffix = parts.length > 0 ? `:${parts.join(':')}` : '';
    if (nav.kind === 'channel') return `ch:${nav.slug}:${nav.threadId ?? ''}${suffix}`;
    if (nav.kind === 'tag') return `tag:${nav.tag}${suffix}`;
    if (nav.kind === 'view') return `view:${nav.view.id}${sort === 'newest' ? '' : ':' + sort}${suffix}`;
    if (nav.lens === 'recent') return `lens:recent:${device.id || device.name}${suffix}`;
    return `lens:${nav.lens}${suffix}`;
  }

  function warnMemoryOnly(drop: QueuedDrop, opts?: { includeRetry?: boolean; retry?: () => void; retryIds?: string[] }) {
    const action = opts?.retry ? { actionLabel: 'Retry', onAction: opts.retry, retryIds: opts.retryIds } : undefined;
    showToast(formatMemoryOnlyNotice(drop, opts), { durationMs: 7000, wrap: true, ...action });
  }

  function showToast(msg: string, opts?: ToastOptions) {
    if (toastTimer) clearTimeout(toastTimer);
    toast = { msg, ...opts };
    toastTimer = setTimeout(() => {
      toast = null;
    }, opts?.durationMs ?? 3200);
  }

  function retireRetryToast(ids: Iterable<string>) {
    if (!toast?.retryIds?.length) return;
    const done = new Set(ids);
    const remaining = toast.retryIds.filter(id => !done.has(id));
    if (!remaining.length) { if (toastTimer) clearTimeout(toastTimer); toast = null; }
    else if (remaining.length < toast.retryIds.length) toast = { ...toast, retryIds: remaining };
  }

  function offerUndo(message: string, run: UndoAction['run'], key?: string, label = 'Undo') {
    const action = { run, key };
    undo.push(action);
    showToast(message, { undoKey: key, actionLabel: label, onAction: () => void performUndo(action), durationMs: 7000 });
  }

  async function performUndo(action = undo.current) {
    const revision = connectionRevision;
    if (!action) return;
    toast = null;
    try {
      if (await undo.undo(action) && revision === connectionRevision && !toast) showToast('Undone');
    } catch (err) {
      if (revision !== connectionRevision) return;
      if (err instanceof HttpError && err.status === 409 && action.key?.startsWith('revision:')) {
        undo.dismiss(action);
        return showToast('The item changed. Nothing was undone.');
      }
      if (err instanceof HttpError && err.status === 404 && action.key) undo.forget(action.key);
      showToast(err instanceof Error ? err.message : 'Could not undo this change.');
    }
  }

  function scheduleTrashRefresh() {
    clearTimeout(trashTimer);
    trashTimer = setTimeout(refreshTrash, 120);
  }

  async function refreshTrash() {
    clearTimeout(trashTimer);
    trashRequest?.abort();
    const request = trashRequest = new AbortController();
    const full = trashOpen;
    try {
      const result = await listTrash(!full, request.signal);
      if (request.signal.aborted) return;
      trashCount = result.total_count;
      if (full) {
        trashEntries = result.items;
        trashVersion = result.version ?? '';
      }
      trashError = '';
    } catch (err) {
      if (!request.signal.aborted && full) trashError = err instanceof Error ? err.message : 'Could not load Recently Deleted.';
    }
  }

  function resetRecovery() {
    readingPositions.clear(); noteEditor.clear();
    hotkeySync.reset();
    rulesSync.reset();
    cancelPendingSaves();
    libraryRestore = undefined;
    pendingMoves = [];
    channelOrderSeq = 0;
    undo.clear();
    trashSync.reset();
    trashRequest?.abort();
    clearTimeout(trashTimer);
    trashCount = 0;
    trashOpen = false;
    trashEntries = null;
    trashError = '';
    toast = null;
  }

  function forgetUndoKeys(keys: Iterable<string>) {
    for (const key of keys) { undo.forget(key); if (toast?.undoKey?.startsWith(key)) toast = null; }
  }

  function forgetTrashUndo(kind: TrashKind, id: string, version?: string) { forgetUndoKeys(trashSync.forgetUndoTarget(kind, id, version)); }
  function refreshAfterDelete() { scheduleTrashRefresh(); void refreshOfflinePins(); void refreshBootstrap(); }

  function runConditionalDelete(targets: Pick<Item, 'id' | 'seq' | 'channel_id' | 'thread_id'>[]) {
    return trashSync.trackDelete(itemDeleteTargets(targets), () => batchItems(conditionalDelete(targets)), r => ({ versions: r.deletion_versions }));
  }

  async function restoreFromTrash(target: Pick<TrashEntry, 'kind' | 'id' | 'deleted_at'> & { item_id?: string; channel_id?: string }) {
    const revision = connectionRevision;
    const outcome = await trashSync.trackRestore(
      target, () => restoreDeleted(target.kind, target.id, target.deleted_at), () => revision === connectionRevision
    ).catch(async err => {
      if (revision === connectionRevision && err instanceof HttpError && (err.status === 404 || err.status === 409)) {
        forgetTrashUndo(target.kind, target.id, target.deleted_at);
        await refreshTrash();
        throw new Error('This deletion changed. Check Recently Deleted.');
      }
      throw err;
    });
    if (!outcome) return false;
    forgetTrashUndo(target.kind, target.id, target.deleted_at);
    if (outcome.applied) {
      upsertLocalItem(outcome.restored);
      scheduleTabDumpRefresh();
      arenaViewRef?.refresh();
      void refreshBootstrap();
    }
    await refreshTrash();
    return outcome.applied;
  }

  async function permanentlyDelete(version: string, entry?: TrashEntry) {
    const revision = connectionRevision;
    const result = await purgeTrash(version, entry).catch(async err => {
      if (revision === connectionRevision && err instanceof HttpError && err.status === 409) {
        await refreshTrash();
        throw new Error('Trash changed. Review it before deleting again.');
      }
      throw err;
    });
    if (revision !== connectionRevision) return;
    audioEngine.reconcileTrashPurge(entry, trashEntries ?? undefined);
    forgetUndoKeys(trashSync.observePurge(entry));
    if (entry?.kind === 'item') for (const file of trashEntries ?? []) if (file.item_id === entry.id) forgetTrashUndo('attachment', file.id);
    await refreshTrash();
    if (result.cleanup_pending) trashError = 'Deleted from Trash. Some storage files could not be cleaned up.';
  }

  function deleted(message: string, kind: TrashKind, id: string, version?: string, itemId?: string) {
    if (version) offerUndo(message, async () => {
      if (!await restoreFromTrash({ kind, id, deleted_at: version, item_id: itemId })) showToast('This deletion changed. Check Recently Deleted.');
    }, `trash:${kind}:${id}:${version}`);
    else showToast(message + '. Restore it in Recently Deleted.');
    refreshAfterDelete();
  }

  async function deleteTabs(tabs: Item[]) {
    const revision = connectionRevision;
    const { resolution: { removeItemIds, undoable } } = await runConditionalDelete(tabs);
    if (revision !== connectionRevision) return;
    if (removeItemIds.length) handleItemsRemoved(removeItemIds);
    if (undoable.length) {
      const batch = trashSync.registerBatchUndo(undoable);
      offerUndo(`Deleted ${undoable.length} ${undoable.length === 1 ? 'tab' : 'tabs'}`, async () => {
        try {
          const skipped = await trashSync.restoreBatch(batch, (id, version) => restoreDeleted('item', id, version), {
            isCurrent: () => revision === connectionRevision, apply: upsertLocalItem,
            isChangedError: err => err instanceof HttpError && (err.status === 404 || err.status === 409)
          });
          if (skipped && revision === connectionRevision) showToast('Some tabs could not be restored. Check Recently Deleted.');
        } finally {
          if (revision === connectionRevision) { scheduleTabDumpRefresh(); scheduleTrashRefresh(); void refreshBootstrap(); }
        }
      }, batch.key);
    }
    scheduleTrashRefresh();
  }

  async function deletePost(item: Item) {
    const revision = connectionRevision;
    try {
      const { resolution: { removeItemIds, undoable } } = await runConditionalDelete([item]);
      if (revision !== connectionRevision) return;
      if (removeItemIds.length) handleItemsRemoved(removeItemIds);
      if (undoable[0]) deleted('Deleted post', 'item', undoable[0].id, undoable[0].version, item.id);
      else refreshAfterDelete();
    } catch (err) {
      if (revision !== connectionRevision) return;
      showToast(err instanceof HttpError && err.status === 409 ? 'This post changed. Review it before deleting.' : 'Could not delete post');
    }
  }

  async function patchAndRefresh(id: string, patch: Parameters<typeof updateItem>[1], atSeq?: number) {
    const updated = await itemWrites.save(id, updateItem(id, patch, atSeq));
    if (!updated) return;
    scheduleTabDumpRefresh();
    arenaViewRef?.refresh();
    refreshLive(null);
    return updated;
  }

  async function keepItem(item: Item) {
    if (!item.expires_at) return;
    const expires_at = item.expires_at;
    const revision = connectionRevision;
    try {
      const kept = await patchAndRefresh(item.id, { clear_expiry: true });
      if (kept) offerUndo('Kept permanently', () => patchAndRefresh(item.id, { expires_at }, kept.seq ?? 0), 'revision:' + item.id);
    } catch (err) {
      if (revision !== connectionRevision) return;
      if (err instanceof HttpError && err.status === 404) {
        handleItemsRemoved([item.id]);
        refreshAfterDelete();
        const expired = Number.isFinite(Date.parse(expires_at)) && Date.parse(expires_at) <= Date.now();
        showToast(expired ? 'This post already expired. Check Recently Deleted.' : 'This post was already removed. Check Recently Deleted.');
        return;
      }
      showToast('Could not keep this post');
    }
  }

  function acceptSaved(item: Item) {
    upsertLocalItem(item);
    confirmSaved([item]);
  }

  function savedInPreview(item: Item) {
    upsertLocalItem(item);
    if (!lightboxEntry && !readerLink && !$sampleEditor) confirmSaved([item]);
    const notice: SavedLink = { message: savedMessage(item, currentChannels), show: () => showIncoming(item) };
    if (item.metadata?.derived_kind === 'video_clip' && item.attachments?.some(file => file.kind === 'video')) {
      const id = item.id;
      const action = {
        key: 'revision:clip:' + id,
        run: async () => {
          const revision = connectionRevision;
          const { resolution: { removeItemIds } } = await runConditionalDelete([item]);
          if (revision !== connectionRevision) return;
          if (removeItemIds.length) handleItemsRemoved(removeItemIds);
          scheduleTrashRefresh();
          void refreshBootstrap();
        }
      };
      undo.push(action);
      notice.undo = () => undo.undo(action);
    }
    return notice;
  }

  function finishPendingSaves() {
    for (const finish of pendingSaves.keys()) finish();
  }

  function cancelPendingSaves() {
    for (const timer of pendingSaves.values()) clearTimeout(timer);
    pendingSaves.clear();
  }

  function confirmSaved(posts: Item[], partial?: { summary: string; retry?: () => void; retryIds?: string[]; wrap?: boolean }) {
    if (!posts.length) return;
    const routes = new Map<string, UndoAction>();
    for (const item of posts) {
      const patch = priorRoute(item);
      if (!patch) continue;
      const action = { key: 'revision:' + item.id, run: () => patchAndRefresh(item.id, patch, item.seq ?? 0) };
      undo.push(action);
      routes.set(item.id, action);
    }
    // Saved searches and file lists decide membership on the hub. Don't wait
    // indefinitely for a stalled refresh to acknowledge a successful write.
    const waitForPage = activeNav.kind === 'view' || (libraryView && posts.some(p => p.attachments?.length));
    pendingSaves.set(finish, waitForPage ? setTimeout(finish, 1500) : undefined);
    if (!waitForPage) void finish();

    async function finish() {
      await tick();
      clearTimeout(pendingSaves.get(finish));
      if (!pendingSaves.delete(finish)) return;
      feedScroll.realign();
      const feedback = saveFeedback(posts, currentChannels, id =>
        itemInViewport(feedViewportEl, id) || !!threadDrawerRef?.showsItem(id));
      if (!feedback) return;
      const { item, message, actionLabel } = feedback;
      const action = routes.get(item.id);
      const reverse = action && (() => void performUndo(action));
      const secondary = partial?.retry ? { label: 'Retry', run: partial.retry }
        : actionLabel === 'Show' && reverse ? { label: 'Undo', run: reverse } : undefined;
      showToast(partial ? `${message} · ${partial.summary}` : message, {
        actionLabel, durationMs: 7000, wrap: partial?.wrap, retryIds: partial?.retryIds,
        onAction: actionLabel === 'Show' ? () => showIncoming(item) : reverse,
        secondary
      });
    }
  }

  function scheduleTabDumpRefresh() {
    if (!activeTabDumpId) return;
    if (tabDumpRefreshTimer) clearTimeout(tabDumpRefreshTimer);
    tabDumpRefreshTimer = setTimeout(() => {
      tabDumpRefreshTimer = null;
      tabDumpRefreshNonce += 1;
    }, 180);
  }

  $effect(() => {
    if (lightboxEntry && !lightboxEntry.peek) rememberOpened(activeLibraryId, lightboxEntry.item.id, lightboxEntry.att.id);
    else if (readerLink) rememberOpened(activeLibraryId, readerLink.item_id);
    else if (activeArena) rememberOpened(activeLibraryId, activeArena.parent.id);
    else if (activeTabDumpId) rememberOpened(activeLibraryId, activeTabDumpId);
    if (!readerLink) {
      readerQuote = null;
      readerMatch = undefined;
    }
    if (!quickFind) quickFindImage = null;
  });

  $effect(() => {
    if (!noteMatch) return;
    if (focusedItemId !== noteMatch.id || quickFind) {
      noteMatch = undefined;
      return;
    }
    if (activeReplyParent) {
      const reply = threadDrawerRef?.revealReply(noteMatch.id);
      if (reply) return highlightPassage(reply.querySelector<HTMLElement>('[data-message-body]') ?? reply, noteMatch.match,
        reply.closest<HTMLElement>('[data-drawer-scroll]') ?? undefined, 'note-match');
    }
    const card = feedViewportEl?.querySelector<HTMLElement>(`article[data-item-id="${CSS.escape(noteMatch.id)}"]`);
    if (!card || !feedViewportEl) return;
    const scroller = feedScroll.reading ? undefined : feedViewportEl;
    if (scroller) feedScroll.release();
    return highlightPassage(card.querySelector<HTMLElement>('[data-message-body], .whitespace-pre-wrap') ?? card, noteMatch.match, scroller, 'note-match');
  });

  function closeDrawers() {
    pinnedDrawerOpen = false;
    inspectedTarget = null;
    activeReplyParent = null;
    activeReplyThreadId = null;
    composerDrafts.clearReplyPick();
    aroundAnchor = null;
  }

  function openAroundTime(item: Item) {
    closeDrawers();
    aroundAnchor = item;
  }

  function focusItem(item: Item | null, attachmentId?: string | null) {
    focusedItemId = item?.id ?? null;
    if (!item || !visibleInspection) return;
    if (inspectedItem?.id === item.id) {
      if (!attachmentId || visibleInspection.attachmentId === attachmentId) return;
      if (olderItem(item, inspectedItem)) item = inspectedItem;
    }
    inspectedTarget = { item, attachmentId };
  }

  function openInspector(item: Item, attachmentId?: string | null, field?: 'tag' | 'note') {
    closeDrawers();
    rememberOpened(activeLibraryId, item.id, attachmentId ?? undefined);
    focusedItemId = item.id;
    inspectedTarget = { item, attachmentId, edit: field ? { field } : undefined };
  }

  function openLightbox(att: Attachment, item: Item, piece?: MediaPiece, match?: MatchContext) {
    showLightbox({ att, item, piece, match });
  }

  function showLightbox(preview: Preview) {
    const before = captureNavigation();
    lightboxEntry = preview;
    navigation.push(before);
  }

  function closeLightbox() {
    if (lightboxEntry?.peek) spacePreview.cancel();
    else if (lightboxEntry) goBack();
  }

  function openReader(link: LinkEmbed, quote?: Quote, match?: MatchContext) {
    const before = captureNavigation();
    readerQuote = quote ?? null;
    readerMatch = match;
    readerLink = link;
    navigation.push(before);
  }

  function openArena(parent: Item, collection: ArenaCollection, initialFocus?: string) {
    const before = captureNavigation();
    if (feedViewportEl) feedScroll.save(feedViewportEl.scrollTop);
    if (!initialFocus || !visibleInspection) closeDrawers();
    activeArena = { parent, collection, initialFocus };
    activeTabDumpId = null;
    clearSelection();
    navigation.push(before);
  }

  function openTabDump(id: string, selection: string[] = []) {
    const before = captureNavigation();
    if (feedViewportEl) feedScroll.save(feedViewportEl.scrollTop);
    closeDrawers();
    activeArena = null;
    tabDumpInitial = { selectedTabIds: selection };
    activeTabDumpId = id;
    clearSelection();
    navigation.push(before);
  }

  async function handleRetryItemMedia(target: Item) {
    const arena = hasArenaLink(target);
    if (arena && (!autoDownloadMedia || mediaPlatforms.arena === false)) {
      showToast('Enable Are.na in Settings under Auto-download Media Links to archive this link.');
      return;
    }
    const prev = activeDownloads[target.id];
    const optimistic = retryDownloadState(prev, statusInfo?.hub, arena);
    downloads[target.id] = [optimistic];
    try {
      await retryItemMedia(target.id);
    } catch (err) {
      const msg = sanitizeDownloadError(err instanceof Error ? err.message : null, optimistic.platformLabel);
      downloads[target.id] = [{ ...optimistic, status: 'failed', error: msg, retryable: true }];
      showToast(msg);
    }
  }

  function describeThemeEntry(entry: ThemeCacheEntry | null): string {
    if (!entry) return '';
    if (entry.mode === 'system') return 'System';
    if (isCustomThemeMode(entry.mode)) {
      const slug = entry.mode.slice(7);
      return customThemes.find((t) => t.id === slug)?.name || slug;
    }
    return BUILTIN_THEMES.find((t) => t.id === entry.mode)?.name || entry.mode;
  }

  async function handleRestorePreviousTheme() {
    if (recoveringTheme) return;
    recoveringTheme = true;
    try {
      const res = await themeController.restorePreviousTheme();
      const label = res.restoredMode
        ? res.restoredMode === 'system'
          ? 'System'
          : isCustomThemeMode(res.restoredMode)
            ? customThemes.find((t) => t.id === res.restoredMode!.slice(7))?.name || res.restoredMode.slice(7)
            : BUILTIN_THEMES.find((t) => t.id === res.restoredMode)?.name || res.restoredMode
        : 'Light';
      showToast(
        res.queuedOffline
          ? `Restored ${label} locally; will sync to hub when reconnected.`
          : `Restored ${label}.`
      );
    } finally {
      recoveringTheme = false;
    }
  }

  function handleUseLightOnThisDevice() {
    themeController.useLightOnThisDevice();
    showToast('Using Light theme on this device. Your theme files were not modified.');
  }

  async function handleResetThemeAllDevices() {
    if (recoveringTheme) return;
    recoveringTheme = true;
    try {
      const res = await themeController.resetThemeOnAllDevices();
      showToast(
        res.queuedOffline
          ? 'Switched to Light locally; will reset all devices once reconnected.'
          : 'Reset theme to Light on all devices. Your theme files were not modified.'
      );
    } finally {
      recoveringTheme = false;
    }
  }

  function refreshPrefs() {
    const since = hotkeySync.revision;
    const revision = connectionRevision;
    const mediaAtStart = mediaRevision;
    return fetchPrefs().then(prefs => {
      if (revision === connectionRevision) applyPrefsObject(prefs, mediaAtStart, since);
    }).catch(() => {});
  }

  function applyPrefsObject(
    prefs?: UserPrefs | null,
    mediaAtStart = mediaRevision,
    keysAtStart = hotkeySync.revision,
    opts?: { skipTheme?: boolean }
  ) {
    if (!prefs || typeof prefs !== 'object') return;
    if (!opts?.skipTheme) {
      themeController.applyPrefsUpdate(prefs);
    }
    if (prefs.hotkeys && typeof prefs.hotkeys === 'object') {
      hotkeySync.receive(mergeHotkeys(prefs.hotkeys), keysAtStart);
    }
    if (!pendingMediaWrites && mediaAtStart === mediaRevision) {
      if (typeof prefs.auto_download_media === 'boolean') autoDownloadMedia = prefs.auto_download_media;
      if (typeof prefs.auto_download_direct_files === 'boolean') autoDownloadDirectFiles = prefs.auto_download_direct_files;
      if (prefs.media_platforms && typeof prefs.media_platforms === 'object') {
        mediaPlatforms = { ...mediaPlatforms, ...prefs.media_platforms };
      }
      if (typeof prefs.auto_download_x_media === 'boolean' && prefs.media_platforms?.x === undefined) {
        mediaPlatforms.x = prefs.auto_download_x_media;
      }
    }
    if (typeof prefs.auto_tag_enabled === 'boolean') {
      autoTagEnabled = prefs.auto_tag_enabled;
    }
    if (typeof prefs.auto_tag_max === 'number' && prefs.auto_tag_max >= 1 && prefs.auto_tag_max <= 4) {
      autoTagMax = prefs.auto_tag_max;
    }
    if (typeof prefs.auto_tag_vocabulary_only === 'boolean') {
      autoTagVocabularyOnly = prefs.auto_tag_vocabulary_only;
    }
    if (typeof prefs.sidebar_collapsed === 'boolean') {
      sidebarCollapsed = prefs.sidebar_collapsed;
    }
  }

  async function persistPrefs(patch: UserPrefs) {
    try {
      await updatePrefs(patch);
    } catch {}
  }

  async function handleChangeTheme(
    mode: ThemeMode,
    opts?: { metaOverride?: CustomThemeMeta; cssOverride?: string }
  ): Promise<{ ok: boolean; error?: string }> {
    return themeController.selectTheme(mode, {
      persist: true,
      forceFetch: false,
      metaOverride: opts?.metaOverride,
      cssOverride: opts?.cssOverride
    });
  }

  function dedupeById<T extends { id: string }>(list: T[]): T[] {
    const seen = new Set<string>();
    const out: T[] = [];
    for (const item of list) {
      if (!seen.has(item.id)) {
        seen.add(item.id);
        out.push(item);
      }
    }
    return out;
  }

  async function refreshCustomThemesList() {
    await themeController.refreshCatalog({ cacheBust: false });
  }

  async function handleReloadActiveCustomTheme(): Promise<{ ok: boolean; error?: string }> {
    return themeController.reloadActiveCustomTheme();
  }

  let mediaRevision = 0;
  let pendingMediaWrites = 0;
  let mediaWrites = Promise.resolve();

  function applyMediaStatus(mediaAtStart: number, status?: StatusResponse | null, server?: ServerInfo) {
    if (pendingMediaWrites || mediaAtStart !== mediaRevision) return;
    autoDownloadMedia = status?.media?.enabled ?? status?.hub?.auto_download_media ??
      status?.hub?.auto_download_x_media ?? server?.auto_download_media ?? server?.auto_download_x_media ?? true;
    autoDownloadDirectFiles = status?.hub?.auto_download_direct_files ?? server?.auto_download_direct_files ?? true;
    mediaPlatforms = { ...(status?.media?.platforms ?? status?.hub?.media_platforms) };
    mediaPrefsReady = true;
  }

  function saveMediaPrefs(patch: UserPrefs) {
    const revision = connectionRevision;
    mediaRevision++;
    pendingMediaWrites++;
    // Write complete platform maps in click order, even during rapid group edits.
    mediaWrites = mediaWrites.then(async () => {
      try {
        if (revision === connectionRevision) await updatePrefs(patch);
      } catch {
        if (revision === connectionRevision) {
          showToast('Could not save download settings');
          void mediaWrites.then(() => {
            if (revision === connectionRevision) void refreshStatus(true);
          });
        }
      } finally {
        pendingMediaWrites--;
        mediaRevision++;
      }
    });
  }

  function handleToggleAutoDownloadMedia(enabled: boolean) {
    autoDownloadMedia = enabled;
    saveMediaPrefs({ auto_download_media: enabled });
  }

  function handleToggleDirectFiles(enabled: boolean) {
    autoDownloadDirectFiles = enabled;
    saveMediaPrefs({ auto_download_direct_files: enabled });
  }

  function handleToggleMediaPlatforms(ids: string[], enabled: boolean) {
    const next = setMediaPlatforms(mediaPlatforms, ids, enabled);
    mediaPlatforms = next;
    saveMediaPrefs({ media_platforms: next });
  }

  function handleChangeAutoTagPrefs(patch: {
    auto_tag_enabled?: boolean;
    auto_tag_max?: number;
    auto_tag_vocabulary_only?: boolean;
  }) {
    if (typeof patch.auto_tag_enabled === 'boolean') autoTagEnabled = patch.auto_tag_enabled;
    if (typeof patch.auto_tag_max === 'number') autoTagMax = patch.auto_tag_max;
    if (typeof patch.auto_tag_vocabulary_only === 'boolean') {
      autoTagVocabularyOnly = patch.auto_tag_vocabulary_only;
    }
    persistPrefs(patch);
  }

  async function handleInstallMediaTools(opts?: { retryItemId?: string; forceUpdate?: boolean }) {
    if (installingMediaTools) return;
    installingMediaTools = true;
    mediaToolsError = null;
    const retryItemId = opts?.retryItemId;
    if (retryItemId) {
      const prev = activeDownloads[retryItemId];
      downloads[retryItemId] = [{
        ...(prev?.platform ? { platform: prev.platform } : {}),
        platformLabel: prev?.platformLabel || 'media',
        status: 'preparing'
      }];
      showToast('Preparing media saving…', { durationMs: 20000 });
    }
    try {
      const res = await installMediaTools({ retryItemId, forceUpdate: opts?.forceUpdate });
      await refreshStatus(true);
      if (res.ok === false || res.ready === false) {
        throw new Error(res.error || 'Media saving setup could not finish.');
      }
      showToast(
        retryItemId
          ? 'Media saving ready — saving link…'
          : opts?.forceUpdate
            ? 'Media tools updated'
            : 'Media saving is ready',
        { durationMs: 3600 }
      );
    } catch (err) {
      const msg =
        err instanceof HttpError && err.status === 403
          ? 'Ask the hub owner to set up media saving.'
          : sanitizeSetupError(err instanceof Error ? err.message : null);
      mediaToolsError = msg;
      if (retryItemId) {
        const prev = activeDownloads[retryItemId];
        downloads[retryItemId] = [{
          ...(prev?.platform ? { platform: prev.platform } : {}),
          platformLabel: prev?.platformLabel || 'media',
          status: 'failed',
          error: msg,
          retryable: true
        }];
      }
      showToast(msg, { durationMs: 5000 });
    } finally {
      installingMediaTools = false;
    }
  }

  function handleUpdateHotkeys(next: HotkeyMap) {
    void hotkeySync.save(next, hotkeys => updatePrefs({ hotkeys }));
  }

  function toggleSidebar() {
    if (quietMode) return toggleQuietMode();
    if (narrowSidebar.current) {
      mobileSidebar = mobileSidebarOpen ? null : 'action';
      return;
    }
    sidebarCollapsed = !sidebarCollapsed;
    persistPrefs({ sidebar_collapsed: sidebarCollapsed });
  }

  function toggleSelectAttachment(att: Attachment) {
    const exists = selectedAttachments.some((a) => a.id === att.id);
    if (exists) {
      selectedAttachments = selectedAttachments.filter((a) => a.id !== att.id);
      if (lastSelectedAttId === att.id) lastSelectedAttId = selectedAttachments.at(-1)?.id ?? null;
    } else {
      selectedAttachments = [...selectedAttachments, att];
      lastSelectedAttId = att.id;
      if (inTauri) prewarmDragAttachments([att]);
    }
  }

  function rangeSelectAttachment(target: Attachment, scopeList: Attachment[], covers?: Map<string, string>) {
    if (!lastSelectedAttId) {
      toggleSelectAttachment(target);
      return;
    }
    const anchor = covers?.get(lastSelectedAttId) ?? lastSelectedAttId;
    const anchorIdx = scopeList.findIndex((a) => a.id === anchor);
    const targetIdx = scopeList.findIndex((a) => a.id === target.id);
    if (anchorIdx < 0 || targetIdx < 0) {
      toggleSelectAttachment(target);
      return;
    }
    const [lo, hi] = anchorIdx < targetIdx ? [anchorIdx, targetIdx] : [targetIdx, anchorIdx];
    const range = scopeList.slice(lo, hi + 1);
    const merged = [...selectedAttachments];
    const seen = new Set(merged.map((a) => a.id));
    for (const a of range) {
      if (!seen.has(a.id)) {
        seen.add(a.id);
        merged.push(a);
      }
    }
    selectedAttachments = merged;
    lastSelectedAttId = target.id;
    if (inTauri) prewarmDragAttachments(range);
  }

  function selectFiles(files: Attachment[], posts: Item[] = []) {
    selectedPosts = posts;
    selectedAttachments = files;
    lastSelectedAttId = files.at(-1)?.id ?? null;
  }

  function clearSelection() {
    selectFiles([]);
  }

  async function handleDownloadSingleAttachment(att: Attachment) {
    if (att.source_offline) {
      showToast('Linked source is offline');
      return;
    }
    try {
      const savedPath = await saveAttachmentToDownloads(att);
      if (savedPath && inTauri) {
        showToast(`Saved ${att.filename}`, {
          actionLabel: 'Reveal',
          onAction: () => revealInFinder(savedPath),
          durationMs: 4500
        });
      } else {
        showToast(`Downloading ${att.filename}`);
      }
    } catch {
      showToast(`Failed to download ${att.filename}`);
    }
  }

  async function copyFiles(files: Attachment[], source: CopySource) {
    const done = copyFeedback(source);
    try {
      const notice = copyResultToast(await copyAttachments(files));
      done(notice ?? undefined);
      if (notice) showToast(notice);
    } catch (err) {
      showToast(err instanceof Error ? err.message : String(err));
    }
  }

  async function copyValue(source: CopySource, value: string | Promise<string>, item?: Item, file?: Attachment) {
    const done = copyFeedback(source);
    const library = activeLibraryId;
    try {
      const text = typeof value === 'string' ? value : await value;
      if (!text || !await copyTextWithFallback(text)) return showToast('Copy failed');
      if (item) recordUsage('copy', item.id, file?.id, library);
      done();
    } catch {
      showToast('Copy failed');
    }
  }

  function fileAlternate(item: Item, file: Attachment, kind: 'link' | 'download' | 'path'): ContextMenuAction['alt'] {
    if (kind === 'path') return {
      label: 'Copy File Path', icon: 'copy',
      onSelect: (e) => copyValue(e, fetchAttachmentLocation(file.id).then(loc => loc.exists_on_hub ? loc.local_path : ''), item, file)
    };
    const url = new URL(fileLink(file));
    if (kind === 'download') url.searchParams.set('download', '1');
    return {
      label: kind === 'download' ? 'Copy Download Link' : file.kind === 'image' ? 'Copy Image Link' : 'Copy File Link',
      icon: 'link', onSelect: (e) => copyValue(e, url.href, item, file)
    };
  }

  function copyFileAction(item: Item, file: Attachment): ContextMenuAction {
    const image = file.kind === 'image';
    return {
      kind: 'action', id: 'copy-attachment', icon: 'copy',
      label: fileActionLabels(file.kind, inTauri).copy,
      alt: image || inTauri ? fileAlternate(item, file, 'link') : undefined,
      onSelect: (e) => copyFiles([file], e)
    };
  }

  let downloadingBatch = false;
  async function downloadBatch(files: Attachment[]) {
    if (files.length === 0 || downloadingBatch) return;
    downloadingBatch = true;
    const revision = connectionRevision;
    try {
      const fb = formatBatchDownloadFeedback(await downloadAttachments(files));
      if (revision !== connectionRevision || !fb) return;
      const latest = () => new Map(selectedFiles.map((f) => [f.id, f]));
      showToast(fb.message, batchDownloadToastOptions(fb, (p) => { void revealInFinder(p); }, (retryFiles) => {
        const current = latest();
        void downloadBatch(retryFiles.map((f) => current.get(f.id) ?? f));
      }));
    } finally { downloadingBatch = false; }
  }
  const handleDownloadSelected = () => void downloadBatch(selectedFiles);

  async function handleFloatImages(images: Attachment[]) {
    if (images.length === 0) return;
    try {
      await openFloatWindow(images);
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Failed to open float window');
    }
  }

  function shareFiles(files: Attachment[]) {
    sharing = files.map((file) => ({ item_id: file.item_id, attachment_id: file.id }));
  }

  function sharePost(item: Item) {
    const files = selectedAttachments.filter((att) => att.item_id === item.id);
    if (files.length) shareFiles(files);
    else sharing = [{ item_id: item.id }];
  }

  async function removeAttachment(att: Attachment, item: Item) {
    const revision = connectionRevision, library = activeLibraryId;
    try {
      const { result, resolution: { removeItemIds, undoable, applyUpdatedItem } } = await trashSync.trackDelete(
        [{ kind: 'attachment', id: att.id, itemId: item.id, baseSeq: item.seq, channelId: item.channel_id, threadId: item.thread_id }],
        () => deleteAttachment(att.id, item.seq),
        r => ({ versions: { [att.id]: r.deleted_at, [r.item_id]: r.deleted_at }, updatedItem: r.item })
      );
      if (revision !== connectionRevision || library !== activeLibraryId) return;
      if (result.item_deleted) { if (removeItemIds.length) handleItemsRemoved(removeItemIds); }
      else if (result.item) { if (applyUpdatedItem) upsertLocalItem(result.item); }
      else refreshLive(result.item_id);
      if (undoable[0]) deleted(result.item_deleted ? 'Deleted post' : `Removed ${att.filename}`, result.item_deleted ? 'item' : 'attachment', result.item_deleted ? result.item_id : att.id, result.deleted_at, result.item_id);
      else refreshAfterDelete();
    } catch (err) {
      if (revision !== connectionRevision || library !== activeLibraryId) return;
      showToast(err instanceof HttpError && err.status === 409 ? 'This post changed. Review it before removing files.' : err instanceof Error ? err.message : 'Could not remove file');
    }
  }

  function replaceSavedViews(views: SavedView[]) {
    viewRevision++;
    const next = dedupeById(views);
    if (sameFeedData(savedViews, next)) return;
    savedViews = next;
    const byId = new Map(next.map((view) => [view.id, view]));
    const fallback: NavTarget = { kind: 'lens', lens: 'everything' };
    navigation.rewrite((entry) => {
      if (entry.activeNav.kind !== 'view') return entry;
      const view = byId.get(entry.activeNav.view.id);
      if (view) return { ...entry, activeNav: { kind: 'view', view } };
      return { ...workspaceState(fallback, 'stream', activeLibraryId), activeNav: fallback, quickFind: entry.quickFind, scrollTop: 0, focusedItemId: null };
    });
    if (activeNav.kind !== 'view') return;
    const previous = activeNav.view;
    const view = byId.get(previous.id);
    if (!view) {
      void restoreNavigation({ ...navigation.current, quickFind: captureNavigation().quickFind });
      return;
    }
    activeNav = { kind: 'view', view };
    if (view.query !== previous.query) void loadFeed(activeNav);
  }

  function workspaceToSave(): WorkspaceState {
    return { ...currentWorkspace, library: viewMode === 'list' ? browseRef?.libraryHistory?.() : undefined };
  }

  async function handlePinView(name: string, query: string, view_state: SavedViewState) {
    const library = activeLibraryId;
    const created = await createSavedView({ name, query, view_state });
    if (library === activeLibraryId) replaceSavedViews([...savedViews.filter(v => v.id !== created.id), created]);
    return view_state.files_filter && !created.view_state?.files_filter
      ? 'Saved the view without filename filters. Update the hub to keep them.'
      : `Saved view "${name}"`;
  }

  function draftView() {
    viewDraft = draftSavedView(activeNav, headerTitle, typeFilter, filterChip, resolvedDateFilter?.label);
  }

  async function saveFilter(e: SubmitEvent) {
    e.preventDefault();
    if (savingFilter || !viewDraft?.name.trim() || !viewDraft.query.trim()) return;
    savingFilter = true;
    const unchanged = unchangedForm(e, () => [viewDraft, viewDraft?.name, viewDraft?.query]);
    const revision = connectionRevision;
    const name = viewDraft.name.trim();
    const query = viewDraft.query.trim();
    try {
      const state = savedViewState(workspaceToSave());
      let message;
      try {
        message = await handlePinView(name, query, state);
      } catch (err) {
        if (revision === connectionRevision && err instanceof HttpError && err.status === 400 && state.view_mode === 'semantic') {
          message = await handlePinView(name, query, { ...state, view_mode: 'grid' });
        } else {
          throw err;
        }
      }
      if (revision !== connectionRevision) return;
      showToast(message);
      if (unchanged()) viewDraft = null;
    } catch {
      if (revision === connectionRevision) showToast('Failed to save view');
    } finally {
      savingFilter = false;
    }
  }

  async function handleEditView(view: SavedView, name: string, query: string) {
    const patch = savedViewPatch(view, name, query);
    if (!Object.keys(patch).length) return true;
    const revision = connectionRevision;
    try {
      const updated = await updateSavedView(view.id, patch);
      if (revision !== connectionRevision) return false;
      invalidateFeeds();
      replaceSavedViews(savedViews.map((v) => v.id === updated.id ? updated : v));
      return true;
    } catch {
      showToast('Failed to update view');
      return false;
    }
  }

  async function handleDeleteView(view: SavedView) {
    const revision = connectionRevision;
    const { name, query, icon, view_state, position } = view;
    try {
      await deleteSavedView(view);
      if (revision !== connectionRevision) return;
      replaceSavedViews(savedViews.filter((v) => v.id !== view.id));
      offerUndo(`Deleted view “${name}”`, async () => {
        const restored = await createSavedView({ name, query, icon, view_state, position });
        if (revision === connectionRevision) replaceSavedViews([...savedViews, restored].sort((a, b) => a.position - b.position));
      });
    } catch (err) {
      if (revision !== connectionRevision) return;
      if (err instanceof HttpError && err.status === 409) {
        showToast('This view changed. Review it before deleting.');
        void refreshBootstrap();
      } else showToast('Could not remove this view. Check your hub version.');
    }
  }

  async function applyUiZoom(next: number, showFeedback = true) {
    const clamped = Math.round(Math.max(0.7, Math.min(1.5, next)) * 100) / 100;
    try {
      const actual = await setUiZoom(clamped);
      uiZoom = actual;
      if (showFeedback) {
        showToast(`Zoom ${Math.round(actual * 100)}%`, { durationMs: 1400 });
      }
    } catch {
      uiZoom = clamped;
    }
  }

  async function handleRevealAttachment(att: Attachment) {
    try {
      await revealAttachment(att);
      rememberOpened(activeLibraryId, att.item_id, att.id);
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Failed to open file location');
    }
  }

  async function moveItemIdToChannel(itemId: string, targetSlug: string) {
    const revision = connectionRevision;
    try {
      const existing = items.find((x) => x.id === itemId) ?? pinnedItems.find((x) => x.id === itemId)
        ?? threadReplies.find((x) => x.id === itemId) ?? await fetchItem(itemId);
      if (revision !== connectionRevision || (existing.channel_slug === targetSlug && !existing.thread_id)) return;
      const back = priorLocation(existing);
      const moved = await patchAndRefresh(itemId, { channel_slug: targetSlug, clear_thread: true });
      if (moved) offerUndo(`Moved to ${channelLabel(targetSlug)}`, () => patchAndRefresh(itemId, back, moved.seq ?? 0), 'revision:' + itemId);
    } catch {
      showToast('Move failed');
    }
  }

  async function moveItemIdsToChannel(itemIds: string[], targetSlug: string) {
    if (itemIds.length === 0) return;
    if (itemIds.length === 1) {
      await moveItemIdToChannel(itemIds[0], targetSlug);
      return;
    }
    try {
      const res = await batchItems({
        item_ids: itemIds,
        action: 'move',
        channel_slug: targetSlug,
        clear_thread: true
      });
      showToast(`Moved ${res.affected} ${res.affected === 1 ? 'item' : 'items'} to ${channelLabel(targetSlug)}`);
      for (const id of itemIds) refreshLive(id);
      scheduleTabDumpRefresh();
      arenaViewRef?.refresh();
      await Promise.all([refreshBootstrap(), loadFeed(activeNav, { silent: true })]);
    } catch {
      showToast('Move failed');
    }
  }

  async function moveItemToChannel(target: Item, targetSlug: string) {
    await moveItemIdToChannel(target.id, targetSlug);
  }

  function buildMoveChannelSubmenu(item: Item, label: string): ContextMenuEntry {
    const destinations = channels.filter(
      (c) => c.slug !== item.channel_slug && c.id !== item.channel_id
    );
    return {
      kind: 'submenu',
      id: 'move-channel',
      label,
      icon: 'arrow-right',
      items: destinations.map((ch) => ({
        kind: 'action' as const,
        id: `move-${ch.id}`,
        label: channelLabel(ch.slug, false),
        icon: ch.kind === 'scratchpad' ? 'inbox' : 'hash',
        onSelect: () => moveItemToChannel(item, ch.slug)
      }))
    };
  }

  async function keepOnShelf(item: Item, att?: Attachment, notify: (message: string) => void = showToast) {
    try {
      const store = shelf;
      const { added } = await store.add([shelfEntry(item, att)]);
      if (store === shelf) notify(addedMessage(added, 1));
    } catch (err) {
      notify(err instanceof Error ? err.message : 'Could not add to shelf');
    }
  }

  async function keepItemsOnShelf(clusterItems: Item[]) {
    if (!clusterItems.length) return;
    try {
      const store = shelf;
      const entries = clusterItems.map((item) => shelfEntry(item));
      const { added } = await store.add(entries);
      if (store === shelf) showToast(addedMessage(added, entries.length));
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Could not add cluster to shelf');
    }
  }

  async function keepSelectionOnShelf() {
    await keepEntriesOnShelf(selectedEntries);
  }

  async function keepEntriesOnShelf(entries: ShelfTarget[]) {
    const store = shelf;
    const selection = selectedEntries;
    const sources = [...items, ...semanticItems, ...threadReplies, ...pinnedItems, ...selectedPosts, activeReplyParent, inspectedItem];
    const owners = new Map(sources.filter((it): it is Item => !!it).map(it => [it.id, it]));
    try {
      const missing = [...new Set(entries.map(entry => entry.item_id))].filter(id => !owners.has(id));
      for (const it of await Promise.all(missing.map(id => fetchItem(id)))) owners.set(it.id, it);
      if (store !== shelf) return;
      const { added } = await store.add(entries.map(({ item_id, attachment_id }) => {
        const item = owners.get(item_id)!;
        const file = item.attachments?.find(att => att.id === attachment_id);
        if (attachment_id && !file) throw new Error('This file is no longer available.');
        return shelfEntry(item, file);
      }));
      if (store !== shelf) return;
      if (selection === selectedEntries && entries.length === selection.length &&
          entries.every((entry, i) => entry.item_id === selection[i].item_id && entry.attachment_id === selection[i].attachment_id)) clearSelection();
      showToast(addedMessage(added, entries.length));
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Could not keep selection');
    }
  }

  const selectionSource = $derived<WorkspaceSource>({ kind: 'selection', entries: selectedEntries, threadId: activeThread?.id });
  const threadTargets = $derived.by(() => {
    const targets: Destination[] = [];
    if (!selectedEntries.length) return targets;
    if (activeReplyParent) {
      const drawer: Destination = {
        kind: 'drawer', channelId: activeReplyParent.channel_id, parentId: activeReplyParent.id,
        threadId: activeReplyThreadId ?? undefined, label: 'Open thread'
      };
      if (dropAction(selectionSource, drawer)) targets.push(drawer);
    }
    for (const channel of channels) {
      for (const thread of channel.threads ?? []) {
        if (thread.archived || thread.id === activeThread?.id || thread.parent_item_id) continue;
        targets.push({ kind: 'thread', channelId: channel.id, threadId: thread.id, label: thread.title });
      }
    }
    return targets;
  });

  function showThreadTargets(button: HTMLButtonElement) {
    const source = selectionSource;
    openButtonMenu(button, threadTargets.map(target => ({
      kind: 'action', id: target.kind === 'thread' ? target.threadId : 'drawer', icon: 'reply',
      label: target.kind === 'thread'
        ? channelLabel(channels.find(ch => ch.id === target.channelId)) + ' / ' + target.label : target.label,
      onSelect: () => dropInWorkspace(source, target)
    })));
  }

  async function dropInWorkspace(source: WorkspaceSource, target: Destination) {
    const { entries } = source;
    if (target.kind === 'shelf') return keepEntriesOnShelf(entries);
    if (target.kind === 'channel' && source.kind === 'posts') {
      return moveItemIdsToChannel(entries.map(entry => entry.item_id), target.slug);
    }
    const revision = connectionRevision;
    const current = () => revision === connectionRevision && channelsAreCurrent();
    if (!current()) return;
    const { channelId, label } = target;
    let threadId = target.kind === 'thread' ? target.threadId : undefined;
    function added(copies: Item[]) {
      if (!current()) return;
      for (const copy of copies) receiveCopy(copy);
      refreshLive(null);
      if (target.kind === 'drawer') refreshLive(target.parentId);
      const removal = conditionalDelete(copies);
      const ids = removal.item_ids;
      offerUndo('Added ' + ids.length + (ids.length === 1 ? ' item to ' : ' items to ') + label, async () => {
        if (!current()) return;
        const { resolution: { removeItemIds } } = await trashSync.trackDelete(
          itemDeleteTargets(copies, removal.expected_seqs), () => batchItems(removal), r => ({ versions: r.deletion_versions })
        );
        if (!current()) return;
        if (removeItemIds.length) handleItemsRemoved(removeItemIds);
        if (target.kind === 'drawer') refreshLive(target.parentId);
        refreshLive(null);
      }, 'revision:' + ids.join(','));
    }
    try {
      if (target.kind === 'drawer') {
        const parent = activeReplyParent;
        if (!parent || parent.id !== target.parentId) return;
        threadId = activeReplyThreadId ?? (await createThread(channelId, {
          title: (parent.body || 'Reply thread').slice(0, 48), parent_item_id: parent.id
        })).id;
        if (!current()) return;
        if (!threadId) throw new Error('Missing thread confirmation.');
        if (activeReplyParent?.id === parent.id) activeReplyThreadId = threadId;
      }
      const copies = await copyItems(channelId, entries, threadId);
      added(copies);
    } catch (err) {
      if (!current()) return;
      if (err instanceof HttpError && (err.status === 405 || (err.status === 404 && !err.data)) &&
          (target.kind !== 'drawer' || threadId)) {
        showToast('Update your hub to add individual posts, or save one collection.', {
          actionLabel: 'Save collection', durationMs: 8000,
          onAction: async () => {
            if (!current()) return;
            try { added([await postShelfReference(channelId, '', entries, threadId)]); }
            catch { showToast('Could not save the collection'); }
          }
        });
      } else showToast(err instanceof Error ? err.message : 'Could not add items');
    }
  }

  async function sendClipboard(item: Item, att?: Attachment) {
    const library = activeLibraryId;
    try {
      const selected = item.attachments?.filter((file) => selectedIds.has(file.id)).map((file) => file.id);
      await sendToClipboard(item.id, att?.id ?? (selected?.length ? selected : undefined));
      if (!att && selected?.length) recordTargets('copy', selected.map(attachmentId => ({ id: item.id, attachmentId })), library);
      else recordUsage('copy', item.id, att?.id, library);
      showToast('Sent to your devices');
    } catch (error) {
      showToast(error instanceof Error ? error.message : 'Could not send to your devices');
    }
  }

  async function archiveItem(item: Item) {
    const library = activeLibraryId;
    try {
      const archive = channels.find((ch) => ch.slug === 'archive') ?? await createChannel({ name: 'archive' });
      if (activeLibraryId !== library) return;
      if (archive.default_ttl_sec || archive.kind === 'scratchpad') {
        showToast('Choose a permanent channel. #archive is temporary.');
        return;
      }
      await moveItemIdToChannel(item.id, archive.slug);
    } catch { showToast('Could not archive item'); }
  }

  function addItemActions(
    entries: ContextMenuEntry[], item: Item, editTags?: () => void, att?: Attachment,
    opts?: { inSemanticGrid?: boolean }
  ) {
    if (item._queued) return;
    entries.push({
      kind: 'action', id: 'inspect', label: 'Inspect', icon: 'info', shortcut: 'I',
      onSelect: () => openInspector(item, att?.id)
    });
    if (item.metadata?.kind !== 'tab_dump') {
      const tagFile = att && (item.attachments?.length ?? 0) > 1;
      entries.push({
        kind: 'action', id: 'edit-note', label: 'Edit note', icon: 'file-text',
        onSelect: () => openInspector(item, att?.id, 'note')
      }, {
        kind: 'action', id: 'edit-tags', label: tagFile ? 'Tag this file' : item.tags?.length ? 'Edit tags' : 'Add tag', icon: 'tag',
        onSelect: tagFile ? () => openInspector(item, att.id, 'tag') : editTags ?? (() => openInspector(item, null, 'tag'))
      }, {
        kind: 'action', id: 'thread', label: 'Reply', icon: 'reply',
        onSelect: () => openReplyThread(item)
      });
    }
    if (!opts?.inSemanticGrid) {
      entries.push({
        kind: 'action', id: 'around-time', label: 'Saved around this time', icon: 'clock',
        onSelect: () => openAroundTime(item)
      });
    }
    entries.push({ kind: 'divider' }, {
      kind: 'action', id: 'share', label: att ? fileActionLabels(att.kind, inTauri).share : 'Share…', icon: 'share',
      onSelect: () => att ? shareFiles([att]) : sharePost(item)
    }, {
      kind: 'action', id: 'shelf', label: 'Add to Shelf', icon: 'layers',
      onSelect: () => keepOnShelf(item, att)
    }, {
      kind: 'action', id: 'clipboard-handoff', label: "Send to other devices' clipboard", icon: 'monitor',
      onSelect: () => sendClipboard(item, att)
    });
  }

  function addFilingActions(entries: ContextMenuEntry[], item: Item, att?: Attachment) {
    const labels = postActionLabels(item.attachments?.length ?? 0, item.pinned);
    entries.push({ kind: 'divider' }, {
      kind: 'action', id: 'pin', label: labels.pin,
      icon: item.pinned ? 'pin-filled' : 'pin', onSelect: () => handleTogglePin(item)
    }, buildMoveChannelSubmenu(item, labels.move));
    if (item.channel_slug !== 'archive') {
      entries.push({ kind: 'action', id: 'archive', label: labels.archive, icon: 'archive', onSelect: () => archiveItem(item) });
    }
    entries.push({ kind: 'divider' });
    if (att) entries.push({
      kind: 'action', id: 'remove-file', label: fileActionLabels(att.kind, inTauri).remove,
      icon: 'trash', danger: true, onSelect: () => removeAttachment(att, item)
    }, { kind: 'divider' });
    entries.push({
      kind: 'action', id: 'delete', label: labels.delete, icon: 'trash', danger: true,
      onSelect: () => deletePost(item)
    });
  }

  async function saveFilename(id: string, name: string, itemId: string) {
    const updated = await itemWrites.save(itemId, renameAttachment(id, name));
    if (!updated) return;
    recentRevision++;
    scheduleSemanticRefresh();
  }

  function blockSelection(item: Item): ContextMenuAction | undefined {
    const view = arenaViewRef;
    if (!view?.visibleBlocks().some(block => block.id === item.id)) return;
    return {
      kind: 'action', id: 'select', label: view.isSelected(item.id) ? 'Deselect' : 'Select', icon: 'check',
      onSelect: () => view.toggle(item.id)
    };
  }

  function openAttachmentContextMenu(
    e: MouseEvent,
    att: Attachment,
    item: Item,
    triggerEditTags?: () => void,
    opts?: { inSemanticGrid?: boolean }
  ) {
    const tauriActive = isTauri();
    const entries: ContextMenuEntry[] = [];

    if (opts?.inSemanticGrid && !item._queued) {
      entries.push({
        kind: 'action',
        id: 'jump-to-post',
        label: 'Jump to post',
        icon: 'arrow-right',
        shortcut: 'J',
        onSelect: () => { void jumpToResult(item); }
      });
    }

    if (att.kind === 'image' || att.kind === 'video') {
      entries.push({
        kind: 'action',
        id: 'preview',
        label: 'Open preview', shortcut: 'Space',
        icon: att.kind === 'video' ? 'video' : 'image',
        onSelect: () => {
          openLightbox(att, item);
        }
      });
    }
    if (att.kind === 'image' && !item._queued) {
      entries.push(moreLikeThisAction(() => openQuickFind(null, '', att)));
    }
    if (!item._queued) entries.push(renameFileAction(e, () => renameTarget = att));
    addItemActions(entries, item, triggerEditTags, att, opts);
    entries.push({ kind: 'divider' });
    if (!att.source_offline) entries.push(copyFileAction(item, att));
    if (tauriActive && att.kind === 'image' && !att.source_offline) {
      entries.push({
        kind: 'action',
        id: 'float',
        label: 'Float Window',
        icon: 'pip',
        onSelect: () => handleFloatImages([att])
      });
    }
    if (tauriActive && !att.source_offline) {
      if (!item._queued) {
        const { defaultApp, submenu } = openWithActions(att, showToast);
        entries.push(defaultApp, submenu);
      }
      entries.push({
        kind: 'action',
        id: 'reveal',
        label: fileManagerRevealLabel(),
        alt: fileAlternate(item, att, 'path'),
        icon: 'folder-open',
        onSelect: () => handleRevealAttachment(att)
      });
    }
    if (!att.source_offline) {
      entries.push({
        kind: 'action',
        id: 'download',
        label: 'Download to this device',
        alt: fileAlternate(item, att, 'download'),
        icon: 'download',
        onSelect: () => handleDownloadSingleAttachment(att)
      });
    }
    const pin = itemHubPin(item, att);
    if (pin) entries.push(pin.entry);
    entries.push(blockSelection(item) ?? {
      kind: 'action', id: 'select', label: selectedIds.has(att.id) ? 'Deselect' : 'Select', icon: 'check',
      onSelect: () => toggleSelectAttachment(att)
    });
    addFilingActions(entries, item, att);
    openContextMenu(e, entries);
  }

  function openItemContextMenu(
    e: MouseEvent,
    item: Item,
    triggerEditTags?: () => void,
    opts?: { inSemanticGrid?: boolean }
  ) {
    const tauriActive = isTauri();
    const selected = selectedAttachments.filter((file) => file.item_id === item.id);
    if (selected.length === 1) return openAttachmentContextMenu(e, selected[0], item, triggerEditTags, opts);
    const isTabDump = item.metadata?.kind === 'tab_dump';
    const collection = arenaCollections(item)[0];
    const firstLink = item.links?.[0] ?? null;
    const firstAtt = item.attachments?.length === 1 ? item.attachments[0] : null;
    const text = copyableText(item.body, firstLink ?? undefined);
    const entries: ContextMenuEntry[] = [];

    if (opts?.inSemanticGrid && !item._queued) {
      entries.push({
        kind: 'action',
        id: 'jump-to-post',
        label: 'Jump to post',
        icon: 'arrow-right',
        shortcut: 'J',
        onSelect: () => { void jumpToResult(item); }
      });
    }

    const visual = matchedAttachments(item).find((file) => file.kind === 'image' || file.kind === 'video');
    if (visual) entries.push({
      kind: 'action', id: 'preview', label: 'Open preview', icon: visual.kind === 'image' ? 'image' : 'video', shortcut: 'Space',
      onSelect: () => openLightbox(visual, item)
    });

    if (collection) {
      entries.push({
        kind: 'action', id: 'open-arena', label: 'Open Are.na Collection', icon: 'arena',
        onSelect: () => openArena(item, collection)
      });
    }
    if (hasArenaLink(item) && !isDownloadInFlight(activeDownloads[item.id])) {
      entries.push({
        kind: 'action', id: 'archive-arena', label: collection ? 'Retry Are.na Archive' : 'Archive Are.na Link',
        icon: 'download', onSelect: () => handleRetryItemMedia(item)
      });
    }
    if (isTabDump) {
      entries.push({
        kind: 'action',
        id: 'open-dump',
        label: 'Open Tab Dump',
        icon: 'app-window',
        onSelect: () => openTabDump(item.id)
      });
      entries.push(...tabDumpActions(item.id, showToast));
    } else {
      if (firstLink) {
        const linkUrl = firstLink.canonical_url || firstLink.url;
        entries.push({
          kind: 'action',
          id: 'open-link',
          label: 'Open Link in Browser',
          alt: { label: 'Copy Link URL', icon: 'link', onSelect: (e) => copyValue(e, linkUrl, item) },
          icon: 'external-link',
          onSelect: () => {
            openExternalUrl(linkUrl).catch(() => {});
          }
        });
        entries.push({
          kind: 'action',
          id: 'copy-url',
          label: 'Copy URL',
          icon: 'link',
          onSelect: (e) => copyValue(e, linkUrl, item)
        });
        if (articleSource(firstLink)) {
          entries.push({
            kind: 'action',
            id: 'open-reader',
            label: 'Open reader', shortcut: visual ? undefined : 'Space',
            icon: 'book-open',
            onSelect: () => {
              openReader(firstLink);
            }
          });
        }
      }
      const redundantLinkText =
        opts?.inSemanticGrid &&
        firstLink &&
        text &&
        (text.trim() === (firstLink.canonical_url || firstLink.url).trim() || text.trim() === firstLink.url.trim());
      if (text && !redundantLinkText) {
        entries.push({
          kind: 'action',
          id: 'copy-text',
          label: 'Copy Text',
          icon: 'copy',
          onSelect: (e) => copyValue(e, text, item)
        });
      }
      if (firstAtt && !firstAtt.source_offline) entries.push(copyFileAction(item, firstAtt));
      if (firstAtt && tauriActive && !firstAtt.source_offline) {
        if (!item._queued) {
          const { defaultApp, submenu } = openWithActions(firstAtt, showToast);
          entries.push(defaultApp, submenu);
        }
        entries.push({
          kind: 'action',
          id: 'reveal',
          label: fileManagerRevealLabel(),
          alt: fileAlternate(item, firstAtt, 'path'),
          icon: 'folder-open',
          onSelect: () => handleRevealAttachment(firstAtt)
        });
      }
      if (firstAtt && !firstAtt.source_offline) {
        entries.push({
          kind: 'action',
          id: 'download',
          label: 'Download to this device',
          alt: fileAlternate(item, firstAtt, 'download'),
          icon: 'download',
          onSelect: () => handleDownloadSingleAttachment(firstAtt)
        });
      }
    }

    entries.push({ kind: 'divider' });

    if (firstAtt && !item._queued) entries.push(renameFileAction(e, () => renameTarget = firstAtt));
    addItemActions(entries, item, triggerEditTags, undefined, opts);
    const pin = !isTabDump && itemHubPin(item);
    if (pin) entries.push(pin.entry);
    const block = blockSelection(item);
    if (block) entries.push(block);
    else if (firstAtt) {
      const isSel = selectedIds.has(firstAtt.id);
      entries.push({
        kind: 'action',
        id: 'select',
        label: isSel ? 'Deselect' : 'Select',
        icon: 'check',
        onSelect: () => toggleSelectAttachment(firstAtt)
      });
    } else if (!item._queued && item.attachments?.length && !isTabDump) {
      const files = matchedAttachments(item);
      const all = files.every(file => selectedIds.has(file.id));
      entries.push({
        kind: 'action', id: 'select-files', label: all ? 'Deselect files' : 'Select files', icon: 'check',
        onSelect: () => selectFiles(selectVisible(selectedAttachments, files, all), selectedPosts)
      });
    }

    addFilingActions(entries, item);
    openContextMenu(e, entries);
  }

  function channelActions(ch: Channel, startRename: () => void): ContextMenuEntry[] {
    const entries: ContextMenuEntry[] = [];
    if (isTauriMacOS()) {
      entries.push({
        kind: 'action',
        id: 'dump-here',
        label: 'Dump Browser Tabs Here',
        icon: 'app-window',
        onSelect: () => {
          tabDumpModalChannelId = ch.id;
          tabDumpModalOpen = true;
        }
      });
    }
    if (ch.kind !== 'scratchpad' && ch.slug !== '_') {
      entries.push({
        kind: 'action',
        id: 'rename',
        label: 'Rename Channel',
        icon: 'file-text',
        onSelect: () => startRename()
      });
      entries.push({ kind: 'action', id: 'local-folder', label: 'Local folder…', icon: 'folder-open',
        onSelect: () => { folderChannel = ch; } });
    }
    const pin = hubPinControl(pinHost, offlinePins, ch, changeOfflinePin);
    if (pin) entries.push(pin.entry);
    entries.push({
      kind: 'action',
      id: 'copy-name',
      label: 'Copy Channel Name',
      icon: 'copy',
      onSelect: (e) => copyValue(e, `#${ch.slug}`)
    });
    if (ch.slug !== '_' && ch.slug !== 'general' && ch.kind !== 'scratchpad') {
      entries.push({ kind: 'divider' });
      entries.push({
        kind: 'action',
        id: 'delete-channel',
        label: 'Delete Channel',
        icon: 'trash',
        danger: true,
        onSelect: () => {
          pendingDeleteChannel = ch;
        }
      });
    }
    return entries;
  }

  function replaceChannels(
    next: Channel[],
    opts?: { invalidSlugs?: Iterable<string>; syncCaches?: boolean; bootstrap?: boolean }
  ) {
    const index = channelIndex(next, channels, channelRedirects);
    const prevNav = activeNav;
    const nav = index.nav(activeNav);
    const missing = nav.kind === 'channel' && !next.some(c => c.slug === nav.slug);
    composerDrafts.replaceChannels({
      libraryId: activeLibraryId, previous: channels, next, channels: index, nav, current: capture,
      ready: channelsReady || !!opts?.bootstrap
    });
    if ((openingDefault || missing) && !homeChannelId && activeLibraryId) {
      composerDrafts.channelDraft(activeLibraryId, activeNav, permanentDestination(next));
    }
    channels = next;
    activeNav = openingDefault || missing ? defaultNavigation(next) : nav;
    if (openingDefault) {
      openingDefault = false;
      navigation.rewrite(state => ({ ...state, activeNav }));
    } else if (missing) {
      items = [];
      navigation.rewrite(state => state.activeNav.kind === 'channel' && state.activeNav.slug === nav.slug
        ? { ...state, activeNav } : state);
    }
    const dropSlugSet = new Set<string>();
    for (const s of opts?.invalidSlugs ?? []) if (s) dropSlugSet.add(s.toLowerCase());
    if (!index.hasRemaps && !dropSlugSet.size) return;

    const mappedViews = savedViews.map((view) => {
      const q = index.query(view.query);
      return q === view.query ? view : { ...view, query: q };
    });
    if (mappedViews.some((v, i) => v !== savedViews[i])) replaceSavedViews(mappedViews);

    rulesSync.remapChannels(index.renamed);

    const remapScope = (scope: string | null) =>
      scope ? index.renamed.get(scope) ?? index.renamed.get(scope.toLowerCase()) ?? scope : scope;
    const renameSearch = (state?: QuickFindState) => {
      if (!state) return state;
      const nextQuery = index.query(state.query);
      const nextScope = remapScope(state.scope);
      return nextQuery === state.query && nextScope === state.scope
        ? state
        : { ...state, query: nextQuery, scope: nextScope };
    };
    if (quickFind) {
      const currentQf = quickFindRef?.snapshot() ?? quickFind;
      const nextQf = renameSearch(currentQf);
      if (nextQf !== currentQf) quickFind = nextQf;
    }
    navigation.rewrite((state) => {
      const nextNav = index.nav(state.activeNav);
      const nextQf = renameSearch(state.quickFind);
      const destId = state.tabDumpView?.destinationId;
      const nextDestId = destId ? index.resolveId(destId) : destId;
      if (nextNav === state.activeNav && nextQf === state.quickFind && nextDestId === destId) return state;
      return {
        ...state,
        activeNav: nextNav,
        quickFind: nextQf,
        ...(state.tabDumpView && nextDestId !== destId
          ? { tabDumpView: { ...state.tabDumpView, destinationId: nextDestId! } }
          : {})
      };
    });
    if (pendingDeleteChannel) pendingDeleteChannel = next.find((ch) => ch.id === pendingDeleteChannel?.id) ?? null;
    if (folderChannel) folderChannel = next.find(ch => ch.id === folderChannel?.id) ?? null;
    if (pendingMoves.length) {
      const liveIds = new Set(next.map((c) => c.id));
      const kept = pendingMoves.filter((m) => liveIds.has(m.channel_id) && (!m.before_id || liveIds.has(m.before_id)));
      if (kept.length !== pendingMoves.length) pendingMoves = kept;
    }

    const remapList = (rows: Item[]) => {
      const mapped = rows.map(index.item);
      return mapped.some((row, i) => row !== rows[i]) ? mapped : rows;
    };
    items = remapList(items);
    pinnedItems = remapList(pinnedItems);
    threadReplies = remapList(threadReplies);
    selectedPosts = remapList(selectedPosts);
    if (activeReplyParent) activeReplyParent = index.item(activeReplyParent);
    if (inspectedTarget) {
      const mapped = index.item(inspectedTarget.item);
      if (mapped !== inspectedTarget.item) inspectedTarget = { ...inspectedTarget, item: mapped };
    }
    if (lightboxEntry) {
      const mapped = index.item(lightboxEntry.item);
      if (mapped !== lightboxEntry.item) lightboxEntry = { ...lightboxEntry, item: mapped };
    }
    if (aroundAnchor) aroundAnchor = index.item(aroundAnchor);
    if (activeArena) {
      const mappedParent = index.item(activeArena.parent);
      if (mappedParent !== activeArena.parent) activeArena = { ...activeArena, parent: mappedParent };
    }
    if (firstDrop) firstDrop = index.item(firstDrop);
    if (trashEntries?.length) {
      const mappedTrash = trashEntries.map((entry) => {
        const target = index.resolve(entry.channel_id, entry.channel_slug);
        if (!target || (target.id === entry.channel_id && target.slug === entry.channel_slug)) return entry;
        return { ...entry, channel_id: target.id, channel_slug: target.slug };
      });
      if (mappedTrash.some((e, i) => e !== trashEntries![i])) trashEntries = mappedTrash;
    }
    if (freshDeviceSaves.length) {
      const mappedFresh = freshDeviceSaves.map((save) => {
        const nextId = index.resolveId(save.channel_id);
        return nextId === save.channel_id ? save : { ...save, channel_id: nextId };
      });
      if (mappedFresh.some((s, i) => s !== freshDeviceSaves[i])) freshDeviceSaves = mappedFresh;
    }
    if (agentStatus) {
      const nextId = index.resolveId(agentStatus.channel_id);
      if (nextId !== agentStatus.channel_id) agentStatus = { ...agentStatus, channel_id: nextId };
    }
    if (tabDumpModalChannelId) {
      const nextId = index.resolveId(tabDumpModalChannelId);
      if (nextId !== tabDumpModalChannelId) tabDumpModalChannelId = nextId;
    }
    if (semanticData) {
      let changed = false;
      const cells = semanticData.cells.map((cell) => {
        const mapped = index.item(cell.item);
        if (mapped === cell.item) return cell;
        changed = true;
        return { ...cell, item: mapped };
      });
      if (changed) semanticData = { ...semanticData, cells };
    }
    incoming?.remapChannels(index);
    audioEngine.syncChannels(index);

    const mappedDrops = offlineDrops.map(index.drop);
    if (mappedDrops.some((d, i) => d !== offlineDrops[i])) {
      offlineDrops = mappedDrops;
      syncOptimisticQueuedItems(mappedDrops);
    }

    if (activeLibraryId) {
      composerDrafts.mergeChannels(activeLibraryId, index);

      try {
        const favKey = sidebarStorageKey(activeLibraryId);
        const migratedFavs = remapSidebarFavorites(localStorage.getItem(favKey), index.resolveId);
        if (migratedFavs !== null) {
          localStorage.setItem(favKey, migratedFavs);
          sidebarRef?.reloadPrefs();
        }
      } catch {}
      remapRecentChannels(activeLibraryId, index.resolveId);
      try {
        const modeKey = viewModeStorageKey(activeLibraryId);
        const migratedModes = remapSavedViewModes(localStorage.getItem(modeKey), index.renamed);
        if (migratedModes !== null) localStorage.setItem(modeKey, migratedModes);
      } catch {}
      remapRecentSearches(activeLibraryId, index.query);

      if (opts?.syncCaches || dropSlugSet.size || index.renamed.size) {
        void shelf.syncChannels(index).catch(() => showToast('Could not update shelf'));
        void remapCachedChannels(activeLibraryId, index, dropSlugSet.size ? dropSlugSet : undefined);
      }
      if (dropSlugSet.size || (liveChannelId && index.remappedIds.has(liveChannelId))) {
        clearLocalCache(getEffectiveHubUrl(), activeLibraryId);
      }
    }

    const feedSlugDropped = (key: string) => {
      if (!dropSlugSet.size) return false;
      const m = key.match(/^ch:([^:]+):/);
      return Boolean(m && dropSlugSet.has(m[1].toLowerCase()));
    };
    const cachedFeeds = [...recentFeeds];
    recentFeeds.clear();
    for (const [key, rows] of cachedFeeds) {
      if (feedSlugDropped(key)) continue;
      rememberFeed(index.feedKey(key), rows?.map(index.item) ?? null);
    }
    if (savedAfterReconnect) {
      savedAfterReconnect = new Set(
        [...savedAfterReconnect].filter((k) => !feedSlugDropped(k)).map(index.feedKey)
      );
    }
    const navSlugChanged = prevNav.kind === 'channel' && activeNav.kind === 'channel' && prevNav.slug !== activeNav.slug;
    if (pendingFeedChanges || navSlugChanged) void loadFeed(activeNav, { silent: !navSlugChanged });
  }

  async function applyChannelMerged(
    merged: ChannelMergedEvent,
    opts?: { seq?: number; fromLocalAction?: boolean; navigate?: boolean }
  ) {
    if (!merged?.target_channel?.id) return;
    const seq = opts?.seq ?? 0;
    const hasRemovedLocally = (merged.removed_channel_ids ?? []).some((id) =>
      channels.some((ch) => ch.id === id)
    );
    if (seq && seq <= lastMergedSeq && !opts?.fromLocalAction && !hasRemovedLocally) {
      return;
    }
    if (seq) lastMergedSeq = Math.max(lastMergedSeq, seq);

    const target = merged.target_channel;
    const sourceSlugs = new Set<string>();
    for (const s of merged.source_slugs ?? []) if (s) sourceSlugs.add(s.toLowerCase());
    for (const s of merged.removed_channel_slugs ?? []) if (s) sourceSlugs.add(s.toLowerCase());
    for (const src of merged.merged_channels ?? []) if (src.slug) sourceSlugs.add(src.slug.toLowerCase());
    const invalidSlugs = new Set<string>([...sourceSlugs, target.slug.toLowerCase()]);

    const wasOnAffectedChannel =
      activeNav.kind === 'channel' &&
      (sourceSlugs.has(activeNav.slug.toLowerCase()) || activeNav.slug.toLowerCase() === target.slug.toLowerCase());
    const wasOnAffectedView =
      activeNav.kind === 'view' &&
      channelIndex(applyChannelMerge(channels, merged), channels, mergeChannelRedirects(channelRedirects, merged))
        .query(activeNav.view.query) !== activeNav.view.query;

    channelRedirects = mergeChannelRedirects(channelRedirects, merged);
    const nextChannels = applyChannelMerge(channels, merged);
    channelRevision++;
    replaceChannels(nextChannels, { invalidSlugs, syncCaches: true });
    sidebarRef?.clearChannelSelection();
    sidebarRef?.closeSymbolMenu();
    closeContextMenu();
    invalidateFeeds();
    scheduleSemanticRefresh();
    recentRevision++;
    scheduleTrashRefresh();
    void refreshOfflinePins();
    if (activeTabDumpId) scheduleTabDumpRefresh();

    if (opts?.navigate) {
      const targetNav: NavTarget =
        activeNav.kind === 'channel' && activeNav.slug === target.slug
          ? activeNav
          : { kind: 'channel', slug: target.slug };
      if (activeNav.kind !== 'channel' || activeNav.slug !== target.slug) {
        await selectAndFocusComposer(targetNav);
      } else {
        await loadFeed(activeNav);
      }
    } else if (wasOnAffectedChannel || wasOnAffectedView) {
      await loadFeed(activeNav, { silent: false });
    }
    if (pinnedDrawerOpen && (wasOnAffectedChannel || opts?.navigate)) {
      void loadPinnedForActiveChannel({ silent: true });
    }
    void refreshBootstrap();
  }

  function applyReorder(ev: WSEvent) {
    if (ev.seq <= channelOrderSeq || !ev.payload?.channel_id) return;
    channelOrderSeq = ev.seq;
    channelRevision++;
    replaceChannels(applyChannelMove(channels, ev.payload));
    refreshLive(null);
  }

  async function handleReorder(move: ChannelMove) {
    if (!channelsAreCurrent()) return showToast('Reconnect to your library before moving channels.');
    pendingMoves = [...pendingMoves, move];
    if (pendingMoves.length > 1) return;
    // Serialize key repeats while projecting all pending moves over live changes.
    while (pendingMoves.length) {
      const next = pendingMoves[0];
      try {
        const event = await reorderChannels(next);
        if (pendingMoves[0] !== next) return;
        applyReorder(event);
        pendingMoves = pendingMoves.slice(1);
      } catch {
        if (pendingMoves[0] !== next) return;
        pendingMoves = [];
        showToast('Could not save the channel order. Try again.');
        refreshLive(null);
      }
    }
  }

  function applyChannelUpdate(updated: ChannelUpdate) {
    if (updated.old_slug && updated.old_slug !== updated.slug) {
      try {
        const key = viewModeStorageKey(activeLibraryId);
        const migrated = renameSavedViewMode(localStorage.getItem(key), updated.old_slug, updated.slug);
        if (migrated !== null) localStorage.setItem(key, migrated);
      } catch {}
    }
    const next = mergeChannel(channels, updated);
    if (next !== channels) {
      channelRevision++;
      replaceChannels(next);
    } else if (channels.some((c) => c.id === updated.id && c.slug === updated.slug)) return;
    refreshLive(null);
  }

  const styleEditSeq = new Map<string, number>();
  const pendingStyleEdits = new Map<string, number>();

  async function handleUpdateChannelStyle(ch: Channel, patch: { icon?: string; tint?: string }) {
    const key = `ch:${ch.id}`;
    const seq = (styleEditSeq.get(key) ?? 0) + 1;
    styleEditSeq.set(key, seq);
    pendingStyleEdits.set(key, (pendingStyleEdits.get(key) ?? 0) + 1);
    const optimistic: Channel = { ...ch, ...patch };
    channelRevision++;
    replaceChannels(channels.map((c) => (c.id === ch.id ? optimistic : c)));
    try {
      const updated = await updateChannel(ch.id, patch);
      if (styleEditSeq.get(key) === seq) applyChannelUpdate(updated);
    } catch (err) {
      if (styleEditSeq.get(key) === seq) {
        showToast(err instanceof Error ? err.message : 'Could not update channel style');
        void refreshBootstrap();
      }
    } finally {
      const next = (pendingStyleEdits.get(key) ?? 1) - 1;
      if (next <= 0) pendingStyleEdits.delete(key);
      else pendingStyleEdits.set(key, next);
    }
  }

  async function handleUpdateCategoryStyle(cat: Category, patch: { icon?: string; tint?: string }) {
    const key = `cat:${cat.id}`;
    const seq = (styleEditSeq.get(key) ?? 0) + 1;
    styleEditSeq.set(key, seq);
    pendingStyleEdits.set(key, (pendingStyleEdits.get(key) ?? 0) + 1);
    categories = categories.map((c) => (c.id === cat.id ? { ...c, ...patch } : c));
    try {
      const res = await updateCategory(cat.id, patch);
      if (styleEditSeq.get(key) === seq) {
        if (res && typeof res === 'object' && 'id' in res && typeof res.id === 'string') {
          categories = categories.map((c) => (c.id === res.id ? (res as Category) : c));
        }
        refreshLive(null);
      }
    } catch (err) {
      if (styleEditSeq.get(key) === seq) {
        showToast(err instanceof Error ? err.message : 'Could not update category style');
        void refreshBootstrap();
      }
    } finally {
      const next = (pendingStyleEdits.get(key) ?? 1) - 1;
      if (next <= 0) pendingStyleEdits.delete(key);
      else pendingStyleEdits.set(key, next);
    }
  }

  async function handleDeleteCategory(cat: Category) {
    try {
      await deleteCategory(cat.id);
      await refreshBootstrap();
      showToast(`Deleted category ${cat.name}`);
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Could not delete category');
    }
  }

  async function handleRenameChannel(ch: Channel, newName: string) {
    try {
      const updated = await updateChannel(ch.id, { name: newName });
      applyChannelUpdate(updated);
      showToast(`Renamed to ${channelLabel(channels.find((c) => c.id === ch.id) ?? updated)}`);
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Rename failed');
    }
  }

  async function confirmDeleteChannel() {
    const ch = pendingDeleteChannel;
    if (!ch || deletingChannel) return;
    deletingChannel = true;
    try {
      await deleteChannel(ch.id);
      pendingDeleteChannel = null;
      if (channels.some(c => c.id === ch.id)) {
        handleContainerRemoved({ type: 'channel.deleted', channel_id: ch.id });
      }
      await refreshBootstrap();
      showToast(`Deleted ${channelLabel(ch)}`);
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Delete channel failed');
    } finally {
      deletingChannel = false;
    }
  }

  function adoptLibraryIdentity(libId?: string | null) {
    const clean = libId?.trim() || null;
    if (!clean) return;
    const prev = activeLibraryId;
    if (prev !== clean) {
      clearDragCache();
      if (prev) {
        quietSession = undefined;
        resetRecovery();
        connectionRevision++;
        renameTarget = null;
        freshDeviceSaves = [];
        latestSeq = 0;
        composerDrafts.reset();
        channels = [];
        channelsReady = false;
        sidebarRef?.closeSymbolMenu();
        channelRedirects = undefined;
        pendingMergeChannels = null;
        folderChannel = null;
        lastMergedSeq = 0;
        activeArena = null;
        cancelLiveRefresh();
        feedRequestSeq++;
        pinnedRequestSeq++;
        repliesRequestSeq++;
        pendingFeedChanges = null;
        recentFeeds.clear();
        items = threadReplies = [];
        setPinnedState(emptyPinnedDrawerState());
        inspectedTarget = activeReplyParent = null;
        activeReplyThreadId = activeTabDumpId = focusedItemId = null;
        pinnedDrawerOpen = false;
        dateTarget = viewDraft = null;
        threadForm = undefined;
        readerLink = lightboxEntry = restoreLoop = null;
        for (const key of Object.keys(downloads)) delete downloads[key];
        offlineDrops = [];
        offlinePins = [];
        offlineCachedBytes = offlineCachedBlobs = 0;
        clearSelection();
        sharing = null;
        quickFind = undefined;
        quickFindImage = null;
        readerMatch = undefined;
        noteMatch = undefined;
        overlayRequest?.abort();
        openingDefault = true;
        activeNav = defaultNavigation(channels);
        applyWorkspace(workspaceState(activeNav, 'stream', clean));
        navigation.reset();
        aroundAnchor = null;
        pairedDevice = firstDrop = null;
        recallId = undefined;
        toast = null;
      }
      activeLibraryId = clean;
      setStoredLibraryId(clean);
      if (prev) themeController.onConnectionChanged();
      void claimLegacyDropsForLibrary(clean).then(() => refreshOfflineDrops());
    }
  }

  async function readOutbox(library = activeLibraryId) {
    return (await listOfflineDrops(library)).map(currentChannels.drop);
  }

  async function refreshOfflineDrops(fromOtherWindow = false) {
    const library = activeLibraryId;
    const drops = await readOutbox(library);
    if (library !== activeLibraryId) return;
    if (fromOtherWindow && !saving) {
      const remaining = new Map(drops.map(drop => [drop.id, drop]));
      for (const old of offlineDrops) {
        const next = remaining.get(old.id);
        if (old.libraryId === library && (next?.channelId !== old.channelId ||
            (old.state === 'editing') !== (next?.state === 'editing'))) {
          transferDrafts.release(old); draftFor.discard(old.id); retireRetryToast([old.id]);
        }
      }
    }
    for (const drop of drops) draftFor.recover(drop);
    offlineDrops = drops;
    syncOptimisticQueuedItems(drops);
  }

  let pinRequestSeq = 0;
  async function refreshOfflinePins() {
    const request = ++pinRequestSeq;
    const revision = connectionRevision;
    try {
      const res = await listOfflinePins();
      if (revision !== connectionRevision || request !== pinRequestSeq) return;
      offlinePins = res.pins ?? [];
      offlineCachedBlobs = res.cached_blobs ?? 0;
      offlineCachedBytes = res.cached_bytes ?? 0;
    } catch {}
  }

  async function refreshStorageMigration() {
    try {
      const res = await getStorageMigration();
      storageMigration = res && res.phase && res.phase !== 'idle' ? res : null;
    } catch {}
  }

  async function refreshLibraryHandoff() {
    try {
      const res = await getLibraryHandoffStatus();
      liveHandoff = res && res.phase && res.phase !== 'idle' ? res : null;
    } catch {}
  }

  async function handleSwitchToHub(targetUrl: string, token?: string | null) {
    const cleaned = normalizeHubUrl(targetUrl);
    if (!cleaned || switchingRelocatedHub) return;
    switchingRelocatedHub = true;
    try {
      const nextToken = token !== undefined ? token : getAuthToken();
      setHubBaseUrl(cleaned);
      if (token !== undefined) {
        setAuthToken(token);
      }
      if (inTauri) {
        await setHubConfig(cleaned, nextToken, false, null, null);
      }
      relocatedToOverride = null;
      liveHandoff = null;
      confirmSwitchWithOutbox = false;
      settingsOpen = false;
      storageInitialAction = 'none';
      await handleHubReconnected();
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Could not switch to new hub');
    } finally {
      switchingRelocatedHub = false;
    }
  }

  async function handleUnretireLibrary() {
    if (unretiringHub) return;
    unretiringHub = true;
    try {
      await unretireLibrary();
      relocatedToOverride = null;
      confirmSwitchWithOutbox = false;
      await refreshStatus(true);
      showToast('Reactivated local library');
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Could not reactivate local library');
    } finally {
      unretiringHub = false;
    }
  }

  function itemHubPin(item: Item, file?: Attachment) {
    const channel = currentChannels.resolve(item.channel_id) ??
      { id: item.channel_id, slug: item.channel_slug ?? '', name: '' };
    const control = hubPinControl(pinHost, offlinePins, channel, changeOfflinePin, item, file);
    return file?.source_offline && !control?.status ? null : control;
  }

  async function changeOfflinePin(kind: OfflinePinTargetKind, id: string, keep: boolean) {
    const revision = connectionRevision;
    try {
      if (keep) await addOfflinePin(kind, id);
      else await removeOfflinePin(kind, id);
      if (revision !== connectionRevision) return;
      const scope = kind === 'attachment' ? 'file' : kind === 'item' ? 'post' : 'channel';
      showToast(keep ? `Kept on ${pinHost}` : `Removed ${scope} pin on ${pinHost}`);
      await refreshOfflinePins();
    } catch (err) {
      if (revision === connectionRevision) showToast(err instanceof Error ? err.message : `Could not update copies on ${pinHost}`);
    }
  }

  async function handleLibraryRestored() {
    clearLocalCache(feedHub, activeLibraryId);
    resetRecovery();
    freshDeviceSaves = [];
    storageInitialAction = 'none';
    cancelLiveRefresh();
    feedRequestSeq++;
    pendingFeedChanges = null;
    recentFeeds.clear();
    clearDragCache();
    latestSeq = 0;
    items = [];
    clearSelection();
    inspectedTarget = null;
    activeReplyParent = null;
    pinnedDrawerOpen = false;
    loadingFeed = true;
    feedError = null;
    const boot = await refreshBootstrap(undefined, CONNECT_RETRY_DELAYS_MS);
    if (boot) {
      const rev = connectionRevision;
      await Promise.all([
        refreshStatus(true),
        refreshOfflinePins(),
        refreshStorageMigration(),
        fetchActiveImportBatch().then((b) => { if (rev === connectionRevision) activeImport = b; }),
        loadFeed(activeNav, { retryDelays: CONNECT_RETRY_DELAYS_MS })
      ]);
      reconnectSocket(boot);
      showToast('Library restored');
    } else {
      loadingFeed = false;
      feedError = 'Unable to reach hub';
    }
  }

  async function handleReconnectStorage() {
    if (reconnectingStorage) return;
    reconnectingStorage = true;
    try {
      const res = await reconnectStorage();
      await refreshStatus(true);
      const stillOffline = res.storage?.available === false || res.available === false;
      const flushed = res.flushed_count ?? 0;
      if (stillOffline) {
        showToast(res.offline_reason || res.storage?.offline_reason || 'Storage volume is still unavailable');
      } else if (flushed > 0) {
        showToast(`Storage reconnected · synced ${flushed} local ${flushed === 1 ? 'file' : 'files'}`);
      } else {
        showToast('Storage reconnected');
      }
    } catch (err) {
      await refreshStatus(true);
      showToast(err instanceof Error ? err.message : 'Could not reconnect storage');
    } finally {
      reconnectingStorage = false;
    }
  }

  async function handleTransferLocalItems(opts: {
    sourceBaseUrl: string;
    sourceToken: string | null;
  }): Promise<number> {
    const revision = connectionRevision;
    if (!channelsAreCurrent() || !channels.length) throw new Error('Reconnect before copying local items.');
    const srcBase = opts.sourceBaseUrl.replace(/\/+$/, '');
    const srcHeaders: Record<string, string> = {};
    if (opts.sourceToken) srcHeaders['Authorization'] = `Bearer ${opts.sourceToken}`;

    const listResp = await fetch(`${srcBase}/api/v1/items?limit=50`, { headers: srcHeaders });
    if (!listResp.ok) throw new Error('Could not read the local items.');
    const rawItems = (await listResp.json()) as Item[];
    if (!Array.isArray(rawItems) || rawItems.length === 0) return 0;

    let transferred = 0;
    let failed = 0;
    const ordered = [...rawItems].reverse();
    for (const srcItem of ordered) {
      if (srcItem.metadata?.kind === 'tab_dump') continue;
      const destination = currentChannels.resolve(undefined, srcItem.channel_slug) ?? permanentDestination(channels);
      if (!destination) {
        failed++;
        continue;
      }

      const files: { file: Blob; name: string; type: string }[] = [];
      for (const att of srcItem.attachments ?? []) {
        if (att.source_offline || !att.content_url) break;
        try {
          const attUrl = att.content_url.startsWith('http')
            ? att.content_url
            : `${srcBase}${att.content_url.startsWith('/') ? '' : '/'}${att.content_url}`;
          const fResp = await fetch(attUrl, { headers: srcHeaders });
          if (!fResp.ok) break;
          const blob = await fResp.blob();
          files.push({
            file: blob,
            name: att.filename,
            type: att.mime_type || blob.type || 'application/octet-stream'
          });
        } catch {
          break;
        }
      }

      if (files.length !== (srcItem.attachments?.length ?? 0)) {
        failed++;
        continue;
      }
      if (!srcItem.body?.trim() && files.length === 0) continue;
      if (revision !== connectionRevision || !channelsAreCurrent()) throw new Error('Library changed. Copy stopped.');
      try {
        await postItem(destination.id, { body: srcItem.body, files });
        transferred++;
      } catch {
        failed++;
      }
    }
    if (failed) throw new Error(`Copied ${transferred} ${transferred === 1 ? 'item' : 'items'}. ${failed} could not be copied. The originals are still on this computer.`);
    return transferred;
  }

  async function refreshStatus(forceRefresh = false) {
    const mediaAtStart = mediaRevision;
    const revision = connectionRevision;
    const hub = getEffectiveHubUrl();
    try {
      const status = await fetchStatus(forceRefresh);
      if (revision !== connectionRevision || hub !== getEffectiveHubUrl() || hub !== channelHub) return;
      const library = status.hub?.library_id;
      if (library && activeLibraryId && activeLibraryId !== library) {
        void handleHubReconnected();
        return;
      }
      statusInfo = status;
      adoptLibraryIdentity(library);
      for (const id of interruptedReads) refreshLive(id);
      applyMediaStatus(mediaAtStart, statusInfo);
      if (typeof statusInfo.hub?.auto_tag_enabled === 'boolean') {
        autoTagEnabled = statusInfo.hub.auto_tag_enabled;
      }
      if (typeof statusInfo.hub?.auto_tag_max === 'number' && statusInfo.hub.auto_tag_max >= 1) {
        autoTagMax = statusInfo.hub.auto_tag_max;
      }
      if (typeof statusInfo.hub?.auto_tag_vocabulary_only === 'boolean') {
        autoTagVocabularyOnly = statusInfo.hub.auto_tag_vocabulary_only;
      }
    } catch (error) {
      if (revision === connectionRevision && hub === getEffectiveHubUrl()) checkBrowserSession(error, hub);
    }
  }

  function checkBrowserSession(error: unknown, hub: string) {
    if (inTauri || isPairRoute || !(error instanceof HttpError)) return;
    if (!isSessionRejection(error.status, error.data?.error, !isLoopbackHub(hub) && !!getAuthToken())) return;
    disconnectWS?.();
    disconnectWS = null;
    wsConnected = false;
    browserNeedsPairing = true;
  }

  async function saveDeviceLabel(name: string) {
    if (device.id) name = (await renameDevice(device.id, name)).name;
    await setDevicePreferences(name);
    localStorage.setItem('wzyrm_device', name);
    device = { ...device, name };
    recentRevision++;
    if (recentView) await loadFeed(activeNav, { silent: true });
  }

  async function setHandoffs(enabled: boolean) {
    const previous = acceptHandoffs;
    acceptHandoffs = enabled;
    try {
      await setDevicePreferences(undefined, enabled);
      localStorage.setItem(handoffSetting, String(enabled));
    } catch {
      acceptHandoffs = previous;
      showToast('Could not change clipboard preferences');
    }
  }

  async function refreshBootstrap(
    signal?: AbortSignal,
    retryDelays?: readonly number[]
  ): Promise<BootstrapResponse | null> {
    const hub = getEffectiveHubUrl();
    const chRev = channelRevision;
    const mediaAtStart = mediaRevision;
    let connRev = connectionRevision;
    const current = () => !signal?.aborted && hub === getEffectiveHubUrl() &&
      chRev === channelRevision && connRev === connectionRevision;
    try {
      // Only live changes supersede a pending snapshot. The offline cache can arrive first.
      const viewsAtStart = viewRevision;
      const rulesRead = rulesSync.beginRead();
      const keysAtStart = hotkeySync.revision;
      const boot = retryDelays?.length
        ? await retryTransient(() => fetchBootstrap(signal), {
            delaysMs: retryDelays,
            signal,
            shouldRetry: (err) => isRetryableConnectError(err) && current(),
            shouldContinue: current
          })
        : await fetchBootstrap(signal);
      if (!current()) return null;
      const name = boot.device_name || detectDefaultDevice();
      if (device.name !== name || device.id !== boot.device_id) device = { id: boot.device_id, name };
      categories = boot.categories;
      tags = boot.tags;
      const library = boot.server_info?.library_id ?? boot.status?.hub?.library_id;
      const initial = !channels.length || activeLibraryId !== library;
      adoptLibraryIdentity(library);
      connRev = connectionRevision;
      channelHub = hub;
      if (initial || !trashRequest) scheduleTrashRefresh();
      if (boot.channel_redirects) channelRedirects = boot.channel_redirects;
      replaceChannels(boot.channels, { syncCaches: initial, bootstrap: true });
      channelsReady = true;
      if (initial && activeLibraryId) void shelf.syncChannels(currentChannels).catch(() => {});
      if (viewRevision === viewsAtStart) replaceSavedViews(boot.saved_views ?? boot.views ?? []);
      rulesSync.applyRead(rulesRead, boot.routing_rules ?? boot.rules, { force: initial });
      if (!serverInfo) latestSeq = Math.max(latestSeq, boot.latest_seq);
      serverInfo = boot.server_info;
      pluginActions = boot.plugin_actions ?? [];
      if (boot.status) statusInfo = boot.status;

      applyMediaStatus(mediaAtStart, boot.status, boot.server_info);
      if (typeof boot.status?.hub?.auto_tag_enabled === 'boolean') {
        autoTagEnabled = boot.status.hub.auto_tag_enabled;
      }
      if (typeof boot.status?.hub?.auto_tag_max === 'number' && boot.status.hub.auto_tag_max >= 1) {
        autoTagMax = boot.status.hub.auto_tag_max;
      }
      if (typeof boot.status?.hub?.auto_tag_vocabulary_only === 'boolean') {
        autoTagVocabularyOnly = boot.status.hub.auto_tag_vocabulary_only;
      }

      themeController.reconcileBootstrap({
        customThemes: boot.custom_themes,
        customThemesError: boot.custom_themes_error,
        prefs: boot.prefs
      });
      if (boot.prefs) applyPrefsObject(boot.prefs, mediaAtStart, keysAtStart, { skipTheme: true });
      isOffline = false;
      browserNeedsPairing = false;
      void saveCachedBootstrap(boot, library ?? activeLibraryId, hub);
      return boot;
    } catch (err) {
      if (current()) {
        isOffline = true;
        checkBrowserSession(err, hub);
      }
      return null;
    }
  }

  async function refreshMissingBootstrapData(boot: BootstrapResponse) {
    const rev = connectionRevision;
    await Promise.all([
      boot.status ? null : refreshStatus(),
      boot.prefs ? null : refreshPrefs(),
      boot.custom_themes && !boot.custom_themes_error ? null : refreshCustomThemesList(),
      refreshOfflinePins(),
      refreshStorageMigration(),
      fetchActiveImportBatch().then((b) => { if (rev === connectionRevision) activeImport = b; }),
      refreshLibraryHandoff()
    ]);
  }

  $effect(() => {
    if (isFreshEmptyWelcome && !welcomeNearbyScanned && !isOffline) {
      welcomeNearbyScanned = true;
      Promise.all([
        discoverNearbyHubs().catch(() => null),
        inTauri ? discoverTailscaleHubs(activeLibraryId).catch(() => []) : Promise.resolve([])
      ])
        .then(([res, tsHubs]) => {
          welcomeNearbyHubs = mergeDiscoveredHubs(res?.hubs ?? [], tsHubs, activeLibraryId);
        })
        .catch(() => {});
    }
  });

  function mergeDrawerPage(page: Item[], current: Item[], changed: Set<string>, cursor: PageCursor) {
    const incoming = page.filter(row => !changed.has(row.id)).map(currentChannels.item);
    if (cursor.before || cursor.after) return mergeHistory(current, incoming, cursor.before ? 'older' : 'newer');
    // A changed ID missing from the live rows was deleted or moved out of this drawer.
    return [...current.filter(row => changed.has(row.id)), ...incoming];
  }

  const pinnedState = (): PinnedDrawerState => ({ items: pinnedItems, page: pinPage, total: pinTotal });
  function setPinnedState(next: PinnedDrawerState, reload = false) {
    pinnedItems = next.items; pinPage = next.page; pinTotal = next.total;
    if (reload && pinnedDrawerOpen && activeChannel) void loadPinnedForActiveChannel({ silent: true });
  }
  const applyPinned = (res: PinnedMutationResult) => { if (res.changed) setPinnedState(res.state, res.needsReload); };

  async function loadPinnedForActiveChannel(opts?: { silent?: boolean; before?: string }) {
    pinLoad?.abort();
    const cursor = { before: opts?.before };
    if (!cursor.before && !opts?.silent) { pinPage = {}; pinTotal = null; }
    const targetId = activeChannel?.id;
    if (!targetId) {
      pinnedRequestSeq += 1;
      setPinnedState(emptyPinnedDrawerState());
      pinnedError = null;
      loadingPinned = false;
      return;
    }
    const reqSeq = ++pinnedRequestSeq;
    const changes = pendingPinnedChanges = new Map<string, Item | null>();
    if (!opts?.silent) { loadingPinned = true; pinnedError = null; }
    try {
      pinLoad = new AbortController();
      const fresh = await fetchItemsPage({ channel: targetId, lens: 'pinned', cursor, sort: 'newest', limit: 100, signal: pinLoad.signal });
      if (reqSeq !== pinnedRequestSeq || targetId !== activeChannel?.id || !pinnedDrawerOpen) return;
      setPinnedState(mergePinnedPage(pinnedState(), fresh, cursor, changes, currentChannels.item));
      pinnedError = null;
    } catch (err) {
      if (reqSeq !== pinnedRequestSeq || targetId !== activeChannel?.id || !pinnedDrawerOpen) return;
      if (cursor.before && err instanceof HttpError && err.status === 404) return loadPinnedForActiveChannel();
      if (!opts?.silent || pinnedItems.length === 0) pinnedError = err instanceof Error && err.message ? err.message : 'Unable to reach hub';
    } finally {
      if (pendingPinnedChanges === changes) pendingPinnedChanges = undefined;
      if (reqSeq === pinnedRequestSeq && targetId === activeChannel?.id) loadingPinned = false;
    }
  }

  async function togglePinnedDrawer() {
    if (!activeChannel) {
      const pinned = activeNav.kind === 'lens' && activeNav.lens === 'pinned';
      await selectNav({ kind: 'lens', lens: pinned ? 'everything' : 'pinned' });
      return;
    }
    if (pinnedDrawerOpen) { pinnedDrawerOpen = false; return; }
    closeDrawers();
    setPinnedState(emptyPinnedDrawerState());
    pinnedError = null;
    loadingPinned = true;
    pinnedDrawerOpen = true;
    await loadPinnedForActiveChannel();
  }

  async function jumpFromPins(item: Item) {
    if (pinnedCoversFeed) {
      pinnedDrawerOpen = false;
      // Let the drawer restore the previous scroll anchor before installing the jump target.
      await tick();
    }
    await jumpToItem(item);
  }

  function invalidateFeeds(changed?: Item) {
    for (const [key, rows] of recentFeeds) {
      if (!rows) continue;
      if (changed?.channel_slug && key.startsWith('ch:') && !key.startsWith(`ch:${changed.channel_slug}:`)) {
        const referenced = rows.some((row) =>
          row.id === changed.id || row.refs?.some((ref) => ref.target_item_id === changed.id)
        );
        if (!referenced) continue;
      }
      // Skip known-stale disk snapshots while online, but retain the offline fallback.
      recentFeeds.set(key, null);
    }
  }

  function rememberFeed(key: string, rows: Item[] | null) {
    recentFeeds.delete(key);
    recentFeeds.set(key, rows);
    if (recentFeeds.size > 8) recentFeeds.delete(recentFeeds.keys().next().value!);
  }

  const pinnedFeed = $derived(activeNav.kind === 'lens' && activeNav.lens === 'pinned');

  function applyFeedChange(rows: Item[], id: string, item: Item | null) {
    return applyTimelineChange(rows, id, item, { hasOlder, hasNewer, pinned: pinnedFeed });
  }

  function requestFeed(nav: NavTarget, cursor: PageCursor, signal: AbortSignal, limit = 100) {
    const date = resolvedDateFilter;
    return fetchItemsPage({
      channel: nav.kind === 'channel' ? channels.find(c => c.slug === nav.slug)?.id ?? nav.slug : undefined,
      threadId: nav.kind === 'channel' ? nav.threadId : undefined,
      lens: nav.kind === 'lens' ? nav.lens : undefined,
      search: nav.kind === 'tag' || nav.kind === 'view' ? filterQuery(nav, typeFilter, date?.searchExpr) : undefined,
      type: typeFilter === 'all' ? undefined : typeFilter,
      sort, date, cursor, signal, limit
    });
  }

  function semanticSliceId(nav: NavTarget, mode: SemanticGridMode): string {
    return semanticSliceKeyFor(nav, typeFilter, resolvedDateFilter?.cacheKey ?? '', mode);
  }

  function semanticScopeKey(nav: NavTarget, mode: SemanticGridMode): string {
    return [activeLibraryId ?? '', connectionRevision, semanticSliceId(nav, mode)].join('|');
  }

  async function loadSemanticGrid(opts: { silent?: boolean } = {}) {
    if (audioLens || viewMode !== 'semantic') return;
    const nav = activeNav;
    const mode = semanticMode;
    const slice = semanticSliceId(nav, mode);
    const key = semanticScopeKey(nav, mode);
    const sameSlice = key === semanticKey;
    const bootstrapResolved = semanticLibraryId === null && activeLibraryId !== null && slice === semanticSliceKey;
    const keepVisible = sameSlice || bootstrapResolved;
    const reqSeq = ++semanticRequestSeq;
    semanticRequest?.abort();
    const controller = semanticRequest = new AbortController();
    if (!opts.silent && !bootstrapResolved || !keepVisible) {
      semanticLoading = true;
      semanticError = null;
      if (!keepVisible) {
        semanticData = null;
        semanticUnsupported = false;
      }
    }
    const date = resolvedDateFilter;
    const isSearchNav = nav.kind === 'tag' || nav.kind === 'view';
    const query = isSearchNav
      ? {
          q: filterQuery(nav, typeFilter, date?.searchExpr) || workspaceQuery(nav),
          mode,
          limit: 250
        }
      : {
          channel: nav.kind === 'channel' ? nav.slug : undefined,
          threadId: nav.kind === 'channel' ? nav.threadId : undefined,
          lens: nav.kind === 'lens' ? nav.lens : undefined,
          type: typeFilter === 'all' ? undefined : typeFilter,
          date,
          mode,
          limit: 250
        };
    try {
      const res = await fetchSemanticGrid(query, controller.signal);
      if (controller.signal.aborted || reqSeq !== semanticRequestSeq) return;
      const hydrated: SemanticGridResponse = {
        ...res,
        cells: (res.cells ?? []).map((cell) => ({ ...cell, item: currentChannels.item(cell.item) }))
      };
      semanticKey = key;
      semanticSliceKey = slice;
      semanticLibraryId = activeLibraryId;
      semanticData = hydrated;
      semanticUnsupported = false;
      semanticError = null;
      feedCount = hydrated.total_items;
      archiveCount = hydrated.total_items;
    } catch (err) {
      if (controller.signal.aborted || reqSeq !== semanticRequestSeq) return;
      if (err instanceof HttpError && err.status === 404) {
        semanticKey = key;
        semanticSliceKey = slice;
        semanticLibraryId = activeLibraryId;
        semanticData = null;
        semanticUnsupported = true;
        semanticError = null;
      } else if (!opts.silent || !keepVisible) {
        semanticError = err instanceof Error && err.message ? err.message : 'Unable to load semantic map';
      }
    } finally {
      if (reqSeq === semanticRequestSeq) {
        semanticLoading = false;
      }
    }
  }

  function scheduleSemanticRefresh() {
    if (!semanticView) return;
    clearTimeout(semanticRefreshTimer);
    semanticRefreshTimer = setTimeout(() => {
      if (semanticView) semanticRevision++;
    }, 240);
  }

  $effect(() => {
    if (auxiliaryWindow || isPairRoute || audioLens || viewMode !== 'semantic') {
      semanticRequest?.abort();
      clearTimeout(semanticRefreshTimer);
      return;
    }
    const key = semanticScopeKey(activeNav, semanticMode);
    void semanticRevision;
    const silent = semanticKey === key && semanticData !== null;
    untrack(() => {
      void loadSemanticGrid({ silent });
    });
  });

  function scheduleFeedCount() {
    if (libraryView) { libraryRevision++; return; }
    if (semanticView) { scheduleSemanticRefresh(); return; }
    clearTimeout(countTimer);
    countRequest?.abort();
    countTimer = setTimeout(async () => {
      const request = countRequest = new AbortController();
      try {
        const page = await requestFeed(activeNav, {}, request.signal, 1);
        if (request.signal.aborted) return;
        feedCount = page.total_count;
        archiveCount = page.archive_count;
        if (!items.some(it => !it._queued) && page.items.length) void loadFeed(activeNav, { silent: true });
      } catch {}
    }, 220);
  }

  function checkFeedPosition(loaded?: HistoryDirection) {
    const viewport = feedViewportEl;
    if (libraryView || semanticView || !viewport?.clientHeight || loadingFeed || feedError || !filteredItems.length) return;
    const edges = feedScroll.edges(viewport, headAtTop, loaded);
    awayFromLatest = edges.away;
    if (pendingFeedChanges || historyRequest || historyError) return;
    if (edges.older && hasOlder) void extendFeed('older');
    else if (edges.newer && hasNewer) void extendFeed('newer');
  }

  function cancelHistory() {
    historyRequest?.abort();
    historyRequest = historyChanges = undefined;
    restoringAnchor = undefined;
  }

  async function extendFeed(direction: HistoryDirection) {
    const cursor = historyCursor(items, direction, activeNav.kind === 'tag' || activeNav.kind === 'view');
    if (!cursor) return;
    const request = historyRequest = new AbortController();
    const changes = historyChanges = new Map<string, Item | null>();
    try {
      const page = await requestFeed(activeNav, cursor, request.signal);
      if (request.signal.aborted) return;
      const incoming: Item[] = [];
      for (const row of page.items) {
        const item = changes.has(row.id) ? changes.get(row.id) : currentChannels.item(row);
        if (item) incoming.push(item);
      }
      const viewport = feedViewportEl;
      const prepend = (direction === 'newer') === headAtTop;
      const position = viewport && (prepend || streamEl) ? historyPosition(viewport, prepend) : undefined;
      restoringAnchor = position?.anchor;
      // Keep the visible timestamp when the preceding page belongs to the same capture group.
      if (prepend && streamEl) historyHeader = streamItems[0]?.id === restoringAnchor?.id ? restoringAnchor?.id : undefined;
      if (direction === 'newer') feedScroll.release();
      const next = mergeHistory(items, incoming, direction);
      const progressed = next.length > items.length;
      if (direction === 'older') hasOlder = progressed && page.has_older;
      else hasNewer = progressed && page.has_newer;
      if (!changes.size) {
        feedCount = page.total_count;
        archiveCount = page.archive_count;
      } else scheduleFeedCount();
      items = next;
      composerDrafts.observeLiveItems(next);
      if (!hasNewer && offlineDrops.length) syncOptimisticQueuedItems(offlineDrops);
      await tick();
      if (!request.signal.aborted && viewport === feedViewportEl) position?.restore();
    } catch {
      if (!request.signal.aborted) historyError = true;
    } finally {
      if (request === historyRequest) {
        restoringAnchor = undefined;
        historyRequest = historyChanges = undefined;
        checkFeedPosition(historyError ? undefined : direction);
      }
    }
  }

  async function jumpLatest() {
    focusedItemId = null;
    if (hasNewer || sort !== 'newest') {
      sort = 'newest';
      items = [];
      await loadFeed(activeNav);
    }
    if (headAtTop && feedViewportEl) feedViewportEl.scrollTop = 0;
    else feedScroll.pin();
    awayFromLatest = false;
  }

  function resetFeedScroll(jump?: Item, restore?: NavSnapshot) {
    clearTimeout(highlightTimer);
    historyHeader = undefined;
    highlightedItemId = jump?.id ?? null;
    arrivals = [];
    feedScroll = createFeedScroll(jump?.id);
    resumeFollowing = Boolean(restore?.following);
    if (restore || sort !== 'newest') feedScroll.save(restore?.scrollTop ?? 0);
  }

  function historyAnchor(viewport: HTMLElement) {
    return captureHistoryAnchors(viewport, { viewMode, headAtTop, hasNewer, awayFromLatest, itemCount: items.length });
  }

  async function loadFeed(
    nav: NavTarget,
    opts?: { silent?: boolean; warm?: boolean; jump?: Item; restore?: NavSnapshot; retryDelays?: readonly number[] }
  ) {
    const history = nav.kind === 'channel' || nav.kind === 'lens';
    const { anchor, anchorFallback } = opts?.restore ?? (history && opts?.silent && feedViewportEl ? historyAnchor(feedViewportEl) : {});
    let resolvedAnchor = anchor;
    if (opts?.silent) invalidateFeeds();
    else if (!opts?.warm) {
      liveChannelId = undefined;
      hasOlder = hasNewer = awayFromLatest = false;
      feedCount = archiveCount = null;
      resetFeedScroll(opts?.jump, opts?.restore);
    }
    const reqSeq = ++feedRequestSeq;
    feedSearch?.abort();
    cancelHistory();
    clearTimeout(countTimer);
    countRequest?.abort();
    historyError = false;
    if (libraryView || semanticView) {
      pendingFeedChanges = null;
      loadingFeed = false;
      feedError = null;
      if (libraryView) libraryRevision++;
      return;
    }
    const request = feedSearch = new AbortController();
    const serverType = typeFilter === 'all' ? undefined : typeFilter;
    const dateParams = resolvedDateFilter;
    const skipQueued = !!dateParams || serverType === 'tab_dump';
    const key = feedCacheKey(nav, serverType, dateParams?.cacheKey);
    const hub = getEffectiveHubUrl();
    const token = getAuthToken();
    const lib = activeLibraryId;
    if (feedHub !== hub || feedToken !== token || feedLibraryId !== lib) {
      cancelLiveRefresh();
      recentFeeds.clear();
      readingPositions.clear();
      savedAfterReconnect = new Set();
      feedHub = hub;
      feedToken = token;
      feedLibraryId = lib;
    }
    const changes = new Map<string, Item | null>();
    pendingFeedChanges = changes;
    const recent = recentFeeds.get(key);
    const target = opts?.jump?.id ?? anchor?.id;
    const around = history ? target : undefined;
    let cached = recent ?? (opts?.warm ? items : undefined);
    const restore = async () => {
      if (opts?.silent) return;
      loadingFeed = !opts?.warm;
      feedError = null;
      if (recent === undefined && (!savedAfterReconnect || savedAfterReconnect.has(key))) {
        cached = await loadCachedFeed(key, lib) ?? cached;
      }
      if (!cached?.length || pendingFeedChanges !== changes || (target && !cached.some(row => row.id === target))) return;
      const rows = skipQueued || (recent && !offlineCount) ? cached : await mergeQueuedItems(nav, cached);
      if (pendingFeedChanges === changes && !changes.size) items = rows.map(currentChannels.item);
    };
    const restoring = restore();

    try {
      const limit = opts?.silent ? Math.max(100, Math.min(200, items.length)) : 100;
      const aroundCandidates = history ? (opts?.jump ? [{ id: opts.jump.id, offset: 0 }] : [anchor, anchorFallback]) : [];
      const fetchPage = () => fetchAnchoredPage(id => requestFeed(nav, id ? { around: id } : {}, request.signal, limit),
        aroundCandidates, err => err instanceof HttpError && err.status === 404);
      const { page, anchor: matchedAnchor } = await (opts?.retryDelays?.length
        ? retryTransient(fetchPage, { delaysMs: opts.retryDelays, signal: request.signal, shouldContinue: () => reqSeq === feedRequestSeq })
        : fetchPage());
      if (reqSeq !== feedRequestSeq) return;
      resolvedAnchor = opts?.jump ? undefined : matchedAnchor;
      let fresh = page.items;
      // A reader may already be scrolling the cached head when a jump's context arrives.
      if (around && feedScroll.reading && page.has_newer && cached?.length && fresh.length && compareCaptures(cached[0], fresh[0], pinnedFeed) > 0) {
        const newer = await requestFeed(nav, { after: fresh[0].id }, request.signal);
        if (reqSeq !== feedRequestSeq) return;
        fresh = mergeHistory(fresh, newer.items, 'newer');
        page.has_newer = newer.has_newer;
      }
      if (history && !around && page.has_older && fresh.length && feedScroll.reading && feedViewportEl) {
        const visible = visibleAnchor(feedViewportEl);
        const last = fresh[fresh.length - 1];
        // A new arrival may push a row the reader is looking at just past the page boundary.
        const reading = visible && items.find(item => item.id === visible.id);
        if (reading && compareCaptures(reading, last, pinnedFeed) < 0) {
          const previous = await requestFeed(nav, { before: last.id }, request.signal);
          if (reqSeq !== feedRequestSeq) return;
          fresh = mergeHistory(fresh, previous.items, 'older');
          page.has_older = previous.has_older;
        }
      }
      hasOlder = page.has_older;
      hasNewer = page.has_newer;
      feedCount = page.total_count;
      archiveCount = page.archive_count;
      if (recent && recent.length === fresh.length) {
        let unchanged = true;
        for (let i = 0; i < fresh.length; i++) {
          if (recent[i].id === fresh[i].id && sameFeedData(recent[i], fresh[i])) fresh[i] = recent[i];
          else unchanged = false;
        }
        if (unchanged) fresh = recent;
      }
      let next = skipQueued || page.has_newer ? fresh : await mergeQueuedItems(nav, fresh);
      if (reqSeq !== feedRequestSeq) return;
      // A response started before a live edit or deletion must not replace it.
      for (const [id, change] of changes) next = applyFeedChange(next, id, change);
      items = next;
      composerDrafts.observeLiveItems(next);
      if (nav.kind === 'channel' && !nav.threadId && !serverType && !dateParams && !page.has_newer) liveChannelId = activeChannel?.id;
      if (changes.size) scheduleFeedCount();
      if (!changes.size && !page.has_newer && recentFeeds.get(key) === recent) {
        rememberFeed(key, fresh);
        if (fresh !== recent) {
          savedAfterReconnect?.add(key);
          void saveCachedFeed(key, fresh, activeLibraryId);
        }
      }
      isOffline = false;
      feedError = null;
    } catch (err) {
      await restoring;
      if (reqSeq !== feedRequestSeq) return;
      isOffline = true;
      if (hub === getEffectiveHubUrl() && token === getAuthToken()) checkBrowserSession(err, hub);
      if (!cached?.length && !(opts?.silent && items.length) && !changes.size) {
        let fallback = recent === null ? (await loadCachedFeed(key, lib)) ?? [] : [];
        if (!fallback.length && serverType) {
          const unfilteredKey = feedCacheKey(nav, undefined, dateParams?.cacheKey);
          fallback = recentFeeds.get(unfilteredKey) ?? await loadCachedFeed(unfilteredKey, lib) ?? [];
        }
        const mergedQueued = skipQueued ? fallback : await mergeQueuedItems(nav, fallback);
        const visible = mergedQueued.map(currentChannels.item);
        if (reqSeq !== feedRequestSeq || changes.size) return;
        items = visible;
        if (!fallback.length && (!opts?.silent || items.length === 0)) {
          feedError = err instanceof Error && err.message ? err.message : 'Unable to reach hub';
        }
      }
    } finally {
      if (reqSeq === feedRequestSeq) {
        loadingFeed = false;
        // Don't overwrite Back's saved position with the cached page's temporary offset.
        restoringAnchor = resolvedAnchor;
        await tick();
        if (reqSeq !== feedRequestSeq) return;
        if (resolvedAnchor && feedViewportEl) {
          feedScroll.release();
          restoreAnchor(feedViewportEl, resolvedAnchor);
        }
        restoringAnchor = undefined;
        pendingFeedChanges = null;
        checkFeedPosition();
        finishPendingSaves();
      }
    }
  }

  function revealFeed() {
    if (feedViewportEl && getComputedStyle(feedViewportEl).visibility === 'hidden') closeDrawers();
  }

  function showCalendar(button: HTMLButtonElement) {
    localDayRollover.sync();
    revealFeed();
    dateTarget = button;
  }

  function openFilters(button: HTMLButtonElement) {
    const entries: ContextMenuEntry[] = filterOptions.map(({ id, label, icon }) => ({
      kind: 'action', id, label, icon, checked: typeFilter === id, onSelect: () => handleSelectTypeFilter(id)
    }));
    entries.push({ kind: 'divider' }, {
      kind: 'action', id: 'date', icon: 'calendar', label: 'Filter by date',
      onSelect: () => showCalendar(button)
    });
    if (!hasFilters && workspaceQuery(activeNav)) entries.push({
      kind: 'action', id: 'save-view', icon: 'bookmark', label: 'Save view', onSelect: draftView
    });
    openButtonMenu(button, entries);
  }

  function toggleInspector() {
    if (inspectedTarget) inspectedTarget = null;
    else if (toolbarItem) openInspector(toolbarItem, toolbarFile?.id);
    else showToast('No items to inspect');
  }

  function pluginMenu(): ContextMenuAction[] {
    const item = inspectedItem ?? toolbarItem;
    const thread = activeReplyThreadId && activeReplyParent ? activeReplyThreadId : activeThread?.id;
    return pluginActions.map((action) => {
      const channel = action.scope === 'item' ? item : activeChannel;
      const payload = {
        channel_id: channel && 'channel_id' in channel ? channel.channel_id : activeChannel?.id,
        channel_slug: channel && 'channel_slug' in channel ? channel.channel_slug : activeChannel?.slug,
        thread_id: action.scope === 'thread' ? thread : undefined,
        item_id: action.scope === 'item' ? item?.id : undefined
      };
      return {
        kind: 'action', id: `${action.plugin}:${action.id}`, label: action.label, icon: 'plug',
        disabled: !channel || (action.scope === 'thread' && !thread),
        onSelect: async () => {
          try {
            const result = await invokePluginAction(action.plugin, action.id, payload);
            showToast(result.output || `${action.label} complete`);
          } catch {
            showToast(`${action.label} failed`);
          }
        }
      };
    });
  }

  function runUtility(id: UtilityId, button: HTMLButtonElement) {
    switch (id) {
      case 'pinned': void togglePinnedDrawer(); break;
      case 'date':
        showCalendar(button);
        break;
      case 'thread':
        closeDrawers();
        threadForm = threadForm ? undefined : nameForm();
        break;
      case 'tabs':
        tabDumpModalChannelId = null;
        tabDumpModalOpen = true;
        break;
      case 'inspector': toggleInspector(); break;
      case 'quiet': toggleQuietMode(); break;
      case 'plugins': openButtonMenu(button, pluginMenu(), 'left'); break;
    }
  }

  function openMore(button: HTMLButtonElement) {
    const entries: ContextMenuEntry[] = utilities.map(({ id, icon, label, shortcut }) =>
      id === 'plugins'
        ? { kind: 'submenu', id, icon, label, items: pluginMenu() }
        : { kind: 'action', id, icon, label, shortcut, onSelect: () => runUtility(id, button) }
    );
    if (!recentView) entries.push({ kind: 'divider' }, {
      kind: 'action', id: 'recent', ...lenses.recent,
      onSelect: () => selectNav({ kind: 'lens', lens: 'recent' })
    });
    openButtonMenu(button, entries);
  }

  function clearFilters() {
    if (activeNav.kind === 'tag') {
      void selectNav({ kind: 'lens', lens: 'everything' });
      return;
    }
    typeFilter = 'all';
    handleChangeDateFilter(null);
  }

  function removeTagFilter() {
    const before = captureNavigation();
    activeNav = { kind: 'lens', lens: 'everything' };
    handleChangeDateFilter(dateFilter);
    navigation.push(before);
  }

  function handleSelectTypeFilter(next: TypeFilter) {
    if (typeFilter === next) return;
    const before = captureNavigation();
    typeFilter = next;
    // Filter loaded rows immediately while the hub finds matches beyond the current page.
    void loadFeed(activeNav);
    navigation.push(before);
  }

  function handleChangeDateFilter(next: DateFilterValue | null) {
    const before = captureNavigation();
    localDay = localDayKey();
    dateFilter = refreshDateFilter(next, localDay);
    if (!semanticView) loadingFeed = true;
    feedError = null;
    items = [];
    void loadFeed(activeNav);
    navigation.push(before);
  }

  function changeSheet(next: SheetPreferences) {
    sheet = next;
    if (activeNav.kind !== 'view') {
      try { localStorage.setItem(sheetStorageKey(activeLibraryId), JSON.stringify(next)); } catch {}
    }
  }

  function changeFilesSort(next: FileSort) {
    filesSort = next;
    if (activeNav.kind !== 'view') {
      try { localStorage.setItem(filesStorageKey(activeLibraryId), JSON.stringify(next)); } catch {}
    }
  }

  function changeViewMode(mode: typeof viewMode) {
    if (mode === viewMode) return;
    const before = captureNavigation();
    const viewport = feedViewportEl;
    const anchor = viewport && before.viewMode !== 'semantic' ? captureFeedAnchor(viewport, focusedItemId) : null;
    const refocus = viewport?.contains(document.activeElement);
    if (focusedItemId && focusedItemId !== anchor?.id && mode !== 'semantic') focusedItemId = null;
    viewMode = mode;
    if (activeNav.kind !== 'view') {
      try {
        const storageKey = viewModeStorageKey(activeLibraryId);
        const updated = writeSavedViewMode(localStorage.getItem(storageKey), activeNav, mode);
        if (updated !== null) localStorage.setItem(storageKey, updated);
      } catch {}
    }
    if (mode === 'list' || before.viewMode === 'list') {
      items = [];
      void loadFeed(activeNav);
    } else if (before.viewMode === 'semantic' && mode !== 'semantic' && items.length === 0) {
      void loadFeed(activeNav);
    } else if (mode !== 'semantic') {
      resetFeedScroll();
    }
    const scroll = feedScroll;
    if (mode !== 'semantic') void tick().then(() => checkFeedPosition());
    navigation.push(before);
    if (viewport && anchor && mode !== 'semantic') void tick().then(async () => {
      // Grid attaches its scroll position after its first width measurement.
      if (mode === 'grid') await tick();
      if (scroll !== feedScroll || viewport !== feedViewportEl) return;
      scroll.release();
      const row = restoreFeedAnchor(viewport, anchor, true);
      if (row && refocus) focusNearest(row);
      if (atEnd(viewport)) scroll.pin();
    });
  }

  function queuedInFeed(drop: QueuedDrop, nav: NavTarget) {
    return !drop.replyTo && canRetryDrop(drop) && ((nav.kind === 'lens' && nav.lens === 'everything') ||
      (nav.kind === 'channel' && currentChannels.resolve(drop.channelId)?.slug === nav.slug &&
        (nav.threadId ?? null) === (drop.threadId ?? null)));
  }

  async function mergeQueuedItems(nav: NavTarget, serverItems: Item[]): Promise<Item[]> {
    const library = activeLibraryId;
    const queued = await readOutbox(library);
    if (library !== activeLibraryId) return serverItems;
    offlineDrops = queued;
    const matching = queued.filter(q => queuedInFeed(q, nav)).map(queuedDropToOptimisticItem).reverse();
    return matching.length ? [...matching, ...serverItems] : serverItems;
  }

  function syncOptimisticQueuedItems(drops: QueuedDrop[]) {
    releaseUnusedDropUrls(drops);
    if (!drops.length && !items.some(it => it._queued)) return;
    const queued = hasNewer || resolvedDateFilter ? [] : drops.filter(drop => queuedInFeed(drop, activeNav)).map(queuedDropToOptimisticItem).reverse();
    items = [...queued, ...items.filter(it => !it._queued)];
  }

  function channelsAreCurrent() {
    return channelHub === getEffectiveHubUrl() && (getStoredLibraryId() ?? activeLibraryId) === activeLibraryId;
  }

  async function flushOfflineQueue(opts?: { includeFailed?: boolean; targetIds?: string[]; reviewed?: QueuedDrop[] }) {
    const library = activeLibraryId;
    if (flushingQueue || changingDrop || !library) return;
    if (!channels.length || !channelsAreCurrent()) {
      if (opts) showToast('Reconnect to your library before saving.');
      return;
    }
    const revision = connectionRevision;
    flushingQueue = true;
    try {
      await withOutboxLock(library, flush);
    } finally {
      flushingQueue = false;
    }

    async function flush() {
      if (opts?.includeFailed) await transferDrafts.flush(opts.targetIds);
      const queued = await readOutbox(library);
      if (revision !== connectionRevision || library !== activeLibraryId) return;
      offlineDrops = queued;
      syncOptimisticQueuedItems(queued);
      if (queued.length === 0) return;

      const candidates = queued.filter(drop =>
        (!opts?.targetIds || opts.targetIds.includes(drop.id)) && canRetryDrop(drop, opts?.includeFailed));
      const isCurrent = () => revision === connectionRevision && library === activeLibraryId && channelsAreCurrent();
      const wasEmpty = emptyBeforeSave;
      const posted: Item[] = [];
      let failures = 0;
      for (const drop of candidates) {
        if (!isCurrent()) return;
        try {
          if (opts?.reviewed && !opts.reviewed.some(row => row.id === drop.id && row.body === drop.body &&
              row.channelId === drop.channelId && row.threadId === drop.threadId)) {
            showToast('Transfer changed. Review it before retrying.');
            continue;
          }
          const target = currentChannels.resolve(drop.channelId);
          if (!target && !drop.sentItemId) throw new HttpError(404, unavailableDestination);
          offlineDrops = offlineDrops.map(row => row.id === drop.id ? { ...row, uploading: true } : row);
          const correction = transferDrafts.retryBody(drop.id);
          if (correction !== undefined && correction !== drop.body) {
            showToast('The draft changed. Save it from the composer.');
            continue;
          }
          const saved = await duringUpload([drop.id], () => sendDrop(drop, { isCurrent }));
          transferDrafts.release(drop); retireRetryToast([drop.id]);
          if (saved && isCurrent()) {
            confirmedCapture(wasEmpty, saved);
            upsertLocalItem(saved);
            posted.push(saved);
          }
        } catch (err) {
          const failed = await failedDrop(drop, err);
          if (!isCurrent()) return;
          if (failed.state === 'queued') break;
          failures++;
          showToast(failed.lastError ? `Couldn't save. ${failed.lastError}` : "Couldn't save · Retry in Transfers");
          if (failed.state === 'auth_required') break;
        }
      }
      const remaining = await readOutbox(library);
      if (revision !== connectionRevision || library !== activeLibraryId) return;
      offlineDrops = remaining;
      syncOptimisticQueuedItems(remaining);
      if (posted.length) {
        confirmSaved(posted, failures ? { summary: `${failures} failed` } : undefined);
        refreshLive(null);
      }
    }
  }

  async function editTransfer(id: string, action: 'discard' | 'restore' | 'change', target?: string) {
    if (flushingQueue || changingDrop) return;
    const library = activeLibraryId;
    const revision = connectionRevision;
    changingDrop = true;
    try {
      await withOutboxLock(library, edit);
    } catch (err) {
      if (revision === connectionRevision) showToast(action === 'discard' ? 'Could not discard queued item'
        : err instanceof Error ? err.message : 'Could not update transfer');
    } finally {
      changingDrop = false;
      await refreshOfflineDrops();
    }

    async function edit() {
      await transferDrafts.flush([id]);
      await draftFor.flush(id);
      const drop = (await readOutbox(library)).find(d => d.id === id);
      if (!drop || drop.uploading || revision !== connectionRevision) return;
      const correction = transferDrafts.retryBody(id);
      if (correction !== undefined && correction !== drop.body) {
        return showToast('The draft changed. Review it before updating this transfer.');
      }
      const channel = currentChannels.resolve(target ?? drop.channelId);
      if (action === 'change') {
        if (drop.sentItemId) return;
        if (!channel || channel.id !== target) return showToast('Choose an available channel in Transfers.');
        const moved = await updateOfflineDrop(changeDestination(drop, channel));
        transferDrafts.release(drop); draftFor.discard(id); retireRetryToast([id]); draftFor.recover(moved);
        return;
      }
      if (action === 'restore') {
        if (drop.sentItemId) return;
        if (!channel) return showToast('Choose an available channel in Transfers.');
        const editing = await editOfflineDrop(drop);
        transferDrafts.release(drop); retireRetryToast([id]);
        const draft = draftFor.recover(editing);
        if (!draft || revision !== connectionRevision) return;
        const threadId = editing.threadId ?? null;
        if (editing.replyTo && !threadId) {
          await openReplyThread(await fetchItem(editing.replyTo.id));
          return;
        }
        void selectAndFocusComposer({ kind: 'channel', slug: channel.slug, threadId });
        $pickedCapture = { channelId: channel.id, threadId, draft };
        await tick();
        composerRef?.focus();
        return;
      }
      await removeOfflineDrop(id);
      transferDrafts.release(drop); draftFor.discard(id); retireRetryToast([id]);
      if (revision !== connectionRevision) return;
      offerUndo('Discarded queued item', async () => {
        await enqueueOfflineDrop(drop);
        await refreshOfflineDrops();
      });
    }
  }

  function selectAndFocusComposer(nav: NavTarget) {
    const loading = selectNav(nav);
    if (nav.kind === 'channel' && !window.matchMedia('(pointer: coarse)').matches) {
      void tick().then(() => composerRef?.focus());
    }
    return loading;
  }

  function captureNavigation(): NavSnapshot {
    const viewport = feedReady && feedViewportEl;
    const edit = $sampleEditor ? sampleEditorRef?.currentEdit() : undefined;
    return {
      activeNav: $state.snapshot(activeNav),
      recoveryKey: $recoveries.find(row => row.draft === capture.draft)?.draft.draftKey,
      library: libraryView ? audioBrowser?.libraryHistory() ?? browseRef?.libraryHistory?.() : undefined,
      ...currentWorkspace, dateFilter: $state.snapshot(dateFilter),
      scrollTop: viewport ? viewport.scrollTop : navigation.current?.scrollTop ?? 0,
      ...(viewport && (activeNav.kind === 'channel' || activeNav.kind === 'lens') ? historyAnchor(viewport) : {}),
      following: viewport ? viewMode === 'stream' && !feedScroll.reading && atEnd(viewport) : navigation.current?.following,
      focusedItemId,
      quickFind: quickFind && (quickFindRef?.snapshot() ?? quickFind),
      readerLinkId: readerLink?.id,
      readerQuote: readerQuote ?? undefined,
      lightboxAttachmentId: lightboxEntry?.att.id,
      compareId: lightboxRef ? lightboxRef.comparisonId() : lightboxEntry?.compareId,
      piece: $state.snapshot(edit ?? lightboxEntry?.piece),
      overlayItemId: edit?.source_item_id ?? lightboxEntry?.item.id ?? readerLink?.item_id,
      activeTabDumpId: activeTabDumpId ?? undefined,
      ...(activeTabDumpId && (tabDumpViewRef?.snapshot(activeTabDumpId) ?? tabDumpInitial)),
      activeArenaItemId: activeArena?.parent.id,
      arenaSlug: activeArena?.collection.slug,
      arenaFocusId: activeArena?.initialFocus
    };
  }

  function applyWorkspace(state: WorkspaceState) {
    libraryRestore = state.library;
    localDay = localDayKey();
    ({ viewMode, typeFilter, sort, gridDensity, sheet, filesSort } = state);
    dateFilter = refreshDateFilter(state.dateFilter, localDay);
  }

  function saveStreamPosition(snap: NavSnapshot | null) {
    recordStreamReadingPosition(readingPositions, snap, activeChannel?.id, {
      active: Boolean(feedReady && feedViewportEl && !activeArena && !activeTabDumpId), hasNewer, atBottom: Boolean(feedViewportEl && nearBottom(feedViewportEl))
    });
  }

  async function restoreNavigation(state: NavSnapshot) {
    overlayRequest?.abort();
    clearTimeout(highlightTimer);
    highlightedItemId = null;
    const previous = captureNavigation();
    const same = sameWorkspace(previous, state);
    if (!same || (state.anchor && !items.some(it => it.id === state.anchor?.id)) ||
        (hasNewer && !state.anchor && state.following)) {
      if (!same) saveStreamPosition(previous);
      inspectedTarget = activeReplyParent = null;
      pinnedDrawerOpen = false;
      void selectNav(state.activeNav, { restore: state });
    } else if (feedViewportEl) {
      if (state.activeTabDumpId || state.activeArenaItemId) feedScroll.save(state.scrollTop);
      else if (state.anchor) {
        feedScroll.release();
        restoreAnchor(feedViewportEl, state.anchor);
      } else if (feedViewportEl.scrollTop !== state.scrollTop) {
        feedScroll.release();
        feedViewportEl.scrollTop = state.scrollTop;
      }
    }

    focusedItemId = state.focusedItemId;
    quickFind = state.quickFind;
    if ($sampleEditor) sampleEditor.set(null);
    lightboxEntry = readerLink = null;
    activeTabDumpId = state.activeTabDumpId ?? null;
    tabDumpInitial = { selectedTabIds: state.selectedTabIds, tabDumpView: state.tabDumpView };
    if (activeArena?.parent.id !== state.activeArenaItemId || activeArena?.collection.slug !== state.arenaSlug) {
      activeArena = null;
    }
    if (previous.activeArenaItemId && !state.activeArenaItemId) refreshLive(previous.activeArenaItemId);
    if (same && previous.activeTabDumpId && !state.activeTabDumpId) void loadFeed(activeNav, { silent: true });
    if (!state.overlayItemId && (!state.activeArenaItemId || activeArena)) return;

    const request = overlayRequest = new AbortController();
    const lookup = (id: string) => items.find((item) => item.id === id) ??
      arenaViewRef?.visibleBlocks().find((item) => item.id === id) ??
      fetchItem(id, request.signal).catch(() => null);
    if (state.activeArenaItemId && !activeArena) {
      const parent = await lookup(state.activeArenaItemId);
      if (request.signal.aborted || navigation.current !== state) return;
      const collection = parent && arenaCollections(parent).find((entry) => entry.slug === state.arenaSlug);
      if (parent && collection) activeArena = { parent, collection, initialFocus: state.arenaFocusId };
      else showToast('That collection is no longer available.');
    }
    if (state.overlayItemId) {
      const item = await lookup(state.overlayItemId);
      if (request.signal.aborted || navigation.current !== state) return;
      const edit = state.piece?.derived_kind === 'audio_edit' ? state.piece : undefined;
      const att = item?.attachments?.find((file) => file.id === (edit?.source_attachment_id ?? state.lightboxAttachmentId));
      const link = item?.links?.find((entry) => entry.id === state.readerLinkId);
      if (item && att && edit) sampleEditor.set({ item, file: att, patch: edit.patch });
      else if (item && att) lightboxEntry = { att, item, piece: state.piece, compareId: state.compareId };
      else if (link) {
        readerQuote = state.readerQuote ?? null;
        readerLink = link;
      } else showToast('That preview is no longer available.');
    }
  }

  async function selectNav(nav: NavTarget, options: { jump?: Item; restore?: NavSnapshot; initial?: boolean } = {}) {
    const { jump, restore, initial } = options;
    openingDefault = false;
    const before = restore || initial ? null : captureNavigation();
    const channel = nav.kind === 'channel' && channels.find((c) => c.slug === nav.slug);
    const workspace = restore ?? workspaceState(nav, !jump && channel ? channel.default_view : 'stream', activeLibraryId, !jump);
    if (before && !jump && !before.quickFind && !activeArena && !activeTabDumpId && !readerLink && !lightboxEntry &&
        sameWorkspace(before, { ...before, ...workspace, activeNav: nav })) return;
    saveStreamPosition(before);
    const position = !restore && !jump && !initial && channel && nav.kind === 'channel' && !nav.threadId && workspace.viewMode === 'stream'
      ? readingPositions.get(channel.id) : undefined;
    overlayRequest?.abort();
    restoreLoop = null;
    quickFind = undefined;
    recallId = undefined;
    if ($sampleEditor) sampleEditor.set(null);
    readerLink = lightboxEntry = null;
    composerDrafts.selectNav(restore?.recoveryKey);
    semanticMode = 'semantic';
    activeNav = nav;
    if (recentView) freshDeviceSaves = [];
    revealFeed();
    aroundAnchor = null;
    activeArena = null;
    activeTabDumpId = null;
    applyWorkspace(workspace);
    threadForm = undefined;
    focusedItemId = restore?.focusedItemId ?? jump?.id ?? null;
    clearSelection();
    loadingFeed = workspace.viewMode !== 'semantic';
    feedError = null;
    items = [];

    if (nav.kind !== 'channel') {
      pinnedDrawerOpen = false;
    } else if (pinnedDrawerOpen) {
      setPinnedState(emptyPinnedDrawerState());
      pinnedError = null;
      loadingPinned = true;
    }

    if (channel) rememberChannel(activeLibraryId, channel.id);
    const loading = loadFeed(nav, { jump, restore: position
      ? { ...workspace, ...position, activeNav: nav, focusedItemId: null }
      : restore });
    if (before) navigation.push(before);
    else if (initial) navigation.reset();
    await loading;
    if (pinnedDrawerOpen && nav.kind === 'channel') {
      await loadPinnedForActiveChannel();
    }
  }

  function showIncoming(item: Item) {
    addDeviceOpen = onboardingOpen = settingsOpen = false;
    mobileSidebar = null;
    void jumpToResult(item);
  }

  async function jumpToResult(item: Item, request?: AbortController, attachmentId?: string) {
    if (request?.signal.aborted) return;
    revealFeed();
    aroundAnchor = null;
    activeReplyParent = null;
    pinnedDrawerOpen = false;
    await jumpToItem(item, false, request);
    if (inspectedTarget && focusedItemId === item.id) focusItem(item, attachmentId);
  }

  async function openSearchResult(item: Item, match = item.match_context, request?: AbortController, fileId?: string) {
    if (match && !verifyQuickFindTarget(item, undefined, match)) {
      showToast('That match changed. Showing the post instead.');
      return void await jumpToResult(item, request);
    }
    const att = item.attachments?.find(file => file.id === match?.attachment_id);
    if (match?.source === 'transcript' && att?.kind !== 'video' && att?.kind !== 'audio') {
      const url = youtubeAt(item, match);
      if (url && await openExternalUrl(url)) return;
    }
    const library = activeLibraryId;
    if (request?.signal.aborted) return;
    await jumpToResult(item, request, fileId ?? match?.attachment_id);
    if (!match || focusedItemId !== item.id || activeLibraryId !== library) return;
    const audioSeek = localAudioSeekTarget(item, match);
    if (audioSeek) {
      await tick();
      const audio = feedViewportEl?.querySelector<HTMLElement>(`[data-audio-id="${CSS.escape(audioSeek.attachment.id)}"]`);
      if (audio) feedScroll.center(audio);
      if (audioSeek.seconds != null && !audioSeek.attachment.source_offline) void audioEngine.play({ item, file: audioSeek.attachment }, audioSeek.seconds);
    } else if ((match.source === 'ocr' && att?.kind === 'image') ||
        (match.source === 'transcript' && match.timestamp_ms != null && att?.kind === 'video')) {
      openLightbox(att, item, undefined, match);
    } else if (match.source === 'article') {
      const link = item.links?.find(link => link.id === match.link_id);
      if (link) openReader(link, undefined, match);
    } else if (match.source === 'body' && !isAggregatePostMatch(match)) {
      noteMatch = { id: item.id, match };
    }
  }

  async function restoreSource(piece: Piece) {
    const library = activeLibraryId;
    try {
      const source = await fetchItem(piece.source_item_id);
      if (library !== activeLibraryId) return;
      await jumpToResult(source);
      if (focusedItemId !== source.id || library !== activeLibraryId) return;
      if (piece.derived_kind === 'tab_collection') {
        openTabDump(source.id, piece.tab_ids);
      } else if (piece.derived_kind === 'article_quote') {
        const link = source.links?.find((link) => link.url === piece.source_url || link.canonical_url === piece.source_url);
        if (!link) return showToast('The original article is unavailable.');
        openReader(link, piece);
      } else {
        const att = source.attachments?.find((file) => file.id === piece.source_attachment_id);
        if (!att) return showToast('The original file was removed.');
        if (piece.derived_kind === 'audio_edit') {
          sampleEditor.set({ file: att, item: source, patch: piece.patch });
        } else if (piece.derived_kind === 'audio_loop') {
          restoreLoop = { ...piece };
          await tick();
          const audio = feedViewportEl?.querySelector<HTMLElement>(`[data-audio-id="${CSS.escape(att.id)}"]`);
          if (audio) feedScroll.center(audio);
        } else openLightbox(att, source, piece);
      }
    } catch {
      showToast('Could not open the original post.');
    }
  }

  async function jumpToItem(item: Item, initial = false, intent?: AbortController) {
    item = currentChannels.item(item);
    freshDeviceSaves = freshDeviceSaves.filter(save => save.id !== item.id);
    if (!quickFind) rememberOpened(activeLibraryId, item.id);
    const origin = item.metadata?.arena_parent_id;
    if (item.actor_id === 'system:arena' && item.thread_id && typeof origin === 'string') {
      const library = activeLibraryId;
      const parent = await fetchItem(origin, intent?.signal).catch(() => null);
      if (intent?.signal.aborted || library !== activeLibraryId) return;
      const collection = parent && arenaCollections(parent).find((c) =>
        c.thread_id === item.thread_id && c.slug === item.metadata?.arena_channel_slug);
      if (parent && collection) {
        await jumpToFeedItem(parent, initial);
        if (library === activeLibraryId && focusedItemId === parent.id) {
          openArena(parent, collection, item.id);
          focusedItemId = item.id;
        }
        return;
      }
    }
    const channel = currentChannels.resolve(item.channel_id, item.channel_slug);
    if (channel && item.thread_id && !channel.threads?.some(thread => thread.id === item.thread_id)) {
      // Bootstrap lists standalone threads only. Replies belong in their parent's drawer.
      overlayRequest?.abort();
      const request = overlayRequest = intent ?? new AbortController();
      const library = activeLibraryId;
      try {
        const threads = await fetchChannelThreads(channel.id, request.signal);
        if (request.signal.aborted || library !== activeLibraryId) return;
        const thread = threads.find(row => row.id === item.thread_id);
        if (!thread) throw new Error('Missing thread');
        if (thread.parent_item_id) {
          const parent = await fetchItem(thread.parent_item_id, request.signal);
          if (request.signal.aborted || library !== activeLibraryId) return;
          if (parent.reply_thread_id !== thread.id) throw new Error('Thread changed');
          if (parent.thread_id) {
            await selectNav({ kind: 'channel', slug: channel.slug }, { initial });
          } else {
            await jumpToFeedItem(parent, initial);
          }
          if (library !== activeLibraryId || activeNav.kind !== 'channel' || activeNav.slug !== channel.slug || activeNav.threadId) return;
          await openReplyThread(parent, item);
          if (activeReplyParent?.id !== parent.id) return;
          focusedItemId = item.id;
          await tick();
          threadDrawerRef?.revealReply(item.id);
          return;
        }
      } catch {
        if (!request.signal.aborted && library === activeLibraryId) showToast('Could not open this conversation.');
        return;
      }
    }
    return jumpToFeedItem(item, initial);
  }

  async function jumpToFeedItem(item: Item, initial: boolean) {
    item = currentChannels.item(item);
    const targetSlug = item.channel_slug || channels.find((c) => c.id === item.channel_id)?.slug;
    const sameChannel =
      activeNav.kind === 'channel' &&
      activeNav.slug === targetSlug &&
      (activeNav.threadId ?? null) === (item.thread_id ?? null);
    if (targetSlug && (!sameChannel || !items.some(row => row.id === item.id) || dateFilter || typeFilter !== 'all' ||
        loadingFeed || activeArena || activeTabDumpId || lightboxEntry || readerLink || $sampleEditor)) {
      const loading = selectNav({ kind: 'channel', slug: targetSlug, threadId: item.thread_id ?? null }, { jump: item, initial });
      const scroll = feedScroll;
      await loading;
      if (feedScroll !== scroll) return;
      // A fresh page can move the cached target without resizing the stream.
      scroll.realign();
    } else {
      const before = captureNavigation();
      quickFind = undefined;
      typeFilter = 'all';
      dateFilter = null;
      viewMode = 'stream';
      items = includeJumpTarget(items, item);
      resetFeedScroll(item);
      focusedItemId = item.id;
      if (initial) navigation.reset();
      else navigation.push(before);
    }
    focusedItemId = item.id;
    highlightTimer = setTimeout(() => highlightedItemId = null, 1700);
    await tick();
  }

  function handleSendDrop(posts: CapturePost[]) {
    const target = capture;
    const channel = destination;
    if (channel && channelsAreCurrent()) $pickedCapture = undefined;
    return saveToChannel(posts, channel, target.threadId, false, target.draft);
  }

  function dropOnChannel(files: File[], channelId: string, threadId: string | null = null) {
    const channel = currentChannels.resolve(channelId);
    if (threadId && (!channelsAreCurrent() || !channel?.threads?.some(th => th.id === threadId && !th.archived))) {
      showToast('Thread unavailable. Files were not added.');
      return;
    }
    if (!channel || !channelsAreCurrent()) {
      stageDrop(files, false);
      showToast('Channel unavailable. Files added to your draft.');
      return;
    }
    void saveToChannel([{ body: '', files }], channel, threadId, true);
  }

  async function saveToChannel(posts: CapturePost[], channel: Channel | undefined, threadId: string | null,
    direct = false, draft?: Draft, reply?: Item) {
    if (!channelsAreCurrent()) {
      showToast(channelHub ? 'Reconnect to your library before saving.' : 'Checking your hub connection. Try again in a moment.');
      return 0;
    }
    if (!channel) {
      showToast('Choose an available channel');
      return 0;
    }
    const revision = connectionRevision;
    const scroll = feedScroll;
    const wasEmpty = emptyBeforeSave;
    const redirected = !reply && (channel.id !== homeChannelId || threadId !== defaultCapture.threadId);
    const isCurrent = () => revision === connectionRevision && channelsAreCurrent();
    let saved = 0;
    let queued: QueuedDrop | undefined;
    const posted: Item[] = [];
    saving++;
    try {
      const replaced = draft ? transferDrafts.prepareRetry(draft, posts) : [];
      const results = await saveCaptures({
        libraryId: activeLibraryId, channel, threadId, isCurrent, replaced,
        replyTo: reply && { id: reply.id, title: (reply.body || 'Reply thread').slice(0, 48) },
        onThread: id => { if (isCurrent() && reply && activeReplyParent?.id === reply.id) activeReplyThreadId = id; },
        onProgress: p => { if (isCurrent()) uploadProgress = p; },
        onStaged: drops => {
          for (const id of replaced) transferDrafts.submitted(id);
          retireRetryToast([...replaced, ...drops.map(d => d.id)]);
          const memoryDrop = drops.find(d => d.memoryOnly);
          if (!memoryDrop) draft?.staged(posts);
          if (!isCurrent()) return;
          if (memoryDrop) warnMemoryOnly(memoryDrop, { includeRetry: false });
          void refreshOfflineDrops();
        }
      }, posts);
      for (const [i, result] of results.entries()) {
        const post = posts[i];
        if (result && 'channelSlug' in result) {
          queued = result;
          // A redirected draft can share the home editor. Leave its rejection in Transfers.
          if (draft && !redirected && result.state === 'needs_attention') {
            transferDrafts.hold(result.id, draft, post);
            draft.storedInTransfers(post, result);
          } else {
            saved++;
            transferDrafts.submitted(result.id);
          }
          if (isCurrent() && result.state === 'queued') isOffline = true;
        } else {
          saved++;
          if (post.transferId) { transferDrafts.submitted(post.transferId); retireRetryToast([post.transferId]); }
          if (result && isCurrent()) {
            confirmedCapture(wasEmpty, result);
            upsertLocalItem(result);
            posted.push(result);
          }
        }
        if (!isCurrent()) return saved;
      }
      rememberChannel(activeLibraryId, channel.id);
      const sameChannel = activeNav.kind === 'channel' && activeChannel?.id === channel.id &&
        (activeNav.threadId ?? null) === threadId;
      if (!reply && sameChannel && scroll === feedScroll && !hasNewer && !headAtTop &&
          (posted.some(post => items.some(row => row.id === post.id)) || (queued?.state === 'queued' && !hasFilters))) scroll.pin();
      const jump = sameChannel || reply ? undefined : {
        actionLabel: 'Jump',
        onAction: () => {
          const latest = currentChannels.resolve(channel.id);
          if (latest) void selectAndFocusComposer({ kind: 'channel', slug: latest.slug, threadId });
          else showToast('Channel unavailable');
        }
      };
      if (queued) {
        const targetIds = results.filter((row): row is QueuedDrop => !!row && 'channelSlug' in row).map(row => row.id);
        const retry = () => void flushOfflineQueue({ includeFailed: true, targetIds });
        if (queued.memoryOnly) warnMemoryOnly(queued, { retry, retryIds: targetIds });
        else if (queued.state === 'queued') showToast('Waiting to sync', jump);
        else showToast(queued.state === 'auth_required' ? "Couldn't save. Sign in to retry." :
          queued.lastError === unavailableDestination ? `Couldn't save. ${unavailableDestination}` : "Couldn't save", {
          actionLabel: 'Retry', onAction: retry, durationMs: 5000, retryIds: targetIds
        });
        confirmSaved(posted, queued.memoryOnly ? { summary: 'Keep this window open until all are saved.', retry, retryIds: targetIds, wrap: true }
          : queued.state === 'queued' ? { summary: `${targetIds.length} waiting to sync` }
          : { summary: `${targetIds.length} failed`, retry, retryIds: targetIds });
      } else if (posted.length) confirmSaved(posted);
      else showToast(deletedCaptureMessage);
    } catch (err) {
      if (isCurrent()) {
        if (direct && !threadId && !saved && !queued) stageDrop(posts[0].files, false);
        showToast(err instanceof Error ? err.message : 'Could not save capture', { durationMs: 5000 });
      }
    } finally {
      if (isCurrent()) {
        void refreshOfflineDrops();
        if (saved || queued?.lastError === unavailableDestination) refreshLive(reply?.id ?? null);
      }
      saving--;
      if (!saving) uploadProgress = null;
    }
    return saved;
  }

  function markDeviceSave({ id, channel_id, thread_id }: Item) {
    const others = freshDeviceSaves.filter(save => save.id !== id);
    freshDeviceSaves = [...others.slice(-199), { id, channel_id, thread_id }];
  }

  function reconcileSource(id: string, source?: Item) {
    recordPendingPinnedChange(pendingPinnedChanges, id, source, activeChannel?.id);
    pendingReplyChanges?.add(id);
    reconcileDragFiles(id, source);
    audioEngine.reconcileItem(id, source);
    incoming?.reconcile(id, source);
    const fresh = freshDeviceSaves.find(save => save.id === id);
    if (source && fresh && (source.channel_id !== fresh.channel_id || source.thread_id !== fresh.thread_id)) {
      markDeviceSave(source);
    }
    if (firstDrop?.id === id) firstDrop = source ?? null;
    if (selectedPosts.some(post => post.id === id)) {
      selectedPosts = selectedPosts.flatMap(post => post.id !== id ? [post] : source ? [source] : []);
    }
    if (selectedAttachments.some(file => file.item_id === id)) {
      const byId = new Map(source?.attachments?.map(file => [file.id, file]));
      selectedAttachments = selectedAttachments.flatMap(file => file.item_id !== id ? file : byId.get(file.id) ?? []);
      if (!selectedAttachments.some(file => file.id === lastSelectedAttId)) lastSelectedAttId = selectedAttachments.at(-1)?.id ?? null;
    }
    if (lightboxEntry?.att.item_id === id) {
      const opened = lightboxEntry.att;
      const fresh = source?.attachments?.find((att) => att.id === opened.id);
      if (!fresh) lightboxEntry = null;
      else if (source && (fresh.kind === 'video' || fresh.filename !== opened.filename)) {
        lightboxEntry = { ...lightboxEntry, att: fresh, item: source };
      }
    }
    if (inspectedTarget?.item.id === id) inspectedTarget = source ? refreshInspection(inspectedTarget, source) : null;
    if (hasShelfSource($shelf, id)) {
      const failed = () => showToast('Could not update shelf');
      if (source) shelf.queueSource(source, failed);
      else void shelf.reconcile(id).catch(failed);
    }
    const target = source && { ...source, refs: undefined };
    function refreshRefs(rows: Item[]) {
      const pointsHere = (row: Item) => row.refs?.some(ref => ref.relation !== 'copy' && ref.target_item_id === id);
      if (!rows.some(pointsHere)) return rows;
      return rows.map((row) => !pointsHere(row) ? row : {
        ...row, refs: row.refs?.map((ref) => ref.target_item_id === id ? { ...ref, target } : ref)
      });
    }
    items = refreshRefs(items);
    threadReplies = refreshRefs(threadReplies);
    pinnedItems = refreshRefs(pinnedItems);
  }

  function itemForFeed(it: Item, nav: Exclude<NavTarget, { kind: 'view' }>): Item | null {
    return matchFeedItem(it, nav, { typeFilter, dateFilter: resolvedDateFilter, activeChannelId: activeChannel?.id, device });
  }

  function scheduleSavedViewRefresh() {
    clearTimeout(savedViewRefresh);
    savedViewRefresh = setTimeout(() => {
      if (activeNav.kind === 'view') void loadFeed(activeNav, { silent: true });
    }, 80);
  }

  function receiveCopy(it: Item) {
    // A new post in another thread cannot replace a row in the current channel.
    if (activeNav.kind === 'channel' && !itemForFeed(it, activeNav) &&
        !(activeReplyThreadId && activeReplyThreadId === it.thread_id)) {
      invalidateFeeds(it);
      return;
    }
    upsertLocalItem(it);
  }

  function upsertLocalItem(it: Item) {
    localDayRollover.sync();
    if (trashSync.isItemDeleted(it)) return false;
    if (inspectedPost({ item: it }, items, semanticItems, pinnedItems, threadReplies) !== it ||
        (inspectedItem?.id === it.id && olderItem(it, inspectedItem)) ||
        (activeReplyParent?.id === it.id && olderItem(it, activeReplyParent))) return false;
    it = currentChannels.item(it);
    trashSync.observeItem(it);
    itemWrites.observe(it);
    composerDrafts.observeLiveItems([it]);
    if (activeReplyParent?.id === it.id) activeReplyParent = it;
    reconcileSource(it.id, it);
    invalidateFeeds(it);
    if (activeArena?.parent.id === it.id) {
      const current = arenaCollections(it).find((c) => c.slug === activeArena?.collection.slug);
      if (current) activeArena = { ...activeArena, parent: it, collection: current };
    }
    const archivedBlock = Boolean(it.thread_id && it.actor_id === 'system:arena');
    if (activeNav.kind === 'view') {
      // Only the saved search can resolve all its file filters on an updated post.
      scheduleSavedViewRefresh();
    } else {
      const change = itemForFeed(it, activeNav);
      if (change) feedError = null;
      pendingFeedChanges?.set(it.id, change);
      historyChanges?.set(it.id, change);
      scheduleFeedCount();
      items = applyFeedChange(items, it.id, change);
    }

    if (!archivedBlock && activeReplyThreadId && it.thread_id === activeReplyThreadId) {
      const ridx = threadReplies.findIndex((x) => x.id === it.id);
      if (ridx >= 0) {
        threadReplies = threadReplies.map((x) => (x.id === it.id ? it : x));
      } else {
        threadReplies = [...threadReplies, it].sort(compareCaptures);
      }
    } else if (activeReplyThreadId) {
      threadReplies = threadReplies.filter((row) => row.id !== it.id);
    }

    if (pinnedDrawerOpen && activeChannel) applyPinned(applyPinnedItemChange(pinnedState(), it, activeChannel.id));

    if (readerLink && readerLink.item_id === it.id) {
      const freshLink = it.links?.find((entry) => entry.id === readerLink?.id);
      if (freshLink) readerLink = freshLink;
    }
    return true;
  }

  function handleItemsRemoved(ids: Iterable<string>) {
    const removed = new Set(ids);
    composerDrafts.removedItems(removed);
    for (const id of removed) removeItemFromViews(id);
  }

  function removeItemFromViews(itemId: string) {
    itemWrites.remove(itemId);
    noteEditor.remove(noteDraftKey(activeLibraryId, itemId));
    freshDeviceSaves = freshDeviceSaves.filter(save => save.id !== itemId);
    undo.forget('revision:clip:' + itemId);
    if (recallId === itemId) recallId = undefined;
    reconcileSource(itemId);
    if (readerLink?.item_id === itemId) readerLink = null;
    cancelLiveRead(itemId);
    invalidateFeeds();
    pendingFeedChanges?.set(itemId, null);
    historyChanges?.set(itemId, null);
    scheduleFeedCount();
    items = applyFeedChange(items, itemId, null);
    threadReplies = threadReplies.filter((x) => x.id !== itemId);
    applyPinned(removePinnedItem(pinnedState(), itemId));
    delete downloads[itemId];
    if (activeArena?.parent.id === itemId) activeArena = null;
    else arenaViewRef?.refresh();
    if (activeTabDumpId === itemId) {
      activeTabDumpId = null;
    } else if (activeTabDumpId) {
      scheduleTabDumpRefresh();
    }
    if (activeReplyParent?.id === itemId) {
      activeReplyParent = null;
      activeReplyThreadId = null;
      threadReplies = [];
    }
    if (lightboxEntry?.item.id === itemId) {
      lightboxEntry = null;
    }
    if (focusedItemId === itemId) {
      focusedItemId = null;
    }
  }

  function handleContainerRemoved(ev: Pick<WSEvent, 'type' | 'channel_id' | 'thread_id' | 'payload'>) {
    const channel = ev.type === 'channel.deleted';
    if (!channel && ev.thread_id) composerDrafts.removedThread(ev.thread_id, capture);
    const removed = (row: Pick<Item, 'channel_id' | 'thread_id'>) =>
      channel ? row.channel_id === ev.channel_id : row.thread_id === ev.thread_id;
    const visible = [
      ...items, ...pinnedItems, ...threadReplies, activeReplyParent, inspectedItem, lightboxEntry?.item, firstDrop,
      ...shelfSources($shelf).map(entry => entry.item)
    ];
    const ids = new Set<string>();
    for (const row of visible) {
      if (!row) continue;
      if (removed(row)) ids.add(row.id);
      for (const ref of row.refs ?? []) {
        if (ref.target && removed(ref.target)) ids.add(ref.target.id);
      }
      if (!channel && ev.thread_id && row.reply_thread_id === ev.thread_id) refreshLive(row.id);
    }
    incoming?.removeWhere(removed);
    audioEngine.removeContainer(channel ? { channelId: ev.channel_id } : { threadId: ev.thread_id });
    freshDeviceSaves = freshDeviceSaves.filter(save => !removed(save));
    handleItemsRemoved(ids);
    if (!channel && ev.thread_id === activeReplyThreadId) {
      repliesRequestSeq++;
      activeReplyParent = null;
      activeReplyThreadId = null;
      threadReplies = [];
    }
    recentRevision++;
    const deletedSlug = channels.find((ch) => ch.id === ev.channel_id)?.slug ?? ev.payload?.slug;
    const removedNav = (nav: NavTarget) => nav.kind === 'channel' &&
      (channel ? nav.slug === deletedSlug : !!ev.thread_id && nav.threadId === ev.thread_id);
    const remaining = channels.filter((c) => c.id !== ev.channel_id);
    function fallback(nav: NavTarget): NavTarget {
      if (!channel && nav.kind === 'channel') return { kind: 'channel', slug: nav.slug };
      return defaultNavigation(remaining);
    }
    navigation.rewrite((entry) => {
      if (!removedNav(entry.activeNav)) return entry;
      const nav = fallback(entry.activeNav);
      return { ...workspaceState(nav, 'stream', activeLibraryId), activeNav: nav, quickFind: entry.quickFind, scrollTop: 0, focusedItemId: null };
    });
    const removedActive = removedNav(activeNav);
    if (channel) {
      closeContextMenu();
      channelRevision++;
      replaceChannels(remaining);
    }
    if (removedActive) {
      pinnedDrawerOpen = false;
      pinnedRequestSeq++;
      if (!channel) activeNav = fallback(activeNav);
      applyWorkspace(workspaceState(activeNav, 'stream', activeLibraryId));
      items = [];
      void loadFeed(activeNav);
    }
  }

  // Keep rapid submissions in order so an older response cannot replace newer chips.
  let tagUpdates = Promise.resolve();
  function changeTags(target: Item, add: string[], remove: string[] = [], file?: Attachment) {
    const revision = connectionRevision;
    tagUpdates = tagUpdates.then(async () => {
      if (revision !== connectionRevision) return;
      const updated = await itemWrites.save(target.id, file
        ? modifyAttachmentTags(file.id, add, remove)
        : modifyItemTags(target.id, add, remove));
      if (!updated || revision !== connectionRevision) return;
      if (remove.length) {
        offerUndo(`Removed #${remove.join(', #')}`, async () => {
          if (revision !== connectionRevision) return;
          const restored = await itemWrites.save(target.id, file
            ? modifyAttachmentTags(file.id, remove, [])
            : modifyItemTags(target.id, remove, []));
          if (restored) refreshLive(null);
        });
      }
      refreshLive(null);
    }).catch(() => {
      if (revision === connectionRevision) offerFilingRetry('Could not update tags', () => changeTags(target, add, remove, file));
    });
  }

  function removeAttachmentTag(item: Item, file: Attachment, tag: string) {
    changeTags(item, [], [tag], file);
  }

  async function tagSelectedItems(
    tags: string[], editor: SelectionTagEditor | null = null,
    files = selectedAttachments, posts = selectedPosts
  ) {
    if (editor?.saving || (!files.length && !posts.length)) return;
    const draft = editor?.draft;
    if (editor) editor.saving = true;
    const revision = connectionRevision;
    let filesSaved = false;
    let affected = 0;
    try {
      if (files.length) affected += (await batchItems({ action: 'tag', attachment_ids: files.map(file => file.id), add_tags: tags })).affected;
      if (revision !== connectionRevision) return;
      filesSaved = files.length > 0;
      for (const id of new Set(files.map(file => file.item_id))) refreshLive(id);
      if (posts.length) affected += (await batchItems({ action: 'tag', item_ids: posts.map(post => post.id), add_tags: tags })).affected;
      if (revision !== connectionRevision) return;
      for (const post of posts) refreshLive(post.id);
      refreshLive(null);
      if (editor && selectionTag === editor) selectionTag = null;
      showToast(`Tagged ${affected} ${posts.length ? (affected === 1 ? 'item' : 'items') : (affected === 1 ? 'file' : 'files')}`);
    } catch {
      if (revision !== connectionRevision) return;
      const message = filesSaved
        ? `Tagged ${affected} ${affected === 1 ? 'file' : 'files'}. Could not tag posts.`
        : 'Could not tag selected items';
      offerFilingRetry(message, () => {
        const unchanged = editor === selectionTag && editor?.draft === draft;
        void tagSelectedItems(tags, unchanged ? editor : null, filesSaved ? [] : files, posts);
      });
    } finally {
      if (editor) editor.saving = false;
    }
  }

  function offerFilingRetry(message: string, retry: () => void) {
    const revision = connectionRevision;
    showToast(message, {
      actionLabel: 'Retry', durationMs: 10000,
      onAction: () => { if (revision === connectionRevision) retry(); }
    });
  }

  async function handleTogglePin(target: Item) {
    const revision = connectionRevision;
    const pinned = !target.pinned;
    const wasLoadedInPinned = pinnedDrawerOpen && pinnedItems.some((x) => x.id === target.id);
    try {
      const updated = await itemWrites.save(target.id, updateItem(target.id, { pinned }));
      if (!updated || revision !== connectionRevision) return;
      void refreshBootstrap();
      if (pinnedDrawerOpen && activeChannel && !pinned && !wasLoadedInPinned && updated.channel_id === activeChannel.id && pinTotal !== null) {
        pinTotal = Math.max(pinnedItems.length, pinTotal - 1);
      }
    } catch {
      if (revision === connectionRevision) {
        offerFilingRetry(pinned ? 'Could not pin post' : 'Could not unpin post', () => void handleTogglePin(target));
      }
    }
  }

  let savedViewRefresh: ReturnType<typeof setTimeout> | undefined;
  const interruptedReads = new Set<string | null>();
  // The null key represents the sidebar bootstrap shared by all item updates.
  const liveReads = new Map<string | null, {
    controller: AbortController;
    timer: ReturnType<typeof setTimeout>;
    dirty: boolean;
    replyThreadId?: string;
  }>();

  function cancelLiveRead(id: string | null) {
    interruptedReads.delete(id);
    const read = liveReads.get(id);
    if (!read) return;
    clearTimeout(read.timer);
    read.controller.abort();
    liveReads.delete(id);
  }

  function cancelLiveRefresh() {
    itemWrites.clear();
    interruptedReads.clear();
    clearTimeout(countTimer);
    countRequest?.abort();
    cancelHistory();
    clearTimeout(savedViewRefresh);
    for (const id of liveReads.keys()) cancelLiveRead(id);
  }

  function refreshLive(id: string | null) {
    const active = liveReads.get(id);
    if (active) {
      active.dirty = true;
      return;
    }
    // Adjacent socket messages share a read. Events during that read require one more pass.
    const controller = new AbortController();
    const { signal } = controller;
    const read = { controller, timer: setTimeout(run, 1), dirty: false };
    liveReads.set(id, read);

    async function run() {
      do {
        read.dirty = false;
        interruptedReads.delete(id);
        if (id === null) {
          const boot = await refreshBootstrap(signal, CONNECT_RETRY_DELAYS_MS);
          if (!boot && !signal.aborted && isOffline) interruptedReads.add(null);
        } else {
          try {
            const fresh = await retryTransient(() => fetchItem(id, signal), {
              delaysMs: CONNECT_RETRY_DELAYS_MS, signal, shouldContinue: () => !read.dirty
            });
            if (!signal.aborted && !read.dirty) upsertLocalItem(fresh);
          } catch (error) {
            if (!signal.aborted && isRetryableConnectError(error)) interruptedReads.add(id);
          }
        }
      } while (read.dirty && !signal.aborted);
      if (liveReads.get(id) === read) liveReads.delete(id);
    }
  }

  async function handleWSEvent(ev: WSEvent) {
    if (ev.seq > latestSeq) latestSeq = ev.seq;
    itemWrites.event(ev);
    const trashEv = trashSync.observeEvent(ev);
    if (trashEv.forgetUndoKeys.length) forgetUndoKeys(trashEv.forgetUndoKeys);
    if (ev.type === 'trash.updated' || ev.type === 'item.deleted' || ev.type === 'item.updated' ||
        (ev.type === 'item.created' && (trashCount || trashOpen || ev.restored))) scheduleTrashRefresh();

    if (ev.type === 'usage.updated') {
      notifyUsageChanged();
      if (activeNav.kind === 'view' && parseSearchFilters(activeNav.view.query).filters.some(
        filter => filter.kind === 'used' || filter.kind === 'action'
      )) scheduleSavedViewRefresh();
      return;
    }
    if (ev.type === 'clipboard.handoff') {
      if (liveArrival(ev, device, clientId) && ev.item_id === ev.payload.item_id) incoming?.handoff(ev.payload);
      return;
    }
    const created = ev.type === 'item.created' && !ev.restored;
    const newCapture = created && !ev.replayed;
    if (newCapture && ev.item_id && ev.item_id === ev.payload?.id) {
      if (liveArrival(ev, device, clientId)) {
        incoming?.arrive(ev.payload);
        if (!recentView && ev.actor_id !== 'system:arena') markDeviceSave(ev.payload);
      }
      if (inTauri && emptyBeforeSave && firstRun.fromQuickCapture(ev.client_id)) {
        confirmedCapture(true, ev.payload);
      }
    }
    if (pairedDevice && !firstDrop) firstDrop = pairingArrival(ev, pairedDevice.id, clientId);

    if (ev.type === 'status.updated' || ev.type === 'storage.updated') {
      if (
        ev.type === 'status.updated' &&
        ev.payload &&
        typeof ev.payload === 'object' &&
        'hub' in ev.payload &&
        'storage' in ev.payload &&
        'tailscale' in ev.payload
      ) {
        const nextStatus = ev.payload as StatusResponse;
        if (!activeLibraryId || !nextStatus.hub?.library_id || nextStatus.hub.library_id === activeLibraryId) {
          statusInfo = nextStatus;
          if (nextStatus.hub?.media_tools_ready) mediaToolsError = null;
        }
      }
      refreshStatus(false);
      if (ev.type === 'storage.updated') {
        void refreshOfflinePins();
      }
      return;
    }

    if (ev.type === 'storage.migration') {
      const next = (ev.payload ?? null) as StorageMigrationState | null;
      const prevPhase = storageMigration?.phase;
      storageMigration = next && next.phase !== 'idle' ? next : null;
      if (next?.phase === 'completed' && prevPhase !== 'completed') {
        void refreshStatus(true);
        showToast('Files moved and verified');
      } else if (next?.phase === 'failed' && prevPhase !== 'failed') {
        showToast(next.error || 'Storage migration paused');
      }
      return;
    }

    if (ev.type === 'backup.updated') {
      if (ev.payload && typeof ev.payload === 'object') {
        liveBackupStatus = ev.payload as BackupStatus;
      }
      return;
    }

    function handleImportRolledBack(batch: ImportBatch) {
      const candidates = [
        ...items, ...pinnedItems, ...threadReplies, ...selectedPosts,
        activeReplyParent, inspectedItem, lightboxEntry?.item, firstDrop,
        ...shelfSources($shelf).map((e) => e.item), ...audioEngine.trackedItems()
      ];
      const rolledBackIds = collectRolledBackItemIds(batch, candidates);
      trashSync.recordRemovedItems(rolledBackIds, ev.seq, ev.timestamp);
      handleItemsRemoved(rolledBackIds);
      for (const thread_id of batch.rollback?.removed_thread_ids ?? []) handleContainerRemoved({ type: 'thread.deleted', thread_id });
      for (const channel_id of batch.rollback?.removed_channel_ids ?? []) handleContainerRemoved({ type: 'channel.deleted', channel_id });
      scheduleTrashRefresh();
    }

    if (applyImportWSEvent(ev, {
      onBatch: (b) => { activeImport = mergeActiveImportBatch(activeImport, b); },
      onRolledBack: handleImportRolledBack,
      onRefresh: () => { invalidateFeeds(); scheduleSemanticRefresh(); void refreshBootstrap().then(() => loadFeed(activeNav)); },
      onToast: showToast
    })) return;

    if (ev.type === 'library.handoff') {
      const next = (ev.payload ?? null) as HandoffState | null;
      const prevPhase = liveHandoff?.phase;
      liveHandoff = next && next.phase !== 'idle' ? next : null;
      if (next?.phase === 'completed' && prevPhase !== 'completed') {
        void refreshStatus(true);
        showToast('Library moved to destination hub');
      } else if (next?.phase === 'failed' && prevPhase !== 'failed') {
        showToast(next.error || 'Library move paused');
      }
      return;
    }

    if (ev.type === 'library.relocated') {
      const p = (ev.payload ?? {}) as { target_url?: string; relocated_to?: string };
      const target = p.target_url || p.relocated_to || '';
      if (target) {
        relocatedToOverride = target;
      }
      void refreshStatus(true);
      return;
    }

    if (ev.type === 'library.restored') {
      void handleLibraryRestored();
      return;
    }

    if (ev.type === 'pairing.requested') {
      const p = (ev.payload ?? {}) as Partial<PairingRequestedEvent>;
      if (p.id && p.verify_code) {
        pendingPairingRequest = {
          id: p.id,
          verify_code: p.verify_code,
          device_name: p.device_name || 'New device',
          device_kind: p.device_kind,
          device_platform: p.device_platform,
          transport: p.transport,
          tailscale_user: p.tailscale_user,
          expires_at: p.expires_at
        };
      }
      return;
    }

    if (ev.type === 'pairing.approved' || ev.type === 'pairing.denied') {
      if (pendingPairingRequest?.id === ev.payload?.pairing_id) pendingPairingRequest = null;
      return;
    }

    if (ev.type === 'device.paired' || ev.type === 'device.revoked') {
      devicesRefreshNonce += 1;
      if (ev.type === 'device.paired') {
        if (!ev.replayed && ev.payload?.state === 'connected' && ev.payload.device?.id && pairedDevice?.id !== ev.payload.device.id) {
          pairedDevice = ev.payload.device;
          firstDrop = null;
        }
        const pairingId = (ev.payload as { pairing_id?: string } | undefined)?.pairing_id;
        if (pairingId && pendingPairingRequest?.id === pairingId) {
          pendingPairingRequest = null;
        }
      } else if (pairedDevice && pairedDevice.id === ev.payload?.id) {
        pairedDevice = firstDrop = null;
      }
      return;
    }

    if (ev.type === 'xdl.started' || ev.type === 'xdl.finished') {
      updateDownloads(downloads, ev);
      if (ev.type === 'xdl.finished') {
        const p = (ev.payload ?? {}) as { platform?: string; platform_label?: string; status?: string; error?: string };
        if (p.status === 'failed' && p.platform === 'arena' && p.error && (viewMode === 'grid' || activeArena)) {
          showToast(sanitizeDownloadError(p.error, p.platform_label || 'Are.na'));
        }
      }
      return;
    }

    if (ev.type === 'xdl.missing_tool') {
      updateDownloads(downloads, ev);
      const p = (ev.payload ?? {}) as {
        tool?: string;
        platform?: string;
        platform_label?: string;
        item_id?: string;
      };
      const notice = legacyMissingToolNotice(p);
      const targetItemId = p.item_id || ev.item_id;
      showToast(notice.message, {
        actionLabel: notice.actionLabel,
        onAction: () => {
          handleInstallMediaTools({ retryItemId: targetItemId });
        },
        durationMs: 12000
      });
      return;
    }

    if (ev.type === 'prefs.updated') {
      if (ev.payload && typeof ev.payload === 'object') {
        applyPrefsObject(ev.payload as UserPrefs);
      } else {
        refreshPrefs();
      }
      return;
    }

    if (ev.type === 'views.updated') {
      invalidateFeeds();
      scheduleSemanticRefresh();
      if (Array.isArray(ev.payload)) {
        replaceSavedViews(ev.payload as SavedView[]);
      } else {
        const viewsAtStart = viewRevision;
        listSavedViews()
          .then((v) => { if (viewRevision === viewsAtStart) replaceSavedViews(v); })
          .catch(() => refreshBootstrap());
      }
      return;
    }

    if (ev.type === 'rules.updated') {
      if (!rulesSync.observeEvent(ev) && !Array.isArray(ev.payload)) refreshBootstrap();
      return;
    }

    if (ev.type === 'themes.updated') {
      if (Array.isArray(ev.payload)) {
        await themeController.applyCatalogUpdate(ev.payload as CustomThemeMeta[], { cacheBust: true });
      } else {
        await refreshCustomThemesList();
      }
      return;
    }

    if (ev.type === 'agent.status') {
      const p = ev.payload as { agent?: string; status?: string };
      if (p?.status === 'working' && ev.channel_id) {
        agentStatus = { agent: p.agent || 'agent', status: p.status, channel_id: ev.channel_id };
      } else {
        agentStatus = null;
      }
      return;
    }

    if (ev.type === 'channels.reordered') {
      applyReorder(ev);
      return;
    }

    if (ev.type === 'channel.merged' && ev.payload?.target_channel?.id) {
      const merged = ev.payload as ChannelMergedEvent;
      const mergedSources = new Set(merged.source_ids ?? merged.merged_channels?.map((m) => m.id) ?? []);
      const matchesSubmittingModal = Boolean(
        pendingMergeChannels?.length &&
        pendingMergeChannels.every((ch) => mergedSources.has(ch.id)) &&
        ev.client_id === clientId &&
        (mergeModalRef?.isSubmitting() || !ev.replayed)
      );
      if (matchesSubmittingModal) {
        pendingMergeChannels = null;
      }
      await applyChannelMerged(merged, {
        seq: ev.seq,
        fromLocalAction: matchesSubmittingModal,
        navigate: matchesSubmittingModal
      });
      if (matchesSubmittingModal) {
        const count = merged.merged_channels?.length ?? merged.source_ids?.length ?? 2;
        showToast(`Merged ${count} channels into ${channelLabel(merged.target_channel)}`);
      } else if (!ev.replayed && ev.client_id !== clientId && !toast?.actionLabel) {
        const count = merged.merged_channels?.length ?? merged.source_ids?.length ?? 2;
        showToast(`Merged ${count} channels into ${channelLabel(merged.target_channel)}`);
      }
      return;
    }

    if (ev.type === 'channel.updated' && ev.payload?.id && ev.payload?.slug) {
      channelRedirects = clearSlugRedirect(channelRedirects, ev.payload.slug);
      if (!(ev.client_id === clientId && pendingStyleEdits.has(`ch:${ev.payload.id}`))) {
        applyChannelUpdate(ev.payload);
      }
      if (ev.payload.old_slug && !ev.replayed && ev.client_id !== clientId && !toast?.actionLabel &&
          channels.some((c) => c.id === ev.payload.id && c.slug === ev.payload.slug)) {
        showToast(`Renamed to ${channelLabel(ev.payload)}`);
      }
      return;
    }

    if (ev.type === 'categories.updated') {
      const hasPendingCatEdit = Array.from(pendingStyleEdits.keys()).some((k) => k.startsWith('cat:'));
      if (Array.isArray(ev.payload) && !(ev.client_id === clientId && hasPendingCatEdit)) {
        categories = ev.payload as Category[];
      }
      refreshLive(null);
      return;
    }

    if (ev.thread_id && ev.type === 'thread.created' && ev.payload?.parent_item_id) {
      const parentId = ev.payload.parent_item_id;
      // A first reply can arrive before its parent is in the feed.
      const pending = liveReads.get(parentId);
      if (pending) {
        pending.replyThreadId = ev.thread_id;
        pending.dirty = true;
      }
      const parent = activeReplyParent?.id === parentId ? activeReplyParent : items.find((row) => row.id === parentId);
      if (parent) {
        const updated = { ...parent, reply_thread_id: ev.thread_id };
        if (activeReplyParent?.id === parentId) {
          activeReplyThreadId = ev.thread_id;
          activeReplyParent = updated;
        }
        upsertLocalItem(updated);
      }
    }
    if (ev.thread_id && (ev.type === 'item.created' || ev.type === 'item.deleted')) {
      const parent = activeReplyThreadId === ev.thread_id && activeReplyParent
        ? activeReplyParent : items.find((row) => row.reply_thread_id === ev.thread_id);
      if (parent) refreshLive(parent.id);
      else {
        for (const read of liveReads.values()) {
          if (read.replyThreadId === ev.thread_id) read.dirty = true;
        }
      }
    }
    if (
      ev.type === 'channel.created' ||
      ev.type === 'channel.updated' ||
      ev.type === 'channel.deleted' ||
      ev.type === 'thread.created' ||
      ev.type === 'thread.deleted'
    ) {
      if (ev.type === 'channel.created' && ev.payload?.slug) {
        channelRedirects = clearSlugRedirect(channelRedirects, ev.payload.slug);
      }
      invalidateFeeds();
      scheduleSemanticRefresh();
      if (ev.type === 'channel.deleted' || ev.type === 'thread.deleted') handleContainerRemoved(ev);
      refreshLive(null);
      return;
    }

    if (ev.item_id && (ev.type.startsWith('item.') || ev.type.startsWith('attachment.'))) {
      const parent = ev.thread_id ? arenaParents.get(ev.thread_id) : undefined;
      const origin = ev.payload?.actor_id === 'system:arena' && ev.payload.metadata?.arena_parent_id;
      if (activeArena && (parent?.id === activeArena.parent.id || origin === activeArena.parent.id ||
        ev.item_id === activeArena.parent.id)) arenaViewRef?.refresh();
      if (ev.type === 'item.updated' && typeof origin === 'string') refreshLive(origin);
      if (parent && (ev.type === 'item.deleted' || (ev.type === 'attachment.ready' &&
        arenaCollections(parent).some((c) => c.preview_attachment_ids.includes(ev.payload?.attachment_id))))) {
        refreshLive(parent.id);
      }
      // Each import already publishes a coalesced parent update for the feed.
      if ((parent && ev.type.startsWith('attachment.')) || (ev.type === 'item.created' && ev.actor_id === 'system:arena')) {
        if (!items.some((item) => item.id === ev.item_id) && inspectedTarget?.item.id !== ev.item_id) return;
      }
      recentRevision++;
    }
    if (ev.type === 'item.deleted' && ev.item_id) {
      if (!trashEv.staleDeletion) handleItemsRemoved([ev.item_id]);
      scheduleSemanticRefresh();
      refreshLive(null);
      return;
    }

    if (
      ev.item_id &&
      (ev.type === 'item.created' ||
        ev.type === 'item.updated' ||
        ev.type === 'item.tagged' ||
        ev.type === 'attachment.ready' ||
        ev.type === 'attachment.indexed' ||
        ev.type === 'attachment.added' ||
        ev.type === 'attachment.deleted' ||
        ev.type === 'link.ready')
    ) {
      localDayRollover.sync();
      scheduleSemanticRefresh();
      if (activeTabDumpId) {
        scheduleTabDumpRefresh();
      }
      if (created && ev.client_id !== clientId && feedViewportEl &&
          !atLatest(feedViewportEl) && !items.some(item => item.id === ev.item_id) &&
          (activeNav.kind === 'view' || !ev.payload || itemForFeed(ev.payload, activeNav))) {
        feedScroll.release();
        arrivals = [...arrivals.slice(-199), ev.item_id];
      }
      if (newCapture && ev.payload?.id === ev.item_id &&
          (ev.payload as Item).refs?.some(ref => ref.relation === 'copy')) {
        receiveCopy(ev.payload);
      } else refreshLive(ev.item_id);
      if (ev.actor_id !== 'system:arena' && (ev.type === 'item.created' || ev.type === 'item.updated' || ev.type === 'item.tagged')) {
        refreshLive(null);
      }
    }
  }

  async function openReplyThread(item: Item, target?: Item) {
    const reqSeq = ++repliesRequestSeq;
    closeDrawers();
    composerDrafts.observeLiveItems([item]);
    activeReplyParent = item;
    void tick().then(() => {
      if (reqSeq === repliesRequestSeq) threadDrawerRef?.focus();
    });
    repliesError = null;
    threadReplies = [];
    replyPage = {};
    activeReplyThreadId = item.reply_thread_id ?? null;
    if (!item.reply_thread_id) {
      replyLoad?.abort();
      loadingReplies = false;
      return;
    }
    await loadReplyPage(item, { around: target?.id }, reqSeq);
  }

  async function loadReplyPage(item: Item, cursor: PageCursor, reqSeq = ++repliesRequestSeq) {
    const threadId = activeReplyThreadId;
    if (!threadId) return;
    replyLoad?.abort();
    replyLoad = new AbortController();
    loadingReplies = true;
    repliesError = null;
    const channel = item.channel_id || item.channel_slug;
    const changes = pendingReplyChanges = new Set<string>();
    try {
      if (!channel) throw new Error('This channel is unavailable.');
      const page = await fetchItemsPage({ channel, threadId, repliesOnly: true, cursor, limit: 100, sort: 'newest', signal: replyLoad.signal });
      if (reqSeq !== repliesRequestSeq || activeReplyParent?.id !== item.id) return;
      replyPage = drawerCursors(page, cursor, replyPage);
      threadReplies = mergeDrawerPage(page.items, threadReplies, changes, cursor)
        .sort(compareCaptures);
      repliesError = null;
    } catch (err) {
      if (reqSeq !== repliesRequestSeq) return;
      repliesError = err instanceof Error && err.message ? err.message : 'Unable to reach hub';
    } finally {
      if (pendingReplyChanges === changes) pendingReplyChanges = undefined;
      if (reqSeq === repliesRequestSeq) {
        loadingReplies = false;
      }
    }
  }

  function resumeReplyInThread(draft: Draft, parent: Item) {
    const same = activeReplyParent?.id === parent.id;
    if (!same) void openReplyThread(parent);
    composerDrafts.resumeReply(draft, parent, same ? activeReplyThreadId : (parent.reply_thread_id ?? null));
    void tick().then(() => threadDrawerRef?.focus());
  }

  async function handleSendReply(posts: CapturePost[]) {
    const parent = activeReplyParent;
    if (!parent || !replyDraft) return 0;
    sendingReplies++;
    try {
      const channel = currentChannels.resolve(parent.channel_id, parent.channel_slug);
      return await saveToChannel(posts, channel, activeReplyThreadId, false, replyDraft, parent);
    } finally {
      sendingReplies--;
    }
  }

  async function handleCreateStandaloneThread(e: SubmitEvent) {
    e.preventDefault();
    const form = threadForm;
    if (!activeChannel || !form) return;
    const channelId = activeChannel.id;
    const revision = connectionRevision;
    const element = e.currentTarget as HTMLFormElement;
    if (!channelsAreCurrent()) return showToast('Reconnect to your library before saving.');
    const created = await submitName(form, async title => {
      const thread = await createThread(channelId, { title });
      if (revision === connectionRevision) await refreshBootstrap();
      return thread;
    });
    if (!created || form !== threadForm || revision !== connectionRevision) return;
    const focused = element.contains(document.activeElement) || document.activeElement === document.body;
    threadForm = undefined;
    if (!focused || activeChannel?.id !== channelId) return;
    const channel = currentChannels.resolve(channelId);
    if (channel) await selectAndFocusComposer({ kind: 'channel', slug: channel.slug, threadId: created.result.id });
    else showToast('The original channel is unavailable.');
  }

  async function handleGlobalApprovePairing() {
    const req = pendingPairingRequest;
    if (!req || globalPairingBusy) return;
    globalPairingBusy = true;
    try {
      const res = await approvePairingSession(req.id);
      pendingPairingRequest = { ...req, approved_device: res.device };
      addDeviceOpen = true;
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Could not approve pairing');
    } finally {
      globalPairingBusy = false;
    }
  }

  async function handleGlobalDenyPairing() {
    const req = pendingPairingRequest;
    if (!req || globalPairingBusy) return;
    globalPairingBusy = true;
    try {
      await denyPairingSession(req.id);
      pendingPairingRequest = null;
      showToast('Pairing request denied');
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Could not deny pairing');
    } finally {
      globalPairingBusy = false;
    }
  }

  function openSettings(tab: SettingsTab = 'general') {
    updatesRequest = 0;
    settingsTab = tab;
    settingsOpen = true;
  }

  function openUpdates(check = false) {
    if (autoOpenedOnboarding) onboardingOpen = autoOpenedOnboarding = false;
    settingsTab = 'general';
    settingsOpen = true;
    updatesRequest++;
    if (check || !$updates.result) void updates.check();
  }

  async function loadQuickFind() {
    try {
      QuickFind = (await import('./components/QuickFind.svelte')).default;
    } catch {
      if (quickFind) {
        goBack();
        showToast('Could not load Quick Find. Please reload and try again.');
      }
    }
  }

  $effect(() => {
    if (quickFind && !QuickFind) void loadQuickFind();
  });

  function openQuickFind(scopeSlug: string | null = null, initialQuery = '', image: Attachment | null = null) {
    const before = captureNavigation();
    quickFindImage = image;
    quickFind = { open: true, scope: scopeSlug, query: initialQuery, highlightedId: null };
    navigation.push(before);
  }

  async function openChannelFind() {
    openQuickFind(activeChannel?.slug);
    if (channels.length || (!openingDefault && activeNav.kind !== 'channel')) return;
    const search = quickFind;
    const hub = getEffectiveHubUrl();
    const list = await fetchChannels().catch(() => []);
    if (!search || quickFind !== search || hub !== getEffectiveHubUrl()) return;
    const nav = activeNav;
    const available = channels.length ? channels : list;
    const channel = (nav.kind === 'channel' && available.find(c => c.slug === nav.slug)) || permanentDestination(available);
    if (channel) quickFind = { ...(quickFindRef?.snapshot() ?? search), scope: channel.slug };
  }

  function goBack() {
    navigation.go(-1);
  }

  function handleHistoryKey(e: KeyboardEvent) {
    const direction = historyDirection(e, hotkeys);
    if (!direction) return;
    if (e.altKey && (e.key === 'ArrowLeft' || e.key === 'ArrowRight') && e.target instanceof Element &&
        e.target.closest('[data-staged-file], [data-wzyrm-part="shelf"], [data-wzyrm-part="quick-find"]')) return;
    if (blocksWorkspaceInput('history')) {
      if (e.altKey || e.metaKey || e.ctrlKey) e.preventDefault();
      return;
    }
    if (navigation.go(direction)) {
      e.preventDefault();
      e.stopPropagation();
    }
  }

  function handleHistoryMouse(e: MouseEvent) {
    if (e.defaultPrevented || (e.button !== 3 && e.button !== 4)) return;
    if (blocksWorkspaceInput('history') || navigation.go(e.button === 3 ? -1 : 1)) e.preventDefault();
  }

  function stepFocusedItem(e: KeyboardEvent) {
    const viewport = feedViewportEl;
    const key = navigationKey(e);
    if (!viewport || !key || (key !== 'ArrowDown' && key !== 'ArrowUp' &&
        !(viewMode === 'grid' && (key === 'ArrowLeft' || key === 'ArrowRight')))) return;
    if (e.target !== document.body && e.target instanceof Element &&
        !viewport.contains(e.target) && !e.target.closest('.view-switch')) return;
    const audition = viewMode === 'stream' && isAudioAuditionContext;
    const audioIds = audition && new Set(streamItems.filter(it => it.attachments?.some(a => a.kind === 'audio')).map(it => it.id));
    const rows = Array.from(viewport.querySelectorAll<HTMLElement>('[data-item-id]'))
      .filter(row => !audioIds || audioIds.has(row.dataset.itemId!));
    if (!rows.length) return;
    const direction = key === 'ArrowDown' || key === 'ArrowRight' ? 1 : -1;
    let index = rows.findIndex(row => row.contains(document.activeElement));
    if (index < 0) index = rows.findIndex(row => row.dataset.itemId === focusedItemId);
    if (index < 0) {
      const { top, bottom } = viewport.getBoundingClientRect();
      const visible = (row: HTMLElement) => {
        const rect = row.getBoundingClientRect();
        return rect.bottom > top && rect.top < bottom;
      };
      index = direction > 0 ? rows.findIndex(visible) : rows.length - 1 - [...rows].reverse().findIndex(visible);
      if (index < 0 || index >= rows.length) index = direction > 0 ? 0 : rows.length - 1;
    } else if (viewMode === 'grid' && (key === 'ArrowUp' || key === 'ArrowDown')) {
      index = gridNeighbor(rows, index, direction) ?? index;
    } else {
      index = Math.max(0, Math.min(index + direction, rows.length - 1));
    }
    e.preventDefault();
    feedScroll.release();
    const id = rows[index].dataset.itemId;
    const item = filteredItems.find(row => row.id === id);
    if (item) focusItem(item, rows[index].dataset.recentFile);
    if (audition) auditionNonce++;
    focusNearest(rows[index]);
  }

  function dismissWorkspace(e: KeyboardEvent) {
    return dismissLayer(e, [
      pendingMergeChannels && (() => {
        if (mergeModalRef) mergeModalRef.handleEscape();
        else pendingMergeChannels = null;
      }),
      pendingDeleteChannel && (() => { if (!deletingChannel) pendingDeleteChannel = null; }),
      tabDumpModalOpen && (() => tabDumpModalOpen = false),
      addDeviceOpen && (() => addDeviceOpen = false),
      onboardingOpen && (() => { onboardingOpen = autoOpenedOnboarding = false; }),
      settingsOpen && (() => { settingsOpen = false; storageInitialAction = 'none'; }),
      importModal.open && (() => { importModal = { open: false, batch: null }; }),
      (quickFind || lightboxEntry || readerLink) && goBack,
      !quietMode && mobileSidebarOpen && (() => mobileSidebar = null),
      !quietMode && threadForm && (() => { threadForm = undefined; }),
      !hiddenDrawer && (aroundAnchor || inspectedTarget || activeReplyParent || pinnedDrawerOpen) && closeDrawers,
      (semanticView ? semanticRef?.escapeLayer() : browseRef?.escapeLayer()),
      quietMode && toggleQuietMode,
      selectedIds.size > 0 && clearSelection,
      sidebarRef?.hasChannelSelection() && (() => { sidebarRef?.clearChannelSelection(); }),
      !!activeTabDumpId && (() => { if (!tabDumpViewRef?.clearSelection()) goBack(); }),
      activeArena && (() => { if (!arenaViewRef?.clearSelection()) goBack(); }),
      !!focusedItemId && (() => focusedItemId = null)
    ], true);
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (e.defaultPrevented || isCompositionKey(e)) return;
    const moving = ['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key);
    if (e.key === 'Tab' || moving) pointToPreview = false;
    if (e.key === 'Escape' && spacePreview.cancel()) {
      e.preventDefault();
      return;
    }
    if (auxiliaryWindow || isPairRoute || document.querySelector('dialog[open], [data-wzyrm-context-menu], [data-date-filter-popover], [data-outbox-popover]')) return;
    if (e.key === 'Escape') {
      if (draggingFiles) return;
      dismissWorkspace(e);
      return;
    }
    if (sidebarCoversWorkspace) {
      if (matchesHotkey(e, hotkeys.toggle_sidebar) || matchesHotkey(e, hotkeys.escape)) {
        e.preventDefault();
        if (!e.repeat) mobileSidebar = null;
      }
      return;
    }
    const editing = isEditing(e);
    const assigned = !editing && hasAssignedShortcut(e, hotkeys);
    if (!assigned && isTauri() && (e.metaKey || e.ctrlKey) && !e.altKey) {
      if (e.key === '=' || e.key === '+' || e.code === 'Equal' || e.code === 'NumpadAdd') {
        e.preventDefault();
        applyUiZoom(uiZoom + 0.1);
        return;
      }
      if ((e.key === '-' || e.code === 'Minus' || e.code === 'NumpadSubtract') && !e.shiftKey) {
        e.preventDefault();
        applyUiZoom(uiZoom - 0.1);
        return;
      }
      if ((e.key === '0' || e.code === 'Digit0' || e.code === 'Numpad0') && !e.shiftKey) {
        e.preventDefault();
        applyUiZoom(1.0);
        return;
      }
    }

    if (!assigned && !modalActive && browseRef && selectsCollection(e)) {
      e.preventDefault();
      if (!e.repeat) browseRef.selectAll();
      return;
    }

    if (!modalActive && isUndoShortcut(e, editing)) {
      const latest = $shelf.history.at(-1);
      if (latest && e.target instanceof Element && e.target.closest('[data-wzyrm-part="shelf"]')) {
        e.preventDefault();
        void shelf.restore(latest.id).then(() => { undo.forget('shelf:' + latest.id); showToast('Restored to shelf'); }).catch(err => showToast(err.message));
        return;
      }
      if (undo.current) {
        e.preventDefault();
        void performUndo();
        return;
      }
    }

    const drawerRow = focusedDrawerRow(e.target);
    if (drawerRow && !editing && !modalActive) {
      const keep = matchesHotkey(e, hotkeys.add_to_shelf);
      const inspect = !assigned && isPlainKey(e) && e.key.toLowerCase() === 'i';
      if (keep || inspect) {
        e.preventDefault();
        if (e.repeat) return;
        const item = drawerRow.around ? aroundDrawerRef?.itemById(drawerRow.around)
          : pinnedItems.find(row => row.id === drawerRow.pinned);
        if (!item) return;
        const file = item.attachments?.find(att => att.id === drawerRow.attachment);
        if (keep) void keepOnShelf(item, file);
        else {
          openInspector(item, file?.id);
          const target = inspectedTarget;
          void tick().then(() => {
            if (target !== inspectedTarget) return;
            document.querySelector<HTMLElement>('[data-wzyrm-part="inspector-drawer"]')?.focus({ preventScroll: true });
            focusedItemId = item.id;
          });
        }
        return;
      }
    }

    const threadItem = focusedThreadItem(e.target, activeReplyParent, threadReplies);
    const threadFile = threadItem && e.target instanceof HTMLElement
      ? threadItem.attachments?.find(file => file.id === (e.target as HTMLElement).dataset.previewId) : undefined;
    if (!editing && !modalActive && !inspectedTarget && !pinnedDrawerOpen && !activeArena &&
        matchesHotkey(e, hotkeys.add_to_shelf) &&
        !(e.target instanceof Element && e.target.closest('[data-wzyrm-part="shelf"]'))) {
      const focused = feedViewportEl?.querySelector<HTMLElement>('[data-preview-id]:focus');
      const hover = pointToPreview ? feedViewportEl?.querySelector<HTMLElement>('[data-preview-id]:hover') : null;
      const fileId = threadItem ? threadFile?.id : (focused || hover)?.dataset.previewId;
      const item = threadItem ?? (fileId
        ? (semanticView ? semanticItems : filteredItems).find(row => row.attachments?.some(att => att.id === fileId))
        : (semanticView ? semanticItems : filteredItems).find(row => row.id === (browseFile?.item_id ?? focusedItemId)));
      if (selectedEntries.length || item) {
        e.preventDefault();
        if (e.repeat) return;
        if (selectedEntries.length) void keepSelectionOnShelf();
        else if (threadItem) void keepOnShelf(threadItem, threadFile);
        else if (item) void keepOnShelf(item, fileId ? item.attachments?.find(att => att.id === fileId) : browseFile);
        return;
      }
    }

    const inFeed = e.target instanceof Node && feedViewportEl?.contains(e.target);
    if (!assigned && !threadItem && !editing && !modalActive && (!inspectedTarget || inFeed) && !pinnedDrawerOpen && audioBrowser?.handleKey(e)) {
      e.preventDefault();
      return;
    }
    if (!assigned && !editing && !modalActive && (!inspectedTarget || inFeed) && !pinnedDrawerOpen && !activeArena && !activeTabDumpId &&
        !threadItem && semanticView && semanticRef?.handleKey(e)) {
      e.preventDefault();
      return;
    }
    const inCollection = e.target instanceof Element && e.target.closest('[data-wzyrm-part="arena-collection"]');
    if (!assigned && activeArena && !modalActive && (!inspectedTarget || (inCollection && e.key.toLowerCase() !== 'i')) &&
        !pinnedDrawerOpen && arenaViewRef?.handleKey(e)) {
      e.preventDefault();
      return;
    }

    const inInspector = e.target instanceof Element && e.target.closest('[data-wzyrm-part="inspector-drawer"]');
    const space = !drawerRow && !assigned && e.key === ' ' && !e.shiftKey;
    const hover = space && pointToPreview && !inInspector && !threadItem
      ? feedViewportEl?.querySelector<HTMLElement>('[data-preview-id]:hover') : null;
    const previewKey = space && ((canPreviewWithSpace(e.target) && canPreviewWithSpace(document.activeElement)) ||
      (hover && e.target === document.activeElement && document.activeElement?.matches('[data-lens][aria-current]')));
    const tile = previewKey && !inInspector && !threadItem && feedViewportEl
      ? feedViewportEl.querySelector<HTMLElement>('[data-preview-id]:focus') || hover
      : null;
    if (!assigned && browseRef && !tile?.matches('[data-file-row]') && !modalActive && !e.altKey && !e.metaKey && !e.ctrlKey && e.target instanceof HTMLElement &&
        (!editing || e.target.matches('[data-file-row] input[type="checkbox"]'))) {
      const browsing = e.target.matches('body, [data-browse-target]') ||
        (moving && e.target.closest('[data-sheet-cell], [data-file-row], [data-browse-nav], .view-switch, nav[aria-label="Views"]'));
      if (browsing && browseRef.handleKey(e)) {
        e.preventDefault();
        return;
      }
    }

    if (
      previewKey &&
      !e.metaKey &&
      !e.ctrlKey &&
      !e.altKey &&
      !editing &&
      !document.activeElement?.closest('[role="dialog"]') &&
      !quickFind &&
      !settingsOpen &&
      !addDeviceOpen &&
      !onboardingOpen &&
      !tabDumpModalOpen &&
      !pendingMergeChannels &&
      !pendingDeleteChannel &&
      (!activeArena || lightboxEntry || readerLink) &&
      !activeTabDumpId
    ) {
      if (e.repeat) { e.preventDefault(); return; }
      if (lightboxEntry || readerLink) {
        e.preventDefault();
        goBack();
        return;
      }
      const id = inInspector ? inspectedTarget?.attachmentId : threadFile?.id ?? tile?.dataset.previewId;
      const focused = inInspector ? inspectedItem : threadItem || (id && streamItems.find(it => it.attachments?.some(file => file.id === id))) || toolbarItem;
      if (focused) {
        const files = matchedAttachments(focused);
        const audio = files.find((a) => a.kind === 'audio');
        const visual = focused.attachments?.find(a => a.id === id) ??
          files.find(a => a.kind !== 'audio' && selectedIds.has(a.id)) ??
          files.find(a => a.kind === 'image' || a.kind === 'video') ??
          files.find(a => a.kind === 'file' || a.kind === 'document');
        const readable = focused.links?.find(articleSource);

        if (!threadItem && !inInspector && isAudioAuditionContext && audio) {
          e.preventDefault();
          auditionToggleNonce += 1;
          return;
        }
        if (visual) {
          e.preventDefault();
          spacePreview.press({ att: visual, item: focused });
          return;
        }
        if (readable) {
          e.preventDefault();
          openReader(readable);
          return;
        }
        if (audio) {
          e.preventDefault();
          if (threadItem) spacePreview.press({ att: audio, item: threadItem });
          else auditionToggleNonce += 1;
          return;
        }
      }
    }

    // Inspector shortcut (`i` toggles right-side Metadata Inspector Drawer)
    if (
      !assigned && !drawerRow && e.key.toLowerCase() === 'i' &&
      !e.metaKey &&
      !e.ctrlKey &&
      !e.altKey &&
      !modalActive &&
      !editing &&
      (!activeArena || inspectedTarget) &&
      !activeTabDumpId
    ) {
      if (e.repeat) { e.preventDefault(); return; }
      if (inspectedTarget && (inInspector || !focusedItemId || inspectedTarget.item.id === focusedItemId)) {
        e.preventDefault();
        inspectedTarget = null;
        return;
      }
      const target = threadItem ?? toolbarItem;
      if (target) {
        e.preventDefault();
        openInspector(target, threadItem ? threadFile?.id : toolbarFile?.id);
        return;
      }
    }

    if (!assigned && !modalActive && !activeArena && !activeTabDumpId && !semanticView && !editing && e.key.startsWith('Arrow')) {
      stepFocusedItem(e);
      if (e.defaultPrevented) return;
    }

    for (const def of HOTKEY_DEFS) {
      if (def.id === 'quick_capture_channel' || def.id === 'add_to_shelf' || def.id === 'history_back' || def.id === 'history_forward') continue;
      const combo = hotkeys[def.id];
      if (!combo) continue;
      if (!matchesHotkey(e, combo, Boolean(def.allowInInput))) continue;

      if (def.id === 'escape') {
        dismissWorkspace(e);
        return;
      }

      if (modalActive) return;

      e.preventDefault();
      switch (def.id) {
        case 'quick_find':
          openQuickFind(null);
          return;
        case 'channel_find':
          void openChannelFind();
          return;
        case 'toggle_view':
          if (activeArena) return arenaViewRef?.toggleView();
          changeViewMode(viewModes[(viewModes.indexOf(viewMode) + 1) % viewModes.length]);
          return;
        case 'toggle_pinned':
          togglePinnedDrawer();
          return;
        case 'toggle_sidebar':
          toggleSidebar();
          return;
        case 'toggle_quiet':
          if (!e.repeat) toggleQuietMode();
          return;
        case 'focus_composer':
          if (quietMode) void changeQuietMode();
          void tick().then(() => {
            if (activeReplyParent) threadDrawerRef?.focus();
            else composerRef?.focus();
          });
          return;
        case 'open_settings':
          openSettings('general');
          return;
        case 'open_hotkeys':
          openSettings('hotkeys');
          return;
      }
    }
  }

  function reconnectSocket(boot?: BootstrapResponse | null) {
    disconnectWS?.();
    // Only a bootstrap paired with a feed load can advance past unseen events.
    if (boot) latestSeq = boot.latest_seq;
    disconnectWS = connectEventSocket({
      getSinceSeq: () => serverInfo ? latestSeq : undefined,
      onEvent: handleWSEvent,
      onStatusChange: (connected, resumed) => {
        const wasOfflineOrEmpty = isOffline || channels.length === 0 || Boolean(feedError);
        wsConnected = connected;
        if (connected) {
          isOffline = false;
          // The cursor already includes events whose HTTP reads failed or stalled.
          for (const id of new Set([...interruptedReads, ...liveReads.keys()])) {
            cancelLiveRead(id);
            if (id || !wasOfflineOrEmpty) refreshLive(id);
          }
          void syncUsage(activeLibraryId);
          if (autoOpenedOnboarding) {
            onboardingOpen = false;
            autoOpenedOnboarding = false;
          }
          if (wasOfflineOrEmpty) {
            refreshBootstrap().then((boot) => {
              if (boot) {
                void flushOfflineQueue();
                loadFeed(activeNav, { silent: items.length > 0 });
                if (!boot.prefs) refreshPrefs();
              }
            });
          } else {
            void flushOfflineQueue();
            // Visibility and online handlers own the status check when resuming.
            if (!resumed) void refreshStatus();
          }
        }
      }
    });
  }

  async function handleHubReconnected() {
    clearFileTypeIconCache();
    mediaTools.reset();
    mediaToolsError = null;
    statusInfo = null;
    mediaPrefsReady = false;
    resetRecovery();
    disconnectWS?.();
    disconnectWS = null;
    wsConnected = false;
    const attempt = ++connectionAttempt;
    connectionRevision++;
    activeImport = null; importModal = { open: false, batch: null };
    themeController.onConnectionChanged();
    renameTarget = null;
    freshDeviceSaves = [];
    pairedDevice = firstDrop = null;
    cancelLiveRefresh();
    feedRequestSeq++;
    pendingFeedChanges = null;
    recentFeeds.clear();
    clearDragCache();
    latestSeq = 0;
    items = [];
    loadingFeed = true;
    feedError = null;
    const boot = await refreshBootstrap(undefined, CONNECT_RETRY_DELAYS_MS);
    if (attempt !== connectionAttempt) return;
    const rev = connectionRevision;
    if (boot) {
      await refreshOfflineDrops();
      if (rev !== connectionRevision) return;
      await Promise.all([
        loadFeed(activeNav, { retryDelays: CONNECT_RETRY_DELAYS_MS }),
        refreshMissingBootstrapData(boot)
      ]);
      if (rev !== connectionRevision) return;
      reconnectSocket(boot);
      showToast('Connected to hub');
    } else {
      loadingFeed = false;
      feedError = 'Unable to reach hub';
      if (!inTauri && !browserNeedsPairing) reconnectSocket();
    }
  }

  function retryFeedOrReconnect() {
    if (!channels.length || !serverInfo || isOffline) {
      void handleHubReconnected();
    } else {
      void loadFeed(activeNav, { retryDelays: CONNECT_RETRY_DELAYS_MS });
    }
  }

  function handleWindowPaste(e: ClipboardEvent) {
    if (sidebarCoversWorkspace || auxiliaryWindow || isPairRoute || document.querySelector('dialog[open], [data-wzyrm-context-menu], [data-date-filter-popover], [data-outbox-popover]')) return;
    if (
      quickFind ||
      settingsOpen || importModal.open ||
      onboardingOpen ||
      addDeviceOpen ||
      pendingMergeChannels ||
      pendingDeleteChannel ||
      tabDumpModalOpen ||
      activeArena !== null ||
      activeTabDumpId !== null ||
      readerLink !== null ||
      lightboxEntry !== null
    ) {
      return;
    }
    const dt = e.clipboardData;
    if (e.defaultPrevented || !dt) return;
    const files = clipboardFiles(dt);
    const windowFiles = files.length && (e.target === window || e.target === document) &&
      document.activeElement?.matches('[data-wzyrm-part="composer"] textarea');
    if (isEditing(e) && !windowFiles) return;
    if (quietMode && (files.length || dt.types.includes('text/plain'))) void changeQuietMode();

    const inThreadDrawer =
      activeReplyParent !== null &&
      ((e.target instanceof HTMLElement && Boolean(e.target.closest('[data-wzyrm-part="thread-drawer"]'))) ||
        (document.activeElement instanceof HTMLElement &&
          Boolean(document.activeElement.closest('[data-wzyrm-part="thread-drawer"]'))));

    if (files.length > 0) {
      e.preventDefault();
      if (inThreadDrawer && threadDrawerRef) {
        threadDrawerRef.pasteFiles(files, true);
      } else {
        composerRef?.appendFiles(files, true);
      }
      return;
    }

    const text = dt.getData('text/plain');
    if (text) {
      e.preventDefault();
      if (inThreadDrawer && threadDrawerRef) {
        threadDrawerRef.pasteText(text);
      } else {
        composerRef?.appendText(text);
      }
    }
  }

  function stageDrop(files: File[], reply: boolean) {
    if (quietMode) void changeQuietMode();
    if (reply) threadDrawerRef?.pasteFiles(files);
    else if (composerRef) composerRef.appendFiles(files);
    else {
      const draft = capture.draft;
      draft.set({ ...draft.value, files: [...draft.value.files, ...files] });
    }
  }

  onMount(() => {
    const unwatchTheme = watchSystemTheme(
      () => themeMode,
      (res) => (resolvedTheme = res)
    );

    const onExternalLinkClick = (e: MouseEvent) => {
      if (!inTauri || e.defaultPrevented || e.button !== 0) return;
      const target = e.target;
      if (!(target instanceof Element)) return;
      const anchor = target.closest('a[href]') as HTMLAnchorElement | null;
      if (!anchor || anchor.hasAttribute('download')) return;
      const href = anchor.href;
      if (!/^(?:https?:\/\/|mailto:)/i.test(href)) return;
      try {
        const u = new URL(href);
        if (isSameHubOrigin(href) && u.pathname.startsWith('/api/')) return;
      } catch {
        return;
      }
      e.preventDefault();
      e.stopPropagation();
      openExternalUrl(href).catch(() => {});
    };

    if (inTauri) {
      document.addEventListener('click', onExternalLinkClick, true);
    }

    if (auxiliaryWindow || isPairRoute) {
      if (windowMode === 'quick-capture') firstRun.identifyQuickCapture(clientId);
      const stopPaletteSync = auxiliaryWindow && watchSavedTheme((mode, resolved) => {
        themeMode = mode;
        resolvedTheme = resolved;
      });
      return () => {
        if (stopPaletteSync) stopPaletteSync();
        unwatchTheme();
        themeController.destroy();
        if (inTauri) document.removeEventListener('click', onExternalLinkClick, true);
      };
    }

    const stopSavedThemeSync = watchSavedTheme(
      (mode, resolved) => themeController.syncFromStorage(mode, resolved),
      () => ({ hub: getEffectiveHubUrl(), libraryId: activeLibraryId ?? '' })
    );
    setThemeStorageErrorHandler((msg) => showToast(msg, { durationMs: 5000 }));
    const unlistenSafeTheme = listenTauriEvent<void>('wzyrm://enter-safe-theme', () => {
      themeController.enterSafeMode();
    });

    const initialHash = location.hash;
    const stopEdgeScroll = installEdgeScroll(isWorkspaceDragActive);
    const stopLongPress = installLongPress();
    const scrollRestoration = history.scrollRestoration;
    history.scrollRestoration = 'manual';
    navigation.reset(history);
    const onPop = (event: PopStateEvent) => navigation.pop(event.state);
    window.addEventListener('popstate', onPop);
    window.addEventListener('keydown', handleHistoryKey, true);
    window.addEventListener('mouseup', handleHistoryMouse);

    setOfflineStorageErrorHandler((msg) => showToast(msg, { durationMs: 5000 }));
    setLibraryRelocatedHandler((targetUrl) => {
      relocatedToOverride = targetUrl;
      void refreshStatus(true);
    });
    void refreshOfflineDrops();

    loadCachedBootstrap(initialLibraryId, initialHub).then((offline) => {
      if (offline && !serverInfo && activeLibraryId === initialLibraryId && getEffectiveHubUrl() === initialHub) {
        if (!cached) {
          categories = offline.categories;
          replaceChannels(offline.channels);
          tags = offline.tags;
          if (!viewRevision) savedViews = offline.saved_views ?? offline.views ?? [];
        }
        rulesSync.applyOfflineCache(offline.routing_rules ?? offline.rules);
        serverInfo = offline.server_info;
        if (offline.status) statusInfo = offline.status;
        themeController.reconcileBootstrap({
          customThemes: offline.custom_themes,
          customThemesError: offline.custom_themes_error,
          prefs: offline.prefs,
          isOfflineCache: true
        });
        if (offline.prefs) applyPrefsObject(offline.prefs, undefined, undefined, { skipTheme: true });
        latestSeq = offline.latest_seq;
      }
    });

    const unlistenFind = listenQuickFindResults(async (result, match, meta) => {
      quickFind = undefined;
      quickFindImage = null;
      aroundAnchor = null;
      settingsOpen = false;
      if (meta?.correlationFailed || (meta?.libraryId && activeLibraryId && meta.libraryId !== activeLibraryId)) {
        return showToast('Search target changed. Choose the result again.');
      }
      const revision = connectionRevision, library = activeLibraryId;
      try {
        if (result.kind === 'channel') await selectNav({ kind: 'channel', slug: result.slug });
        else {
          const fetched = await fetchItem(result.id);
          if (revision !== connectionRevision || library !== activeLibraryId) return;
          if (meta?.target && !verifyQuickFindTarget(fetched, meta.target, match)) {
            showToast('That match changed. Showing the post instead.');
            return void await jumpToResult(fetched);
          }
          await openSearchResult(fetched, match, undefined, meta?.target?.attachment_id);
        }
      } catch {
        showToast('That result is no longer available.');
      }
    });
    let warmPanels: number | undefined;
    const unlistenStashError = listenTauriEvent<string>('wzyrm://stash-error', (message) => {
      showToast(message, { durationMs: 7000 });
    });
    const stashReads = new AbortController();
    const unlistenStash = listenTauriEvent<StashEventPayload>('wzyrm://stashed', async (payload) => {
      if (payload.library_id && payload.library_id !== activeLibraryId) return;
      const revision = connectionRevision;
      const wasEmpty = emptyBeforeSave;
      const id = payload.item_id;
      const item = id && (items.find(it => it.id === id) ?? await fetchItem(id, stashReads.signal).catch(() => null));
      if (revision !== connectionRevision || stashReads.signal.aborted) return;
      if (id) confirmedCapture(wasEmpty, item || { id });
      if (item) return acceptSaved(item);
      const channel = currentChannels.resolve(undefined, payload.channel) ?? payload.channel;
      showToast(`Saved to ${channelLabel(channel)}`, id ? {
        actionLabel: 'Show', durationMs: 7000,
        onAction: () => void fetchItem(id, stashReads.signal).then(it => {
          if (revision === connectionRevision) showIncoming(it);
        }).catch(() => { if (!stashReads.signal.aborted) showToast('Could not open the saved post.'); })
      } : undefined);
    });
    const unlistenOutboundDrag = subscribeNativeOutboundDragEvents();
    void updates.loadInfo();
    const unlistenUpdates = listenTauriEvent<void>('wzyrm://check-updates', () => openUpdates(true));
    const unlistenProgress = listenTauriEvent<UpdateProgress>('wzyrm://update-progress', updates.progress);

    let slowBootTimer: ReturnType<typeof setTimeout> | undefined;
    if (startingLocalHubOnBoot) {
      slowBootTimer = setTimeout(() => {
        if (startingLocalHubOnBoot) slowLocalBoot = true;
      }, 3500);
    }

    (async () => {
      let tauriAutostart = false;
      try {
        if (inTauri) {
          getUiZoom()
            .then((z) => {
              uiZoom = z;
            })
            .catch(() => {});
          const cfg = await getHubConfig();
          if (cfg?.device_name) {
            const name = localStorage.getItem('wzyrm_device') || cfg.device_name;
            localStorage.setItem('wzyrm_device', name);
            device = { name };
            if (name !== cfg.device_name) await setDevicePreferences(name).catch(() => {});
          }
          acceptHandoffs = cfg?.accept_clipboard_handoffs ?? acceptsHandoffs();
          if (cfg?.url) {
            setHubBaseUrl(cfg.url);
            setAuthToken(cfg.token ?? null);
            if (getEffectiveHubUrl() !== initialHub) {
              channels = [];
              categories = [];
              savedViews = [];
              tags = [];
              items = [];
              loadingFeed = true;
              themeController.onConnectionChanged();
            }
          }
          if (cfg?.library_id) {
            adoptLibraryIdentity(cfg.library_id);
          }
          if (getEffectiveHubUrl() === initialHub) channelHub = initialHub;
          tauriAutostart = Boolean(cfg?.autostart_local);
        }
      } finally {
        clearTimeout(slowBootTimer);
        startingLocalHubOnBoot = false;
        slowLocalBoot = false;
      }

      const attempt = connectionAttempt;
      const isLocalHub = isLoopbackHub(getEffectiveHubUrl());
      const bootRetryDelays = inTauri && tauriAutostart && isLocalHub
        ? LOCAL_BIND_RETRY_DELAYS_MS
        : CONNECT_RETRY_DELAYS_MS;
      const boot = await refreshBootstrap(undefined, bootRetryDelays);
      if (attempt !== connectionAttempt) return;
      const mountConnRev = connectionRevision;

      const atStart = !navControls.canBack && !navControls.canForward;
      if (atStart) {
        const initial = navFromHash(initialHash, savedViews);
        if (initial?.kind === 'view') activeNav = initial;
        applyWorkspace(workspaceState(activeNav, activeChannel?.default_view, activeLibraryId));
        navigation.reset();
      }
      if (atStart || !feedRequestSeq) {
        const reconcile = warm && activeLibraryId === initialLibraryId &&
          initialHub === getEffectiveHubUrl() && activeChannel?.id === lastChannel?.id;
        if (warm && !reconcile && !feedRequestSeq) items = [];
        await loadFeed(activeNav, {
          warm: reconcile,
          silent: reconcile && !!boot,
          retryDelays: boot ? CONNECT_RETRY_DELAYS_MS : undefined
        });
        if (mountConnRev !== connectionRevision) return;
        const linkedItem = /^#channel\/[^/]+\/item\/([a-z0-9_-]+)$/i.exec(initialHash)?.[1];
        if (linkedItem && atStart && boot && !navControls.canBack) {
          const library = activeLibraryId;
          const target = await fetchItem(linkedItem).catch(() => null);
          if (target && library === activeLibraryId && !navControls.canBack) await jumpToItem(target, true);
        }
      }
      if (typeof requestIdleCallback === 'function') {
        warmPanels = requestIdleCallback(() => {
          void loadPanels();
          if (!QuickFind) void loadQuickFind();
        });
      }
      if (boot) {
        void refreshMissingBootstrapData(boot);
      } else if (inTauri) {
        const probe = await checkLocalHub();
        if (mountConnRev !== connectionRevision) return;
        if (!probe?.reachable && !settingsOpen) {
          onboardingOpen = true;
          autoOpenedOnboarding = true;
        }
      }
      if (!browserNeedsPairing) reconnectSocket(boot);
    })();

    const interval = 30000;
    let statusTimer = 0;
    let lastPoll = -Infinity;
    let nextStatus = Date.now() + interval;
    function scheduleStatus() {
      clearTimeout(statusTimer);
      if (document.hidden) return;
      const now = Date.now();
      if (now >= nextStatus) {
        lastPoll = now;
        nextStatus = now + interval;
        if (!browserNeedsPairing && (!isOffline || !inTauri)) void refreshStatus();
        checkAutomatically();
      }
      statusTimer = window.setTimeout(scheduleStatus, nextStatus - now);
    }
    scheduleStatus();
    document.addEventListener('visibilitychange', scheduleStatus);

    // A hidden tab may be the only survivor of an interrupted upload.
    const uploading = $derived(offlineDrops.some(drop => drop.uploading));
    $effect(() => {
      if (!uploading) return;
      const timer = setInterval(() => {
        if (!isOffline && !saving) void flushOfflineQueue();
      }, interval);
      return () => clearInterval(timer);
    });

    const onOnline = () => {
      isOffline = false;
      checkAutomatically();
      void syncUsage(activeLibraryId);
      flushOfflineQueue();
      if (document.hidden) nextStatus = 0;
      else if (Date.now() - lastPoll >= 1000) {
        nextStatus = Date.now() + interval;
        void refreshStatus();
      }
    };
    const onOffline = () => {
      isOffline = true;
    };
    function syncDeviceSettings(event: StorageEvent) {
      updates.sync(event);
      draftFor.storageChanged(event.key);
      if (event.key === firstRunKey && event.newValue !== 'captured') recallId = undefined;
      if (event.key === outboxSignal) void refreshOfflineDrops(true);
      if (event.key === handoffSetting) acceptHandoffs = acceptsHandoffs();
      if (event.key === 'wzyrm_device' && !device.id) {
        device = { name: detectDefaultDevice() };
        recentRevision++;
        if (recentView) void loadFeed(activeNav, { silent: true });
      }
    }
    function warnUnpersisted(event: BeforeUnloadEvent) {
      void capture.draft.flush();
      void replyDraft?.flush();
      void protectOutbox(event, !!(saving || sendingReplies || changingDrop || $activeRecordings || draftFor.unsafeToClose() || noteEditor.unsafeToClose()))?.then(() => refreshOfflineDrops());
    }
    window.addEventListener('beforeunload', warnUnpersisted);
    window.addEventListener('storage', syncDeviceSettings);
    window.addEventListener('online', onOnline);
    window.addEventListener('offline', onOffline);

    if (
      'serviceWorker' in navigator &&
      !inTauri &&
      window.location.protocol !== 'tauri:' &&
      window.location.hostname !== 'tauri.localhost'
    ) {
      navigator.serviceWorker.register('/sw.js').catch(() => {});
    }

    return () => {
      spacePreview.cancel();
      stashReads.abort();
      feedSearch?.abort();
      pinLoad?.abort();
      replyLoad?.abort();
      overlayRequest?.abort();
      history.scrollRestoration = scrollRestoration;
      stopEdgeScroll();
      stopLongPress();
      window.removeEventListener('popstate', onPop);
      window.removeEventListener('keydown', handleHistoryKey, true);
      window.removeEventListener('mouseup', handleHistoryMouse);
      setOfflineStorageErrorHandler(null);
      setThemeStorageErrorHandler(null);
      setLibraryRelocatedHandler(null);
      stopSavedThemeSync();
      themeController.destroy();
      unwatchTheme();
      updates.destroy();
      for (const subscription of [unlistenFind, unlistenStash, unlistenStashError, unlistenOutboundDrag, unlistenUpdates, unlistenProgress, unlistenSafeTheme]) {
        void subscription.then((remove) => remove());
      }
      clearTimeout(highlightTimer);
      clearTimeout(slowBootTimer);
      if (toastTimer) clearTimeout(toastTimer);
      cancelPendingSaves();
      clearTimeout(trashTimer);
      trashRequest?.abort();
      if (warmPanels !== undefined) cancelIdleCallback(warmPanels);
      if (inTauri) document.removeEventListener('click', onExternalLinkClick, true);
      if (tabDumpRefreshTimer) clearTimeout(tabDumpRefreshTimer);
      cancelLiveRefresh();
      clearTimeout(statusTimer);
      document.removeEventListener('visibilitychange', scheduleStatus);
      if (disconnectWS) disconnectWS();
      window.removeEventListener('beforeunload', warnUnpersisted);
      window.removeEventListener('storage', syncDeviceSettings);
      releaseUnusedDropUrls();
      window.removeEventListener('online', onOnline);
      window.removeEventListener('offline', onOffline);
    };
  });
</script>

<svelte:window
  onhashchange={() => {
    if (!inTauri && !auxiliaryWindow && parsePairingLink(location.href)) location.reload();
  }}
  onkeydown={handleWindowKeydown}
  onkeyup={(e) => { if (e.key === ' ' && spacePreview.release()) e.preventDefault(); }}
  onblur={spacePreview.cancel}
  onpaste={handleWindowPaste}
/>
<svelte:document onvisibilitychange={() => { if (document.hidden) spacePreview.cancel(); }} />

{#snippet recallHint()}
  <div class="recall-hint" data-first-save-hint>
    <Icon name="search" size={15} />
    <div role="status">
      <strong>{globalFind ? 'Find this again from any app' : 'Find this again in Quick Find'}</strong>
      {#if globalFind || hotkeys.quick_find}
        <p>Press <kbd>{globalFind || formatComboDisplay(hotkeys.quick_find)}</kbd>
          {globalFind ? 'and drag it straight into your work.' : 'to find anything instantly.'}</p>
      {/if}
    </div>
    <button type="button" aria-label="Dismiss Quick Find hint" onclick={() => recallId = undefined}>
      <Icon name="x" size={14} />
    </button>
  </div>
{/snippet}

{#if isPairRoute || browserNeedsPairing}
  {#await import('./components/PairLandingView.svelte')}
    <div class="app-viewport w-screen bg-[var(--bg-frame)] flex items-center justify-center text-xs text-[var(--ink-muted)]">
      Loading…
    </div>
  {:then Pairing}
    <Pairing.default
      onAuthenticated={() => {
        browserNeedsPairing = false;
        void handleHubReconnected();
      }}
    />
  {:catch}
    <div class="app-viewport flex flex-col items-center justify-center gap-3 text-sm text-[var(--ink-secondary)]">
      Couldn’t load the pairing screen.
      <button type="button" class="rounded-md px-4 h-11 bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)]" onclick={() => window.location.reload()}>Try again</button>
    </div>
  {/await}
{:else if windowMode === 'quick-capture'}
  {#await import('./components/QuickCaptureView.svelte') then Capture}
    <Capture.default />
  {/await}
{:else if windowMode === 'quick-find'}
  {#await import('./components/QuickFindWindow.svelte') then Finder}
    <Finder.default />
  {/await}
{:else if windowMode === 'shelf'}
  {#await import('./components/ShelfWindowView.svelte') then Shelf}
    <Shelf.default />
  {/await}
{:else if windowMode === 'float'}
  {#await import('./components/FloatBoardView.svelte') then Board}
    <Board.default />
  {/await}
{:else}
  <div use:fitViewport class="app-viewport w-screen flex flex-col overflow-hidden bg-[var(--bg-canvas)] text-[var(--ink-primary)]"
    class:mac={tauriMac} class:quiet-mode={quietMode} class:quiet-drawer={hiddenDrawer} data-inactive={inactive || undefined} style:--window-zoom={uiZoom}>
    {#if safeThemeActive}
      <div
        role="region"
        aria-label="Theme safe mode recovery"
        data-wzyrm-recovery="true"
        style={`position:relative;z-index:2147483000;display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;padding:8px 14px 8px ${tauriMac ? '92px' : '14px'};background:#f4f4f6;color:#18181b;border-bottom:1px solid #ccccd6;font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text",system-ui,sans-serif;font-size:12px;line-height:1.35`}
      >
        <div style="display:flex;align-items:center;gap:8px;min-width:0;color:#18181b">
          <Icon name="shield" size={14} />
          <span style="font-weight:600;color:#18181b">Safe mode — custom themes are paused</span>
          {#if lastKnownGoodTheme}
            <span style="color:#52525b">Previous: {describeThemeEntry(lastKnownGoodTheme)}</span>
          {/if}
        </div>
        <div style="display:flex;align-items:center;gap:6px;flex-wrap:wrap">
          <button
            type="button"
            disabled={!lastKnownGoodTheme || recoveringTheme}
            title={lastKnownGoodTheme ? `Restore ${describeThemeEntry(lastKnownGoodTheme)}` : 'No previous theme recorded'}
            onclick={() => void handleRestorePreviousTheme()}
            style={`padding:4px 10px;border-radius:6px;border:1px solid #1f1f23;background:#1f1f23;color:#ffffff;font-size:11.5px;font-weight:500;cursor:${!lastKnownGoodTheme || recoveringTheme ? 'not-allowed' : 'pointer'};opacity:${!lastKnownGoodTheme || recoveringTheme ? '0.45' : '1'}`}
          >
            Restore Previous Theme
          </button>
          <button
            type="button"
            disabled={recoveringTheme}
            onclick={handleUseLightOnThisDevice}
            style="padding:4px 10px;border-radius:6px;border:1px solid #ccccd6;background:#ffffff;color:#18181b;font-size:11.5px;font-weight:500;cursor:pointer"
          >
            Use Light on This Device
          </button>
          <button
            type="button"
            disabled={recoveringTheme}
            onclick={() => void handleResetThemeAllDevices()}
            style="padding:4px 10px;border-radius:6px;border:1px solid #ccccd6;background:#ffffff;color:#18181b;font-size:11.5px;font-weight:500;cursor:pointer"
          >
            Reset Theme on All Devices
          </button>
        </div>
      </div>
    {/if}
    {#if quietMode}
      <button class="exit-quiet" class:awake={quietExitAwake} type="button" title="Exit Quiet Mode (Esc)" onclick={toggleQuietMode}>
        <Icon name="exit-fullscreen" size={14} />Exit Quiet Mode<kbd aria-hidden="true">Esc</kbd>
      </button>
    {/if}
    <div class="flex-1 min-h-0 flex overflow-hidden"
      {@attach narrowSidebar.current && !quietMode && !modalActive && !menuAnchor
        ? sidebarSwipe(mobileSidebarOpen, open => mobileSidebar = open ? 'swipe' : null) : undefined}>
      <Sidebar
        bind:this={sidebarRef}
        {categories}
        channels={sidebarChannels}
        {channelsReady}
        onReorder={handleReorder}
        onMergeChannels={(targets) => { pendingMergeChannels = targets; }}
        {draggingFiles}
        {tags}
        libraryId={activeLibraryId}
        libraryCount={statusInfo?.hub?.item_count ?? totalLibraryItems}
        freshDevices={freshDeviceSaves.length > 0}
        {savedViews}
        {activeNav}
        collapsed={sidebarCollapsed || quietMode}
        mobile={narrowSidebar.current}
        openedBy={quietMode ? null : mobileSidebar}
        {tauriMac}
        quickFindCombo={hotkeys.quick_find}
        settingsCombo={hotkeys.open_settings}
        onSelect={selectAndFocusComposer}
        onOpenSearch={() => openQuickFind(null)}
        onOpenAddDevice={() => {
          refreshStatus(true);
          addDeviceOpen = true;
        }}
        onOpenSettings={() => openSettings('general')}
        onCreateChannel={async (name, icon, categoryId) => {
          const ch = await createChannel({ name, icon, category_id: categoryId });
          await refreshBootstrap();
          return ch.slug;
        }}
        onCreateCategory={async (name) => {
          await createCategory(name);
          await refreshBootstrap();
        }}
        onToggleCategory={async (cat) => {
          await updateCategory(cat.id, { collapsed: !cat.collapsed });
          await refreshBootstrap();
        }}
        onRenameCategory={async (cat, name) => {
          try {
            await updateCategory(cat.id, { name });
            await refreshBootstrap();
          } catch {
            showToast('Could not rename category');
          }
        }}
        onDeleteCategory={handleDeleteCategory}
        onUpdateChannelStyle={handleUpdateChannelStyle}
        onUpdateCategoryStyle={handleUpdateCategoryStyle}
        {trashCount}
        onOpenTrash={() => {
          trashEntries = null;
          trashError = '';
          trashOpen = true;
          toast = null;
          void refreshTrash();
        }}
        onEditView={handleEditView}
        onDeleteView={handleDeleteView}
        onDropItemOnChannel={moveItemIdToChannel}
        onDropItemsOnChannel={moveItemIdsToChannel}
        onDropFilesOnChannel={dropOnChannel}
        onRenameChannel={handleRenameChannel}
        {channelActions}
        onCloseMobile={() => (mobileSidebar = null)}
      />

      <div class="workspace" bind:clientWidth={workspaceWidth} bind:clientHeight={workspaceHeight}
        inert={sidebarCoversWorkspace} class:with-sidebar={!sidebarCollapsed}>
      {#snippet selectionActions()}
        <SelectionBar
          shelfCombo={hotkeys.add_to_shelf}
          bind:actionsHeight
          availableHeight={workspaceHeight - composeHeight}
          bind:tagEditor={selectionTag}
          selected={selectedFiles}
          source={selectionSource}
          onDownloadAll={handleDownloadSelected}
          onKeepOnShelf={keepSelectionOnShelf}
          onAddToThread={threadTargets.length ? showThreadTargets : undefined}
          onTagSelected={tagSelectedItems}
          onFloatImages={handleFloatImages}
          onCopySelected={(e) => copyFiles(selectedFiles, e)}
          onShareSelected={() => sharing = selectedEntries}
          onClear={clearSelection}
          onDragError={(msg) => showToast(msg)}
        />
        {#if pinnedCoversFeed}{@render actionToast()}{/if}
      {/snippet}

      <main class="flex-1 min-w-0 flex flex-col h-full relative overflow-hidden bg-[var(--bg-canvas)]">
        {#if quietMode && tauriMac}
          <div class="quiet-drag-region" data-tauri-drag-region></div>
        {/if}
        {#if activeArena && panels}
          {#key activeArena.parent.id + activeArena.collection.slug}
            <panels.ArenaCollectionView
              bind:this={arenaViewRef}
              parent={activeArena.parent}
              collection={activeArena.collection}
              initialFocus={activeArena.initialFocus}
              {channels}
              {shelf}
              {sidebarCollapsed}
              {tauriMac}
              onToggleSidebar={toggleSidebar}
              onOpenMobileSidebar={() => (mobileSidebar = 'action')}
              onBack={goBack}
              onOpenLightbox={openLightbox}
              onOpenReader={openReader}
              onInspect={openInspector}
              onBrowse={visibleInspection ? focusItem : undefined}
              onMove={moveItemIdsToChannel}
              onToast={showToast}
              onItemContextMenu={openItemContextMenu}
              onAttachmentContextMenu={openAttachmentContextMenu}
              onRetry={handleRetryItemMedia}
            />
          {/key}
        {:else if activeTabDumpId && panels}
          <panels.TabDumpView
            bind:this={tabDumpViewRef}
            bind:actionsHeight
            itemId={activeTabDumpId}
            initial={tabDumpInitial}
            {channels}
            {channelRedirects}
            {tauriMac}
            refreshNonce={tabDumpRefreshNonce}
            onBack={goBack}
            onToggleSidebar={toggleSidebar}
            onOpenMobileSidebar={() => (mobileSidebar = 'action')}
            onOpenLightbox={openLightbox}
            onOpenReader={openReader}
            onItemContextMenu={openItemContextMenu}
            onAttachmentContextMenu={openAttachmentContextMenu}
            onMoveItemsToChannel={moveItemIdsToChannel}
            onSaved={acceptSaved}
            onDeleteTabs={deleteTabs}
            onTagRetry={offerFilingRetry}
            onMutated={() => {
              refreshBootstrap();
              loadFeed(activeNav, { silent: true });
            }}
            onToast={(msg) => showToast(msg)}
          />
        {:else}
        <header data-wzyrm-part="header" class="workspace-header main-header" class:mobile={narrowSidebar.current}
          data-tauri-drag-region={tauriMac ? '' : undefined}>
          <div class="flex items-center min-w-0 gap-0.5 @sm/toolbar:gap-1" data-tauri-drag-region>
            <button type="button" class="header-button" onclick={toggleSidebar}
              aria-label={narrowSidebar.current ? 'Open channels' : 'Toggle sidebar'}
              aria-expanded={narrowSidebar.current ? mobileSidebarOpen : !sidebarCollapsed}
              data-shortcut={formatComboDisplay(hotkeys.toggle_sidebar)}>
              <Icon name={narrowSidebar.current ? 'menu' : 'sidebar'} />
            </button>
            <div class="history-controls flex shrink-0">
              <button type="button" class="history-button" aria-label="Back" disabled={!navControls.canBack}
                data-shortcut={formatComboDisplay(hotkeys.history_back)} onclick={goBack}>
                <Icon name="chevron-left" size={16} />
              </button>
              <button type="button" class="history-button" aria-label="Forward" disabled={!navControls.canForward}
                data-shortcut={formatComboDisplay(hotkeys.history_forward)} onclick={() => navigation.go(1)}>
                <Icon name="chevron-right" size={16} />
              </button>
            </div>
            {#if sidebarCollapsed || narrowSidebar.current}
              <button type="button" class="header-button find" aria-label="Quick Find" onclick={() => openQuickFind(null)}
                data-shortcut={formatComboDisplay(hotkeys.quick_find)}>
                <Icon name="search" />
              </button>
            {/if}
            <div data-tauri-drag-region class="min-w-0 flex items-center gap-1.5 ml-1">
              {#if activeNav.kind === 'channel'}
                {@const activeTint = normalizeRowTint(activeChannel?.tint)}
                <span class="header-channel-symbol hidden @[300px]/toolbar:inline-grid" data-row-tint={activeTint ?? undefined}>
                  <ChannelSymbol channel={activeChannel ?? { slug: activeNav.slug }} size={15} />
                </span>
              {:else if activeNav.kind === 'view'}
                <Icon name="bookmark" size={15} class="hidden @[300px]/toolbar:block text-[var(--ink-muted)]" />
              {/if}
              <h1 data-tauri-drag-region title={headerTitle} class="text-[14.5px] font-semibold tracking-[-0.015em] truncate">
                {headerTitle}
              </h1>
              {#if activeChannel?.kind === 'scratchpad' && activeChannel.default_ttl_sec}
                <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] shrink-0" title="Unpinned saves expire after this time">
                  {formatTTL(activeChannel.default_ttl_sec)}
                </span>
              {/if}
              {#if !(semanticView ? semanticLoading || semanticUnsupported : loadingFeed) && !(semanticView ? semanticError : feedError) && (semanticView ? semanticData !== null : feedCount !== null ? (feedCount > 0 || hasFilters || libraryView) : !libraryView && filteredItems.length > 0)}
                <span data-tauri-drag-region data-feed-count class="font-mono-meta text-[11px] text-[var(--ink-muted)] hidden @[340px]/toolbar:inline shrink-0 ml-0.5"
                  title={libraryView ? 'Matching files' : hasFilters ? 'Matching posts in this archive' : 'Total posts'}>
                  {#if semanticView && semanticData}
                    {semanticData.truncated ? `${semanticData.item_count.toLocaleString()} of ${semanticData.total_items.toLocaleString()}` : semanticData.total_items.toLocaleString()}
                  {:else}
                    {feedCount !== null
                      ? (archiveCount !== null && archiveCount !== feedCount ? `${feedCount.toLocaleString()} of ${archiveCount.toLocaleString()}` : feedCount.toLocaleString())
                      : (browseRef?.count() ?? filteredItems.length).toLocaleString()}
                  {/if}
                </span>
              {/if}
            </div>
          </div>
          <div class="header-actions flex items-center gap-1 @[440px]/toolbar:gap-2 shrink-0">
            <button type="button" class="header-button" class:active={hasFilters} aria-label="Filter"
              data-filter-trigger aria-haspopup="menu" aria-expanded={menuAnchor?.hasAttribute('data-filter-trigger') ?? false}
              onclick={(e) => openFilters(e.currentTarget)} data-tip>
              <Icon name="filter" /><span class="hidden @[390px]/toolbar:inline">Filter</span>
            </button>
            {#if !audioLens}
              <ViewSwitcher modes={viewModes} current={viewMode} mobile={narrowSidebar.current}
                expanded={menuAnchor?.hasAttribute('data-view-switch') ?? false}
                shortcut={formatComboDisplay(hotkeys.toggle_view)} onChange={changeViewMode} />
            {/if}
            {#if narrowSidebar.current}
              <button type="button" class="header-button" data-tip aria-label="More" aria-haspopup="menu"
                data-utility-overflow aria-expanded={menuAnchor?.hasAttribute('data-utility-overflow') ?? false}
                onclick={(e) => openMore(e.currentTarget)}>
                <Icon name="more" /><span class="hidden @[490px]/toolbar:inline">More</span>
              </button>
            {/if}
          </div>
        </header>

        {#if dateTarget && panels}
          <panels.DateFilterPopover trigger={dateTarget} value={dateFilter} today={localDay}
            activeDates={new Set(filteredItems.map((item) => localYMDFromISO(item.created_at)))}
            onClose={() => dateTarget = null} onChange={handleChangeDateFilter} />
        {/if}

        {#if hasFilters}
          <div data-wzyrm-part="active-filters" class="filter-row">
            <div class="filter-chips">
              {#if activeNav.kind === 'tag'}
                <button type="button" onclick={removeTagFilter} aria-label={`Remove tag ${activeNav.tag} filter`}>
                  <TagLabel name={activeNav.tag} /><Icon name="x" size={12} />
                </button>
              {/if}
              {#if typeFilter !== 'all'}
                <button type="button" onclick={() => handleSelectTypeFilter('all')} aria-label="Clear type filter">
                  <span>{filterChip}</span><Icon name="x" size={12} />
                </button>
              {/if}
              {#if resolvedDateFilter}
                <button type="button" data-date-filter-clear title={resolvedDateFilter.label} onclick={() => handleChangeDateFilter(null)}
                  aria-label="Clear date filter">
                  <span>{resolvedDateFilter.label}</span><Icon name="x" size={12} />
                </button>
              {/if}
            </div>
            <div class="filter-actions">
              {#if workspaceQuery(activeNav)}
                <button type="button" aria-haspopup="dialog" onclick={draftView}><Icon name="bookmark" size={13} />Save view</button>
              {/if}
              <button type="button" onclick={clearFilters}>Clear</button>
            </div>
          </div>
        {/if}

        {#if viewDraft}
          <dialog class="save-filter" use:showDialog={() => viewDraft = null} aria-label="Save view"
            oncancel={() => viewDraft = null}>
            <form onsubmit={saveFilter}>
              <h2 data-tauri-drag-region class="text-[15px] font-semibold tracking-[-0.015em]">Save view</h2>
              <label>Name<input use:autofocus={'select'} bind:value={viewDraft.name} required /></label>
              <label>Query<input class="font-mono-meta" bind:value={viewDraft.query} required /></label>
              <div class="flex items-center justify-end gap-2">
                <button type="button" onclick={() => viewDraft = null}>Cancel</button>
                <button type="submit" disabled={savingFilter || !viewDraft.name.trim() || !viewDraft.query.trim()}>Save</button>
              </div>
            </form>
          </dialog>
        {/if}

        {#if threadForm && activeChannel && !quietMode}
          <form
            use:restoreFocus
            use:escape={() => { threadForm = undefined; }}
            onsubmit={handleCreateStandaloneThread}
            class="px-4 py-2 border-b border-[var(--border-hairline)] bg-[var(--bg-subtle)]/70 flex items-center gap-2 shrink-0"
          >
            <input
              use:autofocus
              bind:value={threadForm.name}
              readonly={threadForm.busy}
              placeholder="Thread name" aria-label="Thread name"
              required
              class="flex-1 max-w-sm px-2.5 py-1 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
            />
            <button
              type="submit"
              disabled={threadForm.busy || !threadForm.name.trim()}
              class="text-xs px-3 py-1 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] font-medium cursor-pointer"
            >
              Create
            </button>
            <button
              type="button"
              onclick={() => { threadForm = undefined; }}
              class="text-xs px-2 py-1 text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
            >
              Cancel
            </button>
            {#if threadForm.error}
              <span role="alert" class="text-xs text-[var(--status-danger-ink)]">{threadForm.error}</span>
            {/if}
          </form>
        {/if}

        {#if agentStatus && activeChannel && agentStatus.channel_id === activeChannel.id}
          <div class="px-4 py-1.5 bg-[var(--accent-soft)] border-b border-[var(--accent-border)] text-xs text-[var(--accent)] flex items-center gap-2 shrink-0">
            <Icon name="cpu" size={13} />
            <span>{agentStatus.agent} is {agentStatus.status}...</span>
          </div>
        {/if}

        {#if activeLibraryId && totalLibraryItems >= 100 && !quietMode && !relocatedTargetUrl}
          {#key activeLibraryId}
            <BackupReminder libraryId={activeLibraryId} {liveBackupStatus} onSetup={() => openSettings('backups')} />
          {/key}
        {/if}

        {#if relocatedTargetUrl}
          <div
            data-relocation-banner="true"
            class="px-4 py-2 border-b border-[var(--status-warn)]/30 bg-[var(--status-warn-soft)] flex flex-wrap items-center justify-between gap-2 text-xs shrink-0"
          >
            <div class="flex items-center gap-2 min-w-0 text-[var(--ink-primary)]">
              <Icon name="server" size={13} class="text-[var(--status-warn-ink)] shrink-0" />
              <span class="truncate">
                This library has moved to <span class="font-mono-meta font-medium">{relocatedTargetUrl}</span>.
              </span>
            </div>

            {#if confirmSwitchWithOutbox && offlineDrops.length > 0}
              <div class="flex items-center gap-2 shrink-0">
                <span class="text-[11px] text-[var(--status-warn-ink)]">
                  {offlineDrops.length} unsent {offlineDrops.length === 1 ? 'item' : 'items'} in Transfers — switch anyway?
                </span>
                <button
                  type="button"
                  data-relocation-confirm-switch="true"
                  disabled={switchingRelocatedHub}
                  onclick={() => void handleSwitchToHub(relocatedTargetUrl)}
                  class="h-6 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11px] font-medium transition cursor-pointer disabled:opacity-50"
                >
                  {switchingRelocatedHub ? 'Switching…' : 'Switch anyway'}
                </button>
                <button
                  type="button"
                  onclick={() => (confirmSwitchWithOutbox = false)}
                  class="h-6 px-2 rounded-md text-[11px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer"
                >
                  Cancel
                </button>
              </div>
            {:else}
              <div class="flex items-center gap-1.5 shrink-0">
                <button
                  type="button"
                  data-relocation-switch-btn="true"
                  disabled={switchingRelocatedHub}
                  onclick={() => {
                    if (offlineDrops.length > 0) {
                      confirmSwitchWithOutbox = true;
                    } else {
                      void handleSwitchToHub(relocatedTargetUrl);
                    }
                  }}
                  class="h-6 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11px] font-medium transition cursor-pointer disabled:opacity-50"
                >
                  {switchingRelocatedHub ? 'Switching…' : 'Switch to new hub'}
                </button>
                <button
                  type="button"
                  data-relocation-unretire-btn="true"
                  disabled={unretiringHub}
                  onclick={() => void handleUnretireLibrary()}
                  class="h-6 px-2.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer disabled:opacity-50"
                >
                  {unretiringHub ? 'Reactivating…' : 'Keep using locally'}
                </button>
              </div>
            {/if}
          </div>
        {/if}

        <div class="relative flex-1 min-h-0 flex flex-col">
          <div bind:this={feedViewportEl} data-wzyrm-part="feed"
            role="presentation" onpointermove={() => {
              // Space itself makes a pointer-clicked lens match :focus-visible.
              pointToPreview ||= !document.activeElement?.matches('[data-lens]:focus-visible');
            }}
            onscroll={(e) => { if (arrivals.length && atLatest(e.currentTarget)) arrivals = []; checkFeedPosition(); }}
            onfocusin={(e) => {
              const id = e.target instanceof Element && e.target.closest<HTMLElement>('[data-item-id]')?.dataset.itemId;
              if (id && !inspectedTarget) focusedItemId = id;
            }}
            class={[
              'flex-1',
              semanticView ? 'overflow-hidden flex flex-col min-h-0' : 'overflow-y-auto',
              !audioLens && viewMode === 'stream' && 'px-3 sm:px-6 py-4'
            ]}
            style:margin-bottom={actionsHeight ? `${actionsHeight + 20}px` : undefined}>
            {#if semanticView}
              {#await import('./components/SemanticGrid.svelte') then MapView}
                <MapView.default
                  bind:this={semanticRef}
                  data={semanticData}
                  loading={semanticLoading}
                  error={semanticError}
                  unsupported={semanticUnsupported}
                  mode={semanticMode}
                  onModeChange={(next) => { semanticMode = next; }}
                  themeKey={resolvedTheme}
                  {quietMode}
                  activeNavKind={activeNav.kind}
                  selectedItemId={focusedItemId}
                  inspecting={!!visibleInspection}
                  {selectedIds}
                  {selectedPosts}
                  {selectedAttachments}
                  {storageAvailable}
                  {storageVolumeLabel}
                  onReconnectStorage={handleReconnectStorage}
                  onRetry={() => void loadSemanticGrid()}
                  onSwitchToGrid={() => changeViewMode('grid')}
                  onFocusItem={focusItem}
                  onSelectFiles={selectFiles}
                  onOpenLightbox={openLightbox}
                  onOpenReader={openReader}
                  onInspectItem={(item, attachmentId) => openInspector(item, attachmentId)}
                  onJumpItem={jumpToResult}
                  onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
                  onClickTag={(tag) => selectNav({ kind: 'tag', tag })}
                  onAddToShelf={(item, att) => void keepOnShelf(item, att)}
                  onAddItemsToShelf={(clusterItems) => void keepItemsOnShelf(clusterItems)}
                  onDownloadAttachment={handleDownloadSingleAttachment}
                  onItemContextMenu={(e, item) => openItemContextMenu(e, item, undefined, { inSemanticGrid: true })}
                  onAttachmentContextMenu={(e, att, item) => openAttachmentContextMenu(e, att, item, undefined, { inSemanticGrid: true })}
                  onDragError={(msg) => showToast(msg)}
                />
              {:catch}
                <div role="alert">Could not load the map. <button type="button" onclick={() => changeViewMode('grid')}>Show Grid</button></div>
              {/await}
            {:else if loadingFeed && filteredItems.length === 0}
              <div class="h-full flex flex-col items-center justify-center gap-1.5 text-xs text-[var(--ink-muted)] wzyrm-loading-delayed px-6 text-center">
                <div class="flex items-center gap-2">
                  <svg class="w-3 h-3 wzyrm-spin shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.2" stroke-width="1.5" />
                    <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                  </svg>
                  <span class="font-mono-meta text-[11.5px]">
                    {startingLocalHubOnBoot
                      ? 'Starting local hub…'
                      : activeNav.kind === 'channel'
                        ? `Loading ${channelLabel(activeNav.slug)}…`
                        : 'Loading history…'}
                  </span>
                </div>
                {#if startingLocalHubOnBoot && slowLocalBoot}
                  <span class="text-[11px] text-[var(--ink-muted)]">
                    First launch can take a few seconds while your system verifies it.
                  </span>
                {/if}
              </div>
            {:else if feedError && items.length === 0}
              <div class="h-full flex flex-col items-center justify-center text-center px-6">
                <div class="w-10 h-10 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-muted)] mb-3">
                  <Icon name="alert-circle" size={18} />
                </div>
                <div class="text-[14.5px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)]">
                  Couldn't load history
                </div>
                <p class="font-mono-meta text-[11.5px] text-[var(--ink-muted)] mt-1 max-w-sm leading-relaxed">
                  {feedError}
                </p>
                <div class="mt-3.5 flex items-center gap-2">
                  <button
                    type="button"
                    onclick={retryFeedOrReconnect}
                    class="h-7 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer"
                  >
                    Retry
                  </button>
                  <button
                    type="button"
                    onclick={() => {
                      autoOpenedOnboarding = false;
                      onboardingOpen = true;
                    }}
                    class="h-7 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer"
                  >
                    Hub Setup
                  </button>
                </div>
              </div>
            {:else if audioLens}
              <AudioBrowser bind:this={audioBrowser} {libraryScope} {onLibraryPage} {selectedIds} {selectedAttachments}
                onFocus={focusItem} onJump={jumpToResult} onMenu={openAttachmentContextMenu}
                onSelect={toggleSelectAttachment} onRange={rangeSelectAttachment} onToast={showToast} />
            {:else if isFreshEmptyWelcome}
              <div class="h-full flex flex-col items-center justify-center text-center px-6">
                <div
                  data-welcome-card="true"
                  class="w-full max-w-[360px] py-6 space-y-4"
                >
                  <span class="brand-mark size-8 mx-auto" aria-hidden="true"></span>
                  <div>
                    <h2 class="text-[17px] font-semibold tracking-[-0.02em] text-[var(--ink-primary)]">
                      {welcomeTitle(inTauri && isLoopbackHub(getEffectiveHubUrl()), navigator.platform || navigator.userAgent)}
                    </h2>
                    <p class="text-[13px] text-[var(--ink-secondary)] mt-1 leading-relaxed">
                      Drop a screenshot, paste a link, or write a note.
                    </p>
                  </div>

                  <div class="space-y-3">
                    {#if welcomeNearbyHubs.length > 0}
                      {@const near = welcomeNearbyHubs[0]}
                      <div
                        data-welcome-nearby-hub="true"
                        class="rounded-lg border border-[var(--accent-border)] bg-[var(--accent-soft)]/45 px-3 py-2.5 text-left flex items-center justify-between gap-2.5"
                      >
                        <div class="min-w-0">
                          <div class="text-xs font-medium text-[var(--ink-primary)] truncate">
                            {near.transport === 'tailscale' ? `${near.name} found on Tailscale` : `${near.name} is nearby`}
                          </div>
                          <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
                            {near.transport === 'tailscale'
                              ? (near.role === 'nas' ? 'NAS · Tailscale' : 'Tailscale')
                              : (near.role === 'nas' ? 'NAS · Local Wi-Fi' : 'Local Wi-Fi')}
                          </div>
                        </div>
                        <button
                          type="button"
                          data-welcome-connect-nearby="true"
                          onclick={() => {
                            onboardingInitialNearbyHub = near;
                            onboardingInitialMode = 'remote';
                            autoOpenedOnboarding = false;
                            onboardingOpen = true;
                          }}
                          class="h-7 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11px] font-medium transition cursor-pointer shrink-0"
                        >
                          Connect
                        </button>
                      </div>
                    {/if}
                    <div class="welcome-actions">
                      <button
                        type="button"
                        data-connect-existing-library="true"
                        onclick={() => {
                          refreshStatus(true);
                          autoOpenedOnboarding = false;
                          onboardingInitialMode = 'remote';
                          onboardingOpen = true;
                        }}
                      >
                        Connect an existing library
                      </button>
                      <span aria-hidden="true"></span>
                      <button
                        type="button"
                        data-welcome-restore-backup="true"
                        onclick={() => {
                          storageInitialAction = 'restore';
                          openSettings('backups');
                        }}
                      >
                        Restore from backup
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            {:else if !libraryView && !loadingFeed && !feedError && items.length === 0 && typeFilter === 'all' && !resolvedDateFilter}
              <div class="h-full flex flex-col items-center justify-center text-center px-6">
                <div class="w-10 h-10 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-muted)] mb-3">
                  <Icon name="inbox" size={18} />
                </div>
                <div class="text-[15px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)]">
                  Nothing here yet
                </div>
              </div>
            {:else if recentView && viewMode === 'stream' && (filteredItems.length || (!resolvedDateFilter && typeFilter === 'all'))}
              <RecentDevices items={filteredItems} onShow={showIncoming} onShare={sharePost}
                onInspect={visibleInspection ? focusItem : undefined}
                onOpen={(item, att) => {
                  if (att.kind === 'image' || att.kind === 'video') openLightbox(att, item);
                  else openInspector(item, att.id);
                }}
                onDownload={handleDownloadSingleAttachment} onSend={sendClipboard} onToast={showToast}
                onConnect={() => { refreshStatus(true); addDeviceOpen = true; }} />
            {:else if !libraryView && filteredItems.length === 0}
              <div class="h-full flex flex-col items-center justify-center text-center px-6">
                <div class="text-[13.5px] font-medium text-[var(--ink-primary)]">
                  No matching items
                </div>
              </div>
            {:else if viewMode !== 'stream'}
              {@const Browser = viewMode === 'list' ? FilesListView : MediaGrid}
              <Browser
                  bind:this={browseRef}
                  {libraryScope}
                  {onLibraryPage}
                  inspection={visibleInspection}
                  preferences={sheet}
                  {quietMode} today={localDay}
                  onPreferences={changeSheet}
                  sort={filesSort}
                  onSort={changeFilesSort}
                  onFocusItem={focusItem}
                  onSelectFiles={selectFiles}
                  items={filteredItems}
                  activeTag={activeNav.kind === 'tag' ? activeNav.tag : undefined}
                  {selectedIds}
                  {selectedAttachments}
                  {selectedPosts}
                  scrollContainer={feedViewportEl ?? null}
                  {storageAvailable}
                  {storageVolumeLabel}
                  onReconnectStorage={handleReconnectStorage}
                  onOpenLightbox={openLightbox}
                  onCompare={(att, item, reference) => showLightbox({ att, item, compareId: reference.id })}
                  onInspectAttachment={(att, item) => openInspector(item, att.id)}
                  onOpenTabDump={(target) => openTabDump(target.id)}
                  onOpenArena={openArena}
                  onJumpItem={jumpToResult}
                  onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
                  onClickTag={(tag) => selectNav({ kind: 'tag', tag })}
                  onRemoveAttachmentTag={removeAttachmentTag}
                  onToggleSelectAttachment={toggleSelectAttachment}
                  onRangeSelectAttachment={rangeSelectAttachment}
                  onDownloadAttachment={handleDownloadSingleAttachment}
                  onItemContextMenu={(e, item) => openItemContextMenu(e, item)}
                  onAttachmentContextMenu={(e, att, item) => openAttachmentContextMenu(e, att, item)}
                  onDragError={(msg) => showToast(msg)}
                />
            {:else}
              <div bind:this={streamEl} class="max-w-3xl mx-auto pb-4">
                <StreamWindow items={streamItems} viewport={feedViewportEl} {headAtTop} focused={focusedItemId}
                  jump={highlightedItemId} anchor={restoringAnchor} reading={() => feedScroll.reading}>
                {#snippet children(it, idx)}
                  {#if streamDays[idx] !== streamDays[idx - 1]}
                    <div class="flex items-center gap-3 py-2.5">
                      <div class="flex-1 h-px bg-[var(--border-hairline)]"></div>
                      <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">{streamDays[idx]}</span>
                      <div class="flex-1 h-px bg-[var(--border-hairline)]"></div>
                    </div>
                  {/if}

                  {#if it.metadata?.kind === 'tab_dump'}
                    <TabDumpCard
                      item={it}
                      inspecting={!!visibleInspection}
                      showChannelBadge={activeNav.kind !== 'channel'}
                      highlighted={highlightedItemId === it.id}
                      focused={focusedItemId === it.id}
                      onOpen={(target) => openTabDump(target.id)}
                      onFocusItem={focusItem}
                      onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
                      onTogglePin={handleTogglePin}
                      onKeep={keepItem}
                      onContextMenu={(e, target) => openItemContextMenu(e, target)}
                      onToast={(msg) => showToast(msg)}
                    />
                  {:else}
                    <ItemCard
                      item={it}
                      activeTag={activeNav.kind === 'tag' ? activeNav.tag : undefined}
                      {device}
                      grouped={it.id !== historyHeader && continuesCapture(streamItems[idx - 1], it)}
                      onProvenance={restoreSource}
                      {restoreLoop}
                      showChannelBadge={activeNav.kind !== 'channel'}
                      highlighted={highlightedItemId === it.id}
                      focused={focusedItemId === it.id}
                      auditionActive={focusedItemId === it.id}
                      {auditionNonce}
                      {auditionToggleNonce}
                      {selectedIds}
                      {selectedAttachments}
                      {selectedPosts}
                      themeKey={resolvedTheme}
                      downloadState={activeDownloads[it.id] ?? null}
                      {storageAvailable}
                      {storageVolumeLabel}
                      onReconnectStorage={handleReconnectStorage}
                      onFocusItem={focusItem}
                      onInspectItem={(target) => openInspector(target)}
                      onInspectAttachment={(att, target) => openInspector(target, att.id)}
                      onOpenLightbox={openLightbox}
                      onOpenReader={openReader} onItemUpdated={upsertLocalItem}
                      onExpandEmbed={feedScroll.release}
                      onOpenThread={openReplyThread}
                      onOpenArena={openArena}
                      onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
                      onClickTag={(tag) => selectNav({ kind: 'tag', tag })}
                      onTogglePin={handleTogglePin}
                      onKeep={keepItem}
                      onAddTag={changeTags}
                      onRemoveTag={(target, tag) => changeTags(target, [], [tag])}
                      onRemoveAttachmentTag={removeAttachmentTag}
                      onRetryMedia={handleRetryItemMedia}
                      onToggleSelectAttachment={toggleSelectAttachment}
                      onRangeSelectAttachment={rangeSelectAttachment}
                      onDownloadAttachment={handleDownloadSingleAttachment}
                      onMoveItem={moveItemIdToChannel}
                      onItemContextMenu={openItemContextMenu}
                      onAttachmentContextMenu={openAttachmentContextMenu}
                      onDragError={(msg) => showToast(msg)}
                    />
                  {/if}
                  {#if it.id === recallId}{@render recallHint()}{/if}
                {/snippet}
                </StreamWindow>
              </div>
            {/if}
          </div>

          {#if !semanticView && newItemCount && (!hasNewer && !awayFromLatest && !historyError || latestAtTop)}
            <button type="button" class="new-items" data-wzyrm-part="new-items" aria-live="polite"
              style:bottom={latestAtTop ? undefined : (actionsHeight ? actionsHeight + 28 : 12) + 'px'}
              style:top={latestAtTop ? '12px' : undefined} onclick={showLatest}>
              {newItemCount} new {newItemCount === 1 ? 'item' : 'items'}
              <Icon name="arrow-up" size={14} class={latestAtTop ? '' : 'rotate-180'} />
            </button>
          {/if}
          {#if !semanticView && !loadingFeed && !feedError && (hasNewer || awayFromLatest || historyError)}
            <div class="absolute inset-x-0 flex justify-center gap-2 pointer-events-none" style:bottom={`${actionsHeight ? actionsHeight + 32 : 14}px`}>
              {#if historyError}
                <button type="button" class="jump-latest" onclick={() => { historyError = false; checkFeedPosition(); }}>Retry loading history</button>
              {/if}
              {#if newItemCount && !latestAtTop}
                <button type="button" class="jump-latest" data-wzyrm-part="new-items" aria-live="polite" onclick={() => hasNewer ? void jumpLatest() : showLatest()}>
                  {newItemCount} new {newItemCount === 1 ? 'item' : 'items'}
                  <Icon name="arrow-up" size={14} class="rotate-180" />
                </button>
              {:else if hasNewer || awayFromLatest}
                <button type="button" class="jump-latest" onclick={jumpLatest}>
                  <Icon name={headAtTop ? 'arrow-up' : 'chevron-down'} size={14} /> Jump to latest
                </button>
              {/if}
            </div>
          {/if}

          {#if !pinnedCoversFeed}{@render selectionActions()}{/if}
        </div>

        {/if}

        <div class="compose-area relative flex flex-col min-h-0" bind:clientHeight={composeHeight}>
        {#if recallId && (viewMode !== 'stream' || recentView || audioLens || !filteredItems.some(item => item.id === recallId))}
          {@render recallHint()}
        {/if}
        {#key activeLibraryId}
          <ShelfBar {shelf} {channels} {channelRedirects} bind:extraHeight={shelfHeight} onReveal={jumpToItem} status={statusInfo} connected={wsConnected && activeLibraryId === serverInfo?.library_id} onNotify={showToast}
            onRenameAttachment={saveFilename}
            getItems={() => [...items, ...semanticItems, ...threadReplies, ...pinnedItems]}
            onRemoved={(message, restore, id) => offerUndo(message, restore, 'shelf:' + id)}
            onPosted={(it, library) => { if (activeLibraryId === library) acceptSaved(it); }} />
        {/key}
        {#if (!activeTabDumpId && !activeArena) || !panels}
        <Composer
          bind:this={composerRef}
          focusShortcut={formatComboDisplay(hotkeys.focus_composer)}
          onOpenShelf={inTauri && !$shelf.entries.length ? () => openShelfWindow().catch((err) => showToast(String(err))) : undefined}
          onRestoreShelf={!$shelf.entries.length && $shelf.lastClearedShelf.length
            ? () => shelf.restore().catch((err) => showToast(err.message)) : undefined}
          {channels}
          channel={destination}
          {recovery}
          onPick={channel => composerDrafts.pick(channel, capture, defaultCapture)}
          draft={capture.draft}
          sending={saving > 0}
          progress={uploadProgress}
          offline={isOffline}
          onSubmit={handleSendDrop}
        />
        {/if}
        </div>

        <PointerDropPalette {channels} bind:draggingFiles libraryId={activeLibraryId}
          destination={channelLabel(destination)}
          onStage={stageDrop} onSave={dropOnChannel} />
        {#if !pinnedCoversFeed}{@render actionToast()}{/if}
      </main>

      {#snippet actionToast()}
        {#if toast}
          {@const dock = pinnedCoversFeed ? 0 : composeHeight + shelfHeight}
          <div
            role="status"
            data-wzyrm-part="action-toast"
            bind:clientHeight={toastHeight}
            use:positionActionToast={importModal.open ? 10 : dock + (actionsHeight ? actionsHeight + 16 : 0) + 38}
            class={`fixed ${importModal.open ? 'z-[60]' : 'z-50'} px-3 py-2 rounded-lg bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] text-xs flex items-center gap-2 animate-item-in`}
            style="box-shadow: var(--shadow-popover);"
          >
            <span class={toast.wrap ? 'min-w-0 max-w-md [overflow-wrap:anywhere]' : 'truncate max-w-[min(55vw,28rem)]'}>{toast.msg}</span>
            {#if toast.actionLabel && toast.onAction}
              <button
                type="button"
                onclick={() => {
                  const fn = toast?.onAction;
                  toast = null;
                  fn?.();
                }}
                class="px-2 py-0.5 rounded-[var(--radius-control)] bg-[color-mix(in_srgb,var(--action-primary-ink)_7%,transparent)] hover:bg-[var(--action-primary-hover)] font-medium cursor-pointer shrink-0"
              >
                {toast.actionLabel}
              </button>
              {#if toast.secondary}
                <button type="button" class="shrink-0 px-1.5 py-0.5 rounded-md hover:bg-[var(--action-primary-hover)] cursor-pointer"
                  onclick={() => {
                    const run = toast?.secondary?.run;
                    toast = null;
                    run?.();
                  }}>{toast.secondary.label}</button>
              {/if}
              <button
                type="button"
                onclick={() => (toast = null)}
                class="p-0.5 rounded-[var(--radius-control)] hover:bg-[var(--action-primary-hover)] cursor-pointer shrink-0"
                aria-label="Dismiss"
              >
                <Icon name="x" size={12} />
              </button>
            {/if}
          </div>
        {/if}
      {/snippet}

      <PinnedDrawer
        selection={pinnedCoversFeed ? selectionActions : undefined}
        open={pinnedDrawerOpen}
        channel={activeChannel}
        items={pinnedItems}
        loading={loadingPinned}
        total={pinPage.before ? pinTotal : null}
        onMore={pinPage.before ? () => loadPinnedForActiveChannel({ before: pinPage.before }) : undefined}
        error={pinnedError}
        {selectedIds}
        {selectedAttachments}
        onClose={() => (pinnedDrawerOpen = false)}
        onRetry={() => loadPinnedForActiveChannel()}
        onJumpItem={jumpFromPins}
        onClickTag={(tag) => selectNav({ kind: 'tag', tag })}
        onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
        onItemContextMenu={openItemContextMenu}
        onAttachmentContextMenu={openAttachmentContextMenu}
        onUnpin={handleTogglePin}
        onOpenLightbox={openLightbox}
        onToggleSelectAttachment={toggleSelectAttachment}
        onRangeSelectAttachment={rangeSelectAttachment}
        onDownloadAttachment={handleDownloadSingleAttachment}
        onDragError={(msg) => showToast(msg)}
      />

      <ThreadDrawer
        bind:this={threadDrawerRef}
        {device}
        onProvenance={restoreSource}
        parentItem={activeReplyParent}
        threadId={activeReplyThreadId}
        {selectedPosts}
        draft={replyDraft}
        recovery={replyRecovery}
        onOpenArena={openArena}
        replies={threadReplies}
        loading={loadingReplies}
        onOlder={replyPage.before ? () => activeReplyParent && loadReplyPage(activeReplyParent, { before: replyPage.before }) : undefined}
        onNewer={replyPage.after ? () => activeReplyParent && loadReplyPage(activeReplyParent, { after: replyPage.after }) : undefined}
        error={repliesError}
        sending={sendingReplies > 0}
        offline={isOffline}
        {selectedIds}
        {selectedAttachments}
        themeKey={resolvedTheme}
        {activeDownloads}
        {storageAvailable}
        {storageVolumeLabel}
        onReconnectStorage={handleReconnectStorage}
        onRetryMedia={handleRetryItemMedia}
        onClose={() => {
          activeReplyParent = null;
          composerDrafts.clearReplyPick();
          loadingReplies = false;
          repliesError = null;
        }}
        onRetry={() => activeReplyParent && openReplyThread(activeReplyParent)}
        onOpenThread={openReplyThread}
        onSendReply={handleSendReply}
        onInspectItem={(target) => openInspector(target)}
        onInspectAttachment={(att, target) => openInspector(target, att.id)}
        onOpenLightbox={openLightbox}
        onOpenReader={openReader} onItemUpdated={upsertLocalItem}
        onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
        onClickTag={(tag) => selectNav({ kind: 'tag', tag })}
        onTogglePin={handleTogglePin}
        onKeep={keepItem}
        onAddTag={changeTags}
        onRemoveTag={(target, tag) => changeTags(target, [], [tag])}
        onRemoveAttachmentTag={removeAttachmentTag}
        onToggleSelectAttachment={toggleSelectAttachment}
        onRangeSelectAttachment={rangeSelectAttachment}
        onDownloadAttachment={handleDownloadSingleAttachment}
        onMoveItem={moveItemIdToChannel}
        onItemContextMenu={openItemContextMenu}
        onAttachmentContextMenu={openAttachmentContextMenu}
        onDragError={(msg) => showToast(msg)}
      />

      {#if panels}
        <panels.InspectorDrawer
          item={inspectedItem}
          libraryId={activeLibraryId}
          {selectedAttachments}
          selectedAttId={inspectedTarget?.attachmentId ?? null}
          onSelectAttachment={(attachmentId) => focusItem(inspectedItem, attachmentId)}
          edit={inspectedTarget?.edit} editor={noteEditor}
          onAroundTime={openAroundTime}
          getHubPin={itemHubPin}
          onClose={() => (inspectedTarget = null)}
          onTogglePin={handleTogglePin}
          onSaveNote={async (target, nextBody, expected) => {
            const library = activeLibraryId;
            const current = () => library === activeLibraryId && channelsAreCurrent();
            if (!current()) throw new Error('Library changed');
            let conflict = false;
            const response = updateItem(target.id, { body: nextBody, expected_body: expected }).catch(error => {
              if (!current() || !(error instanceof HttpError) || error.status !== 409) throw error;
              conflict = true;
              return fetchItem(target.id);
            });
            const updated = await itemWrites.save(target.id, response);
            if (!updated && conflict) throw new Error('The post changed again');
            if (!updated) return 'superseded' as const;
            if (conflict) return { conflict: updated.body ?? '' };
          }}
          onAddTag={changeTags}
          onRemoveTag={(target, tag) => changeTags(target, [], [tag])}
          onAddAttachmentTag={(target, file, tags) => changeTags(target, tags, [], file)}
          onRemoveAttachmentTag={removeAttachmentTag}
          onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
          onClickTag={(tag) => selectNav({ kind: 'tag', tag })}
          onSearchExtension={(ext) => openQuickFind(null, `ext:${ext}`)}
          onSearchColor={(hex) => openQuickFind(null, `type:image color:${hex}`)}
          onOpenLightbox={openLightbox}
          onOpenTabDump={(target) => openTabDump(target.id)}
          onDownloadAttachment={handleDownloadSingleAttachment}
          onRevealAttachment={handleRevealAttachment}
          onRemoveFile={removeAttachment}
          onRenameAttachment={saveFilename}
          onDeletePost={deletePost}
          onShareFile={(att) => shareFiles([att])}
          onToast={(msg) => showToast(msg)}
        />
      {/if}
      {#if aroundAnchor}
        {#key aroundAnchor.id}
          <AroundTimeDrawer bind:this={aroundDrawerRef} inline anchor={aroundAnchor} {device} {shelf} {currentChannels} {recentRevision}
            onClose={() => aroundAnchor = null} onJump={jumpToResult} />
        {/key}
      {/if}
      </div>
      {#if !activeArena && !activeTabDumpId && !narrowSidebar.current}
        <RightUtilityRail actions={utilities} onAction={runUtility} />
      {/if}
    </div>

    {#key connectionRevision}
      <PersistentAudioDock hidden={quietMode || !!audioBrowser?.hasPreviewControls()} onJump={jumpToResult} />
      <IncomingDeviceToast bind:this={incoming} {shelf} {currentChannels} accept={acceptHandoffs}
        bottomSpace={composeHeight + shelfHeight + (newItemCount && !latestAtTop ? 36 : 0) + (actionsHeight ? actionsHeight + 16 : 0) + (toast ? toastHeight + 10 : 0)} onShow={showIncoming} />
    {/key}
    <StatusStrip
      appVersion={desktopVersion || $updates.androidAppVersion || undefined} {hubNotice} updateVersion={$updates.reminder} updating={!!$updates.progress}
      onOpenUpdates={() => openUpdates()} onOpenHubNotice={() => { openSettings('general'); updatesRequest++; }}
      {wsConnected} {isOffline} {offlineDrops} {channels} retryingOutbox={flushingQueue || changingDrop || saving > 0}
      {reconnectingStorage} status={statusInfo} {serverInfo} migration={storageMigration} {activeImport}
      onOpenImport={(batch) => { importModal = { open: true, batch }; }}
      onOpenSetup={() => { refreshStatus(true); autoOpenedOnboarding = false; onboardingInitialMode = null; onboardingOpen = true; }}
      onOpenSettings={() => openSettings('devices')} onOpenStorage={() => { storageInitialAction = 'none'; openSettings('storage'); }}
      onOpenHotkeys={() => openSettings('hotkeys')} onReconnectStorage={handleReconnectStorage}
      onRetryAllOutbox={() => flushOfflineQueue({ includeFailed: true, reviewed: offlineDrops })}
      onRetryOutboxItem={(id) => flushOfflineQueue({ includeFailed: true, targetIds: [id], reviewed: offlineDrops })}
      onDiscardOutboxItem={id => editTransfer(id, 'discard')} onRestoreOutboxItem={id => editTransfer(id, 'restore')}
      onChangeOutboxDestination={(id, target) => editTransfer(id, 'change', target)}
    />
  </div>

  {#if trashOpen && panels}
    <panels.TrashView entries={trashEntries} version={trashVersion} error={trashError} onRefresh={refreshTrash}
      onRestore={async entry => { await restoreFromTrash(entry); }} onPurge={permanentlyDelete} onClose={() => { trashOpen = false; trashEntries = null; }} />
  {/if}

  {#if quickFind && QuickFind}
    {#key quickFind}
      <QuickFind
        bind:this={quickFindRef}
        scopeChannelSlug={quickFind.scope}
        initialQuery={quickFind.query}
        initialState={quickFind}
        initialImage={quickFindImage}
        workspace={{ ...workspaceToSave(), query: workspaceQuery(activeNav), title: headerTitle }}
        channels={displayChannels(channels)}
        {tags}
        libraryId={activeLibraryId}
        {shelf}
        status={statusInfo}
        recentItems={items}
        {recentRevision}
        deviceName={device.name}
        onClose={goBack}
        onSelectChannel={(slug) => selectAndFocusComposer({ kind: 'channel', slug })}
        onSelectItem={(item, request, target) => openSearchResult(item, item.match_context, request, target?.attachment_id)}
        onPinView={handlePinView}
      />
    {/key}
  {/if}

  {#if $sampleEditor}
    {#await import('./components/SampleEditor.svelte') then editor}
      <editor.default bind:this={sampleEditorRef} target={$sampleEditor} onSaved={savedInPreview}
        onUpdated={upsertLocalItem} onClose={() => sampleEditor.set(null)} />
    {/await}
  {/if}
  {#if importModal.open}
    {#await import('./components/import/DiscordImportModal.svelte') then mod}
      <mod.default initialBatch={importModal.batch} liveBatch={activeImport} {channels} {categories}
        onClose={() => { importModal = { open: false, batch: null }; }}
        onBatchChange={(batch) => { activeImport = mergeActiveImportBatch(activeImport, batch); }}
        onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })} />
    {/await}
  {/if}

  {#if lightboxEntry}
    <Lightbox
      shelfCombo={hotkeys.add_to_shelf}
      bind:this={lightboxRef}
      entry={lightboxEntry}
      onShelf={keepOnShelf}
      items={lightboxList}
      {selectedIds}
      {selectedAttachments}
      onToggle={toggleSelectAttachment}
      onNavigate={(next) => lightboxEntry = { ...next, peek: lightboxEntry?.peek }}
      initialShowText={lightboxEntry.match?.source === 'ocr'}
      highlightQuery={lightboxEntry.match}
      initialTimestampMs={lightboxEntry.match?.timestamp_ms}
      {tauriMac}
      --window-zoom={uiZoom}
      {storageAvailable}
      {storageVolumeLabel}
      onReconnectStorage={handleReconnectStorage}
      onClose={closeLightbox}
      onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
      onInspect={(att, target) => {
        closeLightbox();
        openInspector(target, att.id);
      }}
      onDownload={handleDownloadSingleAttachment}
      channel={activeArena?.parent.channel_id || homeChannelId}
      onSaved={savedInPreview}
    />
  {/if}

  {#if panels}
    <panels.ReaderModal libraryId={activeLibraryId} link={readerLink} quote={readerQuote} highlightQuery={readerMatch} channel={activeArena?.parent.channel_id || homeChannelId}
      onSaved={savedInPreview} onItemUpdated={upsertLocalItem} onClose={goBack} />

    <panels.SettingsModal
      open={settingsOpen} initialTab={settingsTab} {updates} {hubNotice} {desktopVersion} {updatesRequest}
      {restartBlock} {offlineCount} {themeMode} {customThemes} {safeThemeActive}
      autoDownloadMedia={mediaPrefsReady ? autoDownloadMedia : undefined} {autoDownloadDirectFiles} {mediaPlatforms}
      {autoTagEnabled} {autoTagMax} {autoTagVocabularyOnly} {hotkeys} {hotkeyError} {channels} {routingRules}
      {serverInfo} status={settingsStatus} {wsConnected} {installingMediaTools} {mediaToolsError}
      {reconnectingStorage} {devicesRefreshNonce} deviceLabel={device.name} {acceptHandoffs}
      onSaveDevice={saveDeviceLabel} onSetHandoffs={setHandoffs} {uiZoom} migration={storageMigration}
      {liveBackupStatus} {liveHandoff} {activeImport} {offlineCachedBlobs} {offlineCachedBytes} {storageInitialAction}
      onClose={() => { settingsOpen = false; storageInitialAction = 'none'; }}
      onStartDiscordImport={() => { importModal = { open: true, batch: null }; }}
      onOpenImportBatch={(batch) => { importModal = { open: true, batch }; }}
      onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
      onImportBatchUpdated={(batch) => { activeImport = mergeActiveImportBatch(activeImport, batch); }}
      onChangeTheme={handleChangeTheme} onChangeUiZoom={(z) => applyUiZoom(z, false)}
      onRefreshThemes={refreshCustomThemesList} onReloadActiveCustomTheme={handleReloadActiveCustomTheme}
      onToggleAutoDownloadMedia={handleToggleAutoDownloadMedia} onToggleDirectFiles={handleToggleDirectFiles}
      onToggleMediaPlatforms={handleToggleMediaPlatforms} onChangeAutoTagPrefs={handleChangeAutoTagPrefs}
      onInstallMediaTools={(opts) => handleInstallMediaTools(opts)} onReconnectStorage={handleReconnectStorage}
      onRefreshStatus={refreshStatus} onMigrationChange={(next) => (storageMigration = next)}
      onHandoffChange={(next) => (liveHandoff = next)} onSwitchToHub={handleSwitchToHub}
      onLibraryRestored={handleLibraryRestored} onOpenAddDevice={() => { refreshStatus(true); addDeviceOpen = true; }}
      onToast={(msg) => showToast(msg)} onUpdateHotkeys={handleUpdateHotkeys} {rulesSync}
      onOpenSetup={() => { refreshStatus(true); autoOpenedOnboarding = false; onboardingInitialMode = null; onboardingOpen = true; }}
    />

    <panels.AddDeviceModal
      open={addDeviceOpen}
      status={statusInfo}
      pendingRequest={pendingPairingRequest}
      {pairedDevice} {firstDrop} onShow={showIncoming}
      onClose={() => (addDeviceOpen = false)}
      onRefreshStatus={refreshStatus}
      onPaired={(device) => {
        pairedDevice = device;
        firstDrop = null;
        devicesRefreshNonce += 1;
      }}
      onDismissPendingRequest={(id) => {
        if (pendingPairingRequest?.id === id) pendingPairingRequest = null;
      }}
      onToast={(msg) => showToast(msg)}
    />

    <panels.OnboardingModal
      open={onboardingOpen}
      {pairedDevice} {firstDrop} onShow={showIncoming}
      initialMode={onboardingInitialMode}
      initialNearbyHub={onboardingInitialNearbyHub}
      localItemCount={totalLibraryItems}
      currentLibraryId={activeLibraryId}
      status={statusInfo}
      {wsConnected}
      onTransferLocalItems={handleTransferLocalItems}
      onOpenAddDevice={() => {
        refreshStatus(true);
        addDeviceOpen = true;
      }}
      onRefreshStatus={refreshStatus}
      onClose={() => {
        onboardingOpen = false;
        onboardingInitialMode = null;
        onboardingInitialNearbyHub = null;
        autoOpenedOnboarding = false;
      }}
      onConnected={handleHubReconnected}
    />

    <panels.TabDumpModal
      open={tabDumpModalOpen}
      {channels}
      {channelRedirects}
      defaultChannelId={tabDumpModalChannelId || homeChannelId}
      onClose={() => {
        tabDumpModalOpen = false;
        tabDumpModalChannelId = null;
      }}
      onCreated={(created) => {
        acceptSaved(created);
        refreshBootstrap();
      }}
      onToast={(msg) => showToast(msg)}
    />
  {/if}

  {#if folderChannel && panels}
    <panels.ChannelFolderModal channel={folderChannel} onClose={() => folderChannel = null}
      onImported={() => { refreshLive(null); if (!wsConnected) void loadFeed(activeNav, { silent: true }); }} />
  {/if}

  {#if pendingMergeChannels && panels}
    <panels.MergeChannelsModal
      bind:this={mergeModalRef}
      sourceChannels={pendingMergeChannels}
      allChannels={channels}
      draftPreview={activeLibraryId ? draftFor.previewMergeDraft(activeLibraryId, pendingMergeChannels) : null}
      onClose={() => { pendingMergeChannels = null; }}
      onMerged={async (result) => {
        pendingMergeChannels = null;
        await applyChannelMerged(result, { seq: result.seq, fromLocalAction: true, navigate: true });
        const count = result.merged_channels?.length ?? result.source_ids?.length ?? 2;
        showToast(`Merged ${count} channels into ${channelLabel(result.target_channel)}`);
      }}
    />
  {/if}

  {#if pendingDeleteChannel}
    <div
      class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-4"
      role="dialog"
      aria-modal="true"
      aria-label={`Delete #${pendingDeleteChannel.slug}`}
    >
      <button
        type="button"
        aria-label="Cancel"
        onclick={() => !deletingChannel && (pendingDeleteChannel = null)}
        use:overlayDrag class="fixed inset-0 cursor-default"
      ></button>
      <div
        data-wzyrm-part="modal"
        use:focusPanel
        tabindex="-1"
        use:escape={() => { if (!deletingChannel) pendingDeleteChannel = null; }}
        class="relative z-10 w-full max-w-[380px] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] p-4 space-y-3 animate-item-in"
        style="box-shadow: var(--shadow-popover);"
      >
        <div data-tauri-drag-region class="text-[14px] font-semibold text-[var(--ink-primary)]">
          Delete #{pendingDeleteChannel.slug}?
        </div>
        <p class="text-xs text-[var(--ink-muted)] leading-relaxed">
          Items in this channel will no longer appear in the channel list. This cannot be undone from the UI.
        </p>
        <div class="pt-1 flex items-center justify-end gap-2">
          <button
            type="button"
            disabled={deletingChannel}
            use:autofocus
            onclick={() => (pendingDeleteChannel = null)}
            class="h-8 px-3 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-xs font-medium text-[var(--ink-primary)] transition cursor-pointer"
          >
            Cancel
          </button>
          <button
            type="button"
            disabled={deletingChannel}
            onclick={confirmDeleteChannel}
            class="h-8 px-3 rounded-md danger-action text-xs font-medium cursor-pointer disabled:opacity-50"
          >
            {deletingChannel ? 'Deleting…' : 'Delete Channel'}
          </button>
        </div>
      </div>
    </div>
  {/if}

  {#if pendingPairingRequest && !addDeviceOpen}
    <div
      data-global-pairing-approval="true"
      use:overlayDrag
      class="fixed bottom-10 right-4 z-50 w-[308px] rounded-xl bg-[var(--bg-elevated)] border border-[var(--accent-border)] p-3.5 space-y-2.5 animate-item-in"
      style="box-shadow: var(--shadow-popover);"
      role="dialog"
      aria-label={`Allow ${pendingPairingRequest.device_name}?`}
    >
      <div data-tauri-drag-region class="flex items-start justify-between gap-2">
        <div class="min-w-0">
          <div class="text-[13px] font-semibold text-[var(--ink-primary)] truncate">
            Allow {pendingPairingRequest.device_name}?
          </div>
          <div class="text-[11px] text-[var(--ink-muted)] mt-0.5 truncate">
            {#if pendingPairingRequest.transport === 'tailscale' || pendingPairingRequest.tailscale_user}
              Via Tailscale{pendingPairingRequest.tailscale_user ? ` · ${pendingPairingRequest.tailscale_user}` : ''}
            {:else if pendingPairingRequest.transport === 'lan'}
              Via Local Wi-Fi
            {:else}
              Confirm both devices show this code
            {/if}
          </div>
        </div>
        <button
          type="button"
          onclick={() => (pendingPairingRequest = null)}
          class="p-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer shrink-0"
          aria-label="Dismiss pairing prompt"
        >
          <Icon name="x" size={12} />
        </button>
      </div>

      <div class="py-1.5 text-center rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[18px] font-semibold text-[var(--ink-primary)]">
        <PairingCode code={pendingPairingRequest.verify_code} />
      </div>

      <div class="flex items-center justify-end gap-1.5">
        <button
          type="button"
          disabled={globalPairingBusy}
          onclick={handleGlobalDenyPairing}
          class="h-7 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer disabled:opacity-50"
        >
          Deny
        </button>
        <button
          type="button"
          disabled={globalPairingBusy}
          onclick={handleGlobalApprovePairing}
          class="h-7 px-3.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
        >
          {globalPairingBusy ? 'Allowing…' : 'Allow'}
        </button>
      </div>
    </div>
  {/if}

  <DragPreview />
  {#if sharing}
    <ShareDialog targets={sharing} status={statusInfo} onClose={() => sharing = null}
      onSent={() => showToast('Sent to your devices')} onCopied={() => showToast('24h read-only link copied')} />
  {/if}
  <ContextMenu />
  {#if renameTarget}
    <RenameAttachment file={renameTarget} onSave={saveFilename} onClose={() => renameTarget = null} />
  {/if}
{/if}

<CopyFeedback />

<style>
  .welcome-actions, .recall-hint {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 12px;
    color: var(--ink-secondary);
  }
  .welcome-actions { justify-content: center; flex-wrap: wrap; gap: 0 10px; }
  .welcome-actions span { width: 3px; height: 3px; border-radius: 50%; background: var(--ink-muted); }
  .welcome-actions button { cursor: pointer; padding-block: 5px; }
  .welcome-actions button:hover { color: var(--ink-primary); text-decoration: underline; }
  @container feed (width < 398px) {
    .welcome-actions { flex-direction: column; }
    .welcome-actions span { display: none; }
  }
  .recall-hint {
    align-items: flex-start;
    width: fit-content;
    margin: 6px 12px;
    padding: 8px 10px;
    background: var(--bg-subtle);
    border-radius: var(--radius-card);
  }
  .recall-hint :global(svg) { margin-top: 2px; flex: none; }
  .recall-hint strong { color: var(--ink-primary); font-weight: 500; }
  .recall-hint p { margin-top: 2px; line-height: 1.6; }
  .recall-hint kbd {
    font: 11px var(--font-mono);
    font-variant-numeric: tabular-nums;
    padding: 1px 4px;
    border-radius: 4px;
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    white-space: nowrap;
  }
  .recall-hint button {
    margin: -3px -5px 0 4px;
    padding: 3px 5px;
    border-radius: var(--radius-control);
    cursor: pointer;
  }
  .recall-hint button:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .recall-hint button:focus-visible, .welcome-actions button:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }

  .new-items {
    position: absolute;
    z-index: 25;
    left: 50%;
    transform: translateX(-50%);
  }
  [data-wzyrm-part="new-items"] {
    pointer-events: auto;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-height: 30px;
    padding-inline: 12px;
    color: var(--ink-primary);
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    border-radius: 999px;
    font-size: 12px;
    font-weight: 500;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    box-shadow: var(--shadow-toolbar);
    cursor: pointer;
  }
  [data-wzyrm-part="new-items"]:hover { background: var(--bg-hover); }
  .jump-latest:not([data-wzyrm-part]) {
    pointer-events: auto;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    cursor: pointer;
    padding: 6px 12px;
    border: 1px solid var(--border-subtle);
    border-radius: 20px;
    background: var(--bg-elevated);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    box-shadow: var(--shadow-toolbar);
  }
  .jump-latest:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .history-button {
    display: grid;
    place-items: center;
    width: 24px;
    height: 28px;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    cursor: pointer;
  }
  .history-button:hover:enabled { background: var(--bg-hover); color: var(--ink-primary); }
  .history-button:disabled { color: var(--ink-faint); cursor: default; }
  .header-channel-symbol {
    place-items: center;
    flex: none;
    color: var(--ink-muted);
  }
  .header-channel-symbol[data-row-tint] {
    width: 22px;
    height: 22px;
    border-radius: var(--radius-control);
    background: var(--r-bg);
    color: var(--r-ink);
  }
</style>
