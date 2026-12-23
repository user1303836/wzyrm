function captureTime(day, time) {
  const when = new Date()
  if (day === 'Yesterday') when.setDate(when.getDate() - 1)
  if (day === 'Monday') {
    let ago = (when.getDay() + 6) % 7
    if (ago < 2) ago += 7
    when.setDate(when.getDate() - ago)
  }
  const clock = /^(\d+):(\d+)\s*(AM|PM)$/i.exec(time)
  if (clock)
    when.setHours(
      (Number(clock[1]) % 12) + (clock[3].toUpperCase() === 'PM' ? 12 : 0),
      Number(clock[2]),
      0,
      0,
    )
  return when.getTime()
}
function calendarKey(t) {
  const d = new Date(t)
  return [
    d.getFullYear(),
    String(d.getMonth() + 1).padStart(2, '0'),
    String(d.getDate()).padStart(2, '0'),
  ].join('-')
}
function longTime(t) {
  return new Date(t).toLocaleString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
}
const extension = (file) => (file?.name.includes('.') ? file.name.split('.').at(-1).toLowerCase() : '')
const bodyTags = (text) => Array.from(text.matchAll(/(?:^|\s)#([\p{L}\p{N}_-]+)/gu), (m) => m[1])
const postTags = (o) => [...new Set([...bodyTags(o.text), ...o.tags])]
const tagsOf = (o) => postTags(o).concat(o.files.flatMap((f) => f.tags || []))
const fileKind = (f) =>
  f.type === 'image' || f.type === 'video' ? f.type : f.type === 'audio' ? 'audio' : 'file'
function workspaceDrawer({ symbols, button, photo, fileHTML, saveLink, format }) {
  const heading = (name, glyph, label, controls = '') => `<header class="drawer-head">
      ${icon(glyph)}<h2>${safe(name)}</h2>${controls}
      ${button('closeDrawer', 'X', 'Close ' + label)}</header>`
  const table = (title, rows) =>
    `<section class="drawer-part"><h3>${title}</h3><dl>${rows
      .filter((row) => row[1])
      .map(([name, value]) => `<div><dt>${name}</dt><dd>${safe(value)}</dd></div>`)
      .join('')}</dl></section>`
  function preview(f, i) {
    const image = photo(f, i)
    if (!image) return fileHTML(f, i)
    return `<div class="insp-preview">${image}<small>${safe(extension(f).toUpperCase())}</small></div>
          <p class="insp-filename">${safe(f.name)}</p>`
  }
  function tags(o, f) {
    const group = (ts, label, scope) => `<div class="tag-row" role="group" aria-label="${label}">
        ${f ? `<span>${label}</span>` : ''}
        ${ts.map((tag) => `<span class="tag-pair"><button data-nav-tag="${safe(tag)}">#${safe(tag)}</button><button data-untag="${safe(tag)}" data-scope="${scope}" aria-label="Remove tag ${safe(tag)} from ${label.toLowerCase()}">${icon('X')}</button></span>`).join('')}
        <button type="button" class="add-tag" data-add-tag="${scope}" aria-label="Add tag to ${label.toLowerCase()}">${icon('Plus')}</button></div>`
    const ext = extension(f)
    return `<section class="drawer-part"><h3>Channel &amp; Tags</h3>
        <div class="insp-shortcuts"><button data-go="#${safe(o.channel)}">${symbols.icon(o.channel, 14)}${safe(o.channel)}</button>
        ${ext ? `<button data-ext="${safe(ext)}" title="Find all .${safe(ext)} files across all channels">.${safe(ext)}</button>` : ''}</div>
        ${group(o.tags, 'Post', 'post')}${f ? group(f.tags || [], 'This file', 'file') : ''}</section>`
  }
  function inspector(o, i) {
    const f = o.files[i],
      multi = o.files.length > 1,
      ext = extension(f)
    const controls =
      button(
        'pin',
        o.pinned ? 'PinOff' : 'Pin',
        (o.pinned ? 'Unpin' : 'Pin') + (multi ? ' entire post' : ''),
        o.pinned,
      ) + (f ? saveLink(f) : '')
    const switcher = multi
      ? `<div class="att-switch" role="group" aria-label="Attachments">${o.files.map((file, j) => `<button data-switch="${j}" title="${safe(file.name)}" aria-pressed="${i === j}">${safe(file.name)}</button>`).join('')}</div>`
      : ''
    const metadata = f
      ? table('Metadata', [
          ['Type', ext ? ext.toUpperCase() + ' ' + fileKind(f) : f.mime],
          [f.type === 'video' ? 'Resolution' : 'Dimensions', f.dimensions?.join(' × ')],
          ['Duration', f.duration ? fmt(f.duration) : ''],
          ['Frame Rate', f.frameRate ? f.frameRate + ' fps' : ''],
          ['Video Codec', f.codec?.toUpperCase()],
          ['Size', sizeOf(f.size)],
          ['Filename', f.name],
        ])
      : ''
    const source = table('Source', [
      ['Captured from', o.device],
      ['Date Added', longTime(o.created)],
    ])
    const tabs = o.tabs
      ? `<button class="slim-act" data-act="inspectTabs">${icon('PanelsTopLeft')}${o.tabs.length} tabs</button>`
      : ''
    const note = `<section class="drawer-note"><label for="inspector-note-input">Note <small id="note-status" role="status"></small></label>
        <textarea id="inspector-note-input" rows="3" placeholder="Add a note…">${safe(o.text)}</textarea></section>`
    return `<div class="drawer-shell" data-id="${o.id}" ${f ? `data-file="${i}"` : ''}>
        ${heading('Inspector', 'Info', 'inspector', controls)}
        <div class="drawer-scroll">
        ${switcher}${f ? preview(f, i) : tabs}${note}
        <button class="slim-act" data-act="around">${icon('Clock')}Saved around this time</button>
        <div class="delete-actions">${f ? '<button data-act="removeFile">Remove this file</button>' : ''}
        <button data-act="remove">Delete entire post${multi ? ` (${o.files.length} files)` : ''}</button></div>
        ${tags(o, f)}${source}${metadata}
        <div class="extra-actions">${o.text ? `<button class="slim-act" data-act="copy">${icon('Copy')}Copy text</button>` : ''}
        <button class="slim-act" data-act="shelve">${icon('Archive')}${o.shelf ? 'Remove from shelf' : 'Add to shelf'}</button></div>
      </div></div>`
  }
  function readout(o, kind, current) {
    const pins = kind === 'pinned'
    return `<article class="peek-post" data-id="${o.id}" ${current ? 'data-anchor="true"' : ''}>
        <div class="peek-meta"><time title="${safe(longTime(o.created))}">${safe(o.day)} · ${safe(o.time)}</time>
        <button data-jump="${o.id}" aria-label="Jump to item in channel" title="Jump to item in channel">${icon('ArrowUpRight')}</button>
        ${pins ? button('pin', 'PinOff', 'Unpin item') : button('shelve', o.shelf ? 'Check' : 'Archive', o.shelf ? 'Remove from shelf' : 'Keep on Shelf', o.shelf)}</div>
        ${pins ? '' : `<button data-go="#${safe(o.channel)}" class="peek-channel">${symbols.icon(o.channel, 13)}${safe(o.channel)}</button>`}
        ${linkPreview(o.text) || (o.text ? `<p>${format(o.text)}</p>` : '')}
        ${o.files.some((f) => ['image', 'video'].includes(f.type)) ? `<div class="peek-pictures">${o.files.map(photo).join('')}</div>` : ''}
        ${o.files.map((f, i) => (['image', 'video'].includes(f.type) ? '' : fileHTML(f, i))).join('')}
      </article>`
  }
  function pins(rows) {
    return `<div class="drawer-shell">${heading('Pinned', 'Pin', 'pinned drawer', rows.length ? `<small>${rows.length}</small>` : '')}
        <div class="drawer-scroll">${rows.map((o) => readout(o, 'pinned', false)).join('') || '<p class="blank">No pinned items</p>'}</div></div>`
  }
  function timeline(rows, origin, minutes) {
    const choices = [
      [15, '±15m'],
      [60, '±1h'],
      [1440, '±1d'],
      [10080, '±1w'],
    ]
    return `<div class="drawer-shell">${heading('Saved around this time', 'Clock', 'timeline')}
        <div class="around-range">${choices.map(([range, label]) => `<button aria-pressed="${range === minutes}" data-range="${range}">${label}</button>`).join('')}</div>
        <div class="drawer-scroll">${rows
          .filter((o) => Math.abs(o.created - origin.created) <= minutes * 60000)
          .sort((a, b) => a.created - b.created)
          .map((o) => readout(o, 'around', o === origin))
          .join('')}</div></div>`
  }
  return { inspector, pins, timeline }
}

function setupCalendar(el, items, value, apply) {
  const modes = ['Range', 'Exact', 'After', 'Before'],
    presets = { today: 'Today', '7d': '7d', '30d': '30d', month: 'This month' }
  const counts = new Map()
  for (const item of items) {
    const key = calendarKey(item.created)
    counts.set(key, (counts.get(key) || 0) + 1)
  }
  const dateAt = (key) => new Date(key + 'T12:00:00')
  const label = (key) =>
    dateAt(key).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' })
  let mode = value?.mode || 'range'
  let from = value.from || value.to || '',
    to = mode === 'range' ? value.to || '' : ''
  const current = new Date(),
    today = calendarKey(current)
  const cursor = dateAt(from || today)
  cursor.setDate(1)
  function commit() {
    if (!from || (mode === 'range' && !to)) return
    if (mode === 'range') {
      const [a, b] = [from, to].sort()
      apply({ mode, from: a, to: b, label: a === b ? label(a) : label(a) + ' – ' + label(b) })
    } else
      apply({
        mode,
        from: mode === 'before' ? '' : from,
        to: mode === 'after' ? '' : from,
        label: (mode === 'exact' ? '' : mode === 'after' ? 'After ' : 'Before ') + label(from),
      })
  }
  function preset(key) {
    const start = new Date()
    if (key === 'month') start.setDate(1)
    if (key === '7d' || key === '30d') start.setDate(start.getDate() + 1 - parseInt(key))
    apply({
      mode: key === 'today' ? 'exact' : 'range',
      from: calendarKey(start),
      to: today,
      label: presets[key],
      preset: key,
    })
  }
  function draw() {
    const month = cursor.toLocaleString('en-US', { month: 'long', year: 'numeric' })
    const count = new Date(cursor.getFullYear(), cursor.getMonth() + 1, 0).getDate()
    const [a, b] = from && to ? [from, to].sort() : [from, from]
    const days = Array.from({ length: count }, (_, i) => {
      const d = new Date(cursor)
      d.setDate(i + 1)
      const key = calendarKey(d),
        n = counts.get(key) || 0
      return `<button data-day="${key}" ${!i ? `style="grid-column:${cursor.getDay() + 1}"` : ''} aria-pressed="${key === a || key === b}" aria-label="${label(key)}" title="${label(key)} · ${n}" class="${key === today ? 'today ' : ''}${n ? 'populated ' : ''}${key > a && key < b ? 'range' : ''}">${i + 1}</button>`
    }).join('')
    el.innerHTML = `<div class="period-modes">${modes.map((m) => `<button data-mode="${m.toLowerCase()}" aria-pressed="${mode === m.toLowerCase()}">${m}</button>`).join('')}</div>
       <div class="presets">${Object.entries(presets)
         .map(([key, name]) => `<button data-period="${key}">${name}</button>`)
         .join('')}</div>
       <div class="date-fields">
        <label>${mode === 'range' ? 'From' : 'Date'}<input type="date" id="from-date" value="${from}"></label>
        ${mode === 'range' ? `<label>To<input type="date" id="to-date" value="${to}"></label>` : ''}
       </div>
       <div class="month-step"><button data-step="-1" aria-label="Previous month">${icon('ChevronLeft')}</button><b>${month}</b><button data-step="1" aria-label="Next month">${icon('ChevronRight')}</button></div>
       <div class="month-days">${'SMTWTFS'
         .split('')
         .map((d) => `<span>${d}</span>`)
         .join('')}${days}</div>
       <div class="period-actions">${value ? '<button data-erase>Clear</button>' : ''}<button data-apply class="comp-save" ${!from || (mode === 'range' && !to) ? 'disabled' : ''}>Apply</button></div>`
  }
  el.onchange = () => {
    from = $('from-date').value
    to = $('to-date')?.value || ''
    const date = from || to
    if (date) {
      cursor.setFullYear(dateAt(date).getFullYear(), dateAt(date).getMonth(), 1)
    }
    draw()
  }
  el.onclick = (e) => {
    const d = e.target.closest('button')?.dataset
    if (!d) return
    if (d.mode) {
      mode = d.mode
      to = ''
    }
    if (d.step) cursor.setMonth(cursor.getMonth() + Number(d.step))
    if (d.period) return preset(d.period)
    if (d.erase != null) return apply('')
    if (d.day) {
      if (mode === 'range' && from && !to) {
        to = d.day
        ;[from, to] = [from, to].sort()
      } else {
        from = d.day
        to = ''
      }
    }
    if (d.apply != null) return commit()
    draw()
    if (d.day || d.mode || d.step) {
      const attr = d.day ? 'day' : d.mode ? 'mode' : 'step'
      el.querySelector(`[data-${attr}="${d[attr]}"]`)?.focus({ preventScroll: true })
    }
  }
  draw()
  el.querySelector('button[aria-pressed=true]').focus({ preventScroll: true })
}

function searchWorkspace(str, scope, items, channels, serialise, hyperlinks, isKept) {
  const tokens = (str.toLocaleLowerCase().match(/(?:[^\s"]|"[^"]*")+/gu) || []).map((s) =>
    s.replaceAll('"', ''),
  )
  const explicit = tokens.some((s) => s.startsWith('in:'))
  const clauses = tokens.map((token) => {
    const except = token[0] === '-'
    const text = except ? token.slice(1) : token
    const m =
      /^(in|channel|from|device|type|ext|tag|has|is|site|domain|after|before|date|filename):(.+)$/u.exec(text)
    return { key: m?.[1] || '', value: (m?.[2] || text).replace(/^#/, ''), except }
  })
  const fold = (s) => s.toLocaleLowerCase()
  const results = []
  if (!scope && tokens.length === 1 && !explicit)
    for (const name of channels) {
      if (fold(name).includes(tokens[0].replace(/^#/, ''))) results.push({ channel: name })
    }
  function pass({ key, value }, o, file, all) {
    const urls = hyperlinks(o.text)
    switch (key) {
      case 'channel':
      case 'in':
        return fold(o.channel) === value
      case 'device':
      case 'from':
        return fold(o.device).includes(value)
      case 'ext':
        return extension(file) === value.replace(/^\./, '')
      case 'filename':
        return !!file && fold(file.name).includes(value)
      case 'tag':
        return postTags(o)
          .concat(file?.tags || [])
          .some((t) => fold(t) === value)
      case 'date':
        return fold(o.day) === value || calendarKey(o.created) === value
      case 'after':
        return calendarKey(o.created) >= value
      case 'before':
        return calendarKey(o.created) <= value
      case 'site':
      case 'domain':
        return urls.some((s) => {
          try {
            return new URL(s).hostname.includes(value)
          } catch {
            return false
          }
        })
      case 'has':
      case 'is':
      case 'type': {
        if (value === 'pinned' || value === 'pin') return o.pinned
        if (value === 'shelf') return o.shelf || isKept(file)
        if (['link', 'url', 'links'].includes(value)) return !!urls.length || !!o.tabs
        if (value === 'tabs') return !!o.tabs
        if (['note', 'text'].includes(value)) return !!o.text
        if (['file', 'files', 'attachment'].includes(value)) return !!file
        if (value === 'media') return file && ['image', 'video'].includes(file.type)
        if (value === 'tag') return !!tagsOf(o).length
        return file?.type === value
      }
      default:
        return all.includes(value)
    }
  }
  for (const o of items) {
    if (scope && !explicit && scope !== o.channel) continue
    const all = serialise(o)
    const candidates = o.files.length ? o.files : [undefined]
    const hits = candidates.filter((f) => clauses.every((t) => !!pass(t, o, f, all) !== t.except))
    if (!hits.length) continue
    const rank = (f) =>
      f
        ? clauses.reduce(
            (n, c) =>
              n +
              Number(
                !c.except &&
                  [fold(f.name), ...(f.tags || []).map(fold)].some((field) => field.includes(c.value)),
              ),
            0,
          )
        : 0
    results.push({ item: o, file: hits.sort((a, b) => rank(b) - rank(a))[0] })
  }
  return results
}
