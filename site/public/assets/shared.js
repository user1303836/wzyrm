import { detectDevice } from './device.js';

export const device = detectDevice(navigator);
export function setKeys(root, apple) {
  for (const key of root.querySelectorAll('[data-key]')) {
    key.textContent = apple ? key.dataset.key : key.dataset.ctrl;
  }
}
setKeys(document, ['mac', 'ipad', 'iphone'].includes(device.os));

// Some browsers stop scrolling once just the first edge of a tab stop is visible.
document.addEventListener('keydown', event => {
  if (event.key !== 'Tab' || event.defaultPrevented) return;
  requestAnimationFrame(() => {
    const next = document.activeElement;
    if (next !== event.target && next?.matches(':focus-visible:not(body)')) {
      next.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
  });
});

export function openDialog(dialog, trigger) {
  // WebKit may leave the trigger unfocused, so the native dialog has nowhere to return.
  trigger?.focus({ preventScroll: true });
  dialog.showModal();
}

let outside;
document.addEventListener('pointerdown', event => {
  const dialog = event.target;
  outside = null;
  if (!(dialog instanceof HTMLDialogElement)) return;
  const { left, right, top, bottom } = dialog.getBoundingClientRect();
  if (event.clientX < left || event.clientX > right || event.clientY < top || event.clientY > bottom) {
    outside = dialog;
  }
});
document.addEventListener('click', event => {
  if (event.target === outside) outside.close();
  outside = null;
  event.target.closest('[data-close]')?.closest('dialog').close();
});

let timer;
let status;
export function notify(message) {
  clearTimeout(timer);
  if (status) status.textContent = '';
  status = document.querySelector('dialog[open] .status') ?? document.querySelector('#status');
  status.textContent = message;
  timer = setTimeout(() => { status.textContent = ''; }, 2750);
}

window.addEventListener('pagehide', () => {
  clearTimeout(timer);
  if (status) status.textContent = '';
});

export async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    const field = document.createElement('textarea');
    const previous = document.activeElement;
    field.value = text;
    field.className = 'sr-only';
    (document.querySelector('dialog[open]') ?? document.body).append(field);
    field.focus({ preventScroll: true });
    field.select();
    try {
      return document.execCommand('copy');
    } catch {
      return false;
    } finally {
      field.remove();
      previous?.focus({ preventScroll: true });
    }
  }
}

export function highlight(element, text, terms) {
  const words = terms.filter(Boolean).map(word => word.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
  if (!words.length) {
    element.textContent = text;
    return;
  }
  const pattern = new RegExp('(' + words.join('|') + ')', 'gi');
  const parts = text.split(pattern).map((part, i) => {
    if (i % 2 === 0) return part;
    const mark = document.createElement('mark');
    mark.textContent = part;
    return mark;
  });
  element.replaceChildren(...parts);
}

export function tabs(list, initial, onSelect) {
  const links = [...list.querySelectorAll('a')];
  const panels = links.map(link => document.getElementById(link.hash.slice(1)));
  function select(id, fromTab = false) {
    const selected = panels.findIndex(panel => panel.id === id);
    if (selected < 0) return;
    links.forEach((link, i) => {
      link.tabIndex = i === selected ? 0 : -1;
      link.setAttribute('aria-selected', i === selected);
      panels[i].hidden = i !== selected;
    });
    onSelect?.(id, fromTab);
  }
  list.setAttribute('role', 'tablist');
  links.forEach((link, i) => {
    const panel = panels[i];
    link.id = 'tab-' + panel.id;
    link.setAttribute('role', 'tab');
    link.setAttribute('aria-controls', panel.id);
    panel.setAttribute('role', 'tabpanel');
    panel.setAttribute('aria-labelledby', link.id);
    panel.tabIndex = 0;
    link.addEventListener('click', event => {
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      event.preventDefault();
      select(panel.id, true);
    });
    link.addEventListener('keydown', event => {
      const count = links.length;
      const index = {
        ArrowLeft: (i + count - 1) % count, ArrowRight: (i + 1) % count,
        Home: 0, End: count - 1, ' ': i
      }[event.key];
      if (index === undefined || event.altKey || event.metaKey || event.ctrlKey) return;
      event.preventDefault();
      links[index].focus();
      select(panels[index].id, true);
    });
  });
  select(initial);
  return select;
}
