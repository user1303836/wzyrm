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
