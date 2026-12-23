function resizeSidebar({ frame, side, on }) {
  const { sidebarWidth, trackSidebarResize, clampSidebarWidth } = sidebarSizing
  const handle = $('sidebarResize')
  const compactButton = $('compactSidebar')
  const expandButton = $('railExpand')
  let compact = false,
    width,
    drag

  function sync() {
    frame.classList.toggle('compact', compact && !handle.hidden)
    handle.setAttribute('aria-valuemin', compact ? 0 : sidebarWidth.min)
    handle.setAttribute('aria-valuemax', sidebarWidth.max)
    handle.setAttribute('aria-valuenow', compact ? 0 : side.offsetWidth)
    handle.setAttribute('aria-valuetext', compact ? 'Compact icon rail' : side.offsetWidth + ' pixels')
  }
  function set(next, pixels) {
    compact = next
    width = pixels
    if (width) frame.style.setProperty('--sidebar-size', width + 'px')
    else frame.style.removeProperty('--sidebar-size')
    sync()
  }
  on(compactButton, 'click', () => {
    set(true, width)
    expandButton.focus({ preventScroll: true })
  })
  on(expandButton, 'click', () => {
    set(false, width)
    compactButton.focus({ preventScroll: true })
  })
  on(handle, 'dblclick', () => set(false, compact ? width : null))
  on(handle, 'keydown', (e) => {
    const current = compact ? width || sidebarWidth.default : side.offsetWidth
    const sizes = {
      ArrowLeft: current - 8,
      ArrowRight: current + (compact ? 0 : 8),
      Home: sidebarWidth.min,
      End: sidebarWidth.max,
      Enter: sidebarWidth.default,
    }
    if (!Object.hasOwn(sizes, e.key)) return
    e.preventDefault()
    if (e.key === 'ArrowLeft' && (compact || current <= sidebarWidth.min)) set(true, width)
    else set(false, clampSidebarWidth(sizes[e.key]))
  })
  on(handle, 'pointerdown', (e) => {
    if (e.button !== 0 || !e.isPrimary) return
    handle.setPointerCapture(e.pointerId)
    const start = side.offsetWidth
    const scale = start / side.getBoundingClientRect().width
    const resize = trackSidebarResize({ compact, width: compact ? width || sidebarWidth.default : start })
    drag = (x) => resize(start + (x - e.clientX) * scale)
  })
  on(handle, 'pointermove', (e) => {
    if (!drag || !handle.hasPointerCapture(e.pointerId)) return
    const next = drag(e.clientX)
    set(next.compact, next.width)
  })
  on(handle, 'lostpointercapture', () => {
    drag = null
  })
  return {
    enable(active) {
      handle.hidden = compactButton.hidden = !active
      sync()
    },
    reset: () => set(false),
  }
}
