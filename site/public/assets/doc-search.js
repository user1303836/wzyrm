import { openDialog } from './shared.js';

function normalize(text) {
  return text.toLowerCase().replaceAll('#_', 'scratchpad').replaceAll('⌘', ' command ').replaceAll('⇧', ' shift ')
    .replace(/\bwi\W?fi\b/g, 'wifi').replace(/\bmac\s?os\b/g, 'mac')
    .replace(/\b(?:can['’]t|won['’]t|cannot)\b/g, 'cannot')
    .replace(/\bback up\b/g, 'backup').replace(/\bset up\b/g, 'setup')
    .replace(/\bwin(?:dows)?(?:\s?\d{1,2})?\b/g, 'windows')
    .replace(/\b(cmd|ctrl|control)\b/g, 'command')
    .replace(/(\d)(mb|gb)\b/g, '$1 $2')
    .replace(/[^\p{L}\p{N}]+/gu, ' ').trim();
}

function readText(block) {
  const copy = block.cloneNode(true);
  for (const extra of copy.querySelectorAll('[aria-hidden], button')) extra.remove();
  copy.querySelector('dt')?.append(' · ');
  return copy.textContent.replace(/\s+/g, ' ').trim();
}

function passages(text) {
  if (text.length <= 155) return [text];
  const parts = [];
  for (const sentence of text.match(/.+?(?:[.!?](?= [A-Z0-9]| wzyrm\b)|$)/g)) {
    const previous = parts.at(-1);
    if (previous && previous.length + sentence.length <= 155) parts[parts.length - 1] += sentence;
    else parts.push(sentence.trim());
  }
  return parts;
}

function entry(id, title, chapter, paragraphs, keywords = '') {
  const body = paragraphs.flatMap(passages).map(text => ({ text, content: normalize(text) }));
  return {
    id, title, chapter, body,
    heading: normalize(title),
    extra: normalize(id + ' ' + keywords),
    text: body.map(block => block.content).join(' ')
  };
}

function indexGuide() {
  const index = [];
  for (const chapter of document.querySelectorAll('.chapter')) {
    const title = chapter.querySelector('h2 span').textContent;
    const id = chapter.querySelector('h2').id;
    index.push(entry(id, title, '', [readText(chapter.querySelector('.summary'))], chapter.dataset.keywords));
    for (const topic of chapter.querySelectorAll('.topic')) {
      const name = topic.querySelector('h3 span').textContent;
      const panels = topic.querySelectorAll('.platform');
      if (panels.length) {
        for (const panel of panels) {
          const os = panel.querySelector('h4').textContent;
          const body = [...panel.querySelectorAll('p')].map(readText);
          index.push(entry(panel.id, name + ' · ' + os, title, body,
            topic.dataset.keywords + ' ' + panel.dataset.keywords));
        }
      } else {
        const body = [...topic.querySelectorAll('p, li, pre, .examples > div')].map(readText);
        index.push(entry(topic.querySelector('h3').id, name, title, body, topic.dataset.keywords));
      }
    }
  }
  return index;
}

function weight(text, term, prefix = true) {
  const source = ' ' + text + ' ';
  if (source.includes(' ' + term + ' ')) return 8;
  if (term.length > 2 && source.includes(' ' + term + 's ')) return 7;
  if (prefix && source.includes(' ' + term)) return 2;
  if (term.length > 3 && term.endsWith('s') && term !== 'windows' &&
      source.includes(' ' + term.slice(0, -1) + ' ')) return 7;
  return 0;
}

function rank(item, query, terms, literal, platform) {
  if (!query) return item.chapter ? 0 : 1;
  const phrase = terms.join(' ');
  let score = item.chapter ? 1 : 0;
  if (item.heading === query || item.heading === phrase) score += 90;
  else if (item.heading.startsWith(phrase + ' ')) score += 3;
  if (item.id === phrase || item.id === phrase + 's') score += 60;
  for (const term of terms) {
    const prefix = term.length > 1 || terms.length === 1;
    const content = weight(item.text, term, prefix);
    const best = Math.max(weight(item.heading, term, prefix) * 3,
      weight(item.extra, term, prefix) * (item.chapter ? 2 : 2.5), content);
    if (!best) return 0;
    score += best + (content ? 1 : 0);
  }
  if (item.id === platform && terms.some(term => weight(item.heading, term) || weight(item.extra, term))) {
    score += 6;
  }
  if (query.includes(' ')) score += weight(item.heading, query) * 6 + weight(item.text, query) * 4;
  if (terms.length > 1) score += weight(item.extra, phrase) * 4;
  if (literal && item.body.some(part => part.text.toLowerCase().includes(literal))) {
    score += literal.includes(':') ? 100 : 36;
  }
  return score;
}

function excerpt(item, terms, literal) {
  if (!literal && (item.heading === terms.join(' ') || terms.every(term => weight(item.body[0].content, term, false)))) {
    return item.body[0].text;
  }
  let best = -1;
  let source;
  for (const part of item.body) {
    const exact = literal && part.text.toLowerCase().includes(literal);
    const count = terms.reduce((total, term) => total + weight(part.content, term), exact ? 36 : 0);
    if (count > best) {
      source = part.text;
      best = count;
    }
  }
  return source;
}

function highlight(element, text, terms) {
  if (!terms.length) {
    element.textContent = text;
    return;
  }
  const parts = text.split(/(#_|⌘|\bwi\W?fi\b|[\p{L}\p{N}]+)/giu);
  element.replaceChildren(...parts.map((part, i) => {
    if (i % 2 === 0) return part;
    const word = normalize(part);
    if (!terms.some(term => term.length === 1 ? word === term : weight(word, term))) return part;
    const mark = document.createElement('mark');
    mark.textContent = part;
    return mark;
  }));
}

function option(item, terms, literal, showExcerpt) {
  const row = document.createElement('div');
  row.id = 'match-' + item.id;
  row.dataset.target = item.id;
  row.setAttribute('role', 'option');
  const heading = document.createElement('strong');
  highlight(heading, item.title, terms);
  row.append(heading);
  if (item.chapter) {
    const label = document.createElement('span');
    label.textContent = item.chapter;
    row.append(label);
  }
  if (showExcerpt) {
    const snippet = document.createElement('p');
    highlight(snippet, excerpt(item, terms, literal), terms);
    row.append(snippet);
  }
  return row;
}

export function searchDocs(jump, contents) {
  const dialog = document.getElementById('search');
  const input = dialog.querySelector('input');
  const clear = dialog.querySelector('[data-clear]');
  const viewport = window.visualViewport;
  const matches = document.getElementById('matches');
  const status = dialog.querySelector('[role="status"]');
  matches.setAttribute('role', 'listbox');
  matches.setAttribute('aria-label', 'Matching sections');
  let index;
  let indexedPlatform;
  let current;

  function fit() {
    const compact = viewport?.scale === 1 && viewport.height < innerHeight - 1;
    dialog.toggleAttribute('data-keyboard', compact);
    if (compact) {
      dialog.style.setProperty('--visible-top', viewport.offsetTop + 'px');
      dialog.style.setProperty('--visible-height', viewport.height + 'px');
    }
  }

  function select(row) {
    current?.removeAttribute('aria-selected');
    current = row;
    if (!row) {
      input.removeAttribute('aria-activedescendant');
      return;
    }
    row.setAttribute('aria-selected', 'true');
    input.setAttribute('aria-activedescendant', row.id);
    row.scrollIntoView({ block: row.offsetHeight > matches.clientHeight ? 'start' : 'nearest' });
  }

  function update() {
    clear.hidden = !input.value;
    const query = normalize(input.value);
    const words = [...new Set(query.split(' ').filter(Boolean))];
    const filler = /^(an?|and|are|at|be|by|can|do|does|for|from|get|how|i|if|in|is|it|my|of|on|or|over|the|to|what|when|where|which|with|your)$/;
    const meaningful = words.filter(word => !filler.test(word));
    const terms = meaningful.length ? meaningful : words;
    const literal = /[:#./_-]/.test(input.value) ? input.value.trim().toLowerCase() : '';
    const platform = document.querySelector('.platform:not([hidden])').id;
    if (platform !== indexedPlatform) {
      index = indexGuide();
      indexedPlatform = platform;
    }
    const results = index.map(item => ({ item, score: rank(item, query, terms, literal, platform) }))
      .filter(result => result.score)
      .sort((a, b) => b.score - a.score);
    const count = results.length;
    const showExcerpt = query.length > 2 || (terms.length > 0 && count <= 10);
    matches.replaceChildren(...results.map(({ item }) => option(item, terms, literal, showExcerpt)));
    matches.scrollTop = 0;
    dialog.querySelector('.no-results').hidden = count !== 0;
    input.setAttribute('aria-expanded', count > 0);
    status.textContent = query ? count + (count === 1 ? ' result' : ' results') : 'Chapters';
    select(matches.firstElementChild);
  }

  function open(event) {
    const trigger = contents.open ? null : event?.currentTarget;
    if (contents.open) contents.close();
    if (!dialog.open) {
      update();
      fit();
      viewport?.addEventListener('resize', fit);
      viewport?.addEventListener('scroll', fit);
      openDialog(dialog, trigger);
    }
    input.focus();
    input.select();
  }

  function go(row) {
    if (!row) return;
    dialog.close();
    jump(row.dataset.target);
  }

  dialog.addEventListener('close', () => {
    if (dialog.open) return;
    viewport?.removeEventListener('resize', fit);
    viewport?.removeEventListener('scroll', fit);
  });
  clear.addEventListener('click', () => {
    input.value = '';
    input.focus();
    update();
  });
  for (const button of document.querySelectorAll('[data-search]')) button.addEventListener('click', open);
  document.addEventListener('keydown', event => {
    if (event.defaultPrevented || event.altKey || event.isComposing) return;
    const command = event.metaKey || event.ctrlKey;
    if ((command && event.key.toLowerCase() === 'k') ||
        (!command && event.key === '/' && (!dialog.open || event.target !== input))) {
      event.preventDefault();
      open();
    }
  });
  input.addEventListener('input', update);
  input.addEventListener('keydown', event => {
    if (!dialog.open || event.isComposing) return;
    if (event.key === 'Escape') {
      event.preventDefault();
      dialog.close();
    } else if (event.key === 'Enter') {
      event.preventDefault();
      go(current);
    } else if (current && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
      event.preventDefault();
      if (event.key === 'ArrowDown') select(current.nextElementSibling ?? matches.firstElementChild);
      else select(current.previousElementSibling ?? matches.lastElementChild);
    }
  });
  matches.addEventListener('click', event => go(event.target.closest('[role="option"]')));
}
