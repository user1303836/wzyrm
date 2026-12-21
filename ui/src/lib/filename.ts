import { isCompositionKey } from './hotkeys.ts';

export function filenameStemRange(name: string): [number, number] {
  const dot = name.lastIndexOf('.');
  return [0, dot > 0 && dot < name.length - 1 ? dot : name.length];
}

export function filenameError(value: string): string {
  const name = value.trim();
  if (!name) return 'Enter a file name.';
  if (/^\.+$/.test(name)) return 'Use at least one character other than a period.';
  if (/[/\\]/.test(name)) return 'File names cannot contain slashes or backslashes.';
  if (/\p{Cc}/u.test(value)) return 'File names cannot contain control characters.';
  if (new TextEncoder().encode(name).length > 240) return 'File names can be up to 240 bytes.';
  return '';
}

export function filenameEditKey(event: KeyboardEvent) {
  if (event.defaultPrevented || isCompositionKey(event) || event.repeat) return;
  if (event.key === 'Escape') return 'cancel';
  if (event.key === 'Enter' && !event.altKey && !event.metaKey && !event.ctrlKey && !event.shiftKey) return 'save';
}

export function filenameSuffix(name: string): string {
  const dot = name.lastIndexOf('.');
  return dot > 0 && /^[a-z0-9]{1,8}$/i.test(name.slice(dot + 1)) ? name.slice(dot) : '';
}

// Reserve the suffix only when clipped. The original text node stays intact for copying and assistive technology.
export function preserveSuffix(node: HTMLElement, name: string) {
  let suffix = filenameSuffix(name);
  const measure = () => {
    delete node.dataset.fileSuffix;
    if (!suffix || node.scrollWidth <= node.clientWidth) return;
    const text = node.firstChild;
    if (!(text instanceof Text) || !text.data.endsWith(suffix)) return;
    const range = document.createRange();
    range.setStart(text, text.length - suffix.length);
    range.setEnd(text, text.length);
    if (range.getBoundingClientRect().width < node.clientWidth) node.dataset.fileSuffix = suffix;
  };
  const observer = new ResizeObserver(measure);
  observer.observe(node, { box: 'border-box' });
  return {
    update(next: string) {
      suffix = filenameSuffix(next);
      measure();
    },
    destroy() {
      observer.disconnect();
      delete node.dataset.fileSuffix;
    }
  };
}
