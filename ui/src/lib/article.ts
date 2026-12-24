import { fencedLineMask, parseInline, parseMarkdown, type Block, type Inline } from './markdown.ts';
import type { ArticleOmission, ArticleOmissionKind, LinkEmbed, LinkMedia } from './types';

type Archive = Partial<LinkEmbed>;

const inlineFigureFragment = /#wzyrm-(?:figure|svg|inline-img)-[a-z0-9_-]+$/i;

export function isInlineFigureUrl(url?: string): boolean {
  return Boolean(url && inlineFigureFragment.test(url.trim()));
}

export function mediaNeedsMat(media?: Pick<LinkMedia, 'transparent' | 'mime_type'> | null): boolean {
  if (!media) return false;
  if (typeof media.transparent === 'boolean') return media.transparent;
  return media.mime_type === 'image/svg+xml';
}

export function isSocialDomain(domain = '') {
  return /(?:^|\.)(?:(?:x|twitter|fxtwitter|vxtwitter|instagram|tiktok|youtube|soundcloud|reddit)\.com|bsky\.app|threads\.(?:net|com)|youtu\.be|redd\.it)$/i.test(domain);
}

export function articleSource(link?: Archive) {
  if (link?.article_markdown?.trim()) return link.article_markdown;
  return link?.article_text?.trim() ? link.article_text : '';
}

function cleanSource(value: string) {
  return value.replace(/\r\n?/g, '\n').replace(/^(?:[ \t]*\n)+/, '').trimEnd();
}

function key(value: string) {
  return value.normalize('NFKC').toLowerCase().replace(/[^\p{L}\p{N}\p{M}]/gu, '');
}

function inlineText(nodes: Inline[]): string {
  return nodes.map(node => {
    if (node.kind === 'break') return '\n';
    if (node.kind === 'footnoteRef') return `[${node.label}]`;
    return 'children' in node ? inlineText(node.children) : node.value;
  }).join('');
}

function blockText(block: Block): string {
  if (block.kind === 'rule' || block.kind === 'omission') return '';
  if (block.kind === 'fence' || block.kind === 'math') return block.value;
  if (block.kind === 'quote') return plainText(block.blocks);
  if (block.kind === 'callout') {
    const inner = plainText(block.blocks);
    return block.title ? (inner ? `${block.title}\n${inner}` : block.title) : inner;
  }
  if (block.kind === 'details') {
    const head = inlineText(block.summary);
    const body = plainText(block.blocks);
    return head && body ? `${head}\n${body}` : head || body;
  }
  if (block.kind === 'table') {
    const header = block.header.map(cell => inlineText(cell).replace(/\n+/g, ' ')).join('\t');
    const rows = block.rows.map(row => row.map(cell => inlineText(cell).replace(/\n+/g, ' ')).join('\t'));
    return [header, ...rows].filter(Boolean).join('\n');
  }
  if (block.kind === 'deflist') {
    return block.items.map(item => {
      const term = inlineText(item.term);
      const defs = item.definitions.map(d => plainText(d)).filter(Boolean).join('\n');
      return defs ? `${term}\n${defs}` : term;
    }).filter(Boolean).join('\n\n');
  }
  if (block.kind === 'footnotes') {
    return block.items.map(fn => `[${fn.label}] ${plainText(fn.blocks)}`).join('\n');
  }
  if (block.kind === 'list') {
    return block.items.map((row, i) => {
      const marker = block.start === undefined ? '- ' : (block.start + i) + '. ';
      const nested = row.blocks ? '\n' + plainText(row.blocks).replace(/^/gm, ' '.repeat(marker.length)) : '';
      const check = row.checked == null ? '' : row.checked ? '[x] ' : '[ ] ';
      return marker + check + inlineText(row.children) + nested;
    }).join('\n');
  }
  return inlineText(block.children);
}

function plainText(blocks: Block[]) {
  return blocks.filter(block => !figure(block)).map(blockText).filter(Boolean).join('\n\n');
}

function figure(block: Block) {
  if (block.kind !== 'paragraph' || block.children.length !== 1) return;
  const node = block.children[0];
  return node.kind === 'image' ? node : undefined;
}

function withoutTitle(source: string, title = '') {
  if (!title || !source) return source;
  // Some archives start with a cover and a one-line caption before the heading.
  const cover = /^(?:---\n+)?\[?!\[[^\n]+\n+(?:[^#\n][^\n]{0,160}\n+)?(?=#{1,6}[ \t])/.exec(source)?.[0] ?? '';
  const end = source.indexOf('\n', cover.length);
  const first = source.slice(cover.length, end < 0 ? undefined : end).trim();
  if (/^(?:```|~~~|>|[-*+]\s|\d+[.)]\s|!\[|\||<details\b|\$\$)/i.test(first)) return source;
  const label = inlineText(parseInline(first.replace(/^#{1,6}\s+/, ''), true, 'article'));
  const name = key(title);
  if (!name || key(label) !== name) return source;
  return end < 0 ? cover.trimEnd() : cover + source.slice(end + 1).replace(/^(?:[ \t]*\n)+/, '');
}

// Older extracts have one physical line per paragraph. Require adjacent prose
// before interpreting short lines, and leave intentional line breaks alone.
function recoverParagraphs(source: string) {
  if (source.length < 110 || !source.includes('\n') || /\n[ \t]*\n| {2}\n/.test(source)) return source;
  const lines = source.split('\n');
  const fenced = source.includes('```') || source.includes('~~~') ? fencedLineMask(lines) : null;
  const prose = lines.map((line, idx) =>
    !(fenced && fenced[idx]) && line.length >= 36 &&
    !/^(?:\s|[#>|:]|[-+*]\s|\d+[.)]\s|!\[|https?:|\$\$|<\/?(?:details|summary)\b|\[\^)/i.test(line) &&
    /[.!?。！？…][”’'")\]*]*$/u.test(line)
  );
  if (prose.filter(Boolean).length < 2) return source;
  const result: string[] = [];
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const heading = !prose[i] && prose[i + 1] && (!i || prose[i - 1]) &&
      line.length <= 60 && line.split(/\s+/).length <= 9 &&
      /^[\p{Lu}\p{Lt}\p{Lo}][\p{L}\p{M}\p{N} ’'&-]*\??$/u.test(line);
    if (i && (prose[i - 1] || prose[i])) result.push('');
    result.push(heading ? '## ' + line : line);
  }
  return result.join('\n');
}

function literal(text: string): Block {
  return { kind: 'paragraph', children: parseInline(text, true, 'plain') };
}

function postBlocks(source: string, text: string) {
  if (!text || source === text) return [literal(source)];
  // The social extractor appends a formatted article or quote to the original post.
  const split = source.search(/\n\n(?=## |\> )/);
  if (split > 0 && text.startsWith(source.slice(0, split))) {
    return [literal(source.slice(0, split)), ...parseMarkdown(source.slice(split + 2), 'article')];
  }
  return parseMarkdown(source, 'article');
}

export function paperSummary(link: Archive) {
  if (!['arxiv.org', 'openreview.net', 'huggingface.co'].includes(link.domain ?? '')) return;
  const text = link.article_text?.trim() ?? '';
  const split = text.indexOf('\n\n');
  const byline = text.slice(0, split);
  const description = link.description?.trim();
  if (split <= 0 || !description || !byline.startsWith(description.replace(/(?:…|\.{3})$/, '').trim())) return;
  const [first, ...rest] = byline.split(' · ');
  const authors = rest.length && !first.startsWith('arXiv ') ? first : '';
  const detail = authors ? rest.join(' · ') : byline;
  const body = text.slice(split + 2);
  const abstract = body.split('\n\n', 1)[0];
  return { authors, detail, abstract, body, byline };
}

export function articleContent(link: Archive) {
  const description = link.description?.trim() ?? '';
  const archive = articleSource(link);
  const social = isSocialDomain(link.domain);
  const post = social ? cleanSource(link.article_text ?? '') : '';
  let body = cleanSource(archive || description);
  let markdown = !!link.article_markdown?.trim();
  let blocks: Block[] = [];
  const paper = paperSummary(link);
  if (paper) {
    const sections = paper.body.replace(/\n\n(Public reviews|Related links)\n\n/g, '\n\n## $1\n\n');
    const abstract = '## Abstract\n\n' + sections;
    body = paper.byline + '\n\n' + abstract;
    blocks = [literal(paper.byline), ...parseMarkdown(abstract, 'article')];
  } else if (body && social) {
    blocks = postBlocks(body, post);
  } else if (archive) {
    body = withoutTitle(body, link.title);
    if (!body && markdown && link.article_text) {
      markdown = false;
      body = withoutTitle(cleanSource(link.article_text), link.title);
    }
    body = recoverParagraphs(body);
    blocks = parseMarkdown(body, 'article');
  } else if (body) {
    blocks = [literal(body)];
  }
  for (const block of blocks) {
    const image = figure(block);
    if (image && link.title && image.value.startsWith(link.title)) {
      const suffix = image.value.slice(link.title.length);
      if (!suffix || /^\s*[-–—:]\s+/.test(suffix)) image.value = suffix.replace(/^\s*[-–—:]\s+/, '');
    }
  }
  const text = post || plainText(blocks);
  const lead = key(description).slice(0, 60);
  const summary = lead && !key(text.slice(0, 240)).startsWith(lead) && key(description) !== key(link.title ?? '')
    ? description : '';
  return { blocks, text, markdown: markdown ? body : '', summary, paper };
}

export function articlePreview(link?: Archive) {
  if (!link) return '';
  const description = link.description?.trim();
  if (description && key(description) !== key(link.title ?? '')) return description;
  if (link.article_text?.trim()) return withoutTitle(cleanSource(link.article_text.slice(0, 600)), link.title);
  if (!link.article_markdown) return '';
  return articleContent({ ...link, article_markdown: link.article_markdown.slice(0, 800) }).text.slice(0, 600);
}

export function articleExcerpt(blocks: Block[], limit = 600) {
  const excerpt: Block[] = [];
  for (const block of blocks) {
    const value = blockText(block);
    if (value.length > limit) {
      if (limit > 40) excerpt.push(literal(value.slice(0, limit).trimEnd() + '…'));
      break;
    }
    excerpt.push(block);
    limit -= value.length;
  }
  return excerpt;
}

export function copyableText(body: string, link?: Archive) {
  const note = body?.trim();
  if (!link || (note && note !== link.url && note !== link.canonical_url)) return note;
  return articleContent(link).text || note;
}

export type ArticleRepresentationKind = 'markdown' | 'saved_text';

export interface ArticleRepresentation {
  kind: ArticleRepresentationKind;
  copyLabel: 'Copy Markdown' | 'Copy Saved Text';
  copyText: string;
  hasMarkdown: boolean;
  hasSavedText: boolean;
  canToggleSavedText: boolean;
}

export function articleRepresentation(link?: Archive, preferSavedText = false): ArticleRepresentation {
  const savedText = link?.article_text?.trim() ? link.article_text : '';
  const content = link ? articleContent(link) : null;
  const markdown = content?.markdown ?? '';
  const hasMarkdown = Boolean(markdown.trim());
  const hasSavedText = Boolean(savedText);
  const showingSavedText = preferSavedText && hasSavedText;
  const kind: ArticleRepresentationKind = showingSavedText || !hasMarkdown ? 'saved_text' : 'markdown';
  return {
    kind,
    copyLabel: kind === 'markdown' ? 'Copy Markdown' : 'Copy Saved Text',
    copyText: kind === 'markdown' ? markdown : (savedText || content?.text || ''),
    hasMarkdown,
    hasSavedText,
    canToggleSavedText: hasMarkdown && hasSavedText
  };
}

const genericFigureAlt = /^(?:image|img|photo|picture|diagram|figure|graphic|illustration|chart|screenshot|untitled|cover|banner|thumbnail|icon|logo|placeholder|\d+)$/i;
const bareImageFilename = /^[\w.-]+\.(?:png|jpe?g|webp|gif|avif|svg)$/i;

export function isMeaningfulFigureCaption(alt?: string): boolean {
  const value = alt?.trim() ?? '';
  if (!value) return false;
  if (genericFigureAlt.test(value)) return false;
  if (/^https?:\/\//i.test(value)) return false;
  if (bareImageFilename.test(value)) return false;
  return true;
}

// Keep verbose multi-sentence screen-reader aria-label prose on <img alt> without rendering it as a visual caption.
export function shouldShowAltAsCaption(alt?: string, hasAdjacentItalicCaption = false): boolean {
  if (hasAdjacentItalicCaption) return false;
  if (!isMeaningfulFigureCaption(alt)) return false;
  const trimmed = alt!.trim();
  if (trimmed.length > 140 && /[.!?]\s+\S/.test(trimmed)) return false;
  return true;
}

export function articleImageUrls(blocks: Block[]): string[] {
  const urls: string[] = [];
  const seen = new Set<string>();
  function visitInline(nodes: Inline[]) {
    for (const node of nodes) {
      if (node.kind === 'image') {
        const target = node.src ?? node.href;
        if (target && !seen.has(target)) {
          seen.add(target);
          urls.push(target);
        }
      } else if ('children' in node) {
        visitInline(node.children);
      }
    }
  }
  function visitBlocks(list: Block[]) {
    for (const block of list) {
      if (block.kind === 'quote' || block.kind === 'callout') visitBlocks(block.blocks);
      else if (block.kind === 'details') {
        visitInline(block.summary);
        visitBlocks(block.blocks);
      } else if (block.kind === 'table') {
        for (const cell of block.header) visitInline(cell);
        for (const row of block.rows) {
          for (const cell of row) visitInline(cell);
        }
      } else if (block.kind === 'deflist') {
        for (const item of block.items) {
          visitInline(item.term);
          for (const def of item.definitions) visitBlocks(def);
        }
      } else if (block.kind === 'footnotes') {
        for (const fn of block.items) visitBlocks(fn.blocks);
      } else if (block.kind === 'list') {
        for (const item of block.items) {
          visitInline(item.children);
          if (item.blocks) visitBlocks(item.blocks);
        }
      } else if ('children' in block) {
        visitInline(block.children);
      }
    }
  }
  visitBlocks(blocks);
  return urls;
}

export function linkMediaMap(media?: LinkMedia[]): Map<string, LinkMedia> {
  const map = new Map<string, LinkMedia>();
  if (!media) return map;
  for (const entry of media) {
    if (entry.url && entry.blob_url) map.set(entry.url, entry);
  }
  return map;
}

export function articleNeedsMediaHydration(link?: Archive): boolean {
  if (!link?.id || link.media_hydrated || link.status !== 'ready' || !link.article_markdown?.includes('![')) {
    return false;
  }
  const urls = articleImageUrls(articleContent(link).blocks).filter((u) => !isInlineFigureUrl(u));
  if (!urls.length) return false;
  const cached = linkMediaMap(link.media);
  return urls.some((u) => !cached.has(u));
}

export function articleOmissions(
  link?: Archive | null,
  blocks?: Block[],
  failedBlobUrls?: ReadonlySet<string>
): ArticleOmission[] {
  const parsedBlocks = blocks ?? (link ? articleContent(link).blocks : []);
  const byId = new Map<string, ArticleOmission>();
  const apiById = new Map<string, ArticleOmission>();
  const seenUrls = new Set<string>();
  const out: ArticleOmission[] = [];

  for (const entry of link?.omissions ?? []) {
    if (entry.id) apiById.set(entry.id, entry);
  }

  let seq = 0;
  function pushUnique(om: ArticleOmission) {
    if (om.id && byId.has(om.id)) return;
    if (om.source_url && seenUrls.has(om.source_url) && (om.kind === 'image_failed' || om.kind === 'svg_failed')) return;
    if (om.id) byId.set(om.id, om);
    if (om.source_url) seenUrls.add(om.source_url);
    out.push(om);
  }

  function visitBlocks(list: Block[]) {
    for (const block of list) {
      if (block.kind === 'omission') {
        const matched = block.id ? apiById.get(block.id) : undefined;
        pushUnique({
          id: block.id ?? matched?.id ?? `om-md-${++seq}`,
          kind: matched?.kind ?? block.omissionKind,
          label: block.label || matched?.label,
          source_url: block.sourceUrl || matched?.source_url,
          reason: matched?.reason
        });
      } else if (block.kind === 'quote' || block.kind === 'callout' || block.kind === 'details') {
        visitBlocks(block.blocks);
      } else if (block.kind === 'deflist') {
        for (const item of block.items) {
          for (const def of item.definitions) visitBlocks(def);
        }
      } else if (block.kind === 'footnotes') {
        for (const fn of block.items) visitBlocks(fn.blocks);
      } else if (block.kind === 'list') {
        for (const item of block.items) {
          if (item.blocks) visitBlocks(item.blocks);
        }
      }
    }
  }
  visitBlocks(parsedBlocks);

  // Merge any backend-provided omission entries not explicitly embedded as blocks (e.g. unbacked images / truncation).
  for (const entry of link?.omissions ?? []) {
    pushUnique(entry);
  }

  // Detect uncached or runtime-failed images without double-counting backend records or pending requests.
  const media = linkMediaMap(link?.media);
  const hydrated = Boolean(link?.media_hydrated);
  for (const url of articleImageUrls(parsedBlocks)) {
    const inline = isInlineFigureUrl(url);
    const hit = media.get(url);
    const runtimeFailed = Boolean(hit && failedBlobUrls?.has(hit.blob_url));
    const missingInline = inline && !hit;
    const missingHydratedRemote = !inline && hydrated && !hit;
    if (runtimeFailed || missingInline || missingHydratedRemote) {
      pushUnique({
        id: `om-img-${++seq}`,
        kind: inline || hit?.mime_type === 'image/svg+xml' ? 'svg_failed' : 'image_failed',
        source_url: url,
        reason: missingInline ? 'Archived diagram unavailable' : 'Image could not be cached offline'
      });
    }
  }

  return out;
}

const OMISSION_LABELS: Record<ArticleOmissionKind, [string, string]> = {
  interactive_chart: ['interactive chart', 'interactive charts'],
  canvas: ['canvas visual', 'canvas visuals'],
  embed: ['embedded widget', 'embedded widgets'],
  video: ['video', 'videos'],
  audio: ['audio clip', 'audio clips'],
  svg_failed: ['diagram', 'diagrams'],
  image_failed: ['image', 'images'],
  truncated: ['truncated section', 'truncated sections']
};

export function omissionKindTitle(kind: ArticleOmissionKind): string {
  switch (kind) {
    case 'interactive_chart': return 'Interactive chart';
    case 'canvas': return 'Canvas visual';
    case 'embed': return 'Embedded widget';
    case 'video': return 'Video';
    case 'audio': return 'Audio';
    case 'svg_failed': return 'Diagram';
    case 'image_failed': return 'Image';
    case 'truncated': return 'Article truncated';
  }
}

export function omissionKindReason(kind: ArticleOmissionKind): string {
  switch (kind) {
    case 'interactive_chart': return 'Interactive chart wasn’t archived offline';
    case 'canvas': return 'Script-rendered canvas wasn’t archived offline';
    case 'embed': return 'External embed wasn’t archived offline';
    case 'video': return 'Video wasn’t archived offline';
    case 'audio': return 'Audio wasn’t archived offline';
    case 'svg_failed': return 'Diagram wasn’t archived offline';
    case 'image_failed': return 'Image wasn’t archived offline';
    case 'truncated': return 'Archive reached the offline size limit — full text continues on source';
  }
}

export function summarizeArticleOmissions(omissions: ArticleOmission[]): string {
  if (!omissions.length) return '';
  const hasTruncated = omissions.some((o) => o.kind === 'truncated');
  const counts = new Map<ArticleOmissionKind, number>();
  for (const om of omissions) {
    if (om.kind === 'truncated') continue;
    counts.set(om.kind, (counts.get(om.kind) ?? 0) + 1);
  }

  const parts: string[] = [];
  for (const [kind, n] of counts) {
    const [singular, plural] = OMISSION_LABELS[kind];
    parts.push(`${n} ${n === 1 ? singular : plural}`);
  }

  if (!parts.length && hasTruncated) {
    return 'Archived copy was truncated at the size limit';
  }

  let phrase: string;
  if (parts.length === 1) {
    phrase = parts[0];
  } else if (parts.length === 2) {
    phrase = `${parts[0]} and ${parts[1]}`;
  } else {
    const total = [...counts.values()].reduce((a, b) => a + b, 0);
    phrase = `${total} items`;
  }

  const totalNonTrunc = [...counts.values()].reduce((a, b) => a + b, 0);
  const verb = totalNonTrunc === 1 ? 'wasn’t' : 'weren’t';
  const base = `${phrase} ${verb} archived offline`;
  return hasTruncated ? `${base} · copy truncated at size limit` : base;
}
