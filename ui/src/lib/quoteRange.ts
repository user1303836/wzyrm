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

export function quoteRange(article: HTMLElement, quote: string, preferred?: number): Range | null {
  const offsets = quoteOffsets(article.textContent || '', quote, preferred);
  if (!offsets) return null;
  const walker = document.createTreeWalker(article, NodeFilter.SHOW_TEXT);
  const range = new Range();
  let pos = 0;
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const next = pos + (node.textContent?.length ?? 0);
    if (pos <= offsets.start && next > offsets.start) range.setStart(node, offsets.start - pos);
    if (next >= offsets.end) {
      range.setEnd(node, offsets.end - pos);
      return range;
    }
    pos = next;
  }
  return null;
}
