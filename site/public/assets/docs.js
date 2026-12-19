import { device, tabs, notify, copyText, setKeys, openDialog } from './shared.js';
import { applyRelease, checkMacDownload, latestRelease } from './releases.js';
import { searchDocs } from './doc-search.js';

const release = latestRelease();
release.then(applyRelease);
const check = document.getElementById('mac-check');
if (check && globalThis.crypto?.subtle) {
  const picker = check.querySelector('input');
  const status = check.querySelector('[role="status"]');
  check.hidden = false;
  picker.addEventListener('change', async () => {
    const file = picker.files[0];
    status.textContent = file ? 'Checking…' : '';
    if (!file) return;
    const result = await checkMacDownload(file, await release).catch(() => 'Couldn’t read that disk image. Choose the file again.');
    if (picker.files[0] !== file) return;
    status.textContent = result;
    const bounds = picker.getBoundingClientRect();
    if (bounds.bottom > 0 && bounds.top < innerHeight) status.scrollIntoView({ block: 'nearest' });
  });
}

const platforms = document.getElementById('platforms');
const panels = [...document.querySelectorAll('.platform')];
const currentPanel = () => panels.find(panel => '#' + panel.id === location.hash);
const initial = currentPanel()?.id ?? panels.find(panel => panel.id === device.os)?.id ?? 'mac';
const selectPlatform = tabs(platforms, initial, (id, fromTab) => {
  setKeys(document.querySelector('article'), id === 'mac');
  if (fromTab && location.hash !== '#' + id) {
    history.replaceState(history.state, '', '#' + id);
  }
});

const toc = document.getElementById('toc');
const guide = document.querySelector('.guide');
const contents = document.getElementById('contents');
const drawer = document.querySelector('[data-drawer]');
const chapterLinks = [...toc.querySelectorAll('.chapters a')];
const within = document.getElementById('in-chapter');
const sections = [...guide.querySelectorAll('.chapter')].map((element, index) => ({
  heading: element.querySelector('h2'),
  link: chapterLinks[index],
  topics: [...element.querySelectorAll('h3')].map(heading => {
    const link = document.createElement('a');
    link.href = '#' + heading.id;
    link.textContent = heading.querySelector('span').textContent;
    return { heading, link };
  })
}));

let activeChapter;
let activeTopic;
let headingOffset;
let readingLine;
let width;
const index = document.getElementById('index');
const masthead = document.querySelector('.masthead');
const reading = document.getElementById('reading');
function measure() {
  document.documentElement.style.setProperty('--bar-height', masthead.offsetHeight + 'px');
  headingOffset = parseFloat(getComputedStyle(sections[0].topics[0].heading).scrollMarginTop);
  if (width !== innerWidth && readingLine) {
    const { heading, offset } = readingLine;
    window.scrollBy(0, heading.getBoundingClientRect().top - headingOffset - offset);
  }
  width = innerWidth;
  trackPosition(true);
}

function revealLink(rail, link) {
  if (rail.clientHeight >= rail.scrollHeight || rail.contains(document.activeElement)) return;
  const bounds = rail.getBoundingClientRect();
  const box = link.getBoundingClientRect();
  if (!link.previousElementSibling) rail.scrollTop = 0;
  else if (box.bottom > bounds.bottom) rail.scrollTop += box.bottom - bounds.bottom + 6;
  else if (box.top < bounds.top) rail.scrollTop -= bounds.top - box.top + 6;
}

function trackPosition(resized = false) {
  if (width !== innerWidth) return;
  const root = document.documentElement;
  const end = scrollY + innerHeight >= root.scrollHeight - 2;
  const atLine = entry => entry.heading.getBoundingClientRect().top <= headingOffset + 24;
  const chapter = end ? sections.at(-1) : sections.findLast(atLine) ?? sections[0];
  const topics = chapter.topics;
  const target = end && topics.find(({ heading }) => '#' + heading.id === location.hash &&
    heading.getBoundingClientRect().top >= headingOffset - 4);
  const topic = end ? target || topics.at(-1) : topics.findLast(atLine) ?? topics[0];
  const heading = end || atLine(topic) ? topic.heading : chapter.heading;
  const offset = Math.min(0, heading.getBoundingClientRect().top - headingOffset);
  readingLine = scrollY > 0 ? { heading, offset } : undefined;
  if (!resized && chapter === activeChapter && topic === activeTopic) return;
  if (activeChapter !== chapter) {
    activeChapter?.link.removeAttribute('aria-current');
    chapter.link.setAttribute('aria-current', 'location');
    within.querySelector('div').replaceChildren(...topics.map(item => item.link));
    within.hidden = false;
    reading.textContent = chapter.link.textContent;
    activeChapter = chapter;
  }
  if (activeTopic !== topic) {
    activeTopic?.link.removeAttribute('aria-current');
    topic.link.setAttribute('aria-current', 'location');
    activeTopic = topic;
  }
  if (!contents.open) {
    revealLink(index, chapter.link);
    revealLink(within, topic.link);
  }
}

function jump(id) {
  const target = document.getElementById(id);
  if (!target) return;
  const panel = panels.includes(target);
  if (panel) selectPlatform(id);
  if (location.hash !== '#' + id) location.hash = id;
  const heading = panel ? document.getElementById('install') : target;
  heading.scrollIntoView({ block: 'start' });
  (panel ? document.getElementById('tab-' + id) : target).focus({ preventScroll: true });
  trackPosition();
}

drawer.addEventListener('click', () => {
  contents.querySelector('.drawer-body').append(toc);
  openDialog(contents, drawer);
  activeChapter.link.scrollIntoView({ block: 'nearest' });
});

function returnContents() {
  if (!contents.open && !guide.contains(toc)) guide.prepend(toc);
}
contents.addEventListener('close', returnContents);
contents.addEventListener('click', event => {
  const link = event.target.closest('a');
  if (!link || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
  contents.close();
  returnContents();
  if (link.getAttribute('href').startsWith('#')) {
    event.preventDefault();
    jump(link.hash.slice(1));
  }
});

window.addEventListener('scroll', () => trackPosition(), { passive: true });
window.addEventListener('resize', () => {
  if (contents.open && !drawer.offsetWidth) {
    contents.close();
    returnContents();
    activeChapter.link.focus({ preventScroll: true });
  }
  measure();
});
window.addEventListener('hashchange', () => {
  const panel = currentPanel();
  if (panel) jump(panel.id);
  trackPosition();
});

searchDocs(jump, contents);

for (const link of document.querySelectorAll('.permalink')) {
  link.title = 'Copy link to ' + link.previousElementSibling.textContent;
  link.setAttribute('aria-label', link.title);
  link.addEventListener('click', async event => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const target = new URL(link.href);
    target.search = '';
    notify(await copyText(target.href) ? 'Link copied' : 'Copy the link from the address bar.');
  });
}

for (const button of document.querySelectorAll('[data-copy]')) {
  let timer;
  button.addEventListener('click', async () => {
    const code = button.closest('.command, .examples > div').querySelector('code');
    const copied = await copyText(code.textContent);
    clearTimeout(timer);
    button.classList.toggle('copied', copied);
    if (copied) {
      timer = setTimeout(() => button.classList.remove('copied'), 2000);
      notify('Copied');
    } else {
      const range = document.createRange();
      range.selectNodeContents(code);
      const selection = window.getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
      notify('Text selected. Use Copy to finish.');
    }
  });
}
document.body.dataset.ready = '';
measure();
new ResizeObserver(measure).observe(masthead);
