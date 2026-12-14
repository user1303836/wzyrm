export function installTooltips() {
  const controller = new AbortController();
  const options = { signal: controller.signal, capture: true };
  const tip = document.createElement('span');
  tip.setAttribute('role', 'tooltip');
  tip.popover = 'manual';
  tip.className = 'shortcut-tip';
  let trigger: HTMLElement | null = null;
  let timer: ReturnType<typeof setTimeout>;

  function hide() {
    clearTimeout(timer);
    tip.remove();
    trigger = null;
  }

  function reveal() {
    if (!trigger?.isConnected) return hide();
    const rail = trigger.closest('[data-wzyrm-part="utility-rail"]');
    tip.textContent = trigger.dataset.tip || trigger.getAttribute('aria-label');
    if (trigger.dataset.shortcut) {
      const key = document.createElement('kbd');
      key.textContent = trigger.dataset.shortcut;
      tip.append(key);
    }
    (rail ?? trigger.closest('dialog') ?? document.body).append(tip);
    tip.showPopover?.();
    const rect = trigger.getBoundingClientRect();
    const x = rail ? rail.getBoundingClientRect().left - 4 - tip.offsetWidth
      : rect.left + (rect.width - tip.offsetWidth) / 2;
    const y = rail ? rect.top + (rect.height - tip.offsetHeight) / 2
      : rect.bottom + tip.offsetHeight + 12 < innerHeight ? rect.bottom + 6 : rect.top - tip.offsetHeight - 6;
    tip.style.left = Math.round(Math.max(6, Math.min(x, innerWidth - tip.offsetWidth - 6))) + 'px';
    tip.style.top = Math.round(Math.max(6, Math.min(y, innerHeight - tip.offsetHeight - 6))) + 'px';
  }

  function enter(event: PointerEvent | FocusEvent) {
    const node = event.target instanceof Element && event.target.closest<HTMLElement>('[data-tip], [data-shortcut]');
    if (!node || node === trigger || ('pointerType' in event && event.pointerType === 'touch')) return;
    if (node.matches('textarea:focus') || (event.type === 'focusin' && !node.matches(':focus-visible'))) return;
    hide();
    trigger = node;
    if (event.type === 'focusin' || node.hasAttribute('data-utility')) reveal();
    else timer = setTimeout(reveal, 280);
  }

  document.addEventListener('pointerover', enter, options);
  document.addEventListener('pointerout', event => {
    if (trigger && (!(event.relatedTarget instanceof Node) || !trigger.contains(event.relatedTarget))) hide();
  }, options);
  document.addEventListener('focusin', enter, options);
  for (const event of ['focusout', 'pointerdown', 'keydown', 'scroll', 'resize', 'blur']) {
    window.addEventListener(event, hide, options);
  }
  return () => { hide(); controller.abort(); };
}
