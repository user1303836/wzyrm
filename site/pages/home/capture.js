function captureDraft({ symbols, composer, destination, on, send, focus, uploadType, changed }) {
  const staged = $('staged'),
    submit = $('composer-form').querySelector('[type=submit]'),
    input = $('composer-file')
  const drafts = new Map()
  let key = 'general',
    moving = -1
  const fresh = () => ({ body: '', files: [], split: false })
  let draft = fresh()
  function restore() {
    composer.value = draft.body
    destination.value = key
    destination.innerHTML = symbols.icon(key, 13) + '<span>' + safe(key) + '</span>'
    destination.title = 'Change destination (' + key + ')'
    destination.setAttribute('aria-label', 'Destination ' + key)
    draw()
  }
  function update() {
    composer.style.height = 'auto'
    composer.style.height = Math.min(115, composer.scrollHeight) + 'px'
    draft.body = composer.value
    submit.disabled = !draft.body.trim() && !draft.files.length
    $('memoHold').hidden = !submit.disabled
    if (!submit.disabled) drafts.set(key, draft)
    else drafts.delete(key)
    if (drafts.size) changed()
  }
  function draw() {
    const { files } = draft
    if (files.length < 2) draft.split = false
    staged.hidden = !files.length
    staged.innerHTML =
      (files.length > 1
        ? `<div role="group" aria-label="Save attachments as" class="staged-mode">
          <button data-split="0" aria-pressed="${!draft.split}">One post</button>
          <button data-split="1" aria-pressed="${draft.split}">Split (${files.length} posts)</button></div>`
        : '') +
      `<div class="staged-list" aria-label="Staged files">${files
        .map(({ file, src }, i) => {
          const kind = uploadType(file)
          let preview = icon(kind === 'audio' ? 'AudioLines' : 'File')
          if (kind === 'image') preview = `<img draggable="false" alt="${safe(file.name)}" src="${src}">`
          else if (kind === 'video')
            preview = `<video aria-hidden="true" muted playsinline preload="metadata" src="${src}#t=0.01"></video>${icon('Play')}`
          return `<div tabindex="0" draggable="true" data-draft="${i}" aria-label="${safe(file.name)}, ${i + 1} of ${files.length}" title="${safe(file.name)} (${sizeOf(file.size)})" aria-keyshortcuts="Alt+ArrowLeft Alt+ArrowRight">
              ${preview}<span>${safe(file.name)}</span><button data-eject="${i}" aria-label="Remove ${safe(file.name)}">${icon('X')}</button></div>`
        })
        .join('')}</div>`
    update()
  }
  function select(channel) {
    key = channel
    draft = drafts.get(channel) || fresh()
    restore()
  }
  function append(list) {
    focus()
    for (const file of list)
      draft.files.push({ file, src: ['image', 'video'].includes(uploadType(file)) ? own(file) : '' })
    draw()
    staged.querySelector('.staged-list')?.scrollTo({ left: staged.scrollWidth + draft.files.length * 120 })
  }
  function release(f) {
    if (f.src) retire(f.src)
  }
  function clear(channel = 'general') {
    for (const d of drafts.values()) d.files.forEach(release)
    drafts.clear()
    select(channel)
  }
  function post() {
    if (!composer.value.trim() && !draft.files.length) return
    const { files, split } = draft,
      value = composer.value.trim()
    const destination = key
    drafts.delete(key)
    draft = fresh()
    restore()
    files.forEach(release)
    send(
      files.map((x) => x.file),
      value,
      split,
      destination,
    )
    focus()
  }
  function move(i, j) {
    if (i < 0 || j < 0 || j >= draft.files.length || i === j) return
    draft.files.splice(j, 0, draft.files.splice(i, 1)[0])
    draw()
    staged.querySelector('[data-draft="' + j + '"]')?.focus()
  }
  on(staged, 'click', (e) => {
    const d = e.target.closest('button')?.dataset
    if (!d) return
    if (d.eject != null) release(draft.files.splice(+d.eject, 1)[0])
    else if (d.split != null) draft.split = d.split === '1'
    else return
    draw()
    focus()
  })
  on(staged, 'keydown', (e) => {
    if (!e.altKey || !['ArrowLeft', 'ArrowRight'].includes(e.key)) return
    const i = e.target.closest('[data-draft]')?.dataset.draft
    if (i == null) return
    e.preventDefault()
    e.stopPropagation()
    move(+i, +i + (e.key === 'ArrowLeft' ? -1 : 1))
  })
  on(staged, 'dragstart', (e) => {
    const row = e.target.closest('[data-draft]')
    if (!row) return
    moving = +row.dataset.draft
    e.dataTransfer.setData('application/x-wzyrm-draft', String(moving))
    e.dataTransfer.effectAllowed = 'move'
  })
  on(staged, 'dragover', (e) => {
    if (moving >= 0) {
      e.preventDefault()
      e.dataTransfer.dropEffect = 'move'
    }
  })
  on(staged, 'drop', (e) => {
    if (moving < 0) return
    e.preventDefault()
    const j = e.target.closest('[data-draft]')?.dataset.draft
    if (j != null) move(moving, Number(j))
    moving = -1
  })
  on(document, 'dragend', () => {
    moving = -1
  })
  on(composer, 'input', update)
  on(composer, 'keydown', (e) => {
    if (e.key !== 'Enter' || e.shiftKey || e.isComposing) return
    e.preventDefault()
    e.stopPropagation()
    post()
  })
  on(destination, 'change', () => {
    const target = destination.value
    if (!submit.disabled) {
      drafts.delete(key)
      const prior = drafts.get(target)
      drafts.set(
        target,
        prior
          ? {
              body: [prior.body, draft.body].filter(Boolean).join('\n'),
              files: prior.files.concat(draft.files),
              split: prior.split,
            }
          : draft,
      )
    }
    select(target)
    focus()
  })
  on(input, 'change', () => {
    append(Array.from(input.files))
    input.value = ''
  })
  on($('composer-form'), 'submit', (e) => {
    e.preventDefault()
    post()
  })
  function memo(file, target, preserve) {
    if (target !== key) {
      const origin = drafts.get(target) || fresh()
      origin.files.push({ file })
      drafts.set(target, origin)
      changed()
      return
    }
    const immediate = submit.disabled && !preserve
    draft.files.push({ file })
    draw()
    if (immediate) post()
    else if (!preserve) focus()
  }
  return {
    append,
    clear,
    select,
    update,
    memo,
    get channel() {
      return key
    },
    get empty() {
      return submit.disabled
    },
  }
}
