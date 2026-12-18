function workspaceSelection({
  frame,
  feed,
  on,
  picked,
  files,
  posts,
  entryFor,
  lookup,
  button,
  say,
  jump,
  rerender,
  openFile,
  copyText,
  change,
  layout,
}) {
  const dock = $('shelfDock'),
    bar = $('selectionBar')
  let anchorFile = null,
    opened = false,
    collapsed = false,
    kept = new Set()
  const entries = () => [
    ...posts()
      .filter((o) => o.shelf)
      .map((o) => ({ o })),
    ...[...kept].filter((f) => entryFor(f)).map((f) => ({ o: entryFor(f), f })),
  ]
  function check(f) {
    return `<button type="button" aria-label="Select ${safe(f.name)}" data-pick-file aria-pressed="${picked.has(f)}">${icon('Check')}</button>`
  }
  function refresh() {
    for (const f of picked) if (!entryFor(f)) picked.delete(f)
    for (const f of kept) if (!entryFor(f)) kept.delete(f)
    frame.classList.toggle('choosing', !!picked.size)
    for (const btn of all('[data-pick-file]', frame)) {
      const o = lookup(btn.closest('[data-id]')?.dataset.id)
      const f = o?.files[+btn.closest('[data-file]')?.dataset.file]
      const selected = picked.has(f)
      btn.setAttribute('aria-pressed', String(selected))
      btn.parentElement.classList.toggle('chosen', selected)
    }
    const n = picked.size
    bar.hidden = !n
    bar.innerHTML = n
      ? `<span class="select-count" draggable="true">${n} selected</span>
      ${button('keepSelection', 'Archive', 'Keep on Shelf')}
      ${button('tagSelection', 'Tag', 'Tag selected files')}
      ${button('copySelection', 'Copy', 'Copy selected files')}
      ${button('downloadSelection', 'Download', 'Download selected files')}
      ${button('clearSelection', 'X', 'Clear selection')}`
      : ''
    const allBtn = feed.querySelector('[data-library=all]')
    if (allBtn) {
      const set = files()
      const full = set.length && set.every((f) => picked.has(f))
      allBtn.innerHTML = icon(full ? 'CheckSquare' : 'Square')
      allBtn.setAttribute('aria-pressed', String(!!full))
    }
    renderShelf()
  }
  let extending
  function extend(files, anchor, current) {
    if (!extending || !picked.size) extending = { start: anchor, base: [...picked] }
    const a = files.indexOf(extending.start),
      b = files.indexOf(current)
    if (a < 0 || b < 0) return
    picked.clear()
    for (const f of extending.base) picked.add(f)
    for (const f of files.slice(Math.min(a, b), Math.max(a, b) + 1)) picked.add(f)
    refresh()
  }
  function endRange() {
    extending = null
  }
  function toggle(o, f, range) {
    endRange()
    const list = layout() === 'stream' ? o.files : files()
    if (range && list.includes(anchorFile) && list.includes(f)) {
      const a = list.indexOf(f),
        b = list.indexOf(anchorFile)
      for (const member of list.slice(Math.min(a, b), Math.max(a, b) + 1)) picked.add(member)
    } else {
      if (picked.has(f)) picked.delete(f)
      else picked.add(f)
      anchorFile = f
    }
    refresh()
  }
  function toggleAll(set) {
    endRange()
    const full = set.every((f) => picked.has(f))
    for (const f of set)
      if (full) picked.delete(f)
      else picked.add(f)
    refresh()
  }
  function clear() {
    endRange()
    if (!picked.size) return false
    picked.clear()
    anchorFile = null
    refresh()
    return true
  }
  function keep(list = [...picked]) {
    if (!list.length) return
    for (const f of list) kept.add(f)
    opened = true
    collapsed = false
    picked.clear()
    anchorFile = null
    endRange()
    refresh()
    change()
  }
  function keepPost(o) {
    if (!o) return
    o.shelf = true
    opened = true
    collapsed = false
    rerender()
    change()
  }
  async function imagePng(f) {
    const img = new Image()
    img.src = f.src
    await img.decode()
    const canvas = document.createElement('canvas')
    canvas.width = img.naturalWidth
    canvas.height = img.naturalHeight
    canvas.getContext('2d').drawImage(img, 0, 0)
    return new Promise((resolve, reject) =>
      canvas.toBlob((b) => (b ? resolve(b) : reject(new Error('Image unavailable'))), 'image/png'),
    )
  }
  async function copyFiles(list) {
    if (!list.length) return
    if (list.length === 1 && list[0].type === 'image' && window.ClipboardItem && navigator.clipboard?.write) {
      try {
        await navigator.clipboard.write([new ClipboardItem({ 'image/png': imagePng(list[0]) })])
        say('Image copied')
        return
      } catch {}
    }
    copyText(list.map((f) => f.src).join('\n'), list.length === 1 ? 'File link copied' : 'File links copied')
  }
  function copyShelf() {
    const list = entries()
    if (list.every(({ o, f }) => f || !o.text))
      return copyFiles(list.flatMap(({ f, o }) => (f ? [f] : o.files)))
    copyText(
      list.map(({ o, f }) => f?.src || o.text || o.files.map((file) => file.src).join('\n')).join('\n'),
    )
  }
  function download(list) {
    for (const f of list) {
      const a = document.createElement('a')
      a.download = f.name
      a.href = f.src
      a.click()
    }
  }
  function tagSelection() {
    const input = document.createElement('input')
    input.placeholder = 'Tag'
    input.setAttribute('aria-label', 'Tag selected files')
    bar.replaceChildren(input)
    input.onkeydown = (e) => {
      if (e.isComposing) return
      if (e.key === 'Enter') {
        e.preventDefault()
        const tags = input.value
          .trim()
          .split(/[ ,]+/)
          .map((t) => t.replace(/^#+/, ''))
          .filter(Boolean)
        if (!tags.length) return
        for (const f of picked) f.tags = [...new Set([...(f.tags || []), ...tags])]
        change()
        rerender()
        safeFocusFeed()
      } else if (e.key === 'Escape') {
        e.preventDefault()
        refresh()
        safeFocusFeed()
      }
      e.stopPropagation()
    }
    input.focus()
  }
  function safeFocusFeed() {
    feed.focus({ preventScroll: true })
  }
  function renderShelf() {
    const list = entries()
    $('shelfSize').textContent = list.length
    dock.hidden = !opened
    for (const btn of all('[data-act=shelf],.app-rail [data-rail=shelf]', frame))
      btn.setAttribute('aria-pressed', String(opened))
    if (!opened) {
      dock.replaceChildren()
      return
    }
    const old = dock.querySelector('.shelf-items')?.scrollLeft || 0
    dock.innerHTML = `<div class="shelf-title">
      <button class="shelf-title-button" data-act="foldShelf" aria-pressed="${!collapsed}">${icon('Layers')}Shelf <small>${list.length}</small>${icon(collapsed ? 'ChevronUp' : 'ChevronDown')}</button>
      ${list.length ? button('copyShelf', 'Copy', 'Copy shelf') + button('emptyShelf', 'Trash2', 'Clear shelf') : ''}
      ${button('shelf', 'X', 'Close shelf')}</div>
      ${
        collapsed
          ? ''
          : `<div class="shelf-items">${
              list
                .map(({ o, f }, i) => {
                  const file = f || o.files[0],
                    label = f?.name || o.text || file?.name || 'Item'
                  return `<div class="shelf-entry" data-id="${o.id}" ${file ? `data-file="${o.files.indexOf(file)}" draggable="true"` : ''}>
          <button data-shelf-entry="${i}" title="${safe(label)}">${file?.type === 'image' || file?.preview ? `<img draggable="false" alt="" src="${file.preview || file.src}">` : icon(file?.type === 'audio' ? 'AudioLines' : file ? 'File' : 'StickyNote')}<span>${safe(label)}</span></button>
          <button data-shelf-remove="${i}" aria-label="Remove from shelf">${icon('X')}</button>
        </div>`
                })
                .join('') || '<span class="shelf-empty">Shelf is empty</span>'
            }</div>`
      }`
    const row = dock.querySelector('.shelf-items')
    if (row) row.scrollLeft = old
  }
  function shelf() {
    opened = !opened
    collapsed = false
    renderShelf()
  }
  function remove({ f, o }) {
    if (f) kept.delete(f)
    else o.shelf = false
  }
  on(dock, 'click', (e) => {
    const btn = e.target.closest('button')
    if (!btn) return
    if (btn.dataset.shelfEntry != null) {
      const { o, f } = entries()[+btn.dataset.shelfEntry]
      if (f) openFile(o, f)
      else jump(o)
    } else if (btn.dataset.shelfRemove != null) {
      e.stopPropagation()
      remove(entries()[+btn.dataset.shelfRemove])
      change()
      rerender()
    }
  })
  const actions = {
    shelf,
    clearSelection: clear,
    keepSelection: () => keep(),
    tagSelection,
    copySelection: () => copyFiles([...picked]),
    downloadSelection: () => download([...picked]),
    foldShelf: () => {
      collapsed = !collapsed
      renderShelf()
    },
    emptyShelf: () => {
      for (const e of entries()) remove(e)
      change()
      rerender()
    },
    copyShelf,
  }
  return {
    actions,
    isKept: (file) => kept.has(file),
    extend,
    endRange,
    copyFiles,
    refresh,
    toggle,
    toggleAll,
    clear,
    keep,
    keepPost,
    check,
    renderShelf,
    get open() {
      return opened
    },
    setOpen(value) {
      opened = value
      collapsed = false
      renderShelf()
    },
    reset() {
      anchorFile = null
      endRange()
      opened = collapsed = false
      kept.clear()
      picked.clear()
    },
  }
}
