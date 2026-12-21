import assert from 'node:assert/strict';
import { test } from 'node:test';
import { highlight, languageLabel } from '../src/lib/highlight.ts';
import { markdownTags, parseMarkdown } from '../src/lib/markdown.ts';
import { itemTitle } from '../src/lib/quickFind.ts';
import { planPosts } from '../src/lib/stagedFiles.ts';

test('a fence keeps its literal content until a matching close, or the end of this message', () => {
  const source = '````py\r\n# comment #private\r\n  print("**literal**")\r\n```\r\n~~~~\r\n````\r\n~~~ts\nx = 1';
  assert.deepEqual(parseMarkdown(source), [
    { kind: 'fence', language: 'py', value: '# comment #private\n  print("**literal**")\n```\n~~~~' },
    { kind: 'fence', language: 'ts', value: 'x = 1' }
  ]);
  assert.deepEqual(parseMarkdown('```\n\none\n\n```'), [{ kind: 'fence', language: '', value: '\none\n' }]);
  assert.equal(parseMarkdown('next message')[0].kind, 'paragraph');
});

const inline = source => parseMarkdown(source)[0].children;

test('inline backtick runs match exactly, shielding inner formatting, links and tags', () => {
  assert.deepEqual(inline('one `*a* #tag https://example.org`, `` backtick `inside` ``!'), [
    { kind: 'text', value: 'one ' }, { kind: 'code', value: '*a* #tag https://example.org' },
    { kind: 'text', value: ', ' }, { kind: 'code', value: 'backtick `inside`' }, { kind: 'text', value: '!' }
  ]);
  assert.deepEqual(inline('`` `inside` ``'), [{ kind: 'code', value: '`inside`' }]);
  assert.deepEqual(inline('`open with ``ok``'), [{ kind: 'text', value: '`open with ' }, { kind: 'code', value: 'ok' }]);
});

test('masked links only admit explicit web and email schemes and keep punctuation outside bare links', () => {
  for (const href of ['https://example.org/a_(b)', 'HTTP://example.com', 'mailto:a@b.test?subject=Hello']) {
    assert.deepEqual(inline('[read](' + href + ')'), [{ kind: 'link', href, children: [{ kind: 'text', value: 'read' }] }]);
  }
  const url = 'https://example.com/foo_bar_baz/*sample*/a_(b)#tag';
  assert.deepEqual(inline('(' + url + ').'), [
    { kind: 'text', value: '(' }, { kind: 'url', value: url }, { kind: 'text', value: ').' }
  ]);
  for (const bad of ['javascript:alert(1)', 'VBscript:show()', 'data:text/html,x', '//example.org', 'file:///foo',
    'java\tscript:alert(1)', 'https://', 'https:\\evil', 'mailto:', 'mailto://evil', 'mailto:a@b.test?attach=/local',
    'mailto:a@b.test?subject=test%0d%0aInjected', 'https://x.test/"onload="evil']) {
    assert.equal(inline('[click](' + bad + ')').some(node => node.kind === 'link' || node.kind === 'url'), false, bad);
  }
  const literal = '<script>alert(1)</script> <img onerror=alert(1) src=x>';
  assert.deepEqual(inline(literal), [{ kind: 'text', value: literal }]);
});

test('emphasis, strike, underline and spoilers nest without formatting identifiers or filenames', () => {
  for (const [marker, kind] of [['*', 'em'], ['_', 'em'], ['**', 'strong'], ['~~', 'strike'], ['__', 'underline'], ['||', 'spoiler']]) {
    assert.deepEqual(inline(marker + 'a phrase' + marker), [{ kind, children: [{ kind: 'text', value: 'a phrase' }] }]);
  }
  const combined = inline('***both***')[0];
  assert.equal(combined.kind, 'strong');
  assert.deepEqual(combined.children, inline('*both*'));
  assert.deepEqual(inline('**outer _inner_**')[0].children, inline('outer _inner_'));
  assert.deepEqual(inline('**outer *inner***')[0].children, inline('outer *inner*'));
  assert.deepEqual(inline('[**read**](https://example.org)')[0].children, inline('**read**'));
  for (const literal of ['snake_case_name', 'porch_keys_118bpm.wav', 'a__b__c', 'foo_bar_', '_part_.rs', '__init__',
    'π_β_δ', '__name__', '2 * 3 * 4', 'array[i] *scale*factor', 'not *closed', 'x ** y', 'one ~ two']) {
    assert.deepEqual(inline(literal), [{ kind: 'text', value: literal }], literal);
  }
  assert.deepEqual(inline('**https://example.org/hi_there**')[0].children, inline('https://example.org/hi_there'));
});

test('tags and the Scratchpad mention work in headings, while color codes and URL fragments stay text', () => {
  const blocks = parseMarkdown('# Session #Beats\n## Take two\n### **Ready**\n#tag #_ #_internal #ff00aa https://example.org/#fragment');
  assert.deepEqual(blocks.map(b => b.level ?? b.kind), [1, 2, 3, 'paragraph']);
  assert.equal(blocks[0].children.at(-1).value, 'Beats');
  assert.equal(blocks[2].children[0].kind, 'strong');
  assert.deepEqual(blocks[3].children.filter(n => n.kind === 'tag' || n.kind === 'channel'), [
    { kind: 'tag', value: 'tag' }, { kind: 'channel', value: '_' }
  ]);
  assert.equal(inline('**#studio**')[0].children[0].kind, 'tag');
  assert.equal(inline('#### Four')[0].value, '#### Four');
});

test('adjacent quotes merge and a triple quote keeps the remaining blocks in the same message', () => {
  const blocks = parseMarkdown('> **first** #inside\n> second\noutside\n>>> forever\n# Title\n> `nested`\n~~~sh\n#literal\n~~~');
  assert.deepEqual(blocks.map(b => b.kind), ['quote', 'paragraph', 'quote']);
  assert.deepEqual(blocks[0].blocks, parseMarkdown('**first** #inside\nsecond'));
  assert.deepEqual(blocks[2].blocks.map(b => b.kind), ['paragraph', 'heading', 'quote', 'fence']);
  assert.deepEqual(blocks[2].blocks[2].blocks[0].children, [{ kind: 'code', value: 'nested' }]);
  assert.equal(blocks[2].blocks[3].value, '#literal');
  assert.equal(inline('>no space')[0].value, '>no space');
});

test('lists group adjacent rows, preserve numbering, and expose task state, subtext and dividers', () => {
  const source = '- one\n* **two**\n- [ ] later\n- [X] done\n4. step #keys\n5. `code`\n---\n-# small *note*\n***';
  const blocks = parseMarkdown(source);
  assert.deepEqual(blocks.map(b => b.kind), ['list', 'list', 'rule', 'subtext', 'rule']);
  assert.deepEqual(blocks[0].items.map(it => it.checked), [undefined, undefined, false, true]);
  assert.deepEqual(blocks[0].items[1].children, inline('**two**'));
  assert.equal(blocks[1].start, 4);
  assert.deepEqual(blocks[1].items[0].children, inline('step #keys'));
  assert.deepEqual(blocks[3].children, inline('small *note*'));
  const plain = 'first   line\n\n  another\n123.45\n---more';
  assert.deepEqual(parseMarkdown(plain), [{ kind: 'paragraph', children: [{ kind: 'text', value: plain }] }]);
});

test('splitting a capture carries prose tags and skips both kinds of fenced and inline code', () => {
  const source = '`a #nope` `` #alsoNo `etc` ``\n> #Quote\n~~~bash\n#shell\n~~~\n- [x] **#Keep**\n#keep';
  assert.equal(planPosts(source, [{}, {}], true)[1].body, '#quote #keep');
});

test('Python highlighting distinguishes comments, calls, numbers and escaped strings without altering the clipboard text', () => {
  assert.equal(languageLabel('PY'), 'Python');
  const source = 'def play(sample):\n    # volume\n    print("#literal", 0.75, "a\\"b")';
  const tokens = highlight(source, 'py');
  assert.equal(tokens.map(t => t.value).join(''), source);
  for (const [kind, value] of [['keyword', 'def'], ['comment', '# volume'], ['name', 'play'], ['number', '0.75'],
    ['string', '"#literal"'], ['string', '"a\\"b"']]) {
    assert.ok(tokens.some(t => t.kind === kind && t.value === value), value);
  }
  for (const lang of ['', 'wat', 'constructor', '__proto__']) {
    assert.deepEqual(highlight(source, lang), [{ kind: 'plain', value: source }]);
  }
});

test('programming language families recognize aliases, keywords, quoted strings and comments', () => {
  for (const [ids, label, keyword, comment] of [
    ['python py', 'Python', 'def', '#'], ['js jsx javascript', 'JavaScript', 'const', '//'],
    ['ts tsx typescript', 'TypeScript', 'interface', '//'], ['rs rust', 'Rust', 'fn', '//'],
    ['go golang', 'Go', 'func', '//'], ['c h', 'C', 'int', '//'], ['cpp c++', 'C++', 'namespace', '//'],
    ['swift', 'Swift', 'guard', '//'], ['java', 'Java', 'public', '//'], ['kotlin kt', 'Kotlin', 'fun', '//'],
    ['bash sh zsh shell', 'Bash', 'echo', '#'], ['sql', 'SQL', 'SeLeCt', '--']
  ]) {
    for (const id of ids.split(' ')) {
      const source = keyword + ' "5" ' + comment + ' note\n';
      const tokens = highlight(source, id);
      assert.equal(languageLabel(id), label, id);
      assert.deepEqual(tokens.filter(t => t.kind !== 'plain').map(t => t.kind), ['keyword', 'string', 'comment'], id);
      assert.equal(tokens.map(t => t.value).join(''), source);
    }
  }
  assert.equal(highlight('/* across\nlines */', 'js')[0].kind, 'comment');
  assert.equal(highlight('`some\ntext`', 'go')[0].kind, 'string');
  assert.equal(highlight('"""doc\nstring"""', 'py')[0].kind, 'string');
  assert.equal(highlight('$HOME', 'sh')[0].kind, 'name');
});

test('configuration formats distinguish keys, comments and literal values', () => {
  for (const [id, key, assignment, comment] of [
    ['json', '"active"', ': true', ''], ['jsonc', '"active"', ': true', '// note'],
    ['toml', 'active', ' = true', '# note'], ['yaml', 'active', ': true', '# note'], ['yml', 'active', ': true', '# note']
  ]) {
    const source = key + assignment + ' ' + comment;
    const tokens = highlight(source, id);
    assert.equal(tokens.map(t => t.value).join(''), source);
    assert.equal(tokens[0].kind, 'name', id);
    assert.equal(tokens[0].value, key);
    assert.ok(tokens.some(t => t.kind === 'keyword' && t.value === 'true'));
    if (comment) assert.deepEqual(tokens.at(-1), { kind: 'comment', value: comment });
  }
  assert.deepEqual(highlight('[drums.kick]', 'toml'), [{ kind: 'name', value: '[drums.kick]' }]);
});

test('web snippets, diffs and Markdown highlight structure without turning input into HTML', () => {
  for (const [aliases, source, required] of [
    ['html xml svelte', '<p id="a">Hello</p><!-- end -->', ['keyword', 'name', 'string', 'comment']],
    ['css scss', '.track { color: #abc; width: 30px; }', ['name', 'keyword', 'number']],
    ['diff patch', '@@ -1 +1 @@\n-old\n+new\n same', ['keyword', 'removed', 'added']],
    ['markdown md', '# Title\n- `code` and **bold**', ['keyword', 'string', 'name']]
  ]) {
    for (const id of aliases.split(' ')) {
      const tokens = highlight(source, id);
      assert.equal(tokens.map(t => t.value).join(''), source);
      for (const kind of required) assert.ok(tokens.some(t => t.kind === kind), id + ' ' + kind);
    }
  }
});

test('very long delimiter runs and incomplete markup stay bounded without dropping code', { timeout: 4000 }, () => {
  const stars = '*'.repeat(180_000);
  const ticks = '`'.repeat(180_000);
  for (const literal of ['before ' + stars, 'before ' + ticks, '['.repeat(100_000) + 'broken](https://',
    '_x_'.repeat(40_000), '`bad*'.repeat(12_000)]) {
    const start = performance.now();
    const blocks = parseMarkdown(literal);
    assert.ok(performance.now() - start < 1500, 'adversarial input took too long');
    assert.equal(blocks.length, 1);
  }
  assert.equal(parseMarkdown('> '.repeat(50_000) + 'quoted')[0].kind, 'quote');
  const dense = 'const x = 12;\n'.repeat(8_000);
  for (const [input, id] of [[dense, 'ts'], [ticks, 'markdown'], ['${'.repeat(40_000), 'bash']]) {
    const tokens = highlight(input, id);
    assert.ok(tokens.length < 4100);
    assert.equal(tokens.map(t => t.value).join(''), input);
  }
});

test('formatted URLs and tags close their own delimiters and keep punctuation inside identifiers', () => {
  const url = 'https://example.org/foo_bar/*name*/a_b';
  assert.deepEqual(inline('***' + url + '***.')[0], { kind: 'strong', children: [{ kind: 'em', children: [{ kind: 'url', value: url }] }] });
  const blocks = parseMarkdown('_#piano_ __#synth__ and #drum_loop #trailing_');
  assert.deepEqual([...markdownTags(blocks)], ['piano', 'synth', 'drum_loop', 'trailing_']);
  assert.deepEqual(blocks[0].children[2], { kind: 'underline', children: [{ kind: 'tag', value: 'synth' }] });
  assert.deepEqual(inline('```#inside``` #after'), [{ kind: 'code', value: '#inside' }, { kind: 'text', value: ' ' }, { kind: 'tag', value: 'after' }]);
});

test('one-line navigation titles read like the rendered note and keep spoilers hidden', () => {
  assert.equal(itemTitle({ body: '# A **small** `snippet` #guitar\nNotes' }), 'A small snippet #guitar');
  assert.equal(itemTitle({ body: '> [listen](https://studio.test) and ||secret||' }), 'listen and Spoiler');
  assert.equal(itemTitle({ body: '```py\ndef hello():\n    pass\n```' }), 'Python code');
  assert.equal(itemTitle({ body: '~~~\nraw\n~~~' }), 'Code');
  assert.equal(itemTitle({ body: '- [x] Check __levels__' }), 'Check levels');
  const note = { body: '**First** version' };
  assert.equal(itemTitle(note), 'First version');
  note.body = '# Revision';
  assert.equal(itemTitle(note), 'Revision');
});

test('language hints are normalized independently from the fenced source and never become markup', () => {
  const code = '<!-- unchanged -->\n# comment #ignore\nconst value = "1";\n';
  const hints = [
    ['py', 'Python'], ['JS', 'JavaScript'], ['tsx', 'TypeScript'], ['rs', 'Rust'], ['golang', 'Go'],
    ['h', 'C'], ['c++', 'C++'], ['swift', 'Swift'], ['java', 'Java'], ['kt', 'Kotlin'], ['zsh', 'Bash'],
    ['sql', 'SQL'], ['Json', 'JSON'], ['jsonc', 'JSONC'], ['toml', 'TOML'], ['yml', 'YAML'],
    ['html', 'HTML'], ['xml', 'XML'], ['svelte', 'Svelte'], ['css', 'CSS'], ['scss', 'SCSS'],
    ['patch', 'Diff'], ['md', 'Markdown'], ['custom-lang', 'custom-lang'], ['<script>', ''], ['', '']
  ];
  for (const [id, label] of hints) {
    for (const marker of ['```', '~~~']) {
      const blocks = parseMarkdown(marker + id + '\n' + code + '\n' + marker);
      assert.deepEqual(blocks, [{ kind: 'fence', language: id, value: code }]);
      assert.equal(languageLabel(blocks[0].language), label);
      assert.equal(highlight(blocks[0].value, id).map(token => token.value).join(''), code);
      assert.equal(markdownTags(blocks).size, 0);
    }
  }
});

test('markdown fences preserve nested bare, tagged, indented and multi-level code blocks', () => {
  const inner = [
    '---',
    'name: find-references',
    '---',
    '',
    '# Find references',
    '',
    '```',
    'references/<slug>/board.json',
    '```',
    '',
    '- Step 1:',
    '  ```',
    '  echo hi',
    '  ```',
    '- Step 2',
    '',
    '```json',
    '{"url": "https://example.org", "tag": "#inside"}',
    '```',
    '',
    '~~~',
    '```',
    '~~~',
    '',
    '````',
    '```py',
    'x = 1',
    '```',
    '````',
    '',
    'Final line.'
  ].join('\n');

  const single = parseMarkdown('```md\n' + inner + '\n```');
  assert.deepEqual(single, [{ kind: 'fence', language: 'md', value: inner }]);
  assert.equal(markdownTags(single).size, 0);

  const wrapped = parseMarkdown('Intro note.\n\n```markdown\n' + inner + '\n```\n\nFollow-up #after');
  assert.deepEqual(wrapped.map(b => b.kind), ['paragraph', 'fence', 'paragraph']);
  assert.equal(wrapped[1].language, 'markdown');
  assert.equal(wrapped[1].value, inner);
  assert.deepEqual([...markdownTags(wrapped)], ['after']);

  const nestedMd = '# Outer\n\n```md\n# Inner\n\n```\nbare\n```\n\nInner end.\n```\n\nOuter end.';
  assert.deepEqual(parseMarkdown('```md\n' + nestedMd + '\n```'), [{ kind: 'fence', language: 'md', value: nestedMd }]);

  const tight = 'Run this:\n```\nnpm test\n```\n\nDone.';
  assert.deepEqual(parseMarkdown('```md\n' + tight + '\n```'), [{ kind: 'fence', language: 'md', value: tight }]);

  const backToBackClose = 'Run this:\n```\nnpm test\n```';
  assert.deepEqual(parseMarkdown('```md\n' + backToBackClose + '\n```'), [{ kind: 'fence', language: 'md', value: backToBackClose }]);

  const plainOuter = '# Prompt\n\n```\nexample\n```\n\n```json\n{"ok":true}\n```\n\nEnd.';
  assert.deepEqual(parseMarkdown('```\n' + plainOuter + '\n```'), [{ kind: 'fence', language: '', value: plainOuter }]);

  const tildeOuter = '# Tilde\n\n~~~\ninner\n~~~\n\nEnd.';
  assert.deepEqual(parseMarkdown('~~~md\n' + tildeOuter + '\n~~~'), [{ kind: 'fence', language: 'md', value: tildeOuter }]);

  // Compact previews truncate long markdown fences after a closed inner bare block.
  const truncated = '```md\n# Title\n\n```\ninner\n```\n\nMore text cut off mid-sentence';
  assert.deepEqual(parseMarkdown(truncated), [{
    kind: 'fence',
    language: 'md',
    value: '# Title\n\n```\ninner\n```\n\nMore text cut off mid-sentence'
  }]);
});

test('separate fences, unclosed inner markers and adversarial fence spam do not falsely merge or stall', { timeout: 4000 }, () => {
  const twoTagged = parseMarkdown('```md\n# One\n```\n\nMiddle prose.\n\n```py\nx = 1\n```');
  assert.deepEqual(twoTagged.map(b => b.kind), ['fence', 'paragraph', 'fence']);
  assert.equal(twoTagged[0].value, '# One');
  assert.equal(twoTagged[2].value, 'x = 1');

  const mdThenBare = parseMarkdown('```md\n# One\n```\n\nOutput:\n\n```\nok\n```');
  assert.deepEqual(mdThenBare.map(b => b.kind), ['fence', 'paragraph', 'fence']);
  assert.equal(mdThenBare[0].value, '# One');
  assert.equal(mdThenBare[2].value, 'ok');

  const adjacent = parseMarkdown('```md\n# One\n```\n```md\n# Two\n```');
  assert.deepEqual(adjacent.map(b => b.kind), ['fence', 'fence']);
  assert.equal(adjacent[0].value, '# One');
  assert.equal(adjacent[1].value, '# Two');

  const tightSeparate = parseMarkdown('```md\n# One\n```\nRun:\n```\nok\n```');
  assert.deepEqual(tightSeparate.map(b => b.kind), ['fence', 'paragraph', 'fence']);

  const unclosedTaggedInner = parseMarkdown('```md\nType:\n```json\n{}\n```\nDone!');
  assert.deepEqual(unclosedTaggedInner.map(b => b.kind), ['fence', 'paragraph']);
  assert.equal(unclosedTaggedInner[0].value, 'Type:\n```json\n{}');

  const trailingBlankThenProse = parseMarkdown('```md\n# One\n\n```\nNext line');
  assert.deepEqual(trailingBlankThenProse.map(b => b.kind), ['fence', 'paragraph']);
  assert.equal(trailingBlankThenProse[0].value, '# One\n');

  const goTrailingBlank = parseMarkdown('```go\nfunc f() {}\n\n```\nOutput:\n```\nPASS\n```');
  assert.deepEqual(goTrailingBlank.map(b => b.kind), ['fence', 'paragraph', 'fence']);
  assert.equal(goTrailingBlank[0].language, 'go');
  assert.equal(goTrailingBlank[2].value, 'PASS');

  const spam = '```md\n\n```\nx\n'.repeat(12_000);
  const start = performance.now();
  const blocks = parseMarkdown(spam);
  assert.ok(performance.now() - start < 1500, 'adversarial fence spam took too long');
  assert.ok(blocks.length > 0);
});

test('nested lists in messages preserve hierarchy, tags and equally-indented siblings', () => {
  const blocks = parseMarkdown('- Parent #top\n  - Child #nested\n    - Grandchild\n- Sibling');
  assert.equal(blocks.length, 1);
  assert.equal(blocks[0].kind, 'list');
  assert.equal(blocks[0].items.length, 2);
  assert.equal(blocks[0].items[0].blocks?.[0].kind, 'list');
  assert.equal(blocks[0].items[0].blocks?.[0].items[0].blocks?.[0].kind, 'list');
  assert.deepEqual([...markdownTags(blocks)], ['top', 'nested']);

  const flatIndented = parseMarkdown('  - One\n  - Two');
  assert.equal(flatIndented.length, 1);
  assert.equal(flatIndented[0].items.length, 2);
  assert.equal(flatIndented[0].items[0].blocks, undefined);
});
