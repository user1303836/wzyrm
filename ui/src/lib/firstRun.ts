import type { Attachment, Item } from './types';

export const firstRunKey = 'wzyrm_first_run_v1';
const captureWindowKey = 'wzyrm_first_quick_capture_client';

type Result = { item: Item; attachment?: Attachment };
type Step = 'captured' | 'shown' | 'done';

export function createFirstRun(storage?: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>) {
  let progress: Step | undefined;
  function read() {
    if (progress === 'done') return progress;
    try {
      const stored = (storage ?? localStorage).getItem(firstRunKey);
      if (stored === 'done' || stored === 'shown' || (stored === 'captured' && !progress)) progress = stored;
    } catch {}
    return progress;
  }
  function save(step: Step) {
    progress = step;
    try {
      const device = storage ?? localStorage;
      device.setItem(firstRunKey, step);
      device.removeItem(captureWindowKey);
    } catch {}
  }

  return {
    // The hub echoes the submitting window's client ID. Two devices can share a display name.
    identifyQuickCapture(clientId: string) {
      if (read()) return;
      try { (storage ?? localStorage).setItem(captureWindowKey, clientId); } catch {}
    },
    fromQuickCapture(clientId?: string) {
      try { return !!clientId && (storage ?? localStorage).getItem(captureWindowKey) === clientId; }
      catch { return false; }
    },
    capture(empty: boolean, item: Pick<Item, 'id' | '_queued'>) {
      if (!item.id || item._queued || read()) return false;
      save('captured');
      return empty;
    },
    reuse(results: Result[]) {
      const step = read();
      if (step === 'shown' || step === 'done') return false;
      if (!results.some(({ item, attachment }) =>
        item.id && !item._queued && !item.deleted_at && !attachment?.source_offline &&
        (attachment || item.body?.trim() || item.links?.length))) return false;
      save('shown');
      return true;
    },
    finish() { if (progress !== 'done') save('done'); },
    finished: () => read() === 'done'
  };
}

export const firstRun = createFirstRun();

export function welcomeTitle(localDesktop: boolean, platform: string) {
  if (!localDesktop) return 'Your library is ready.';
  const host = /mac/i.test(platform) ? 'Mac' : /win/i.test(platform) ? 'PC' : 'computer';
  return `Your library is ready on this ${host}.`;
}

export interface ShortcutStatus {
  shortcut: string;
  registered: boolean;
}

export function globalFindKeys(status: ShortcutStatus | null, mac: boolean) {
  if (status?.registered !== true || !status.shortcut?.trim()) return '';
  return status.shortcut.split('+').map(part => {
    const key = part.trim();
    switch (key.toLowerCase()) {
      case 'commandorcontrol': case 'cmdorctrl': return mac ? '⌘' : 'Ctrl';
      case 'command': case 'cmd': case 'meta': case 'super': return mac ? '⌘' : 'Super';
      case 'control': case 'ctrl': return 'Ctrl';
      case 'option': case 'alt': return mac ? 'Option' : 'Alt';
      case 'shift': return 'Shift';
      default: return key.length === 1 ? key.toUpperCase() : key;
    }
  }).join(mac ? ' ' : '+');
}
