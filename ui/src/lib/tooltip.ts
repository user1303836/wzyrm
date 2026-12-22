export function installTooltips() {
  const controller = new AbortController();
  const options = { signal: controller.signal, capture: true };
  const tip = document.createElement('span');
  tip.setAttribute('role', 'tooltip');
  tip.popover = 'manual';
  tip.className = 'shortcut-tip';
  let trigger: HTMLElement | null = null;
  let rail: Element | null = null;
  let keyboardRail = false;
  let timer: ReturnType<typeof setTimeout>;
  const railChanges = new MutationObserver(hide);

  function hide() {
    if (!trigger) return;
    clearTimeout(timer);
    railChanges.disconnect();
    if (keyboardRail) document.removeEventListener('pointermove', resumeHover, true);
    keyboardRail = false;
    tip.remove();
    trigger = null;
    rail = null;
  }

  function reveal() {
    if (!trigger?.isConnected) return hide();
    tip.textContent = trigger.dataset.tip || trigger.getAttribute('aria-label');
    if (trigger.dataset.shortcut) {
      const key = document.createElement('kbd');
      key.textContent = trigger.dataset.shortcut;
      tip.append(key);
    }
    (rail ?? trigger.closest('dialog') ?? document.body).append(tip);
    tip.showPopover?.();
    // Another tab can expand the rail without a local pointer or focus event.
    if (rail?.hasAttribute('data-compact')) railChanges.observe(rail, { attributeFilter: ['data-compact'] });
    position(trigger.getBoundingClientRect());
  }

  function position(rect: DOMRect) {
    const x = rail?.hasAttribute('data-compact') ? rail.getBoundingClientRect().right + 4
      : rail ? rail.getBoundingClientRect().left - 4 - tip.offsetWidth
      : rect.left + (rect.width - tip.offsetWidth) / 2;
    const y = rail ? rect.top + (rect.height - tip.offsetHeight) / 2
      : rect.bottom + tip.offsetHeight + 12 < innerHeight ? rect.bottom + 6 : rect.top - tip.offsetHeight - 6;
    tip.style.left = Math.round(Math.max(6, Math.min(x, innerWidth - tip.offsetWidth - 6))) + 'px';
    tip.style.top = Math.round(Math.max(6, Math.min(y, innerHeight - tip.offsetHeight - 6))) + 'px';
  }

  function enter(event: PointerEvent | FocusEvent) {
    if (keyboardRail && event.type === 'pointerover') return;
    const node = event.target instanceof Element && event.target.closest<HTMLElement>('[data-tip], [data-shortcut]');
    if (!node || node === trigger || ('pointerType' in event && (event.pointerType === 'touch' || event.buttons))) return;
    if (node.matches('textarea:focus') || (event.type === 'focusin' && !node.matches(':focus-visible'))) return;
    hide();
    trigger = node;
    rail = node.closest('[data-wzyrm-part="utility-rail"], [data-wzyrm-part="rail"][data-compact]');
    if (event.type === 'focusin' && rail) {
      // Roving focus scrolls after focusin and can move other icons under a stationary pointer.
      keyboardRail = true;
      document.addEventListener('pointermove', resumeHover, { ...options, once: true });
      queueMicrotask(() => { if (trigger === node) reveal(); });
    } else if (event.type === 'focusin' || rail) reveal();
    else timer = setTimeout(reveal, 280);
  }

  function resumeHover(event: PointerEvent) {
    keyboardRail = false;
    if (event.target instanceof Node && trigger?.contains(event.target)) return;
    hide();
    enter(event);
  }

  function scroll(event: Event) {
    if (keyboardRail && trigger && event.target instanceof Element && event.target.contains(trigger)) {
      const bounds = event.target.getBoundingClientRect();
      const rect = trigger.getBoundingClientRect();
      if (rect.top >= bounds.top && rect.bottom <= bounds.bottom) return position(rect);
    }
    hide();
  }

  document.addEventListener('pointerover', enter, options);
  document.addEventListener('pointerout', event => {
    if (!keyboardRail && trigger && (!(event.relatedTarget instanceof Node) || !trigger.contains(event.relatedTarget))) hide();
  }, options);
  document.addEventListener('focusin', enter, options);
  window.addEventListener('scroll', scroll, options);
  for (const event of ['focusout', 'pointerdown', 'keydown', 'resize', 'blur', 'dragstart']) {
    window.addEventListener(event, hide, options);
  }
  return () => { hide(); controller.abort(); };
}
