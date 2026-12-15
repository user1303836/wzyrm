import {
  buildPageBody,
  dataUrlToBlob,
  inferImageFilename,
  isRestrictedTabUrl,
  loadConfig,
  makeSnapFilename
} from './lib/api.js';
import { createPageBadges } from './lib/saved.js';
import { saveClip } from './lib/recovery.js';

const ext = globalThis.chrome ?? globalThis.browser;

const MENU_ITEMS = [
  { id: 'wzyrm-save-page', title: 'Save page to wzyrm', contexts: ['page'] },
  { id: 'wzyrm-save-link', title: 'Save link to wzyrm', contexts: ['link'] },
  { id: 'wzyrm-save-image', title: 'Save image to wzyrm', contexts: ['image'] },
  { id: 'wzyrm-save-selection', title: 'Save selection to wzyrm', contexts: ['selection'] }
];

const badges = createPageBadges(ext);

function registerContextMenus() {
  if (!ext?.contextMenus) return;
  ext.contextMenus.removeAll(() => {
    for (const item of MENU_ITEMS) {
      ext.contextMenus.create(item, () => {
        void ext.runtime?.lastError;
      });
    }
  });
}

ext.runtime.onInstalled.addListener(() => {
  registerContextMenus();
});

if (ext.runtime.onStartup) {
  ext.runtime.onStartup.addListener(() => {
    registerContextMenus();
  });
}

async function fetchInTabImage(tabId, imageUrl) {
  const results = await ext.scripting.executeScript({
    target: { tabId },
    args: [imageUrl],
    func: async (url) => {
      try {
        const res = await fetch(url, { credentials: 'include' });
        if (!res.ok) return null;
        const blob = await res.blob();
        const dataUrl = await new Promise((resolve, reject) => {
          const reader = new FileReader();
          reader.onload = () => resolve(reader.result);
          reader.onerror = () => reject(new Error('read failed'));
          reader.readAsDataURL(blob);
        });
        return { dataUrl, type: blob.type || '' };
      } catch {
        return null;
      }
    }
  });
  const payload = results?.[0]?.result;
  if (!payload?.dataUrl) return null;
  return dataUrlToBlob(payload.dataUrl);
}

async function fetchImageBlob(imageUrl, tabId) {
  if (!imageUrl) return null;
  if (/^data:/i.test(imageUrl)) {
    try {
      const blob = dataUrlToBlob(imageUrl);
      return blob.size > 0 ? blob : null;
    } catch {
      return null;
    }
  }
  try {
    const res = await fetch(imageUrl);
    if (res.ok) {
      const blob = await res.blob();
      if (blob.size > 0) return blob;
    }
  } catch {}

  if (tabId != null) {
    try {
      const blob = await fetchInTabImage(tabId, imageUrl);
      if (blob && blob.size > 0) return blob;
    } catch {}
  }
  return null;
}

async function handleContextMenuClick(info, tab) {
  const config = await loadConfig();
  const pageUrl = info.pageUrl || tab?.url || '';
  const pageTitle = tab?.title || '';
  badges.feedback(tab?.id, '...', '#52525b');

  try {
    if (info.menuItemId === 'wzyrm-save-page') {
      const body = buildPageBody({ title: pageTitle, url: pageUrl, note: '' });
      await saveClip(config, null, { body });
    } else if (info.menuItemId === 'wzyrm-save-link') {
      const lines = [info.linkUrl];
      if (pageUrl && pageUrl !== info.linkUrl) {
        lines.push(`From: ${pageUrl}`);
      }
      await saveClip(config, null, { body: lines.join('\n') });
    } else if (info.menuItemId === 'wzyrm-save-selection') {
      const snippet = String(info.selectionText || '').trim();
      const body = pageUrl ? `${snippet}\n\n${pageUrl}` : snippet;
      await saveClip(config, null, { body });
    } else if (info.menuItemId === 'wzyrm-save-image') {
      const srcUrl = info.srcUrl || '';
      const blob = await fetchImageBlob(srcUrl, tab?.id);
      if (blob) {
        const filename = inferImageFilename(srcUrl, blob.type, 0);
        await saveClip(config, null, {
          body: pageUrl,
          files: [{ blob, filename }]
        });
      } else {
        const body = pageUrl && pageUrl !== srcUrl ? `${srcUrl}\n${pageUrl}` : srcUrl;
        await saveClip(config, null, { body });
      }
    }
    badges.feedback(tab?.id, 'OK', '#16a34a');
  } catch {
    badges.feedback(tab?.id, 'ERR', '#dc2626');
  }
}

ext.contextMenus.onClicked.addListener((info, tab) => {
  void handleContextMenuClick(info, tab);
});

function computeCaptureScale(bitmapSize, viewportSize, clientSize, dpr) {
  const safeDpr = Number(dpr) > 0 ? Number(dpr) : 1;
  if (viewportSize > 0 && Math.abs(bitmapSize - viewportSize * safeDpr) <= 2) {
    return safeDpr;
  }
  if (clientSize > 0 && Math.abs(bitmapSize - clientSize * safeDpr) <= 2) {
    return safeDpr;
  }
  if (clientSize > 0) return bitmapSize / clientSize;
  if (viewportSize > 0) return bitmapSize / viewportSize;
  return safeDpr;
}

async function cropCapturedPng(dataUrl, rect, dpr, viewport, clientViewport) {
  const rawBlob = dataUrlToBlob(dataUrl);
  const bitmap = await createImageBitmap(rawBlob);
  try {
    const scaleX = computeCaptureScale(bitmap.width, viewport?.width || 0, clientViewport?.width || 0, dpr);
    const scaleY = computeCaptureScale(bitmap.height, viewport?.height || 0, clientViewport?.height || 0, dpr);

    const sx = Math.max(0, Math.min(bitmap.width - 1, Math.round(rect.x * scaleX)));
    const sy = Math.max(0, Math.min(bitmap.height - 1, Math.round(rect.y * scaleY)));
    const sw = Math.max(1, Math.min(bitmap.width - sx, Math.round(rect.width * scaleX)));
    const sh = Math.max(1, Math.min(bitmap.height - sy, Math.round(rect.height * scaleY)));

    const canvas = new OffscreenCanvas(sw, sh);
    const ctx = canvas.getContext('2d');
    ctx.drawImage(bitmap, sx, sy, sw, sh, 0, 0, sw, sh);
    return await canvas.convertToBlob({ type: 'image/png' });
  } finally {
    bitmap.close();
  }
}

async function handleBeginSnap(msg) {
  const tabId = msg.tabId;
  if (tabId == null) {
    return { ok: false, error: 'No active tab found' };
  }
  const tab = await ext.tabs.get(tabId);
  if (isRestrictedTabUrl(tab?.url)) {
    return { ok: false, error: 'Cannot snap browser system pages' };
  }

  await ext.scripting.executeScript({
    target: { tabId },
    args: [{ hubUrl: msg.hubUrl, channel: msg.channel ?? null, channelId: msg.channelId, note: msg.note || '' }],
    func: (cfg) => {
      window.__wzyrmSnapConfig = cfg;
    }
  });
  await ext.scripting.executeScript({
    target: { tabId },
    files: ['content/snap.js']
  });
  return { ok: true };
}

async function handleSnapCapture(msg, sender) {
  const windowId = sender?.tab?.windowId;
  if (windowId == null) {
    return { ok: false, error: 'Tab window unavailable' };
  }

  badges.feedback(sender.tab.id, '...', '#52525b');
  try {
    const config = await loadConfig();
    if (msg.hubUrl && msg.hubUrl !== config.hubUrl) throw new Error('Hub changed. Start Snap again.');
    // captureVisibleTab targets a window, even if the initiating tab is now hidden.
    async function checkVisiblePage() {
      const tab = await ext.tabs.get(sender.tab.id);
      const url = msg.pageUrl || sender.tab.url;
      if (!tab.active || tab.windowId !== windowId || tab.url !== url || (tab.pendingUrl && tab.pendingUrl !== url)) {
        throw new Error('The visible page changed. Return to the original tab and try again.');
      }
    }
    await checkVisiblePage();
    const screenshotUrl = await ext.tabs.captureVisibleTab(windowId, { format: 'png' });
    await checkVisiblePage();
    const croppedBlob = await cropCapturedPng(
      screenshotUrl,
      msg.rect,
      msg.dpr,
      msg.viewport,
      msg.clientViewport
    );
    const channel = msg.channel ?? null;
    const filename = makeSnapFilename(msg.pageUrl || sender?.tab?.url || '', msg.elementHint || '');
    const cleanNote = String(msg.note || '').trim();
    const sourceUrl = String(msg.pageUrl || sender?.tab?.url || '').trim();
    const body = cleanNote && sourceUrl
      ? `${cleanNote}\n${sourceUrl}`
      : (cleanNote || sourceUrl);

    const item = await saveClip(config, channel, {
      channelId: msg.channelId,
      body,
      files: [{ blob: croppedBlob, filename }]
    });
    badges.feedback(sender.tab.id, 'OK', '#16a34a');
    return { ok: true, channel: item.channel_slug || channel, item };
  } catch (err) {
    badges.feedback(sender.tab.id, 'ERR', '#dc2626');
    return { ok: false, error: err?.message || 'Snap upload failed' };
  }
}

// Return true synchronously so Chrome MV3 keeps the response channel open across awaits.
ext.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  if (!msg || typeof msg.type !== 'string') return false;

  if (msg.type === 'wzyrm:clip-saved') {
    badges.invalidate().then(() => sendResponse({ ok: true }));
    return true;
  }

  if (msg.type === 'wzyrm:begin-snap') {
    handleBeginSnap(msg)
      .then(sendResponse)
      .catch((err) => sendResponse({ ok: false, error: err?.message || 'Unable to start snap' }));
    return true;
  }

  if (msg.type === 'wzyrm:snap-capture') {
    handleSnapCapture(msg, sender)
      .then(sendResponse)
      .catch((err) => sendResponse({ ok: false, error: err?.message || 'Snap failed' }));
    return true;
  }

  return false;
});
