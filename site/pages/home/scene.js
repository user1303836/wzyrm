stage = (() => {
  const shell = $('case'),
    mount = $('mount'),
    display = $('stage')
  const front = $('front'),
    rear = $('rear'),
    inside = $('inside'),
    copy = $('copy'),
    axis = $('axis')
  const bg = $('void'),
    grip = $('orbits')
  const targets = all('[data-z]')
  const events = new AbortController()
  const on = (el, type, fn, opts) => el.addEventListener(type, fn, { ...opts, signal: events.signal })
  const mobile = matchMedia('(max-width:800px)')
  const home = () =>
    mobile.matches ? { rx: -3, ry: 10, rz: -1.6, x: 0, y: 0 } : { rx: -8, ry: 25, rz: -2.8, x: 0, y: 0 }
  const rest = () => ({ rx: -6, ry: 9, rz: 2, x: 0, y: 0, scale: 1 })
  const panel = home(),
    bug = rest(),
    current = { ...panel },
    view = { ...bug }
  const edges = [],
    pieces = 8
  let anim = 0,
    last = 0,
    drag = null,
    reversed = false,
    opened = false,
    amount = 0,
    rect,
    hold = false,
    holding = false
  let pendingAction
  let tether = null
  let activeItem = null,
    resetting = false,
    original = 0
  const fingers = new Map()
  function newEdge(n) {
    const e = document.createElement('div')
    e.className = n < 4 ? 'wall' : 'edgepiece'
    e.setAttribute('aria-hidden', 'true')
    if (n === 0 || n === 2) e.innerHTML = '<i class="socket"></i><i class="button"></i><i class="grille"></i>'
    edges.push(e)
    shell.append(e)
  }
  for (let i = 0; i < 4 + pieces * 4; i++) newEdge(i)
  function updateEdges() {
    const W = mount.clientWidth,
      H = mount.clientHeight
    const css = getComputedStyle(shell)
    const radius = parseFloat(css.getPropertyValue('--r')),
      depth = parseFloat(css.getPropertyValue('--edge'))
    const step = Math.PI / (2 * pieces)
    const straight = [
      [W, H / 2, 0, H - 2 * radius],
      [W / 2, H, Math.PI / 2, W - 2 * radius],
      [0, H / 2, Math.PI, H - 2 * radius],
      [W / 2, 0, Math.PI * 1.5, W - 2 * radius],
    ]
    edges.forEach((e, i) => {
      const a = (i - 4 + 0.5) * step
      const x = radius * Math.cos(a),
        y = radius * Math.sin(a)
      const [X, Y, A, L] = straight[i] || [
        (x > 0 ? W - radius : radius) + x,
        (y > 0 ? H - radius : radius) + y,
        a,
        2 * radius * Math.tan(step / 2),
      ]
      Object.assign(e.style, {
        top: Y + 'px',
        left: X + 'px',
        width: depth + 0.1 + 'px',
        height: L + 0.65 + 'px',
        transform: 'translate(-50%,-50%) rotateZ(' + A + 'rad) rotateY(90deg)',
      })
    })
    mount.style.perspective = Math.max(1690, W * 2.41) + 'px'
  }
  function confine() {
    if (!rect) return
    const margin = mobile.matches ? 100 : 180
    const cx = rect.x + rect.width / 2
    panel.x = clamp(panel.x, -cx - rect.width * 0.37 + margin, innerWidth - cx + rect.width * 0.37 - margin)
    panel.y = clamp(panel.y, -rect.height * 0.58, rect.height * 0.58)
  }
  function measure() {
    rect = display.getBoundingClientRect()
    updateEdges()
    confine()
    sculpture?.bounds()
    request()
  }
  function reset() {
    if (opened) {
      Object.assign(bug, rest())
      bloom(false)
    } else {
      Object.assign(panel, home())
      resetting = true
    }
    request()
  }
  function instrument(pose) {
    const ctx = axis.getContext('2d')
    const mat = new T.Matrix4().makeRotationFromEuler(
      new T.Euler(pose.rx * rad, pose.ry * rad, pose.rz * rad, 'XYZ'),
    )
    const order = [v3(1, 0, 0), v3(0, -1, 0), v3(0, 0, 1)]
      .map((v, i) => ({
        v: v.applyMatrix4(mat),
        col: ['#d5d6d7', '#d5d6d7', '#89b4ff'][i],
        letter: 'xyz'[i],
      }))
      .sort((a, b) => a.v.z - b.v.z)
    ctx.clearRect(0, 0, 116, 100)
    ctx.lineCap = 'round'
    ctx.textAlign = 'center'
    ctx.textBaseline = 'middle'
    ctx.font = '18px Menlo,monospace'
    for (const { v, col, letter } of order) {
      const sx = 58,
        sy = 50
      ctx.beginPath()
      ctx.moveTo(sx, sy)
      ctx.lineTo(sx + v.x * 31, sy + v.y * 31)
      ctx.lineWidth = 1.55
      ctx.strokeStyle = col
      ctx.stroke()
      ctx.fillStyle = col
      const len = Math.hypot(v.x, v.y)
      const ext = len < 0.51 ? 23 / Math.max(len, 0.1) : 46
      ctx.fillText(letter, sx + v.x * ext, sy + v.y * ext)
    }
    ctx.fillStyle = '#f0f1f4'
    ctx.beginPath()
    ctx.arc(58, 50, 3, 0, tau)
    ctx.fill()
  }
  function resetSurfaces() {
    for (const el of [front, rear, ...edges]) {
      el.style.removeProperty('translate')
      el.style.removeProperty('rotate')
      el.style.removeProperty('opacity')
    }
    copy.style.removeProperty('opacity')
  }
  function faceState(isRear) {
    if (isRear && !reversed) replica.close()
    reversed = isRear
    rear.inert = !isRear
    front.inert = isRear
    if (isRear) {
      if ($('rearPrint').src !== cover.src) $('rearPrint').src = cover.src
      drawScope()
    }
    $('flip').textContent = isRear ? 'front' : 'flip'
  }
  function moveCase(split) {
    const { x, y, rx, ry, rz } = current
    const t = split
    const d = rx - 24 * t,
      angle = ry + (Math.cos(ry * rad) > 0 ? 1 : -1) * 67 * t
    const yaw = ry * rad
    const flip = Math.cos(yaw) < 0
    if (flip !== reversed) faceState(flip)
    mount.style.transform = 'translate3d(' + x + 'px,' + y + 'px,0)'
    shell.style.transform =
      'rotateX(' + d + 'deg) rotateY(' + angle + 'deg) rotateZ(' + (rz + 17 * t) + 'deg)'
    shell.style.setProperty('--shine', 48 + 32 * Math.sin(yaw - rx * 0.013) + '%')
    if (t <= 0) {
      if (shell.dataset.open) {
        resetSurfaces()
        delete shell.dataset.open
      }
      return
    }
    shell.dataset.open = 'true'
    const w = mount.offsetWidth,
      h = mount.offsetHeight
    const dist = t * (w * 1.05 + 240)
    front.style.translate = -110 * t + 'px ' + -h * t * 0.78 + 'px ' + dist + 'px'
    rear.style.translate = 142 * t + 'px ' + h * t * 1.47 + 'px ' + -dist * 1.7 + 'px'
    front.style.rotate = 'z ' + t * 24 + 'deg'
    rear.style.rotate = 'x ' + -t * 32 + 'deg'
    const opacity = clamp((0.85 - t) * 3)
    front.style.opacity = rear.style.opacity = opacity
    for (const [i, el] of edges.entries()) {
      const a = i < 4 ? (i * Math.PI) / 2 : ((i - 4 + 0.5) * Math.PI) / 2 / pieces
      el.style.translate =
        Math.cos(a) * dist + 'px ' + Math.sin(a) * dist + 'px ' + (i % 2 ? 60 : -60) * t + 'px'
      el.style.rotate = 'z ' + (i % 2 ? 27 : -27) * t + 'deg'
      el.style.opacity = opacity
    }
    copy.style.opacity = 1 - clamp(t * 4)
  }
  const approach = (obj, dest, step) => {
    let more = false
    for (const k in dest) {
      const diff = dest[k] - obj[k]
      if (Math.abs(diff) < 0.012 || step === 1) obj[k] = dest[k]
      else {
        obj[k] += diff * step
        more = true
      }
    }
    return more
  }
  function advance(now) {
    anim = 0
    const dt = last ? clamp((now - last) / 1000, 0.001, 0.064) : 0.017
    last = now
    const immediate = reduceMotion.matches || drag !== null
    const moving = approach(current, panel, immediate ? 1 : 1 - Math.exp(-dt * (resetting ? 10 : 13)))
    const looking = approach(view, bug, immediate ? 1 : 1 - Math.exp(-dt * 12))
    if (!moving) resetting = false
    const goal = opened ? 1 : 0
    const start = amount
    if (amount !== goal) {
      amount = reduceMotion.matches ? goal : clamp(amount + (opened ? 1 : -1) * dt * 1.67)
      if (amount === 1) {
        document.body.classList.add('inside')
        inside.hidden = false
        if (mobile.matches) window.scrollTo(0, 0)
      }
      if (amount === 0) {
        display.inert = copy.inert = false
        document.body.classList.remove('splitting')
      }
    }
    const f = amount * amount * (3 - 2 * amount)
    if (start !== amount || amount === 0) moveCase(f)
    if (start !== amount || opened) sculpture?.open(f, view.rx, view.ry, view.scale)
    if (pendingAction && !opened && amount === 0 && !reversed) {
      const action = pendingAction
      pendingAction = null
      action()
    }
    instrument(opened ? view : current)
    if (moving || looking || amount !== goal) request()
    else last = 0
  }
  function request() {
    if (!anim) anim = requestAnimationFrame(advance)
  }
  function bloom(turnOn) {
    hold = turnOn && opened
    document.body.classList.toggle('molting', hold)
    $('molt').setAttribute('aria-pressed', hold)
    sculpture?.molt?.(hold)
  }
  function unzip() {
    replica.close()
    opened = !opened
    releaseTouch()
    tether = null
    holding = false
    bloom(false)
    if (opened) {
      original = window.scrollY
      activeItem = document.activeElement
      if (activeItem?.closest('main')) activeItem.blur()
      display.inert = copy.inert = true
      document.body.classList.add('splitting')
      Object.assign(bug, rest())
      Object.assign(view, bug)
    } else {
      inside.hidden = true
      document.body.classList.remove('inside')
      if (mobile.matches) window.scrollTo(0, original)
      sculpture?.bounds()
    }
    $('unzip').textContent = opened ? 'close case' : 'open case'
    targets.forEach((t) => t.setAttribute('aria-pressed', opened))
    $('flip').hidden = opened
    if (!opened && activeItem && activeItem.isConnected && !activeItem.closest('main,#inside,#molt'))
      activeItem.focus({ preventScroll: true })
    request()
  }
  function showCover() {
    if (opened) unzip()
    if (!reversed) flip()
  }
  function flip() {
    if (opened) return
    const n = Math.round(panel.ry / 180)
    panel.ry = (n + (n % 2 ? -1 : 1)) * 180 + (mobile.matches ? 7 : 13)
    panel.rx = mobile.matches ? -3 : -6
    panel.rz = mobile.matches ? -1 : -2
    request()
  }
  let heldTimer = 0,
    skinHold = false
  function releaseTouch() {
    cancelAnimationFrame(heldTimer)
    heldTimer = 0
    if (skinHold && !holding) bloom(false)
    skinHold = false
  }
  function pointerStart(e) {
    if (e.button !== 0 || detailsOpen || document.querySelector('dialog[open]')) return
    const t = e.target
    const hit = t.closest('#orbits,#void,.edgepiece,.wall,#rear,.sb-top,.app-top,.app-status')
    if (!hit && t !== front && !(e.shiftKey && t.closest('#case') && !t.closest('#app-win'))) return
    if (t.closest('button,a,input,select,label')) return
    if (opened && document.body.classList.contains('flat-art')) return
    const pan = !opened && (e.shiftKey || !!t.closest('.sb-top,.app-top,.app-status'))
    if (drag && (!opened || e.pointerType !== 'touch' || fingers.size > 1)) return
    fingers.set(e.pointerId, [e.clientX, e.clientY])
    const receiver = t.closest('#orbits') || bg
    receiver.setPointerCapture(e.pointerId)
    if (fingers.size === 2) {
      releaseTouch()
      const points = [...fingers.values()]
      drag.pinch = Math.hypot(points[0][0] - points[1][0], points[0][1] - points[1][1])
      drag.zoom = bug.scale
      return
    }
    const a = opened ? view : current
    Object.assign(opened ? bug : panel, a)
    drag = { pose: { ...a }, startX: e.clientX, startY: e.clientY, pan, short: receiver === grip }
    document.body.classList.add('grabbing')
    if (opened && receiver === bg && !hold && sculpture?.hit(e)) {
      const since = performance.now()
      function listen(now) {
        if (!drag || !opened || fingers.size !== 1) return
        if (now - since < 335) {
          heldTimer = requestAnimationFrame(listen)
          return
        }
        heldTimer = 0
        skinHold = true
        bloom(true)
      }
      heldTimer = requestAnimationFrame(listen)
    }
    e.preventDefault()
  }
  function pointerMove(e) {
    if (!drag || !fingers.has(e.pointerId)) return
    fingers.set(e.pointerId, [e.clientX, e.clientY])
    if (fingers.size === 2) {
      const v = [...fingers.values()]
      bug.scale = clamp(
        (drag.zoom * Math.hypot(v[0][0] - v[1][0], v[0][1] - v[1][1])) / Math.max(1, drag.pinch),
        0.45,
        3.1,
      )
    } else {
      const dx = e.clientX - drag.startX,
        dy = e.clientY - drag.startY
      if (!skinHold && heldTimer && Math.hypot(dx, dy) > (e.pointerType === 'touch' ? 7 : 3)) releaseTouch()
      const obj = opened ? bug : panel
      const base = drag.pose
      if (drag.pan) {
        panel.x = base.x + dx
        panel.y = base.y + dy
        confine()
      } else {
        const amp = drag.short ? 1.04 : mobile.matches ? 0.68 : opened ? 0.38 : 0.42
        obj.ry = base.ry + dx * amp
        obj.rx = clamp(base.rx + (opened ? dy : -dy) * amp, opened ? -179 : -77, opened ? 179 : 77)
        if (!opened) obj.rz = base.rz * clamp(1 - Math.abs(dx) / 240)
      }
    }
    request()
  }
  function pointerEnd(e) {
    if (!drag || !fingers.has(e.pointerId)) return
    releaseTouch()
    fingers.delete(e.pointerId)
    if (fingers.size > 0) {
      const [x, y] = [...fingers.values()][0]
      drag = { pose: { ...bug }, startX: x, startY: y }
      return
    }
    drag = null
    document.body.classList.remove('grabbing')
    request()
  }
  function keyboard(e) {
    if (document.querySelector('dialog[open]') || e.isComposing) return
    if (!opened && !reversed && replica.keydown(e)) return
    if (e.ctrlKey || e.metaKey || e.altKey || e.target.matches('input,textarea,select')) return
    if (e.key === 'Escape') {
      if (opened) unzip()
      else reset()
      e.preventDefault()
      return
    }
    if (e.key.toLowerCase() === 'z') {
      e.preventDefault()
      if (!e.repeat) unzip()
      return
    }
    if (opened && e.code === 'Space') {
      e.preventDefault()
      if (!e.repeat) {
        holding = true
        bloom(true)
      }
      return
    }
    if (!opened && e.target.closest('#app-win')) return
    if (['ArrowUp', 'ArrowDown', 'ArrowRight', 'ArrowLeft'].includes(e.key)) {
      const target = opened ? bug : panel
      const x = (e.key === 'ArrowRight') - (e.key === 'ArrowLeft')
      const y = (e.key === 'ArrowDown') - (e.key === 'ArrowUp')
      if (e.shiftKey && !opened) {
        panel.x += x * 25
        panel.y += y * 25
        confine()
      } else {
        target.ry += x * 12
        target.rx = clamp(target.rx + y * (opened ? 9 : -9), -77, 77)
      }
      request()
      e.preventDefault()
    } else if (opened && ['+', '=', '-'].includes(e.key)) {
      bug.scale = clamp(bug.scale * (e.key === '-' ? 0.85 : 1.18), 0.45, 3.1)
      request()
    }
  }
  on(document, 'keydown', keyboard)
  on(window, 'keyup', (e) => {
    if (holding && e.code === 'Space') {
      holding = false
      if (!skinHold && !tether) bloom(false)
    }
  })
  on(window, 'blur', () => {
    releaseTouch()
    if (hold) bloom(false)
    tether = null
    holding = false
    drag = null
    fingers.clear()
    document.body.classList.remove('grabbing')
  })
  on(document, 'pointerdown', pointerStart)
  on(document, 'pointermove', pointerMove)
  for (const ev of ['pointerup', 'pointercancel', 'lostpointercapture']) on(document, ev, pointerEnd)
  on(
    bg,
    'wheel',
    (e) => {
      if (!opened || document.querySelector('dialog[open]')) return
      e.preventDefault()
      bug.scale = clamp(bug.scale * Math.exp(-e.deltaY * 0.00165), 0.45, 3.1)
      request()
    },
    { passive: false },
  )
  on(grip, 'dblclick', reset)
  on(bg, 'dblclick', reset)
  for (const t of targets) on(t, 'click', unzip)
  for (const link of all('#siteHeader a[href="#top"]')) {
    on(link, 'click', (e) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
      if (opened) unzip()
      reset()
    })
  }
  function demoTabs() {
    replica.tabs()
    $('panel').scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }
  on($('demoTabs'), 'click', demoTabs)
  on($('flip'), 'click', flip)
  on($('reset'), 'click', reset)
  const lever = $('molt')
  on(lever, 'pointerdown', (e) => {
    if (e.button === 0) {
      e.preventDefault()
      if (tether) return
      tether = { id: e.pointerId, x: e.clientX, y: e.clientY, yaw: view.ry, pitch: view.rx }
      lever.setPointerCapture(e.pointerId)
      bloom(true)
    }
  })
  on(lever, 'pointermove', (e) => {
    if (!tether || tether.id !== e.pointerId) return
    const sensitivity = mobile.matches ? 0.76 : 0.45
    bug.ry = tether.yaw + (e.clientX - tether.x) * sensitivity
    bug.rx = clamp(tether.pitch + (e.clientY - tether.y) * sensitivity, -140, 140)
    request()
  })
  for (const ev of ['pointerup', 'pointercancel', 'lostpointercapture'])
    on(lever, ev, (e) => {
      if (tether?.id !== e.pointerId) return
      tether = null
      if (!holding) bloom(false)
    })
  on(lever, 'contextmenu', (e) => e.preventDefault())
  on(lever, 'click', (e) => {
    if (e.detail === 0) bloom(!hold)
  })
  function reveal(action) {
    if (opened) unzip()
    reset()
    pendingAction = action
  }
  const observer = new ResizeObserver(measure)
  on(mobile, 'change', () => {
    Object.assign(panel, home())
    Object.assign(current, panel)
    measure()
  })
  on(window, 'resize', measure)
  observer.observe(mount)
  measure()
  return {
    get rear() {
      return reversed
    },
    get open() {
      return opened
    },
    showCover,
    openTabs: () => reveal(demoTabs),
    openNearby: () =>
      reveal(() => {
        replica.nearby()
        $('workspaceDrawer').scrollIntoView({ block: 'nearest', inline: 'nearest' })
      }),
    showFile: (file) => reveal(() => replica.showFile(file)),
    dispose() {
      cancelAnimationFrame(heldTimer)
      cancelAnimationFrame(anim)
      observer.disconnect()
      events.abort()
    },
  }
})()
sculpture = createSculpture()
paintSound()
