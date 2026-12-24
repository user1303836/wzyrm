import { loadConfig, lookupLink, pageLookupUrl } from './api.js';

export function savedMatchLabel(match) {
  return match?.readable_copy === true ? 'Readable copy saved' : 'Link saved';
}

export function savedPageStatus(data) {
  if (!data || data.saved !== true) return 'unsaved';
  const readable = data.readable_copy === true || Boolean(data.matches?.some(match => match?.readable_copy === true));
  return readable ? 'readable' : 'link';
}

const BADGE_READABLE_COLOR = '#2b4bf2';
const BADGE_LINK_ONLY_COLOR = '#64748b';

export function createPageBadges(ext) {
  const pending = new Map();
  const cache = new Map();
  let cacheConfig;
  const timers = new Map();

  function forget(id) {
    pending.delete(id);
    clearTimeout(timers.get(id));
    timers.delete(id);
  }

  function paint(id, text, color = BADGE_READABLE_COLOR, title) {
    if (id == null) return;
    // Closing or replacing a tab invalidates its badge handle.
    const ops = [
      ext.action.setBadgeBackgroundColor({ tabId: id, color }),
      ext.action.setBadgeTextColor?.({ tabId: id, color: '#ffffff' }),
      ext.action.setBadgeText({ tabId: id, text })
    ];
    if (title !== undefined && ext.action.setTitle) {
      ops.push(ext.action.setTitle({ tabId: id, title }));
    }
    void Promise.all(ops).catch(() => {});
  }

  async function refresh(id, tab) {
    forget(id);
    const request = {};
    pending.set(id, request);
    try {
      const [current, config] = await Promise.all([tab || ext.tabs.get(id), loadConfig()]);
      if (pending.get(id) !== request) return;
      if (cacheConfig?.hubUrl !== config.hubUrl || cacheConfig?.apiToken !== config.apiToken) {
        cache.clear();
        cacheConfig = config;
      }
      const url = current.active && !current.incognito && config.configured && pageLookupUrl(current.url, config.hubUrl);
      if (!url) return paint(id, '', BADGE_READABLE_COLOR, '');
      let entry = cache.get(url);
      if (!entry || entry.expires <= Date.now()) {
        const status = lookupLink(config, url).then(savedPageStatus);
        entry = { status, expires: Date.now() + 30000 };
        cache.set(url, entry);
        if (cache.size > 64) cache.delete(cache.keys().next().value);
        status.catch(() => { if (cache.get(url) === entry) cache.delete(url); });
      }
      const status = await entry.status;
      if (pending.get(id) !== request) return;
      if (status === 'readable') paint(id, '1', BADGE_READABLE_COLOR, 'Readable copy saved');
      else if (status === 'link') paint(id, '1', BADGE_LINK_ONLY_COLOR, 'Link saved');
      else paint(id, '', BADGE_READABLE_COLOR, '');
    } catch {
      if (pending.get(id) === request) paint(id, '', BADGE_READABLE_COLOR, '');
    } finally {
      if (pending.get(id) === request) pending.delete(id);
    }
  }

  async function invalidate(except) {
    cache.clear();
    cacheConfig = undefined;
    pending.clear();
    const tabs = await ext.tabs.query({ active: true }).catch(() => []);
    await Promise.all(tabs.filter(tab => tab.id !== except).map(tab => refresh(tab.id)));
  }

  function feedback(id, text, color) {
    if (id == null) return;
    forget(id);
    paint(id, text, color);
    if (text === 'OK') {
      void invalidate(id);
      timers.set(id, setTimeout(() => void refresh(id), 2000));
    }
  }

  ext.tabs.onActivated.addListener(({ tabId }) => void refresh(tabId));
  ext.tabs.onUpdated.addListener((id, change, tab) => {
    if (change.url || change.status === 'loading') {
      forget(id);
      paint(id, '');
    }
    if (tab.active && (change.status === 'complete' || (change.url && tab.status === 'complete'))) {
      void refresh(id, tab);
    }
  });
  ext.tabs.onRemoved.addListener(forget);
  ext.storage.onChanged.addListener(changes => {
    if (changes.hubUrl || changes.apiToken) void invalidate();
  });
  return { feedback, invalidate };
}

export function renderSavedPage(card, config, matches, now = Date.now()) {
  card.hidden = true;
  const next = card.querySelector('.saved-next');
  next.onclick = null;
  if (!matches?.length) return;
  next.hidden = matches.length < 2;

  function show(index) {
    const match = matches[index];
    if (!match?.channel_slug || !match.item_id) return;
    if (!next.hidden) {
      const position = `${index + 1} of ${matches.length}`;
      next.querySelector('span').textContent = position;
      next.setAttribute('aria-label', `Save ${position}. Show next save`);
      next.onclick = () => show((index + 1) % matches.length);
    }
    showSavedMatch(card, config, match, now);
  }
  show(0);
}

function showSavedMatch(card, config, match, now) {
  const label = savedMatchLabel(match);
  const heading = card.querySelector('strong');
  if (heading) heading.textContent = label;
  card.setAttribute?.('aria-label', label);
  const date = new Date(match.created_at);
  const age = Math.max(0, (now - date.getTime()) / 1000);
  const time = card.querySelector('time');
  time.dateTime = match.created_at;
  time.title = date.toLocaleString();
  time.textContent = age < 60 ? 'Just now' : age < 3600 ? `${Math.floor(age / 60)} min ago`
    : age < 86400 ? `${Math.floor(age / 3600)} hr ago`
    : age < 172800 ? '1 day ago' : `${Math.floor(age / 86400)} days ago`;

  const channel = card.querySelector('.saved-channel');
  channel.textContent = `#${match.channel_slug}`;
  channel.title = match.channel_name || '';
  const tags = card.querySelector('.saved-tags');
  tags.textContent = (match.tags || []).map(tag => `#${tag}`).join(' ');
  tags.title = tags.textContent;
  const lines = (match.body || '').split(/\r?\n/);
  const pageLine = lines.findIndex(line => line.trim() === match.url);
  // Page clips have an optional title, the URL, then a blank line and notes.
  if (pageLine === 1 && (lines[0] === match.title || lines[2] === '')) lines.shift();
  const note = card.querySelector('.saved-note');
  note.scrollTop = 0;
  note.textContent = lines.filter(line => line.trim() !== match.url).join('\n').trim();
  card.querySelector('a').href = `${config.hubUrl}/#channel/${encodeURIComponent(match.channel_slug)}/item/${encodeURIComponent(match.item_id)}`;
  card.hidden = false;
}
