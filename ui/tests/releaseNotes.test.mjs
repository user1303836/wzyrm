import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  formatReleaseDate,
  formatReleaseDateExact,
  isSafeReleaseUrl,
  parseReleaseNotes,
  stripInstallFooter
} from '../src/lib/releaseNotes.ts';

const repoRoot = fileURLToPath(new URL('../../', import.meta.url));
const changelogPath = path.join(repoRoot, 'CHANGELOG.md');
const extractScriptPath = path.join(repoRoot, 'scripts', 'extract-changelog.sh');

function extractChangelogFromText(tag, text) {
  const version = tag.startsWith('v') ? tag.slice(1) : tag;
  const target = `## [${version}]`;
  const lines = text.replace(/\r\n/g, '\n').split('\n');
  const section = [];
  let found = false;

  for (const line of lines) {
    if (line.startsWith('## [')) {
      if (found) break;
      if (line.startsWith(target)) {
        found = true;
        continue;
      }
    }
    if (found && /^\[[^\]]+\]:\s+https?:\/\//.test(line)) {
      break;
    }
    if (found) {
      section.push(line);
    }
  }

  while (section.length > 0 && section[0] === '') section.shift();
  while (section.length > 0 && section[section.length - 1] === '') section.pop();

  if (section.length > 0) {
    return `${section.join('\n')}\n`;
  }
  return `Release v${version} — see [CHANGELOG.md](https://github.com/user1303836/wzyrm/blob/main/CHANGELOG.md) for details.\n`;
}

function extractChangelog(tag, filePath = changelogPath) {
  const version = tag.startsWith('v') ? tag.slice(1) : tag;
  if (!existsSync(filePath)) {
    return `Release v${version}\n`;
  }
  return extractChangelogFromText(tag, readFileSync(filePath, 'utf8'));
}

function collectInline(blocks, result = []) {
  for (const block of blocks) {
    if (block.children) {
      const visit = nodes => {
        for (const node of nodes) {
          result.push(node);
          if (node.children) visit(node.children);
        }
      };
      visit(block.children);
    }
    if (block.items) {
      for (const item of block.items) {
        const visit = nodes => {
          for (const node of nodes) {
            result.push(node);
            if (node.children) visit(node.children);
          }
        };
        visit(item.children);
        if (item.blocks) collectInline(item.blocks, result);
      }
    }
    if (block.blocks) collectInline(block.blocks, result);
  }
  return result;
}

function plainText(nodes) {
  return nodes.map(node => ('children' in node ? plainText(node.children) : node.value)).join('');
}

test('parses real CHANGELOG release bodies (v0.4.9, v0.4.10, v0.4.11) with clean structure and no leaked markdown', () => {
  for (const [tag, expectedSections] of [
    ['v0.4.11', ['Improved']],
    ['v0.4.10', ['Added', 'Fixed']],
    ['v0.4.9', ['Fixed']]
  ]) {
    const raw = extractChangelog(tag);
    const parsed = parseReleaseNotes(raw, tag);
    assert.equal(parsed.isEmpty, false, tag);
    assert.equal(parsed.hasLeadParagraph, true, tag);
    assert.equal(parsed.blocks[0].kind, 'paragraph', tag);

    const headings = parsed.blocks
      .filter(block => block.kind === 'heading')
      .map(block => plainText(block.children));
    assert.deepEqual(headings, expectedSections, tag);

    const lists = parsed.blocks.filter(block => block.kind === 'list');
    assert.equal(lists.length, expectedSections.length, tag);
    for (const list of lists) {
      assert.ok(list.items.length >= 1, tag);
      for (const item of list.items) {
        assert.equal(item.children[0].kind, 'strong', `${tag} bullet should start with bold lead-in`);
      }
    }

    const inlines = collectInline(parsed.blocks);
    assert.ok(inlines.some(node => node.kind === 'code'), `${tag} should retain inline code spans`);
    assert.ok(inlines.some(node => node.kind === 'strong'), `${tag} should retain bold emphasis`);
    for (const node of inlines) {
      if (node.kind === 'text') {
        assert.doesNotMatch(node.value, /\*\*|`/, `${tag} leaked raw markdown: ${node.value}`);
      }
    }
  }
});

test('strips Install & Verify footer across LF and CRLF line endings', () => {
  const lf = 'Summary line.\n\n### Fixed\n- One fix.\n\n---\n\n### Install & Verify\n- **macOS** — Open `.dmg`';
  const crlf = lf.replace(/\n/g, '\r\n');
  for (const input of [lf, crlf]) {
    const parsed = parseReleaseNotes(input, '0.4.11');
    assert.equal(parsed.isEmpty, false);
    assert.equal(parsed.blocks.some(b => b.kind === 'heading' && /Install/i.test(plainText(b.children))), false);
    assert.equal(parsed.blocks.at(-1).kind, 'list');
  }
  assert.equal(stripInstallFooter('### Install & Verify\n- macOS'), '');
});

test('strips redundant leading version headings while preserving meaningful titles and sections', () => {
  for (const heading of [
    '# v0.4.11',
    '## v0.4.11',
    '## [0.4.11] - 2026-12-19',
    '## [v0.4.11](https://github.com/user1303836/wzyrm/releases/tag/v0.4.11) (2026-12-19)',
    '# wzyrm v0.4.11',
    '## Release v0.4.11',
    "# What's new in v0.4.11",
    '## What’s New in 0.4.11',
    '# **v0.4.11**'
  ]) {
    const parsed = parseReleaseNotes(`${heading}\n\n---\n\n### Fixed\n- Crisp patch notes.`, '0.4.11');
    assert.equal(parsed.isEmpty, false, heading);
    assert.equal(parsed.blocks[0].kind, 'heading', heading);
    assert.equal(plainText(parsed.blocks[0].children), 'Fixed', heading);
  }

  // Meaningful release headline must NOT be stripped.
  const titled = parseReleaseNotes('# v0.4.11 — Editorial Notes Overhaul\n\n- Easier to read.', '0.4.11');
  assert.equal(titled.blocks[0].kind, 'heading');
  assert.equal(plainText(titled.blocks[0].children), 'v0.4.11 — Editorial Notes Overhaul');

  // Heading-only release body becomes cleanly empty.
  assert.deepEqual(parseReleaseNotes('# v0.4.11', '0.4.11'), {
    blocks: [],
    hasLeadParagraph: false,
    isEmpty: true
  });
});

test('handles plain text, multi-paragraph notes, nested bullets, ordered lists, code fences, and links', () => {
  const plain = parseReleaseNotes('First paragraph explaining the update.\n\nSecond paragraph with more context.');
  assert.equal(plain.isEmpty, false);
  assert.equal(plain.hasLeadParagraph, false);
  assert.equal(plain.blocks.length, 2);
  assert.equal(plain.blocks[0].kind, 'paragraph');
  assert.equal(plain.blocks[1].kind, 'paragraph');

  const rich = [
    '### Highlights',
    '',
    '- **Parent item:** See [docs](https://wzyrm.com/docs) and `wzyrm doctor`.',
    '  - Nested child with *emphasis*',
    '    - Deep grandchild',
    '',
    '* Loose sibling bullet merges cleanly',
    '',
    '1. First step',
    '',
    '2. Second step',
    '',
    '5. Non-contiguous step',
    '',
    '> Helpful upgrade note with https://wzyrm.com/install.sh',
    '',
    '```bash',
    '<!-- preserved inside fence -->',
    'wzyrm doctor',
    '```'
  ].join('\n');

  const parsed = parseReleaseNotes(rich, '0.4.12');
  assert.equal(parsed.blocks[0].kind, 'heading');
  assert.equal(parsed.blocks[1].kind, 'list');
  // Loose unordered bullets merge into one cohesive list.
  assert.equal(parsed.blocks[1].items.length, 2);
  const nested = parsed.blocks[1].items[0].blocks;
  assert.equal(nested?.[0]?.kind, 'list');
  assert.equal(nested[0].items[0].blocks?.[0]?.kind, 'list');
  // Contiguous loose ordered items merge while explicit jumps remain distinct.
  assert.equal(parsed.blocks[2].kind, 'list');
  assert.equal(parsed.blocks[2].start, 1);
  assert.equal(parsed.blocks[2].items.length, 2);
  assert.equal(parsed.blocks[3].kind, 'list');
  assert.equal(parsed.blocks[3].start, 5);
  assert.equal(parsed.blocks[4].kind, 'quote');
  assert.equal(parsed.blocks[5].kind, 'fence');
  assert.match(parsed.blocks[5].value, /<!-- preserved inside fence -->/);

  const links = collectInline(parsed.blocks).filter(n => n.kind === 'link' || n.kind === 'url');
  assert.deepEqual(
    links.map(n => (n.kind === 'link' ? n.href : n.value)),
    ['https://wzyrm.com/docs', 'https://wzyrm.com/install.sh']
  );
});

test('neutralizes HTML and XSS injection payloads and rejects unsafe link schemes', () => {
  const payload = [
    '<!-- Release notes generated automatically -->',
    '<script>alert("xss")</script>',
    '<img src=x onerror=alert(1)> <svg onload=alert(1)>',
    '- [js](javascript:alert(1))',
    '- [upper](JaVaScRiPt:alert(1))',
    '- [data](data:text/html,<script>alert(1)</script>)',
    '- [vbs](vbscript:msgbox(1))',
    '- [file](file:///etc/passwd)',
    '- [mail](mailto:ops@example.com)',
    '- [proto](//evil.example/x)',
    '- [quote](https://evil.example/"onclick="alert(1))',
    '- ![badimg](javascript:alert(1))',
    '- [good](https://github.com/user1303836/wzyrm/releases/tag/v0.4.11)'
  ].join('\n');

  const parsed = parseReleaseNotes(payload, '0.4.11');
  const inlines = collectInline(parsed.blocks);

  // Standalone HTML comment stripped cleanly.
  assert.equal(
    inlines.some(n => n.kind === 'text' && n.value.includes('Release notes generated')),
    false
  );

  // Raw HTML stays harmless literal text (never executable markup).
  assert.ok(inlines.some(n => n.kind === 'text' && n.value.includes('<script>alert("xss")</script>')));
  assert.ok(inlines.some(n => n.kind === 'text' && n.value.includes('<img src=x onerror=alert(1)>')));

  // Only the validated https link survives as a clickable link node.
  const clickable = inlines.filter(n => n.kind === 'link' || n.kind === 'url' || n.kind === 'image');
  assert.equal(clickable.length, 1);
  assert.equal(clickable[0].kind, 'link');
  assert.equal(clickable[0].href, 'https://github.com/user1303836/wzyrm/releases/tag/v0.4.11');

  // Downgraded mailto retains visible label text without becoming a link.
  assert.ok(inlines.some(n => n.kind === 'text' && n.value === 'mail'));

  assert.equal(isSafeReleaseUrl('https://wzyrm.com'), true);
  assert.equal(isSafeReleaseUrl('http://example.com/path'), true);
  assert.equal(isSafeReleaseUrl('mailto:user@example.com'), false);
  assert.equal(isSafeReleaseUrl('javascript:alert(1)'), false);
  assert.equal(isSafeReleaseUrl('data:text/html,hi'), false);
  assert.equal(isSafeReleaseUrl(null), false);
});

test('returns clean empty state for missing, blank, or footer-only notes', () => {
  for (const input of [null, undefined, '', '   \n\t  ', '---\n\n### Install & Verify\n- macOS', '<!-- empty -->']) {
    assert.deepEqual(parseReleaseNotes(input, '0.4.11'), {
      blocks: [],
      hasLeadParagraph: false,
      isEmpty: true
    });
  }
});

test('formats release dates safely across ISO timestamps, date-only strings, and invalid values', () => {
  assert.match(formatReleaseDate('2026-12-19T18:00:00Z'), /2026/);
  assert.match(formatReleaseDate('2026-12-19'), /Dec 19, 2026|19 Dec 2026/);
  assert.match(formatReleaseDateExact('2026-12-19T18:00:00Z'), /2026/);
  for (const bad of [null, undefined, '', '   ', 'not-a-date', '2026-02-31']) {
    assert.equal(formatReleaseDate(bad), '');
    assert.equal(formatReleaseDateExact(bad), '');
  }
});

test('portable changelog extractor handles CRLF, reference-link boundaries, and missing tags', () => {
  const lf = readFileSync(changelogPath, 'utf8').replace(/\r\n/g, '\n');
  const crlf = lf.replace(/\n/g, '\r\n');
  for (const tag of ['v0.4.11', 'v0.4.10', 'v0.4.9', 'v0.1.0']) {
    assert.equal(extractChangelogFromText(tag, crlf), extractChangelogFromText(tag, lf), tag);
  }
  assert.doesNotMatch(extractChangelog('v0.1.0'), /^\[Unreleased\]:/m);
  assert.equal(
    extractChangelog('v99.99.99'),
    'Release v99.99.99 — see [CHANGELOG.md](https://github.com/user1303836/wzyrm/blob/main/CHANGELOG.md) for details.\n'
  );
  assert.equal(extractChangelog('v0.4.11', path.join(repoRoot, 'NO_SUCH_CHANGELOG.md')), 'Release v0.4.11\n');
});

test(
  'portable changelog extractor matches scripts/extract-changelog.sh byte-for-byte on Unix',
  { skip: process.platform === 'win32' ? 'bash script execution is Unix-only' : false },
  () => {
    for (const tag of ['v0.4.11', 'v0.4.10', 'v0.4.9', 'v0.1.0', 'v99.99.99']) {
      const fromScript = execFileSync(extractScriptPath, [tag, changelogPath], { encoding: 'utf8' });
      assert.equal(extractChangelog(tag), fromScript, `parity mismatch for ${tag}`);
    }
  }
);
