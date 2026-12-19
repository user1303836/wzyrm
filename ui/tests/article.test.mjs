import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  articleContent, articleExcerpt, articleImageUrls, articleNeedsMediaHydration,
  articlePreview, articleSource, copyableText, isMeaningfulFigureCaption, isSocialDomain, linkMediaMap
} from '../src/lib/article.ts';
import { parseMarkdown } from '../src/lib/markdown.ts';

const url = 'https://journal.example/room';
const title = 'Notes from a room';
const first = 'The first sound in the room is a **quiet pulse** from the tape recorder.';
const second = 'Close the door and listen to the spaces between the notes before moving the microphone.';
const third = 'For the second take we put a pair of microphones at the far end of the room.';
const flat = [title, first.replaceAll('**', ''), second, 'The next take', third].join('\n');
const rich = ['# NOTES   from a room!', first, second, '## The next take', third].join('\n\n');
const link = { url, title, description: 'A short field guide.', article_markdown: rich, article_text: flat };
const kinds = blocks => blocks.map(b => b.kind);

test('expanded archives and copies prefer the structured source while previews stay compact', () => {
  const saved = Object.freeze({ ...link, article_text: 'Stale flattened version' });
  assert.equal(articleSource(saved), rich);
  assert.equal(articlePreview(saved), saved.description);
  const { blocks, markdown, text, summary } = articleContent(saved);
  assert.deepEqual(kinds(blocks), ['paragraph', 'paragraph', 'heading', 'paragraph']);
  assert.equal(blocks[0].children[1].kind, 'strong');
  assert.equal(blocks[2].level, 2);
  assert.equal(markdown, rich.slice(rich.indexOf('\n\n') + 2));
  assert.equal(text, flat.split('\n').slice(1).join('\n\n'));
  assert.equal(summary, link.description);
  assert.equal(copyableText(url, saved), text);
  assert.equal(copyableText('My own note', saved), 'My own note');
  assert.equal(articleContent({ ...link, description: text.slice(0, 90) + '…' }).summary, '');
  assert.equal(articlePreview({ title, article_text: flat }).startsWith('The first sound'), true);
  assert.equal(articlePreview({ title, article_markdown: rich }), text);
});

test('only a matching first heading or line is removed, including inline markup and Unicode', () => {
  for (const header of ['# Notes from a room', '### **Notes** from a room.', 'Notes—FROM a ROOM…',
    '[Notes from a room](https://journal.example)', '# Notes from a room [¶](https://journal.example/#notes)']) {
    const { markdown } = articleContent({ title, article_markdown: header + '\r\n\r\nOpening.\r\n\r\n## ' + title });
    assert.equal(markdown, 'Opening.\n\n## ' + title, header);
  }
  assert.equal(articleContent({ title: 'ÉTUDE', article_text: 'E\u0301tude!\nOpening' }).text, 'Opening');
  for (const header of ['## Notes from a room again', 'Notes from a room are here.', '```\nNotes from a room\n```', '- ' + title, '> ' + title]) {
    const source = header + '\n\nOpening.';
    assert.equal(articleContent({ title, article_markdown: source }).markdown, source);
  }
  assert.equal(articleContent({ article_markdown: '# Title\n\nText' }).blocks[0].level, 1);
  assert.equal(articleContent({ title: '!!!', article_text: '???\nhello' }).text, '???\nhello');
});

test('single-newline legacy Markdown and plain archives recover prose and short section headings', () => {
  for (const record of [{ article_text: flat }, { article_markdown: flat }, { article_text: flat, article_markdown: ' ' }]) {
    const { blocks, text } = articleContent({ title, ...record });
    assert.deepEqual(kinds(blocks), ['paragraph', 'paragraph', 'heading', 'paragraph']);
    assert.equal(blocks[2].children[0].value, 'The next take');
    assert.equal(text, flat.split('\n').slice(1).join('\n\n'));
  }
  const old = first + '\n' + second + '\nWhat changes?\n' + third;
  assert.equal(articleContent({ article_markdown: old }).markdown, first + '\n\n' + second + '\n\n## What changes?\n\n' + third);
  assert.equal(articleContent({ article_text: second + '\nA short sentence.\n' + third }).blocks[1].kind, 'paragraph');
  assert.equal(articleContent({ title, article_text: flat, article_markdown: '# ' + title }).text,
    flat.split('\n').slice(1).join('\n\n'));
});

test('short posts, verse, intentional line breaks and code keep their line structure', () => {
  for (const value of ['Morning\nA bell rings\nOver the bay\nAnother morning', 'Mix one\nMix two\nMix three',
    'if (ready) {\n  play()\n}\nstop()', '    first()\n    second()', 'Two words\n1, 2, 3\nA last line']) {
    const { blocks, text } = articleContent({ article_text: value });
    assert.deepEqual(kinds(blocks), ['paragraph']);
    assert.equal(text, value);
  }
  const verse = second + '  \nThe next take  \n' + third;
  assert.equal(articleContent({ article_markdown: verse }).markdown, verse);
  const explicit = second + '\nThe next take\n\n' + third;
  assert.equal(articleContent({ article_markdown: explicit }).markdown, explicit);
});

test('social text stays literal, preserves hashtags and allows the archived FXTwitter quote', () => {
  const value = [second, 'The next take', third, '# Recording today', '- Not a list', '#audio || filters'].join('\n');
  for (const domain of ['x.com', 'mobile.twitter.com', 'fxtwitter.com', 'www.bsky.app', 'old.reddit.com', 'youtube.com']) {
    assert.equal(isSocialDomain(domain), true);
    const { text, blocks } = articleContent({ domain, article_text: value, article_markdown: value });
    assert.equal(text, value);
    assert.deepEqual(kinds(blocks), ['paragraph']);
    assert.equal(blocks[0].children[0].value, value);
  }
  assert.equal(isSocialDomain('box.com'), false);
  const post = '# Recording today\n- First take\nhttps://example.org/listen';
  const literal = articleContent({ domain: 'x.com', article_markdown: post });
  assert.deepEqual(kinds(literal.blocks[0].children), ['text', 'url']);
  assert.equal(literal.text, post);
  const quoted = articleContent({
    domain: 'x.com', article_text: post + '\n\nQuoted A (@a):\nA take.',
    article_markdown: post + '\n\n> **A (@a)**\n> A take.'
  });
  assert.deepEqual(kinds(quoted.blocks), ['paragraph', 'quote']);
  assert.equal(quoted.blocks[1].blocks[0].children[0].kind, 'strong');
  assert.equal(quoted.text, post + '\n\nQuoted A (@a):\nA take.');
});

test('lists, quoted paragraphs, code, rules and six heading ranks render without message-only syntax', () => {
  const source = [
    '## [Setup](https://journal.example/#setup)[#](https://journal.example/#setup)',
    '- First\n  - Nested `input`\n- Second', '3. **Record**\n4. Listen', '> *One*\n>\n> Two',
    '````ts\n  const a = 3;\n\n\n  // ```\n````', '---', '#### Level four', '##### Level five',
    '###### Level six', '#audio || things || #_', '![Signal](https://journal.example/wave.png)', '*A diagram.*'
  ].join('\n\n');
  const { blocks, text } = articleContent({ article_markdown: source });
  assert.deepEqual(kinds(blocks), ['heading', 'list', 'list', 'quote', 'fence', 'rule', 'heading', 'heading', 'heading',
    'paragraph', 'paragraph', 'paragraph']);
  assert.deepEqual(blocks[0].children, [{ kind: 'text', value: 'Setup' }]);
  assert.equal(blocks[1].items.length, 2);
  assert.equal(blocks[1].items[0].blocks[0].items[0].children[1].kind, 'code');
  assert.equal(blocks[2].start, 3);
  assert.equal(blocks[2].items[0].children[0].kind, 'strong');
  assert.deepEqual(kinds(blocks[3].blocks), ['paragraph', 'paragraph']);
  assert.deepEqual(blocks[4], { kind: 'fence', language: 'ts', value: '  const a = 3;\n\n\n  // ```' });
  assert.deepEqual(blocks.slice(6, 9).map(b => b.level), [4, 5, 6]);
  assert.deepEqual(blocks[9].children, [{ kind: 'text', value: '#audio || things || #_' }]);
  assert.equal(blocks[10].children[0].kind, 'image');
  assert.match(text, /- First\n  - Nested input\n- Second\n\n3\. Record\n4\. Listen/);
  assert.equal(parseMarkdown('#### Level four')[0].kind, 'paragraph');
  assert.equal(parseMarkdown('one\n\ntwo').length, 1);
});

test('legacy prose surrounding a fenced program or lists does not change their contents', () => {
  const code = [second, 'A section', third].join('\n');
  const raw = [first, '```md', code, '```', '- one', '- two', '1. test', '2. ship', third].join('\n');
  const { blocks } = articleContent({ article_markdown: raw });
  assert.deepEqual(kinds(blocks), ['paragraph', 'fence', 'list', 'list', 'paragraph']);
  assert.equal(blocks[1].value, code);
  assert.equal(blocks[2].items.length, 2);
  assert.equal(blocks[3].items.length, 2);
});

test('links and referenced figures are safe, including nested labels in old archives', () => {
  const source = '[**site**](https://example.org/page_(A)) [[2]](https://example.org/#cite-2)\n\n' +
    '[![Cover](https://example.org/cover.png)](https://example.org/full.png)\n\n' +
    '![bad](javascript:alert(1)) [other](data:text/html,x) <script>pretend()</script>';
  const { blocks } = articleContent({ article_markdown: source });
  assert.equal(blocks[0].children[0].children[0].kind, 'strong');
  assert.equal(blocks[0].children.at(-1).kind, 'link');
  assert.deepEqual(kinds(blocks[1].children), ['image']);
  assert.deepEqual(kinds(blocks[2].children), ['text']);
});

test('cover images, captions and the title stay separate from the prose in both copies', () => {
  const cover = '---\n\n![](https://example.org/cover.jpg)\n\nOpening scene.\n\n';
  const figure = '![' + title + ' — Figure 1](https://example.org/one.jpg)';
  const body = [second, figure, '*Room layout.*', third].join('\n\n');
  const saved = articleContent({ title, article_markdown: cover + '### ' + title + '\n\n' + body });
  assert.equal(saved.markdown, cover + body);
  assert.deepEqual(kinds(saved.blocks), ['rule', 'paragraph', 'paragraph', 'paragraph', 'paragraph', 'paragraph', 'paragraph']);
  assert.equal(saved.blocks[4].children[0].value, 'Figure 1');
  assert.equal(saved.text, ['Opening scene.', second, 'Room layout.', third].join('\n\n'));
});

test('descriptions stay plain, missing fields are safe and previews stop at the excerpt budget', () => {
  const description = '# Travel\n**Verbatim**';
  assert.equal(articleSource({ description }), '');
  assert.equal(articlePreview({ description }), description);
  assert.equal(articleContent({ description }).text, description);
  assert.equal(articlePreview({ title, description: title }), '');
  assert.deepEqual(articleContent({}).blocks, []);
  assert.equal(articlePreview(), '');
  const { blocks } = articleContent(link);
  const excerpt = articleExcerpt(blocks, 125);
  assert.equal(excerpt[0].children[1].kind, 'strong');
  assert.ok(excerpt.at(-1).children[0].value.endsWith('…'));
  assert.ok(excerpt.length < blocks.length);
});

test('inline article figure helpers filter generic captions, preserve linked image src, and detect unhydrated articles', () => {
  assert.equal(isMeaningfulFigureCaption('Figure 1 (01-liquid-ui)'), true);
  assert.equal(isMeaningfulFigureCaption('Architecture overview'), true);
  for (const blank of ['', '   ', 'image', 'Image', 'photo', 'diagram', '123', 'https://cdn.example/a.png', 'diagram_01.png']) {
    assert.equal(isMeaningfulFigureCaption(blank), false, `expected ${JSON.stringify(blank)} to be skipped`);
  }

  const md = 'Intro.\n\n![Figure 1](https://cdn.example/one.png)\n\n[![Cover](https://cdn.example/cover.png)](https://example.org/full)';
  const { blocks } = articleContent({ article_markdown: md });
  assert.equal(blocks[2].children[0].kind, 'image');
  assert.equal(blocks[2].children[0].src, 'https://cdn.example/cover.png');
  assert.equal(blocks[2].children[0].href, 'https://example.org/full');
  assert.deepEqual(articleImageUrls(blocks), ['https://cdn.example/one.png', 'https://cdn.example/cover.png']);

  const map = linkMediaMap([{ url: 'https://cdn.example/one.png', blob_url: '/api/v1/blobs/aaa' }]);
  assert.equal(map.get('https://cdn.example/one.png')?.blob_url, '/api/v1/blobs/aaa');

  assert.equal(articleNeedsMediaHydration({ id: 'l1', status: 'ready', article_markdown: md, media_hydrated: false }), true);
  assert.equal(articleNeedsMediaHydration({ id: 'l1', status: 'ready', article_markdown: md, media_hydrated: true }), false);
  assert.equal(articleNeedsMediaHydration({ id: 'l1', status: 'pending', article_markdown: md, media_hydrated: false }), false);
  assert.equal(articleNeedsMediaHydration({ id: 'l1', status: 'ready', article_markdown: 'Just text.', media_hydrated: false }), false);
});

test('research cards and Reader separate author lists from abstracts, reviews and links', () => {
  for (const [domain, detail, section] of [
    ['arxiv.org', 'arXiv 1706.03762v7 · cs.CL, cs.LG', ''],
    ['openreview.net', 'ICLR 2025 · Poster', 'Public reviews'],
    ['huggingface.co', 'arXiv 2310.06825 · 63 upvotes', 'Related links']
  ]) {
    const authors = 'Li, Moore, Das, Fernández';
    const byline = authors + ' · ' + detail;
    const article_text = byline + '\n\nThis is the abstract.' + (section ? '\n\n'+ section + '\n\nMore details' : '');
    const link = { title: 'Paper', domain, article_text, article_markdown: article_text, description: byline.slice(0, 19) + '…' };
    const { paper, text, blocks, markdown } = articleContent(link);
    assert.equal(paper.authors, authors);
    assert.equal(paper.detail, detail);
    assert.equal(paper.abstract, 'This is the abstract.');
    assert.equal(text.split(authors).length, 2);
    assert.equal(blocks[1].kind, 'heading');
    assert.ok(markdown.includes('## Abstract'));
    if (section) assert.ok(markdown.includes('## ' + section));
    assert.equal(articleContent({ ...link, domain: 'example.org' }).paper, undefined);
  }
});
