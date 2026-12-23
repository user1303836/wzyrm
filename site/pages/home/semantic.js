function createSemanticGrid({
  feed,
  on,
  select,
  showEntry,
  info,
  selection,
  format,
  fileHTML,
  photo,
  playInline,
  videoLink,
}) {
  const map = semanticGrid
  const palettes = new WeakMap()
  const pointers = new Map()
  let root, viewport, world, detail, search, metrics, size, camera, fit
  let scope, cells, byId, topics, selected, matching, hoverTimer, moved
  let mode = 'semantic',
    topic = '',
    query = ''

  // The site has no hub. Use searchable cues from the sample library and local drops.
  const themes = [
    ['Studio', /midi|eurorack|thru-5|patcher|ableton|kumi|input-3|twirly|synth|studio gear/],
    ['Sound', /audio|soundcloud|chord|minor|concert|merch-booth|final-experiment|music|beats?\b/],
    ['Chrome', /chrome|obsidian|ribbon|zone\.png|loom\.|suture|vitriol|prism\.|graft\.|splinter/],
    [
      'Software',
      /software|swarm|comput(er|ing)|agents?|jev\b|arrays?|llm|huggingface|deepseek|geohot|iterating|security-settings/,
    ],
    ['Places', /traffic|maquette|field|cirrus|signal|street|taxiway|houston|city/],
    ['Video', /video|youtu\.?be/],
    ['Web', /https?:|tabs? saved|edges\.|stop-trading/],
    ['Pictures', /image/],
    ['Notes', /.*/],
  ]
  const colors = ['Red', 'Amber', 'Green', 'Teal', 'Blue', 'Violet', 'Rose', 'Dark', 'Light', 'Gray']
  const visual = (file) => file?.type === 'video' || file?.type === 'image'
  const visualSrc = (f) => f?.preview || (f?.type === 'image' ? f.src : '')
  const find = (selector) => root.querySelector(selector)
  const current = () => byId.get(selected)
  const focus = (el) => el?.focus({ preventScroll: true })
  const dot = '<i class="sg-dot" aria-hidden="true"></i>'
  const tint = (slot) => `--sg-color:var(--sg-hue-${slot})`
  const control = (action, glyph, title, label = '') =>
    `<button type="button" data-sg="${action}" title="${title}" aria-label="${title}">${icon(glyph)}${label ? `<span>${label}</span>` : ''}</button>`

  function cellFor(o) {
    const f = o.files[0]
    const url = o.text.match(/https?:\/\/[^\s<>"']+/i)?.[0]
    const clip = url === book.clip.url
    const link = linkMetadata.get(url)
    const domain = url?.split('/')[2]?.replace(/^www\./, '')
    const title =
      link?.title ||
      (clip
        ? book.clip.title
        : o.text
            .replace(url || '', '')
            .trim()
            .split('\n')[0]) ||
      f?.name ||
      domain ||
      'Note'
    const kind = f?.type || (o.tabs ? 'tabs' : url ? 'link' : 'note')
    const cues = [
      o.text,
      linkSearch(url),
      ...o.tags,
      ...o.files.flatMap((a) => [a.name, a.type, a.credit, ...(a.tags || [])]),
    ]
      .join(' ')
      .toLowerCase()
    const words = [
      cues,
      title,
      o.channel,
      o.device,
      kind,
      ...(o.tabs || []).map((t) => t.title + ' ' + t.host),
    ]
      .join(' ')
      .toLowerCase()
    return {
      o,
      f,
      title,
      kind,
      url,
      domain,
      words,
      src: visualSrc(f) || (clip ? book.clip.poster : link?.image ? book.linkImages[link.image] : ''),
      meaning: themes.findIndex(([, pattern]) => pattern.test(cues || kind)),
      item_id: o.id,
    }
  }

  // Downsample the already rendered posters. Muted images stay together by brightness.
  async function readColors() {
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = 20
    const ctx = canvas.getContext('2d', { willReadFrequently: true })
    if (!ctx) return
    await Promise.allSettled(
      cells.map(async (c) => {
        const key = c.f || c.o
        const img = c.el.querySelector('img')
        if (!img || palettes.has(key)) return
        await img.decode()
        ctx.drawImage(img, 0, 0, 20, 20)
        const px = ctx.getImageData(0, 0, 20, 20).data
        const bins = Array(7).fill(0)
        let light = 0
        for (let i = 0; i < px.length; i += 4) {
          const r = px[i],
            g = px[i + 1],
            b = px[i + 2]
          light += (r + g + b) / 1200
          const chroma = Math.max(r, g, b) - Math.min(r, g, b)
          const hue = (Math.atan2(1.732 * (g - b), 2 * r - g - b) * 180) / Math.PI
          const slot =
            hue < -151
              ? 3
              : hue < -95
                ? 4
                : hue < -58
                  ? 5
                  : hue < -16
                    ? 6
                    : hue < 24
                      ? 0
                      : hue < 77
                        ? 1
                        : hue < 155
                          ? 2
                          : 3
          bins[slot] += chroma * chroma
        }
        const peak = Math.max(...bins)
        palettes.set(key, peak > 170000 ? bins.indexOf(peak) : light < 85 ? 7 : light > 160 ? 8 : 9)
      }),
    )
  }

  function render(view, which) {
    if (scope !== which || !view.length) {
      topic = query = ''
      selected = camera = null
    }
    scope = which
    cells = view.map(cellFor)
    byId = new Map(cells.map((c) => [c.item_id, c]))
    if (!cells.length) return `<div class="blank">${icon('Layers')}Nothing to map yet</div>`
    return `<section class="semantic-grid" aria-label="Semantic Grid map">
      <div class="sg-toolbar" data-semantic-toolbar>
        <div class="sg-strip">
          <div class="sg-strip-shell">
            <div class="sg-topics" role="group" aria-label="Semantic clusters"></div>
            ${control('prev', 'ChevronLeft', 'Scroll clusters left')}${control('next', 'ChevronRight', 'Scroll clusters right')}
          </div>
          <div class="sg-actions" hidden>${control('store', 'Bookmark', 'Keep matching items on Shelf', 'Shelf')}${control('pick', 'CircleCheck', 'Select matching files', 'Select')}</div>
        </div>
        <div class="sg-controls">
          <label>${icon('Search')}<input data-semantic-search type="search" value="${safe(query)}" placeholder="Filter map…" aria-label="Filter semantic map" autocomplete="off" spellcheck="false"></label>
          <div class="sg-modes" role="group" aria-label="Map perspective">
            <button data-semantic-mode="semantic" title="Group by meaning, tags, and content" aria-label="Meaning">${icon('Layers')}<span>Meaning</span></button>
            <button data-semantic-mode="color" title="Group by dominant color palette" aria-label="Color">${icon('Pipette')}<span>Color</span></button>
          </div>
          <div class="sg-zoom" role="group" aria-label="Zoom controls">
            <button data-semantic-zoom="out" aria-label="Zoom out" title="Zoom out (-)">${icon('Minus')}</button>
            <button data-semantic-zoom-level data-semantic-zoom="cycle" title="Step zoom level"></button>
            <button data-semantic-zoom="in" aria-label="Zoom in" title="Zoom in (+)">${icon('Plus')}</button>
            <button data-semantic-zoom="reset" aria-label="Fit map to view" title="Fit map (0)">Fit</button>
          </div>
        </div>
      </div>
      <div class="sg-stage">
        <div class="sg-viewport" role="grid" aria-label="Semantic map canvas" tabindex="-1">
          <div class="sg-world"></div>
          <div class="sg-empty" hidden role="status">No matching cells in this map <button data-sg="clear">Clear filter</button></div>
        </div>
        <aside class="sg-detail" aria-label="Selected item details" hidden></aside>
      </div>
      <footer class="sg-footer">
        <span role="status"></span><span></span>
        <button data-sg="help" aria-expanded="false">${icon('ChevronRight')}How the map works</button>
      </footer>
      <div class="sg-help" role="dialog" aria-label="How the semantic map works" hidden>
        ${control('help', 'X', 'Close help')}<strong>Local Semantic Grid</strong>
        <p>Nearby items share a topic or a color. Click a cell to see related posts. Scroll to zoom, then drag to move around.</p>
        <dl><dt>Arrows</dt><dd>Walk 2D neighbors</dd><dt>+ / - / 0</dt><dd>Zoom &amp; fit map</dd>
        <dt>/</dt><dd>Filter map</dd><dt>Enter / J</dt><dd>Jump to post</dd><dt>Space</dt><dd>Preview item</dd>
        <dt>Shift+S</dt><dd>Keep on Shelf</dd><dt>Esc</dt><dd>Close detail or clear filter</dd></dl>
      </div>
    </section>`
  }

  function tile(c) {
    const { f, src, title, o, kind } = c
    const stack = o.files.length > 1
    let body
    if (src) {
      body = `<img src="${safe(src)}" draggable="false" alt="">`
      if (kind === 'video' || c.url === book.clip.url)
        body += `<small>${icon('Play')}${f?.duration ? fmt(f.duration) : ''}</small>`
      if (kind === 'link' && c.url !== book.clip.url)
        body += `<small>${icon('Link')}<span>${safe(c.domain)}</span></small>`
      if (stack) body += `<small>${icon('Layers')}${o.files.length}</small>`
    } else {
      const glyph =
        { note: 'StickyNote', video: 'Video', audio: 'AudioLines', link: 'Link', tabs: 'Layers' }[kind] ||
        'File'
      const waveform =
        kind === 'audio'
          ? map
              .generateMiniWaveform(title, f.peaks, 32)
              .map((n) => `<i style="height:${n * 100}%"></i>`)
              .join('')
          : ''
      body = `<span class="sg-copy"><span>${icon(glyph)}${safe(c.domain || kind)}</span>
        <strong>${safe(title)}</strong>${waveform ? `<span class="sg-wave">${waveform}</span>` : ''}
        <span class="sg-byline">${safe(o.channel)} · ${safe(o.day)}</span></span>`
    }
    return `<div class="sg-cell${stack ? ' sg-stack' : ''}" role="gridcell" data-id="${o.id}" data-semantic-cell="${o.id}" ${f ? 'data-file="0"' : ''}
      aria-label="${safe(title)}" style="${tint(c.topic.slot)};left:${c.box.x}px;top:${c.box.y}px">
      ${body}${f ? selection.check(f) : ''}${f ? `<span class="sg-grip" draggable="true" title="Drag ${safe(f.name)}">${icon('GripVertical')}</span>` : ''}
      ${o.shelf ? `<span class="sg-saved">${icon('Bookmark')}</span>` : ''}</div>`
  }

  function arrange() {
    const groups = new Map()
    for (const c of cells) {
      const slot = mode === 'semantic' ? c.meaning : (palettes.get(c.f || c.o) ?? 10)
      const label = mode === 'semantic' ? themes[slot][0] : colors[slot] || 'No palette'
      if (!groups.has(label)) groups.set(label, { id: label, slot, label, members: [] })
      c.topic = groups.get(label)
      c.topic.members.push(c)
      c.topic_id = label
    }
    topics = [...groups.values()].sort((a, b) => a.slot - b.slot)
    if (!groups.has(topic)) topic = ''
    const count = cells.length,
      ratio = root.clientWidth / Math.max(1, viewport.clientHeight)
    const rows = Math.ceil(count / clamp(Math.round(Math.sqrt((count * ratio) / 1.32)), 1, count))
    const cols = Math.ceil(count / rows)
    metrics = map.computeGridMetrics(cols, rows, count)
    cells = topics.flatMap((group) => group.members)
    // Compact groups into two-column bands, alternating direction at each edge.
    const band = rows > 4 ? 2 : 1
    cells.forEach((c, i) => {
      const k = Math.floor(i / (band * rows))
      const width = Math.min(band, cols - k * band)
      const offset = i % (band * rows)
      const row = Math.floor(offset / width)
      c.col = k * band + (row % 2 ? width - 1 - (offset % width) : offset % width)
      c.row = k % 2 ? rows - row - 1 : row
      c.box = map.cellRect(c.col, c.row, metrics)
    })
    for (const t of topics) {
      t.count = t.members.length
      t.anchor = t.members.find((c) => !c.row) || t.members.find((c) => c.row === rows - 1)
    }
    const { contours } = map.computeTerritoryGeometry(cells, metrics)
    delete world.dataset.ready
    world.style.width = metrics.worldWidth + 'px'
    world.style.height = metrics.worldHeight + 'px'
    world.style.setProperty('--cw', metrics.cellWidth + 'px')
    world.style.setProperty('--ch', metrics.cellHeight + 'px')
    world.innerHTML = `<svg class="sg-plate" aria-hidden="true">${topics
      .map(
        (t) =>
          `<path style="${tint(t.slot)}" fill-rule="evenodd" d="${contours.get(t.id).paths.join(' ')}"/>`,
      )
      .join('')}</svg>
      ${cells.map(tile).join('')}<svg class="sg-arcs" aria-hidden="true"></svg><div class="sg-labels"></div>`
    cells.forEach((c, i) => {
      c.el = world.children[i + 1]
      if (c.f) c.el.querySelector('[data-pick-file]').tabIndex = -1
    })
    find('.sg-modes').hidden = mode !== 'color' && !cells.some((c) => c.src)
    find('.sg-topics').innerHTML =
      `<button data-semantic-topic="all">All <small></small></button>` +
      topics
        .map(
          (t) =>
            `<button data-semantic-topic="${t.id}" style="${tint(t.slot)}">${dot}${t.label}<small></small></button>`,
        )
        .join('')
    all('[data-semantic-mode]', root).forEach((btn) =>
      btn.setAttribute('aria-pressed', btn.dataset.semanticMode === mode),
    )
    filter()
    drawDetail()
  }

  function neighbors(c) {
    const score = (other) =>
      (c.topic === other.topic ? 8 : 0) +
      (c.kind === other.kind ? 2 : 0) +
      (c.o.channel === other.o.channel ? 1 : 0) -
      Math.hypot(c.col - other.col, c.row - other.row) / 4
    return cells
      .filter((x) => x !== c && score(x) > 0)
      .sort((a, b) => score(b) - score(a))
      .slice(0, 3)
  }

  function connections(c) {
    if (c) c.related = neighbors(c).map((other) => ({ item_id: other.item_id }))
    const arcs = map.computeAffinityArcs(c, byId, metrics, matching, !!(topic || query))
    find('.sg-arcs').innerHTML = arcs
      .map(
        (a) =>
          `<path d="${a.path}"/><circle cx="${a.x1}" cy="${a.y1}" r="3"/><circle cx="${a.x2}" cy="${a.y2}" r="3"/>`,
      )
      .join('')
  }

  function scrollState() {
    const el = find('.sg-topics')
    find('[data-sg=prev]').hidden = el.scrollLeft < 2
    find('[data-sg=next]').hidden = el.scrollWidth - el.scrollLeft - el.clientWidth < 2
  }

  function filter() {
    const terms = query.trim().toLowerCase().split(/\s+/)
    const hits = cells.filter((c) =>
      terms.every((term) => (c.words + ' ' + c.topic_id.toLowerCase()).includes(term)),
    )
    matching = new Set(hits.filter((c) => !topic || c.topic_id === topic).map((c) => c.item_id))
    const filtered = !!(topic || query)
    const active = current() || cells.find((c) => matching.has(c.item_id)) || cells[0]
    for (const c of cells) {
      c.el.classList.toggle('sg-dim', !matching.has(c.item_id))
      c.el.setAttribute('aria-selected', c === current())
      c.el.tabIndex = c === active ? 0 : -1
    }
    all('.sg-plate path', world).forEach((path, i) => {
      path.classList.toggle('sg-dim', !!topic && topics[i].id !== topic)
      path.classList.toggle('sg-current', topics[i].id === topic)
    })
    const buttons = all('[data-semantic-topic]', root)
    for (const b of buttons) {
      const key = b.dataset.semanticTopic
      b.querySelector('small').textContent =
        key === 'all' ? hits.length : hits.filter((c) => c.topic_id === key).length
      b.setAttribute('aria-pressed', (topic || 'all') === key)
    }
    find('.sg-labels').hidden = filtered || !!current()
    find('.sg-empty').hidden = !!matching.size
    find('.sg-actions').hidden = !filtered || !matching.size
    find('[data-sg=pick]').hidden = !cells.some((c) => matching.has(c.item_id) && c.f)
    find('.sg-footer span').textContent = filtered
      ? `${matching.size} of ${cells.length} items`
      : `${cells.length} ${cells.length === 1 ? 'item' : 'items'} · ${topics.length} ${topics.length === 1 ? 'cluster' : 'clusters'}`
    find('.sg-footer span + span').textContent =
      topic ||
      current()?.topic_id ||
      (mode === 'semantic'
        ? 'Grouped locally by meaning, tags, and media similarity.'
        : 'Grouped locally by color palette.')
    const tab = buttons.find((b) => b.getAttribute('aria-pressed') === 'true')
    const list = tab.parentElement
    if (tab.offsetLeft < list.scrollLeft + 24) list.scrollLeft = tab.offsetLeft - 24
    else if (tab.offsetLeft + tab.offsetWidth > list.scrollLeft + list.clientWidth - 24)
      list.scrollLeft = tab.offsetLeft + tab.offsetWidth - list.clientWidth + 24
    scrollState()
    connections(current())
  }

  function multiplier() {
    return camera.scale / fit.baseScale
  }

  function position(next, animate = false) {
    camera = next
    const scale = camera.scale,
      mult = multiplier()
    world.classList.toggle('sg-ease', animate && !reduceMotion.matches)
    world.style.transform = `translate3d(${camera.tx}px,${camera.ty}px,0) scale(${scale})`
    world.classList.toggle('sg-tiny', scale < 0.58)
    world.classList.toggle('sg-large', scale > 0.85)
    world.style.setProperty('--sg-type', clamp(11 / scale, 11, 22) + 'px')
    const level = find('[data-semantic-zoom-level]')
    level.textContent = map.formatZoomMultiplier(mult)
    level.setAttribute('aria-label', 'Zoom level ' + level.textContent + ', click to step')
    find('[data-semantic-zoom=out]').disabled = mult <= 0.73 || camera.scale <= 0.181
    find('[data-semantic-zoom=in]').disabled = mult >= 3.79
    find('[data-semantic-zoom=reset]').disabled = Math.abs(mult - 1) < 0.01
    const labels = find('.sg-labels')
    labels.style.opacity = map.islandLabelOpacity(mult)
    const grab = mult > 1.06
    if (world.classList.contains('sg-grab') !== grab || !world.hasAttribute('data-ready')) {
      world.classList.toggle('sg-grab', grab)
      world.dataset.ready = ''
      for (const c of cells) c.el.draggable = !!c.f && !grab
    }
  }

  function frameTopic(animate) {
    const group = topics.find((t) => t.id === topic)
    if (!group) return position(fit.camera, animate)
    const x = group.members.map((c) => c.col),
      y = group.members.map((c) => c.row)
    const bounds = {
      min_col: Math.min(...x),
      min_row: Math.min(...y),
      max_col: Math.max(...x),
      max_row: Math.max(...y),
    }
    position(map.fitTopicCamera(bounds, metrics, size, fit.baseScale, 18), animate)
  }

  function resize(resetView = false) {
    if (!root || !viewport.clientWidth || !viewport.clientHeight) return
    if (!metrics || (root.clientWidth !== size?.rootWidth && viewport.clientHeight !== size?.height)) {
      arrange()
      resetView = true
    }
    const mult = camera && fit && !resetView ? multiplier() : 1
    size = { rootWidth: root.clientWidth, width: viewport.clientWidth, height: viewport.clientHeight }
    fit = map.fitCamera(metrics, size, 3)
    // The desktop minimum zoom can clip the outer rows on a phone.
    const scale = Math.min(fit.baseScale, size.width / metrics.worldWidth, size.height / metrics.worldHeight)
    if (scale < fit.baseScale) {
      fit = { baseScale: scale, camera: map.clampCamera({ scale }, metrics, size) }
    }
    // Inside the scaled case the centers of even large cells are too small for labels.
    const edges = topics.filter((t) => t.count > 1 && t.anchor)
    find('.sg-labels').innerHTML = map
      .computeIslandLabels(edges, metrics, scale)
      .map((label) => {
        const y = label.y / scale < metrics.worldHeight / 2 ? 14 : metrics.worldHeight - 14
        const t = edges.find((t) => t.id === label.topicId)
        return `<span style="left:${label.x / scale}px;top:${y}px;transform:translate(-50%,-50%) scale(${1 / scale});${tint(t.slot)}">${dot}${label.label}</span>`
      })
      .join('')
    frameTopic(false)
    if (!topic && mult !== 1) zoom(mult, undefined, undefined, false)
    if (current()) position(map.focusCellCamera(current(), camera, metrics, size))
    scrollState()
  }

  function zoom(mult, x, y, animate = true) {
    if (mult === 1 || (fit.baseScale <= 0.18 && mult < 1)) return position(fit.camera, animate)
    const box = current()?.box
    const ax = x ?? (box ? box.cx * camera.scale + camera.tx : size.width / 2)
    const ay = y ?? (box ? box.cy * camera.scale + camera.ty : size.height / 2)
    const target = map.zoomAroundPoint(
      camera,
      clamp(mult, 0.72, 3.8) * fit.baseScale,
      ax,
      ay,
      metrics,
      size,
      fit.baseScale,
    )
    position(target, animate)
  }

  function step(action) {
    const mult = multiplier()
    const levels = [0.72, 1, 2, 3, 3.8]
    if (action === 'reset') return zoom(1)
    if (action === 'out') return zoom(levels.findLast((v) => v < mult - 0.05) ?? 0.72)
    zoom(levels.find((v) => v > mult + 0.05) ?? (action === 'in' ? 3.8 : 1))
  }

  function drawDetail() {
    const c = current()
    detail.hidden = !c
    if (!c) return detail.replaceChildren()
    const { o, f, title, url } = c
    const open = visual(f)
    const media = o.files
      .map((file, i) =>
        file.type === 'video'
          ? photo(file, i)
          : visual(file)
            ? `
      <button data-file="${i}" data-sg="preview" draggable="true" aria-label="Open ${safe(file.name)}">
        ${visualSrc(file) ? `<img draggable="false" src="${safe(visualSrc(file))}" alt="${safe(file.name)}">` : icon('Video')}
      </button>`
            : fileHTML(file, i),
      )
      .join('')
    const related = neighbors(c)
    const card = url === book.clip.url ? videoLink() : url && linkPreview(url)
    const body = (card ? o.text.replace(url, '') : o.text).trim()
    detail.dataset.id = o.id
    detail.innerHTML = `<div class="sg-head"><button data-sg="topic" style="${tint(c.topic.slot)}">${dot}${c.topic_id}</button>
      ${control('close', 'X', 'Close detail card')}</div>
      <div class="sg-tools">
        <button data-sg="jump" data-semantic-jump>${icon('ArrowRight')}Jump to post <span>${safe(o.channel)}</span></button>
        ${f?.type === 'video' ? control('open', 'Play', 'Play or pause video', 'Play') : control('open', open ? 'Images' : 'Info', open ? 'Open in Lightbox' : 'Open Inspector', open ? 'Lightbox' : 'Inspect')}
        ${control('keep', 'Bookmark', 'Keep on Shelf', 'Shelf')}
        ${f ? `<a href="${safe(f.src)}" title="Download" aria-label="Download" download="${safe(f.name)}">${icon('Download')}</a>` : ''}
      </div>
      <div class="sg-body">
        ${card && !body ? '' : `<strong>${safe(title)}</strong>`}
        <div class="sg-meta">${safe(o.day)} · ${safe(o.time)} · ${safe(o.device)}</div>
        ${media ? `<div class="sg-media">${media}</div>` : ''}
        ${body && body !== title ? `<div class="sg-note">${format(body.replace(title + '\n', ''))}</div>` : ''}
        ${card || ''}
        ${
          related.length
            ? `<div class="sg-related">Related items${related
                .map(
                  (x) =>
                    `<button style="${tint(x.topic.slot)}" data-semantic-related="${x.item_id}">${dot}<span>${safe(x.title)}</span>${icon('ArrowRight')}</button>`,
                )
                .join('')}</div>`
            : ''
        }
      </div>`
    paintSound()
  }

  function choose(c, center = false) {
    clearTimeout(hoverTimer)
    if (c && !matching.has(c.item_id)) {
      if (c.topic_id !== topic) topic = ''
      query = search.value = ''
    }
    const was = current()
    selected = c?.item_id
    select(c?.o, c?.f)
    drawDetail()
    filter()
    if (size.width !== viewport.clientWidth) resize()
    if (c) position(map.focusCellCamera(c, camera, metrics, size, center), true)
    focus(c?.el || was?.el || viewport)
  }

  function preview(file) {
    if (!visual(file)) return info(current().o, file)
    if (file.type === 'video') {
      const index = current().o.files.indexOf(file)
      return playInline(detail.querySelector('.photo[data-file="' + index + '"]'), file)
    }
    seeFile(
      file,
      cells
        .filter((c) => matching.has(c.item_id))
        .flatMap((c) => c.o.files)
        .filter((f) => f.type === 'image'),
    )
  }

  function chooseTopic(key) {
    topic = key === 'all' || topic === key ? '' : key
    filter()
    frameTopic(true)
  }

  function keep(list) {
    if (!list.length) return
    for (const c of list) c.o.shelf = true
    selection.keepPost(list[0].o)
  }

  function help(open) {
    const button = find('.sg-footer button')
    button.setAttribute('aria-expanded', open)
    find('.sg-help').hidden = !open
    focus(open ? find('.sg-help button') : button)
  }

  async function changeMode(next) {
    if (mode === next) return
    mode = next
    topic = query = search.value = ''
    selected = null
    select(null)
    detail.hidden = true
    detail.replaceChildren()
    if (mode === 'color') {
      const mounted = root
      await readColors()
      if (mounted !== root || mode !== next) return
    }
    metrics = null
    resize(true)
  }

  function click(e) {
    const cell = e.target.closest('[data-semantic-cell]')
    const b = e.target.closest('button')
    if (viewport.contains(e.target) && ((moved && e.detail) || e.metaKey || e.ctrlKey || e.shiftKey)) return
    if (b?.hasAttribute('data-pick-file')) return
    if (cell) {
      const c = byId.get(+cell.dataset.semanticCell)
      if (e.detail === 2 && c === current()) preview(c.f)
      else choose(c)
      return
    }
    if (!b) {
      if (viewport.contains(e.target)) {
        choose()
        if (e.detail === 2) zoom(multiplier() > 1.25 ? 1 : 2)
      }
      return
    }
    const d = b.dataset
    if (d.semanticTopic) return chooseTopic(d.semanticTopic)
    if (d.semanticMode) return changeMode(d.semanticMode)
    if (d.semanticZoom) return step(d.semanticZoom)
    if (d.semanticRelated) return choose(byId.get(+d.semanticRelated), true)
    const c = current()
    switch (d.sg) {
      case 'prev':
      case 'next': {
        const list = find('.sg-topics')
        list.scrollLeft += list.clientWidth * (d.sg === 'prev' ? -0.65 : 0.65)
        break
      }
      case 'help':
        help(find('.sg-help').hidden)
        break
      case 'close':
        choose()
        break
      case 'topic':
        chooseTopic(c.topic_id)
        break
      case 'clear':
        query = search.value = ''
        chooseTopic('all')
        break
      case 'jump':
        showEntry(c.o, c.f)
        break
      case 'open':
        preview(c.f)
        break
      case 'preview':
        preview(c.o.files[+d.file])
        break
      case 'keep':
        keep([c])
        break
      case 'store':
        keep(cells.filter((x) => matching.has(x.item_id)))
        break
      case 'pick':
        selection.toggleAll(cells.filter((x) => matching.has(x.item_id)).flatMap((x) => x.o.files))
        break
    }
  }

  function keydown(e) {
    if (!root || !metrics || e.defaultPrevented || e.isComposing || e.metaKey || e.ctrlKey || e.altKey)
      return false
    if (!root.contains(e.target) && !e.target.closest('#layout-seg')) return false
    if (e.target === search && e.key === 'Escape') {
      query = search.value = ''
      filter()
      focus(viewport)
    } else if (e.target.matches('input,textarea,select,[contenteditable]')) return false
    else if (e.key === 'Escape') {
      if (!find('.sg-help').hidden) help(false)
      else if (current()) choose()
      else if (query) {
        query = search.value = ''
        filter()
      } else if (topic) chooseTopic('all')
      else return false
    } else if (e.key.startsWith('Arrow')) {
      if (matching.size)
        choose(map.findNeighborCell(current(), e.key.slice(5).toLowerCase(), cells, matching) || current())
    } else if (e.key === 'Home' || e.key === 'End') {
      if (matching.size) choose(cells.filter((c) => matching.has(c.item_id)).at(e.key === 'Home' ? 0 : -1))
    } else if (e.key === '/') {
      search.focus()
      search.select()
    } else if (['+', '=', '-', '_', '0'].includes(e.key))
      step(e.key === '0' ? 'reset' : '+='.includes(e.key) ? 'in' : 'out')
    else if (e.shiftKey && e.key.toLowerCase() === 's' && (current() || topic || query))
      keep(current() ? [current()] : cells.filter((x) => matching.has(x.item_id)))
    else if (e.target.closest('button,a')) return false
    else if (e.key.toLowerCase() === 'x' && current()?.f) selection.toggle(current().o, current().f, false)
    else if (current() && (e.key === 'Enter' || e.key.toLowerCase() === 'j'))
      showEntry(current().o, current().f)
    else if (current() && e.key === ' ') preview(current().f)
    else if (e.key === 'Enter' && e.target.dataset.semanticCell)
      choose(byId.get(+e.target.dataset.semanticCell))
    else return false
    e.preventDefault()
    return true
  }

  function point(e) {
    const rect = viewport.getBoundingClientRect()
    return {
      x: ((e.clientX - rect.left) * size.width) / rect.width,
      y: ((e.clientY - rect.top) * size.height) / rect.height,
    }
  }

  function gesture() {
    const [a, b] = pointers.values()
    return !b ? a : { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, dist: Math.hypot(a.x - b.x, a.y - b.y) }
  }

  function mount() {
    clearTimeout(hoverTimer)
    root = feed.querySelector('.semantic-grid')
    pointers.clear()
    metrics = null
    moved = false
    if (!root) {
      scope = cells = byId = topics = detail = world = viewport = search = null
      return
    }
    viewport = find('.sg-viewport')
    world = find('.sg-world')
    detail = find('.sg-detail')
    search = find('[data-semantic-search]')
    resize()
    if (metrics && mode === 'color' && cells.some((c) => c.src && !palettes.has(c.f || c.o))) {
      const mounted = root
      readColors().then(() => {
        if (root !== mounted || mode !== 'color') return
        metrics = null
        resize(true)
      })
    }
    root.onclick = click
    search.oninput = () => {
      query = search.value
      filter()
    }
    find('.sg-topics').onscroll = scrollState
    viewport.onpointerdown = (e) => {
      moved = false
      if (
        e.button ||
        e.target.closest('button') ||
        (e.pointerType === 'mouse' && e.target.closest('[draggable=true]'))
      )
        return
      pointers.set(e.pointerId, point(e))
    }
    viewport.onpointermove = (e) => {
      if (!pointers.has(e.pointerId) || !e.buttons) return
      const prev = gesture()
      const p = point(e)
      if (!moved && pointers.size === 1 && Math.hypot(p.x - prev.x, p.y - prev.y) < 4) return
      moved = true
      viewport.setPointerCapture(e.pointerId)
      pointers.set(e.pointerId, p)
      const next = gesture()
      if (next.dist && prev.dist) zoom((multiplier() * next.dist) / prev.dist, next.x, next.y, false)
      position(map.panCamera(camera, next.x - prev.x, next.y - prev.y, metrics, size))
    }
    viewport.onpointerup = viewport.onpointercancel = (e) => pointers.delete(e.pointerId)
    viewport.onpointerover = (e) => {
      if (current() || e.pointerType === 'touch') return
      const el = e.target.closest('[data-semantic-cell]')
      clearTimeout(hoverTimer)
      hoverTimer = setTimeout(() => connections(byId.get(+el?.dataset.semanticCell)), 110)
    }
    viewport.onpointerleave = () => {
      if (!moved) pointers.clear()
      clearTimeout(hoverTimer)
      connections(current())
    }
  }

  on(
    feed,
    'wheel',
    (e) => {
      if (!root || !metrics) return
      const strip = e.target.closest('.sg-topics')
      if (strip && Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
        e.preventDefault()
        strip.scrollLeft += e.deltaY
      }
      if (!viewport.contains(e.target)) return
      e.preventDefault()
      const { x, y } = point(e)
      if (multiplier() > 1.05 && !e.ctrlKey && !e.metaKey && (Math.abs(e.deltaX) > 2 || e.shiftKey))
        position(map.panCamera(camera, -e.deltaX, -e.deltaY, metrics, size))
      else zoom(multiplier() * Math.exp(-e.deltaY * (e.ctrlKey || e.metaKey ? 0.009 : 0.0022)), x, y, false)
    },
    { passive: false },
  )

  return {
    render,
    mount,
    resize,
    keydown,
    reset() {
      scope = null
      mode = 'semantic'
    },
  }
}
