export function autofocus(node: HTMLElement, mode: 'select' | 'end' | 'focus' = 'focus') {
  // Let the enclosing action capture the opener and Svelte finish binding the value.
  queueMicrotask(() => {
    if (!node.isConnected) return;
    node.focus({ preventScroll: true });
    if (node instanceof HTMLInputElement || node instanceof HTMLTextAreaElement) {
      if (mode === 'select') node.select();
      if (mode === 'end') node.setSelectionRange(node.value.length, node.value.length);
    }
    node.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  });
}

export function escape(node: HTMLElement, cancel: () => void) {
  function keydown(e: KeyboardEvent) {
    if (e.key !== 'Escape' || e.isComposing || e.defaultPrevented) return;
    e.preventDefault();
    e.stopPropagation();
    cancel();
  }
  node.addEventListener('keydown', keydown);
  return { destroy: () => node.removeEventListener('keydown', keydown) };
}

export function restoreFocus(node: HTMLElement) {
  const previous = document.activeElement;
  return {
    destroy() {
      const active = document.activeElement;
      if (previous instanceof HTMLElement && previous.isConnected && (active === document.body || node.contains(active))) {
        previous.focus({ preventScroll: true });
      }
    }
  };
}

// Svelte can detach a dialog before close() gets a chance to restore its opener.
export function showDialog(node: HTMLDialogElement) {
  const restore = restoreFocus(node);
  node.showModal();
  node.focus({ preventScroll: true });
  return {
    destroy() {
      node.close();
      restore.destroy();
    }
  };
}

export function focusPanel(node: HTMLElement, mode: 'modal' | 'drawer' = 'modal') {
  const overlay = mode === 'drawer' ? window.matchMedia('(width < 40rem)') : null;
  const restore = restoreFocus(node);
  if ((!overlay || overlay.matches) && !node.contains(document.activeElement)) node.focus({ preventScroll: true });
  function keydown(e: KeyboardEvent) {
    if (e.key !== 'Tab' || e.defaultPrevented || e.isComposing || (overlay && !overlay.matches)) return;
    const controls = Array.from(node.querySelectorAll<HTMLElement>(
      'button, a[href], input, textarea, select, video[controls], audio[controls], [tabindex], [contenteditable="true"]'
    )).filter((el) => el.tabIndex >= 0 && !el.matches(':disabled') && el.getClientRects().length);
    const first = controls[0];
    const last = controls.at(-1);
    const active = document.activeElement;
    if (!(active instanceof HTMLElement) || !controls.includes(active) || active === (e.shiftKey ? first : last)) {
      e.preventDefault();
      (e.shiftKey ? last : first)?.focus();
    }
  }
  node.addEventListener('keydown', keydown);
  return {
    destroy() {
      node.removeEventListener('keydown', keydown);
      restore.destroy();
    }
  };
}
