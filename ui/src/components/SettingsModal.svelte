<script lang="ts">
  import { channelLabel } from '../lib/channels';
  import { autofocus, escape, focusNearest, focusPanel, overlayDrag, restoreFocus } from '../lib/focus';
  import { onMount, tick, untrack } from 'svelte';
  import { unchangedForm } from '../lib/nameForm';
  import { parseTags } from '../lib/tags';
  import { privateAccessUrl } from '../lib/pairing';
  import { formatShareExpiry, shareLinkUrl, shareReachability } from '../lib/shareReachability';
  import type {
    APIToken,
    BackupStatus,
    Channel,
    HandoffState,
    PairedDevice,
    RoutingRule,
    ServerInfo,
    ShareLink,
    StatusResponse,
    StorageMigrationState
  } from '../lib/types';
  import {
    BUILTIN_THEMES,
    clearCachedCustomThemeCss,
    fetchCustomThemeCss,
    isCustomThemeMode,
    loadThemeCacheEntry,
    MAX_THEME_CSS_BYTES,
    parseThemeHeader,
    proposeThemeSlug,
    validateThemeWithFallback,
    type CustomThemeMeta,
    type ThemeMode,
    type ThemeValidationResult
  } from '../lib/theme';
  import { ESSENTIAL_THEME_STARTER, FULL_THEME_STARTER } from '../lib/themeStarters';
  import {
    comboFromKeyboardEvent,
    defaultHotkeyMap,
    findHotkeyConflict,
    formatComboDisplay,
    HOTKEY_DEFS,
    isCompositionKey,
    isMacPlatform,
    type HotkeyActionDef,
    type HotkeyActionId,
    type HotkeyMap
  } from '../lib/hotkeys';
  import {
    createRoutingRule,
    createToken,
    deleteCustomTheme,
    deleteRoutingRule,
    deleteShare,
    disableTailscaleServe,
    enableTailscaleServe,
    getEffectiveHubUrl,
    HttpError,
    listDevices,
    listRoutingRules,
    listShares,
    listTokens,
    renameDevice,
    revokeDevice,
    revokeToken,
    startEmbeddedTailscale,
    stopEmbeddedTailscale,
    updatePrefs,
    updateRoutingRule,
    uploadCustomTheme
  } from '../lib/api';
  import MediaToolsPrompt from './MediaToolsPrompt.svelte';
  import {
    getDoubleCopyCapabilities,
    getDoubleCopyEnabled,
    getHostSettings,
    isTauri,
    listenTauriEvent,
    openExternalUrl,
    setDoubleCopyEnabled,
    setHostSettings,
    type DoubleCopyCapabilities,
    type HostSettings
  } from '../lib/native';
  import { formatBytes, formatRelativeDate, formatTimeExact } from '../lib/format';
  import MediaSources from './MediaSources.svelte';
  import Icon, { type IconName } from './Icon.svelte';
  import GlobalShortcutEditor from './GlobalShortcutEditor.svelte';
  import StoragePanel from './StoragePanel.svelte';
  import BackupsPanel from './BackupsPanel.svelte';
  import ImportPanel from './import/ImportPanel.svelte';
  import type { ImportBatch } from '../lib/discordImport';
  import UpdateDetails from './UpdateDetails.svelte';
  import ThemePreview from './ThemePreview.svelte';
  import type { UpdateController } from '../lib/updates';
  import { summarizeMediaTools } from '../lib/downloads';

  export type SettingsTab =
    | 'general'
    | 'rules'
    | 'devices'
    | 'storage'
    | 'backups'
    | 'import'
    | 'connection'
    | 'hotkeys'
    | 'tokens';

  let {
    open,
    initialTab = 'general',
    updates,
    hubNotice,
    desktopVersion,
    updatesRequest,
    restartBlock,
    offlineCount,
    themeMode,
    customThemes = [],
    safeThemeActive = false,
    autoDownloadMedia,
    autoDownloadDirectFiles,
    mediaPlatforms = {},
    autoTagEnabled = true,
    autoTagMax = 2,
    autoTagVocabularyOnly = false,
    hotkeys,
    hotkeyError = '',
    channels = [],
    routingRules = [],
    serverInfo,
    status,
    wsConnected,
    installingMediaTools = false,
    mediaToolsError = null,
    reconnectingStorage = false,
    devicesRefreshNonce = 0,
    deviceLabel,
    acceptHandoffs,
    onSaveDevice,
    onSetHandoffs,
    uiZoom = 1,
    migration = null,
    liveBackupStatus = null,
    liveHandoff = null,
    activeImport = null,
    offlineCachedBlobs = 0,
    offlineCachedBytes = 0,
    storageInitialAction = 'none',
    onClose,
    onStartDiscordImport,
    onOpenImportBatch,
    onJumpChannel,
    onImportBatchUpdated,
    onChangeTheme,
    onChangeUiZoom,
    onRefreshThemes,
    onReloadActiveCustomTheme,
    onToggleAutoDownloadMedia,
    onToggleDirectFiles,
    onToggleMediaPlatforms,
    onChangeAutoTagPrefs,
    onInstallMediaTools,
    onReconnectStorage,
    onRefreshStatus,
    onMigrationChange,
    onHandoffChange,
    onSwitchToHub,
    onLibraryRestored,
    onOpenAddDevice,
    onToast,
    onUpdateHotkeys,
    onRulesChanged,
    onOpenSetup
  }: {
    open: boolean;
    initialTab?: SettingsTab;
    updates: UpdateController;
    hubNotice: string;
    desktopVersion?: string;
    updatesRequest: number;
    restartBlock: string;
    offlineCount: number;
    themeMode: ThemeMode;
    customThemes?: CustomThemeMeta[];
    safeThemeActive?: boolean;
    autoDownloadMedia?: boolean;
    autoDownloadDirectFiles: boolean;
    mediaPlatforms?: Record<string, boolean>;
    autoTagEnabled?: boolean;
    autoTagMax?: number;
    autoTagVocabularyOnly?: boolean;
    hotkeys: HotkeyMap;
    hotkeyError?: string;
    channels?: Channel[];
    routingRules?: RoutingRule[];
    serverInfo: ServerInfo | null;
    status: StatusResponse | null;
    wsConnected: boolean;
    installingMediaTools?: boolean;
    mediaToolsError?: string | null;
    reconnectingStorage?: boolean;
    devicesRefreshNonce?: number;
    deviceLabel: string;
    acceptHandoffs: boolean;
    onSaveDevice: (name: string) => Promise<void>;
    onSetHandoffs: (enabled: boolean) => Promise<void>;
    uiZoom?: number;
    migration?: StorageMigrationState | null;
    liveBackupStatus?: BackupStatus | null;
    liveHandoff?: HandoffState | null;
    activeImport?: ImportBatch | null;
    offlineCachedBlobs?: number;
    offlineCachedBytes?: number;
    storageInitialAction?: 'none' | 'restore';
    onClose: () => void;
    onStartDiscordImport?: () => void;
    onOpenImportBatch?: (batch: ImportBatch) => void;
    onJumpChannel?: (slug: string) => void;
    onImportBatchUpdated?: (batch: ImportBatch | null) => void;
    onChangeTheme: (
      mode: ThemeMode,
      opts?: { metaOverride?: CustomThemeMeta; cssOverride?: string }
    ) => Promise<{ ok: boolean; error?: string } | void> | void;
    onChangeUiZoom?: (nextZoom: number) => void;
    onRefreshThemes: () => Promise<void>;
    onReloadActiveCustomTheme: () => Promise<{ ok: boolean; error?: string } | void>;
    onToggleAutoDownloadMedia: (enabled: boolean) => void;
    onToggleDirectFiles: (enabled: boolean) => void;
    onToggleMediaPlatforms: (ids: string[], enabled: boolean) => void;
    onChangeAutoTagPrefs?: (patch: {
      auto_tag_enabled?: boolean;
      auto_tag_max?: number;
      auto_tag_vocabulary_only?: boolean;
    }) => void;
    onInstallMediaTools?: (opts?: { forceUpdate?: boolean }) => Promise<void>;
    onReconnectStorage?: () => Promise<void> | void;
    onRefreshStatus?: (force?: boolean) => Promise<void>;
    onMigrationChange?: (next: StorageMigrationState | null) => void;
    onHandoffChange?: (next: HandoffState | null) => void;
    onSwitchToHub?: (targetUrl: string, token?: string | null) => Promise<void> | void;
    onLibraryRestored?: () => Promise<void> | void;
    onOpenAddDevice?: () => void;
    onToast?: (msg: string) => void;
    onUpdateHotkeys: (next: HotkeyMap) => void;
    onRulesChanged: (rules: RoutingRule[]) => void;
    onOpenSetup: () => void;
  } = $props();

  const inTauri = isTauri();

  let activeTab = $state<SettingsTab>('general');
  let updatesSection = $state<HTMLElement>();
  const hubVersion = $derived((status?.hub?.version || serverInfo?.version || '').replace(/^v/, ''));
  $effect(() => {
    if (!open || !updatesRequest) return;
    activeTab = 'general';
    let raf = 0;
    void tick().then(() => {
      if (!updatesSection) return;
      focusNearest(updatesSection);
      const revealFooter = () => {
        updatesSection?.querySelector<HTMLElement>('[data-update-footer]')?.scrollIntoView({ block: 'nearest' });
      };
      revealFooter();
      raf = requestAnimationFrame(revealFooter);
    });
    return () => cancelAnimationFrame(raf);
  });
  let deviceName = $state('');
  let savingHandoffs = $state(false);
  let savedTimer: ReturnType<typeof setTimeout>;
  let copyTimer: ReturnType<typeof setTimeout>;

  $effect(() => {
    if (open) deviceName = deviceLabel;
  });
  let tokens = $state<APIToken[]>([]);
  let shares = $state.raw<ShareLink[] | null>(null);
  let shareLoadFailed = $state(false);
  let shareRefresh = $state(0);
  let revokeFailed = $state('');
  let revokingShare = $state('');
  let rules = $derived(routingRules);
  let devices = $state<PairedDevice[]>([]);
  let requireDevicePairing = $state(false);
  let loadingDevices = $state(false);
  let editingDeviceId = $state<string | null>(null);
  let editingDeviceName = $state('');
  let revokingDeviceId = $state<string | null>(null);
  let advancedDevicesOpen = $state(false);
  let tailscaleActionBusy = $state(false);
  let tailscaleActionError = $state<string | null>(null);
  let tailscaleAuthUrl = $state<string | null>(null);
  let hostSettings = $state<HostSettings>({
    keep_running_in_background: false,
    launch_at_login: false
  });
  let savingHostSettings = $state(false);
  let newTokName = $state('');
  let newTokScopes = $state('channels:read,search:read,attachments:read,items:write:*');
  let revealedToken = $state<string | null>(null);
  let savedMsg = $state(false);
  let copiedKey = $state<string | null>(null);

  $effect(() => {
    if (!open) return;
    return () => {
      clearTimeout(savedTimer);
      clearTimeout(copyTimer);
      savedMsg = false;
      copiedKey = null;
    };
  });

  let themeFileInput: HTMLInputElement | undefined = $state();
  let importButton: HTMLButtonElement | undefined = $state();
  let nameInput: HTMLInputElement | undefined = $state();
  let themeError = $state<string | null>(null);
  let themeNotice = $state<string | null>(null);
  let importingTheme = $state(false);
  let committingTheme = $state(false);
  let reloadingTheme = $state(false);
  let deletingThemeId = $state<string | null>(null);
  let exportingThemeId = $state<string | null>(null);
  let themeDraftError = $state<string | null>(null);
  let themeValidateAbort: AbortController | null = null;
  type ThemeImportDraft = {
    filename: string;
    slug: string;
    name: string;
    author?: string;
    description?: string;
    appearance: 'light' | 'dark';
    swatches: string[];
    css: string;
    sizeBytes: number;
    validation: ThemeValidationResult;
    conflictExisting?: CustomThemeMeta | null;
  };
  let draftTheme = $state<ThemeImportDraft | null>(null);
  const draftExistingTheme = $derived.by(() => {
    if (!draftTheme?.slug) return null;
    return draftTheme.conflictExisting ?? customThemes.find((t) => t.id === draftTheme!.slug) ?? null;
  });

  let doubleCopyEnabled = $state(false);
  let doubleCopyCapabilities = $state<DoubleCopyCapabilities>();
  let savingDoubleCopy = $state(false);
  let doubleCopyError = $state('');

  // Add routing rule draft
  let ruleName = $state('');
  let ruleMatchChannel = $state('');
  let ruleMatchKind = $state('');
  let ruleMatchDomain = $state('');
  let ruleMatchExt = $state('');
  let ruleMatchContains = $state('');
  let ruleActionChannel = $state('');
  let ruleActionTags = $state('');
  let ruleError = $state<string | null>(null);
  let creatingRule = $state(false);
  let changingRule = $state('');
  let ruleActionError = $state('');

  let recordingAction = $state<HotkeyActionId | null>(null);
  let pendingConflict = $state<{
    action: HotkeyActionId;
    combo: string;
    conflictWith: HotkeyActionDef;
  } | null>(null);

  const tabs: { id: SettingsTab; label: string; icon: IconName }[] = [
    { id: 'general', label: 'General', icon: 'settings' },
    { id: 'rules', label: 'Rules', icon: 'sliders' },
    { id: 'devices', label: 'Devices', icon: 'smartphone' },
    { id: 'storage', label: 'Storage', icon: 'hard-drive' },
    { id: 'backups', label: 'Backups', icon: 'shield' },
    { id: 'import', label: 'Import', icon: 'download' },
    { id: 'hotkeys', label: 'Hotkeys', icon: 'keyboard' },
    { id: 'tokens', label: 'Tokens & Shares', icon: 'key' }
  ];

  function revealTab(node: HTMLButtonElement, selected: boolean) {
    function update(current: boolean) {
      if (current) void tick().then(() => node.scrollIntoView({ block: 'nearest', inline: 'nearest' }));
    }
    update(selected);
    return { update };
  }

  const activeDevices = $derived(devices.filter((d) => !d.revoked_at));

  const hotkeyGroups = $derived.by(() => {
    const categories: ('Navigation' | 'Workspace' | 'General')[] = ['Navigation', 'Workspace', 'General'];
    return categories.map((cat) => ({
      cat,
      items: HOTKEY_DEFS.filter((d) => d.category === cat)
    }));
  });

  const ytdlpDetected = $derived(
    status?.media?.ytdlp_enabled ?? status?.hub?.ytdlp_enabled ?? serverInfo?.ytdlp_enabled ?? null
  );

  const mediaSummary = $derived(
    summarizeMediaTools(status?.hub, serverInfo, status?.media, installingMediaTools)
  );

  const maxDownloadMb = $derived(
    status?.media?.max_download_mb ?? status?.hub?.max_download_mb ?? 500
  );

  const remoteShareUrl = $derived(privateAccessUrl(status?.tailscale));

  onMount(() => {
    if (!inTauri) return;
    let unlisten: (() => void) | null = null;
    let disposed = false;
    void getDoubleCopyCapabilities().then(caps => {
      if (!disposed) doubleCopyCapabilities = caps;
    });
    listenTauriEvent<{ enabled: boolean }>('wzyrm://double-copy-changed', (p) => {
      if (!disposed && typeof p?.enabled === 'boolean') doubleCopyEnabled = p.enabled;
    }).then(fn => {
      if (disposed) fn();
      else unlisten = fn;
    });
    return () => { disposed = true; unlisten?.(); };
  });

  async function refreshDevicesList() {
    loadingDevices = true;
    try {
      const res = await listDevices();
      devices = res.devices ?? [];
      requireDevicePairing = Boolean(res.require_device_pairing);
    } catch {}
    loadingDevices = false;
  }

  $effect(() => {
    const _nonce = devicesRefreshNonce;
    if (open && _nonce >= 0) {
      void refreshDevicesList();
    }
  });

  $effect(() => {
    if (open) {
      activeTab = initialTab === 'connection' ? 'devices' : initialTab;
      revealedToken = null;
      recordingAction = null;
      pendingConflict = null;
      themeError = null;
      themeNotice = null;
      themeDraftError = null;
      draftTheme = null;
      themeValidateAbort?.abort();
      themeValidateAbort = null;
      ruleError = null;
      tailscaleActionError = null;
      tailscaleAuthUrl = untrack(() => status?.tailscale?.auth_url ?? null);
      editingDeviceId = null;

      listTokens()
        .then((t) => (tokens = t))
        .catch(() => {});
      let current = true;
      const initialRules = untrack(() => routingRules);
      ruleActionError = '';
      listRoutingRules().then(list => {
        if (current && initialRules === routingRules) onRulesChanged(list);
      }).catch(() => {
        if (current && initialRules === routingRules) ruleActionError = 'Could not refresh rules. Reopen Settings to try again.';
      });

      if (inTauri) {
        doubleCopyError = '';
        getDoubleCopyEnabled().then((v) => (doubleCopyEnabled = v));
        getHostSettings().then((hs) => (hostSettings = hs));
      }
      return () => {
        current = false;
        themeValidateAbort?.abort();
        themeValidateAbort = null;
      };
    }
  });

  function deviceIcon(kind: string): IconName {
    if (kind === 'ios' || kind === 'android') return 'smartphone';
    if (kind === 'desktop') return 'laptop';
    return 'globe';
  }

  async function commitDeviceRename(dev: PairedDevice) {
    if (editingDeviceId !== dev.id) return;
    const next = editingDeviceName.trim();
    editingDeviceId = null;
    if (!next || next === dev.name) return;
    try {
      const updated = await renameDevice(dev.id, next);
      devices = devices.map((d) => (d.id === dev.id ? updated : d));
      onToast?.(`Renamed device to ${updated.name}`);
    } catch {
      onToast?.('Could not rename device');
    }
  }

  async function handleRevokeDevice(dev: PairedDevice) {
    if (revokingDeviceId) return;
    revokingDeviceId = dev.id;
    try {
      await revokeDevice(dev.id);
      devices = devices.map((d) => (d.id === dev.id ? { ...d, revoked_at: new Date().toISOString() } : d));
      onToast?.(`Removed access for ${dev.name}`);
    } catch {
      onToast?.('Could not remove device access');
    } finally {
      revokingDeviceId = null;
    }
  }

  async function handleToggleRequirePairing() {
    const next = !requireDevicePairing;
    requireDevicePairing = next;
    try {
      await updatePrefs({ require_device_pairing: next });
      onToast?.(next ? 'Remote pairing required' : 'Remote pairing requirement disabled');
    } catch {
      requireDevicePairing = !next;
      onToast?.('Could not update pairing requirement');
    }
  }

  async function handleUpdateHostSettings(patch: Partial<HostSettings>) {
    if (!inTauri || savingHostSettings) return;
    savingHostSettings = true;
    const prev = { ...hostSettings };
    const next = { ...hostSettings, ...patch };
    hostSettings = next;
    try {
      hostSettings = await setHostSettings({
        keepRunningInBackground: next.keep_running_in_background,
        launchAtLogin: next.launch_at_login
      });
    } catch {
      hostSettings = prev;
      onToast?.('Could not update background host settings');
    } finally {
      savingHostSettings = false;
    }
  }

  async function handleEnableServe() {
    if (tailscaleActionBusy) return;
    tailscaleActionBusy = true;
    tailscaleActionError = null;
    try {
      const res = await enableTailscaleServe();
      void onRefreshStatus?.(true);
      const url = res.consent_url || res.auth_url;
      if (url) {
        tailscaleAuthUrl = url;
        openExternalUrl(url).catch(() => {});
      } else if (res.error && !res.ok) {
        tailscaleActionError = res.error;
      }
    } catch (err) {
      tailscaleActionError = err instanceof Error ? err.message : 'Could not enable private access';
    } finally {
      tailscaleActionBusy = false;
    }
  }

  async function handleDisableServe() {
    if (tailscaleActionBusy) return;
    tailscaleActionBusy = true;
    tailscaleActionError = null;
    try {
      if (status?.tailscale?.embedded_active) {
        await stopEmbeddedTailscale();
      } else {
        await disableTailscaleServe();
      }
      tailscaleAuthUrl = null;
      await onRefreshStatus?.(true);
      onToast?.('Private remote access turned off');
    } catch (err) {
      tailscaleActionError = err instanceof Error ? err.message : 'Could not disable private access';
    } finally {
      tailscaleActionBusy = false;
    }
  }

  async function handleStartBuiltinTailscale() {
    if (tailscaleActionBusy) return;
    tailscaleActionBusy = true;
    tailscaleActionError = null;
    try {
      const res = await startEmbeddedTailscale();
      void onRefreshStatus?.(true);
      const ts =
        res.tailscale ??
        (res.status && 'tailscale' in res.status ? res.status.tailscale : res.status);
      const url = res.auth_url || res.consent_url || ts?.auth_url;
      if (url) {
        tailscaleAuthUrl = url;
        openExternalUrl(url).catch(() => {});
      } else if (res.error && !res.ok) {
        tailscaleActionError = res.error;
      }
    } catch (err) {
      tailscaleActionError = err instanceof Error ? err.message : 'Could not start built-in Tailscale';
    } finally {
      tailscaleActionBusy = false;
    }
  }

  async function saveDevice() {
    const name = deviceName.trim();
    if (!name) return;
    try {
      await onSaveDevice(name);
      if (!open) return;
      savedMsg = true;
      clearTimeout(savedTimer);
      savedTimer = setTimeout(() => (savedMsg = false), 1400);
    } catch {
      onToast?.('Could not update the device label');
    }
  }

  async function copyText(text: string, key: string) {
    try {
      await navigator.clipboard.writeText(text);
      if (!open) return;
      clearTimeout(copyTimer);
      copiedKey = key;
      if (key === 'template') themeError = null;
      copyTimer = setTimeout(() => copiedKey = null, 1500);
    } catch {
      if (key === 'template') {
        themeError = 'Could not copy starter CSS to clipboard. Check browser clipboard permissions.';
      } else {
        onToast?.('Could not copy to clipboard. Check browser clipboard permissions.');
      }
    }
  }

  function describeThemeError(err: unknown, fallback: string): string {
    if (err instanceof HttpError) {
      if (err.status === 401 || err.status === 403) {
        return 'Permission denied. Your session or token does not have theme write access.';
      }
      if (err.status === 413) {
        return 'Theme CSS exceeds the 512 KB size limit.';
      }
      return err.message || fallback;
    }
    if (err instanceof Error && err.message) return err.message;
    return fallback;
  }

  async function handleSelectTheme(mode: ThemeMode) {
    themeError = null;
    themeNotice = null;
    try {
      const res = await onChangeTheme(mode);
      if (res && !res.ok && res.error) {
        themeError = res.error;
      }
    } catch (err) {
      themeError = describeThemeError(err, 'Could not switch theme.');
    }
  }

  async function handleReloadTheme() {
    if (reloadingTheme) return;
    reloadingTheme = true;
    themeError = null;
    themeNotice = null;
    try {
      const res = await onReloadActiveCustomTheme();
      if (res && !res.ok) {
        themeError = res.error || 'Could not reload active custom theme.';
      } else {
        themeNotice = 'Reloaded active custom theme from hub.';
      }
    } catch (err) {
      themeError = describeThemeError(err, 'Could not reload active custom theme.');
    } finally {
      reloadingTheme = false;
    }
  }

  async function handleThemeImport(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (!file) return;

    themeError = null;
    themeNotice = null;
    themeDraftError = null;

    if (file.size === 0) {
      themeError = 'Theme file is empty.';
      return;
    }
    if (file.size > MAX_THEME_CSS_BYTES) {
      themeError = `Theme file is ${formatBytes(file.size)}, which exceeds the 512 KB limit.`;
      return;
    }

    themeValidateAbort?.abort();
    const controller = new AbortController();
    themeValidateAbort = controller;
    importingTheme = true;
    try {
      const css = await file.text();
      if (controller.signal.aborted) return;
      const actualBytes = new TextEncoder().encode(css).length;
      if (actualBytes > MAX_THEME_CSS_BYTES) {
        themeError = `Theme file is ${formatBytes(actualBytes)}, which exceeds the 512 KB limit.`;
        return;
      }
      const header = parseThemeHeader(css);
      const proposedSlug = proposeThemeSlug(file.name, header.name);
      const validation = await validateThemeWithFallback({
        id: proposedSlug || undefined,
        css,
        filename: file.name,
        signal: controller.signal
      });
      if (controller.signal.aborted) return;

      const finalSlug = validation.slug || proposedSlug;
      const meta = validation.meta;
      draftTheme = {
        filename: file.name,
        slug: finalSlug,
        name: meta?.name || header.name || finalSlug || file.name,
        author: meta?.author ?? header.author,
        description: meta?.description ?? header.description,
        appearance: meta?.appearance ?? header.appearance,
        swatches: meta?.swatches?.length ? meta.swatches.slice(0, 4) : header.swatches.slice(0, 4),
        css,
        sizeBytes: validation.size_bytes ?? actualBytes,
        validation
      };
    } catch (err) {
      if (controller.signal.aborted) return;
      themeError = describeThemeError(err, 'Failed to validate CSS theme.');
    } finally {
      if (themeValidateAbort === controller) themeValidateAbort = null;
      importingTheme = false;
      await tick();
      if (document.activeElement === document.body) importButton?.focus({ preventScroll: true });
    }
  }

  function handleCancelDraftTheme() {
    themeValidateAbort?.abort();
    themeValidateAbort = null;
    draftTheme = null;
    themeDraftError = null;
    importButton?.focus({ preventScroll: true });
  }

  async function handleKeepDraftTheme(opts: { replace: boolean }) {
    if (!draftTheme || committingTheme) return;
    const draft = draftTheme;
    const existing = draftExistingTheme;
    committingTheme = true;
    themeDraftError = null;
    themeError = null;
    themeNotice = null;
    try {
      const created = await uploadCustomTheme({
        id: draft.slug || undefined,
        css: draft.css,
        replace: opts.replace,
        ifRevision: opts.replace ? existing?.revision : undefined,
        filename: draft.filename
      });
      draftTheme = null;
      await onRefreshThemes();
      const applyRes = await onChangeTheme(`custom:${created.id}`, {
        metaOverride: created,
        cssOverride: draft.css
      });
      if (applyRes && !applyRes.ok && applyRes.error) {
        themeError = `Theme "${created.name}" was installed, but could not be applied: ${applyRes.error}`;
      } else {
        themeNotice = `Installed and applied "${created.name}".`;
      }
    } catch (err) {
      if (err instanceof HttpError && err.status === 409) {
        const conflict = err.data?.existing as CustomThemeMeta | undefined;
        if (draftTheme) {
          draftTheme = {
            ...draftTheme,
            conflictExisting: conflict ?? customThemes.find((t) => t.id === draft.slug) ?? {
              id: draft.slug,
              name: draft.name,
              appearance: draft.appearance,
              css_url: `/api/v1/themes/${encodeURIComponent(draft.slug)}.css`
            }
          };
        }
        themeDraftError =
          err.data?.reason === 'revision_mismatch'
            ? 'This theme changed on the hub while you were previewing it. Confirm replacement to overwrite.'
            : 'A theme with this slug already exists. Confirm replacement to overwrite.';
      } else if (err instanceof HttpError && err.status === 400 && Array.isArray(err.data?.errors)) {
        const rawErrors = err.data.errors as ThemeValidationResult['errors'];
        const rawWarnings = Array.isArray(err.data.warnings)
          ? (err.data.warnings as ThemeValidationResult['warnings'])
          : draft.validation.warnings;
        if (draftTheme) {
          draftTheme = {
            ...draftTheme,
            validation: {
              ...draftTheme.validation,
              valid: false,
              errors: rawErrors,
              warnings: rawWarnings,
              source: 'server'
            }
          };
        }
        themeDraftError = err.message || 'Theme failed server validation.';
      } else {
        themeDraftError = describeThemeError(err, 'Failed to install CSS theme.');
      }
    } finally {
      committingTheme = false;
    }
  }

  function downloadCssText(filename: string, css: string) {
    const blob = new Blob([css], { type: 'text/css; charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  async function handleExportTheme(t: CustomThemeMeta) {
    if (exportingThemeId) return;
    exportingThemeId = t.id;
    themeError = null;
    themeNotice = null;
    try {
      const res = await fetchCustomThemeCss(t.id, { meta: t });
      let css = res.ok && res.status === 'ok' ? res.css : undefined;
      if (!css) {
        const cached = loadThemeCacheEntry();
        if (cached?.slug === t.id && cached.css) css = cached.css;
      }
      if (!css) {
        themeError = !res.ok ? res.error : `Could not export CSS for "${t.name}".`;
        return;
      }
      downloadCssText(`${t.id}.css`, css);
      themeNotice = `Exported ${t.id}.css.`;
    } catch (err) {
      themeError = describeThemeError(err, `Could not export "${t.name}".`);
    } finally {
      exportingThemeId = null;
    }
  }

  async function handleDeleteTheme(t: CustomThemeMeta) {
    if (deletingThemeId) return;
    deletingThemeId = t.id;
    themeError = null;
    themeNotice = null;
    const wasActive = themeMode === `custom:${t.id}`;
    try {
      await deleteCustomTheme(t.id);
      clearCachedCustomThemeCss(t.id);
      if (wasActive) {
        const switchRes = await onChangeTheme('light');
        if (switchRes && !switchRes.ok && switchRes.error) {
          themeError = switchRes.error;
        }
      }
      await onRefreshThemes();
    } catch (err) {
      themeError = describeThemeError(err, `Failed to delete "${t.name}".`);
    } finally {
      deletingThemeId = null;
    }
  }

  async function handleToggleDoubleCopy() {
    if (!doubleCopyCapabilities?.supported || savingDoubleCopy) return;
    savingDoubleCopy = true;
    doubleCopyError = '';
    try {
      doubleCopyEnabled = await setDoubleCopyEnabled(!doubleCopyEnabled);
    } catch {
      doubleCopyError = 'Couldn’t save this preference. Try again.';
    } finally {
      savingDoubleCopy = false;
    }
  }

  async function handleCreateRule(e: SubmitEvent) {
    e.preventDefault();
    if (creatingRule) return;
    ruleError = null;
    const addTags = parseTags(ruleActionTags);

    if (!ruleMatchChannel && !ruleMatchKind && !ruleMatchDomain.trim() && !ruleMatchExt.trim() && !ruleMatchContains.trim()) {
      ruleError = 'Choose at least one condition for this rule.';
      return;
    }

    if (!ruleActionChannel && addTags.length === 0) {
      ruleError = 'Pick a target channel or at least one tag to add.';
      return;
    }

    const unchanged = unchangedForm(e, () => [
      ruleName, ruleMatchChannel, ruleMatchKind, ruleMatchDomain, ruleMatchExt,
      ruleMatchContains, ruleActionChannel, ruleActionTags
    ]);
    creatingRule = true;
    try {
      const created = await createRoutingRule({
        name: ruleName.trim() || 'Auto-route rule',
        enabled: true,
        match_channel: ruleMatchChannel || undefined,
        match_kind: ruleMatchKind || undefined,
        match_domain: ruleMatchDomain.trim() || undefined,
        match_ext: ruleMatchExt.trim() || undefined,
        match_contains: ruleMatchContains.trim() || undefined,
        action_channel_slug: ruleActionChannel || undefined,
        action_add_tags: addTags
      });
      if (!rules.some(rule => rule.id === created.id)) onRulesChanged([...rules, created]);
      if (!unchanged()) return;
      ruleName = '';
      ruleMatchChannel = '';
      ruleMatchKind = '';
      ruleMatchDomain = '';
      ruleMatchExt = '';
      ruleMatchContains = '';
      ruleActionChannel = '';
      ruleActionTags = '';
    } catch (err) {
      ruleError = err instanceof Error ? err.message : 'Failed to create rule';
    } finally {
      creatingRule = false;
    }
  }

  async function changeRule(rule: RoutingRule, remove = false) {
    if (changingRule) return;
    changingRule = rule.id;
    ruleActionError = '';
    try {
      if (remove) {
        await deleteRoutingRule(rule.id);
        onRulesChanged(rules.filter(row => row.id !== rule.id));
      } else {
        const updated = await updateRoutingRule(rule.id, { enabled: !rule.enabled });
        onRulesChanged(rules.map(row => row.id === rule.id ? updated : row));
      }
    } catch {
      ruleActionError = remove
        ? `Could not delete “${rule.name}”.${rule.enabled ? ' Routing may still be active.' : ''} Try again.`
        : 'Could not update this rule. Try again.';
    } finally {
      changingRule = '';
    }
  }

  function ruleSummary(r: RoutingRule): string {
    const conds: string[] = [];
    if (r.match_channel) conds.push(`in ${channelLabel(r.match_channel)}`);
    if (r.match_kind) conds.push(`type:${r.match_kind}`);
    if (r.match_domain) conds.push(`domain:${r.match_domain}`);
    if (r.match_ext) conds.push(`ext:${r.match_ext}`);
    if (r.match_contains) conds.push(`"${r.match_contains}"`);
    const acts: string[] = [];
    if (r.action_channel_slug) acts.push(channelLabel(r.action_channel_slug));
    if (r.action_add_tags?.length) acts.push(r.action_add_tags.map((t) => `Tag ${t}`).join(', '));
    return `${conds.length ? conds.join(' · ') : 'No conditions'} → ${acts.join(' + ') || 'No action'}`;
  }

  const shareAccess = $derived(shareReachability(status, getEffectiveHubUrl()));

  $effect(() => {
    if (!open || activeTab !== 'tokens') return;
    void shareRefresh;
    const controller = new AbortController();
    shares = null;
    shareLoadFailed = false;
    revokeFailed = '';
    listShares(controller.signal).then(links => {
      if (!controller.signal.aborted) shares = links.filter(link => !link.revoked_at && Date.parse(link.expires_at) > Date.now());
    }).catch(() => {
      if (!controller.signal.aborted) shareLoadFailed = true;
    });
    return () => controller.abort();
  });

  $effect(() => {
    if (!open || activeTab !== 'tokens' || !shares?.length) return;
    const next = shares.reduce((time, link) => Math.min(time, Date.parse(link.expires_at)), Infinity);
    const timer = setTimeout(() => {
      if (shares) shares = shares.filter(link => Date.parse(link.expires_at) > Date.now());
    }, Math.min(2_147_483_647, Math.max(0, next - Date.now())));
    return () => clearTimeout(timer);
  });

  async function handleRevokeShare(id: string) {
    if (revokingShare) return;
    revokingShare = id;
    revokeFailed = '';
    try {
      await deleteShare(id);
      if (shares) shares = shares.filter((s) => s.id !== id);
    } catch {
      revokeFailed = id;
    } finally {
      revokingShare = '';
    }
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

  function recordShortcut(e: KeyboardEvent) {
    if (!recordingAction || isCompositionKey(e) || e.key === 'Tab' || e.repeat) return;
    e.preventDefault();
    e.stopPropagation();

    if (e.key === 'Escape' && recordingAction !== 'escape') {
      recordingAction = null;
      pendingConflict = null;
      return;
    }

    const combo = comboFromKeyboardEvent(e);
    if (!combo) return;

    const conflict = findHotkeyConflict(hotkeys, recordingAction, combo);
    if (conflict) {
      pendingConflict = { action: recordingAction, combo, conflictWith: conflict };
      recordingAction = null;
      return;
    }

    const next: HotkeyMap = { ...hotkeys, [recordingAction]: combo };
    onUpdateHotkeys(next);
    recordingAction = null;
    pendingConflict = null;
  }

  function applyConflictReplace() {
    if (!pendingConflict) return;
    const { action, combo, conflictWith } = pendingConflict;
    onUpdateHotkeys({ ...hotkeys, [action]: combo, [conflictWith.id]: '' });
    pendingConflict = null;
  }

  function resetHotkeys() {
    recordingAction = null;
    pendingConflict = null;
    onUpdateHotkeys(defaultHotkeyMap());
  }
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-4"
    role="dialog"
    aria-modal="true"
    aria-label="Settings"
  >
    <button type="button" aria-label="Close" onclick={onClose} use:overlayDrag class="fixed inset-0 cursor-default"></button>

    <div
      data-wzyrm-part="modal"
      data-wzyrm-kind="settings"
      tabindex="-1"
      use:focusPanel
      class="relative z-10 w-full max-w-[796px] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden flex flex-col max-h-[86vh] animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <div data-tauri-drag-region class="h-12 px-4 pt-px border-b border-[var(--border-hairline)] flex items-center justify-between shrink-0">
        <span class="text-[14.5px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)]">Settings</span>
        <button
          type="button"
          onclick={onClose}
          class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
          aria-label="Close settings"
        >
          <Icon name="x" size={15} />
        </button>
      </div>

      <div class="px-4 pt-px h-11 border-b border-[var(--border-hairline)] flex gap-1 overflow-x-auto overflow-y-hidden [scrollbar-width:none] [&::-webkit-scrollbar]:hidden shrink-0">
        {#each tabs as tab}
          <button
            type="button"
            aria-current={activeTab === tab.id ? 'page' : undefined}
            use:revealTab={activeTab === tab.id}
            onclick={() => {
              if (activeTab === tab.id && nameInput) autofocus(nameInput);
              activeTab = tab.id;
              recordingAction = null;
              pendingConflict = null;
            }}
            class={`px-2 text-[12.5px] flex items-center gap-1.5 border-y-2 border-t-transparent transition whitespace-nowrap cursor-pointer shrink-0 ${
              activeTab === tab.id
                ? 'border-b-[var(--ink-primary)] text-[var(--ink-primary)] font-medium'
                : 'border-transparent text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
            }`}
          >
            <Icon name={tab.icon} size={13} />
            <span>{tab.label}</span>
          </button>
        {/each}
      </div>

      <div class="p-4 overflow-y-auto flex-1 text-xs space-y-5">
        {#if activeTab === 'general'}
          <!-- Appearance: 5 Curated Themes + System + Custom CSS Themes -->
          <div class="space-y-3">
            <div class="flex items-center justify-between gap-2">
              <div>
                <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Appearance</div>
              </div>
              <button
                type="button"
                onclick={() => void handleSelectTheme('system')}
                class={`px-2.5 py-1 rounded-md border text-[11.5px] inline-flex items-center gap-1.5 transition cursor-pointer shrink-0 ${
                  themeMode === 'system'
                    ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent)] font-medium'
                    : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)]'
                }`}
              >
                <Icon name="monitor" size={12} />
                <span>System</span>
              </button>
            </div>

            {#if safeThemeActive}
              <div
                role="status"
                class="p-2 rounded-md bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)] text-[11px]"
              >
                Safe mode is active — custom themes are paused. Selecting a theme below will exit safe mode.
              </div>
            {/if}

            <div class="grid grid-cols-2 sm:grid-cols-5 gap-1.5">
              {#each BUILTIN_THEMES as th (th.id)}
                {@const active = themeMode === th.id}
                <button
                  type="button"
                  onclick={() => void handleSelectTheme(th.id)}
                  class={`px-1.5 py-2 rounded-lg border text-left transition cursor-pointer ${
                    active
                      ? 'border-[var(--accent)] ring-1 ring-[var(--accent)] bg-[var(--accent-soft)]/50'
                      : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)]'
                  }`}
                >
                  <div class="h-7 rounded-sm border swatch overflow-hidden flex mb-1.5">
                    <div class="w-1/3 h-full" style={`background:${th.swatches[0]};`}></div>
                    <div class="flex-1 h-full relative" style={`background:${th.swatches[1]};`}>
                      <span
                        class="absolute bottom-1 right-1 w-2.5 h-2.5 rounded-full"
                        style={`background:${th.swatches[2]};`}
                      ></span>
                    </div>
                  </div>
                  <div class="text-[12px] font-medium text-[var(--ink-primary)] leading-tight">{th.name}</div>
                  <div class="text-[10px] text-[var(--ink-muted)] truncate mt-0.5">{th.description}</div>
                </button>
              {/each}
            </div>

            <!-- Custom CSS Themes -->
            <div class="pt-2 space-y-2">
              <div class="flex items-center justify-between gap-2 flex-wrap">
                <span class="text-[11.5px] font-medium text-[var(--ink-secondary)]">Custom CSS Themes</span>
                <div class="flex items-center gap-1.5">
                  <button
                    type="button"
                    onclick={() => copyText(ESSENTIAL_THEME_STARTER, 'template')}
                    class="px-2 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer"
                  >
                    <Icon name={copiedKey === 'template' ? 'check' : 'copy'} size={11} />
                    <span>{copiedKey === 'template' ? 'Starter Copied' : 'Copy Starter CSS'}</span>
                  </button>
                  <button
                    type="button"
                    onclick={() => {
                      downloadCssText('wzyrm-full-theme-reference.css', FULL_THEME_STARTER);
                      themeError = null;
                      themeNotice = 'Downloaded full theme token reference.';
                    }}
                    class="px-2 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer"
                    title="Download complete 153-token CSS starter reference"
                  >
                    <Icon name="download" size={11} />
                    <span>Full Reference</span>
                  </button>
                  {#if isCustomThemeMode(themeMode)}
                    <button
                      type="button"
                      disabled={reloadingTheme}
                      onclick={() => void handleReloadTheme()}
                      class="px-2 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
                      title="Hot-reload active CSS theme and metadata from hub"
                    >
                      <Icon name="refresh" size={11} />
                      <span>{reloadingTheme ? 'Reloading...' : 'Reload'}</span>
                    </button>
                  {/if}
                  <button
                    type="button"
                    disabled={importingTheme || committingTheme}
                    bind:this={importButton}
                    onclick={() => themeFileInput?.click()}
                    class="px-2.5 py-1 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11px] font-medium inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
                  >
                    <Icon name="upload" size={11} />
                    <span>{importingTheme ? 'Validating...' : 'Import .css'}</span>
                  </button>
                  <input
                    bind:this={themeFileInput}
                    type="file"
                    accept=".css,text/css"
                    class="hidden"
                    oncancel={() => importButton?.focus()}
                    onchange={(e) => { importButton?.focus(); void handleThemeImport(e); }}
                  />
                </div>
              </div>

              {#if themeError}
                <div
                  role="alert"
                  class="p-2 rounded-md bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)] text-[11px]"
                >
                  {themeError}
                </div>
              {/if}

              {#if themeNotice}
                <div
                  role="status"
                  class="p-2 rounded-md bg-[var(--status-ok-soft)] text-[var(--status-ok-ink)] text-[11px]"
                >
                  {themeNotice}
                </div>
              {/if}

              {#if draftTheme}
                <ThemePreview
                  slug={draftTheme.slug}
                  name={draftTheme.name}
                  author={draftTheme.author}
                  description={draftTheme.description}
                  appearance={draftTheme.appearance}
                  swatches={draftTheme.swatches}
                  css={draftTheme.css}
                  sizeBytes={draftTheme.sizeBytes}
                  validation={draftTheme.validation}
                  existingTheme={draftExistingTheme}
                  submitting={committingTheme}
                  error={themeDraftError}
                  onKeep={handleKeepDraftTheme}
                  onCancel={handleCancelDraftTheme}
                />
              {/if}

              {#if customThemes.length > 0}
                <div class="grid grid-cols-1 sm:grid-cols-2 gap-2">
                  {#each customThemes as ct (ct.id)}
                    {@const active = themeMode === `custom:${ct.id}`}
                    <div
                      class={`p-2 rounded-lg border flex items-center justify-between gap-2 transition ${
                        active
                          ? 'border-[var(--accent)] ring-1 ring-[var(--accent)] bg-[var(--accent-soft)]/50'
                          : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)]'
                      }`}
                    >
                      <button
                        type="button"
                        onclick={() => void handleSelectTheme(`custom:${ct.id}`)}
                        class="flex-1 min-w-0 flex items-start gap-2 text-left cursor-pointer"
                      >
                        <div class="flex items-center -space-x-1 pt-0.5 shrink-0">
                          {#each (ct.swatches && ct.swatches.length > 0
                            ? ct.swatches.slice(0, 4)
                            : (BUILTIN_THEMES.find(th => th.id === ct.appearance) ?? BUILTIN_THEMES[0]).swatches) as sw}
                            <span
                              class="w-3.5 h-3.5 rounded-full border swatch"
                              style={`background:${sw};`}
                            ></span>
                          {/each}
                        </div>
                        <div class="min-w-0">
                          <div class="text-[12px] font-medium text-[var(--ink-primary)] truncate">{ct.name}</div>
                          <div class="text-[10px] text-[var(--ink-muted)] truncate">
                            {ct.author ? `${ct.author} · ` : ''}{ct.appearance}
                          </div>
                          {#if ct.description}
                            <div class="text-[10.5px] text-[var(--ink-secondary)] truncate mt-0.5" title={ct.description}>
                              {ct.description}
                            </div>
                          {/if}
                        </div>
                      </button>
                      <div class="flex items-center gap-0.5 shrink-0">
                        <button
                          type="button"
                          disabled={exportingThemeId === ct.id}
                          onclick={() => void handleExportTheme(ct)}
                          class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer disabled:opacity-50"
                          title={`Export ${ct.name} CSS`}
                          aria-label={`Export ${ct.name} CSS`}
                        >
                          <Icon name="download" size={12} />
                        </button>
                        <button
                          type="button"
                          disabled={deletingThemeId === ct.id}
                          onclick={() => void handleDeleteTheme(ct)}
                          class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] hover:bg-[var(--status-danger-soft)] cursor-pointer disabled:opacity-50"
                          title={`Delete ${ct.name}`}
                          aria-label={`Delete ${ct.name}`}
                        >
                          <Icon name="trash" size={12} />
                        </button>
                      </div>
                    </div>
                  {/each}
                </div>
              {/if}
            </div>
          </div>

          {#if isTauri() && onChangeUiZoom}
            {@const zoomPct = Math.round(uiZoom * 100)}
            {@const modSym = isMacPlatform ? '⌘' : 'Ctrl+'}
            <div class="pt-4 border-t border-[var(--border-hairline)] flex items-center justify-between gap-4">
              <div>
                <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Interface Scale</div>
                <p class="text-[11.5px] text-[var(--ink-muted)] mt-0.5 font-mono-meta">
                  {modSym}- / {modSym}+ / {modSym}0
                </p>
              </div>
              <div class="flex items-center gap-1.5 shrink-0">
                {#if zoomPct !== 100}
                  <button
                    type="button"
                    onclick={() => onChangeUiZoom(1)}
                    class="h-7 px-2 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer"
                  >
                    Reset
                  </button>
                {/if}
                <div class="inline-flex items-center rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] overflow-hidden">
                  <button
                    type="button"
                    disabled={uiZoom <= 0.71}
                    onclick={() => onChangeUiZoom(uiZoom - 0.1)}
                    class="h-7 w-7 flex items-center justify-center text-[13px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed"
                    aria-label="Zoom out"
                    title={`Zoom out (${modSym}-)`}
                  >
                    −
                  </button>
                  <span
                    data-ui-zoom-pct
                    class="px-2.5 font-mono-meta text-[11.5px] text-[var(--ink-primary)] tabular-nums border-x border-[var(--border-hairline)] select-none"
                  >
                    {zoomPct}%
                  </span>
                  <button
                    type="button"
                    disabled={uiZoom >= 1.49}
                    onclick={() => onChangeUiZoom(uiZoom + 0.1)}
                    class="h-7 w-7 flex items-center justify-center text-[13px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed"
                    aria-label="Zoom in"
                    title={`Zoom in (${modSym}+)`}
                  >
                    +
                  </button>
                </div>
              </div>
            </div>
          {/if}

          <MediaToolsPrompt settings />

          <!-- Multi-Platform Auto-Download Media -->
          <div class="pt-4 border-t border-[var(--border-hairline)] space-y-3">
            <div class="flex items-start justify-between gap-4">
              <div class="space-y-0.5">
                <div class="text-[12.5px] font-medium text-[var(--ink-primary)] flex items-center gap-2 flex-wrap">
                  <span>Auto-download Media Links</span>
                  {#if mediaSummary.installing}
                    <span
                      class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-secondary)] inline-flex items-center gap-1"
                      title={mediaSummary.detailsTooltip || undefined}
                    >
                      <svg class="w-2.5 h-2.5 wzyrm-spin shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                        <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.25" stroke-width="1.5" />
                        <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                      </svg>
                      <span>{mediaSummary.statusLabel}</span>
                    </span>
                  {:else if mediaSummary.ready === true}
                    <span
                      class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--status-ok-soft)] text-[var(--status-ok-ink)]"
                      title={mediaSummary.detailsTooltip || undefined}
                    >
                      Ready
                    </span>
                    {#if mediaSummary.canUpdate && onInstallMediaTools}
                      <button
                        type="button"
                        disabled={mediaSummary.installing}
                        onclick={() => onInstallMediaTools({ forceUpdate: true })}
                        title={mediaSummary.detailsTooltip || undefined}
                        class="px-2 py-0.5 rounded-sm border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[10.5px] font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition-[border-color,color] duration-100 cursor-pointer disabled:opacity-50"
                      >
                        Update
                      </button>
                    {/if}
                  {:else if mediaSummary.needsSetup}
                    {#if onInstallMediaTools}
                      <button
                        type="button"
                        disabled={mediaSummary.installing}
                        onclick={() => onInstallMediaTools()}
                        title={mediaSummary.detailsTooltip || undefined}
                        class="px-2 py-0.5 rounded-sm bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[10.5px] font-medium inline-flex items-center gap-1 transition-[background-color] duration-100 cursor-pointer disabled:opacity-50"
                      >
                        <Icon name="download" size={11} />
                        <span>Set up</span>
                      </button>
                    {:else}
                      <span
                        class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)]"
                        title={mediaSummary.detailsTooltip || undefined}
                      >
                        Setup needed
                      </span>
                    {/if}
                  {/if}
                </div>
                {#if mediaToolsError}
                  <div class="text-[11px] text-[var(--status-danger-ink)]">{mediaToolsError}</div>
                {/if}
                <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed">
                  Save attachments from pasted links, up to {maxDownloadMb} MB per file.
                </p>
              </div>

              {#if autoDownloadMedia === undefined}
                <span role="status" class="text-xs text-[var(--ink-secondary)] shrink-0">Waiting for hub</span>
              {:else}
                <button
                  type="button"
                  role="switch"
                  aria-checked={autoDownloadMedia}
                  aria-label="Auto-download Media Links"
                  onclick={() => onToggleAutoDownloadMedia(!autoDownloadMedia)}
                  class="switch-track shrink-0 mt-0.5 cursor-pointer"
                >
                  <span></span>
                </button>
              {/if}
            </div>

            {#if autoDownloadMedia}
              {#if !status?.hub || status.hub.auto_download_direct_files !== undefined}
                <div class="flex items-center justify-between gap-4">
                  <div>
                    <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Direct file links</div>
                    <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed">
                      Images, audio, video, PDF, EPUB, MIDI, PSD and fonts from public sites.
                    </p>
                  </div>
                  <button type="button" role="switch" aria-checked={autoDownloadDirectFiles}
                    aria-label="Direct file links" onclick={() => onToggleDirectFiles(!autoDownloadDirectFiles)}
                    class="switch-track shrink-0 cursor-pointer">
                    <span></span>
                  </button>
                </div>
              {/if}
              <MediaSources
                supported={status?.hub?.supported_platforms ?? status?.media?.supported_platforms}
                platforms={mediaPlatforms}
                onChange={onToggleMediaPlatforms}
              />
            {/if}
          </div>

          <!-- Auto-Tagging (Local) -->
          <div class="pt-4 border-t border-[var(--border-hairline)] space-y-2.5">
            <div class="flex items-start justify-between gap-4">
              <div class="space-y-0.5">
                <div class="text-[12.5px] font-medium text-[var(--ink-primary)] flex items-center gap-2">
                  <span>Auto-Tagging</span>
                  <span class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)]">
                    {status?.hub?.auto_tag_provider || 'local'}
                  </span>
                </div>
              </div>

              <button
                type="button"
                role="switch"
                aria-checked={autoTagEnabled}
                aria-label="Auto-tag new drops"
                onclick={() => onChangeAutoTagPrefs?.({ auto_tag_enabled: !autoTagEnabled })}
                class="switch-track shrink-0 mt-0.5 cursor-pointer"
              >
                <span></span>
              </button>
            </div>

            {#if autoTagEnabled}
              <div class="flex items-center justify-between gap-3 flex-wrap pt-1">
                <label class="inline-flex items-center gap-2 text-[11.5px] text-[var(--ink-secondary)] cursor-pointer select-none">
                  <input
                    type="checkbox"
                    checked={autoTagVocabularyOnly}
                    onchange={(e) =>
                      onChangeAutoTagPrefs?.({ auto_tag_vocabulary_only: e.currentTarget.checked })}
                    class="rounded-xs accent-[var(--accent)] cursor-pointer"
                  />
                  <span>Only use my existing tags</span>
                </label>

                <div class="flex items-center gap-2">
                  <span class="text-[11px] text-[var(--ink-muted)]">Max per item</span>
                  <div class="inline-flex items-center p-0.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)]">
                    {#each [1, 2, 3] as n}
                      <button
                        type="button"
                        onclick={() => onChangeAutoTagPrefs?.({ auto_tag_max: n })}
                        class={`px-2 py-0.5 rounded-sm font-mono-meta text-[11px] transition cursor-pointer ${
                          autoTagMax === n
                            ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium'
                            : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
                        }`}
                      >
                        {n}
                      </button>
                    {/each}
                  </div>
                </div>
              </div>
            {/if}
          </div>

          <!-- Desktop-only Capture Preferences -->
          {#if inTauri}
            <div class="pt-4 border-t border-[var(--border-hairline)] space-y-3">
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Desktop Quick Capture</div>

              <div class="flex items-start justify-between gap-4">
                <div class="space-y-0.5">
                  <div class="text-[12px] font-medium text-[var(--ink-primary)]">Double-Copy Silent Stash</div>
                  <p class="text-[11.5px] text-[var(--ink-secondary)] leading-relaxed">
                    {#if doubleCopyCapabilities?.supported}
                      Press <span class="font-mono-meta">{isMacPlatform ? 'Cmd+C' : 'Ctrl+C'}</span> twice to save
                      {doubleCopyCapabilities.supports_images ? 'text, links, or images' : 'text or links'} to Scratchpad.
                    {:else}
                      {doubleCopyCapabilities?.reason ?? 'Checking clipboard support…'}
                    {/if}
                  </p>
                  {#if doubleCopyError}<p role="alert" class="text-xs text-[var(--status-danger-ink)]">{doubleCopyError}</p>{/if}
                </div>
                {#if doubleCopyCapabilities?.supported}
                  <button
                    type="button"
                    role="switch"
                    aria-checked={doubleCopyEnabled}
                    aria-label="Double-Copy Silent Stash"
                    disabled={savingDoubleCopy}
                    onclick={handleToggleDoubleCopy}
                    class="switch-track shrink-0 mt-0.5 cursor-pointer"
                  >
                    <span></span>
                  </button>
                {/if}
              </div>

              <GlobalShortcutEditor kind="capture" {hotkeys} />
            </div>
          {/if}

          <div class="pt-4 border-t border-[var(--border-hairline)] flex items-start gap-4 justify-between">
            <div>
              <div id="accept-handoffs" class="text-[12.5px] font-medium text-[var(--ink-primary)]">
                Accept clipboard handoffs from my paired devices
              </div>
              <p class="text-xs text-[var(--ink-secondary)] mt-1">
                Replace this clipboard only when you choose to send something from another device.
              </p>
            </div>
            <button type="button" role="switch" aria-checked={acceptHandoffs} disabled={savingHandoffs}
              aria-labelledby="accept-handoffs" class="py-1 cursor-pointer shrink-0"
              onclick={async () => {
                savingHandoffs = true;
                try { await onSetHandoffs(!acceptHandoffs); } finally { savingHandoffs = false; }
              }}>
              <span class="switch-track"><span></span></span>
            </button>
          </div>

          <!-- Device Label -->
          <div class="pt-4 border-t border-[var(--border-hairline)] space-y-2">
            <div>
              <label for="device-name" class="block text-[12.5px] font-medium text-[var(--ink-primary)]">
                Device Label
              </label>
            </div>
            <form class="flex gap-2 max-w-sm" onsubmit={(e) => { e.preventDefault(); void saveDevice(); }}>
              <input
                id="device-name"
                bind:value={deviceName}
                placeholder="Device name"
                class="flex-1 px-2.5 py-1.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
              />
              <button
                type="submit"
                disabled={!deviceName.trim()}
                class="px-3 py-1.5 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] font-medium transition cursor-pointer"
              >
                {savedMsg ? 'Saved' : 'Save'}
              </button>
            </form>
          </div>
          <section bind:this={updatesSection} aria-labelledby="updates-heading"
            class="pt-4 border-t border-[var(--border-hairline)] space-y-3 scroll-mb-4">
            <div class="flex items-center justify-between gap-2 flex-wrap">
              <h3 id="updates-heading" class="text-[12.5px] font-medium text-[var(--ink-primary)]">Updates</h3>
              <div class="flex gap-3 flex-wrap font-mono-meta text-[11px] text-[var(--ink-secondary)]">
                {#if desktopVersion}
                  <span>Desktop v{desktopVersion}</span>
                  {#if hubVersion && hubVersion !== desktopVersion}<span>Hub v{hubVersion}</span>{/if}
                {:else if $updates.androidAppVersion}
                  <span>{hubVersion && hubVersion !== $updates.androidAppVersion
                    ? `App v${$updates.androidAppVersion} · Hub v${hubVersion}`
                    : `App v${$updates.androidAppVersion}`}</span>
                {:else if hubVersion}
                  <span>Hub v{hubVersion}</span>
                {/if}
              </div>
            </div>
            {#if hubNotice}
              <p role="status" class="text-xs leading-relaxed text-[var(--ink-secondary)]">{hubNotice}</p>
            {/if}
            <button type="button" role="switch" aria-checked={$updates.automatic}
              aria-labelledby="automatic-updates" class="w-full flex items-center justify-between gap-4 rounded-md text-left cursor-pointer"
              onclick={() => updates.setAutomatic(!$updates.automatic)}>
              <span>
                <span id="automatic-updates" class="block text-[var(--ink-primary)]">Check for updates automatically</span>
                <span class="block text-[11.5px] text-[var(--ink-secondary)] mt-0.5">Check GitHub every 12 hours.</span>
              </span>
              <span class="switch-track shrink-0"><span></span></span>
            </button>
            <UpdateDetails {updates} {restartBlock} {offlineCount} revealRequested={updatesRequest > 0}
              nas={!inTauri && (status?.hub?.server_role === 'nas' || status?.hub?.server_role === 'docker')} />
          </section>
        {:else if activeTab === 'rules'}
          <div class="space-y-4">
            <div>
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Auto-Routing Rules</div>
            </div>

            {#if ruleActionError}
              <div role="alert" class="text-xs text-[var(--status-danger-ink)]">{ruleActionError}</div>
            {/if}
            {#if rules.length > 0}
              <div class="space-y-1.5">
                {#each rules as rule (rule.id)}
                  <div class="px-3 py-2 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-between gap-3">
                    <div class="min-w-0">
                      <div class="text-[12.5px] font-medium text-[var(--ink-primary)] truncate">{rule.name}</div>
                      <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate mt-0.5">
                        {ruleSummary(rule)}
                      </div>
                    </div>
                    <div class="flex items-center gap-2 shrink-0">
                      <button
                        type="button"
                        role="switch"
                        aria-checked={rule.enabled}
                        aria-label={`Toggle rule ${rule.name}`}
                        disabled={!!changingRule}
                        onclick={() => changeRule(rule)}
                        class="switch-track compact cursor-pointer"
                      >
                        <span></span>
                      </button>
                      <button
                        type="button"
                        disabled={!!changingRule}
                        onclick={() => changeRule(rule, true)}
                        class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] hover:bg-[var(--status-danger-soft)] cursor-pointer"
                        aria-label={`Delete rule ${rule.name}`}
                      >
                        <Icon name="trash" size={12} />
                      </button>
                    </div>
                  </div>
                {/each}
              </div>
            {:else}
              <div class="p-3 rounded-lg bg-[var(--bg-subtle)]/60 border border-[var(--border-hairline)] text-[11.5px] text-[var(--ink-muted)]">
                No rules yet.
              </div>
            {/if}

            <form onsubmit={handleCreateRule} class="p-3.5 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-canvas)] space-y-2.5">
              <div class="text-[12px] font-medium text-[var(--ink-primary)]">Add Rule</div>

              <input
                bind:this={nameInput}
                use:autofocus
                bind:value={ruleName}
                placeholder="Rule name (e.g. Route audio loops)"
                required
                class="w-full px-2.5 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
              />

              <div class="grid grid-cols-2 sm:grid-cols-3 gap-2">
                <select
                  bind:value={ruleMatchChannel}
                  aria-label="Match source channel"
                  class="px-2 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11.5px] text-[var(--ink-primary)] outline-none"
                >
                  <option value="">Any source channel</option>
                  {#each channels as ch}
                    <option value={ch.slug}>From {channelLabel(ch.slug)}</option>
                  {/each}
                </select>

                <select
                  bind:value={ruleMatchKind}
                  aria-label="Match attachment kind"
                  class="px-2 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11.5px] text-[var(--ink-primary)] outline-none"
                >
                  <option value="">Any media type</option>
                  <option value="image">Image</option>
                  <option value="video">Video</option>
                  <option value="audio">Audio</option>
                  <option value="link">Link</option>
                  <option value="file">File</option>
                </select>

                <input
                  bind:value={ruleMatchDomain}
                  placeholder="Domain (github.com)"
                  class="px-2 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11.5px] text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
                />

                <input
                  bind:value={ruleMatchExt}
                  placeholder="Ext (wav,flac)"
                  class="px-2 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11.5px] text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
                />

                <input
                  bind:value={ruleMatchContains}
                  placeholder="Text contains..."
                  class="sm:col-span-2 px-2 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11.5px] text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
                />
              </div>

              <div class="pt-1.5 border-t border-[var(--border-hairline)] grid grid-cols-1 sm:grid-cols-2 gap-2">
                <select
                  bind:value={ruleActionChannel}
                  aria-label="Route to channel"
                  class="px-2 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11.5px] text-[var(--ink-primary)] outline-none"
                >
                  <option value="">Keep original channel</option>
                  {#each channels as ch}
                    <option value={ch.slug}>Move to {channelLabel(ch.slug)}</option>
                  {/each}
                </select>

                <input
                  bind:value={ruleActionTags}
                  placeholder="Add tags (comma-separated, e.g. dev, sample)"
                  class="px-2 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11.5px] text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
                />
              </div>

              {#if ruleError}
                <div class="text-[11px] text-[var(--status-danger-ink)]">{ruleError}</div>
              {/if}

              <div class="flex justify-end">
                <button
                  type="submit" disabled={creatingRule}
                  class="px-3 py-1.5 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] font-medium transition cursor-pointer"
                >
                  {creatingRule ? 'Creating…' : 'Create Rule'}
                </button>
              </div>
            </form>
          </div>
        {:else if activeTab === 'devices' || activeTab === 'connection'}
          <!-- Connected Devices -->
          <div class="rounded-lg border border-[var(--border-subtle)] p-3.5 space-y-3" data-settings-devices-tab="true">
            <div class="flex items-center justify-between gap-2">
              <div>
                <div class="flex items-center gap-1.5 text-[12.5px] font-medium text-[var(--ink-primary)]">
                  <Icon name="smartphone" size={14} class="text-[var(--ink-secondary)]" />
                  <span>Connected devices</span>
                  <span class="font-mono-meta text-[10.5px] px-1.5 py-0.2 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)] tabular-nums">
                    {activeDevices.length}
                  </span>
                </div>
              </div>
              {#if onOpenAddDevice}
                <button
                  type="button"
                  data-settings-add-device="true"
                  onclick={() => {
                    onClose();
                    onOpenAddDevice();
                  }}
                  class="h-7 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium inline-flex items-center gap-1.5 transition cursor-pointer shrink-0"
                >
                  <Icon name="qr-code" size={12} />
                  <span>Add a device</span>
                </button>
              {/if}
            </div>

            {#if loadingDevices && activeDevices.length === 0}
              <div class="py-3 text-[11.5px] text-[var(--ink-muted)]">Loading devices…</div>
            {:else if activeDevices.length === 0}
              <div class="rounded-md bg-[var(--bg-subtle)]/55 border border-[var(--border-hairline)] px-3 py-3 text-[11.5px] text-[var(--ink-muted)]">
                No other devices paired.
              </div>
            {:else}
              <div class="divide-y divide-[var(--border-hairline)] rounded-lg border border-[var(--border-hairline)]">
                {#each activeDevices as dev (dev.id)}
                  <div class="px-3 py-2.5 flex items-center justify-between gap-3" data-device-row={dev.id}>
                    <div class="flex items-center gap-2.5 min-w-0 flex-1">
                      <div class="w-7 h-7 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-secondary)] shrink-0">
                        <Icon name={deviceIcon(dev.kind)} size={14} />
                      </div>
                      <div class="min-w-0 flex-1">
                        {#if editingDeviceId === dev.id}
                          <form
                            onsubmit={(e) => {
                              e.preventDefault();
                              void commitDeviceRename(dev);
                            }}
                          >
                            <input
                              type="text"
                              data-device-rename-input={dev.id}
                              use:autofocus={'select'}
                              use:escape={() => editingDeviceId = null}
                              bind:value={editingDeviceName}
                              onblur={() => void commitDeviceRename(dev)}
                              class="w-full max-w-[200px] h-6 px-1.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--accent-border)] text-xs text-[var(--ink-primary)] outline-none"
                            />
                          </form>
                        {:else}
                          <button
                            type="button"
                            data-device-name-btn={dev.id}
                            onclick={() => {
                              editingDeviceId = dev.id;
                              editingDeviceName = dev.name;
                            }}
                            title="Click to rename device"
                            class="text-[12.5px] font-medium text-[var(--ink-primary)] hover:underline truncate text-left cursor-pointer max-w-full block"
                          >
                            {dev.name}
                          </button>
                        {/if}
                        <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
                          {dev.platform || dev.kind} · active <time datetime={dev.last_seen_at || dev.created_at} title={formatTimeExact(dev.last_seen_at || dev.created_at)}>{formatRelativeDate(dev.last_seen_at || dev.created_at)}</time>
                        </div>
                      </div>
                    </div>

                    <button
                      type="button"
                      data-revoke-device={dev.id}
                      disabled={revokingDeviceId === dev.id}
                      onclick={() => void handleRevokeDevice(dev)}
                      class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--status-danger)]/40 hover:bg-[var(--status-danger-soft)] text-[11px] font-medium text-[var(--ink-secondary)] hover:text-[var(--status-danger-ink)] transition cursor-pointer shrink-0 disabled:opacity-50"
                    >
                      {revokingDeviceId === dev.id ? 'Removing…' : 'Remove access'}
                    </button>
                  </div>
                {/each}
              </div>
            {/if}
          </div>

          <!-- Access from anywhere -->
          <div class="rounded-lg border border-[var(--border-subtle)] p-3.5 space-y-2.5">
            <div class="flex items-center justify-between gap-2">
              <div class="flex items-center gap-1.5 text-[12.5px] font-medium text-[var(--ink-primary)]">
                <Icon name="globe" size={14} class="text-[var(--ink-secondary)]" />
                <span>Access from anywhere</span>
              </div>
              <span
                class={`inline-flex items-center gap-1.5 font-mono-meta text-[10.5px] px-2 py-0.5 rounded-sm ${
                  remoteShareUrl
                    ? 'bg-[var(--status-ok-soft)] text-[var(--status-ok-ink)]'
                    : 'bg-[var(--bg-subtle)] text-[var(--ink-muted)]'
                }`}
              >
                <span
                  class={`w-1.5 h-1.5 rounded-full ${
                    remoteShareUrl ? 'bg-[var(--status-ok)]' : 'bg-[var(--ink-faint)]'
                  }`}
                ></span>
                <span>{remoteShareUrl ? 'Private HTTPS address' : 'Local only'}</span>
              </span>
            </div>

            {#if remoteShareUrl}
              <p class="text-[11.5px] text-[var(--ink-muted)]">
                {status?.tailscale?.issue === 'network'
                  ? 'Tailscale reports connection trouble. Check your internet connection and any other VPN.'
                  : 'Open this address on a device connected to your Tailscale network.'}
              </p>
              <div class="flex items-center gap-2">
                <code class="flex-1 px-2.5 py-1.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] font-mono-meta text-[11.5px] text-[var(--ink-primary)] truncate select-all">
                  {remoteShareUrl}
                </code>
                <button
                  type="button"
                  onclick={() => copyText(remoteShareUrl!, 'url')}
                  class="px-2.5 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] font-medium text-xs text-[var(--ink-primary)] inline-flex items-center gap-1.5 cursor-pointer shrink-0"
                >
                  <Icon name={copiedKey === 'url' ? 'check' : 'copy'} size={12} />
                  <span>{copiedKey === 'url' ? 'Copied' : 'Copy'}</span>
                </button>
                <button
                  type="button"
                  disabled={tailscaleActionBusy}
                  onclick={handleDisableServe}
                  class="px-2.5 py-1.5 rounded-md text-xs text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] hover:bg-[var(--status-danger-soft)] transition cursor-pointer shrink-0 disabled:opacity-50"
                >
                  Turn off
                </button>
              </div>
            {:else if status?.tailscale?.issue || (status?.tailscale?.embedded_active && status.tailscale.connected)}
              <p class="text-[11.5px] text-[var(--ink-secondary)] leading-relaxed">
                {#if status.tailscale.issue === 'https_disabled'}
                  Turn on MagicDNS and HTTPS Certificates in
                  <a href="https://login.tailscale.com/admin/dns" target="_blank" rel="noopener noreferrer"
                    class="text-[var(--accent)] hover:underline">Tailscale DNS settings</a>.
                {:else if status.tailscale.issue === 'cert_pending' || status.tailscale.issue === 'starting'}
                  Tailscale is preparing private access. Check again in a moment.
                {:else}
                  Private access isn’t ready. Choose Add a device, then Anywhere to check the connection.
                {/if}
              </p>
              <div class="flex gap-2">
                <button type="button" onclick={() => onRefreshStatus?.(true)}
                  class="px-2.5 py-1.5 rounded-md border border-[var(--border-subtle)] text-xs cursor-pointer">Check again</button>
                {#if status.tailscale.embedded_active || status.tailscale.serve_active}
                  <button type="button" disabled={tailscaleActionBusy} onclick={handleDisableServe}
                    class="px-2.5 py-1.5 rounded-md text-xs text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] cursor-pointer">Turn off</button>
                {/if}
              </div>
            {:else if status?.tailscale?.connected}
              <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed">
                Tailscale is connected{status.tailscale.dns_name ? ` (${status.tailscale.dns_name})` : ''}.
              </p>
              <div class="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  disabled={tailscaleActionBusy}
                  onclick={handleEnableServe}
                  class="h-8 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium inline-flex items-center gap-1.5 transition cursor-pointer disabled:opacity-50"
                >
                  <Icon name="globe" size={12} />
                  <span>{tailscaleActionBusy ? 'Enabling…' : 'Enable private access'}</span>
                </button>
                {#if tailscaleAuthUrl}
                  <button
                    type="button"
                    onclick={() => openExternalUrl(tailscaleAuthUrl!)}
                    class="h-8 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 cursor-pointer"
                  >
                    <Icon name="external-link" size={12} />
                    <span>Continue in browser</span>
                  </button>
                {/if}
              </div>
            {:else}
              <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed">
                Tailscale connects devices on different networks.
              </p>
              <div class="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  disabled={tailscaleActionBusy}
                  onclick={handleStartBuiltinTailscale}
                  class="h-8 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium inline-flex items-center gap-1.5 transition cursor-pointer disabled:opacity-50"
                >
                  <Icon name="globe" size={12} />
                  <span>{tailscaleActionBusy ? 'Starting…' : 'Continue with built-in Tailscale'}</span>
                </button>
                {#if tailscaleAuthUrl}
                  <button
                    type="button"
                    onclick={() => openExternalUrl(tailscaleAuthUrl!)}
                    class="h-8 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 cursor-pointer"
                  >
                    <Icon name="external-link" size={12} />
                    <span>Sign in in browser</span>
                  </button>
                {/if}
              </div>
            {/if}

            {#if tailscaleActionError}
              <div class="p-2 rounded-md bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-[11px] text-[var(--status-danger-ink)]">
                {tailscaleActionError}
              </div>
            {/if}
          </div>

          <!-- Desktop Host persistence toggles (Tauri only) -->
          {#if inTauri}
            <div class="rounded-lg border border-[var(--border-subtle)] p-3.5 space-y-3">
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Desktop host</div>

              <label class="flex items-center justify-between gap-3 cursor-pointer">
                <div class="min-w-0">
                  <div class="text-xs font-medium text-[var(--ink-primary)]">Keep running in background</div>
                  <div class="text-[11px] text-[var(--ink-muted)]">
                    Closing the window minimizes to the menu bar so paired devices stay connected.
                  </div>
                </div>
                <input
                  type="checkbox"
                  disabled={savingHostSettings}
                  checked={hostSettings.keep_running_in_background}
                  onchange={() =>
                    handleUpdateHostSettings({
                      keep_running_in_background: !hostSettings.keep_running_in_background
                    })}
                  class="accent-[var(--accent)] cursor-pointer shrink-0"
                />
              </label>

              <label class="flex items-center justify-between gap-3 cursor-pointer pt-2 border-t border-[var(--border-hairline)]">
                <div class="min-w-0">
                  <div class="text-xs font-medium text-[var(--ink-primary)]">Launch at login</div>
                  <div class="text-[11px] text-[var(--ink-muted)]">
                    Start wzyrm automatically when you sign in to this computer.
                  </div>
                </div>
                <input
                  type="checkbox"
                  disabled={savingHostSettings}
                  checked={hostSettings.launch_at_login}
                  onchange={() =>
                    handleUpdateHostSettings({
                      launch_at_login: !hostSettings.launch_at_login
                    })}
                  class="accent-[var(--accent)] cursor-pointer shrink-0"
                />
              </label>
            </div>
          {/if}

          <!-- Collapsible Advanced section -->
          <div class="rounded-lg border border-[var(--border-hairline)] overflow-hidden">
            <button
              type="button"
              onclick={() => (advancedDevicesOpen = !advancedDevicesOpen)}
              class="w-full px-3.5 py-2.5 bg-[var(--bg-subtle)]/45 hover:bg-[var(--bg-subtle)] flex items-center justify-between text-xs font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer"
            >
              <span>Advanced</span>
              <Icon name={advancedDevicesOpen ? 'chevron-down' : 'chevron-right'} size={13} />
            </button>

            {#if advancedDevicesOpen}
              <div class="p-3.5 space-y-3.5 border-t border-[var(--border-hairline)]">
                <label class="flex items-center justify-between gap-3 cursor-pointer">
                  <div class="min-w-0">
                    <div class="text-xs font-medium text-[var(--ink-primary)] flex items-center gap-1.5">
                      <Icon name="shield" size={12} class="text-[var(--ink-secondary)]" />
                      <span>Require pairing for remote devices</span>
                    </div>
                    <div class="text-[11px] text-[var(--ink-muted)] mt-0.5">
                      Block remote browsers and devices unless explicitly paired or presenting an API token.
                    </div>
                  </div>
                  <input
                    type="checkbox"
                    checked={requireDevicePairing}
                    onchange={handleToggleRequirePairing}
                    class="accent-[var(--accent)] cursor-pointer shrink-0"
                  />
                </label>

                <div class="pt-3 border-t border-[var(--border-hairline)] space-y-2.5">
                  <div class="flex items-center justify-between gap-2">
                    <div class="flex items-center gap-2">
                      <span
                        class={`w-2 h-2 rounded-full ${wsConnected ? 'bg-[var(--status-ok)]' : 'bg-[var(--status-warn)]'}`}
                      ></span>
                      <span class="text-xs font-medium text-[var(--ink-primary)]">
                        {wsConnected ? 'Connected to Hub' : 'Hub Disconnected'}
                      </span>
                    </div>
                    <button
                      type="button"
                      onclick={() => {
                        onClose();
                        onOpenSetup();
                      }}
                      class="px-2.5 py-1 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-xs font-medium text-[var(--ink-primary)] transition cursor-pointer"
                    >
                      Setup &amp; Switch Hub
                    </button>
                  </div>

                  <div class="grid grid-cols-1 sm:grid-cols-2 gap-2 font-mono-meta text-[11px]">
                    <div class="px-2.5 py-2 rounded-md bg-[var(--bg-subtle)]/55 border border-[var(--border-hairline)]">
                      <div class="text-[10px] text-[var(--ink-muted)] mb-0.5">Hub Address</div>
                      <div class="text-[var(--ink-primary)] truncate">{getEffectiveHubUrl()}</div>
                    </div>
                    <div class="px-2.5 py-2 rounded-md bg-[var(--bg-subtle)]/55 border border-[var(--border-hairline)]">
                      <div class="text-[10px] text-[var(--ink-muted)] mb-0.5">Library ID</div>
                      <div class="text-[var(--ink-primary)] truncate">
                        {status?.hub?.library_id || serverInfo?.library_id || 'local'}
                      </div>
                    </div>
                  </div>
                </div>

                {#if status?.storage}
                  <div class="pt-3 border-t border-[var(--border-hairline)] space-y-2">
                    <div class="flex items-center justify-between gap-2">
                      <div class="flex items-center gap-1.5 text-xs font-medium text-[var(--ink-primary)]">
                        <Icon name="hard-drive" size={13} class="text-[var(--ink-secondary)]" />
                        <span>Storage</span>
                      </div>
                      {#if status.storage.available === false && onReconnectStorage}
                        <button
                          type="button"
                          disabled={reconnectingStorage}
                          onclick={() => onReconnectStorage()}
                          class="h-6 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11px] font-medium transition cursor-pointer disabled:opacity-50"
                        >
                          {reconnectingStorage ? 'Reconnecting…' : 'Reconnect'}
                        </button>
                      {/if}
                    </div>

                    {#if status.storage.available === false}
                      <div class="px-2.5 py-2 rounded-md bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 text-[11px] text-[var(--status-warn-ink)]">
                        {status.storage.volume_label || 'Storage volume'} is unavailable{status.storage.offline_reason ? ` (${status.storage.offline_reason})` : ''}. New captures are spooled locally.
                      </div>
                    {/if}

                    <div class="grid grid-cols-2 gap-2 font-mono-meta text-[11px] text-[var(--ink-secondary)]">
                      <div>Backend: <span class="text-[var(--ink-primary)]">{status.storage.volume_label || status.storage.backend}</span></div>
                      <div>Used: <span class="text-[var(--ink-primary)]">{formatBytes(status.storage.total_bytes)}</span></div>
                      <div>Blobs: <span class="text-[var(--ink-primary)]">{status.storage.total_blobs}</span></div>
                      {#if status.storage.free_bytes && status.storage.free_bytes > 0}
                        <div>Free: <span class="text-[var(--ink-primary)]">{formatBytes(status.storage.free_bytes)}</span></div>
                      {:else}
                        <div>CoW clone: <span class="text-[var(--ink-primary)]">{status.storage.cow_enabled ? 'enabled' : 'off'}</span></div>
                      {/if}
                      {#if (status.storage.spooled_count ?? 0) > 0}
                        <div class="col-span-2 text-[var(--status-warn-ink)]">
                          Local spool: {status.storage.spooled_count} {status.storage.spooled_count === 1 ? 'file' : 'files'}{status.storage.spooled_bytes ? ` (${formatBytes(status.storage.spooled_bytes)})` : ''} waiting to flush
                        </div>
                      {/if}
                    </div>
                  </div>
                {/if}

              </div>
            {/if}
          </div>
        {:else if activeTab === 'storage'}
          <StoragePanel
            {status}
            {migration}
            {liveHandoff}
            {reconnectingStorage}
            {offlineCachedBlobs}
            {offlineCachedBytes}
            {onReconnectStorage}
            {onRefreshStatus}
            {onMigrationChange}
            {onHandoffChange}
            {onSwitchToHub}
            {onToast}
          />
        {:else if activeTab === 'backups'}
          <BackupsPanel
            {liveBackupStatus}
            {wsConnected}
            {onClose}
            initialAction={storageInitialAction}
            {onLibraryRestored}
            {onToast}
          />
        {:else if activeTab === 'import'}
          <ImportPanel
            {activeImport}
            onStartDiscordImport={() => {
              onClose();
              onStartDiscordImport?.();
            }}
            onOpenBatch={(batch) => {
              onClose();
              onOpenImportBatch?.(batch);
            }}
            onJumpChannel={(slug) => {
              onClose();
              onJumpChannel?.(slug);
            }}
            onBatchUpdated={onImportBatchUpdated}
            {onToast}
          />
        {:else if activeTab === 'hotkeys'}
          {#if hotkeyError}
            <div role="alert" class="text-xs text-[var(--status-danger-ink)]">{hotkeyError}</div>
          {/if}
          {#if inTauri}
            <div class="pb-3 border-b border-[var(--border-hairline)]">
              <p class="text-[11.5px] text-[var(--ink-muted)] mb-1">System shortcuts</p>
              <GlobalShortcutEditor kind="find" {hotkeys} />
              <GlobalShortcutEditor kind="capture" {hotkeys} />
            </div>
          {/if}
          <div class="flex items-center justify-between gap-2">
            <div>
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Keyboard Shortcuts</div>
            </div>
            <button
              type="button"
              onclick={resetHotkeys}
              class="px-2.5 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer shrink-0"
            >
              Reset defaults
            </button>
          </div>

          {#if pendingConflict}
            <div use:restoreFocus use:escape={() => pendingConflict = null} class="p-3 rounded-lg bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/35 flex items-center justify-between gap-3">
              <div class="text-[11.5px] text-[var(--ink-primary)]">
                <kbd class="mr-1">
                  {formatComboDisplay(pendingConflict.combo)}
                </kbd>
                is already bound to <strong>{pendingConflict.conflictWith.label}</strong>.
              </div>
              <div class="flex items-center gap-1.5 shrink-0">
                <button
                  type="button"
                  use:autofocus
                  onclick={() => (pendingConflict = null)}
                  class="px-2 py-1 rounded-md text-[11px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  onclick={applyConflictReplace}
                  class="px-2.5 py-1 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] text-[11px] font-medium cursor-pointer"
                >
                  Reassign
                </button>
              </div>
            </div>
          {/if}

          <div class="space-y-4">
            {#each hotkeyGroups as group}
              <div class="space-y-1">
                <div class="text-[11px] font-medium text-[var(--ink-muted)] pb-1 border-b border-[var(--border-hairline)]">
                  {group.cat}
                </div>
                {#each group.items as def (def.id)}
                  {@const isRecording = recordingAction === def.id}
                  {@const combo = hotkeys[def.id]}
                  <div class="py-1.5 flex items-center justify-between gap-3">
                    <div class="min-w-0">
                      <div class="text-[12.5px] text-[var(--ink-primary)]">{def.label}</div>
                      <div class="text-[11px] text-[var(--ink-muted)] truncate">{def.description}</div>
                    </div>
                    <button
                      type="button"
                      onkeydown={recordShortcut}
                      onblur={() => { if (isRecording) recordingAction = null; }}
                      onclick={(e) => {
                        e.currentTarget.focus();
                        pendingConflict = null;
                        recordingAction = isRecording ? null : def.id;
                      }}
                      class={`shortcut-recorder min-w-[84px] px-2.5 py-1 rounded-md font-mono-meta text-[11px] font-medium border text-center transition-colors cursor-pointer shrink-0 ${
                        isRecording
                          ? 'bg-[var(--accent-soft)] border-[var(--accent)] text-[var(--accent)]'
                          : 'bg-[var(--bg-subtle)] border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[var(--ink-primary)]'
                      }`}
                      title="Change shortcut"
                    >
                      {#if isRecording}
                        Press keys…
                      {:else if combo}
                        {formatComboDisplay(combo)}
                      {:else}
                        Unbound
                      {/if}
                    </button>
                  </div>
                {/each}
              </div>
            {/each}
          </div>
        {:else if activeTab === 'tokens'}
          {#if serverInfo || status?.hub}
            <div class="rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] p-3 grid grid-cols-2 sm:grid-cols-3 gap-2 font-mono-meta text-[11px]">
              <div><span class="text-[var(--ink-muted)]">version:</span> {status?.hub?.version || serverInfo?.version}</div>
              <div><span class="text-[var(--ink-muted)]">storage:</span> {status?.storage?.backend || serverInfo?.storage_backend}</div>
              <div><span class="text-[var(--ink-muted)]">ffmpeg:</span> {(status?.hub?.ffmpeg_enabled ?? serverInfo?.ffmpeg_enabled) ? 'ready' : 'off'}</div>
              <div><span class="text-[var(--ink-muted)]">yt-dlp:</span> {ytdlpDetected === true ? 'ready' : ytdlpDetected === false ? 'off' : 'n/a'}</div>
              {#if typeof status?.hub?.js_runtime_enabled === 'boolean'}
                <div><span class="text-[var(--ink-muted)]">js runtime:</span> {status.hub.js_runtime_enabled ? (status.hub.js_runtime_name || 'ready') : 'off'}</div>
              {/if}
              {#if status?.hub}
                <div><span class="text-[var(--ink-muted)]">items:</span> {status.hub.item_count}</div>
                <div><span class="text-[var(--ink-muted)]">pinned:</span> {status.hub.pinned_count}</div>
              {/if}
            </div>
          {/if}

          <!-- Active 24h Share Links -->
          <div class="space-y-2">
            <div>
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Active Read-Only Share Links</div>
            </div>

            {#if shareLoadFailed}
              <p role="alert" class="text-xs text-[var(--status-danger-ink)]">
                Could not load share links.
                <button type="button" class="cursor-pointer underline" onclick={() => shareRefresh++}>Retry</button>
              </p>
            {:else if !shares}
              <p class="text-xs text-[var(--ink-muted)]">Loading share links…</p>
            {:else if shares.length === 0}
              <div class="p-2.5 rounded-lg bg-[var(--bg-subtle)]/60 border border-[var(--border-hairline)] text-[11.5px] text-[var(--ink-muted)]">
                No active share links.
              </div>
            {:else}
              <div class="space-y-1.5">
                {#each shares as s (s.id)}
                  {@const url = shareLinkUrl(shareAccess, s)}
                  <div class="flex items-center justify-between gap-2 px-3 py-2 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)]">
                    <div class="min-w-0">
                      <div class="font-medium text-[var(--ink-primary)] truncate">
                        {s.title || (s.attachment_ids?.length && !s.include_post ? `${s.attachment_ids.length} shared ${s.attachment_ids.length === 1 ? 'file' : 'files'}${s.item_ids.length ? ' and posts' : ''}` : `${s.item_ids.length} shared ${s.item_ids.length === 1 ? 'item' : 'items'}`)}
                        <span class="font-mono-meta text-[11px] text-[var(--ink-muted)]" title={`Created ${formatTimeExact(s.created_at)}`}>/s/{s.token.slice(0, 10)}…</span>
                      </div>
                      <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
                        {s.live === false ? 'Snapshot' : 'Live'} · Expires <time datetime={s.expires_at} title={formatTimeExact(s.expires_at)}>{formatShareExpiry(new Date(s.expires_at))}</time>
                      </div>
                      <div class="text-[11.5px] text-[var(--ink-secondary)]">{shareAccess.audience}</div>
                      {#if revokeFailed === s.id}
                        <p role="alert" class="text-xs text-[var(--status-danger-ink)]">Could not revoke this link. Try again.</p>
                      {/if}
                    </div>
                    <div class="flex items-center gap-1.5 shrink-0">
                      <button
                        type="button"
                        disabled={!url}
                        title={shareAccess.audience}
                        onclick={() => copyText(url, `share-${s.id}`)}
                        class="text-[11px] px-2 py-0.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-[var(--ink-primary)] cursor-pointer disabled:cursor-default disabled:opacity-60"
                      >
                        {copiedKey === `share-${s.id}` ? 'Copied' : 'Copy'}
                      </button>
                      <button
                        type="button"
                        disabled={!!revokingShare}
                        onclick={() => handleRevokeShare(s.id)}
                        class="text-[11px] px-2 py-0.5 rounded-md bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)] cursor-pointer"
                      >
                        Revoke
                      </button>
                    </div>
                  </div>
                {/each}
              </div>
            {/if}
          </div>

          <!-- Scoped API Tokens -->
          <div class="pt-4 border-t border-[var(--border-hairline)] space-y-3">
            <div>
              <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Scoped API Tokens</div>
            </div>

            <form onsubmit={handleCreateToken} class="space-y-2">
              <input
                bind:this={nameInput}
                use:autofocus
                bind:value={newTokName}
                placeholder="Token name (e.g. hermes, browser-ext, raycast)"
                required
                class="w-full px-2.5 py-1.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
              />
              <input
                bind:value={newTokScopes}
                placeholder="Scopes (comma-separated)"
                class="w-full font-mono-meta px-2.5 py-1.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-[11px] text-[var(--ink-secondary)] outline-none focus:border-[var(--accent-border)]"
              />
              <button
                type="submit"
                class="px-3 py-1.5 rounded-lg bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] font-medium transition cursor-pointer"
              >
                Mint Token
              </button>
            </form>

            {#if revealedToken}
              <div class="p-3 rounded-lg bg-[var(--status-ok-soft)] border border-[var(--status-ok)]/30 space-y-1.5">
                <div class="flex items-center justify-between gap-2">
                  <span class="text-[11.5px] text-[var(--status-ok-ink)] font-medium">Copy now — shown once</span>
                  <button
                    type="button"
                    onclick={() => copyText(revealedToken!, 'token')}
                    class="text-[11px] px-2 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-[var(--ink-primary)] cursor-pointer"
                  >
                    {copiedKey === 'token' ? 'Copied' : 'Copy'}
                  </button>
                </div>
                <div class="machine-id text-[11px] break-all text-[var(--ink-primary)] select-all">
                  {revealedToken}
                </div>
              </div>
            {/if}

            {#if tokens.length > 0}
              <div class="space-y-1.5">
                {#each tokens as t (t.id)}
                  <div class="flex items-center justify-between gap-2 px-3 py-2 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)]">
                    <div class="min-w-0">
                      <div class="font-medium text-[var(--ink-primary)] flex items-center gap-2">
                        <span>{t.name}</span>
                        <span class="machine-id text-[10.5px] text-[var(--ink-muted)]">{t.prefix}…</span>
                        {#if t.revoked_at}
                          <span class="text-[10px] text-[var(--status-danger-ink)]">revoked</span>
                        {/if}
                      </div>
                      <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
                        {t.scopes.join(', ')}
                      </div>
                    </div>
                    {#if !t.revoked_at}
                      <button
                        type="button"
                        onclick={() => handleRevoke(t.id)}
                        class="text-[11px] px-2 py-0.5 rounded-md bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)] status-action cursor-pointer shrink-0"
                      >
                        Revoke
                      </button>
                    {/if}
                  </div>
                {/each}
              </div>
            {/if}
          </div>
        {/if}
      </div>
    </div>
  </div>
{/if}

<style>
  .swatch { border-color: color-mix(in srgb, var(--ink-primary) 15%, transparent); }
  .switch-track {
    --thumb: 16px;
    display: flex;
    align-items: center;
    width: calc(2 * var(--thumb) + 4px);
    height: calc(var(--thumb) + 4px);
    padding: 2px;
    border-radius: 999px;
    background: var(--ink-muted);
  }
  .switch-track.compact { --thumb: 14px; }
  .switch-track > span {
    width: var(--thumb);
    height: var(--thumb);
    border-radius: 50%;
    background: var(--bg-canvas);
  }
  .switch-track[aria-checked="true"], [aria-checked="true"] > .switch-track {
    background: var(--accent);
  }
  .switch-track[aria-checked="true"] > span, [aria-checked="true"] > .switch-track > span {
    background: var(--accent-fg);
    transform: translateX(100%);
  }
  @media (prefers-reduced-motion: no-preference) {
    .switch-track > span { transition: transform 100ms ease-out; }
  }
</style>
