function captureTools({ symbols, on, frame, popup, closePopup, pop, destination, capture, say, channels }) {
  const plus = $('plus-btn'),
    input = $('composer-file'),
    form = $('composer-form'),
    hold = $('memoHold'),
    bar = $('memoBar')
  const phone = matchMedia('(pointer:coarse)')
  let matches = [],
    index = 0,
    recording
  function anchored(kind, button, html, role, label) {
    pop(kind, button, html, role)
    popup.setAttribute('aria-label', label)
    let x = 0,
      y = 0
    for (let el = button; el && el !== frame; el = el.offsetParent) {
      x += el.offsetLeft
      y += el.offsetTop
    }
    if (button === destination) x += button.offsetWidth - popup.offsetWidth
    popup.style.left = Math.max(6, Math.min(x, frame.clientWidth - popup.offsetWidth - 6)) + 'px'
    popup.style.right = 'auto'
    popup.style.top = 'auto'
    popup.style.bottom =
      Math.max(8, Math.min(frame.clientHeight - y + 10, frame.clientHeight - popup.offsetHeight - 6)) + 'px'
  }
  function choose(name) {
    if (!name) return
    closePopup()
    destination.value = name
    destination.dispatchEvent(new Event('change'))
  }
  function highlight(i) {
    index = matches.length ? (i + matches.length) % matches.length : 0
    const input = $('destQuery')
    input.removeAttribute('aria-activedescendant')
    for (const [n, row] of all('[data-dest]', popup).entries()) {
      row.setAttribute('aria-selected', String(n === index))
      if (n !== index) continue
      input.setAttribute('aria-activedescendant', row.id)
      row.scrollIntoView({ block: 'nearest' })
    }
  }
  function filterDest(initial = false) {
    const text = $('destQuery').value.trim().replace(/^#/, '').toLowerCase()
    const score = (name) => (name.toLowerCase() === text ? 0 : name.toLowerCase().startsWith(text) ? 1 : 2)
    matches = channels()
      .filter((s) => s.toLowerCase().includes(text))
      .sort((a, b) => score(a) - score(b))
    $('destOptions').innerHTML =
      matches
        .map(
          (s, i) =>
            `<button role="option" id="dest-${i}" data-dest="${i}" tabindex="-1">${symbols.icon(s)}<span>${safe(s)}</span>${s === capture.channel ? icon('Check') : ''}</button>`,
        )
        .join('') || '<p>No channels</p>'
    highlight(initial ? Math.max(0, matches.indexOf(capture.channel)) : 0)
  }
  function destinations() {
    if (popup.dataset.kind === 'destination') return closePopup(true)
    anchored(
      'destination',
      destination,
      `<label>${icon('Search')}<input type="text" aria-label="Find a channel" placeholder="Find a channel…" role="combobox" id="destQuery" aria-autocomplete="list" aria-expanded="true" aria-controls="destOptions" autocomplete="off"></label>
    <div role="listbox" id="destOptions" aria-label="Channels"></div>`,
      'group',
      'Destination',
    )
    filterDest(true)
    $('destQuery').focus({ preventScroll: true })
  }
  function menu(last = false) {
    if (popup.dataset.kind === 'attachments') return closePopup(true)
    if (phone.matches) {
      pop(
        'attachments',
        plus,
        `<header>Add attachments<button aria-label="Close attachments" data-close-attach>${icon('X')}</button></header><div class="file-choices">${attachmentChoices.map(({ label, icon: ic }, i) => `<button data-choose="${i}">${icon({ image: 'Image', video: 'Video', music: 'Music', 'file-text': 'FileText', 'folder-open': 'FolderOpen' }[ic])}${label}</button>`).join('')}</div>`,
        'dialog',
      )
      popup.setAttribute('aria-label', 'Add attachments')
      return
    }
    const supported = !!(navigator.mediaDevices?.getUserMedia && window.MediaRecorder && window.AudioContext)
    anchored(
      'attachments',
      plus,
      `<button data-choose="all" role="menuitem">${icon('Upload')}Upload a File</button><button data-record role="menuitem" ${supported ? '' : 'disabled'}>${icon('Mic')}${supported ? 'Record Voice Memo' : 'Recorder unavailable'}</button>`,
      'menu',
      'Attachments',
    )
    if (last) all('button:enabled', popup).at(-1)?.focus({ preventScroll: true })
  }
  function sync() {
    plus.setAttribute('aria-haspopup', phone.matches ? 'dialog' : 'menu')
    frame.classList.toggle(
      'has-mic',
      !!(
        phone.matches &&
        navigator.mediaDevices?.getUserMedia &&
        window.MediaRecorder &&
        window.AudioContext
      ),
    )
  }
  sync()
  on(phone, 'change', sync)
  on(plus, 'click', () => menu())
  on(plus, 'keydown', (e) => {
    if (phone.matches || !['ArrowDown', 'ArrowUp'].includes(e.key)) return
    e.preventDefault()
    e.stopPropagation()
    menu(e.key === 'ArrowUp')
  })
  on(destination, 'click', destinations)
  on(popup, 'input', (e) => {
    if (e.target.id === 'destQuery') filterDest()
  })
  on(popup, 'click', (e) => {
    const btn = e.target.closest('button')
    if (!btn) return
    const d = btn.dataset
    if (d.dest != null) choose(matches[+d.dest])
    else if (d.choose != null) {
      closePopup(true)
      input.accept = attachmentChoices[+d.choose]?.accept || ''
      input.click()
    } else if (d.closeAttach != null) closePopup(true)
    else if (d.record != null) {
      closePopup(true)
      begin()
    }
  })
  function keydown(e) {
    const kind = popup.dataset.kind
    if (kind === 'destination') {
      if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
        e.preventDefault()
        highlight(index + (e.key === 'ArrowUp' ? -1 : 1))
      } else if (e.key === 'Enter') {
        e.preventDefault()
        choose(matches[index])
      } else if (e.key === 'Tab') closePopup(true)
      else if (e.key === 'Escape') return false
      return true
    }
    if (kind === 'attachments') {
      if (e.key === 'Tab') {
        closePopup(true)
        return true
      }
      if (['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) {
        e.preventDefault()
        const options = all('button:enabled', popup)
        const i = options.indexOf(document.activeElement)
        options[
          e.key === 'Home'
            ? 0
            : e.key === 'End'
              ? options.length - 1
              : (i + options.length + (e.key === 'ArrowDown' ? 1 : -1)) % options.length
        ].focus()
        return true
      }
    }
    if (recording && e.key === 'Escape' && popup.hidden) {
      e.preventDefault()
      discard()
      plus.focus({ preventScroll: true })
      return true
    }
    return false
  }
  function discard() {
    const r = recording
    if (!r) return
    recording = null
    clearInterval(r.timer)
    r.controller.abort()
    form.hidden = false
    bar.hidden = true
    bar.replaceChildren()
  }
  function preserve() {
    if (!recording) return
    if (recording.session) recording.session.preserve()
    else discard()
  }
  function meter(r) {
    if (recording !== r || r.paused) return
    r.wave.push(r.session.level())
    $('memoTime').textContent = fmt(r.session.elapsed() / 1000)
    const canvas = $('memoMeter')
    const ctx = canvas.getContext('2d')
    canvas.width = Math.max(10, canvas.clientWidth * 2)
    ctx.fillStyle = getComputedStyle(canvas).color
    for (let i = 0; i < canvas.width / 6; i++) {
      const h = Math.max(3, r.wave.fromRight(i) * canvas.height)
      ctx.fillRect(canvas.width - 6 * i - 4, (canvas.height - h) / 2, 4, h)
    }
  }
  async function begin(gesture) {
    if (recording) return
    const r = (recording = {
      controller: new AbortController(),
      channel: capture.channel,
      gesture,
      wave: new WaveHistory(400),
    })
    const attach = !capture.empty
    form.hidden = true
    bar.hidden = false
    bar.innerHTML = `${icon('Mic')}<time id="memoTime">0:00</time><canvas id="memoMeter" height="48"></canvas>
      ${gesture ? '<span id="slideCancel">Slide to cancel</span>' : `<button id="pauseMemo" hidden aria-label="Pause recording">${icon('Pause')}</button><button id="discardMemo" aria-label="Discard recording">${icon('Trash2')}</button><button class="comp-save" id="sendMemo" disabled>${attach ? 'Attach' : 'Send'}</button>`}`
    if (!gesture) $('discardMemo').focus({ preventScroll: true })
    const session = await recordVoiceMemo(
      r.controller.signal,
      (file, keep) => {
        if (recording !== r) return
        discard()
        capture.memo(file, r.channel, keep)
      },
      (message) => {
        if (recording === r) {
          discard()
          say(message)
        }
      },
    )
    if (recording !== r || !session) return
    r.session = session
    if (!gesture) {
      $('sendMemo').disabled = false
      $('pauseMemo').hidden = !session.togglePause
    }
    r.timer = setInterval(() => meter(r), 60)
  }
  on(bar, 'click', (e) => {
    const id = e.target.closest('button')?.id
    if (id === 'discardMemo') {
      discard()
      plus.focus({ preventScroll: true })
    }
    if (id === 'sendMemo') {
      e.target.disabled = true
      recording.session.send()
    }
    if (id === 'pauseMemo') {
      const r = recording
      r.paused = r.session.togglePause()
      $('pauseMemo').innerHTML = icon(r.paused ? 'Play' : 'Pause')
      $('pauseMemo').setAttribute('aria-label', r.paused ? 'Resume recording' : 'Pause recording')
    }
  })
  on(hold, 'click', (e) => {
    if (e.detail === 0) begin()
  })
  on(hold, 'pointerdown', (e) => {
    if (!e.isPrimary || e.button !== 0) return
    e.preventDefault()
    bar.parentElement.setPointerCapture(e.pointerId)
    begin({ id: e.pointerId, ...slideToCancel(e.clientX, form.clientWidth) })
  })
  on(bar.parentElement, 'pointermove', (e) => {
    const g = recording?.gesture
    if (g?.id === e.pointerId)
      $('slideCancel').textContent = g.progress(e.clientX) === 1 ? 'Release to cancel' : 'Slide to cancel'
  })
  on(bar.parentElement, 'pointerup', (e) => {
    const g = recording?.gesture,
      session = recording?.session
    if (g?.id !== e.pointerId) return
    if (!session || g.release(e.clientX, session.elapsed()) !== 'send') discard()
    else {
      recording.gesture = null
      session.send()
    }
  })
  on(bar.parentElement, 'lostpointercapture', (e) => {
    if (recording?.gesture?.id === e.pointerId) discard()
  })
  on(window, 'pagehide', discard)
  return { keydown, preserve, discard }
}
