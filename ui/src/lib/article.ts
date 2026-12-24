import { fencedLineMask, parseInline, parseMarkdown, type Block, type Inline } from './markdown.ts';
import type { LinkEmbed, LinkMedia } from './types';

type Archive = Partial<LinkEmbed>;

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
  return nodes.map(node => 'children' in node ? inlineText(node.children) : node.value).join('');
}

function blockText(block: Block): string {
  if (block.kind === 'rule') return '';
  if (block.kind === 'fence') return block.value;
  if (block.kind === 'quote') return plainText(block.blocks);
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
  if (/^(?:```|~~~|>|[-*+]\s|\d+[.)]\s|!\[)/.test(first)) return source;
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
    !(fenced && fenced[idx]) && line.length >= 36 && !/^(?:\s|[#>]|[-+*]\s|\d+[.)]\s|!\[|https?:)/i.test(line)
      && /[.!?。！？…][”’'")\]*]*$/u.test(line)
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
      if (block.kind === 'quote') visitBlocks(block.blocks);
      else if (block.kind === 'list') {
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
  const urls = articleImageUrls(articleContent(link).blocks);
  if (!urls.length) return false;
  const cached = linkMediaMap(link.media);
  return urls.some((u) => !cached.has(u));
}
