function channelSymbols({ frame, on, popup, pop, closePopup, channels, change }) {
  const { ROW_TINTS, SYMBOL_CATEGORIES, DEFAULT_CHANNEL_SYMBOL_ID, getSymbol, filterSymbols } = symbolCatalog
  const nav = $('sb-channels')
  const choices = new Map()
  const isOpen = () => popup.dataset.kind === 'symbols'
  let recent, target, opener
  function reset() {
    if (isOpen()) closePopup()
    choices.clear()
    choices.set('general', { symbol: 'iso-cube', tint: 'sky' })
    choices.set('sound', { symbol: 'waveform-rack', tint: 'coral' })
    choices.set('references', { symbol: 'eye-inspo', tint: 'teal' })
    choices.set('notes', { symbol: 'ledger-page', tint: 'amber' })
    recent = [...choices.values()].map((c) => c.symbol).concat('matrix-pads')
  }
  const choice = (ch) => choices.get(ch) || { symbol: DEFAULT_CHANNEL_SYMBOL_ID, tint: null }
  const tintAttr = (id) => (id ? ` data-row-tint="${id}"` : '')
  const glyphs = new Map()
  function glyph(id, size, attrs = '') {
    const sym = getSymbol(id)
    if (!glyphs.has(sym.id)) {
      const markup = sym.shapes.map(({ tag, ...shape }) => {
        const attributes = Object.entries(shape).map(([key, value]) =>
          `${key.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase())}="${safe(value)}"`,
        )
        return `<${tag} ${attributes.join(' ')}/>`
      })
      glyphs.set(sym.id, markup.join(''))
    }
    return `<svg aria-hidden="true" data-symbol="${sym.id}"${attrs} width="${size}" height="${size}" viewBox="0 0 16 16" fill="none" stroke="currentColor">${glyphs.get(sym.id)}</svg>`
  }
  function channelIcon(ch, size = 16) {
    const { symbol, tint } = choice(ch)
    return glyph(symbol, size, ` data-symbol-channel="${safe(ch)}"` + tintAttr(tint))
  }
  function row(ch, i, active, count) {
    const name = safe(ch)
    return `<div class="symbol-row" data-wzyrm-part="channel-row"${tintAttr(choice(ch).tint)}>
      <button type="button" class="sb-btn" data-channel="${i}" aria-label="${name}" title="${name} (${count})" aria-pressed="${active}" aria-keyshortcuts="Shift+F10">
        ${channelIcon(ch)}<span>${name}</span><span class="cnt">${count || ''}</span>
      </button>
      <button type="button" class="symbol-trigger" aria-label="Actions for ${name}" aria-haspopup="dialog" aria-controls="popup" aria-expanded="false">${icon('Ellipsis')}</button>
    </div>`
  }

  const symbolLabel = (id) => (id === DEFAULT_CHANNEL_SYMBOL_ID ? 'Default' : getSymbol(id).name)
  function symbolButton(id, quick = false) {
    const label = safe(symbolLabel(id))
    const action =
      id === DEFAULT_CHANNEL_SYMBOL_ID ? 'No symbol (use default)' : quick ? 'Assign ' + label : label
    return `<button type="button" data-set-symbol="${id}" title="${label}" aria-label="${action}" aria-pressed="${id === choice(target).symbol}">${glyph(id, quick ? 15 : 16)}</button>`
  }
  function tints() {
    const current = choice(target).tint
    const buttons = ROW_TINTS.map(({ id, label }) =>
      `<button type="button" data-set-tint="${id || ''}"${tintAttr(id)} aria-label="Row tint: ${label}"
        title="${label}" aria-pressed="${current === id}"><span></span></button>`,
    )
    return `<div class="symbol-label">Row wash tint<output id="tintName">${ROW_TINTS.find((t) => t.id === current).label}</output></div>
      <div class="symbol-tints" role="group" aria-label="Optional row wash tint">${buttons.join('')}</div>`
  }
  function root() {
    return `<div class="symbol-menu" data-wzyrm-part="symbol-picker" data-symbol-menu-mode="root">
      <div class="symbol-head">${channelIcon(target, 14)}<strong>${safe(target)}</strong><small>Channel</small></div>
      <div class="symbol-label">Quick symbol<output id="symbolName">${safe(symbolLabel(choice(target).symbol))}</output></div>
      <div class="symbol-quick" role="group" aria-label="Quick pick symbols">
        ${[DEFAULT_CHANNEL_SYMBOL_ID, ...recent].map((id) => symbolButton(id, true)).join('')}
      </div>
      ${tints()}
      <button type="button" data-cm-action="open-symbol-picker">${icon('LayoutGrid')}Symbol...${icon('ChevronRight')}</button>
    </div>`
  }
  function picker() {
    return `<div class="symbol-menu" data-wzyrm-part="symbol-picker" data-symbol-menu-mode="picker">
      <div class="symbol-head">
        <button type="button" data-cm-action="back">${icon('ChevronLeft')}Back</button>
        <strong>${safe(target)}</strong>
        <button type="button" data-set-symbol="${DEFAULT_CHANNEL_SYMBOL_ID}" aria-pressed="${choice(target).symbol === DEFAULT_CHANNEL_SYMBOL_ID}">${glyph(DEFAULT_CHANNEL_SYMBOL_ID, 13)}No symbol</button>
      </div>
      <label class="symbol-search">${icon('Search')}<input type="search" id="symbolQuery" autocomplete="off" aria-label="Filter symbols" placeholder="Filter symbols..."></label>
      <div id="symbolGrid"></div>
      ${tints()}
      <div class="symbol-footer"><output id="symbolName"></output><kbd>Esc</kbd></div>
    </div>`
  }
  function preview(id) {
    const grid = $('symbolGrid')
    if (!id && grid) {
      const current = grid.querySelector('[aria-pressed="true"]') || grid.querySelector('button')
      id = current?.dataset.setSymbol
    } else if (!id) id = choice(target).symbol
    $('symbolName').innerHTML = id ? (grid ? glyph(id, 14) : '') + safe(symbolLabel(id)) : 'No match'
  }
  function filter() {
    const query = $('symbolQuery').value
    const matches = filterSymbols(query)
    const grid = $('symbolGrid')
    const groups = SYMBOL_CATEGORIES.map((category) => {
      const group = matches.filter((s) => s.category === category)
      if (!group.length) return ''
      return `<div class="symbol-label">${safe(category)}</div>
        <div class="symbol-options">${group.map((s) => symbolButton(s.id)).join('')}</div>`
    })
    grid.innerHTML = groups.join('') || `<div class="symbol-empty">No symbols match "${safe(query)}"</div>`
    grid.scrollTop = 0
    preview(query.trim() && matches.length ? matches[0].id : null)
  }
  function position() {
    if (!isOpen()) return
    if (!opener.isConnected) return closePopup()
    let x = 0, y = 0
    // Layout coordinates stay aligned when the case is tilted or scaled.
    for (let el = opener; el && el !== frame; el = el.offsetParent) {
      x += el.offsetLeft
      y += el.offsetTop
    }
    y -= $('app-side').scrollTop
    const height = popup.offsetHeight
    const below = y + opener.offsetHeight + 4
    const bottom = frame.clientHeight - height - 8
    const above = y - height - 4
    popup.style.left = clamp(x, 8, frame.clientWidth - popup.offsetWidth - 8) + 'px'
    popup.style.top = clamp(below > bottom && above >= 8 ? above : below, 8, bottom) + 'px'
  }
  function open(row, trigger) {
    if (isOpen() && trigger === opener) return closePopup(true)
    target = channels()[Number(row.querySelector('[data-channel]').dataset.channel)]
    opener = trigger
    pop('symbols', trigger, root(), 'dialog')
    popup.setAttribute('aria-label', 'Actions for ' + target)
    position()
    const selected = popup.querySelector('[data-set-symbol][aria-pressed="true"]')
    const control = selected || popup.querySelector('[data-cm-action]')
    control.focus({ preventScroll: true })
  }
  function flip(showPicker) {
    popup.innerHTML = showPicker ? picker() : root()
    if (showPicker) filter()
    position()
    const filterNow = showPicker && !matchMedia('(pointer: coarse)').matches
    const control = filterNow ? $('symbolQuery') : popup.querySelector('[data-cm-action]')
    control.focus({ preventScroll: true })
  }
  function assign({ setSymbol, setTint }) {
    const ch = choice(target)
    if (setSymbol) {
      closePopup(true)
      if (ch.symbol === setSymbol) return
      ch.symbol = setSymbol
      if (setSymbol !== DEFAULT_CHANNEL_SYMBOL_ID)
        recent = [setSymbol, ...recent.filter((id) => id !== setSymbol)].slice(0, 5)
    } else {
      if (ch.tint === (setTint || null)) return
      ch.tint = setTint || null
      for (const button of all('[data-set-tint]', popup)) {
        const selected = button.dataset.setTint === setTint
        button.setAttribute('aria-pressed', String(selected))
        if (selected) $('tintName').textContent = button.title
      }
    }
    choices.set(target, ch)
    // Keep all the rendered copies in sync without interrupting playback.
    const tint = (el) => {
      if (ch.tint) el.dataset.rowTint = ch.tint
      else delete el.dataset.rowTint
    }
    tint(opener.closest('.symbol-row'))
    for (const svg of all('svg[data-symbol-channel]', frame)) {
      if (svg.dataset.symbolChannel !== target) continue
      if (setSymbol) svg.outerHTML = channelIcon(target, svg.getAttribute('width'))
      else tint(svg)
    }
    change()
  }

  on(nav, 'contextmenu', (e) => {
    const row = e.target.closest('.symbol-row')
    if (!row) return
    e.preventDefault()
    open(row, row.querySelector('[data-channel]'))
  })
  on(nav, 'click', (e) => {
    const trigger = e.target.closest('.symbol-trigger')
    if (trigger) open(trigger.closest('.symbol-row'), trigger)
  })
  on(nav, 'keydown', (e) => {
    const row = e.target.closest('.symbol-row')
    if (row && (e.key === 'ContextMenu' || (e.shiftKey && e.key === 'F10'))) {
      e.preventDefault()
      open(row, e.target)
    }
  })
  on(popup, 'click', (e) => {
    const button = e.target.closest('button')
    if (!isOpen() || !button) return
    if (button.dataset.cmAction) flip(button.dataset.cmAction === 'open-symbol-picker')
    else assign(button.dataset)
  })
  on(popup, 'input', (e) => {
    if (e.target.id === 'symbolQuery') filter()
  })
  for (const type of ['pointerover', 'focusin', 'pointerout', 'focusout']) {
    on(popup, type, (e) => {
      if (!isOpen()) return
      const button = e.target.closest('button')
      const leaving = type.endsWith('out')
      if (button?.dataset.setSymbol) preview(leaving ? null : button.dataset.setSymbol)
      if (button?.dataset.setTint != null)
        $('tintName').textContent = leaving ? popup.querySelector('[data-set-tint][aria-pressed=true]').title : button.title
    })
  }
  on(popup, 'keydown', (e) => {
    if (!isOpen() || e.isComposing || e.metaKey || e.ctrlKey || e.altKey) return
    const input = $('symbolQuery')
    if (input && e.key === 'Escape') {
      if (input.value) {
        input.value = ''
        filter()
        input.focus({ preventScroll: true })
      } else flip(false)
    } else if (e.key === 'ArrowRight' && e.target.dataset.cmAction === 'open-symbol-picker') {
      flip(true)
    } else if (input && e.target === input && e.key === 'Enter') {
      $('symbolGrid').querySelector('button')?.click()
    } else if (e.key === 'Tab' || e.key.startsWith('Arrow')) {
      const inGrid = input && (e.target === input || e.target.closest('#symbolGrid'))
      const horizontal = e.key === 'ArrowLeft' || e.key === 'ArrowRight'
      if (horizontal && e.target === input && input.value) return
      const grid = inGrid && e.key !== 'Tab'
      const options = all('button,input', grid ? $('symbolGrid') : popup)
      if (!options.length) return
      const step = e.shiftKey || e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 1
      const index = options.indexOf(e.target)
      let next = (index + step + options.length) % options.length
      if (index < 0 && step < 0) next = options.length - 1
      if (grid && index >= 0 && !horizontal) {
        const groups = all('.symbol-options', popup)
        const group = e.target.closest('.symbol-options')
        const neighbor = groups[groups.indexOf(group) + step]
        const column = all('button', group).indexOf(e.target)
        if (neighbor) next = options.indexOf(neighbor.children[column] || neighbor.lastElementChild)
        else next = step > 0 ? options.length - 1 : 0
      }
      options[next].focus({ preventScroll: true })
      options[next].scrollIntoView({ block: 'nearest' })
    } else return
    e.stopPropagation()
    e.preventDefault()
  })
  on($('app-side'), 'scroll', () => {
    if (isOpen()) closePopup()
  })
  on(window, 'resize', position)

  reset()
  return { icon: channelIcon, row, reset }
}
