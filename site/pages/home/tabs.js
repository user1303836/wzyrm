function browserWindow({
  modal,
  save,
  enter,
  leave,
  extract,
  frame,
  on,
  toggleSide,
  channels,
  defaultChannel,
  markDrop,
}) {
  const workspace = $('tabWorkspace')
  let active = null,
    handleKeys,
    refresh,
    dragged = []
  const options = (selected) =>
    channels()
      .map((ch) => `<option value="${safe(ch)}" ${ch === selected ? 'selected' : ''}>#${safe(ch)}</option>`)
      .join('')
  const mark = (t) => favicon(t, 'tab-icon')
  function fan(pages = TABS_24, previous) {
    let selected = 0
    const leaves = pages.map((t, i) => {
      const a = (i - (pages.length - 1) / 2) / pages.length
      const offset = Math.sin(a * 2.4)
      return (
        '<button class="tab-leaf" style="--n:' +
        i +
        ';--x:' +
        offset * 100 +
        '%;--y:' +
        offset * offset * 45 +
        'px;--a:' +
        a * 112 +
        'deg;--spine:' +
        t.bg +
        '" aria-label="' +
        safe(t.title) +
        '" data-tab="' +
        i +
        '">' +
        mark(t) +
        '<i></i><i></i><i></i></button>'
      )
    })
    modal(
      'Research Window',
      '<div class="browser-tabs"><div class="tab-fan">' +
        leaves.join('') +
        '</div>' +
        '<div class="tab-caption"><button aria-label="Previous tab" class="mini-act">' +
        icon('ChevronLeft') +
        '</button>' +
        '<div aria-live="polite" id="tabReadout"></div><button aria-label="Next tab" class="mini-act">' +
        icon('ChevronRight') +
        '</button></div>' +
        `<div class="tab-tools"><span>Chrome</span><select aria-label="Destination channel" id="tabsDest">${options(previous?.channel || defaultChannel())}</select><button id="stackTabs">` +
        icon('Layers') +
        'Save ' +
        pages.length +
        ' tabs</button></div></div>',
    )
    const fan = document.querySelector('.tab-fan')
    const buttons = all('button', fan)
    function select(n, focus = false) {
      selected = (n + pages.length) % pages.length
      const tab = pages[selected]
      $('tabReadout').innerHTML =
        '<span>' +
        safe(tab.title) +
        '</span><small>' +
        String(selected + 1).padStart(2, '0') +
        ' / ' +
        pages.length +
        ' &nbsp; ' +
        safe(tab.host) +
        '</small>'
      buttons.forEach((btn, i) => {
        btn.tabIndex = i === selected ? 0 : -1
        btn.setAttribute('aria-pressed', i === selected)
        btn.style.setProperty('--push', clamp((i - selected) / 2, -1, 1))
      })
      if (focus) buttons[selected].focus({ preventScroll: true })
    }
    select(Math.min(7, pages.length - 1))
    fan.onpointermove = (e) => {
      if (e.pointerType === 'touch') return
      const box = fan.getBoundingClientRect()
      const n = Math.round(
        (Math.asin(
          clamp(
            (e.clientX - box.x - box.width / 2) /
              (box.width * Number(getComputedStyle(fan).getPropertyValue('--span'))),
            -1,
            1,
          ),
        ) /
          2.4) *
          pages.length +
          (pages.length - 1) / 2,
      )
      select(clamp(n, 0, pages.length - 1))
    }
    for (let i = 0; i < buttons.length; i++) {
      buttons[i].onclick = () => select(i)
      const tab = buttons[i]
      if (!reduceMotion.matches)
        tab.animate(
          [
            { translate: '0 85px', opacity: 0, rotate: '-52deg' },
            { translate: '0 0', opacity: 1, rotate: '0deg' },
          ],
          { duration: 260, delay: i * 8, easing: 'cubic-bezier(.16,1,.3,1)', fill: 'backwards' },
        )
    }
    fan.onkeydown = (e) => {
      if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return
      e.preventDefault()
      select(selected + (e.key === 'ArrowLeft' ? -1 : 1), true)
    }
    all('.tab-caption button').forEach((btn, i) => (btn.onclick = () => select(selected + (i ? 1 : -1))))
    const stack = $('stackTabs')
    stack.onclick = async () => {
      stack.disabled = true
      if (!reduceMotion.matches) {
        fan.style.pointerEvents = 'none'
        const animations = buttons.map((btn, i) =>
          btn.animate(
            [
              {
                transform: getComputedStyle(btn).transform,
                left: getComputedStyle(btn).left,
                top: getComputedStyle(btn).top,
              },
              {
                transform: 'translate(-50%, 24px) rotate(0deg) scale(.5)',
                left: '50%',
                top: '25%',
                offset: 0.66,
              },
              {
                transform: 'translate(-50%, 105px) rotate(90deg) scale(.1)',
                left: '50%',
                top: '25%',
                opacity: 0,
              },
            ],
            { duration: 370, delay: (i % 5) * 18, easing: 'cubic-bezier(.67,0,.28,1)', fill: 'forwards' },
          ),
        )
        await Promise.allSettled(animations.map((a) => a.finished))
      }
      if (!stack.isConnected) return
      const card = save(
        pages.map((t, i) => ({ ...t, id: i })),
        $('tabsDest').value,
        previous,
      )
      card.focus({ preventScroll: true })
      if (!reduceMotion.matches)
        all('.tab-icon', card).forEach((t, i) =>
          t.animate([{ transform: 'translateY(-25px) scale(0) rotate(80deg)' }, { transform: 'none' }], {
            duration: 280,
            delay: 7 * i,
            easing: 'cubic-bezier(.12,.72,.14,1.3)',
            fill: 'backwards',
          }),
        )
    }
  }
  function back(restore = true) {
    if (!active) return false
    const o = active
    active = handleKeys = refresh = null
    dragged = []
    workspace.hidden = true
    workspace.replaceChildren()
    frame.classList.remove('viewing-tabs')
    leave(o, restore)
    return true
  }
  function move(list, channel) {
    if (!active || !list.length || !channels().includes(channel)) return
    extract(active, list, channel)
    refresh()
  }
  on(frame, 'dragover', (e) => {
    if (!dragged.length) return
    const target = e.target.closest('[data-channel]')
    markDrop(target)
    e.preventDefault()
    e.stopPropagation()
    e.dataTransfer.dropEffect = target ? 'move' : 'none'
  })
  on(frame, 'drop', (e) => {
    if (!dragged.length) return
    const target = e.target.closest('[data-channel]')
    e.preventDefault()
    e.stopPropagation()
    markDrop()
    if (target) move(dragged, channels()[+target.dataset.channel])
    dragged = []
  })
  on(document, 'dragend', () => {
    dragged = []
  })
  function inspect(o) {
    if (!o?.tabs) return
    let tabs = o.tabs
    const cats = ['all', 'kept', ...new Set(tabs.map((t) => t.cat))]
    const selected = new Set()
    let filter = 'all',
      start = null,
      filtered = []
    enter(o)
    active = o
    frame.classList.add('viewing-tabs')
    workspace.hidden = false
    workspace.innerHTML = `
      <header class="tabs-top">
        <button id="tabsSidebar" aria-label="Toggle sidebar" aria-controls="app-side" aria-expanded="${$('toggle-sb-btn').getAttribute('aria-expanded')}" class="mini-act">${icon('PanelLeft')}</button>
        <button id="tabBack" aria-label="Back" class="mini-act">${icon('ArrowLeft')}</button>
        <h2>Research Window</h2><small>${tabs.length}</small>
        <button id="restoreTabs">${icon('ExternalLink')} <span>Restore window</span></button>
      </header>
      <div class="tab-filters">
        <label class="filter-tabs">${icon('Search')}<input id="tabQuery" type="search" autocomplete="off" placeholder="Filter tabs…" aria-label="Filter tabs"></label>
        <button id="tabAll">Select all</button>
        <button class="mini-act" id="tabLayout" aria-label="Grid" aria-pressed="false">${icon('LayoutGrid')}</button>
      </div>
      <div id="tabCats">${cats.map((id) => `<button data-cat="${id}">${id}</button>`).join('')}</div>
      <div id="tabRows"></div>
      <div id="tabActions" hidden>
        <button id="tabClear" class="mini-act" aria-label="Clear selection">${icon('X')}</button>
        <span id="tabSelected"></span>
        <select id="tabChannel" aria-label="Move tabs to channel">${options(o.channel)}</select>
        <button id="tabExtract">Extract</button>
      </div>`
    const q = $('tabQuery'),
      rows = $('tabRows'),
      allButton = $('tabAll'),
      restore = $('restoreTabs')
    function reflect() {
      const count = selected.size
      $('tabActions').hidden = !count
      $('tabSelected').textContent = count + ' selected'
      restore.querySelector('span').textContent = count ? 'Restore ' + count : 'Restore window'
      restore.disabled = !tabs.length
      allButton.disabled = !filtered.length
      allButton.textContent =
        filtered.length && filtered.every((t) => selected.has(t)) ? 'Deselect all' : 'Select all'
      all('[data-tab-pick]', rows).forEach((b, i) => {
        const checked = selected.has(filtered[i])
        b.setAttribute('aria-pressed', checked)
        b.innerHTML = icon(checked ? 'CheckSquare' : 'Square')
        b.closest('.tab-row').classList.toggle('chosen', checked)
      })
    }
    refresh = () => {
      tabs = o.tabs
      workspace.querySelector('header small').textContent = tabs.length
      for (const t of selected) if (!tabs.includes(t)) selected.delete(t)
      if (!tabs.includes(start)) start = null
      populate(false)
    }
    function populate(reset = true) {
      const terms = q.value.trim().toLowerCase().split(/\s+/)
      for (const btn of all('#tabCats button')) {
        const id = btn.dataset.cat
        btn.setAttribute('aria-pressed', filter === id)
        if (id === 'kept') btn.textContent = 'Kept ' + tabs.filter((t) => t.kept).length
        if (id === 'all') btn.textContent = 'All ' + tabs.length
      }
      filtered = tabs.filter(
        (t) =>
          (filter === 'all' || (filter === 'kept' ? t.kept : t.cat === filter)) &&
          terms.every((word) => (t.title + ' ' + t.host).toLowerCase().includes(word)),
      )
      rows.innerHTML =
        filtered
          .map(
            (t, i) => `<div class="tab-row" data-row="${i}" draggable="true">
        <button class="mini-act" data-tab-pick aria-label="Select ${safe(t.title)}"></button>
        <a target="_blank" rel="noreferrer" class="pick" draggable="false" href="https://${safe(t.host)}/" aria-label="Open ${safe(t.title)}">
          ${mark(t)}<span class="picked-text"><span>${safe(t.title)}</span><small>${safe(t.host)}</small></span>
        </a>
        <button class="mini-act" data-keep="${t.id}" aria-label="Keep ${safe(t.host)}" aria-pressed="${t.kept}">${icon('Star')}</button></div>`,
          )
          .join('') || '<div class="blank">No tabs</div>'
      if (reset) rows.scrollTop = 0
      reflect()
    }
    function clear() {
      selected.clear()
      start = null
      reflect()
    }
    function toggleAll() {
      const remove = filtered.every((t) => selected.has(t))
      for (const t of filtered)
        if (remove) selected.delete(t)
        else selected.add(t)
      start = null
      reflect()
    }
    $('tabBack').onclick = () => back()
    $('tabClear').onclick = clear
    $('tabsSidebar').onclick = toggleSide
    $('tabExtract').onclick = () =>
      move(
        tabs.filter((t) => selected.has(t)),
        $('tabChannel').value,
      )
    $('tabLayout').onclick = (e) => {
      const grid = rows.classList.toggle('tab-grid')
      e.currentTarget.innerHTML = icon(grid ? 'List' : 'LayoutGrid')
      e.currentTarget.setAttribute('aria-label', grid ? 'List' : 'Grid')
      e.currentTarget.setAttribute('aria-pressed', grid)
      rows.scrollTop = 0
    }
    allButton.onclick = toggleAll
    q.oninput = () => populate()
    $('tabCats').onclick = (e) => {
      if (!e.target.dataset.cat) return
      filter = e.target.dataset.cat
      populate()
    }
    rows.onclick = (e) => {
      const row = e.target.closest('[data-row]')
      if (!row) return
      const i = +row.dataset.row,
        t = filtered[i]
      if (e.target.closest('[data-keep]')) {
        t.kept = !t.kept
        populate(false)
        const choices = all('[data-keep]', rows)
        ;(choices[Math.min(i, choices.length - 1)] || q).focus({ preventScroll: true })
      } else if (e.target.closest('[data-tab-pick]') || e.metaKey || e.ctrlKey || e.shiftKey) {
        e.preventDefault()
        const anchor = filtered.indexOf(start)
        if (e.shiftKey && anchor !== -1) {
          for (const tab of filtered.slice(Math.min(i, anchor), Math.max(i, anchor) + 1)) selected.add(tab)
        } else if (selected.has(t)) selected.delete(t)
        else selected.add(t)
        if (!e.shiftKey || anchor < 0) start = t
        reflect()
      }
    }
    rows.ondragstart = (e) => {
      const row = e.target.closest('[data-row]')
      if (!row || !e.dataTransfer) return
      const t = filtered[+row.dataset.row]
      dragged = selected.has(t) ? tabs.filter((tab) => selected.has(tab)) : [t]
      e.dataTransfer.effectAllowed = 'copyMove'
      e.dataTransfer.setData('text/uri-list', dragged.map((t) => 'https://' + t.host + '/').join('\r\n'))
      e.dataTransfer.setData(
        'text/plain',
        dragged.map((t) => t.title + ' https://' + t.host + '/').join('\n'),
      )
    }
    restore.onclick = () =>
      fan(selected.size ? tabs.filter((t) => selected.has(t)) : tabs, selected.size ? undefined : o)
    handleKeys = (e) => {
      if (e.key === 'Escape') {
        if (q.value) {
          q.value = ''
          populate()
        } else if (selected.size) clear()
        else back()
      } else if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'a' && e.target !== q) toggleAll()
      else if ((e.metaKey || e.ctrlKey) && e.key === '\\') toggleSide()
      else if (e.key === '/' && e.target !== q) q.focus()
      else return true
      e.preventDefault()
      return true
    }

    populate()
    ;(matchMedia('(pointer:coarse)').matches ? workspace : q).focus({ preventScroll: true })
  }

  return {
    open: () => fan(),
    keydown: (e) => handleKeys?.(e),
    refresh: () => refresh?.(),
    get active() {
      return active
    },
    inspect,
    back,
    card: (o) =>
      '<button class="tab-bundle" data-act="inspectTabs" aria-label="Tab Dump, ' +
      o.tabs.length +
      ' saved tabs">' +
      o.tabs.map(mark).join('') +
      icon('ChevronRight') +
      '</button>',
    reset: () => back(false),
  }
}
