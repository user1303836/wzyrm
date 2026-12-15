import { fetchTabDump } from './api';
import { loadingAction, type ContextMenuAction } from './contextMenu';
import { detectOpenTabs, isTauri, openUrlsInNewBrowserWindow } from './native';
import { tabSession } from './tabResume';

export function openedTabsNotice(opened: number, requested: number) {
  if (!isTauri() && opened < Math.min(requested, 200)) {
    return `Opened ${opened} of ${requested} tabs. Allow pop-ups for this hub to open the rest.`;
  }
  const count = opened === requested ? String(opened) : `${opened} of ${requested}`;
  return `Opened ${count} ${requested === 1 ? 'tab' : 'tabs'}${isTauri() ? ' in a new browser window' : ''}`;
}

async function readSession(itemId: string, compare: boolean) {
  const [detail, open] = await Promise.all([fetchTabDump(itemId), compare ? detectOpenTabs() : null]);
  return open || !compare ? tabSession(detail.tabs, open) : null;
}

export async function openDumpInWindow(itemId: string, missingOnly: boolean, notify?: (message: string) => void) {
  try {
    const session = await readSession(itemId, missingOnly);
    if (!session) return notify?.('Could not check open tabs. Use Open all to continue.');
    const urls = missingOnly ? session.missing : session.urls;
    if (!urls.length) return notify?.(missingOnly ? 'All tabs are already open' : 'No remaining tabs to open');
    const opened = await openUrlsInNewBrowserWindow(urls);
    notify?.(openedTabsNotice(opened, urls.length));
  } catch (err) {
    notify?.(err instanceof Error ? err.message : 'Failed to open tabs');
  }
}

export function tabDumpActions(itemId: string, notify: (message: string) => void): ContextMenuAction[] {
  const actions: ContextMenuAction[] = [{
    kind: 'action', id: 'open-dump-win', label: 'Open all', icon: 'external-link',
    onSelect: () => openDumpInWindow(itemId, false, notify)
  }];
  if (isTauri()) {
    actions.push(loadingAction('tab-status', 'Checking open tabs…', async () => {
      const session = await readSession(itemId, true);
      if (!session?.urls.length) return [];
      const count = session.missing.length;
      return [{
        kind: 'action', id: 'reopen-missing', label: `Reopen missing (${count})`, icon: 'browser-tabs',
        hint: `${session.alreadyOpen} already open`, disabled: !count,
        onSelect: () => openDumpInWindow(itemId, true, notify)
      }];
    }));
  }
  return actions;
}
