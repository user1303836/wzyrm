import {
  DEFAULT_CHANNEL,
  DEFAULT_HUB_URL,
  buildPageBody,
  buildTabDumpPayload,
  createTabDump,
  fetchImageBlob,
  defaultTabDumpTitle,
  detectBrowserName,
  fetchChannel,
  fetchChannels,
  fetchDumpTabs,
  lookupLink,
  missingUrls,
  filterDumpableTabs,
  hostLabel,
  inferImageFilename,
  isPermanentChannel,
  isRestrictedTabUrl,
  loadConfig,
  normalizeHubUrl,
  originPatternForUrl,
  saveConfig,
  scopeDumpableTabs
} from './lib/api.js';
import { renderSavedPage } from './lib/saved.js';
import { resolveDefaultChannel, retryClip, saveClip, unsentClips } from './lib/recovery.js';

const ext = globalThis.chrome ?? globalThis.browser;

const state = {
  config: { hubUrl: DEFAULT_HUB_URL, apiToken: '', lastChannel: DEFAULT_CHANNEL },
  connected: false,
  channels: [],
  activeTab: null,
  mode: 'page',
  harvested: [],
  harvestScanned: false,
  minDim: 200,
  formatFilter: 'all',
  selectedUrls: new Set(),
  failedHostOrigins: [],
  savingPage: false,
  uploadingHarvest: false,
  allWindowTabs: [],
  currentWindowId: null,
  tabsScope: 'current',
  windowTabs: [],
  windowOrder: [],
  windowCount: 0,
  hasMultipleWindows: false,
  tabsScanned: false,
  excludedTabKeys: new Set(),
  confirmingTabClose: false,
  dumpingTabs: false
};

const els = {
  connDot: document.getElementById('conn-dot'),
  connHost: document.getElementById('conn-host'),
  retryClips: document.getElementById('retry-clips'),
  btnSettings: document.getElementById('btn-settings'),
  settingsPanel: document.getElementById('settings-panel'),
  inputHubUrl: document.getElementById('input-hub-url'),
  inputApiToken: document.getElementById('input-api-token'),
  btnToggleToken: document.getElementById('btn-toggle-token'),
  btnResetSettings: document.getElementById('btn-reset-settings'),
  btnSaveSettings: document.getElementById('btn-save-settings'),
  channelSelect: document.getElementById('channel-select'),
  btnRefreshChannels: document.getElementById('btn-refresh-channels'),
  modeTabs: Array.from(document.querySelectorAll('.mode-tab')),
  harvestTabCount: document.getElementById('harvest-tab-count'),
  tabsTabCount: document.getElementById('tabs-tab-count'),
  offlineBanner: document.getElementById('offline-banner'),
  offlineBannerText: document.getElementById('offline-banner-text'),
  btnOpenSettingsInline: document.getElementById('btn-open-settings-inline'),
  panels: {
    page: document.getElementById('panel-page'),
    harvest: document.getElementById('panel-harvest'),
    snap: document.getElementById('panel-snap'),
    tabs: document.getElementById('panel-tabs')
  },
  savedPage: document.getElementById('saved-page'),
  resumeRow: document.getElementById('resume-row'),
  resumeSummary: document.getElementById('resume-summary'),
  resumeTabs: document.getElementById('resume-tabs'),
  pageTitle: document.getElementById('page-title'),
  pageUrl: document.getElementById('page-url'),
  pageNote: document.getElementById('page-note'),
  pageShortcutHint: document.getElementById('page-shortcut-hint'),
  btnSavePage: document.getElementById('btn-save-page'),
  dimPills: Array.from(document.querySelectorAll('.pill-btn')),
  harvestFormat: document.getElementById('harvest-format'),
  btnRescan: document.getElementById('btn-rescan'),
  harvestSummary: document.getElementById('harvest-summary'),
  btnSelectAll: document.getElementById('btn-select-all'),
  harvestGrid: document.getElementById('harvest-grid'),
  harvestEmpty: document.getElementById('harvest-empty'),
  harvestPermBanner: document.getElementById('harvest-perm-banner'),
  harvestPermText: document.getElementById('harvest-perm-text'),
  btnGrantRetry: document.getElementById('btn-grant-retry'),
  harvestNote: document.getElementById('harvest-note'),
  btnUploadHarvest: document.getElementById('btn-upload-harvest'),
  snapNote: document.getElementById('snap-note'),
  btnStartSnap: document.getElementById('btn-start-snap'),
  tabsScopeBar: document.getElementById('tabs-scope-bar'),
  btnScopeCurrent: document.getElementById('btn-scope-current'),
  btnScopeAll: document.getElementById('btn-scope-all'),
  tabsSummary: document.getElementById('tabs-summary'),
  btnTabsSelectAll: document.getElementById('btn-tabs-select-all'),
  btnRefreshTabs: document.getElementById('btn-refresh-tabs'),
  tabsList: document.getElementById('tabs-list'),
  tabsEmpty: document.getElementById('tabs-empty'),
  tabsKeepPinned: document.getElementById('tabs-keep-pinned'),
  tabsPinnedCount: document.getElementById('tabs-pinned-count'),
  tabsTitle: document.getElementById('tabs-title'),
  tabsConfirmBar: document.getElementById('tabs-confirm-bar'),
  tabsConfirmText: document.getElementById('tabs-confirm-text'),
  btnTabsCancelClose: document.getElementById('btn-tabs-cancel-close'),
  btnTabsConfirmClose: document.getElementById('btn-tabs-confirm-close'),
  btnDumpKeep: document.getElementById('btn-dump-keep'),
  btnDumpClose: document.getElementById('btn-dump-close'),
  statusMsg: document.getElementById('status-msg'),
  openHubLink: document.getElementById('open-hub-link')
};

function setStatus(text, tone = '') {
  els.statusMsg.textContent = text;
  els.statusMsg.className = `status-msg${tone ? ` ${tone}` : ''}`;
}

function activeChannel() {
  return els.channelSelect.value;
}

function currentConnection(config) {
  return state.config.hubUrl === config.hubUrl && state.config.apiToken === config.apiToken;
}

function selectedChannel() {
  return state.channels.find(ch => ch.slug === activeChannel());
}

function channelLabel(slug) {
  return state.channels.length ? `#${slug}` : 'default channel';
}

function promptForChannel() {
  setStatus('Choose a channel first.', 'warn');
  els.channelSelect.focus();
}

function updateChannelCtas() {
  const ch = activeChannel();
  els.btnSavePage.textContent = ch ? `Save to ${channelLabel(ch)}` : 'Choose a channel';
  updateHarvestUploadButton();
  if (state.tabsScanned) syncTabsChrome();
}

function updateConnectionHeader(status, detail = '') {
  const label = hostLabel(state.config.hubUrl);
  els.connHost.textContent = label;
  els.connHost.href = state.config.hubUrl;
  els.openHubLink.href = state.config.hubUrl;

  els.connDot.className = `conn-dot${status ? ` ${status}` : ''}`;
  if (status === 'ok') {
    els.offlineBanner.hidden = true;
  } else if (status === 'err' || status === 'warn') {
    els.offlineBannerText.textContent = detail || `Cannot reach wzyrmd at ${label}.`;
    els.offlineBanner.hidden = false;
  }
}

function toggleSettings(forceOpen) {
  const open = typeof forceOpen === 'boolean' ? forceOpen : els.settingsPanel.hidden;
  els.settingsPanel.hidden = !open;
  els.btnSettings.setAttribute('aria-expanded', String(open));
  if (open) {
    els.inputHubUrl.value = state.config.hubUrl;
    els.inputApiToken.value = state.config.apiToken;
    els.inputHubUrl.focus();
  }
}

function populateChannels(channels) {
  const { lastChannel, lastChannelId } = state.config;
  els.channelSelect.innerHTML = '';

  const list = state.connected ? channels : [{ slug: DEFAULT_CHANNEL }];
  const permanent = list.filter(isPermanentChannel);
  const target = permanent.find(ch => lastChannelId ? ch.id === lastChannelId : ch.slug === lastChannel) || permanent[0];
  if (!target) {
    const opt = document.createElement('option');
    opt.value = '';
    opt.textContent = 'Choose a channel';
    opt.disabled = true;
    els.channelSelect.appendChild(opt);
  }
  for (const ch of list) {
    const opt = document.createElement('option');
    opt.value = ch.slug;
    opt.textContent = ch.slug === '_'
      ? '_ (scratchpad)'
      : (ch.name && ch.name !== ch.slug ? `${ch.slug} (${ch.name})` : ch.slug);
    if (ch.slug !== '_' && !isPermanentChannel(ch)) opt.textContent += ' (temporary)';
    if (!state.connected) opt.textContent = 'Default channel';
    els.channelSelect.appendChild(opt);
  }
  els.channelSelect.value = target?.slug || '';
  updateChannelCtas();
}

async function refreshRetries() {
  const { config } = state;
  const clips = await unsentClips(config);
  if (!currentConnection(config)) return;
  els.retryClips.hidden = clips.length === 0;
  els.retryClips.textContent = `Retry (${clips.length})`;
  els.retryClips.title = clips.map(c => `${c.channel ? '#' + c.channel : 'Default channel'} · ${c.files[0]?.filename || c.body.slice(0, 48)}`).join('\n');
  return clips;
}

let lookupGeneration = 0;

async function refreshSavedPage() {
  const generation = ++lookupGeneration;
  const { config, activeTab } = state;
  els.savedPage.hidden = true;
  if ((!config.configured && !state.connected) || !activeTab?.url || activeTab.incognito) return;
  const data = await lookupLink(config, activeTab.url).catch(() => null);
  if (generation === lookupGeneration && data?.saved) {
    renderSavedPage(els.savedPage, config, data.matches);
  }
}

function clipSaved() {
  void ext.runtime.sendMessage({ type: 'wzyrm:clip-saved' }).catch(() => {});
  void refreshSavedPage();
}

async function resolveSavedChannel(config, channels, generation) {
  const { lastChannel, lastChannelId } = state.config;
  const hasSaved = lastChannelId
    ? channels.some(ch => ch.id === lastChannelId)
    : (!lastChannel || lastChannel === DEFAULT_CHANNEL || channels.some(ch => ch.slug === lastChannel));
  if (hasSaved) return;
  const resolved = await fetchChannel(config, lastChannelId || lastChannel).catch(() => null);
  if (generation !== channelGeneration || !currentConnection(config) || !resolved?.id) return;
  const live = channels.find(ch => ch.id === resolved.id);
  if (live && isPermanentChannel(live)) {
    state.config = await saveConfig({ lastChannel: live.slug, lastChannelId: live.id });
  }
}

async function syncRedirectedChannel(config, destination, savedItem, fallbackSlug) {
  const actualSlug = savedItem?.channel_slug || fallbackSlug;
  const requestedSlug = destination?.slug || fallbackSlug;
  const redirected = Boolean(
    savedItem && (
      (savedItem.channel_slug && requestedSlug && savedItem.channel_slug !== requestedSlug) ||
      (savedItem.channel_id && destination?.id && savedItem.channel_id !== destination.id)
    )
  );
  if (!redirected || !currentConnection(config)) return actualSlug;
  const generation = ++channelGeneration;
  try {
    const channels = await fetchChannels(config);
    if (generation !== channelGeneration || !currentConnection(config)) return actualSlug;
    const live = channels.find(ch =>
      (savedItem.channel_id && ch.id === savedItem.channel_id) ||
      (savedItem.channel_slug && ch.slug === savedItem.channel_slug)
    );
    // A late redirect belongs to the completed save, not the next clip.
    const laterChoice = () => {
      const selected = selectedChannel();
      if (!selected || selected.slug === requestedSlug) return null;
      return channels.find(ch => selected.id ? ch.id === selected.id : ch.slug === selected.slug);
    };
    const current = laterChoice();
    const remembered = state.config.lastChannelId
      ? state.config.lastChannelId === destination?.id
      : state.config.lastChannel === requestedSlug;
    if (isPermanentChannel(live) && (!current || (!isPermanentChannel(current) && remembered))) {
      state.config = await saveConfig({ lastChannel: live.slug, lastChannelId: live.id });
      if (generation !== channelGeneration || !currentConnection(config)) return actualSlug;
    }
    const selected = laterChoice() || live;
    state.channels = channels;
    populateChannels(channels);
    if (selected && activeChannel() !== selected.slug) {
      els.channelSelect.value = selected.slug;
      updateChannelCtas();
    }
  } catch {}
  return actualSlug;
}

async function sendFromPopup(destination, { body, files = [] }) {
  const config = state.config;
  const channel = destination?.slug || null;
  const channelId = destination?.id;
  const clips = await unsentClips(config);
  const pending = !files.length && clips.find(c => !c.files.length && c.body === body &&
    (channelId && c.channelId ? c.channelId === channelId : c.channel === channel));
  try {
    const item = pending ? await retryClip(config, pending) : await saveClip(config, channel, { channelId, body, files });
    clipSaved();
    return item;
  } finally {
    await refreshRetries();
  }
}

async function retryUnsent() {
  const { config } = state;
  els.retryClips.disabled = true;
  try {
    for (const clip of await unsentClips(config)) {
      if (!currentConnection(config)) return;
      await retryClip(config, clip);
      clipSaved();
    }
    if (!currentConnection(config)) return;
    markHubReachable();
    setStatus('Saved pending clips', 'ok');
  } catch (err) {
    if (!currentConnection(config)) return;
    syncHubError(err);
    setStatus(err?.message || 'Retry failed', 'err');
  } finally {
    els.retryClips.disabled = false;
    await refreshRetries();
  }
}

let channelGeneration = 0;

async function refreshConnection() {
  const generation = ++channelGeneration;
  state.channels = [];
  els.channelSelect.value = '';
  els.channelSelect.disabled = true;
  void refreshSavedPage();
  void refreshRetries();
  updateConnectionHeader('warn', 'Connecting...');
  setStatus('Connecting to hub...');
  try {
    const config = state.config;
    const channels = await fetchChannels(config);
    if (generation !== channelGeneration || !currentConnection(config)) return;
    state.connected = true;
    if (!state.config.configured) void refreshSavedPage();
    state.channels = channels;
    await resolveSavedChannel(config, channels, generation);
    if (generation !== channelGeneration || !currentConnection(config)) return;
    populateChannels(channels);
    updateConnectionHeader('ok');
    setStatus('Connected');
  } catch (err) {
    if (generation !== channelGeneration) return;
    state.connected = false;
    populateChannels([]);
    const tone = err?.status === 401 || err?.status === 403 ? 'warn' : 'err';
    updateConnectionHeader(tone, err?.message || `Cannot reach ${hostLabel(state.config.hubUrl)}`);
    setStatus(err?.message || 'Hub unreachable', 'err');
  } finally {
    if (generation === channelGeneration) els.channelSelect.disabled = false;
  }
}

async function loadActiveTab() {
  try {
    const [tab] = await ext.tabs.query({ active: true, currentWindow: true });
    state.activeTab = tab || null;
  } catch {
    state.activeTab = null;
  }

  if (state.activeTab) {
    void refreshSavedPage();
    els.pageTitle.value = state.activeTab.title || '';
    els.pageUrl.textContent = state.activeTab.url || '';
    els.pageUrl.title = state.activeTab.url || '';
    const restricted = isRestrictedTabUrl(state.activeTab.url);
    els.btnStartSnap.disabled = restricted;
    if (restricted) {
      els.btnStartSnap.textContent = 'Unavailable on system page';
    }
  } else {
    els.pageUrl.textContent = 'No active tab';
    els.btnSavePage.disabled = true;
    els.btnStartSnap.disabled = true;
  }
}

function setMode(nextMode) {
  state.mode = nextMode;
  for (const tabBtn of els.modeTabs) {
    const isActive = tabBtn.dataset.mode === nextMode;
    tabBtn.classList.toggle('active', isActive);
    tabBtn.setAttribute('aria-selected', String(isActive));
  }
  for (const [key, panel] of Object.entries(els.panels)) {
    panel.hidden = key !== nextMode;
  }
  if (nextMode === 'harvest' && !state.harvestScanned) {
    void scanPageImages();
  }
  if (nextMode === 'tabs' && !state.tabsScanned) {
    void loadWindowTabs();
  }
}

function markHubReachable() {
  const wasOffline = !state.connected;
  state.connected = true;
  updateConnectionHeader('ok');
  if (wasOffline && state.channels.length === 0 && !els.channelSelect.disabled) {
    const config = state.config;
    const generation = ++channelGeneration;
    void fetchChannels(config)
      .then(async (channels) => {
        if (generation !== channelGeneration || !currentConnection(config)) return;
        state.channels = channels;
        await resolveSavedChannel(config, channels, generation);
        if (generation !== channelGeneration || !currentConnection(config)) return;
        populateChannels(channels);
      })
      .catch(() => {});
  }
}

function syncHubError(err) {
  if (err?.status === 401 || err?.status === 403) {
    state.connected = false;
    updateConnectionHeader('warn', err.message);
  } else if (err?.status === 0) {
    state.connected = false;
    updateConnectionHeader('err', err.message || `Cannot reach ${hostLabel(state.config.hubUrl)}`);
  }
}

async function handleSavePage() {
  if (state.savingPage || !state.activeTab?.url) return;
  const { config } = state;
  const note = els.pageNote.value;
  const ch = activeChannel();
  if (!ch) return promptForChannel();
  const body = buildPageBody({
    title: els.pageTitle.value,
    url: state.activeTab.url,
    note
  });
  if (!body) return;

  state.savingPage = true;
  els.btnSavePage.disabled = true;
  setStatus(`Saving to ${channelLabel(ch)}...`);
  try {
    const destination = selectedChannel();
    const saved = await sendFromPopup(destination, { body });
    if (!currentConnection(config)) return;
    markHubReachable();
    const savedSlug = await syncRedirectedChannel(config, destination, saved, ch);
    if (!currentConnection(config)) return;
    const savedLabel = saved?.channel_slug ? `#${saved.channel_slug}` : channelLabel(savedSlug);
    if (els.pageNote.value === note) els.pageNote.value = '';
    setStatus(`Saved page to ${savedLabel}`, 'ok');
  } catch (err) {
    if (!currentConnection(config)) return;
    syncHubError(err);
    setStatus(err?.message || 'Save failed', 'err');
  } finally {
    state.savingPage = false;
    els.btnSavePage.disabled = !state.activeTab?.url;
  }
}

function filteredHarvestImages() {
  return state.harvested.filter((item) => {
    if (item.broken) return false;
    if (state.formatFilter !== 'all' && item.format !== state.formatFilter) return false;
    if (state.minDim > 0) {
      const largest = Math.max(item.width || 0, item.height || 0);
      // Keep items whose natural size has not loaded yet so CSS/meta heroes remain inspectable.
      if (largest > 0 && largest < state.minDim) return false;
    }
    return true;
  });
}

function updateHarvestUploadButton() {
  const count = state.selectedUrls.size;
  const ch = activeChannel();
  els.btnUploadHarvest.disabled = state.uploadingHarvest || count === 0;
  if (count === 0) {
    els.btnUploadHarvest.textContent = 'Select images to save';
  } else if (!ch) {
    els.btnUploadHarvest.textContent = 'Choose a channel';
  } else {
    const noun = count === 1 ? 'image' : 'images';
    els.btnUploadHarvest.textContent = `Save ${count} ${noun} to ${channelLabel(ch)}`;
  }
}

function createCheckSvg() {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('width', '11');
  svg.setAttribute('height', '11');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '2.5');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  const path = document.createElementNS(ns, 'path');
  path.setAttribute('d', 'M20 6 9 17l-5-5');
  svg.appendChild(path);
  return svg;
}

function formatMetaPill(item) {
  const parts = [];
  if (item.width > 0 && item.height > 0) {
    parts.push(`${item.width}x${item.height}`);
  }
  if (item.format && item.format !== 'other') {
    parts.push(item.format.toUpperCase());
  }
  return parts.join(' · ') || 'IMG';
}

function syncHarvestChrome() {
  const visible = filteredHarvestImages();
  const visibleUrls = new Set(visible.map((i) => i.url));
  for (const url of Array.from(state.selectedUrls)) {
    if (!visibleUrls.has(url)) state.selectedUrls.delete(url);
  }

  const totalCount = state.harvested.filter((i) => !i.broken).length;
  els.harvestTabCount.textContent = String(totalCount);
  els.harvestTabCount.hidden = totalCount === 0;

  const selectedCount = state.selectedUrls.size;
  els.harvestSummary.textContent = `${selectedCount} selected / ${visible.length} shown`;
  els.btnSelectAll.textContent = visible.length > 0 && selectedCount === visible.length
    ? 'Clear selection'
    : 'Select all';
  els.btnSelectAll.disabled = visible.length === 0;

  if (visible.length === 0) {
    els.harvestEmpty.hidden = false;
    els.harvestEmpty.textContent = totalCount === 0
      ? 'No images discovered on this page.'
      : 'No images match the current filter.';
  } else {
    els.harvestEmpty.hidden = true;
  }

  updateHarvestUploadButton();
  return visible;
}

function syncTileSelection() {
  for (const tile of els.harvestGrid.children) {
    const isSelected = state.selectedUrls.has(tile.dataset.url);
    tile.classList.toggle('selected', isSelected);
    tile.setAttribute('aria-pressed', String(isSelected));
  }
}

function renderHarvestGrid() {
  const visible = syncHarvestChrome();
  els.harvestGrid.innerHTML = '';
  if (visible.length === 0) return;

  const frag = document.createDocumentFragment();
  for (const item of visible) {
    const tile = document.createElement('button');
    tile.type = 'button';
    tile.dataset.url = item.url;
    tile.className = `img-tile${state.selectedUrls.has(item.url) ? ' selected' : ''}${item.format === 'svg' ? ' is-svg' : ''}`;
    tile.title = item.alt || item.url;
    tile.setAttribute('aria-pressed', String(state.selectedUrls.has(item.url)));

    const img = document.createElement('img');
    img.src = item.url;
    img.alt = item.alt || '';
    img.loading = 'lazy';
    img.referrerPolicy = 'no-referrer';

    const pill = document.createElement('span');
    pill.className = 'img-meta-pill';
    pill.textContent = formatMetaPill(item);

    img.addEventListener('load', () => {
      if (img.naturalWidth > 0 && img.naturalHeight > 0) {
        item.width = Math.max(item.width, img.naturalWidth);
        item.height = Math.max(item.height, img.naturalHeight);
        pill.textContent = formatMetaPill(item);
        if (state.minDim > 0 && Math.max(item.width, item.height) < state.minDim) {
          state.selectedUrls.delete(item.url);
          tile.remove();
          syncHarvestChrome();
        }
      }
    });

    img.addEventListener('error', () => {
      item.broken = true;
      state.selectedUrls.delete(item.url);
      tile.remove();
      syncHarvestChrome();
    });

    const check = document.createElement('span');
    check.className = 'img-check';
    check.appendChild(createCheckSvg());

    tile.appendChild(img);
    tile.appendChild(check);
    tile.appendChild(pill);

    tile.addEventListener('click', () => {
      if (state.selectedUrls.has(item.url)) {
        state.selectedUrls.delete(item.url);
        tile.classList.remove('selected');
        tile.setAttribute('aria-pressed', 'false');
      } else {
        state.selectedUrls.add(item.url);
        tile.classList.add('selected');
        tile.setAttribute('aria-pressed', 'true');
      }
      syncHarvestChrome();
    });

    frag.appendChild(tile);
  }
  els.harvestGrid.appendChild(frag);
}

async function scanPageImages() {
  state.harvestScanned = true;
  state.selectedUrls.clear();
  state.failedHostOrigins = [];
  els.harvestPermBanner.hidden = true;

  if (!state.activeTab?.id || isRestrictedTabUrl(state.activeTab.url)) {
    state.harvested = [];
    els.harvestSummary.textContent = 'Unavailable on system pages';
    els.harvestGrid.innerHTML = '';
    els.harvestEmpty.textContent = 'Browser system pages cannot be inspected.';
    els.harvestEmpty.hidden = false;
    updateHarvestUploadButton();
    return;
  }

  els.harvestSummary.textContent = 'Scanning page...';
  els.harvestGrid.innerHTML = '';
  els.harvestEmpty.hidden = true;

  try {
    const results = await ext.scripting.executeScript({
      target: { tabId: state.activeTab.id },
      files: ['content/harvest.js']
    });
    const payload = results?.[0]?.result;
    state.harvested = Array.isArray(payload?.images) ? payload.images : [];

    // Fall back to All when the default 200px+ filter hides every discovered image.
    if (state.minDim > 0 && state.harvested.length > 0 && filteredHarvestImages().length === 0) {
      state.minDim = 0;
      for (const btn of els.dimPills) {
        btn.classList.toggle('active', Number(btn.dataset.minDim) === 0);
      }
    }
    renderHarvestGrid();
  } catch (err) {
    state.harvested = [];
    els.harvestSummary.textContent = 'Scan failed';
    els.harvestEmpty.textContent = err?.message || 'Unable to scan this page.';
    els.harvestEmpty.hidden = false;
    updateHarvestUploadButton();
  }
}

async function handleUploadHarvest() {
  if (state.uploadingHarvest) return;
  const selected = filteredHarvestImages().filter((item) => state.selectedUrls.has(item.url));
  if (selected.length === 0) return;

  const ch = activeChannel();
  if (!ch) return promptForChannel();
  const destination = selectedChannel();
  const { config } = state;
  state.uploadingHarvest = true;
  els.btnUploadHarvest.disabled = true;
  els.harvestPermBanner.hidden = true;
  state.failedHostOrigins = [];

  try {
    const files = [];
    const failedUrls = [];

    for (let i = 0; i < selected.length; i++) {
      setStatus(`Fetching ${i + 1} / ${selected.length}...`);
      const item = selected[i];
      const blob = await fetchImageBlob(item.url, state.activeTab?.id);
      if (blob) {
        const filename = inferImageFilename(item.url, blob.type, i);
        files.push({ blob, filename });
      } else {
        failedUrls.push(item.url);
      }
    }

    if (failedUrls.length > 0) {
      const origins = Array.from(new Set(failedUrls.map(originPatternForUrl).filter(Boolean)));
      let needsPermission = false;
      if (origins.length > 0 && ext?.permissions?.contains && ext?.permissions?.request) {
        try {
          needsPermission = !(await ext.permissions.contains({ origins }));
        } catch {}
      }

      if (needsPermission) {
        state.failedHostOrigins = origins;
        els.harvestPermText.textContent = `${failedUrls.length} image(s) need host access to download together.`;
        els.harvestPermBanner.hidden = false;
        setStatus('Grant host access to save all selected images', 'err');
        return;
      }

      if (files.length === 0) {
        setStatus('Could not download selected images', 'err');
        return;
      }
    }

    const pageUrl = state.activeTab?.url || '';
    const note = els.harvestNote.value.trim();
    const body = note && pageUrl ? `${note}\n${pageUrl}` : (note || pageUrl);

    if (!currentConnection(config)) return;
    setStatus(`Uploading ${files.length} image${files.length === 1 ? '' : 's'} to ${channelLabel(ch)}...`);
    const saved = await sendFromPopup(destination, { body, files });
    if (!currentConnection(config)) return;
    markHubReachable();
    const savedSlug = await syncRedirectedChannel(config, destination, saved, ch);
    if (!currentConnection(config)) return;
    const savedLabel = saved?.channel_slug ? `#${saved.channel_slug}` : channelLabel(savedSlug);
    if (!failedUrls.length && els.harvestNote.value.trim() === note) els.harvestNote.value = '';
    for (const { url } of selected) if (!failedUrls.includes(url)) state.selectedUrls.delete(url);
    syncTileSelection();
    syncHarvestChrome();

    if (failedUrls.length > 0) {
      setStatus(`Saved ${files.length} to ${savedLabel} (${failedUrls.length} blocked)`, 'ok');
    } else {
      setStatus(`Saved ${files.length} image${files.length === 1 ? '' : 's'} to ${savedLabel}`, 'ok');
    }
  } catch (err) {
    if (currentConnection(config)) {
      syncHubError(err);
      setStatus(err?.message || 'Upload failed', 'err');
    }
  } finally {
    state.uploadingHarvest = false;
    updateHarvestUploadButton();
  }
}

async function handleGrantAndRetry() {
  const origins = state.failedHostOrigins.length > 0 ? state.failedHostOrigins : ['<all_urls>'];
  // Call permissions.request synchronously in the click turn for Firefox user-gesture rules.
  const requestPromise = ext?.permissions?.request?.({ origins });
  if (!requestPromise) {
    setStatus('Permission API unavailable', 'err');
    return;
  }
  try {
    const granted = await requestPromise;
    if (granted) {
      els.harvestPermBanner.hidden = true;
      await handleUploadHarvest();
    } else {
      setStatus('Host permission declined', 'err');
    }
  } catch (err) {
    setStatus(err?.message || 'Permission request failed', 'err');
  }
}

async function handleStartSnap() {
  if (!state.activeTab?.id) return;
  const ch = activeChannel();
  if (!ch) return promptForChannel();
  els.btnStartSnap.disabled = true;
  setStatus('Launching element snap...');
  try {
    const res = await ext.runtime.sendMessage({
      type: 'wzyrm:begin-snap',
      tabId: state.activeTab.id,
      hubUrl: state.config.hubUrl,
      channel: selectedChannel()?.slug || null,
      channelId: selectedChannel()?.id,
      note: els.snapNote.value.trim()
    });
    if (res?.ok) {
      window.close();
      return;
    }
    setStatus(res?.error || 'Unable to start snap', 'err');
  } catch (err) {
    setStatus(err?.message || 'Unable to start snap', 'err');
  } finally {
    els.btnStartSnap.disabled = !state.activeTab?.id || isRestrictedTabUrl(state.activeTab.url);
  }
}

function tabItemKey(tab) {
  return tab.id != null ? String(tab.id) : tab.url;
}

function selectedWindowTabs() {
  return state.windowTabs.filter((tab) => !state.excludedTabKeys.has(tabItemKey(tab)));
}

function syncTabsChrome() {
  const total = state.windowTabs.length;
  const pinnedTotal = state.windowTabs.filter((t) => t.pinned).length;
  const selected = selectedWindowTabs();
  const keepPinned = els.tabsKeepPinned.checked;
  const { tabs: payloadTabs, tabIdsToClose, closeWindowCount } = buildTabDumpPayload(selected, {
    keepPinned,
    activeTabId: state.activeTab?.id ?? null,
    currentWindowId: state.currentWindowId
  });

  els.tabsTabCount.textContent = String(total);
  els.tabsTabCount.hidden = total === 0;

  const isAllScope = state.tabsScope === 'all' && state.hasMultipleWindows;
  const scopeLabel = isAllScope && state.windowCount > 1
    ? `${total} ${total === 1 ? 'tab' : 'tabs'} across ${state.windowCount} windows`
    : `${total} ${total === 1 ? 'tab' : 'tabs'} in this window`;
  const summaryParts = [scopeLabel];
  if (pinnedTotal > 0) summaryParts.push(`${pinnedTotal} pinned`);
  if (selected.length !== total) summaryParts.push(`${selected.length} selected`);
  els.tabsSummary.textContent = summaryParts.join(' · ');

  els.tabsPinnedCount.textContent = pinnedTotal > 0 ? `(${pinnedTotal})` : '';
  els.tabsPinnedCount.hidden = pinnedTotal === 0;

  els.btnTabsSelectAll.disabled = total === 0;
  els.btnTabsSelectAll.textContent = total > 0 && selected.length === total
    ? 'Clear all'
    : 'Select all';

  els.tabsEmpty.hidden = total > 0;
  if (total === 0) {
    els.tabsEmpty.textContent = state.hasMultipleWindows && state.tabsScope === 'current'
      ? 'No web tabs in this window — switch to All windows.'
      : 'No web tabs in this window to dump.';
  }
  els.btnDumpKeep.disabled = state.dumpingTabs || !activeChannel() || payloadTabs.length === 0;
  els.btnDumpClose.disabled = els.btnDumpKeep.disabled || tabIdsToClose.length === 0;
  els.btnDumpClose.title = payloadTabs.length > 0 && tabIdsToClose.length === 0
    ? 'All selected tabs are pinned — uncheck "Keep pinned tabs open" or use Dump (Keep Open)'
    : '';

  if (state.confirmingTabClose) {
    if (tabIdsToClose.length === 0) {
      state.confirmingTabClose = false;
      els.tabsConfirmBar.hidden = true;
    } else {
      const n = tabIdsToClose.length;
      const winClause = closeWindowCount > 1 ? ` across ${closeWindowCount} windows` : '';
      els.tabsConfirmText.textContent = `Close ${n} ${n === 1 ? 'tab' : 'tabs'}${winClause} after saving to ${channelLabel(activeChannel())}?`;
      els.tabsConfirmBar.hidden = false;
    }
  } else {
    els.tabsConfirmBar.hidden = true;
  }

  return { payloadTabs, tabIdsToClose, closeWindowCount };
}

function syncTabRowCheckboxes() {
  for (const row of els.tabsList.children) {
    if (!row.classList.contains('tab-row')) continue;
    const cb = row.querySelector('input[type="checkbox"]');
    if (cb) cb.checked = !state.excludedTabKeys.has(row.dataset.key);
  }
}

function renderTabsList() {
  els.tabsList.innerHTML = '';
  syncTabsChrome();
  if (state.windowTabs.length === 0) return;

  const showWindowHeaders = state.tabsScope === 'all' && state.windowCount > 1;
  const countsByWindow = new Map();
  if (showWindowHeaders) {
    for (const tab of state.windowTabs) {
      countsByWindow.set(tab.windowId, (countsByWindow.get(tab.windowId) || 0) + 1);
    }
  }

  const frag = document.createDocumentFragment();
  let lastWindowId = Symbol('none');
  let otherWindowIdx = countsByWindow.has(state.currentWindowId) ? 1 : 0;

  for (const tab of state.windowTabs) {
    if (showWindowHeaders && tab.windowId !== lastWindowId) {
      lastWindowId = tab.windowId;
      const header = document.createElement('div');
      header.className = 'tab-group-header';
      const isCurrent = state.currentWindowId != null && tab.windowId === state.currentWindowId;
      const winName = isCurrent ? 'This window' : `Window ${++otherWindowIdx}`;
      const count = countsByWindow.get(tab.windowId) || 0;
      header.textContent = `${winName} · ${count} ${count === 1 ? 'tab' : 'tabs'}`;
      frag.appendChild(header);
    }

    const key = tabItemKey(tab);
    const row = document.createElement('label');
    row.className = 'tab-row';
    row.dataset.key = key;
    row.title = tab.url;

    const cb = document.createElement('input');
    cb.type = 'checkbox';
    cb.checked = !state.excludedTabKeys.has(key);
    cb.addEventListener('change', () => {
      if (cb.checked) state.excludedTabKeys.delete(key);
      else state.excludedTabKeys.add(key);
      syncTabsChrome();
    });

    const info = document.createElement('div');
    info.className = 'tab-row-info';

    const titleEl = document.createElement('span');
    titleEl.className = 'tab-row-title';
    titleEl.textContent = tab.title || tab.domain || tab.url;

    const domainEl = document.createElement('span');
    domainEl.className = 'tab-row-domain mono';
    domainEl.textContent = tab.domain || tab.url;

    info.appendChild(titleEl);
    info.appendChild(domainEl);

    row.appendChild(cb);
    row.appendChild(info);

    if (tab.pinned) {
      const pinBadge = document.createElement('span');
      pinBadge.className = 'tab-pin-badge';
      pinBadge.textContent = 'Pinned';
      row.appendChild(pinBadge);
    }

    frag.appendChild(row);
  }
  els.tabsList.appendChild(frag);
}

function applyTabsScope(nextScope) {
  const scoped = scopeDumpableTabs(state.allWindowTabs, state.currentWindowId, nextScope);
  state.hasMultipleWindows = scoped.hasMultipleWindows;
  state.tabsScope = scoped.hasMultipleWindows && nextScope === 'all' ? 'all' : 'current';
  state.windowTabs = scoped.tabs;
  state.windowOrder = scoped.windowOrder;
  state.windowCount = scoped.windowCount;
  state.excludedTabKeys.clear();
  state.confirmingTabClose = false;
  els.tabsConfirmBar.hidden = true;

  els.tabsScopeBar.hidden = !scoped.hasMultipleWindows;
  if (scoped.hasMultipleWindows) {
    els.btnScopeCurrent.textContent = `This window (${scoped.currentCount})`;
    els.btnScopeAll.textContent = `All windows (${scoped.allCount})`;
    const isAll = state.tabsScope === 'all';
    els.btnScopeCurrent.classList.toggle('active', !isAll);
    els.btnScopeCurrent.setAttribute('aria-pressed', String(!isAll));
    els.btnScopeAll.classList.toggle('active', isAll);
    els.btnScopeAll.setAttribute('aria-pressed', String(isAll));
  }

  renderTabsList();
}

let resumeUrls = [];

async function refreshResume() {
  els.resumeRow.hidden = true;
  resumeUrls = [];
  if (!ext.windows?.create) return;
  const { config } = state;
  const { lastDump } = await ext.storage.local.get('lastDump').catch(() => ({}));
  if (lastDump?.hub !== config.hubUrl || !lastDump.id) return;
  const tabs = await fetchDumpTabs(config, lastDump.id).catch(() => []);
  if (config !== state.config) return;
  resumeUrls = missingUrls(tabs.map(tab => tab.metadata?.tab_url || tab.links?.[0]?.url || tab.body), []);
  if (!resumeUrls.length) return;
  const missing = missingUrls(resumeUrls, state.allWindowTabs);
  els.resumeSummary.textContent = `Last dump · ${resumeUrls.length - missing.length} already open`;
  els.resumeTabs.textContent = `Reopen missing (${missing.length})`;
  els.resumeTabs.disabled = !missing.length;
  els.resumeRow.hidden = false;
}

async function reopenMissing() {
  els.resumeTabs.disabled = true;
  try {
    const missing = missingUrls(resumeUrls, await ext.tabs.query({}));
    if (missing.length) await ext.windows.create({ url: missing });
    await loadWindowTabs();
  } catch {
    setStatus('Could not reopen tabs', 'err');
    els.resumeTabs.disabled = false;
  }
}

async function loadWindowTabs() {
  state.tabsScanned = true;
  els.tabsTitle.placeholder = defaultTabDumpTitle();

  try {
    const [rawAllTabs, rawCurrentTabs] = await Promise.all([
      ext.tabs.query({}),
      ext.tabs.query({ currentWindow: true })
    ]);
    state.currentWindowId = rawCurrentTabs?.[0]?.windowId ?? state.activeTab?.windowId ?? null;
    state.allWindowTabs = filterDumpableTabs(rawAllTabs, state.config.hubUrl);
    void refreshResume();
  } catch (err) {
    els.resumeRow.hidden = true;
    state.allWindowTabs = [];
    state.currentWindowId = null;
    els.tabsSummary.textContent = 'Unable to read window tabs';
    setStatus(err?.message || 'Unable to read tabs', 'err');
  }
  applyTabsScope(state.tabsScope);
}

async function handleDumpTabs({ closeAfter }) {
  if (state.dumpingTabs) return;
  const selected = selectedWindowTabs();
  const keepPinned = els.tabsKeepPinned.checked;
  const options = {
    keepPinned,
    activeTabId: state.activeTab?.id ?? null,
    currentWindowId: state.currentWindowId
  };
  const { tabs: payloadTabs } = buildTabDumpPayload(selected, options);
  if (payloadTabs.length === 0) return;

  if (!activeChannel()) return promptForChannel();
  const config = state.config;
  const draft = els.tabsTitle.value;
  const title = draft.trim() || defaultTabDumpTitle();
  state.dumpingTabs = true;
  state.confirmingTabClose = false;
  els.tabsConfirmBar.hidden = true;
  els.btnDumpKeep.disabled = true;
  els.btnDumpClose.disabled = true;
  setStatus(`Dumping ${payloadTabs.length} ${payloadTabs.length === 1 ? 'tab' : 'tabs'} to ${channelLabel(activeChannel())}...`);

  try {
    const target = selectedChannel() || await resolveDefaultChannel(config);
    if (!currentConnection(config)) return;
    const ch = target.slug;
    const res = await createTabDump(config, target.id || ch, {
      title,
      browser: detectBrowserName(),
      tabs: payloadTabs
    });
    if (!currentConnection(config)) return;
    markHubReachable();
    const savedCount = Number(res?.tab_count) || payloadTabs.length;
    clipSaved();
    const savedSlug = await syncRedirectedChannel(config, target, res?.item, ch);
    if (!currentConnection(config)) return;
    if (res?.item?.id) {
      await ext.storage.local.set({ lastDump: { hub: config.hubUrl, id: res.item.id } }).catch(() => {});
      if (!currentConnection(config)) return;
      if (!closeAfter) void refreshResume();
    }

    if (closeAfter && res?.tab_count !== payloadTabs.length) {
      setStatus('The hub did not confirm every tab. All tabs were left open.', 'warn');
      return;
    }
    if (closeAfter) {
      // Tab IDs survive navigation while the dump is being saved.
      const recheck = async () => buildTabDumpPayload(selected, { ...options, liveTabs: await ext.tabs.query({}) });
      const { tabIdsToClose, closeWindowCount } = await recheck();
      if (!currentConnection(config)) return;
      let closedCount = tabIdsToClose.length;
      try {
        if (closedCount) await ext.tabs.remove(tabIdsToClose);
      } catch {
        const remaining = new Set((await recheck()).tabIdsToClose);
        if (!currentConnection(config)) return;
        const settled = await Promise.allSettled(tabIdsToClose.filter(id => remaining.has(id)).map(id => ext.tabs.remove(id)));
        closedCount = settled.filter((r) => r.status === 'fulfilled').length;
      }
      if (!currentConnection(config)) return;
      if (els.tabsTitle.value === draft) els.tabsTitle.value = '';
      const winSuffix = closeWindowCount > 1 ? ` across ${closeWindowCount} windows` : '';
      setStatus(`Dumped ${savedCount} tabs & closed ${closedCount}${winSuffix} to #${savedSlug}`, 'ok');
      await loadWindowTabs();
    } else {
      if (els.tabsTitle.value === draft) els.tabsTitle.value = '';
      setStatus(`Dumped ${savedCount} ${savedCount === 1 ? 'tab' : 'tabs'} to #${savedSlug}`, 'ok');
    }
  } catch (err) {
    if (!currentConnection(config)) return;
    syncHubError(err);
    setStatus(err?.message || 'Tab dump failed', 'err');
  } finally {
    state.dumpingTabs = false;
    syncTabsChrome();
  }
}

async function handleSaveSettings() {
  let normalizedUrl;
  try {
    normalizedUrl = normalizeHubUrl(els.inputHubUrl.value);
  } catch (err) {
    setStatus(err.message, 'err');
    return;
  }

  state.config = await saveConfig({
    hubUrl: normalizedUrl,
    apiToken: els.inputApiToken.value.trim()
  });
  toggleSettings(false);
  await refreshConnection();
  if (state.tabsScanned) await loadWindowTabs();
}

async function handleResetSettings() {
  state.config = await saveConfig({
    hubUrl: DEFAULT_HUB_URL,
    apiToken: '',
    lastChannel: DEFAULT_CHANNEL
  });
  els.inputHubUrl.value = state.config.hubUrl;
  els.inputApiToken.value = '';
  await refreshConnection();
  if (state.tabsScanned) await loadWindowTabs();
}

function bindEvents() {
  els.retryClips.addEventListener('click', () => void retryUnsent());
  els.resumeTabs.addEventListener('click', () => void reopenMissing());
  els.btnSettings.addEventListener('click', () => toggleSettings());
  els.btnOpenSettingsInline.addEventListener('click', () => toggleSettings(true));
  els.btnSaveSettings.addEventListener('click', () => void handleSaveSettings());
  els.btnResetSettings.addEventListener('click', () => void handleResetSettings());

  els.btnToggleToken.addEventListener('click', () => {
    els.inputApiToken.type = els.inputApiToken.type === 'password' ? 'text' : 'password';
  });

  els.inputHubUrl.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') void handleSaveSettings();
  });
  els.inputApiToken.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') void handleSaveSettings();
  });

  els.channelSelect.addEventListener('change', async () => {
    const ch = selectedChannel();
    if (isPermanentChannel(ch)) state.config = await saveConfig({ lastChannel: ch.slug, lastChannelId: ch.id });
    updateChannelCtas();
  });

  els.btnRefreshChannels.addEventListener('click', () => void refreshConnection());

  for (const tabBtn of els.modeTabs) {
    tabBtn.addEventListener('click', () => setMode(tabBtn.dataset.mode));
  }

  els.btnSavePage.addEventListener('click', () => void handleSavePage());
  els.pageNote.addEventListener('keydown', (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      void handleSavePage();
    }
  });

  for (const pill of els.dimPills) {
    pill.addEventListener('click', () => {
      state.minDim = Number(pill.dataset.minDim) || 0;
      for (const b of els.dimPills) {
        b.classList.toggle('active', b === pill);
      }
      renderHarvestGrid();
    });
  }

  els.harvestFormat.addEventListener('change', () => {
    state.formatFilter = els.harvestFormat.value;
    renderHarvestGrid();
  });

  els.btnRescan.addEventListener('click', () => void scanPageImages());

  els.btnSelectAll.addEventListener('click', () => {
    const visible = filteredHarvestImages();
    if (visible.length === 0) return;
    if (state.selectedUrls.size === visible.length) {
      state.selectedUrls.clear();
    } else {
      for (const item of visible) state.selectedUrls.add(item.url);
    }
    syncTileSelection();
    syncHarvestChrome();
  });

  els.btnUploadHarvest.addEventListener('click', () => void handleUploadHarvest());
  els.btnGrantRetry.addEventListener('click', () => void handleGrantAndRetry());
  els.btnStartSnap.addEventListener('click', () => void handleStartSnap());

  els.btnRefreshTabs.addEventListener('click', () => void loadWindowTabs());
  els.btnScopeCurrent.addEventListener('click', () => applyTabsScope('current'));
  els.btnScopeAll.addEventListener('click', () => applyTabsScope('all'));
  els.tabsKeepPinned.addEventListener('change', () => syncTabsChrome());
  els.btnTabsSelectAll.addEventListener('click', () => {
    if (state.windowTabs.length === 0) return;
    if (selectedWindowTabs().length === state.windowTabs.length) {
      for (const tab of state.windowTabs) state.excludedTabKeys.add(tabItemKey(tab));
    } else {
      state.excludedTabKeys.clear();
    }
    syncTabRowCheckboxes();
    syncTabsChrome();
  });
  els.btnDumpKeep.addEventListener('click', () => void handleDumpTabs({ closeAfter: false }));
  els.btnDumpClose.addEventListener('click', () => {
    state.confirmingTabClose = true;
    syncTabsChrome();
    els.btnTabsConfirmClose.focus();
  });
  els.btnTabsCancelClose.addEventListener('click', () => {
    state.confirmingTabClose = false;
    syncTabsChrome();
  });
  els.btnTabsConfirmClose.addEventListener('click', () => void handleDumpTabs({ closeAfter: true }));
}

async function init() {
  const isMac = /mac/i.test(navigator.platform || navigator.userAgent || '');
  els.pageShortcutHint.textContent = isMac ? 'Cmd+Enter' : 'Ctrl+Enter';

  bindEvents();
  state.config = await loadConfig();
  updateConnectionHeader('');
  await Promise.all([loadActiveTab(), refreshConnection()]);
  els.pageNote.focus();
}

void init();
