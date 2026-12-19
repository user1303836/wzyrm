import { safeExternalLink } from './externalLink.ts';

type Format = 'em' | 'strong' | 'strike' | 'underline' | 'spoiler';
const formats: Record<string, Format> = { '*': 'em', '_': 'em', '**': 'strong', '~~': 'strike', '__': 'underline', '||': 'spoiler' };

export type Inline =
  | { kind: Format; children: Inline[] }
  | { kind: 'text' | 'code' | 'url' | 'tag' | 'channel'; value: string }
  | { kind: 'image'; href: string; src?: string; value: string }
  | { kind: 'link'; href: string; children: Inline[] };

type ListItem = { checked?: boolean; children: Inline[]; blocks?: Block[] };

export type Block =
  | { kind: 'quote'; blocks: Block[] }
  | { kind: 'heading'; level: number; children: Inline[] }
  | { kind: 'rule' }
  | { kind: 'list'; start?: number; items: ListItem[] }
  | { kind: 'paragraph' | 'subtext'; children: Inline[] }
  | { kind: 'fence'; language: string; value: string };

const list = /^[ \t]*(?:[-*]|(\d{1,9})\.)[ \t]+(?:\[([ xX])\][ \t]+)?(.*)$/s;
const articleList = /^[ \t]*(?:[-*+]|(\d{1,9})[.)])[ \t]+(?:\[([ xX])\][ \t]+)?(.*)$/s;
const fence = /^[ \t]*(`{3,}|~{3,})(.*)$/s;

export function parseMarkdown(source: string, mode: 'message' | 'article' = 'message'): Block[] {
  return parseLines(source.replace(/\r\n?/g, '\n').split('\n'), mode === 'article');
}

function parseLines(lines: string[], article: boolean, depth = 0): Block[] {
  const blocks: Block[] = [];
  const plain: string[] = [];
  const inline = (source: string) => parseInline(source, true, article ? 'article' : 'message');
  function flush() {
    if (!plain.length) return;
    blocks.push({ kind: 'paragraph', children: inline(plain.join('\n')) });
    plain.length = 0;
  }

  for (let i = 0; i < lines.length;) {
    const line = lines[i++];
    if (article && !line.trim()) {
      flush();
      continue;
    }
    const opener = fence.exec(line);
    if (opener && !(opener[1][0] === '`' && opener[2].includes('`'))) {
      flush();
      const start = i;
      while (i < lines.length) {
        const close = fence.exec(lines[i]);
        if (close && close[1].startsWith(opener[1]) && !close[2].trim()) break;
        i++;
      }
      const language = opener[2].trim().split(/\s/, 1)[0];
      blocks.push({ kind: 'fence', language, value: lines.slice(start, i).join('\n') });
      i++;
      continue;
    }
    if (depth < 8 && (article ? /^>(?:[ \t]|$)/ : /^(?:>>>|>)(?:[ \t]|$)/).test(line)) {
      flush();
      const rest = line.startsWith('>>>');
      const quoted = [line.slice(rest ? 4 : 2)];
      while (i < lines.length && (rest || /^>(?:[ \t]|$)/.test(lines[i]))) {
        quoted.push(rest ? lines[i++] : lines[i++].slice(2));
      }
      blocks.push({ kind: 'quote', blocks: parseLines(quoted, article, depth + 1) });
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
      if (article && depth < 8) {
        const nested: string[] = [];
        const indent = line.length - row[3].length;
        while (i < lines.length && /^(?: {2}|\t)/.test(lines[i])) {
          const next = lines[i++];
          nested.push(next.slice(Math.min(indent, next.search(/\S|$/))));
        }
        if (nested.length) entry.blocks = parseLines(nested, article, depth + 1);
      }
      if (last?.kind === 'list' && (last.start === undefined) === (start === undefined)) last.items.push(entry);
      else blocks.push({ kind: 'list', start, items: [entry] });
    } else if ((article ? /^\s*(?:-{3,}|\*{3,}|_{3,})\s*$/ : /^[ \t]*(?:---|\*\*\*)[ \t]*$/).test(line)) {
      flush();
      blocks.push({ kind: 'rule' });
    } else {
      plain.push(article ? line.trimEnd() : line);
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

const tag = /#([a-z][\w-]{1,39}\b|_(?![\w-]))/iy;
const color = /^[a-f\d]{3}(?:[a-f\d]{3}|[a-f\d]{5})?$/i;
const word = /[\p{L}\p{M}\p{N}_]/u;
const dunder = /__(?:init|new|main|name|str|repr|class|dict|doc|file|all|call|self|enter|exit|len|iter|next|eq|hash|del|getattr|setattr|getitem|setitem)__/y;

export function parseInline(source: string, interactive = true, mode: 'message' | 'article' | 'plain' = 'message'): Inline[] {
  const nodes: Inline[] = [];
  const article = mode === 'article';
  const stack: { marker: string; at: number }[] = [];
  const ends = source.includes('`') ? codeEnds(source) : undefined;
  let start = 0;
  function text(to: number) {
    if (to > start) nodes.push({ kind: 'text', value: source.slice(start, to) });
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
            : { kind: 'link', href: match[2], children: parseInline(match[1], false, mode) });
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
      if (block.kind === 'quote') visit(block.blocks);
      else if (block.kind === 'list') block.items.forEach(row => inline(row.children));
      else if ('children' in block && (includeHeadings || block.kind !== 'heading')) inline(block.children);
    }
  }
  visit(blocks);
  return tags;
}
