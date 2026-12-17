// Browser selections insert line breaks between blocks that aren't present in text nodes.
export function quoteOffsets(text: string, quote: string, preferred = 0) {
  const compact = text.replace(/\s/g, '');
  const needle = quote.replace(/\s/g, '');
  if (!needle) return null;
  const index = text.slice(0, preferred).replace(/\s/g, '').length;
  const match = compact.startsWith(needle, index) ? index : compact.indexOf(needle);
  if (match < 0) return null;
  let start = 0;
  let seen = 0;
  for (let i = 0; i < text.length; i++) {
    if (/\s/.test(text[i])) continue;
    if (seen === match) start = i;
    if (++seen === match + needle.length) return { start, end: i + 1 };
  }
  return null;
}

export function renderedText(root: HTMLElement) {
  const nodes: Text[] = [];
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (!node.parentElement?.closest('[data-search-ignore]')) nodes.push(node as Text);
  }

  function range(start: number, end: number) {
    const range = new Range();
    let pos = 0;
    for (const node of nodes) {
      const next = pos + node.length;
      if (pos <= start && next > start) range.setStart(node, start - pos);
      if (next >= end) {
        range.setEnd(node, end - pos);
        return range;
      }
      pos = next;
    }
    return null;
  }
  return { text: nodes.map(node => node.data).join(''), range };
}

export function quoteRange(article: HTMLElement, quote: string, preferred?: number): Range | null {
  const content = renderedText(article);
  const offsets = quoteOffsets(content.text, quote, preferred);
  return offsets && content.range(offsets.start, offsets.end);
}
