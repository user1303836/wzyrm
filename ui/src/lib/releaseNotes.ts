import { safeExternalLink } from './externalLink.ts';
import { parseMarkdown, type Block, type Inline } from './markdown.ts';

export interface ParsedReleaseNotes {
  blocks: Block[];
  hasLeadParagraph: boolean;
  isEmpty: boolean;
}

const installFooterPattern = /\n[ \t]*(?:---|\*\*\*|___)[ \t]*\n+[ \t]*#{1,6}[ \t]+Install\s*&\s*Verify\b[\s\S]*$/i;
const bareInstallFooterPattern = /(?:^|\n[ \t]*\n)[ \t]*#{1,6}[ \t]+Install\s*&\s*Verify\b[\s\S]*$/i;
const semverCore = String.raw`v?(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?`;
const trailingDate = String.raw`(?:\s*(?:[-–—·|]\s*|\(\s*)(?:\d{4}-\d{2}-\d{2}|[A-Za-z]{3,9}\s+\d{1,2},?\s+\d{4})\s*\)?)?`;
const headingPrefix = String.raw`(?:(?:wzyrm|release(?:\s+notes)?|version|what['’]s\s+new(?:\s+in)?|changelog)\s*(?:[-–—:·]\s*)?)?`;
const genericVersionHeading = new RegExp(`^${headingPrefix}\\[?${semverCore}\\]?${trailingDate}$`, 'i');

export function isSafeReleaseUrl(href: string | null | undefined): boolean {
  return typeof href === 'string' && /^https?:\/\//i.test(href) && safeExternalLink(href);
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

export function stripInstallFooter(source: string): string {
  return source
    .replace(/\r\n?/g, '\n')
    .replace(installFooterPattern, '')
    .replace(bareInstallFooterPattern, '')
    .replace(/(?:\n[ \t]*(?:---|\*\*\*|___)[ \t]*)+$/, '')
    .trim();
}

function stripStandaloneHtmlComments(source: string): string {
  const lines = source.split('\n');
  const out: string[] = [];
  let fence = '';
  for (const line of lines) {
    const marker = /^[ \t]*(`{3,}|~{3,})/.exec(line)?.[1];
    if (marker) {
      if (!fence) fence = marker;
      else if (marker.startsWith(fence) && line.trim() === marker) fence = '';
      out.push(line);
      continue;
    }
    if (!fence) {
      const trimmed = line.trim();
      if (trimmed.startsWith('<!--') && trimmed.endsWith('-->') && !trimmed.slice(4, -3).includes('-->')) {
        continue;
      }
    }
    out.push(line);
  }
  return out.join('\n').trim();
}

function inlinePlainText(nodes: Inline[]): string {
  return nodes.map(node => {
    if (node.kind === 'break') return '\n';
    if (node.kind === 'footnoteRef') return `[${node.label}]`;
    if (node.kind === 'omission') return '';
    return 'children' in node ? inlinePlainText(node.children) : node.value;
  }).join('');
}

function isRedundantVersionHeading(block: Block, version?: string | null): boolean {
  if (block.kind !== 'heading' || block.level > 3) return false;
  const text = inlinePlainText(block.children).trim();
  if (!text) return true;
  const cleanVersion = (version ?? '').trim().replace(/^v/i, '');
  if (cleanVersion) {
    const specific = new RegExp(
      `^${headingPrefix}\\[?v?${escapeRegExp(cleanVersion)}\\]?${trailingDate}$`,
      'i'
    );
    if (specific.test(text)) return true;
  }
  return block.level <= 2 && genericVersionHeading.test(text);
}

function sanitizeInline(nodes: Inline[]): Inline[] {
  const result: Inline[] = [];
  for (const node of nodes) {
    if (node.kind === 'link') {
      const children = sanitizeInline(node.children);
      if (isSafeReleaseUrl(node.href)) {
        result.push({ kind: 'link', href: node.href, children });
      } else {
        result.push(...children);
      }
    } else if (node.kind === 'url') {
      if (isSafeReleaseUrl(node.value)) result.push(node);
      else result.push({ kind: 'text', value: node.value });
    } else if (node.kind === 'image') {
      if (isSafeReleaseUrl(node.href)) result.push(node);
      else if (node.value) result.push({ kind: 'text', value: node.value });
    } else if (node.kind === 'omission') {
      continue;
    } else if ('children' in node) {
      result.push({ ...node, children: sanitizeInline(node.children) });
    } else {
      result.push(node);
    }
  }
  return result;
}

function sanitizeBlocks(blocks: Block[]): Block[] {
  const result: Block[] = [];
  for (const block of blocks) {
    if (block.kind === 'quote') {
      const inner = sanitizeBlocks(block.blocks);
      if (inner.length) result.push({ kind: 'quote', blocks: inner });
    } else if (block.kind === 'callout') {
      const inner = sanitizeBlocks(block.blocks);
      if (inner.length || block.title) result.push({ ...block, blocks: inner });
    } else if (block.kind === 'details') {
      const inner = sanitizeBlocks(block.blocks);
      result.push({ kind: 'details', summary: sanitizeInline(block.summary), blocks: inner });
    } else if (block.kind === 'table') {
      result.push({
        kind: 'table',
        align: block.align,
        header: block.header.map(sanitizeInline),
        rows: block.rows.map(row => row.map(sanitizeInline))
      });
    } else if (block.kind === 'deflist') {
      result.push({
        kind: 'deflist',
        items: block.items.map(item => ({
          term: sanitizeInline(item.term),
          definitions: item.definitions.map(sanitizeBlocks)
        }))
      });
    } else if (block.kind === 'footnotes') {
      result.push({
        kind: 'footnotes',
        items: block.items.map(fn => ({ ...fn, blocks: sanitizeBlocks(fn.blocks) }))
      });
    } else if (block.kind === 'omission') {
      if (block.label) result.push({ kind: 'paragraph', children: [{ kind: 'text', value: block.label }] });
    } else if (block.kind === 'list') {
      const items = block.items.map(item => ({
        ...item,
        children: sanitizeInline(item.children),
        blocks: item.blocks ? sanitizeBlocks(item.blocks) : undefined
      }));
      const prev = result.at(-1);
      const mergeUnordered = prev?.kind === 'list' && prev.start === undefined && block.start === undefined;
      const mergeOrdered =
        prev?.kind === 'list' &&
        prev.start !== undefined &&
        block.start !== undefined &&
        prev.start + prev.items.length === block.start;
      if (mergeUnordered || mergeOrdered) {
        prev.items.push(...items);
      } else {
        result.push({ kind: 'list', start: block.start, items });
      }
    } else if (block.kind === 'heading') {
      const children = sanitizeInline(block.children);
      if (inlinePlainText(children).trim()) {
        result.push({ kind: 'heading', level: block.level, children });
      }
    } else if (block.kind === 'paragraph' || block.kind === 'subtext') {
      const children = sanitizeInline(block.children);
      if (inlinePlainText(children).trim()) {
        result.push({ kind: block.kind, children });
      }
    } else {
      result.push(block);
    }
  }
  return result;
}

export function parseReleaseNotes(
  raw: string | null | undefined,
  version?: string | null
): ParsedReleaseNotes {
  const stripped = stripStandaloneHtmlComments(stripInstallFooter(raw ?? ''));
  if (!stripped) {
    return { blocks: [], hasLeadParagraph: false, isEmpty: true };
  }
  const blocks = sanitizeBlocks(parseMarkdown(stripped, 'article'));
  if (blocks.length && isRedundantVersionHeading(blocks[0], version)) {
    blocks.shift();
    while (blocks[0]?.kind === 'rule') blocks.shift();
  }
  while (blocks.at(-1)?.kind === 'rule') blocks.pop();
  if (!blocks.length) {
    return { blocks: [], hasLeadParagraph: false, isEmpty: true };
  }
  const hasStructuredFollowup = blocks.slice(1).some(b => b.kind === 'heading' || b.kind === 'list');
  const hasLeadParagraph = blocks[0].kind === 'paragraph' && hasStructuredFollowup;
  return { blocks, hasLeadParagraph, isEmpty: false };
}

export function formatReleaseDate(iso: string | null | undefined): string {
  const trimmed = iso?.trim();
  if (!trimmed) return '';
  const dateOnly = /^(\d{4})-(\d{2})-(\d{2})$/.exec(trimmed);
  if (dateOnly) {
    const [, y, m, d] = dateOnly;
    const date = new Date(Date.UTC(Number(y), Number(m) - 1, Number(d)));
    if (Number.isNaN(date.getTime()) || date.getUTCMonth() !== Number(m) - 1 || date.getUTCDate() !== Number(d)) {
      return '';
    }
    return new Intl.DateTimeFormat(undefined, {
      month: 'short',
      day: 'numeric',
      year: 'numeric',
      timeZone: 'UTC'
    }).format(date);
  }
  const date = new Date(trimmed);
  if (Number.isNaN(date.getTime())) return '';
  return new Intl.DateTimeFormat(undefined, {
    month: 'short',
    day: 'numeric',
    year: 'numeric'
  }).format(date);
}

export function formatReleaseDateExact(iso: string | null | undefined): string {
  const trimmed = iso?.trim();
  if (!trimmed) return '';
  if (/^\d{4}-\d{2}-\d{2}$/.test(trimmed)) return formatReleaseDate(trimmed);
  const date = new Date(trimmed);
  if (Number.isNaN(date.getTime())) return '';
  return new Intl.DateTimeFormat(undefined, {
    dateStyle: 'long',
    timeStyle: 'short'
  }).format(date);
}
