function createSheet({ feed, on, lookup, fileAt }) {
  const toolbar = $('sheetTools'),
    size = $('sheetSize'),
    dates = $('sheetDates')
  const { sheetPreferences, layoutDays, moveInSheet, sheetAnchor, dayHeaderHeight, minSize, maxSize } =
    contactSheet
  const defaults = () => sheetPreferences(null, 'compact', { contact_layout: 'justified' })
  let prefs = defaults(),
    host,
    width = 0,
    days = [],
    cells = []
  const collapsed = new Set()
  size.min = minSize
  size.max = maxSize
  function controls() {
    for (const b of all('[data-fit]', toolbar)) b.setAttribute('aria-pressed', b.dataset.fit === prefs.layout)
    for (const b of all('[data-gap]', toolbar))
      b.setAttribute('aria-pressed', b.dataset.gap === prefs.spacing)
    dates.setAttribute('aria-pressed', prefs.groupByDate)
    size.value = prefs.size
    size.title = 'Thumbnail size · ' + prefs.size + ' px'
    size.setAttribute('aria-valuetext', prefs.size + ' pixels')
  }
  function rect(el, box) {
    el.style.left = box.x + 'px'
    el.style.top = box.y + 'px'
    el.style.width = box.width + 'px'
    el.style.height = box.height + 'px'
  }
  function arrange(force = false) {
    if (!host) return
    host.dataset.fit = prefs.layout
    if (!days.length) return
    const available = host.clientWidth
    if (!available || (!force && width === available)) return
    const focused = cells.find((cell) => cell.tile.el.classList.contains('selected'))
    const anchor = sheetAnchor(cells, focused, { x: 0, y: feed.scrollTop, width, height: feed.clientHeight })
    const offset = anchor ? anchor.y - feed.scrollTop : 0
    width = available
    const groups = prefs.groupByDate ? days : [{ tiles: days.flatMap((day) => day.tiles) }]
    const layout = layoutDays(groups, collapsed, width, prefs)
    host.style.height = layout.height + 'px'
    days.forEach(({ label }, index) => {
      label.hidden = !prefs.groupByDate
      if (!label.hidden) rect(label, { x: 0, y: layout.groups[index].top, width, height: dayHeaderHeight })
    })
    cells = layout.cells
    for (const cell of cells) rect(cell.tile.el, cell)
    if (anchor) {
      const newAnchor = cells.find((cell) => cell.tile === anchor.tile)
      if (newAnchor) feed.scrollTop = newAnchor.y - offset
    }
  }
  function tile(el) {
    const o = lookup(el.dataset.id)
    const f = fileAt(el)
    if (f) {
      const [width, height] = f.dimensions || f.posterSize || []
      return { el, att: { width, height } }
    }
    if (o.text === book.clip.url) return { el, att: { width: 4, height: 3 } }
    if (o.tabs) return { el, kind: 'tab_dump' }
    if (/^https?:\S+$/.test(o.text)) return { el, kind: 'link', title: linkMetadata.get(o.text)?.title || o.text }
    return { el, kind: 'note', item: { body: o.text } }
  }
  function mount() {
    host = feed.querySelector('.sheet-grid')
    toolbar.hidden = !host
    width = 0
    days = []
    cells = []
    if (!host) return
    for (const el of host.children) {
      if (el.classList.contains('day-div')) days.push({ label: el, tiles: [] })
      else if (el.classList.contains('msg')) days.at(-1).tiles.push(tile(el))
    }
    controls()
    arrange()
  }
  function change(next) {
    prefs = { ...prefs, ...next }
    controls()
    arrange(true)
  }
  on(toolbar, 'click', (e) => {
    const b = e.target.closest('button')
    if (!b) return
    if (b.dataset.fit) change({ layout: b.dataset.fit })
    if (b.dataset.gap) change({ spacing: b.dataset.gap })
    if (b === dates) change({ groupByDate: !prefs.groupByDate })
  })
  on(size, 'input', () => change({ size: size.valueAsNumber }))
  function measured(e) {
    if (!host) return
    const media = e.target
    const el = media.closest('.grid-cell')
    if (!el) return
    const f = fileAt(el)
    if (!f || f.posterSize || !host.contains(el)) return
    const box = cells.find((c) => c.tile.el === el)
    if (box?.tile.att?.width && box.tile.att.height) return
    const w = media.videoWidth || media.naturalWidth,
      h = media.videoHeight || media.naturalHeight
    if (w && h) {
      f.dimensions = [w, h]
      if (box) {
        box.tile.att = { width: w, height: h }
        arrange(true)
      }
    }
  }
  on(feed, 'loadedmetadata', measured, { capture: true })
  on(feed, 'load', measured, { capture: true })
  return {
    mount,
    resize: () => arrange(),
    reset() {
      prefs = defaults()
    },
    move(index, key) {
      return cells[moveInSheet(cells, index, key)]?.tile.el
    },
  }
}
