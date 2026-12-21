export function isInteractiveControl(target: EventTarget | null): boolean {
  return !!(target as Element | null)?.closest?.(
    'button, a, summary, input, textarea, select, video[controls], audio[controls], [role="button"], [role="switch"], [role="checkbox"], [role="slider"], [role="link"], [role="menuitem"], [role="tab"], [role="radio"]'
  );
}

export function canPreviewWithSpace(target: EventTarget | null) {
  const el = target as Element | null;
  if (el?.closest?.('video[controls], audio[controls]')) return false;
  return !!el?.matches?.('[data-preview-id]') || !isInteractiveControl(el);
}

export function createSpacePreview<T>(open: (target: T, peek: boolean) => void, dismiss: () => void) {
  let pending: { timer: ReturnType<typeof setTimeout>; target: T } | undefined;
  let peeking = false;

  function press(target: T) {
    if (pending || peeking) return;
    const timer = setTimeout(() => {
      pending = undefined;
      peeking = true;
      open(target, true);
    }, 180);
    pending = { timer, target };
  }

  function finish(tap: boolean) {
    if (pending) {
      const { timer, target } = pending;
      clearTimeout(timer);
      pending = undefined;
      if (tap) open(target, false);
    } else if (peeking) {
      peeking = false;
      dismiss();
    } else return false;
    return true;
  }

  return { press, release: () => finish(true), cancel: () => finish(false) };
}
