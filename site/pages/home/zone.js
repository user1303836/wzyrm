const positionsInHall = [0, 2.45, 8.45, 18.7, 30.45, 45]
const extentOfHall = positionsInHall.at(-1)
function originalZone(renderer, source, invalidate, photo, maps, scope) {
  const camera = new T.PerspectiveCamera(52, 1, 0.034, 390)
  const hall = new T.Scene()
  const depth = document.createElement('canvas')
  depth.width = survey.width
  depth.height = survey.height
  const occlusion = new T.CanvasTexture(depth)
  occlusion.minFilter = T.LinearFilter
  occlusion.generateMipmaps = false
  const { values, base, glass, solid } = hallSurface(photo, occlusion, maps)
  const parts = buildHall()
  const cargo = specimenSet(hall, invalidate, true)
  parts.forEach((shape, i) => {
    const direct = new T.Mesh(shape, i ? base : solid)
    direct.name = shape.name
    direct.renderOrder = i + 1
    hall.add(direct)
    if (i) {
      const reflection = new T.Mesh(shape, glass)
      reflection.renderOrder = i + 1
      reflection.name = shape.name + ' / underside'
      reflection.frustumCulled = false
      hall.add(reflection)
    }
  })
  // Project the reference camera's nearest surfaces once. Anything revealed behind them gets fresh reflections.
  hallCamera(camera)
  values.pass.value = 1
  renderer.setSize(depth.width, depth.height, false)
  renderer.render(hall, camera)
  depth.getContext('2d', { alpha: false }).drawImage(renderer.domElement, 0, 0)
  occlusion.needsUpdate = true
  values.pass.value = 0
  const exterior = orbitalView(hall, photo, invalidate, maps)

  function draw(state, wide, viewW, viewH, unfold, rw, rh) {
    const { distance, x, y, time } = state
    const ratio = survey.width / survey.height
    const portrait = wide < 1.19
    if (values.chassis.value !== Number(state.wire)) {
      values.chassis.value = Number(state.wire)
      for (const material of [base, glass, solid]) material.wireframe = state.wire
    }
    camera.near = 0.034
    const zoom =
      1 + (1 - Math.min(1, wide / ratio)) * 0.22 * unfold - (portrait ? (1 - wide / ratio) * (1 - unfold) : 0)
    hallCamera(camera, zoom + (0.907 - zoom) * state.opening, viewW / viewH, unfold)
    const forward = distance * extentOfHall
    const drift = Math.sin(forward * 0.42) * 0.072 + Math.sin(forward * 0.94) * 0.024
    camera.position.set(
      x * (0.26 + 0.19 * unfold) + drift,
      y * (0.14 + 0.17 * unfold) + unfold * 0.71,
      -forward,
    )
    camera.rotation.set(
      -y * 0.072 + 0.026 * unfold,
      -x * 0.099 - drift * 0.21,
      unfold * 0.043 * Math.sin(forward * 0.58) - x * 0.015,
      'YXZ',
    )
    exterior.approach(camera, state, wide)
    if (state.pupil >= 0.48) return exterior.printScene(state, renderer, wide)
    cargo.clear()
    let dye = 0,
      current = -1
    for (let i = 0; state.opening < 0.6 && i < specimens.length; i++) {
      const plane = positionsInHall[i + 2]
      const gap = plane - forward
      if (gap >= 8 || gap < -3.45) continue
      const leave = clamp((-gap - 1) / 1.8)
      const swing = leave * leave * (3 - 2 * leave)
      const phase = clamp((8 - gap) / 7)
      const a = phase * phase * (3 - 2 * phase)
      const heat = clamp(1 - Math.abs(gap) / 5.7)
      const fit = clamp((viewW / viewH) * 0.82, 0.29, 1)
      const scale = [0.92, 0.89, 0.84, 0.85][i] * fit * a
      const pos = v3(
        drift + 0.036 * Math.sin(time + plane) + 1.8 * swing * (i % 2 === 0 ? -1 : 1),
        0.81 + 0.055 * Math.cos(time * 1.28 + i),
        -plane - 3.32,
      )
      const spin = phase * Math.PI * 0.84 - Math.PI * 0.84 + 1.2 * swing
      cargo.place(i, pos, scale, time, heat * (0.28 + 0.34 * Math.hypot(x, y)), x, y, spin + state.turn, 0.78)
      if (heat > dye) {
        dye = heat
        current = i
      }
    }
    values.opening.value = state.opening
    values.dye.value = dye
    values.family.value = current
    values.displace.value = clamp(1 - Math.exp(-forward * 0.36 - Math.hypot(x, y) * 0.28 - state.opening * 8))
    values.nativeFrame.value =
      rw === source.naturalWidth && rh === source.naturalHeight && !distance && !x && !y && !state.opening
        ? 1
        : 0
    values.sound.value = reduceMotion.matches ? 0 : energy
    values.time.value = time
    if (scope.active) values.displace.value = 1
    scope.render(hall, camera, state, photo)
  }
  return {
    draw,
    pick: (x, y) => exterior.pick(camera, x, y),
    hit: exterior.hit,
    release: exterior.release,
    dispose() {
      exterior.dispose()
      cargo.dispose()
      parts.forEach((g) => g.dispose())
      for (const resource of [occlusion, base, glass, solid]) resource.dispose()
    },
  }
}

function buildZoneRenderer(canvas, source, invalidate) {
  // Software rasterizers can spend an entire frame on multisampling alone.
  const crest = $('animal').getContext('webgl2')
  const device = crest?.getExtension('WEBGL_debug_renderer_info')
  const software =
    !!device &&
    /software renderer|llvmpipe|swift.?shader|warp\b/i.test(
      crest.getParameter(device.UNMASKED_RENDERER_WEBGL),
    )
  const antialias = !software && devicePixelRatio < 2.4
  const context = canvas.getContext('webgl2', {
    alpha: false,
    antialias,
    powerPreference: 'high-performance',
  })
  if (!context) return null
  const renderer = new T.WebGLRenderer({ canvas, context, antialias, alpha: false })
  const photo = new T.CanvasTexture(source)
  photo.anisotropy = 1
  const maps = finishMaps()
  let original
  const scope = closeWork(renderer, maps, invalidate)
  let roomsView
  const dynamicPixels = pixelBudget(software ? 354000 : 2340000, 214000)
  let w = 0,
    h = 0
  function draw(state) {
    const { distance, moving } = state
    const deep = state.room >= 0
    if (!deep && !original) {
      original = originalZone(renderer, source, invalidate, photo, maps, scope)
      w = h = 0
    }
    const near = deep || scope.active ? 1 : Math.min(1, Math.max(distance * 9, state.opening * 4))
    const unfold = near * near * (3 - 2 * near)
    const ratio = survey.width / survey.height
    const wide = innerWidth / innerHeight
    const width = Math.min(innerWidth, innerHeight * ratio)
    const portrait = wide < 1.19
    const height = portrait ? innerHeight : width / ratio
    const viewW = width + (innerWidth - width) * unfold
    const viewH = height + (innerHeight - height) * unfold
    const animation =
      moving ||
      scope.active ||
      (deep && !reduceMotion.matches) ||
      ((distance > 0.004 || state.opening > 0) && !reduceMotion.matches)
    const budget =
      animation && !reduceMotion.matches && !state.still
        ? dynamicPixels(state.now)
        : software
          ? 1330000
          : 5350000
    state.pressure = !state.still && budget < 320000
    const bw = unfold > 0.0 ? innerWidth : viewW
    const bh = unfold > 0.0 ? innerHeight : viewH
    const pixelRatio = Math.min(devicePixelRatio, 2.55, Math.sqrt(budget / (bw * bh)))
    const rw = Math.round(bw * pixelRatio),
      rh = Math.round(bh * pixelRatio)
    if (w !== rw || h !== rh) {
      w = rw
      h = rh
      renderer.setSize(w, h, false)
    }
    canvas.style.width = viewW + 'px'
    canvas.style.height = viewH + 'px'
    maps.fineFinish.value = budget > 548000 ? 1 : 0
    if (deep) {
      roomsView ??= passageSet(renderer, photo, maps, scope, invalidate)
      return roomsView.draw(state, wide)
    }
    return original.draw(state, wide, viewW, viewH, unfold, rw, rh)
  }
  return {
    draw,
    scope,
    sleep() {
      scope.detach()
      roomsView?.dispose()
      roomsView = null
    },
    pick: (x, y) => original?.pick(x, y),
    hit: (x, y) => original?.hit(x, y),
    release: () => original?.release(),
    dispose() {
      roomsView?.dispose()
      scope.dispose()
      maps.patina.value.dispose()
      original?.dispose()
      photo.dispose()
      renderer.dispose()
    },
  }
}

function mountZone() {
  const zone = $('zone'),
    canvas = $('vision'),
    windowButton = $('passage'),
    image = $('filmStill')
  const events = new AbortController()
  const on = (node, type, callback, opts) =>
    node.addEventListener(type, callback, { ...opts, signal: events.signal })
  const reference = files['zone.png']
  const guide = new Image()
  async function createView() {
    if (!guide.src) guide.src = reference.src
    await guide.decode().catch(() => {})
    if (disposed || !zone.open || view) return
    try {
      view = buildZoneRenderer(canvas, guide, request)
    } catch (err) {
      console.warn('Unable to initialize the hall', err)
    }
    fallback = !view
  }
  document.documentElement.style.setProperty(
    '--stretch',
    'url("' + (reference.preview || reference.src) + '")',
  )
  let view,
    fallback = false,
    disposed = false,
    frame = 0,
    last = 0,
    drag = null,
    capture,
    moved = false
  let incision = null,
    fromFrame = false
  const stops = positionsInHall.map((d) => d / extentOfHall)
  function pose(i) {
    const o = orbits[i]
    const dir = point(o.from).sub(point(o.target))
    const [ax, ay, az] = o.target
    return {
      ax,
      ay,
      az,
      bank: o.bank,
      pan: Math.atan2(dir.x, dir.z),
      tilt: Math.asin(dir.y / dir.length()),
      orbitRadius: dir.length(),
    }
  }
  const goal = {
    run: 0,
    swivel: 0,
    distance: 0,
    x: 0,
    y: 0,
    turn: 0,
    opening: 0,
    pupil: 0,
    slide: 0,
    ...pose(0),
  }
  const state = { ...goal, room: -1, destination: 0, time: 0, moving: false, wire: false }
  let selected = 0,
    outside = false
  const deep = () => state.room >= 0
  const inspecting = () => !!view?.scope.active
  const roomIndex = () => rooms.findIndex((o) => location.hash === '#zone/' + o.key)
  const corner = (x, y) =>
    Math.abs(x) < 0.72 || Math.abs(y) < 0.68 ? -1 : y > 0 ? (x > 0 ? 1 : 0) : x > 0 ? 2 : 3
  let hint = -1
  function glint(i) {
    if (i === hint) return
    hint = i
    windowButton.classList.toggle('glimpse', i >= 0)
    if (i >= 0) {
      const file = files[rooms[i].key + '.jpg']
      windowButton.style.setProperty('--preview', 'url("' + (file.preview || file.src) + '")')
      windowButton.style.setProperty('--sx', i === 1 || i === 2 ? -1 : 1)
      windowButton.style.setProperty('--sy', i >= 2 ? -1 : 1)
    }
    for (const [j, b] of all('#constellation [data-room]').entries()) b.classList.toggle('peek', i === j)
  }
  function clearScope() {
    view?.scope.reset()
    zone.classList.remove('macro')
  }
  function resetDepth() {
    clearScope()
    glint(-1)
    if (!deep()) return
    state.room = -1
    state.run = goal.run = state.swivel = goal.swivel = 0
    zone.classList.remove('deep')
    $('exitZone').textContent = outside ? 'Inside' : 'Return'
    for (const btn of all('#constellation [data-room]')) btn.removeAttribute('aria-current')
  }
  function selectRoom(run, write = true) {
    const fresh = !deep()
    if (fresh) {
      state.run = run
      state.x = state.y = goal.x = goal.y = 0
      state.pupil = 0
      leaveEye()
      goal.opening = outside ? 1 : 0
      zone.classList.add('deep')
      for (const btn of all('#zone [aria-current]')) btn.removeAttribute('aria-current')
      $('exitZone').textContent = outside ? orbits[state.destination].name : 'Inside'
    }
    if (inspecting()) clearScope()
    glint(-1)
    goal.run = run
    const idx = roomAt(run)
    if (idx !== state.room || fresh) {
      state.room = idx
      const label = rooms[idx]
      windowButton.setAttribute('aria-label', label.name)
      for (const b of all('#constellation [data-room]')) {
        if (b.dataset.room === label.key) b.setAttribute('aria-current', 'location')
        else b.removeAttribute('aria-current')
      }
      if (write && roomIndex() !== idx)
        history.replaceState({ ...history.state, stop: selected }, '', '#zone/' + label.key)
      if (fallback) {
        image.src = files[label.key + '.jpg'].src
        image.classList.add('wide')
      }
    }
    request()
  }
  function visit(i, write = true) {
    const wrap = deep() ? rooms.length * Math.round((goal.run - i) / rooms.length) : 0
    goal.swivel = 0
    selectRoom(i + wrap, write)
  }
  function dive(step = 1) {
    goal.swivel = 0
    selectRoom(Math.round(goal.run) + step)
  }
  function leaveRooms() {
    if (outside && !fallback) orbit(state.destination)
    else jump(selected)
  }
  function examine(x, y) {
    if (fallback || goal.pupil || !view?.scope.focus(x, y)) return false
    glint(-1)
    zone.classList.add('macro')
    $('exitZone').textContent = deep()
      ? rooms[state.room].name
      : outside
        ? orbits[state.destination].name
        : 'Inside'
    request()
    return true
  }
  function travel(t) {
    if (deep()) return
    goal.distance = clamp(t)
    selected = stops.reduce(
      (best, s, i) => (Math.abs(goal.distance - s) < Math.abs(goal.distance - stops[best]) ? i : best),
      0,
    )
    for (const [i, btn] of all('#travel button').entries()) {
      if (i === selected && !outside) btn.setAttribute('aria-current', 'step')
      else btn.removeAttribute('aria-current')
    }
    if (fallback) {
      image.src = (specimens[selected - 2] || files['zone.png']).src
      image.classList.toggle('wide', selected > 0)
    }
    request()
  }
  const inEye = () => location.hash === '#zone/retina'
  const outerIndex = () => (inEye() ? 1 : orbits.findIndex((o) => location.hash === '#zone/' + o.key))
  const counter = $('filmIndex')
  function currentSlide() {
    const n = state.collection.length
    return ((Math.round(state.slide) % n) + n) % n
  }
  function slideInfo() {
    const i = currentSlide()
    const file = state.collection[i]
    const label = String(i + 1).padStart(2, '0') + ' / ' + state.collection.length + '   ' + file.name
    if (counter.textContent !== label) {
      counter.textContent = label
      windowButton.setAttribute('aria-label', file.name)
    }
  }
  function expose(i) {
    if (!state.collection) return
    if (i < 0) i = currentSlide()
    seeFile(state.collection[i], state.collection)
  }
  function release() {
    state.collection = null
    view?.release()
  }
  function leaveEye() {
    goal.pupil = 0
    counter.hidden = true
    counter.textContent = ''
    windowButton.classList.remove('over-plate')
    windowButton.setAttribute('aria-label', 'Into the zone')
  }
  function enterEye() {
    const collection = replica.getMedia()
    if (!collection.length) return orbit(1)
    orbit(1, false)
    const first =
      collection[0] === files[collection[0].name] ? Math.max(0, collection.indexOf(files['input-3.png'])) : 0
    if (!state.collection) state.slide = goal.slide = first
    state.collection = collection
    goal.pupil = 1
    $('exitZone').textContent = 'Iris'
    if (!inEye()) history.replaceState({ ...history.state, stop: selected }, '', '#zone/retina')
    request()
  }
  on(zone, 'expose', () => {
    if (fallback) {
      const collection = replica.getMedia()
      seeFile(collection[0], collection)
    } else {
      enterEye()
      state.slide = goal.slide = 0
    }
  })
  function advanceSlide(steps) {
    goal.slide = Math.round(goal.slide) + steps
    request()
  }
  on(counter, 'click', () => expose(-1))
  // A queued dialog close can arrive after the next navigation key.
  on($('frame'), 'framechange', () => {
    if (!goal.pupil || state.collection !== lightbox) return
    const n = lightbox.length
    goal.slide = frameIndex + Math.round((state.slide - frameIndex) / n) * n
  })
  on($('frame'), 'close', request)
  function orbit(i, write = true) {
    resetDepth()
    leaveEye()
    const preset = pose(i)
    if (outside) preset.pan += tau * Math.round((state.pan - preset.pan) / tau)
    Object.assign(goal, preset)
    if (!outside && state.opening < 0.01) Object.assign(state, preset)
    state.destination = i
    goal.opening = 1
    goal.x = goal.y = 0
    outside = true
    zone.classList.add('free')
    $('exitZone').textContent = 'Inside'
    for (const [j, btn] of all('#constellation button').entries()) {
      if (i === j) btn.setAttribute('aria-current', 'location')
      else btn.removeAttribute('aria-current')
    }
    if (write && (inEye() || outerIndex() !== i))
      history.replaceState({ ...history.state, stop: selected }, '', '#zone/' + orbits[i].key)
    travel(goal.distance)
  }
  function jump(i) {
    if (deep() && roomIndex() >= 0) history.replaceState(history.state, '', '#zone')
    resetDepth()
    leaveEye()
    if (outside) {
      outside = false
      zone.classList.remove('free')
      $('exitZone').textContent = 'Return'
      for (const btn of all('#constellation button')) btn.removeAttribute('aria-current')
      if (outerIndex() >= 0) history.replaceState(history.state, '', '#zone')
    }
    goal.opening = 0
    goal.x = goal.y = goal.turn = 0
    travel(stops[(i + stops.length) % stops.length])
  }
  for (const [i, o] of orbits.entries()) {
    const b = document.createElement('button')
    b.setAttribute('aria-label', o.name)
    b.dataset.orbit = o.key
    b.onclick = () =>
      i === 1 && outside && state.destination === 1 && !goal.pupil && !deep() && !inspecting()
        ? enterEye()
        : orbit(i)
    $('constellation').append(b)
  }
  for (const [i, o] of rooms.entries()) {
    const b = document.createElement('button')
    b.setAttribute('aria-label', o.name)
    b.setAttribute('aria-keyshortcuts', o.shortcut)
    b.dataset.room = o.key
    b.style.setProperty('--corner', '#' + o.tint.toString(16).padStart(6, '0'))
    b.onclick = () => visit(i)
    on(b, 'pointerenter', (e) => {
      if (e.pointerType !== 'touch' && i !== state.room) glint(i)
    })
    on(b, 'pointerleave', () => glint(-1))
    on(b, 'focus', () => {
      if (b.matches(':focus-visible') && i !== state.room) glint(i)
    })
    on(b, 'blur', () => glint(-1))
    $('constellation').append(b)
  }
  const labels = ['Zone', 'Threshold', 'Suture', 'Burst', 'Vitriol', 'Pupils']
  for (let i = 0; i < stops.length; i++) {
    const btn = document.createElement('button')
    btn.setAttribute('aria-label', labels[i])
    btn.onclick = () => jump(i)
    $('travel').append(btn)
  }
  let activeUntil = 0
  function request() {
    activeUntil = performance.now() + 410
    state.still = false
    next()
  }
  function next() {
    if (!frame && !document.hidden && zone.open && !$('frame').open && view && !fallback)
      frame = requestAnimationFrame(paint)
  }
  function paint(now) {
    frame = 0
    if (!zone.open || document.hidden || $('frame').open || !view || fallback) return
    if (
      now > activeUntil &&
      !state.moving &&
      !view.scope.busy &&
      now - last < 32 &&
      player.paused &&
      !reduceMotion.matches
    )
      return next()
    const dt = clamp((now - last) * 0.001, 0, 0.12)
    last = now
    let moving = false
    if (!inspecting())
      for (const name of Object.keys(goal)) {
        const d = goal[name] - state[name]
        const depth = name === 'distance' || name === 'run'
        const speed = depth ? 4.6 : name === 'ax' || name === 'ay' || name === 'az' ? 3.18 : 8
        if (Math.abs(d) < (depth ? 0.00006 : 0.00045) || reduceMotion.matches) state[name] = goal[name]
        else {
          moving = true
          state[name] +=
            name === 'run'
              ? clamp(d * (1 - Math.exp(-4.75 * dt)), -dt * 0.68, dt * 0.68)
              : name === 'pupil'
                ? clamp(d, -dt * 1.19, dt * 0.86)
                : name === 'opening' && (outside || state.opening > 0.26)
                  ? clamp(d, -dt * 1.22, dt * 0.89)
                  : d * (1 - Math.exp(-speed * dt))
        }
      }
    if (!reduceMotion.matches && !inspecting()) state.time += dt
    state.delta = dt
    state.now = now
    state.moving = moving
    if (view.draw(state) === false) {
      if (canvas.hidden && deep()) {
        image.src = files[rooms[state.room].key + '.jpg'].src
        image.classList.add('wide')
      }
      return
    }
    if (goal.pupil && state.pupil > 0.68) {
      counter.hidden = false
      slideInfo()
    } else if (!state.pupil && state.collection) release()
    canvas.hidden = false
    image.hidden = true
    if (state.still) return
    if (state.pressure && !moving && !view.scope.busy && now > activeUntil && player.paused)
      state.still = true
    if (
      moving ||
      view.scope.busy ||
      (!reduceMotion.matches && (deep() || inspecting() || state.distance > 0.005 || state.opening > 0))
    )
      next()
  }
  on(player, 'play', request)
  function cut(origin) {
    if (!origin || reduceMotion.matches) return
    const r = origin.getBoundingClientRect()
    const x = r.x + r.width * 0.5,
      y = r.y + r.height * 0.5
    const points = [
      [-1, 0.21],
      [-0.83, -0.37],
      [-0.56, -0.14],
      [-0.36, -0.63],
      [-0.19, -0.24],
      [0.1, -0.91],
      [0.45, -0.52],
      [0.77, -1],
      [1, -0.15],
      [1.3, 0.02],
      [0.92, 0.38],
      [0.6, 0.31],
      [0.43, 0.85],
      [0.31, 0.41],
      [0.16, 0.74],
      [-0.21, 0.5],
      [-0.43, 0.93],
      [-0.48, 0.45],
      [-0.79, 0.61],
    ]
    function aperture(w, h, twist) {
      return (
        'polygon(' +
        points.map(([u, v]) => x + w * u + 'px ' + (y + v * h + u * w * twist) + 'px').join(',') +
        ')'
      )
    }
    const d = Math.max(innerWidth, innerHeight)
    incision = zone.animate(
      [
        { clipPath: aperture(Math.max(8, r.width * 0.37), 6, -0.12) },
        { clipPath: aperture(0.53 * d, 39, -0.17), offset: 0.29 },
        { clipPath: aperture(1.36 * d, 0.46 * d, -0.29), offset: 0.61 },
        { clipPath: aperture(5 * d, 5 * d, -0.02) },
      ],
      { duration: 530, easing: 'cubic-bezier(.45,.08,.31,1)' },
    )
  }
  function availability() {
    $('bare').disabled = fallback
    zone.classList.toggle('plates', fallback)
    if (fallback) {
      clearScope()
      if (deep()) {
        image.src = files[rooms[state.room].key + '.jpg'].src
        image.classList.add('wide')
      } else if (outside) jump(selected)
    }
  }
  async function open(stop = 0, origin) {
    const id = outerIndex(),
      room = roomIndex()
    if (zone.open) {
      if (room >= 0) visit(room, false)
      else if (inEye() && !fallback) enterEye()
      else if (id >= 0 && !fallback) orbit(id, false)
      else if (deep() || outside) jump(selected)
      return
    }
    capture = origin || document.activeElement
    zone.returnValue = ''
    fromFrame = $('frame').open ? { file: lightbox[frameIndex], group: lightbox } : null
    cut(origin)
    replica.close()
    if ($('frame').open) $('frame').close()
    zone.showModal()
    zone.append($('musicPick'), $('soundNote'))
    windowButton.focus({ preventScroll: true })
    state.wire = false
    $('bare').setAttribute('aria-pressed', 'false')
    canvas.hidden = true
    image.hidden = false
    image.classList.remove('wide')
    image.src = reference.src
    jump(0)
    Object.assign(state, goal)
    if (stop) jump(stop)
    if (room >= 0) visit(room, false)
    else if (inEye()) enterEye()
    else if (id >= 0) orbit(id, false)
    last = performance.now()
    if (!view && !fallback) await createView()
    if (!zone.open || disposed) return
    availability()
    request()
  }
  function enter(e) {
    if (e.ctrlKey || e.altKey || e.metaKey || e.shiftKey) return
    e.preventDefault()
    const stop =
      e.type === 'passage'
        ? e.detail + 2
        : (e.currentTarget.id === 'frameDoor' && +$('frameDoor').dataset.stop) || 0
    const destination = e.currentTarget.dataset?.destination
    const hash = destination
      ? '#zone/' + destination
      : e.currentTarget.dataset?.outside === 'true'
        ? '#zone/outside'
        : '#zone'
    if (location.hash !== hash) history.pushState({ fromCase: true, stop }, '', hash)
    open(stop, e.type === 'passage' ? e.target : e.currentTarget)
  }
  function close() {
    incision?.cancel()
    cancelAnimationFrame(frame)
    frame = 0
    drag = null
    clearTimeout(hold)
    if (!$('info').open) document.body.append($('musicPick'), $('soundNote'))
    if (location.hash === '#zone' || outerIndex() >= 0 || roomIndex() >= 0) {
      if (history.state?.fromCase) history.back()
      else history.replaceState(null, '', location.href.split('#')[0])
    }
    resetDepth()
    view?.sleep()
    outside = false
    zone.classList.remove('free')
    $('exitZone').textContent = 'Return'
    for (const btn of all('#constellation button')) btn.removeAttribute('aria-current')
    sculpture.repaint()
    leaveEye()
    release()
    if (zone.returnValue !== 'picked') {
      if (fromFrame && !$('info').open) seeFile(fromFrame.file, fromFrame.group)
      if (capture?.isConnected) capture.focus({ preventScroll: true })
    }
    fromFrame = null
  }
  for (const el of all('[data-zone]')) on(el, 'click', enter)
  on(document, 'passage', enter)
  const puncture = $('puncture')
  let gleam = false
  on(
    window,
    'pointermove',
    (e) => {
      if (e.pointerType === 'touch' || zone.open || reduceMotion.matches || $('info').open) return
      if (e.clientX > 330 || e.clientY > 200) {
        if (gleam) puncture.style.removeProperty('--fissure')
        gleam = false
        return
      }
      const rect = puncture.getBoundingClientRect()
      const d = Math.hypot(e.clientX - rect.x - 14, e.clientY - rect.y - 13)
      gleam = d < 105
      puncture.style.setProperty('--fissure', clamp((105 - d) / 83).toFixed(3))
    },
    { passive: true },
  )
  on($('bare'), 'click', () => {
    state.wire = !state.wire
    $('bare').setAttribute('aria-pressed', String(state.wire))
    request()
  })
  function retreat() {
    if (inspecting()) {
      clearScope()
      $('exitZone').textContent = deep()
        ? outside
          ? orbits[state.destination].name
          : 'Inside'
        : outside
          ? 'Inside'
          : 'Return'
      request()
    } else if (deep()) leaveRooms()
    else if (goal.pupil) orbit(1)
    else if (outside) jump(selected)
    else zone.close()
  }
  on($('exitZone'), 'click', retreat)
  on(zone, 'cancel', (e) => {
    if (!outside && !deep() && !inspecting()) return
    e.preventDefault()
    retreat()
  })
  on(zone, 'close', close)
  function scale(amount) {
    goal.orbitRadius = clamp(goal.orbitRadius * Math.exp(amount), 9.2, 155)
    request()
  }
  on(zone, 'keydown', (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return
    const key = e.key.toLowerCase()
    const direction = ['o', 'a', 'w', 'd', 's'].indexOf(key)
    const room = rooms.findIndex((o) => o.shortcut === key)
    if (key === 'escape') {
      e.stopPropagation()
      e.preventDefault()
      if (!e.repeat) retreat()
      return
    }
    if (room >= 0) visit(room)
    else if (key === 'home') jump(0)
    else if (key === 'end') jump(stops.length - 1)
    else if (direction >= 0 && !fallback) orbit(direction)
    else if (!goal.pupil && ['f', '=', '+', '-'].includes(key)) {
      if (key === 'f' || !inspecting()) examine(0, 0)
      else view.scope.zoom(key === '-' ? -1.1 : 1.1)
      request()
    } else if (inspecting() && key.startsWith('arrow')) {
      if (key === 'arrowleft' || key === 'arrowright') view.scope.orbit(key === 'arrowleft' ? -0.33 : 0.33, 0)
      else view.scope.zoom(key === 'arrowup' ? 0.7 : -0.7)
      request()
    } else if (deep() && key.startsWith('arrow')) {
      if (key === 'arrowleft' || key === 'arrowright') dive(key === 'arrowleft' ? -1 : 1)
      else selectRoom(goal.run + (key === 'arrowup' ? 0.112 : -0.112))
    } else if (goal.pupil && ['arrowup', 'arrowdown', 'arrowleft', 'arrowright'].includes(key))
      advanceSlide(key === 'arrowleft' || key === 'arrowup' ? -1 : 1)
    else if (outside && key === 'arrowup') scale(-0.22)
    else if (outside && key === 'arrowdown') scale(0.22)
    else if (outside && (key === 'arrowleft' || key === 'arrowright'))
      orbit((state.destination + (key === 'arrowleft' ? -1 : 1) + orbits.length) % orbits.length)
    else if (key === 'arrowup' || key === 'arrowright') {
      if (selected === stops.length - 1) visit(0)
      else jump(selected + 1)
    } else if (key === 'arrowdown' || key === 'arrowleft') jump(selected - 1)
    else return
    e.preventDefault()
  })
  function edge(x, y) {
    if (Math.abs(x) > 0.72 && Math.abs(y) < 0.71) return x < 0 ? 1 : 3
    if (Math.abs(y) > 0.72 && Math.abs(x) < 0.67) return y > 0 ? 2 : 4
    return -1
  }
  function peek(i, t) {
    if (i < 0) goal.opening = 0
    else {
      const destination = pose(i)
      Object.assign(goal, destination)
      if (state.opening < 0.005) Object.assign(state, destination)
      state.destination = i
      goal.opening = t
    }
  }
  let hold
  on(windowButton, 'contextmenu', (e) => {
    if (e.pointerType === 'touch') e.preventDefault()
  })
  on(windowButton, 'pointerdown', (e) => {
    clearTimeout(hold)
    if (e.button !== 0) return
    if (drag) {
      if (!goal.pupil && !drag.second && drag.id !== e.pointerId) {
        if (!outside || deep()) {
          if (!inspecting())
            examine((drag.u + e.clientX) / innerWidth - 1, 1 - (drag.v + e.clientY) / innerHeight)
        }
        drag.second = e.pointerId
        drag.otherX = e.clientX
        drag.otherY = e.clientY
        drag.pinch = Math.hypot(drag.otherX - drag.u, drag.otherY - drag.v)
        drag.radius = goal.orbitRadius
        moved = true
        windowButton.setPointerCapture(e.pointerId)
      }
      return
    }
    drag = { id: e.pointerId, u: e.clientX, v: e.clientY, lastX: 0, lastY: 0, ...goal }
    if (!fallback && !goal.pupil)
      hold = setTimeout(() => {
        if (!drag || moved) return
        moved = examine((2 * drag.u) / innerWidth - 1, 1 - (2 * drag.v) / innerHeight)
      }, 395)
    moved = false
    windowButton.setPointerCapture(e.pointerId)
  })
  on(windowButton, 'pointermove', (e) => {
    if (drag?.second) {
      if (e.pointerId === drag.second) {
        drag.otherX = e.clientX
        drag.otherY = e.clientY
      } else if (e.pointerId === drag.id) {
        drag.u = e.clientX
        drag.v = e.clientY
      } else return
      const d = Math.hypot(drag.otherX - drag.u, drag.otherY - drag.v)
      if (inspecting()) {
        view.scope.zoom(Math.log(Math.max(1, d) / Math.max(1, drag.pinch)))
        drag.pinch = d
      } else goal.orbitRadius = clamp((drag.radius * drag.pinch) / Math.max(1, d), 9.2, 155)
    } else if (drag && drag.id === e.pointerId) {
      const dx = (e.clientX - drag.u) / innerWidth,
        dy = (e.clientY - drag.v) / innerHeight
      if (!moved && Math.hypot(e.clientX - drag.u, e.clientY - drag.v) < 6) return
      moved = true
      clearTimeout(hold)
      glint(-1)
      if (inspecting()) {
        view.scope.orbit((dx - drag.lastX) * 3.91, (dy - drag.lastY) * 3.23)
        drag.lastX = dx
        drag.lastY = dy
      } else if (deep()) {
        goal.swivel = clamp(drag.swivel + dx * 3.6, -1.38, 1.38)
        selectRoom(drag.run - dy * 1.17)
      } else if (goal.pupil) {
        goal.slide = drag.slide - (dx + dy) * 5.2
        windowButton.classList.remove('over-plate')
      } else if (outside) {
        goal.pan = drag.pan - 5.34 * dx
        goal.tilt = clamp(drag.tilt + 3.38 * dy, -1.51, 1.51)
      } else if (!fallback && drag.distance < 0.094 && Math.abs(dx) > 0.054 && Math.abs(dx) > Math.abs(dy)) {
        drag.entry = dx < 0 ? 3 : 1
        peek(drag.entry, clamp(Math.abs(dx) * 1.6, 0, 0.78))
      } else {
        drag.entry = null
        goal.opening = 0
        if (drag.distance > 0.094) goal.turn = drag.turn + dx * tau * 1.3
        goal.x = clamp(drag.x - (drag.distance > 0.094 ? 0.8 : 3.5) * dx, -1.75, 1.75)
        goal.y = clamp(drag.y + 1.4 * dy, -0.84, 1.3)
        travel(drag.distance - dy * 0.58)
      }
    } else if (!drag && e.pointerType !== 'touch') {
      const px = (e.clientX * 2) / innerWidth - 1,
        py = 1 - (e.clientY * 2) / innerHeight
      if (inspecting()) return
      if (!goal.pupil && !deep()) glint(corner(px, py))
      windowButton.classList.toggle(
        'over-plate',
        !deep() &&
          outside &&
          (goal.pupil
            ? view?.hit(px, py) >= 0
            : state.destination === 1 && Math.hypot((px * innerWidth) / innerHeight, py) < 0.32),
      )
      if (reduceMotion.matches) return
      goal.x = (e.clientX / innerWidth - 0.5) * 2
      goal.y = (0.5 - e.clientY / innerHeight) * 2
      if (!outside && !fallback && !deep()) {
        const at = edge(goal.x, goal.y)
        const reach = clamp((Math.max(Math.abs(goal.x), Math.abs(goal.y)) - 0.72) / 0.255)
        peek(at, 0.24 * reach * reach)
      }
    }
    request()
  })
  on(windowButton, 'pointerleave', () => {
    glint(-1)
    if (drag || outside || deep()) return
    goal.opening = 0
    request()
  })
  on(windowButton, 'lostpointercapture', (e) => {
    if (!drag || (e.pointerId !== drag.id && e.pointerId !== drag.second)) return
    clearTimeout(hold)
    if (goal.pupil && moved) advanceSlide(0)
    if (drag.entry && !outside) {
      if (goal.opening > 0.26) orbit(drag.entry)
      else {
        goal.opening = 0
        request()
      }
    }
    drag = null
  })
  on(windowButton, 'click', (e) => {
    if (moved && e.detail) return
    const x = e.detail ? (e.clientX * 2) / innerWidth - 1 : 0
    const y = e.detail ? 1 - (e.clientY * 2) / innerHeight : 0
    const at = edge(x, y)
    if (goal.pupil) {
      const hit = e.detail ? (view?.hit(x, y) ?? -1) : currentSlide()
      if (hit >= 0) expose(hit)
      else advanceSlide(x < 0 ? -1 : 1)
    } else if (inspecting()) {
      if (e.shiftKey) retreat()
      else examine(x, y)
    } else if (deep()) {
      if (e.shiftKey) dive(-1)
      else if (
        Math.hypot(x * Math.max(1, innerWidth / innerHeight), y) < 0.235 ||
        !e.detail ||
        !examine(x, y)
      )
        dive()
    } else if (e.shiftKey) jump(selected - 1)
    else if (corner(x, y) >= 0) visit(corner(x, y))
    else if (outside && state.destination === 1 && Math.hypot((x * innerWidth) / innerHeight, y) < 0.32)
      enterEye()
    else if (outside) {
      const hit = view?.pick(x, y) ?? -1
      if (hit >= 0 && hit !== state.destination) orbit(hit)
      else if (at >= 0 && at !== state.destination) orbit(at)
      else if (state.destination === 4) visit(3)
      else orbit(state.destination + 1)
    } else if (!fallback && at >= 0) orbit(at)
    else if (selected === stops.length - 1) visit(0)
    else if (!fallback && selected === 1) orbit(0)
    else jump(selected + 1)
  })
  let lastStep = -Infinity
  on(
    windowButton,
    'wheel',
    (e) => {
      if (e.ctrlKey && !inspecting() && !deep()) return
      e.preventDefault()
      if (e.ctrlKey && deep() && !inspecting())
        examine((2 * e.clientX) / innerWidth - 1, 1 - (2 * e.clientY) / innerHeight)
      if (inspecting()) {
        if (view.scope.zoom(-e.deltaY * (e.ctrlKey ? 0.014 : e.deltaMode ? 0.16 : 0.0045)) === false)
          retreat()
        request()
        return
      }
      if (deep()) {
        goal.swivel = clamp(goal.swivel - e.deltaX * 0.0015, -1.38, 1.38)
        selectRoom(goal.run + clamp(e.deltaY * (e.deltaMode ? 0.012 : 0.00057), -0.238, 0.238))
        return
      }
      if (goal.pupil) {
        const along = Math.abs(e.deltaX) > Math.abs(e.deltaY) ? e.deltaX : e.deltaY
        if (e.timeStamp - lastStep > 135 && along !== 0) {
          lastStep = e.timeStamp
          advanceSlide(Math.sign(along))
        }
      } else if (outside) {
        goal.pan += e.deltaX * 0.0027
        scale(clamp(e.deltaY * (e.deltaMode ? 0.05 : 0.0013), -0.34, 0.34))
      } else if (goal.distance === 1 && e.deltaY > 0) {
        visit(0)
      } else if (!fallback && goal.distance === 0 && e.deltaY < 0) {
        orbit(0)
      } else {
        goal.opening = 0
        travel(goal.distance + clamp(e.deltaY * (e.deltaMode ? 0.009 : 0.00036), -0.091, 0.091))
      }
    },
    { passive: false },
  )
  on(canvas, 'webglcontextlost', (e) => {
    e.preventDefault()
    fallback = true
    view?.dispose()
    view = null
    canvas.hidden = true
    image.hidden = false
    availability()
    travel(goal.distance)
  })
  on(canvas, 'webglcontextrestored', async () => {
    image.src = reference.src
    image.classList.remove('wide')
    fallback = false
    await createView()
    if (disposed || !zone.open) return
    availability()
    if (deep()) request()
    else travel(goal.distance)
  })
  on(window, 'resize', request)
  on(document, 'visibilitychange', request)
  on(reduceMotion, 'change', request)
  on(window, 'pagehide', (e) => {
    if (e.persisted) return
    disposed = true
    clearTimeout(hold)
    cancelAnimationFrame(frame)
    events.abort()
    view?.dispose()
  })
  function route() {
    if (location.hash === '#zone' || outerIndex() >= 0 || roomIndex() >= 0) open(history.state?.stop)
    else if (zone.open) {
      if ($('frame').open) $('frame').close()
      zone.close()
    }
  }
  on(window, 'hashchange', route)
  route()
}
mountZone()
