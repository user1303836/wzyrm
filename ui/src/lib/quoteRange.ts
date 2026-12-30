const wordChar = /[\p{L}\p{N}\p{M}]/u;
const blockSelector =
  'p,div,li,h1,h2,h3,h4,h5,h6,blockquote,pre,tr,td,th,dt,dd,figcaption,details,summary,header,section,article,aside,footer,nav,main,ul,ol,table';

export interface QuoteMatchOptions {
  wordBoundary?: boolean;
  maxMatches?: number;
}

function normalizeWithMap(text: string) {
  let norm = '';
  const starts: number[] = [];
  const ends: number[] = [];
  for (let i = 0; i < text.length; ) {
    if (/\s/.test(text[i])) {
      const start = i;
      while (i < text.length && /\s/.test(text[i])) i++;
      if (norm.length > 0 && i < text.length) {
        norm += ' ';
        starts.push(start);
        ends.push(i);
      }
      continue;
    }
    norm += text[i];
    starts.push(i);
    ends.push(i + 1);
    i++;
  }
  return { norm, starts, ends };
}

function charAtCodePoint(text: string, index: number): string {
  const cp = text.codePointAt(index);
  return cp === undefined ? '' : String.fromCodePoint(cp);
}

function charBeforeCodePoint(text: string, index: number): string {
  if (index <= 0) return '';
  const code = text.charCodeAt(index - 1);
  if (code >= 0xdc00 && code <= 0xdfff && index >= 2) {
    const lead = text.charCodeAt(index - 2);
    if (lead >= 0xd800 && lead <= 0xdbff) return text.slice(index - 2, index);
  }
  return text[index - 1];
}

function hasWordBoundaries(norm: string, start: number, end: number): boolean {
  const head = charAtCodePoint(norm, start);
  const tail = charBeforeCodePoint(norm, end);
  if (head && wordChar.test(head) && start > 0 && wordChar.test(charBeforeCodePoint(norm, start))) {
    return false;
  }
  if (tail && wordChar.test(tail) && end < norm.length && wordChar.test(charAtCodePoint(norm, end))) {
    return false;
  }
  return true;
}

export function allQuoteOffsets(text: string, quote: string, options: QuoteMatchOptions = {}): { start: number; end: number }[] {
  const needle = quote.trim().replace(/\s+/g, ' ');
  if (!needle) return [];
  const { norm, starts, ends } = normalizeWithMap(text);
  const matches: { start: number; end: number }[] = [];
  let pos = 0;
  while (pos <= norm.length - needle.length) {
    const idx = norm.indexOf(needle, pos);
    if (idx < 0) break;
    const endIdx = idx + needle.length;
    if (!options.wordBoundary || hasWordBoundaries(norm, idx, endIdx)) {
      matches.push({ start: starts[idx], end: ends[endIdx - 1] });
      if (options.maxMatches && matches.length >= options.maxMatches) break;
    }
    pos = idx + 1;
  }
  return matches;
}

// Collapse whitespace runs without erasing word boundaries.
export function quoteOffsets(text: string, quote: string, preferred = 0, options: QuoteMatchOptions = {}) {
  const needle = quote.trim().replace(/\s+/g, ' ');
  if (!needle) return null;
  const { norm, starts, ends } = normalizeWithMap(text);
  if (!norm) return null;
  let prefIndex = norm.length;
  for (let i = 0; i < starts.length; i++) {
    if (starts[i] >= preferred) {
      prefIndex = i;
      break;
    }
  }
  const ok = (idx: number) => !options.wordBoundary || hasWordBoundaries(norm, idx, idx + needle.length);
  if (prefIndex <= norm.length - needle.length && norm.startsWith(needle, prefIndex) && ok(prefIndex)) {
    return { start: starts[prefIndex], end: ends[prefIndex + needle.length - 1] };
  }
  let fallback = -1;
  let pos = 0;
  while (pos <= norm.length - needle.length) {
    const idx = norm.indexOf(needle, pos);
    if (idx < 0) break;
    const bounded = hasWordBoundaries(norm, idx, idx + needle.length);
    if (bounded) return { start: starts[idx], end: ends[idx + needle.length - 1] };
    if (!options.wordBoundary && fallback < 0) fallback = idx;
    pos = idx + 1;
  }
  if (fallback < 0) return null;
  return { start: starts[fallback], end: ends[fallback + needle.length - 1] };
}

function nearestBlock(node: Node, root: HTMLElement): Element | null {
  const el = node.parentElement;
  if (!el || typeof el.closest !== 'function') return null;
  const block = el.closest(blockSelector);
  return block && root.contains(block) ? block : null;
}

export function renderedText(root: HTMLElement) {
  const spans: { node: Text; start: number; end: number }[] = [];
  const chunks: string[] = [];
  let pos = 0;
  let prevBlock: Element | null | undefined;
  let sawBreak = false;
  const showElement = typeof NodeFilter !== 'undefined' ? NodeFilter.SHOW_ELEMENT : 1;
  const showText = typeof NodeFilter !== 'undefined' ? NodeFilter.SHOW_TEXT : 4;
  const walker = document.createTreeWalker(root, showText | showElement);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (node.nodeType === 1) {
      const el = node as Element;
      if (el.tagName === 'BR' && !el.closest?.('[data-search-ignore]')) sawBreak = true;
      continue;
    }
    const textNode = node as Text;
    if (textNode.parentElement?.closest?.('[data-search-ignore]')) continue;
    const data = textNode.data;
    if (!data) continue;
    const block = nearestBlock(textNode, root);
    if (spans.length > 0 && (sawBreak || (prevBlock !== undefined && block !== prevBlock))) {
      const prevChunk = chunks[chunks.length - 1];
      if (!/\s$/.test(prevChunk) && !/^\s/.test(data)) {
        chunks.push('\n');
        pos += 1;
      }
    }
    sawBreak = false;
    prevBlock = block;
    spans.push({ node: textNode, start: pos, end: pos + data.length });
    chunks.push(data);
    pos += data.length;
  }

  function range(start: number, end: number) {
    if (start >= end || !spans.length) return null;
    const first = spans.find((span) => span.end > start);
    if (!first) return null;
    let last: (typeof spans)[number] | undefined;
    for (let i = spans.length - 1; i >= 0; i--) {
      if (spans[i].start < end) {
        last = spans[i];
        break;
      }
    }
    if (!last || last.start < first.start) return null;
    const range = new Range();
    range.setStart(first.node, Math.max(0, start - first.start));
    range.setEnd(last.node, Math.min(last.node.length, end - last.start));
    return range;
  }
  // A DOM Range's string omits the block separators used to reopen a quote.
  function selectionOffset(selection: Range) {
    for (const { node, start } of spans) {
      if (!selection.intersectsNode(node)) continue;
      const from = node === selection.startContainer ? selection.startOffset : 0;
      const to = node === selection.endContainer ? selection.endOffset : node.length;
      const first = node.data.slice(from, to).search(/\S/);
      if (first >= 0) return start + from + first;
    }
  }
  return { text: chunks.join(''), range, selectionOffset };
}

export function quoteRange(article: HTMLElement, quote: string, preferred?: number): Range | null {
  const content = renderedText(article);
  const offsets = quoteOffsets(content.text, quote, preferred);
  return offsets && content.range(offsets.start, offsets.end);
}
