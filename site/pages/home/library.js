function createLibrary({ symbols, feed, on, photo, check, fileHTML, saveLink, button, rerender, focusFile }) {
  let query = '',
    type = 'all',
    ext = '',
    sort = 'saved',
    direction = -1,
    opened = null,
    auto = false,
    rows = [],
    audio = false
  const filters = {
    all: 'All',
    image: 'Images',
    video: 'Video',
    audio: 'Audio',
    doc: 'Documents',
    other: 'Other',
  }
  const columns = { name: 'Name', kind: 'Kind', channel: 'Channel', saved: 'Saved', size: 'Size' }
  const classify = (f) =>
    f.type !== 'file'
      ? f.type
      : /^(pdf|rtf|epub|csv|md|txt|docx?|xlsx?|pptx?|pages|key|numbers)$/i.test(extension(f))
        ? 'doc'
        : 'other'
  const typeName = (f) => extension(f).toUpperCase() || 'File'
  const pairs = (entries) => entries.flatMap((o) => o.files.map((f, i) => ({ f, i, o })))
  function reset() {
    query = ext = ''
    type = 'all'
    opened = null
  }
  function buttons(active) {
    return Object.entries(filters)
      .map(
        ([id, name]) => `<button aria-pressed="${id === active}" data-kind-filter="${id}">${name}</button>`,
      )
      .join('')
  }
  function scope(isAudio) {
    audio = isAudio
    return `<div id="libraryTools">
      <label class="library-find">${icon('Search')}<input type="search" id="filenameQuery" placeholder="${audio ? 'Search audio' : 'Filter filenames'}" aria-label="${audio ? 'Search audio' : 'Filter filenames'}" autocomplete="off" value="${safe(query)}"></label>
      ${audio ? `<button data-library="loop" class="sample-loop" title="Loop playback (L)" aria-label="Loop" aria-pressed="${player.loop}">${icon('Repeat')}</button><button data-library="auto" aria-label="Auto-preview" aria-pressed="${auto}">Preview ${auto ? 'on' : 'off'}</button>` : `<div class="filter-buttons" role="group" aria-label="File type">${buttons(type)}</div>`}
      </div>`
  }
  function badge(f) {
    if (f.preview || f.type === 'image') return `<img alt="" draggable="false" src="${f.preview || f.src}">`
    return icon(f.type === 'audio' ? 'AudioLines' : f.type === 'video' ? 'Play' : 'File')
  }
  function fileHead() {
    return `<div class="file-cols file-head"><button type="button" data-library="all" aria-label="Select all files">${icon('Square')}</button>
      ${Object.entries(columns)
        .map(
          ([key, label]) =>
            `<button class="col-${key}" data-sort="${key}" ${sort === key ? `aria-sort="${direction === 1 ? 'ascending' : 'descending'}"` : ''}>${label}${sort === key ? icon(direction === 1 ? 'ArrowUp' : 'ArrowDown') : ''}</button>`,
        )
        .join('')}</div>`
  }
  function preview(o, f, i) {
    return `<section class="inline-preview" data-id="${o.id}" data-file="${i}" aria-label="Preview of ${safe(f.name)}">
      <div><button data-act="info">${icon('Info')} ${safe(f.name)}</button>${saveLink(f)}${button('inline', 'X', 'Close preview')}</div>
      ${photo(f, i) || (f.type === 'audio' ? fileHTML(f, i) : `<p>${safe(f.mime)} · ${sizeOf(f.size)}</p>`)}
     </section>`
  }
  function fileRow({ o, f, i }) {
    const name = safe(f.name)
    const expanded = opened === f
    return `<article class="msg file-cols file-row" tabindex="-1" data-id="${o.id}" data-file="${i}" aria-expanded="${expanded}" draggable="true">
      ${check(f)}
      <div class="col-name"><button data-act="inline" aria-label="Preview ${name}" title="Inline preview">${badge(f)}</button><span title="${name}">${name}</span></div>
      <span class="col-kind">${safe(typeName(f))}</span>
      <button class="col-channel" data-go="#${safe(o.channel)}">${symbols.icon(o.channel, 13)}${safe(o.channel)}</button><time class="col-saved" title="${safe(longTime(o.created))}">${safe(o.day)}</time>
      <span class="col-size">${sizeOf(f.size)}</span></article>${expanded ? preview(o, f, i) : ''}`
  }
  function audioRow({ o, f, i }) {
    return `<article class="msg sample-row" tabindex="-1" data-id="${o.id}" data-file="${i}" draggable="true">
      <div class="sample-tools">${check(f)}<button class="filename" title="${safe(f.name)}" data-act="listen">${safe(f.name)}</button>
        <button class="source-link" data-jump="${o.id}" title="Jump to source">${symbols.icon(o.channel, 13)}${safe(o.channel)}</button>
        ${button('info', 'Info', 'Inspector')}</div>${fileHTML(f, i)}</article>`
  }
  function render(items, isAudio) {
    audio = isAudio
    const base = pairs(items).filter(
      ({ f }) =>
        (audio ? f.type === 'audio' : type === 'all' || type === classify(f)) &&
        f.name.toLowerCase().includes(query.toLowerCase()),
    )
    const exts = new Map()
    for (const { f } of base) {
      const key = extension(f)
      if (key) exts.set(key, (exts.get(key) || 0) + 1)
    }
    rows = ext ? base.filter(({ f }) => extension(f) === ext) : base
    if (!audio && sort !== 'saved')
      rows.sort((a, b) => {
        if (sort === 'size') return direction * (a.f.size - b.f.size)
        const value = (r) => (sort === 'name' ? r.f.name : sort === 'kind' ? typeName(r.f) : r.o.channel)
        return direction * value(a).localeCompare(value(b), undefined, { numeric: true })
      })
    else if (!audio && direction === 1) rows.reverse()
    if (opened && !rows.some((r) => r.f === opened)) opened = null
    const chips =
      !audio && (exts.size > 1 || ext)
        ? `<div class="file-exts">
      ${[...exts]
        .sort()
        .map(
          ([key, n]) =>
            `<button aria-pressed="${key === ext}" data-ext-filter="${safe(key)}">.${safe(key)} <span>${n}</span></button>`,
        )
        .join('')}
      ${ext ? '<button data-ext-filter="">Clear</button>' : ''}
      </div>`
        : ''
    const empty = rows.length
      ? ''
      : `<div class="blank">No matching files${ext || query || type !== 'all' ? '<button data-library="clear">Clear filters</button>' : ''}</div>`
    return chips + (audio ? '' : fileHead()) + rows.map(audio ? audioRow : fileRow).join('') + empty
  }
  let revealTimer
  function previewFile(o, f, delayScroll = false) {
    clearTimeout(revealTimer)
    opened = opened === f ? null : f
    const row = all('.file-row', feed)[rows.findIndex((r) => r.f === f)]
    if (!row) return
    feed.querySelector('.inline-preview')?.remove()
    feed.querySelector('.file-row[aria-expanded=true]')?.setAttribute('aria-expanded', 'false')
    if (opened) {
      row.insertAdjacentHTML('afterend', preview(o, f, o.files.indexOf(f)))
      row.setAttribute('aria-expanded', 'true')
      paintSound()
      const previewEl = row.nextElementSibling
      const scroll = feed.scrollTop
      const reveal = () => {
        if (previewEl.isConnected && scroll === feed.scrollTop && feed.contains(document.activeElement)) {
          previewEl.scrollIntoView({ block: 'nearest' })
          row.scrollIntoView({ block: 'nearest' })
        }
      }
      revealTimer = setTimeout(reveal, delayScroll ? 300 : 0)
    }
    focusFile(o, f)
  }
  function control(btn, allFiles) {
    const d = btn.dataset
    if (d.kindFilter) {
      type = d.kindFilter
      ext = ''
    } else if (d.extFilter != null) ext = d.extFilter === ext ? '' : d.extFilter
    else if (d.sort) {
      direction = sort === d.sort ? -direction : d.sort === 'saved' ? -1 : 1
      sort = d.sort
    } else if (d.library === 'loop') {
      player.loop = !player.loop
      btn.setAttribute('aria-pressed', String(player.loop))
      return
    } else if (d.library === 'auto') {
      auto = !auto
      btn.setAttribute('aria-pressed', String(auto))
      btn.textContent = 'Preview ' + (auto ? 'on' : 'off')
      return
    } else if (d.library === 'clear') reset()
    else if (d.library === 'all') return allFiles(rows.map((r) => r.f))
    rerender(true)
  }
  on($('scopeBar'), 'input', (e) => {
    if (e.target.id !== 'filenameQuery') return
    query = e.target.value
    const end = e.target.selectionStart
    rerender(true)
    $('filenameQuery').focus({ preventScroll: true })
    $('filenameQuery').setSelectionRange(end, end)
  })
  function close() {
    const row = rows.find((r) => r.f === opened)
    if (!row || !feed.querySelector('.inline-preview')) return false
    previewFile(row.o, row.f)
    return true
  }
  return {
    render,
    scope,
    reset,
    control,
    previewFile,
    close,
    dispose() {
      clearTimeout(revealTimer)
    },
    get rows() {
      return rows
    },
    get auto() {
      return auto
    },
  }
}
