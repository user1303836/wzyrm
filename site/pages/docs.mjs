import { chapters } from './guide.mjs';
import { closeButton, community, enterKey, escapeHTML, iconButton, layout, shortcut } from './layout.mjs';
import { icon } from './icons.mjs';

function heading(level, { title, id }) {
  const text = escapeHTML(title);
  return `<h${level} id="${id}" aria-label="${text}" tabindex="-1">
    <span>${text}</span><a class="permalink" href="#${id}" aria-label="Link to ${text}">${icon('link', 17)}</a>
  </h${level}>`;
}

function chapter(entry) {
  return `<section class="chapter" aria-labelledby="${entry.id}" data-keywords="${entry.keywords ?? ''}">
    ${heading(2, entry)}
    <p class="summary">${entry.lead}</p>
    ${entry.topics.map(topic => `<div class="topic" data-keywords="${escapeHTML(topic.keywords)}">
      ${heading(3, topic)}
      ${topic.body}
    </div>`).join('\n    ')}
  </section>`;
}

function navigation() {
  return `<div id="toc">
    <div id="index">
      <div class="crest" aria-hidden="true"></div>
      <button type="button" data-search aria-haspopup="dialog" aria-controls="search">
        ${icon('search')} Search docs ${shortcut('K')}
      </button>
      <nav aria-label="Chapters" class="chapters">
        ${chapters.map(({ id, title }) => `<a href="#${id}">${escapeHTML(title)}</a>`).join('\n        ')}
      </nav>
      <a class="get" href="../#download">${icon('download')}Download wzyrm</a>
    </div>
    <nav id="in-chapter" aria-label="In this chapter" hidden>
      <h2>In this chapter</h2>
      <div></div>
    </nav>
  </div>`;
}

function dialogs() {
  return `<dialog id="contents" aria-labelledby="contents-title">
    <div class="dialog-head">
      <h2 id="contents-title">Contents</h2>
      ${closeButton('Close contents')}
    </div>
    <div class="drawer-body"></div>
    <nav aria-label="More links"><a href="../#download">Download</a>${community()}</nav>
  </dialog>
  <dialog id="search" aria-label="Search docs">
    <div class="search-row">
      ${icon('search', 18)}
      <input type="text" inputmode="search" enterkeyhint="go" role="combobox" aria-label="Search docs" aria-expanded="true"
        aria-controls="matches" aria-autocomplete="list" placeholder="Search"
        autocomplete="off" autocapitalize="off" spellcheck="false" maxlength="120" autofocus>
      ${iconButton('Clear search', 'close', 'data-clear hidden', 18)}
      <button type="button" data-close class="bracket">Cancel</button>
    </div>
    <div id="matches"></div>
    <p class="no-results" hidden>No matches. Try a shorter phrase.</p>
    <div class="search-foot">
      <span role="status"></span>
      <span>${enterKey} Open</span>
      <span><kbd>Esc</kbd> Close</span>
    </div>
  </dialog>`;
}

export function docs() {
  return layout({
    tools: `<div class="guide-tools">
      <button type="button" class="bracket" data-drawer aria-haspopup="dialog" aria-controls="contents">Contents</button>
      <span id="reading"></span>
      <button type="button" class="bracket" data-search aria-haspopup="dialog" aria-controls="search">Search</button>
    </div>`,
    title: 'wzyrm docs — Get started and find your way around',
    description: 'Install wzyrm, save your first file, connect a phone, search across channels and use the media tools. Learn how to back up your library and automate captures.',
    content: `<main class="guide" id="main" tabindex="-1">
      ${navigation()}
      <article>
        <h1 class="sr-only">wzyrm documentation</h1>
        ${chapters.map(chapter).join('\n        ')}
      </article>
    </main>
    ${dialogs()}`
  });
}
