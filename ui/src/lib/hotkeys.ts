import type { Item } from './types';

export type HotkeyActionId =
  | 'history_back'
  | 'history_forward'
  | 'quick_find'
  | 'channel_find'
  | 'toggle_view'
  | 'toggle_pinned'
  | 'toggle_sidebar'
  | 'toggle_quiet'
  | 'focus_composer'
  | 'add_to_shelf'
  | 'quick_capture_channel'
  | 'open_settings'
  | 'open_hotkeys'
  | 'escape';

export interface HotkeyActionDef {
  id: HotkeyActionId;
  label: string;
  description: string;
  category: 'Navigation' | 'Workspace' | 'General';
  defaultCombo: string;
  allowInInput?: boolean;
}

export const isMacPlatform =
  typeof navigator !== 'undefined' && /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent || '');

const backCombo = isMacPlatform ? 'Mod+[' : 'Alt+ArrowLeft';
const forwardCombo = isMacPlatform ? 'Mod+]' : 'Alt+ArrowRight';

export const HOTKEY_DEFS: HotkeyActionDef[] = [
  {
    id: 'history_back',
    label: 'Back',
    description: 'Return to the previous view or search',
    category: 'Navigation',
    defaultCombo: backCombo
  },
  {
    id: 'history_forward',
    label: 'Forward',
    description: 'Reopen the next view or search',
    category: 'Navigation',
    defaultCombo: forwardCombo
  },
  {
    id: 'quick_find',
    label: 'Quick Find (All Channels)',
    description: 'Search notes, filenames, links, and tags everywhere',
    category: 'Navigation',
    defaultCombo: 'Mod+K',
    allowInInput: true
  },
  {
    id: 'channel_find',
    label: 'Find in Current Channel',
    description: 'Open Quick Find pre-scoped to the active channel',
    category: 'Navigation',
    defaultCombo: 'Mod+F',
    allowInInput: true
  },
  {
    id: 'toggle_view',
    label: 'Switch view',
    description: 'Cycle through Stream, Grid, Semantic and List where available',
    category: 'Workspace',
    defaultCombo: 'Mod+Shift+G',
    allowInInput: true
  },
  {
    id: 'toggle_pinned',
    label: 'Toggle Pinned Drawer',
    description: 'Open or close pinned items for the current channel',
    category: 'Workspace',
    defaultCombo: 'Mod+Shift+P',
    allowInInput: true
  },
  {
    id: 'toggle_sidebar',
    label: 'Toggle Sidebar',
    description: 'Show or collapse the channel sidebar rail',
    category: 'Workspace',
    defaultCombo: 'Mod+\\',
    allowInInput: true
  },
  {
    id: 'toggle_quiet',
    label: 'Quiet Mode',
    description: 'Hide or restore the workspace controls',
    category: 'Workspace',
    defaultCombo: 'Mod+Shift+.',
    allowInInput: true
  },
  {
    id: 'focus_composer',
    label: 'Focus Composer',
    description: 'Jump directly to the drop bar to type or paste',
    category: 'Workspace',
    defaultCombo: '/',
    allowInInput: false
  },
  {
    id: 'add_to_shelf',
    label: 'Keep on Shelf',
    description: 'Collect selected files, the focused post or the open preview',
    category: 'Workspace',
    defaultCombo: 'Shift+S'
  },
  {
    id: 'quick_capture_channel',
    label: 'Quick Capture Channel',
    description: 'Open fuzzy channel switcher inside the Quick Capture window',
    category: 'Workspace',
    defaultCombo: 'Mod+J',
    allowInInput: true
  },
  {
    id: 'open_settings',
    label: 'Open Settings',
    description: 'Open appearance, connection, hotkeys, and API token settings',
    category: 'General',
    defaultCombo: 'Mod+,',
    allowInInput: true
  },
  {
    id: 'open_hotkeys',
    label: 'Keyboard Shortcuts',
    description: 'Open the customizable keyboard shortcuts panel',
    category: 'General',
    defaultCombo: 'Shift+?',
    allowInInput: false
  },
  {
    id: 'escape',
    label: 'Clear Selection / Close Panel',
    description: 'Dismiss active modal, drawer, or clear selected files',
    category: 'General',
    defaultCombo: 'Escape',
    allowInInput: true
  }
];

export type HotkeyMap = Record<HotkeyActionId, string>;

const STORAGE_KEY = 'wzyrm_hotkeys_v1';

export function defaultHotkeyMap(): HotkeyMap {
  const out = {} as HotkeyMap;
  for (const def of HOTKEY_DEFS) {
    out[def.id] = def.defaultCombo;
  }
  return out;
}

export function loadSavedHotkeys(): HotkeyMap {
  const base = defaultHotkeyMap();
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return base;
    const parsed = JSON.parse(raw) as Partial<Record<HotkeyActionId, string>>;
    return mergeHotkeys(parsed);
  } catch {
    return base;
  }
}

export function mergeHotkeys(override?: Partial<Record<string, unknown>> | null): HotkeyMap {
  const out = defaultHotkeyMap();
  if (!override || typeof override !== 'object') return out;
  for (const def of HOTKEY_DEFS) {
    const val = override[def.id];
    if (typeof val === 'string' && (val === '' || val.trim().length > 0)) {
      out[def.id] = normalizeComboString(val);
    }
  }
  return out;
}

export function createHotkeySync(initial: HotkeyMap, publish: (map: HotkeyMap, failed?: boolean) => void) {
  let confirmed = initial;
  let pending = 0;
  let revision = 0;
  let session = 0;
  let tail = Promise.resolve();
  return {
    get revision() { return revision; },
    receive(map: HotkeyMap, since = revision) {
      if (pending || since !== revision) return;
      confirmed = map;
      publish(map);
    },
    save(map: HotkeyMap, write: (map: HotkeyMap) => Promise<unknown>) {
      const current = session;
      revision++;
      pending++;
      publish(map);
      tail = tail.then(async () => {
        if (current !== session) return;
        try {
          await write(map);
          if (current === session) confirmed = map;
        } catch {
          if (current === session && pending === 1) publish(confirmed, true);
        } finally {
          if (current === session) {
            pending--;
            revision++;
          }
        }
      });
      return tail;
    },
    reset() {
      session++;
      revision++;
      pending = 0;
      tail = Promise.resolve();
      publish(confirmed);
    }
  };
}

export function saveHotkeysLocal(map: HotkeyMap): void {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(map));
  } catch {}
}

function canonicalKeyName(key: string): string {
  if (key === ' ') return 'Space';
  if (key === '+') return 'Plus';
  if (key === 'Esc') return 'Escape';
  if (key.length === 1) {
    return key.length === 1 && /[a-z]/i.test(key) ? key.toUpperCase() : key;
  }
  return key;
}

export function normalizeComboString(raw: string): string {
  const parts = raw.trim().replace(/(^|\+)\+$/, '$1Plus')
    .split('+')
    .map((p) => p.trim())
    .filter(Boolean);
  let hasMod = false;
  let hasAlt = false;
  let hasShift = false;
  let mainKey = '';

  for (const p of parts) {
    const low = p.toLowerCase();
    if (low === 'mod' || low === 'cmd' || low === 'meta' || low === 'ctrl' || low === 'control') {
      hasMod = true;
    } else if (low === 'alt' || low === 'option') {
      hasAlt = true;
    } else if (low === 'shift') {
      hasShift = true;
    } else {
      mainKey = canonicalKeyName(p);
    }
  }

  const out: string[] = [];
  if (hasMod) out.push('Mod');
  if (hasAlt) out.push('Alt');
  if (hasShift) out.push('Shift');
  if (mainKey) out.push(mainKey);
  return out.join('+');
}

function eventKey(e: KeyboardEvent) {
  return e.shiftKey && (e.code === 'Period' || e.key === '>') ? '.' : e.key;
}

export function isCompositionKey(event: KeyboardEvent) {
  // WebKit can clear isComposing before the key that confirms a candidate.
  return event.isComposing || event.keyCode === 229 || event.key === 'Process';
}

export function isPlainKey(event: KeyboardEvent) {
  return !event.defaultPrevented && !isCompositionKey(event) &&
    !event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey;
}

export function isPlainEnter(event: KeyboardEvent) {
  return event.key === 'Enter' && !event.repeat && isPlainKey(event);
}

export function preventRepeatedEnter(event: KeyboardEvent) {
  if (event.key === 'Enter' && event.repeat) event.preventDefault();
}

export function consumeCaptureEnter(event: KeyboardEvent) {
  if (event.key !== 'Enter' || event.shiftKey || event.defaultPrevented || isCompositionKey(event)) return false;
  event.preventDefault();
  return !event.repeat;
}

export function comboFromKeyboardEvent(e: KeyboardEvent): string | null {
  if (isCompositionKey(e)) return null;
  const k = eventKey(e);
  if (k === 'Meta' || k === 'Control' || k === 'Shift' || k === 'Alt' || k === 'Dead') {
    return null;
  }
  const parts: string[] = [];
  if (e.metaKey || e.ctrlKey) parts.push('Mod');
  if (e.altKey) parts.push('Alt');
  if (e.shiftKey) {
    if (/[a-zA-Z]/.test(k) || k === '?' || k === '.' || k === ' ' || k.length > 1) {
      parts.push('Shift');
    }
  }
  parts.push(canonicalKeyName(k));
  return parts.join('+');
}

export function isEditableTarget(target: EventTarget | null): boolean {
  const node = target as HTMLElement | null;
  const el = node?.nodeType === 3 ? node.parentElement : node;
  if (!el) return false;
  const tag = el.tagName?.toUpperCase();
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || el.isContentEditable) return true;
  if (el.closest?.('input, textarea, select, [contenteditable=""], [contenteditable="true"], [contenteditable="plaintext-only"], [role="textbox"], [role="searchbox"]')) return true;
  return !!el.shadowRoot?.activeElement && isEditableTarget(el.shadowRoot.activeElement);
}

export function isEditing(e: Event): boolean {
  if (isEditableTarget(e.target)) return true;
  const origin = e.composedPath?.()[0];
  if (origin && origin !== e.target && isEditableTarget(origin)) return true;
  return typeof document !== 'undefined' && document.activeElement !== e.target && isEditableTarget(document.activeElement);
}

export function selectsCollection(e: KeyboardEvent) {
  return !e.defaultPrevented && !isCompositionKey(e) && !e.altKey && !e.shiftKey &&
    (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'a' && !isEditing(e) &&
    !!(e.target as Element | null)?.closest?.('[data-sheet-cell], [data-file-row]');
}

export function focusedDrawerRow(target: EventTarget | null) {
  const el = target as Element | null;
  if (!el?.closest?.('[data-wzyrm-part="pinned-drawer"], [data-wzyrm-part="around-time"]')) return;
  const row = el.closest<HTMLElement>('[data-pinned-id], [data-around-id]');
  return {
    pinned: row?.dataset.pinnedId,
    around: row?.dataset.aroundId,
    attachment: el.closest<HTMLElement>('[data-pinned-file]')?.dataset.pinnedFile
  };
}

export function focusedThreadItem(target: EventTarget | null, parent: Item | null, replies: Item[]) {
  if (!parent) return;
  const id = (target as Element | null)?.closest?.<HTMLElement>('[data-wzyrm-part="thread-drawer"] article[data-item-id]')?.dataset.itemId;
  if (!id) return;
  return id === parent.id ? parent : replies.find(reply => reply.id === id);
}

export function isInteractiveControl(target: EventTarget | null): boolean {
  return !!(target as Element | null)?.closest?.(
    'button, a, summary, input, textarea, select, video[controls], audio[controls], [role="button"], [role="switch"], [role="checkbox"], [role="slider"], [role="link"], [role="menuitem"], [role="tab"], [role="radio"]'
  );
}

const editingKeys = new Set([
  'A', 'B', 'C', 'I', 'U', 'V', 'X', 'Y', 'Z', '[', ']', 'Space', 'Enter', 'Tab',
  'Backspace', 'Delete', 'Insert', 'Home', 'End', 'PageUp', 'PageDown'
]);

export function matchesHotkey(e: KeyboardEvent, combo: string, allowInInput = false): boolean {
  if (!combo || isCompositionKey(e) || e.defaultPrevented) return false;
  const normalized = normalizeComboString(combo);
  const parts = normalized.split('+');
  const wantMod = parts.includes('Mod');
  const wantAlt = parts.includes('Alt');
  const wantShift = parts.includes('Shift');
  const wantKey = parts[parts.length - 1];

  const hasMod = e.metaKey || e.ctrlKey;
  if (wantMod !== hasMod) return false;
  if (wantAlt !== e.altKey) return false;

  // These symbols may already include Shift, depending on the keyboard layout.
  if (wantKey === '?' || wantKey === 'Plus') {
    if (canonicalKeyName(e.key) !== wantKey) return false;
  } else {
    if (wantShift !== e.shiftKey) return false;
    if (canonicalKeyName(eventKey(e)) !== wantKey) return false;
  }

  if ((wantKey === 'Space' || wantKey === 'Enter') && isPlainKey(e) &&
      (isInteractiveControl(e.target) || isInteractiveControl(e.composedPath?.()[0]) ||
       (typeof document !== 'undefined' && isInteractiveControl(document.activeElement)))) return false;

  if (wantKey !== 'Escape' && isEditing(e)) {
    if (!allowInInput || !wantMod || e.altKey || (isMacPlatform && e.ctrlKey) ||
        editingKeys.has(wantKey) || wantKey.startsWith('Arrow')) return false;
  }
  return true;
}

export function altArrowStep(e: KeyboardEvent, axis: 'horizontal' | 'vertical'): -1 | 1 | null {
  if (!e.altKey || e.shiftKey || e.metaKey || e.ctrlKey || e.defaultPrevented || isCompositionKey(e) || isEditing(e)) return null;
  if (e.key === (axis === 'vertical' ? 'ArrowUp' : 'ArrowLeft')) return -1;
  if (e.key === (axis === 'vertical' ? 'ArrowDown' : 'ArrowRight')) return 1;
  return null;
}

export function hasAssignedShortcut(e: KeyboardEvent, keys: HotkeyMap) {
  const combo = comboFromKeyboardEvent(e);
  return !!combo && HOTKEY_DEFS.some(def => keys[def.id] === combo);
}

export function historyDirection(e: KeyboardEvent, keys: HotkeyMap): -1 | 1 | null {
  if (e.defaultPrevented || isCompositionKey(e) || isEditing(e)) return null;
  if (matchesHotkey(e, keys.history_back)) return -1;
  if (matchesHotkey(e, keys.history_forward)) return 1;
  const combo = comboFromKeyboardEvent(e);
  if (keys.history_back === backCombo && (combo === 'Alt+ArrowLeft' || combo === 'Mod+[') && !hasAssignedShortcut(e, keys)) return -1;
  if (keys.history_forward === forwardCombo && (combo === 'Alt+ArrowRight' || combo === 'Mod+]') && !hasAssignedShortcut(e, keys)) return 1;
  return null;
}

export function formatComboDisplay(combo: string): string {
  if (!combo) return '';
  const parts = normalizeComboString(combo).split('+').map(key => key === 'Plus' ? '+' : key);
  if (isMacPlatform) {
    return parts
      .map((p) => {
        if (p === 'Mod') return '⌘';
        if (p === 'Shift') return '⇧';
        if (p === 'Alt') return '⌥';
        if (p === 'Escape') return 'Esc';
        if (p === 'ArrowUp') return '↑';
        if (p === 'ArrowDown') return '↓';
        if (p === 'ArrowLeft') return '←';
        if (p === 'ArrowRight') return '→';
        if (p === 'Enter') return '↵';
        return p;
      })
      .join('');
  }
  return parts
    .map((p) => {
      if (p === 'Mod') return 'Ctrl';
      if (p === 'Escape') return 'Esc';
      return p;
    })
    .join('+');
}

export function findHotkeyConflict(
  map: HotkeyMap,
  targetAction: HotkeyActionId,
  candidateCombo: string
): HotkeyActionDef | null {
  const norm = normalizeComboString(candidateCombo);
  for (const def of HOTKEY_DEFS) {
    if (def.id === targetAction) continue;
    if (normalizeComboString(map[def.id]) === norm) {
      return def;
    }
  }
  return null;
}
