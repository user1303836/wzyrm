import { safeExternalLink } from './externalLink.ts';
import type { ArticleOmissionKind } from './types';

type Format = 'em' | 'strong' | 'strike' | 'underline' | 'spoiler';
const formats: Record<string, Format> = { '*': 'em', '_': 'em', '**': 'strong', '~~': 'strike', '__': 'underline', '||': 'spoiler' };

export type CalloutTone = 'note' | 'tip' | 'important' | 'warning' | 'caution';
export type TableAlign = 'left' | 'center' | 'right' | null;

export type Inline =
  | { kind: Format; children: Inline[] }
  | { kind: 'text' | 'code' | 'url' | 'tag' | 'channel' | 'math'; value: string }
  | { kind: 'break' }
  | { kind: 'footnoteRef'; id: string; label: string }
  | { kind: 'omission'; omissionKind: ArticleOmissionKind; id?: string; label: string; sourceUrl?: string }
  | { kind: 'image'; href: string; src?: string; value: string }
  | { kind: 'link'; href: string; children: Inline[] };

type ListItem = { checked?: boolean; children: Inline[]; blocks?: Block[] };
export type DefListItem = { term: Inline[]; definitions: Block[][] };
export type FootnoteItem = { id: string; label: string; blocks: Block[] };

export type Block =
  | { kind: 'quote'; blocks: Block[] }
  | { kind: 'callout'; tone: CalloutTone; title?: string; blocks: Block[] }
  | { kind: 'omission'; omissionKind: ArticleOmissionKind; id?: string; label: string; sourceUrl?: string }
  | { kind: 'details'; summary: Inline[]; blocks: Block[] }
  | { kind: 'table'; align: TableAlign[]; header: Inline[][]; rows: Inline[][][] }
  | { kind: 'deflist'; items: DefListItem[] }
  | { kind: 'footnotes'; items: FootnoteItem[] }
  | { kind: 'math'; value: string }
  | { kind: 'heading'; level: number; children: Inline[] }
  | { kind: 'rule' }
  | { kind: 'list'; start?: number; items: ListItem[] }
  | { kind: 'paragraph' | 'subtext'; children: Inline[] }
  | { kind: 'fence'; language: string; value: string };

const list = /^[ \t]*(?:[-*]|(\d{1,9})\.)[ \t]+(?:\[([ xX])\][ \t]+)?(.*)$/s;
const articleList = /^[ \t]*(?:[-*+]|(\d{1,9})[.)])[ \t]+(?:\[([ xX])\][ \t]+)?(.*)$/s;
const fence = /^([ \t]*)(`{3,}|~{3,})(.*)$/s;
const explicitMarkdownFences = new Set(['md', 'markdown', 'mdx', 'mkd', 'mkdn', 'mdown', 'mdwn', 'rmd', 'qmd']);
const nestableFences = new Set([...explicitMarkdownFences, '', 'txt', 'text', 'prompt']);
const footnoteDefStart = /^[ ]{0,3}\[\^([^\s\]]{1,64})\]:[ \t]*(.*)$/;
const detailsOpenRe = /^[ \t]*<details(?:\s+[^>]*)?>[ \t]*(?:<summary(?:\s+[^>]*)?>([\s\S]*?)<\/summary>[ \t]*)?$/i;
const detailsCloseRe = /^[ \t]*<\/details>[ \t]*$/i;
const summaryLineRe = /^[ \t]*<summary(?:\s+[^>]*)?>([\s\S]*?)<\/summary>[ \t]*$/i;
const defLineRe = /^:[ \t]+(.*)$/;
const omissionHeaderRe = /^\[!OMITTED:(canvas|interactive_chart|embed|video|audio|svg_failed|image_failed|truncated)(?:[ \t]+id=([A-Za-z0-9_.-]+))?\](?:[ \t]*(.*))?$/i;
const inlineOmissionRe = /\[!OMITTED:(canvas|interactive_chart|embed|video|audio|svg_failed|image_failed|truncated)(?:[ \t]+id=([A-Za-z0-9_.-]+))?(?:[ \t]+([^\]\n]+?))?\](?:[ \t]*\(?\[(?:View on source|Open original)\]\(((?:[^()[\]\n]|\([^()[\]\n]*\))+)\)\)?)?/iy;
const calloutHeaderRe = /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\](?:[ \t]+(.+))?$/i;
const detailsDirectiveRe = /^\[!DETAILS\](?:[ \t]+(.+))?$/i;
const escapedDirectiveRe = /^\\(\[!(?:OMITTED:|(?:NOTE|TIP|IMPORTANT|WARNING|CAUTION|DETAILS)\b))/i;
const escapedDirectiveInlineRe = /\\\[!(?:OMITTED:|(?:NOTE|TIP|IMPORTANT|WARNING|CAUTION|DETAILS)\b)/iy;

const MAX_TABLE_COLS = 32;
const MAX_TABLE_ROWS = 500;
const MAX_MATH_BLOCK_LINES = 200;

const OMISSION_KIND_MAP: Record<string, ArticleOmissionKind> = {
  canvas: 'canvas',
  interactive_chart: 'interactive_chart',
  embed: 'embed',
  video: 'video',
  audio: 'audio',
  svg_failed: 'svg_failed',
  image_failed: 'image_failed',
  truncated: 'truncated'
};

interface FenceToken {
  line: number;
  char: string;
  len: number;
  indent: number;
  info: string;
  language: string;
  validOpener: boolean;
}

function visualIndent(line: string): number {
  let width = 0;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (ch === ' ') width++;
    else if (ch === '\t') width += 4 - (width % 4);
    else break;
  }
  return width;
}

function parseFenceLine(line: string, index: number): FenceToken | null {
  const m = fence.exec(line);
  if (!m) return null;
  const run = m[2];
  const char = run[0];
  const rest = m[3];
  const info = rest.trim();
  const validOpener = !(char === '`' && rest.includes('`'));
  const language = info ? info.split(/\s/, 1)[0].toLowerCase() : '';
  return { line: index, char, len: run.length, indent: visualIndent(m[1]), info, language, validOpener };
}

function indexFenceTokens(lines: string[], from: number): FenceToken[] {
  const tokens: FenceToken[] = [];
  for (let idx = from; idx < lines.length; idx++) {
    const tok = parseFenceLine(lines[idx], idx);
    if (tok) tokens.push(tok);
  }
  return tokens;
}

function isCloserShaped(lines: string[], tokens: FenceToken[], tokIdx: number): boolean {
  const tok = tokens[tokIdx];
  if (tok.line === 0 || !lines[tok.line - 1].trim()) return false;
  const nextLine = lines[tok.line + 1];
  if (nextLine === undefined || !nextLine.trim()) return true;
  const nextTok = tokIdx + 1 < tokens.length && tokens[tokIdx + 1].line === tok.line + 1 ? tokens[tokIdx + 1] : null;
  return nextTok !== null && !nextTok.info && nextTok.char === tok.char && nextTok.len >= tok.len;
}

// Match nested fences inside Markdown/text code blocks while falling back cleanly to CommonMark.
function findFenceClose(
  lines: string[],
  tokens: FenceToken[],
  openTokIdx: number,
  budget: { remaining: number }
): number {
  const opener = tokens[openTokIdx];
  let simpleTokIdx = -1;
  for (let t = openTokIdx + 1; t < tokens.length; t++) {
    const tok = tokens[t];
    if (tok.char === opener.char && tok.len >= opener.len && !tok.info) {
      simpleTokIdx = t;
      break;
    }
  }
  if (simpleTokIdx < 0) return lines.length;
  const simpleClose = tokens[simpleTokIdx].line;
  if (!nestableFences.has(opener.language)) return simpleClose;

  const stack: { char: string; len: number; indent: number; nestable: boolean; explicitMd: boolean; tokIdx: number }[] = [{
    char: opener.char,
    len: opener.len,
    indent: opener.indent,
    nestable: true,
    explicitMd: explicitMarkdownFences.has(opener.language),
    tokIdx: openTokIdx
  }];
  let bareSimpleOpened = false;
  let bareSimpleClosed = false;

  for (let t = openTokIdx + 1; t < tokens.length; t++) {
    if (--budget.remaining < 0) return simpleClose;
    const tok = tokens[t];
    const top = stack[stack.length - 1];
    if (tok.char === top.char && tok.len < top.len) continue;

    if (tok.info) {
      if (tok.validOpener && top.nestable) {
        stack.push({
          char: tok.char,
          len: tok.len,
          indent: tok.indent,
          nestable: nestableFences.has(tok.language),
          explicitMd: explicitMarkdownFences.has(tok.language),
          tokIdx: t
        });
      }
      continue;
    }

    const prevBlank = tok.line > tokens[top.tokIdx].line + 1 && !lines[tok.line - 1].trim();
    const nextLine = lines[tok.line + 1];
    const nextBlank = nextLine === undefined || !nextLine.trim();
    const adjacentNext = t + 1 < tokens.length && tokens[t + 1].line === tok.line + 1 ? tokens[t + 1] : null;
    const nextBlocksOpener = adjacentNext !== null && adjacentNext.char === tok.char && adjacentNext.len >= tok.len;
    const canOpenBare = top.nestable && !nextBlank && !nextBlocksOpener;
    const strongBareOpen = canOpenBare && (prevBlank || tok.indent > top.indent);
    let tightBareOpen = false;
    if (canOpenBare && !strongBareOpen && top.explicitMd && t + 1 < tokens.length) {
      const next = tokens[t + 1];
      if (!next.info && next.char === tok.char && next.len >= tok.len && isCloserShaped(lines, tokens, t + 1)) {
        tightBareOpen = true;
      }
    }

    if (tok.char !== top.char) {
      if (strongBareOpen || tightBareOpen) {
        stack.push({ char: tok.char, len: tok.len, indent: tok.indent, nestable: false, explicitMd: false, tokIdx: t });
      }
      continue;
    }

    if (strongBareOpen || tightBareOpen) {
      if (t === simpleTokIdx && strongBareOpen) bareSimpleOpened = true;
      stack.push({ char: tok.char, len: tok.len, indent: tok.indent, nestable: false, explicitMd: false, tokIdx: t });
      continue;
    }

    const popped = stack.pop()!;
    if (bareSimpleOpened && popped.tokIdx === simpleTokIdx) bareSimpleClosed = true;
    if (stack.length === 0) return tok.line;
  }

  return stack.length === 1 && bareSimpleClosed ? lines.length : simpleClose;
}

export function fencedLineMask(lines: string[]): Uint8Array {
  const mask = new Uint8Array(lines.length);
  let tokens: FenceToken[] | undefined;
  let tokenPos = 0;
  let budget = { remaining: 0 };
  for (let i = 0; i < lines.length;) {
    const opener = parseFenceLine(lines[i], i);
    if (opener && opener.validOpener) {
      if (!tokens) {
        tokens = indexFenceTokens(lines, i);
        budget = { remaining: Math.max(4096, tokens.length * 4) };
      }
      while (tokenPos < tokens.length && tokens[tokenPos].line < i) tokenPos++;
      const closeLine = findFenceClose(lines, tokens, tokenPos, budget);
      const end = Math.min(closeLine, lines.length - 1);
      for (let k = i; k <= end; k++) mask[k] = 1;
      i = closeLine + 1;
      continue;
    }
    i++;
  }
  return mask;
}

function splitTableRow(line: string): string[] {
  let trimmed = line.trim();
  if (trimmed.startsWith('|')) trimmed = trimmed.slice(1);
  if (trimmed.endsWith('|') && !trimmed.endsWith('\\|')) trimmed = trimmed.slice(0, -1);
  const cells: string[] = [];
  let cur = '';
  let inCode = 0;
  for (let i = 0; i < trimmed.length; i++) {
    const ch = trimmed[i];
    if (ch === '`') {
      let run = 1;
      while (trimmed[i + run] === '`') run++;
      if (inCode === 0) inCode = run;
      else if (inCode === run) inCode = 0;
      cur += trimmed.slice(i, i + run);
      i += run - 1;
      continue;
    }
    if (inCode === 0 && ch === '\\' && trimmed[i + 1] === '|') {
      cur += '|';
      i++;
      continue;
    }
    if (inCode === 0 && ch === '|') {
      cells.push(cur.trim());
      cur = '';
      continue;
    }
    cur += ch;
  }
  cells.push(cur.trim());
  return cells;
}

function parseTableDelimiter(line: string): TableAlign[] | null {
  if (!line || !line.includes('-')) return null;
  const trimmed = line.trim();
  if (!trimmed.includes('|')) return null;
  const cells = splitTableRow(trimmed);
  if (cells.length === 0 || cells.length > MAX_TABLE_COLS) return null;
  const aligns: TableAlign[] = [];
  for (const cell of cells) {
    const m = /^(:)?-{3,}(:)?$/.exec(cell);
    if (!m) return null;
    if (m[1] && m[2]) aligns.push('center');
    else if (m[1]) aligns.push('left');
    else if (m[2]) aligns.push('right');
    else aligns.push(null);
  }
  return aligns;
}

function parseTableCellInline(source: string, footnoteLabels?: Map<string, string>): Inline[] {
  if (!/<br\s*\/?>/i.test(source)) {
    return parseInline(source, true, 'article', footnoteLabels, true);
  }
  const nodes: Inline[] = [];
  const ends = source.includes('`') ? codeEnds(source) : undefined;
  let segStart = 0;
  for (let i = 0; i < source.length;) {
    if (source[i] === '`') {
      const end = ends?.get(i);
      let j = i + 1;
      while (source[j] === '`') j++;
      i = end !== undefined ? end + (j - i) : j;
      continue;
    }
    if (source[i] === '<') {
      const m = /^<br\s*\/?>/i.exec(source.slice(i));
      if (m) {
        const piece = source.slice(segStart, i).trim();
        if (piece) nodes.push(...parseInline(piece, true, 'article', footnoteLabels, true));
        nodes.push({ kind: 'break' });
        i += m[0].length;
        segStart = i;
        continue;
      }
    }
    i++;
  }
  const tail = source.slice(segStart).trim();
  if (tail) nodes.push(...parseInline(tail, true, 'article', footnoteLabels, true));
  return nodes;
}

function extractFootnotes(lines: string[]): {
  bodyLines: string[];
  defs: { id: string; label: string; rawLines: string[] }[];
  labels: Map<string, string>;
} {
  const fenced = lines.some((l) => l.includes('```') || l.includes('~~~')) ? fencedLineMask(lines) : null;
  const bodyLines: string[] = [];
  const defs: { id: string; label: string; rawLines: string[] }[] = [];
  const seen = new Map<string, number>();

  for (let i = 0; i < lines.length;) {
    if (!(fenced && fenced[i])) {
      const m = footnoteDefStart.exec(lines[i]);
      if (m) {
        const id = m[1];
        const contentLines = [m[2]];
        i++;
        while (i < lines.length) {
          if (fenced && fenced[i]) break;
          if (!lines[i].trim()) {
            const next = lines[i + 1];
            if (next !== undefined && /^(?: {2,}|\t)/.test(next) && !footnoteDefStart.test(next)) {
              contentLines.push('');
              i++;
              continue;
            }
            break;
          }
          if (/^(?: {2,}|\t)/.test(lines[i]) && !footnoteDefStart.test(lines[i])) {
            contentLines.push(lines[i].replace(/^(?: {1,4}|\t)/, ''));
            i++;
            continue;
          }
          break;
        }
        const existingIdx = seen.get(id);
        if (existingIdx !== undefined) {
          defs[existingIdx].rawLines = contentLines;
        } else {
          seen.set(id, defs.length);
          defs.push({ id, label: String(defs.length + 1), rawLines: contentLines });
        }
        continue;
      }
    }
    bodyLines.push(lines[i++]);
  }

  const labels = new Map<string, string>();
  for (const def of defs) labels.set(def.id, def.label);
  return { bodyLines, defs, labels };
}

function parseOmissionQuote(quoted: string[]): Extract<Block, { kind: 'omission' }> | null {
  const first = (quoted[0] ?? '').trim();
  const m = omissionHeaderRe.exec(first);
  if (!m) return null;
  const kind = OMISSION_KIND_MAP[m[1].toLowerCase()];
  if (!kind) return null;
  const id = m[2]?.trim() || undefined;
  let text = [m[3]?.trim() ?? '', ...quoted.slice(1).map((l) => l.trim())].filter(Boolean).join(' ').trim();
  let sourceUrl: string | undefined;

  const trailingParenLink = /\s*\(\[([^\[\]\n]+)\]\(((?:[^()[\]\n]|\([^()[\]\n]*\))+)\)\)\s*$/.exec(text);
  const trailingLink = trailingParenLink ?? /\s*\[([^\[\]\n]+)\]\(((?:[^()[\]\n]|\([^()[\]\n]*\))+)\)\s*$/.exec(text);
  if (trailingLink && safeExternalLink(trailingLink[2])) {
    sourceUrl = trailingLink[2];
    text = text.slice(0, trailingLink.index).trim();
  }

  return { kind: 'omission', omissionKind: kind, ...(id ? { id } : {}), label: text, ...(sourceUrl ? { sourceUrl } : {}) };
}

function findDetailsClose(lines: string[], startIdx: number): number {
  let depth = 1;
  let inFenceChar = '';
  let inFenceLen = 0;
  for (let j = startIdx; j < lines.length; j++) {
    const line = lines[j];
    const tok = parseFenceLine(line, j);
    if (tok) {
      if (!inFenceChar && tok.validOpener) {
        inFenceChar = tok.char;
        inFenceLen = tok.len;
        continue;
      }
      if (inFenceChar && !tok.info && tok.char === inFenceChar && tok.len >= inFenceLen) {
        inFenceChar = '';
        inFenceLen = 0;
        continue;
      }
    }
    if (inFenceChar) continue;
    if (detailsOpenRe.test(line)) {
      depth++;
    } else if (detailsCloseRe.test(line)) {
      depth--;
      if (depth === 0) return j;
    }
  }
  return -1;
}

export function parseMarkdown(source: string, mode: 'message' | 'article' = 'message'): Block[] {
  const lines = source.replace(/\r\n?/g, '\n').split('\n');
  if (mode !== 'article') return parseLines(lines, false, 0);
  const { bodyLines, defs, labels } = extractFootnotes(lines);
  const blocks = parseLines(bodyLines, true, 0, labels.size ? labels : undefined);
  if (defs.length) {
    blocks.push({
      kind: 'footnotes',
      items: defs.map((def) => ({
        id: def.id,
        label: def.label,
        blocks: parseLines(def.rawLines, true, 1, labels)
      }))
    });
  }
  return blocks;
}

function parseLines(lines: string[], article: boolean, depth = 0, footnoteLabels?: Map<string, string>): Block[] {
  const blocks: Block[] = [];
  const plain: string[] = [];
  let fenceTokens: FenceToken[] | undefined;
  let fenceTokenPos = 0;
  let fenceBudget = { remaining: 0 };
  const inline = (source: string) => parseInline(source, true, article ? 'article' : 'message', footnoteLabels);
  function flush() {
    if (!plain.length) return;
    blocks.push({ kind: 'paragraph', children: inline(plain.join('\n')) });
    plain.length = 0;
  }

  for (let i = 0; i < lines.length;) {
    const lineIdx = i;
    const line = lines[i++];
    if (article && !line.trim()) {
      flush();
      continue;
    }
    const opener = parseFenceLine(line, lineIdx);
    if (opener && opener.validOpener) {
      flush();
      if (!fenceTokens) {
        fenceTokens = indexFenceTokens(lines, lineIdx);
        fenceBudget = { remaining: Math.max(4096, fenceTokens.length * 4) };
      }
      while (fenceTokenPos < fenceTokens.length && fenceTokens[fenceTokenPos].line < lineIdx) fenceTokenPos++;
      const closeLine = findFenceClose(lines, fenceTokens, fenceTokenPos, fenceBudget);
      const language = opener.info ? opener.info.split(/\s/, 1)[0] : '';
      blocks.push({ kind: 'fence', language, value: lines.slice(i, closeLine).join('\n') });
      i = closeLine + 1;
      continue;
    }
    if (article) {
      const trimmed = line.trim();
      // Display math block: $$...$$ on a single line or multiline $$ ... $$
      if (trimmed.startsWith('$$')) {
        if (trimmed.length > 4 && trimmed.endsWith('$$')) {
          const expr = trimmed.slice(2, -2).trim();
          if (expr) {
            flush();
            blocks.push({ kind: 'math', value: expr });
            continue;
          }
        } else if (trimmed === '$$') {
          let closeIdx = -1;
          const limit = Math.min(lines.length, i + MAX_MATH_BLOCK_LINES);
          for (let j = i; j < limit; j++) {
            if (lines[j].trim() === '$$') {
              closeIdx = j;
              break;
            }
          }
          if (closeIdx > i) {
            const expr = lines.slice(i, closeIdx).join('\n').trim();
            if (expr) {
              flush();
              blocks.push({ kind: 'math', value: expr });
              i = closeIdx + 1;
              continue;
            }
          }
        }
      }

      // Pure-AST <details><summary>...</summary>...</details> disclosure block
      if (depth < 4) {
        const detMatch = detailsOpenRe.exec(line);
        if (detMatch) {
          const closeIdx = findDetailsClose(lines, i);
          if (closeIdx >= i) {
            flush();
            let summaryText = detMatch[1]?.trim() ?? '';
            let innerStart = i;
            if (!summaryText) {
              let probe = i;
              while (probe < closeIdx && !lines[probe].trim()) probe++;
              const sumMatch = probe < closeIdx ? summaryLineRe.exec(lines[probe]) : null;
              if (sumMatch) {
                summaryText = sumMatch[1].trim();
                innerStart = probe + 1;
              }
            }
            const cleanSummary = summaryText.replace(/<[^>]+>/g, '').trim() || 'Details';
            const innerBlocks = parseLines(lines.slice(innerStart, closeIdx), true, depth + 1, footnoteLabels);
            blocks.push({ kind: 'details', summary: inline(cleanSummary), blocks: innerBlocks });
            i = closeIdx + 1;
            continue;
          }
        }
      }

      // GFM pipe table
      if (line.includes('|') && i < lines.length) {
        const align = parseTableDelimiter(lines[i]);
        if (align) {
          const headerCells = splitTableRow(line);
          if (headerCells.length > 0 && headerCells.length <= MAX_TABLE_COLS) {
            flush();
            const cols = align.length;
            const normHeader = Array.from({ length: cols }, (_, c) =>
              parseTableCellInline(headerCells[c] ?? '', footnoteLabels)
            );
            i++; // consume delimiter row
            const rows: Inline[][][] = [];
            while (i < lines.length && rows.length < MAX_TABLE_ROWS) {
              const rowLine = lines[i];
              if (!rowLine.trim() || !rowLine.includes('|')) break;
              if (parseFenceLine(rowLine, i)?.validOpener) break;
              if (/^(?:#{1,6}[ \t]|>(?:[ \t]|$)|(?:-{3,}|\*{3,}|_{3,})\s*$)/.test(rowLine)) break;
              const rawCells = splitTableRow(rowLine);
              rows.push(Array.from({ length: cols }, (_, c) =>
                parseTableCellInline(rawCells[c] ?? '', footnoteLabels)
              ));
              i++;
            }
            blocks.push({ kind: 'table', align, header: normHeader, rows });
            continue;
          }
        }
      }
    }

    if (depth < 8 && (article ? /^>(?:[ \t>]|$)/ : /^(?:>>>|>)(?:[ \t]|$)/).test(line)) {
      flush();
      const rest = !article && line.startsWith('>>>');
      const stripQuote = (raw: string) => (article ? raw.replace(/^>[ \t]?/, '') : raw.slice(2));
      const quoted = [rest ? line.slice(4) : stripQuote(line)];
      while (i < lines.length && (rest || (article ? /^>(?:[ \t>]|$)/ : /^>(?:[ \t]|$)/).test(lines[i]))) {
        quoted.push(rest ? lines[i++] : stripQuote(lines[i++]));
      }
      if (article) {
        let cursor = 0;
        let handled = false;
        while (cursor < quoted.length) {
          const curTrimmed = (quoted[cursor] ?? '').trim();
          if (cursor === 0 && escapedDirectiveRe.test(curTrimmed)) {
            quoted[0] = quoted[0].replace(/^(\s*)\\/, '$1');
            blocks.push({ kind: 'quote', blocks: parseLines(quoted, article, depth + 1, footnoteLabels) });
            handled = true;
            break;
          }
          if (omissionHeaderRe.test(curTrimmed)) {
            let end = cursor + 1;
            while (end < quoted.length) {
              const nextTrimmed = quoted[end].trim();
              if (
                !nextTrimmed ||
                /^>(?:[ \t>]|$)/.test(quoted[end]) ||
                omissionHeaderRe.test(nextTrimmed) ||
                escapedDirectiveRe.test(nextTrimmed) ||
                calloutHeaderRe.test(nextTrimmed) ||
                detailsDirectiveRe.test(nextTrimmed)
              ) {
                break;
              }
              end++;
            }
            const omission = parseOmissionQuote(quoted.slice(cursor, end));
            if (omission) {
              blocks.push(omission);
              cursor = end;
              while (cursor < quoted.length && !quoted[cursor].trim()) cursor++;
              handled = true;
              continue;
            }
          }
          if (cursor === 0) {
            const calloutMatch = calloutHeaderRe.exec(curTrimmed);
            if (calloutMatch) {
              const tone = calloutMatch[1].toLowerCase() as CalloutTone;
              const title = calloutMatch[2]?.trim() || undefined;
              const innerBlocks = parseLines(quoted.slice(1), article, depth + 1, footnoteLabels);
              if (innerBlocks.length || title) {
                blocks.push({ kind: 'callout', tone, ...(title ? { title } : {}), blocks: innerBlocks });
                handled = true;
                break;
              }
            }
            const detDir = detailsDirectiveRe.exec(curTrimmed);
            if (detDir && depth < 4) {
              const summary = inline(detDir[1]?.trim() || 'Details');
              blocks.push({ kind: 'details', summary, blocks: parseLines(quoted.slice(1), article, depth + 1, footnoteLabels) });
              handled = true;
              break;
            }
          }
          if (handled) {
            blocks.push({ kind: 'quote', blocks: parseLines(quoted.slice(cursor), article, depth + 1, footnoteLabels) });
          }
          break;
        }
        if (handled) continue;
      }
      blocks.push({ kind: 'quote', blocks: parseLines(quoted, article, depth + 1, footnoteLabels) });
      continue;
    }
    const heading = (article ? /^(#{1,6})[ \t]+(.+)$/s : /^(#{1,3}|-#)[ \t]+(.+)$/s).exec(line);
    const row = (article ? articleList : list).exec(line);
    if (heading) {
      flush();
      const children = article ? articleHeading(inline(heading[2])) : inline(heading[2]);
      blocks.push(heading[1] === '-#' ? { kind: 'subtext', children } : { kind: 'heading', level: heading[1].length, children });
    } else if (row) {
      flush();
      const start = row[1] ? Number(row[1]) : undefined;
      const last = article && !lines[i - 2]?.trim() ? undefined : blocks.at(-1);
      const entry: ListItem = {
        checked: row[2] === undefined ? undefined : row[2] !== ' ', children: inline(row[3])
      };
      if (depth < 8) {
        const nested: string[] = [];
        const markerIndent = visualIndent(line);
        const contentIndent = line.length - row[3].length;
        const minIndent = markerIndent + 2;
        while (i < lines.length) {
          const next = lines[i];
          if (!next.trim()) {
            if (!article || visualIndent(next) < minIndent) break;
            let look = i + 1;
            while (look < lines.length && !lines[look].trim() && visualIndent(lines[look]) >= minIndent) look++;
            if (look >= lines.length || !lines[look].trim() || visualIndent(lines[look]) < minIndent) break;
          } else if (visualIndent(next) < minIndent) {
            break;
          }
          i++;
          nested.push(next.slice(Math.min(contentIndent, next.search(/\S|$/))));
        }
        if (nested.length) entry.blocks = parseLines(nested, article, depth + 1, footnoteLabels);
      }
      if (last?.kind === 'list' && (last.start === undefined) === (start === undefined)) last.items.push(entry);
      else blocks.push({ kind: 'list', start, items: [entry] });
    } else if ((article ? /^\s*(?:-{3,}|\*{3,}|_{3,})\s*$/ : /^[ \t]*(?:---|\*\*\*)[ \t]*$/).test(line)) {
      flush();
      blocks.push({ kind: 'rule' });
    } else if (article && !line.trimStart().startsWith(':') && i < lines.length && defLineRe.test(lines[i])) {
      flush();
      const items: DefListItem[] = [];
      let curTerm = line.trim();
      while (curTerm) {
        const definitions: Block[][] = [];
        while (i < lines.length && defLineRe.test(lines[i])) {
          const dm = defLineRe.exec(lines[i])!;
          const defLines = [dm[1]];
          i++;
          while (i < lines.length && /^(?: {2,}|\t)/.test(lines[i]) && !defLineRe.test(lines[i])) {
            defLines.push(lines[i++].replace(/^(?: {1,4}|\t)/, ''));
          }
          definitions.push(parseLines(defLines, true, depth + 1, footnoteLabels));
        }
        items.push({ term: inline(curTerm), definitions });
        let look = i;
        while (look < lines.length && !lines[look].trim()) look++;
        if (
          look + 1 < lines.length &&
          lines[look].trim() &&
          !lines[look].trimStart().startsWith(':') &&
          defLineRe.test(lines[look + 1])
        ) {
          curTerm = lines[look].trim();
          i = look + 1;
        } else {
          curTerm = '';
        }
      }
      blocks.push({ kind: 'deflist', items });
    } else {
      const normalized = article ? line.replace(/^([ \t]*)\\>/, '$1>').trimEnd() : line;
      plain.push(normalized);
    }
  }
  flush();
  return blocks;
}

function articleHeading(nodes: Inline[]) {
  const children = nodes.filter(node => {
    if (node.kind !== 'link' || node.children.length !== 1) return true;
    const label = node.children[0];
    return label.kind !== 'text' || !/^[#¶]$/.test(label.value.trim());
  });
  const first = children[0];
  if (first?.kind === 'link' && first.href.includes('#') &&
    children.slice(1).every(node => node.kind === 'text' && !node.value.trim())) return first.children;
  return children;
}

// Index equal-length backtick runs once so unmatched openers never rescan the suffix.
function codeEnds(source: string) {
  const ends = new Map<number, number>();
  const previous = new Map<number, number>();
  for (const { 0: run, index } of source.matchAll(/`+|\n/g)) {
    if (run === '\n') {
      previous.clear();
      continue;
    }
    const start = previous.get(run.length);
    if (start !== undefined) ends.set(start, index);
    previous.set(run.length, index);
  }
  return ends;
}

const masked = /\[([^\[\]\n]+)\]\(((?:[^()[\]\n]|\([^()[\]\n]*\))+)\)/y;
// Saved references can contain a bracketed footnote number or a linked image.
const articleLink = /\[((?:[^\[\]\n]|\[[^\[\]\n]*\])+)\]\(((?:[^()[\]\n]|\([^()[\]\n]*\))+)\)/y;
const image = /!\[([^\[\]\n]*)\]\(((?:[^()[\]\n]|\([^()[\]\n]*\))+)\)/y;
const bare = /https?:\/\/(?:[^\s<>()"`]|\([^\s<>()"`]*\))+/iy;
const footnoteRefRe = /\[\^([^\s\]]{1,64})\]/y;

const tag = /#([a-z][\w-]{1,39}\b|_(?![\w-]))/iy;
const color = /^[a-f\d]{3}(?:[a-f\d]{3}|[a-f\d]{5})?$/i;
const word = /[\p{L}\p{M}\p{N}_]/u;
const dunder = /__(?:init|new|main|name|str|repr|class|dict|doc|file|all|call|self|enter|exit|len|iter|next|eq|hash|del|getattr|setattr|getitem|setitem)__/y;
const currencyLike = /^\d[\d,._]*(?:\s*(?:k|m|b|mm|bn|usd|eur|gbp|cad|aud|\/[a-z]+)\b)?$/i;
const mathSignal = /[\\=^_<>±×÷≤≥≈∑∫∈→⇒∀∃∞∂∇α-ωΑ-Ω]|[+\-*/]\s*[A-Za-z0-9\\({]/;

function matchInlineMath(source: string, i: number): { end: number; value: string } | null {
  if (i > 0 && (source[i - 1] === '\\' || source[i - 1] === '$')) return null;
  const next = source[i + 1];
  if (!next || next === '$' || /\s/.test(next)) return null;
  const limit = Math.min(source.length, i + 514);
  for (let j = i + 1; j < limit; j++) {
    const ch = source[j];
    if (ch === '\n' || ch === '`') return null;
    if (ch === '\\') {
      j++;
      continue;
    }
    if (ch === '$') {
      if (j === i + 1 || /\s/.test(source[j - 1])) return null;
      const after = source[j + 1] ?? '';
      if (after === '$' || /\d/.test(after)) return null;
      const expr = source.slice(i + 1, j);
      if (currencyLike.test(expr)) return null;
      if (/\s/.test(expr) && !mathSignal.test(expr)) return null;
      if (/^\d[\d,.]*\s*(?:[-–—]|to|and|or)\b/i.test(expr)) return null;
      return { end: j + 1, value: expr };
    }
  }
  return null;
}

export function parseInline(
  source: string,
  interactive = true,
  mode: 'message' | 'article' | 'plain' = 'message',
  footnoteLabels?: Map<string, string>,
  inTableCell = false
): Inline[] {
  const nodes: Inline[] = [];
  const article = mode === 'article';
  const stack: { marker: string; at: number }[] = [];
  const ends = source.includes('`') ? codeEnds(source) : undefined;
  let start = 0;
  function pushText(val: string) {
    if (!val) return;
    const prev = nodes.at(-1);
    if (prev?.kind === 'text' && (!stack.length || stack.at(-1)!.at < nodes.length - 1)) {
      prev.value += val;
    } else {
      nodes.push({ kind: 'text', value: val });
    }
  }
  function text(to: number) {
    if (to > start) pushText(source.slice(start, to));
  }

  function beforeClosers(end: number) {
    for (let k = stack.length - 1; k >= 0; k--) {
      const { marker } = stack[k];
      if (!source.endsWith(marker, end)) break;
      end -= marker.length;
    }
    return end;
  }

  for (let i = 0; i < source.length;) {
    const ch = source[i];
    if (mode === 'plain' && ch !== 'h' && ch !== 'H') {
      i++;
      continue;
    }
    if (ch === '`') {
      const end = ends?.get(i);
      let j = i + 1;
      while (source[j] === ch) j++;
      if (end !== undefined) {
        text(i);
        const value = source.slice(j, end);
        const padded = value.startsWith(' ') && value.endsWith(' ') && value.trim();
        nodes.push({ kind: 'code', value: padded ? value.slice(1, -1) : value });
        start = j = end + (j - i);
      }
      i = j;
      continue;
    }
    if (article && ch === '\\') {
      escapedDirectiveInlineRe.lastIndex = i;
      if (escapedDirectiveInlineRe.test(source)) {
        text(i);
        pushText('[!');
        start = i = i + 3;
        continue;
      }
    }
    if (article && inTableCell && ch === '[') {
      inlineOmissionRe.lastIndex = i;
      const om = inlineOmissionRe.exec(source);
      if (om) {
        const kind = OMISSION_KIND_MAP[om[1].toLowerCase()];
        if (kind) {
          text(i);
          const id = om[2]?.trim() || undefined;
          let label = om[3]?.trim() ?? '';
          let sourceUrl = om[4] && safeExternalLink(om[4]) ? om[4] : undefined;
          if (!sourceUrl && label) {
            const trailingParenLink = /\s*\(\[([^\[\]\n]+)\]\(((?:[^()[\]\n]|\([^()[\]\n]*\))+)\)\)\s*$/.exec(label);
            const trailingLink = trailingParenLink ?? /\s*\[([^\[\]\n]+)\]\(((?:[^()[\]\n]|\([^()[\]\n]*\))+)\)\s*$/.exec(label);
            if (trailingLink && safeExternalLink(trailingLink[2])) {
              sourceUrl = trailingLink[2];
              label = label.slice(0, trailingLink.index).trim();
            }
          }
          nodes.push({
            kind: 'omission',
            omissionKind: kind,
            ...(id ? { id } : {}),
            label,
            ...(sourceUrl ? { sourceUrl } : {})
          });
          start = i = inlineOmissionRe.lastIndex;
          continue;
        }
      }
    }
    if (article && ch === '$') {
      const m = matchInlineMath(source, i);
      if (m) {
        text(i);
        nodes.push({ kind: 'math', value: m.value });
        start = i = m.end;
        continue;
      }
    }
    if (article && footnoteLabels && ch === '[' && source[i + 1] === '^') {
      footnoteRefRe.lastIndex = i;
      const fn = footnoteRefRe.exec(source);
      if (fn) {
        const label = footnoteLabels.get(fn[1]);
        if (label) {
          text(i);
          nodes.push({ kind: 'footnoteRef', id: fn[1], label });
          start = i = footnoteRefRe.lastIndex;
          continue;
        }
      }
    }
    if (interactive && !article && ch === '#' && (!i || /[\s,(*~|]/.test(source[i - 1]) || (i === start && stack.length))) {
      tag.lastIndex = i;
      if (tag.test(source)) {
        const end = beforeClosers(tag.lastIndex);
        const name = source.slice(i + 1, end);
        if (color.test(name) || (name !== '_' && name.length < 2)) {
          i = end;
          continue;
        }
        text(i);
        nodes.push({ kind: name === '_' ? 'channel' : 'tag', value: name });
        start = i = end;
        continue;
      }
    }
    if (interactive && (ch === '[' || (article && ch === '!'))) {
      const token = ch === '!' ? image : article ? articleLink : masked;
      token.lastIndex = i;
      const match = token.exec(source);
      if (match) {
        if (safeExternalLink(match[2])) {
          text(i);
          image.lastIndex = 0;
          const thumb = article && ch === '[' && image.exec(match[1]);
          nodes.push(ch === '!' || (thumb && thumb[0] === match[1])
            ? {
                kind: 'image',
                href: match[2],
                ...(thumb && safeExternalLink(thumb[2]) ? { src: thumb[2] } : {}),
                value: thumb ? thumb[1] : match[1]
              }
            : { kind: 'link', href: match[2], children: parseInline(match[1], false, mode, footnoteLabels) });
          start = i + match[0].length;
        }
        i += match[0].length;
        continue;
      }
    }
    if (interactive && (ch === 'h' || ch === 'H')) {
      bare.lastIndex = i;
      const match = bare.exec(source);
      if (match) {
        let end = bare.lastIndex;
        while (end > i && ".,;:!?']".includes(source[end - 1])) end--;
        end = beforeClosers(end);
        const value = source.slice(i, end);
        if (safeExternalLink(value)) {
          text(i);
          nodes.push({ kind: 'url', value });
          start = end;
        }
        i = end;
        continue;
      }
    }
    if ((article ? '*_~' : '*_~|').includes(ch)) {
      const from = i++;
      while (source[i] === ch) i++;
      const run = source.slice(from, i);
      if (run !== '***' && !formats[run]) continue;
      if (run === '__') {
        dunder.lastIndex = from;
        if (dunder.test(source)) {
          i = dunder.lastIndex;
          continue;
        }
      }
      const before = source[from - 1] ?? '';
      const after = source[i] ?? '';
      const filename = after === '.' && word.test(source[i + 1] ?? '');
      if (before && !/\s/.test(before) && !word.test(after) && !filename) {
        let remaining = run;
        while (stack.length && remaining.startsWith(stack.at(-1)!.marker)) {
          text(from);
          const { marker, at } = stack.pop()!;
          const children = nodes.splice(at + 1);
          nodes[at] = { kind: article && marker === '__' ? 'strong' : formats[marker], children };
          remaining = remaining.slice(marker.length);
          start = i - remaining.length;
        }
        if (remaining !== run) continue;
      }
      // Keep unmatched delimiters literal. Bound nesting and the cost of folding children.
      if (stack.length < 12 && after && !/\s/.test(after) && !word.test(before)) {
        text(from);
        for (const marker of run === '***' ? ['**', '*'] : [run]) {
          stack.push({ marker, at: nodes.length });
          nodes.push({ kind: 'text', value: marker });
        }
        start = i;
      }
      continue;
    }
    i++;
  }
  text(source.length);
  if (stack.length && nodes.every(n => n.kind === 'text')) return [{ kind: 'text', value: source }];
  return nodes;
}

export function markdownTags(blocks: Block[], includeHeadings = true) {
  const tags = new Set<string>();
  function inline(nodes: Inline[]) {
    for (const node of nodes) {
      if (node.kind === 'tag') tags.add(node.value.toLowerCase());
      else if ('children' in node) inline(node.children);
    }
  }
  function visit(blocks: Block[]) {
    for (const block of blocks) {
      if (block.kind === 'quote' || block.kind === 'callout') visit(block.blocks);
      else if (block.kind === 'details') {
        inline(block.summary);
        visit(block.blocks);
      } else if (block.kind === 'table') {
        for (const cell of block.header) inline(cell);
        for (const row of block.rows) {
          for (const cell of row) inline(cell);
        }
      } else if (block.kind === 'deflist') {
        for (const item of block.items) {
          inline(item.term);
          for (const def of item.definitions) visit(def);
        }
      } else if (block.kind === 'footnotes') {
        for (const fn of block.items) visit(fn.blocks);
      } else if (block.kind === 'list') {
        for (const row of block.items) {
          inline(row.children);
          if (row.blocks) visit(row.blocks);
        }
      } else if ('children' in block && (includeHeadings || block.kind !== 'heading')) inline(block.children);
    }
  }
  visit(blocks);
  return tags;
}
