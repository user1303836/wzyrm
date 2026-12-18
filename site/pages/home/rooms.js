const rooms = [
  { key: 'graft', name: 'Graft', shortcut: 'q', tint: 0xbafd76 },
  { key: 'prism', name: 'Prism', shortcut: 'e', tint: 0xff3225 },
  { key: 'gyre', name: 'Gyre', shortcut: 'c', tint: 0x538bff },
  { key: 'cistern', name: 'Cistern', shortcut: 'z', tint: 0x78efff },
]
const roomAt = (d) => ((Math.round(d) % rooms.length) + rooms.length) % rooms.length
const roomSpan = 32
const floodLevel = -1.72

function buildRoom(id) {
  const rand = chamberRandom(13591 + 11217 * id)
  const { part, face, bar, tile, surface, cable, bulb, radial, chisel, finish } = ironwork(rand, false, true)
  const chrome = 0,
    ink = 1,
    porcelain = 2,
    blue = 3,
    red = 4,
    glass = 5,
    gold = 6,
    moss = 7,
    leaf = 8,
    fire = 9,
    spectrum = 10,
    wall = 11,
    water = 12
  const az = v3(0, 0, 1)
  const side = (a) => radial(a + Math.PI * 0.5, 1)
  const view = (x, y, d) => v3(1.34 * d * x, 0.62 * d * y, -d)
  const arch = (t) => Math.max(0, Math.sin(Math.PI * t))
  function block(x, y, z, w, h, d, m) {
    tile(v3(x, y, z), v3(w * 0.5), v3(0, h * 0.5), v3(0, 0, d * 0.5), m)
  }
  function filament(points, r, m = chrome, n = 22, sides = 6) {
    const path = bez(points)
    cable((t) => path.getPoint(t), r, m, n, sides)
  }
  function ribs(n, fn) {
    for (let i = 0; i < n; i++) fn((tau * i) / n, i)
  }
  // Angular bays leave the optical axis open, including the bend into the next room.
  function hull(start, end, rx, ry, count, steps, noise, lo = 0, hi = tau) {
    const rows = []
    for (let j = 0; j <= steps; j++) {
      const s = j / steps
      const row = []
      for (let i = 0; i <= count; i++) {
        if (i === count && hi - lo === tau) {
          row.push(row[0])
          continue
        }
        const a = lo + ((hi - lo) * i) / count + 0.014 * Math.sin(i * 3 + j * 0.4)
        const r = 1 + noise * rand(-1, 1) + 0.15 * Math.sin(a * 4 - s * 6)
        const p = v3(
          rx * Math.cos(a) * r,
          ry * Math.sin(a) * r,
          -start - (end - start) * s + rand(-0.67, 0.67),
        )
        if (id === 3) p.y = Math.max(floodLevel, p.y)
        row.push(p)
        if (i && j) {
          const prev = rows[j - 1]
          face(prev[i - 1], prev[i], p, wall)
          face(prev[i - 1], p, row[i - 1], wall)
        }
      }
      rows.push(row)
    }
  }

  const titanium = 14,
    alloy = 15,
    ptfe = 16,
    opal = 17
  const bays = []
  const sink = (p, x, y, z, d, type = 0) => {
    const matrix = new T.Matrix4()
      .makeBasis(x, y, z)
      .scale(v3(d, d, d))
      .setPosition(p)
    bays.push({ matrix: matrix.toArray(), type })
  }
  function beam(start, end, width, material = titanium, facing = az) {
    const u = end.clone().sub(start)
    const dist = u.length()
    u.divideScalar(dist)
    const v = facing.clone().cross(u).normalize()
    const n = u.clone().cross(v).normalize()
    const count = Math.max(3, Math.min(32, Math.floor((dist / width) * 0.82)))
    const pitch = dist / count
    const p = (x, y = 0, z = 0) =>
      start
        .clone()
        .addScaledVector(u, x)
        .addScaledVector(v, width * y)
        .addScaledVector(n, width * z)
    function box(x, y, z, w, h, d, m) {
      tile(
        p(x, y, z),
        u.clone().multiplyScalar(w * 0.5),
        v.clone().multiplyScalar(width * h * 0.5),
        n.clone().multiplyScalar(width * d * 0.5),
        m,
      )
    }
    box(dist * 0.5, 0, -0.2, dist, 0.77, 0.27, ink)
    for (const sign of [-1, 1]) {
      box(dist * 0.5, 0.45 * sign, 0, dist, 0.11, 0.64, material)
      box(dist * 0.5, 0.516 * sign, -0.16, dist, 0.03, 0.21, ink)
      bar(p(0, sign * 0.51, 0.26), p(dist, sign * 0.51, 0.26), 0.038 * width, chrome, 8)
      bar(p(0, sign * 0.34, 0.15), p(dist, sign * 0.34, 0.15), 0.064 * width, sign === 1 ? alloy : ink, 8)
      bar(p(0, sign * 0.29, 0.04), p(dist, sign * 0.29, 0.04), 0.018 * width, sign === 1 ? blue : ptfe, 6)
    }
    const family = Math.floor(rand(0, 3))
    for (let i = 0; i < count; i++) {
      const a = (i + 0.5) * pitch
      const s = i % 2 ? -1 : 1
      const body = rand() < 0.28 ? ink : material
      box(a, 0, -0.028, pitch * 0.97, 0.7, 0.086, body)
      box(a - 0.474 * pitch, 0, 0.162, pitch * 0.046, 1.07, 0.44, alloy)
      box(a - 0.389 * pitch, 0, 0.144, pitch * 0.11, 0.65, 0.32, body)
      box(a + 0.34 * pitch, 0, 0.11, pitch * 0.18, 0.61, 0.274, ink)
      for (const sign of [-1, 1]) {
        bar(
          p(a - 0.39 * pitch, 0.21 * sign, 0.26),
          p(a - 0.39 * pitch, 0.21 * sign, 0.33),
          width * 0.044,
          chrome,
          6,
        )
        box(a + 0.33 * pitch, 0.204 * sign, 0.256, pitch * 0.16, 0.064, 0.06, material)
        bar(
          p(a - 0.28 * pitch, 0.301 * sign, 0.239),
          p(a + 0.19 * pitch, 0.301 * sign, 0.239),
          width * 0.028,
          chrome,
          6,
        )
      }
      box(a - 0.033 * pitch, 0, 0.077, pitch * 0.56, 0.504, 0.158, ink)
      const base = p(a - 0.033 * pitch, 0, 0.16)
      const axis = n.clone().multiplyScalar(width)
      bar(base.clone().addScaledVector(axis, -0.14), base, 0.213 * width, alloy, 10)
      if (i % 5 === 1) {
        box(a, 0.32 * s, 0.31, 0.56 * pitch, 0.093, 0.087, porcelain)
        box(a, 0, 0.25, 0.06 * pitch, 0.55, 0.088, chrome)
        bar(
          p(a - 0.27 * pitch, s * 0.31, 0.32),
          p(a + 0.24 * pitch, -s * 0.25, 0.27),
          width * 0.024,
          titanium,
          6,
        )
      }
      if (i % 3 === 2)
        box(a + 0.34 * pitch, 0, 0.252, 0.04 * pitch, 0.134, 0.026, id === 1 ? fire : id === 0 ? gold : blue)
      sink(base, u, v, n, 0.237 * width, (i + family) % 3)
    }
  }

  if (id === 0) {
    function blade(root, target, width, roll, lift, metal, fine = false) {
      const axis = target.clone().sub(root)
      const len = axis.length()
      const dir = axis.clone().normalize()
      const wing = az.clone().cross(dir).normalize().applyAxisAngle(dir, roll)
      const cross = dir.clone().cross(wing)
      const bend = rand(-0.33, 0.33),
        hook = rand(-0.86, 0.86),
        seed = rand()
      function ring(t) {
        const w = width * (0.002 + Math.pow(arch(t), 0.727) * (0.63 + 0.68 * t))
        const X = wing.clone().applyAxisAngle(dir, hook * (t - 0.52))
        const Y = dir.clone().cross(X)
        const spine = root
          .clone()
          .addScaledVector(axis, t)
          .addScaledVector(cross, lift * arch(t))
          .addScaledVector(wing, bend * width * arch(t))
        const slope = (Math.PI * lift * Math.cos(Math.PI * t)) / len
        return (a) => {
          const x = Math.cos(a),
            y = Math.sin(a)
          const crest = 1 - Math.abs(x)
          const h = 0.23 * crest + 0.079 * y + 0.064 * x * x + 0.038 * Math.sin(x * 8) * arch(t)
          const N = Y.clone()
            .addScaledVector(dir, -slope + 0.16 * (t - 0.57))
            .addScaledVector(
              X,
              0.32 * Math.sign(x) -
                0.19 * x -
                0.13 * Math.cos(x * 8) +
                (0.044 * x) / Math.max(0.02, Math.abs(y)),
            )
          const P = spine
            .clone()
            .addScaledVector(X, x * w)
            .addScaledVector(Y, h * w)
          return [P, N.normalize(), t * len, x * width]
        }
      }
      surface(fine ? 17 : 6, fine ? 16 : 8, ring, metal, seed)
      if (!fine) return
      cable(
        (t) => ring(t)(Math.PI * 0.5)[0],
        (t) => Math.max(0.001, 0.013 * width * (1 - t)),
        gold,
        14,
        6,
      )
      cable(
        (t) => ring(t)(0)[0],
        (t) => 0.009 * width * (1 - 0.84 * t),
        chrome,
        13,
        5,
      )
      for (let j = 0; j < 10; j++) {
        const t = 0.09 + j * 0.074
        for (const s of [-1, 1]) {
          const p = ring(t)(1.57)[0],
            q = ring(t + 0.13)(1.57 + s * 1.23)[0]
          bar(p, q, width * 0.004, seed < 0.55 ? moss : gold, 4, 0.0002)
        }
      }
    }
    function whorl(root, scale, count, show = 0) {
      const shift = rand(0, tau)
      ribs(count, (a, i) => {
        const b = a + shift + rand(-0.12, 0.12)
        const r = scale * rand(0.76, 1.17)
        const tip = root.clone().add(radial(b, r, scale * rand(-0.5, 0.51)))
        blade(
          root,
          tip,
          r * rand(0.12, 0.21),
          rand(-0.91, 0.85),
          r * rand(0.014, 0.16),
          i % 5 === 0 ? moss : leaf,
          show > i,
        )
      })
      bulb(root, scale * 0.049, ink, 8)
    }
    part('Canopy')
    hull(-0.7, 34, 10, 7.6, 26, 14, 0.25)
    for (let j = 0; j < 57; j++) {
      const a = rand(0, tau)
      const d = rand(4, 32)
      const p = radial(a, rand(5.9, 9.2), -d)
      p.y *= 0.78
      whorl(p, rand(1.4, 3.8), 7)
      if (j % 2)
        filament(
          [p, p.clone().add(radial(a - 1, 2, -1.3)), radial(a, 9.8, -d - 5)],
          0.073,
          j % 3 ? ink : gold,
          13,
        )
    }
    part('Espalier')
    beam(v3(-6, -4.7, -1.5), v3(-2.4, 6.4, -22), 0.78, ink)
    beam(v3(7.7, 6.8, -2), v3(3.7, -4.7, -19), 0.84, chrome)
    beam(v3(7, -5, -12), v3(-6, -1.9, -32), 0.74, ink)
    beam(v3(-5, 5.7, -16), v3(5, 2.5, -30), 0.94, titanium)
    ribs(39, (a, i) => {
      const spin = rand(-1.2, 1.2)
      const p = (t) => radial(a + t * spin, 5.48 + 0.94 * Math.sin(t * 8 + a), -t * 32)
      cable(
        p,
        i % 6 === 0 ? 0.16 : rand(0.012, 0.068),
        i % 5 === 0 ? chrome : i % 4 === 2 ? moss : ink,
        21,
        7,
      )
    })
    part('Rhizome')
    for (const [x, y, d, r] of [
      [-0.65, -0.184, 6, 1.93],
      [0.654, 0.27, 7.1, 2.81],
      [0.11, 0.67, 10, 2.76],
      [-0.44, 0.44, 8.2, 2.03],
      [0.48, -0.66, 8.5, 1.84],
      [-0.08, -0.814, 9.2, 1.58],
      [0.12, 0.1, 21.2, 1.81],
      [-0.22, -0.09, 16, 3.13],
      [0.21, 0.2, 13.2, 2.25],
    ]) {
      whorl(view(x, y, d), r, 9, 2)
    }
    part('Sepals')
    const heart = v3(0, 0, -8.2)
    for (const [x, y, d, w, a, h] of [
      [-0.306, 0.354, 6.76, 0.54, 0.17, 0.55],
      [-0.235, 0.518, 7.45, 0.54, -0.41, 0.56],
      [0.05, 0.417, 7.67, 0.63, 0.072, 0.53],
      [0.21, 0.013, 7.3, 0.42, -0.66, 0.34],
      [0.339, -0.52, 7.23, 0.83, 0.13, 0.37],
      [0.027, -0.728, 6.55, 0.83, 0.14, 0.56],
      [-0.246, -0.601, 6.63, 0.75, -0.25, 0.61],
      [-0.392, -0.249, 8, 0.47, -0.65, 0.37],
      [0.68, -1.61, 6, 1.11, -0.55, 0.16],
      [-0.4, 1.51, 4.96, 1.29, -0.3, 0.09],
    ]) {
      blade(heart, view(x, y, d), w, a, h, leaf, true)
    }
    for (const s of [1, -1]) {
      bar(heart, view(s * 1.22, s * 1.55, 3.7), 0.021, moss, 13, 0.18)
      bar(heart, view(s * 1.28, s * 1.51, 3.76), 0.023, chrome, 11, 0.051)
      filament(
        [
          heart,
          view(s * 0.12, s * 0.18, 8.2),
          view(s * 0.45, s * 0.43, 5.66),
          view(s * 1.18, s * 1.56, 4.12),
        ],
        0.012,
        gold,
      )
    }
    bulb(heart, 0.11, chrome, 16)
    ribs(21, (a, i) => {
      const p = heart.clone().add(radial(a, 0.131 + rand(0, 0.056), 0.036))
      bar(p, heart.clone().add(radial(a, 0.4 + rand(0, 0.27), 0.064)), 0.018, i % 3 ? gold : ink, 7, 0.004)
      bulb(p, 0.03, i % 4 ? chrome : opal, 7)
    })
  }

  if (id === 1) {
    part('Cleavage')
    hull(-1, 34, 10.5, 7.7, 20, 12, 0.21, -0.2, Math.PI + 0.24)
    for (let i = 0; i < 2; i++) {
      const s = i ? 1 : -1
      for (let j = 0; j < 21; j++) {
        const z = 0.91 - j * 1.62,
          x = s * (6.6 + 1.25 * Math.sin(j * 0.47)),
          h = rand(5.8, 10.54)
        block(x, h * 0.5 - 2.5, z, 1.2, h, 1.57, wall)
        block(x - s * 0.63, h * 0.5 - 2.38, z, 0.164, h * 0.95, 1.33, j % 3 ? ink : titanium)
        for (let b = 0; b < 13; b++) {
          const y = rand(-1.94, h - 2.8)
          block(
            x - s * 0.77,
            y,
            z + rand(-0.49, 0.49),
            rand(0.14, 0.27),
            rand(0.048, 1.28),
            rand(0.038, 0.58),
            b % 5 ? wall : ink,
          )
        }
        if (j % 2) bar(v3(s * 4.8, -2.6, z + 0.68), v3(x - s * 2, 7, z - 4), rand(0.06, 0.34), ink, 8)
      }
      for (let j = 0; j < 290; j++) {
        const base = v3(s * rand(4.7, 7.9), rand(-2.6, 6.9), -rand(0.51, 32))
        const b = base.clone().add(v3(-s * rand(0.09, 1.38), rand(-1.29, 1.76), rand(-2.3, 2.65)))
        chisel(
          base,
          b,
          rand(0.036, 0.54),
          rand(0.035, 0.73),
          rand(0, tau),
          [wall, glass, chrome, ink, spectrum][j % 5],
        )
      }
    }
    part('Tempered')
    for (let j = 0; j < 11; j++) {
      const x = (j - 5) * 1.17
      for (let i = 0; i < 24; i++) {
        const z = -i * 1.43
        block(x, -2.77 + rand(-0.018, 0.018), z, 1.158, 0.16, 1.412, j % 4 === 0 ? glass : wall)
        if (i % 3 === 0) block(x - 0.564, -2.677, z, 0.021, 0.047, 1.32, j % 2 ? chrome : spectrum)
      }
      if (j % 2 === 0) bar(v3(x, -2.61, 1), v3(x, -2.61, -32), 0.03, chrome, 7)
    }
    part('Interferometer')
    for (const sign of [-1, 1]) {
      for (let j = 0; j < 4; j++) {
        const z = -2 - j * 8
        beam(
          v3(sign * 4.6, -2.68, z),
          v3(sign * (j % 2 ? 2.6 : 5.3), 6, z - 3),
          0.51 + rand(0, 0.44),
          j % 2 ? ink : titanium,
          v3(-sign * 0.74, 0, 1),
        )
        beam(v3(sign * 5.73, 4.61, z + 0.6), v3(sign * 3.3, 4.8, z - 7.6), 0.47, ink)
        bar(v3(sign * 5.1, 4.5, z), v3(sign * 1.74, -2.66, z - 6.1), 0.062, chrome, 9)
        for (let i = 0; i < 11; i++) {
          const x = rand(3.58, 5.4)
          bar(
            v3(sign * x, -2.68, z - rand(0.04, 3.76)),
            v3(sign * x * 0.8, rand(5.3, 7), z - 4.6),
            rand(0.009, 0.048),
            i % 2 ? chrome : glass,
            6,
          )
        }
      }
    }
    for (let i = 0; i < 58; i++) {
      const z = rand(-32, 0)
      const x = rand(2.33, 7.6)
      bar(
        v3(x, rand(2, 7), z),
        v3(-x, rand(2, 6), z + rand(-4, 4)),
        i % 4 ? 0.026 : 0.11,
        i % 5 ? ink : chrome,
        7,
      )
    }
    part('Diode')
    const center = v3(2.62, -0.63, -14.74)
    function tri(j, r, z) {
      return center.clone().add(radial(Math.PI * 0.53 + (j * tau) / 3, r, z))
    }
    for (let j = 0; j < 3; j++) {
      const a = tri(j, 2.49, 0),
        b = tri(j + 1, 2.49, 0)
      face(a, b, center.clone().add(v3(-0.09, 0.37, 1.15)), red, 0.18 * j + 0.31)
      face(a, b, center.clone().add(v3(0, 0, -3.4)), red)
      for (const k of [0.96, 1, 1.16, 1.41, 1.45]) {
        const from = tri(j, 2.49 * k, k === 0.96 ? 0.061 : 0)
        const to = tri(j + 1, 2.49 * k, k === 0.96 ? 0.061 : 0)
        bar(
          from,
          to,
          k === 1 ? 0.048 : k === 1.41 ? 0.071 : 0.015,
          k <= 1 ? fire : k === 1.16 ? glass : ink,
          8,
        )
      }
      bar(a, center.clone().add(v3(-0.09, 0.37, 1.15)), 0.009, fire, 5)
      bar(tri(j, 2.49, 0), tri(j, 6, -15), 0.049, ink, 8)
    }
    bar(view(-1.14, 1.2, 2.8), center, 0.069, fire, 11, 0.013)
    bar(view(0.34, 1.84, 4.2), tri(0, 2.49, 0), 0.021, opal, 7, 0.008)
    bar(view(-0.68, 1.14, 5.4), tri(0, 2.49, 0), 0.018, opal, 7, 0.008)
    bar(view(0.18, 1.5, 4.01), tri(0, 2.49, 0), 0.082, ink, 9, 0.018)
    bulb(center.clone().add(v3(-0.47, 3.04, 0.2)), 0.09, porcelain, 11)
    ribs(63, (a, i) => {
      const p = center.clone().add(radial(a, rand(2.95, 4.72), rand(-0.78, 0.03)))
      const q = p.clone().add(radial(a + 0.36, rand(0.15, 1.1), rand(-0.81, 1.2)))
      chisel(p, q, 0.056, 0.082, a, i % 4 ? glass : chrome)
    })
  }

  if (id === 2) {
    part('Flywheel')
    hull(-0.5, 33, 12.1, 7.45, 24, 13, 0.31)
    ribs(12, (a, i) => {
      const z = rand(-10, -0.15)
      beam(
        radial(a, rand(6.04, 9.4), z),
        radial(a + 0.9, rand(3.8, 6.16), z - 19.7),
        rand(0.55, 1.24),
        i % 3 ? ink : alloy,
        radial(a + 3.14, 0.9, 1.1),
      )
    })
    for (let i = 0; i < 834; i++) {
      const a = rand(0, tau),
        d = rand(2.67, 32)
      const p = radial(a, rand(5.9, 9.83), -d)
      const t = radial(a + 0.47, rand(4.23, 7.8), -d + rand(-2.1, 2.2))
      chisel(
        p,
        t,
        rand(0.03, 0.49),
        rand(0.036, 0.98),
        rand(0, tau),
        [ink, chrome, alloy, glass, wall, wall, spectrum][i % 7],
      )
    }
    part('Baleen')
    function coil(a, start, end, radius, fall = 0) {
      return (t) => {
        const phi = a + t * (4.12 + fall) + Math.sin(t * 6.2 + a) * 0.12
        const r = radius * (1 - 0.53 * t) * (0.93 + 0.13 * Math.sin(2 * phi - t))
        const x = r * Math.cos(phi) * 1.48 + 0.17 * Math.cos(4 * t) + 0.83 * (1 - t)
        const y = r * Math.sin(phi) - 0.22 - Math.sin(t * 8.3) * 0.16
        return v3(x, y, -start - (end - start) * t + 0.68 * Math.sin(phi * 2.1))
      }
    }
    ribs(21, (a, i) => {
      const c = coil(a, rand(0.2, 3), rand(27, 34), rand(4.4, 6.8), rand(-1, 2.61))
      cable(c, (t) => 0.008 + arch(t) * (i % 3 ? 0.017 : 0.085), i % 7 ? chrome : i % 2 ? opal : blue, 41, 6)
    })
    part('Vane')
    ribs(11, (a, i) => {
      const radius = rand(4.4, 6.9),
        start = rand(-2, 7)
      const path = coil(a, start, rand(28, 35), radius, rand(0.42, 3.2))
      const w = rand(0.46, 1.28)
      cable(
        path,
        (t) => 0.085 + w * (1 - t * 0.65) * (0.6 + 0.4 * arch(t)),
        i % 3 ? ink : i % 2 ? blue : chrome,
        63,
        11,
        (t) => t * 5.6 + i,
        0.29,
      )
      const n = rand(-0.47, 0.53)
      for (let j = 0; j < 3; j++) {
        const offset = n + j * 0.063
        cable(
          (t) => path(t).add(radial(a + 4.3 * t, offset, 0.29)),
          j === 0 ? 0.064 : 0.012,
          j === 0 ? (i % 4 ? ink : chrome) : i % 3 ? chrome : blue,
          53,
          6,
        )
      }
    })
    part('Sounding')
    const lip = (dx, dy, dz) => (t) => {
      const a = -1.07 + 9.71 * t
      const r = 6.87 * Math.pow(1 - t, 1.56) + 1.21
      return v3(
        Math.cos(a) * (1.36 * r + dx) + 0.9 * (1 - t),
        Math.sin(a) * (r + dy) - 0.57,
        -5.38 - dz - 17.1 * t * t - 0.69 * Math.sin(a),
      )
    }
    for (let j = 0; j < 8; j++) {
      const width = [0.89, 0.31, 0.29, 0.084, 0.134, 0.043, 0.096, 0.038][j]
      const offset = [0, 1.04, -0.97, 1.61, -1.19, 0.89, 1.44, 0.62][j]
      const path = lip(offset, offset, -0.5 + Math.sin(j * 3) * 0.69)
      cable(
        path,
        (t) => width * (1 - 0.7 * t),
        [ink, ink, chrome, blue, ink, alloy, chrome, glass][j],
        94,
        j ? 9 : 18,
        (t) => t * 7.4 + 0.8,
        j === 0 ? 0.61 : 0.93,
      )
    }
  }

  if (id === 3) {
    const level = floodLevel
    part('Glasshouse')
    hull(-1, 33, 13, 10.31, 21, 9, 0.12, -0.14, Math.PI + 0.14)
    for (let i = 0; i < 29; i++) {
      const z = 2 - i * 1.17
      block(-9.4, 3.7, z, 0.085, 10.84, 1.16, wall)
      block(9.6, 3.7, z, 0.077, 10.84, 1.16, i < 15 ? porcelain : wall)
      if (i % 2 === 0) block(0.6, 8, z, 18, 0.06, 0.6, glass)
    }
    part('Orangerie')
    for (const x of [-6.3, 4.42, 7.36]) {
      for (let j = 0; j < 5; j++) {
        const z = 3.72 - j * 7.1
        const y = rand(3.15, 6.92)
        const p = v3(x, level, z)
        for (let i = 0; i < 11; i++) {
          const t = i / 11
          const a = v3(x + Math.sin(i * 0.86) * 0.09, level, z - t * 7.1)
          const end = v3(a.x, y + 0.16 * Math.sin(t * 6), a.z)
          bar(a, end, i % 5 === 0 ? 0.127 : i % 3 ? 0.037 : 0.017, i % 3 ? chrome : glass, 10)
          for (let k = 0; k < 4; k++) {
            const start = a.clone().lerp(end, k * 0.26)
            bar(start, start.clone().add(v3(0, 0.074)), i % 5 ? 0.054 : 0.178, k % 2 ? ink : chrome, 8)
          }
          if (i % 2 === 0) {
            const x1 = x + 0.13
            block(x1, (y + level) * 0.5, a.z, 0.027, y - level, 0.51, j % 2 ? glass : wall)
          }
        }
        beam(p, v3(x, y + 0.43, z), 0.44, x > 5 ? ink : chrome, v3(-x * 0.18, 0, 0.73))
        beam(v3(x, y, z), v3(x, y, z - 7.1), 0.39, ink, v3(-x, -1, 0))
        for (const h of [level + 0.04, 0.53, y - 0.37, y + 0.2]) {
          bar(v3(x, h, z), v3(x, h, z - 7.1), 0.043, chrome, 9)
        }
      }
    }
    part('Reservoir')
    for (let i = 0; i < 9; i++) {
      const z = -30 + 3.8 * i
      bar(v3(-9, 6, z), v3(9, 6, z), 0.139, ink, 11)
      bar(v3(-10, 5.8, z), v3(9, 5.8, z), 0.032, chrome, 7)
      const h = rand(3.44, 7)
      const x = i % 2 === 0 ? 2.55 : -3.8
      const a = v3(x, level, z)
      block(x, h * 0.5 + level, z, 0.21, h, 0.18, ink)
      block(x + 0.16, h * 0.5 + level, z, 0.06, h, 0.16, chrome)
      block(x - 0.16, h * 0.5 + level, z, 0.043, h, 0.23, chrome)
      for (let k = 0; k < 4; k++) {
        const y = level + 0.5 * k + 0.07
        block(x, y, z, 1.01 - k * 0.088, 0.265, 0.7, k % 2 ? glass : ink)
        block(x, y + 0.17, z, 1.06 - k * 0.088, 0.053, 0.76, alloy)
      }
      const radius = Math.abs(x) + rand(0.34, 1.4)
      const rail = (t) =>
        v3(
          -radius * Math.cos(t * Math.PI),
          level + Math.pow(arch(t), 0.36) * (h - level),
          z - 1.05 * Math.cos(Math.PI * t),
        )
      for (let j = 0; j < 3; j++)
        cable(
          (t) => rail(t).add(v3(0, 0, -0.27 * j)),
          j === 0 ? 0.193 : 0.032,
          j === 0 ? chrome : j === 1 ? glass : ink,
          28,
          10,
        )
      if (i % 3 === 2) bar(a, v3(x + 0.53, 6, z - 0.24), 0.039, alloy, 9)
    }
    part('Chroma')
    for (let j = 0; j < 8; j++) {
      const a = v3(j % 3 === 2 ? 6 : -6.1, rand(0.06, 4.1), -rand(3, 29))
      const rot = rand(0.19, 0.8),
        r = rand(2.6, 5.1)
      ribs(14, (phi, i) => {
        const end = a.clone().add(radial(phi + rot, r * rand(0.66, 1.13), rand(-1.61, 1.61)))
        end.x = Math.sign(a.x) * Math.max(1.88, Math.abs(end.x))
        end.y = Math.max(level + 0.19, end.y)
        const width = rand(0.49, 0.91)
        const tangent = side(phi + rot)
        const rise = rand(0.074, 0.51)
        const line = (t) =>
          a
            .clone()
            .lerp(end, t)
            .addScaledVector(tangent, rise * arch(t))
            .addScaledVector(az, 0.68 * arch(t))
        cable(
          line,
          (t) => 0.009 + width * arch(t),
          [spectrum, blue, ink, spectrum, glass, opal][i % 6],
          13,
          6,
          (t) => t * 1.3 + phi,
          0.143,
          i / 14,
        )
      })
    }
  }
  part('Coupling')
  const pinch = id === 3 || id === 2 ? 1.72 : 2.51
  const throat = (a, d, r) => {
    const b = a + 0.183 * Math.sin(d * 0.61 + a * 2)
    const y = 3.95 * Math.sin(b) + (id === 3 || id === 2 ? 0.61 : 0.39)
    return v3(Math.cos(b) * 4.63 * r, Math.max(-pinch, y) * r, -d)
  }
  const profile = [
    [24.7, 4.21],
    [27, 2.84],
    [28.8, 1.51],
    [30.03, 0.91],
    [30.51, 0.93],
    [31.89, 1.18],
    [33.7, 2.1],
    [36.5, 4.61],
  ]
  ribs(46, (a, i) => {
    const b = a + tau / 46
    let prev
    for (const [d, r] of profile) {
      const x = throat(a, d, r),
        y = throat(b, d, r)
      if (prev) {
        const kind = i % 7 === 2 ? glass : i % 3 === 2 ? wall : id === 0 ? leaf : ink
        face(prev[0], prev[1], x, kind)
        face(prev[1], y, x, kind)
        if (i % 2 === 0) bar(prev[0], x, rand(0.013, 0.068), i % 8 ? chrome : titanium, 6)
      }
      prev = [x, y]
    }
    const u = throat(a, 30.14, 0.907),
      v = throat(b, 30.14, 0.907)
    bar(u, v, 0.143, ink, 8)
    const light = [gold, fire, blue, chrome][id]
    bar(throat(a, 29.92, 0.9), throat(b, 29.92, 0.9), 0.018, i % 4 === 0 ? ink : light, 6)
    if (i % 5) {
      const p = throat(a, rand(27.2, 29.24), rand(1.22, 2.01))
      const q = throat(a + 0.097, 30.47, 0.93)
      chisel(p, q, rand(0.12, 0.41), rand(0.16, 0.5), a, i % 3 === 0 ? alloy : ink)
      for (let j = 0; j < 5; j++) {
        const o = q.clone().lerp(p, (j + 1) / 9)
        bar(o, o.clone().add(radial(a + 0.88, 0.32)), 0.046, i % 2 ? chrome : ink, 6)
      }
    }
  })

  if (id === 3) {
    const level = floodLevel
    part('Sluice')
    // A second set of arches is reflected below the lip. Only this mesh lies on the liquid.
    face(v3(-11, level, 1), v3(11, level, 1), v3(11, level, -33), water, 0.25, v3(-11, level, -33))
  }
  return { shapes: finish(id === 3 ? floodLevel : undefined), bays }
}
