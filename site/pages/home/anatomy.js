function mountNotes() {
  const panel = $('info'),
    reader = $('reader'),
    plate = $('plate'),
    probe = $('glass')
  const sections = all('#notes [data-part]')
  const links = [],
    guides = [],
    stops = []
  const state = { index: 0, value: 0, highlight: -1, lens: 0, width: 0, height: 0, connect, scan, locate }
  const pins = [
    [0.924, 0.205],
    [0.107, 0.096],
    [0.053, 0.492],
    [0.223, 0.91],
    [0.941, 0.737],
    [0.773, 0.934],
    [0.763, 0.078],
  ]
  const observer = new ResizeObserver(measure)
  const events = new AbortController()
  const on = (el, type, fn) => el.addEventListener(type, fn, { signal: events.signal })
  const number = (n) => String(n + 1).padStart(2, '0')

  function connect(i, x, y) {
    const [u, v] = pins[i],
      A = u * state.width,
      B = v * state.height
    const offset = Math.sign(x - A)
    const start = A + 15 * offset,
      bend = start + (x - start) * 0.43
    const p = guides[i]
    p.line.setAttribute('d', 'M' + start + ' ' + B + 'H' + bend + 'L' + x + ' ' + y)
    p.dot.setAttribute('cx', x)
    p.dot.setAttribute('cy', y)
  }
  function sync() {
    if (!panel.open) return
    const i = state.highlight === -1 ? state.index : state.highlight
    $('figureNo').textContent = number(i)
    $('figureName').textContent = sections[i].querySelector('h3').textContent
    for (let j = 0; j < sections.length; j++) {
      sections[j].classList.toggle('active', state.index === j)
      if (j === state.index) links[j].setAttribute('aria-current', 'location')
      else links[j].removeAttribute('aria-current')
      guides[j].group.classList.toggle('lit', i === j)
    }
  }
  function track(event) {
    if (!panel.open || !stops.length) return
    const y = Math.max(0, reader.scrollTop)
    let key = 0
    while (key < stops.length - 1 && y >= stops[key + 1]) key++
    const t = key < stops.length - 1 ? clamp((y - stops[key]) / Math.max(1, stops[key + 1] - stops[key])) : 0
    const value = key + t
    if (state.index !== Math.round(value)) {
      state.index = Math.round(value)
      sync()
    } else if (reduceMotion.matches && event?.type === 'scroll') return
    state.value = reduceMotion.matches ? state.index : value
    sculpture.repaint()
  }
  function measure() {
    if (!panel.open) return
    const rb = reader.getBoundingClientRect(),
      art = $('specimen').getBoundingClientRect()
    const inset = getComputedStyle(reader).display === 'block' ? art.height : 0
    const horizon = Math.min(54, inset ? 26 : reader.clientHeight * 0.055) + inset
    const end = reader.scrollHeight - reader.clientHeight
    state.width = plate.clientWidth
    state.height = plate.clientHeight
    const size = Math.min(state.width, state.height)
    state.lens = Math.min(size * 0.36, clamp(size * 0.154, 38, 174))
    probe.style.setProperty('--radius', state.lens + 'px')
    sections.forEach((el, i) => {
      const y = el.getBoundingClientRect().top - rb.top + reader.scrollTop
      stops[i] = i === 0 ? 0 : clamp(y - horizon, 0, end)
    })
    // On tall windows the last two headings can already be in view at the same time.
    const gap = Math.min(150, (reader.clientHeight - inset) * 0.2, end / stops.length)
    for (let i = stops.length - 2; i > 0; i--) stops[i] = Math.min(stops[i], stops[i + 1] - gap)
    track()
  }
  function choose(i) {
    measure()
    reader.scrollTo({ top: stops[i], behavior: reduceMotion.matches ? 'instant' : 'smooth' })
    state.highlight = -1
    sync()
  }
  function light(i) {
    if (state.highlight === i) return
    state.highlight = i
    sync()
    sculpture.repaint()
  }
  for (const [i, section] of sections.entries()) {
    const item = document.createElement('button')
    const name = section.querySelector('h3').textContent
    item.innerHTML = '<span>' + number(i) + '</span>'
    item.setAttribute('aria-label', number(i) + ' ' + name)
    item.style.left = 100 * pins[i][0] + '%'
    item.style.top = 100 * pins[i][1] + '%'
    item.onclick = () => choose(i)
    item.onpointerenter = (e) => {
      if (e.pointerType !== 'touch') light(i)
    }
    item.onpointerleave = () => light(-1)
    item.onfocus = () => {
      if (item.matches(':focus-visible')) light(i)
    }
    item.onblur = () => light(-1)
    links.push(item)
    $('parts').append(item)
    const group = document.createElementNS('http://www.w3.org/2000/svg', 'g')
    group.innerHTML = '<path/><circle r="2.6"/>'
    guides.push({ group, line: group.firstElementChild, dot: group.lastElementChild })
    $('filaments').append(group)
  }
  let from, to, direction, elapsed, travel, pause, last
  function nextPass() {
    if (from < 0.32) direction = 1
    else if (from > 0.72) direction = -1
    else if (Math.random() < 0.24) direction *= -1
    to = clamp(from + direction * (0.15 + Math.random() * 0.21), 0.105, 0.95)
    travel = 0.48 + Math.abs(to - from) * (5.5 + Math.random() * 4)
    pause = 0.12 + Math.random() * 0.48
    elapsed = 0
  }
  function scan(now) {
    if (reduceMotion.matches) return 0.68
    elapsed += last ? clamp((now - last) / 1000, 0, 0.14) : 0
    last = now
    if (elapsed >= travel + pause) {
      from = to
      nextPass()
    }
    const t = clamp(elapsed / travel)
    return from + (to - from) * t * t * (3 - 2 * t)
  }
  function locate(x, y) {
    probe.hidden = false
    probe.style.transform = 'translate3d(' + x + 'px,' + y + 'px,0)'
  }
  on(reduceMotion, 'change', track)
  on(reader, 'scroll', track)
  on(panel, 'keydown', (e) => {
    if (e.altKey || e.metaKey || e.ctrlKey) return
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault()
      choose(clamp(state.index + (e.key === 'ArrowRight' ? 1 : -1), 0, sections.length - 1))
    }
  })
  function open() {
    if (panel.open) return
    panel.showModal()
    reader.focus({ preventScroll: true })
    state.highlight = -1
    from = 0.2 + Math.random() * 0.66
    direction = Math.random() < 0.5 ? -1 : 1
    last = 0
    nextPass()
    $('sample').append($('animal'))
    panel.append($('musicPick'), $('soundNote'))
    sculpture.plate(state)
    if (history.state?.readerTop != null) reader.scrollTop = history.state.readerTop
    measure()
    sync()
    for (const el of [reader, plate, $('notes')]) observer.observe(el)
  }
  function close() {
    if (panel.open) return
    observer.disconnect()
    probe.hidden = true
    $('void').after($('animal'))
    document.body.append($('musicPick'), $('soundNote'))
    sculpture.plate(null)
    if (location.hash === '#info') {
      if (history.state?.fromCover) history.back()
      else history.replaceState(null, '', location.href.split('#')[0])
    }
  }
  function showPreview(action) {
    panel.close()
    // Let Back restore the page position before scrolling the demo into view.
    if (location.hash === '#info' && history.state?.fromCover) {
      window.addEventListener('hashchange', action, { once: true, signal: events.signal })
    } else action()
  }
  $('research').onclick = () => showPreview(stage.openTabs)
  $('nearby').onclick = () => showPreview(stage.openNearby)
  on(panel, 'click', (e) => {
    const link = e.target.closest('a[href]')
    if (!link || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
    if (link.getAttribute('href').startsWith('/docs/')) {
      history.replaceState({ ...history.state, readerTop: reader.scrollTop }, '')
    } else if (link === $('infoClose') || link === $('infoHome')) {
      e.preventDefault()
      panel.close()
    } else if (link.getAttribute('aria-current') === 'page') {
      e.preventDefault()
      reader.scrollTop = 0
      reader.focus({ preventScroll: true })
    }
  })
  $('information').onclick = (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
    e.preventDefault()
    if (location.hash !== '#info') history.pushState({ fromCover: true }, '', '#info')
    open()
  }
  function route() {
    if (location.hash === '#info') open()
    else if (panel.open) panel.close()
  }
  on(window, 'hashchange', route)
  on(panel, 'close', close)
  on(window, 'pagehide', (e) => {
    if (e.persisted) return
    observer.disconnect()
    events.abort()
  })
  route()
}
mountNotes()
