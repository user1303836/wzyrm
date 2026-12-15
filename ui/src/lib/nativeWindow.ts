type TauriInvokeFn = <T>(cmd: string, args?: Record<string, unknown> | Uint8Array,
  options?: { headers: Record<string, string> }) => Promise<T>;

export function getTauriInvoke(): TauriInvokeFn | null {
  if (typeof window === 'undefined') return null;
  const w = window as Window & {
    __TAURI__?: { core?: { invoke?: TauriInvokeFn } };
    __TAURI_INTERNALS__?: { invoke?: TauriInvokeFn };
  };
  return w.__TAURI__?.core?.invoke ?? w.__TAURI_INTERNALS__?.invoke ?? null;
}

export function isTauri(): boolean {
  return getTauriInvoke() !== null;
}

export function isTauriMacOS(): boolean {
  if (!isTauri() || typeof navigator === 'undefined') return false;
  return /Mac/i.test(navigator.platform || navigator.userAgent || '');
}

export async function startWindowDrag() {
  try {
    await getTauriInvoke()?.('plugin:window|start_dragging');
  } catch {
    // The native window may already have lost the pointer.
  }
}

const interactive = [
  'button', 'input', 'select', 'textarea', 'a', 'label', 'summary', 'audio', 'video', 'canvas',
  '[contenteditable]', '[draggable="true"]', '[tabindex]:not([tabindex="-1"])', '[data-tauri-drag-region="false"]',
  '[role="button"]', '[role="link"]', '[role="slider"]', '[role="spinbutton"]', '[role="textbox"]',
  '[role="combobox"]', '[role="checkbox"]', '[role="radio"]', '[role="switch"]', '[role="tab"]',
  '[role="option"]', '[role="menuitem"]'
].join(',');

export function windowDragHit(e: MouseEvent, mac: boolean, backdrop: boolean) {
  if (e.button !== 0 || e.detail !== 1 || e.defaultPrevented) return false;
  const top = e.clientY >= 0 && e.clientY <= 38;
  if (mac && top && e.clientX < 78) return false;
  if (backdrop) return top;
  return e.target instanceof Element && !!e.target.closest('[data-tauri-drag-region]') && !e.target.closest(interactive);
}

// Used on the panel itself and on full-screen dismiss buttons. Native ::backdrop events target the dialog.
export function overlayDrag(node: HTMLElement) {
  if (!isTauri()) return;
  const mac = isTauriMacOS();
  let start: MouseEvent | undefined;
  let moved = false;

  function down(e: MouseEvent) {
    const backdrop = e.target === node && node.matches('dialog,button');
    start = backdrop && e.button === 0 ? e : undefined;
    moved = false;
    const hit = windowDragHit(e, mac, backdrop);
    // Tauri's document listener would otherwise start a second drag on marked headers.
    if (hit || (e.target instanceof Element && e.target.matches('[data-tauri-drag-region]'))) e.stopPropagation();
    if (!hit) return;
    e.preventDefault();
    void startWindowDrag();
  }

  function move(e: MouseEvent) {
    if (!start || moved) return;
    // The cursor can stay at the same client position as the window moves with it.
    moved = Math.hypot(e.screenX - start.screenX, e.screenY - start.screenY) > 3 ||
      Math.hypot(e.clientX - start.clientX, e.clientY - start.clientY) > 3;
  }

  function click(e: MouseEvent) {
    if (!start) return;
    move(e);
    start = undefined;
    if (moved && e.detail) {
      e.preventDefault();
      e.stopImmediatePropagation();
    }
  }

  node.addEventListener('mousedown', down);
  node.addEventListener('mousemove', move);
  node.addEventListener('click', click, true);
  return { destroy() {
    node.removeEventListener('mousedown', down);
    node.removeEventListener('mousemove', move);
    node.removeEventListener('click', click, true);
  } };
}
