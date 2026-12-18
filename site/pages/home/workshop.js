function instrument(type) {
  const rand = chamberRandom(6029 + type * 1879)
  const { part, face, bar, tile, bulb, surface, cable, radial, finish } = ironwork(rand, false, true)
  const chrome = 0,
    ink = 1,
    enamel = 2,
    blue = 3,
    glass = 5,
    copper = 6,
    film = 10,
    titanium = 14,
    aluminium = 15,
    sleeve = 16,
    signal = 18
  const axisY = v3(0, 1)
  const colors = [titanium, ink, aluminium, copper, enamel, film],
    paint = [ink, enamel, titanium, ink, blue, chrome]
  function circle(n, fn, offset = 0) {
    for (let i = 0; i < n; i++) fn((tau * i) / n + offset, i)
  }
  function sector(a, r, z, u, v, h, m) {
    tile(radial(a, r, z), radial(a, u * 0.5), radial(a + Math.PI * 0.5, v * 0.5), v3(0, 0, h * 0.5), m)
  }
  function pad(x, y, z, w, h, d, m) {
    tile(v3(x, y, z), v3(w * 0.5), v3(0, h * 0.5), v3(0, 0, d * 0.5), m)
  }
  function pipe(a, b, r, m, edges = 7) {
    bar(point(a), point(b), r, m, edges)
  }
  function loop(r, z, w, m, steps = 36, center = v3()) {
    surface(
      steps,
      6,
      (t) => {
        const a = t * tau
        const origin = radial(a, r, z).add(center)
        return (b) => {
          const n = radial(a, Math.cos(b), Math.sin(b))
          return [origin.clone().addScaledVector(n, w), n, a * r, b * w]
        }
      },
      m,
    )
  }
  // Turned parts are cut from a profile, including the inside wall of each open bore.
  function lathe(profile, m, divs = 32, center = v3()) {
    const seed = rand()
    for (let i = 1; i < profile.length; i++) {
      const [a, z] = profile[i - 1],
        [b, w] = profile[i]
      surface(
        1,
        divs,
        (t) => (phi) => [
          radial(phi, a + (b - a) * t, z + (w - z) * t).add(center),
          radial(phi, w - z, a - b).normalize(),
          phi * (a + b) * 0.5,
          a + (b - a) * t + z + (w - z) * t,
        ],
        m,
        seed,
      )
    }
  }
  function collar(inside, outside, lo, hi, m, steps = 30) {
    const bevel = Math.min((outside - inside) * 0.21, (hi - lo) * 0.21, 0.022)
    lathe(
      [
        [outside, lo],
        [outside, hi - bevel],
        [outside - bevel, hi],
        [inside + bevel, hi],
        [inside, hi - bevel],
        [inside, lo],
      ],
      m,
      steps,
    )
  }
  function fastener(p, r, n = 6) {
    const z = p.z
    const origin = v3(p.x, p.y, 0)
    lathe(
      [
        [r, z],
        [r, z + r * 0.24],
        [r * 0.81, z + r * 0.38],
        [r * 0.55, z + r * 0.38],
        [r * 0.52, z + r * 0.31],
      ],
      aluminium,
      12,
      origin,
    )
    lathe(
      [
        [r * 0.52, z + r * 0.31],
        [r * 0.5, z + r * 0.075],
        [0, z + r * 0.075],
      ],
      ink,
      n,
      origin,
    )
  }
  function plait(path, w, n = 6, laps = 2) {
    const count = 20 * laps
    const links = []
    let across = axisY.clone()
    for (let j = 0; j <= count; j++) {
      const t = j / count
      const u = path(Math.min(1, t + 0.001))
        .sub(path(Math.max(0, t - 0.001)))
        .normalize()
      across = across.clone().addScaledVector(u, -u.dot(across)).normalize()
      links.push([path(t), across, u.clone().cross(across)])
    }
    cable(path, w * 0.76, ink, count / 2, 8)
    for (const sign of [-1, 1])
      circle(n, (a, k) => {
        const points = links.map(([p, x, y], j) => {
          const angle = a + (sign * tau * laps * j) / count
          const d = w * (1 + sign * 0.113 * Math.cos(n * angle))
          return p
            .clone()
            .addScaledVector(x, d * Math.cos(angle))
            .addScaledVector(y, d * Math.sin(angle))
        })
        const c = new T.CatmullRomCurve3(points)
        cable((t) => c.getPoint(t), w * 0.134, k === 3 ? copper : sign < 0 ? titanium : chrome, count, 4)
      })
  }
  part('Seat')
  lathe(
    [
      [0.986, -0.07],
      [1, 0.052],
      [0.947, 0.118],
      [0.829, 0.135],
      [0.803, 0.048],
    ],
    colors[type],
    20,
  )
  lathe(
    [
      [0.864, 0.054],
      [0.81, 0.098],
      [0.332, 0.099],
      [0.29, 0.024],
      [0.102, 0.023],
    ],
    ink,
    24,
  )
  circle(6, (a, i) => sector(a, 0.697, 0.134, 0.221, 0.174, 0.062, i % 2 ? colors[type] : chrome))
  lathe(
    [
      [0.462, 0.132],
      [0.404, 0.194],
      [0.194, 0.194],
      [0.168, 0.046],
    ],
    type === 1 ? titanium : chrome,
    24,
  )
  lathe(
    [
      [0.25, 0.199],
      [0.212, 0.2],
    ],
    type === 0 ? signal : type === 1 ? copper : glass,
    48,
  )
  part('Casing')
  collar(0.79, 0.828, 0.096, 0.172, ink, 42)
  collar(0.614, 0.661, 0.065, 0.179, paint[type], 40)
  collar(0.529, 0.602, 0.128, 0.169, aluminium, 36)
  collar(0.349, 0.407, 0.16, 0.211, titanium, 42)
  collar(0.149, 0.171, 0.052, 0.192, ink, 28)
  lathe(
    [
      [0.149, 0.068],
      [0.116, 0.059],
      [0.0, 0.059],
    ],
    ink,
  )
  loop(0.527, 0.155, 0.012, type === 2 ? sleeve : copper)
  circle(type === 2 ? 24 : 12, (a, i) => {
    sector(a, 0.896, 0.135, 0.109, type === 1 ? 0.213 : 0.074, 0.039, i % 2 ? titanium : paint[type])
    if (i % 2 === 0) sector(a, 0.973, 0.093, 0.045, 0.064, 0.06, ink)
    sector(a, 0.714, 0.137, 0.153, 0.023, 0.05, i % 2 ? copper : ink)
    sector(a, 0.464, 0.154, 0.022, 0.035, 0.053, i % 4 ? enamel : signal)
  })
  if (type === 0)
    circle(
      3,
      (a) => {
        sector(a, 0.715, 0.209, 0.416, 0.184, 0.073, ink)
        sector(a, 0.732, 0.257, 0.31, 0.143, 0.041, titanium)
        sector(a, 0.706, 0.284, 0.127, 0.106, 0.015, glass)
      },
      0.51,
    )
  if (type === 1)
    for (const s of [-1, 1]) {
      const x = s * 0.381
      pad(x, 0, 0.225, 0.204, 0.98, 0.092, ink)
      pad(x, 0, 0.28, 0.191, 0.78, 0.039, copper)
      pipe([x, -0.579, 0.292], [x, 0.579, 0.292], 0.106, ink, 18)
      for (const d of [-1, 1]) {
        pad(x, d * 0.456, 0.279, 0.233, 0.149, 0.189, titanium)
        pad(x, d * 0.389, 0.308, 0.246, 0.028, 0.133, sleeve)
        pad(x, d * 0.332, 0.298, 0.245, 0.021, 0.162, signal)
        fastener(v3(x, d * 0.463, 0.372), 0.047)
        pipe([x + 0.129 * d, -0.49, 0.28], [x + 0.129 * d, 0.49, 0.28], 0.018, chrome)
        pad(0, 0.343 * d, 0.22, 0.61, 0.127, 0.076, aluminium)
        pad(0, 0.343 * d, 0.266, 0.492, 0.066, 0.031, ink)
        for (let j = -7; j <= 7; j++)
          pad(j * 0.028, 0.343 * d, 0.293, 0.012, 0.047, 0.018, j % 4 ? chrome : signal)
      }
      pad(s * 0.63, 0, 0.198, 0.27, 1.22, 0.072, titanium)
      pad(s * 0.63, 0, 0.24, 0.219, 1.04, 0.019, ink)
      for (const k of [-0.076, 0.076])
        pipe([s * 0.63 + k, -0.547, 0.26], [s * 0.63 + k, 0.547, 0.26], 0.047, sleeve, 12)
    }
  if (type === 2)
    circle(
      5,
      (a) => {
        const c = radial(a, 0.749, 0.194)
        lathe(
          [
            [0.158, 0.142],
            [0.156, 0.229],
            [0.128, 0.265],
            [0.102, 0.261],
            [0.099, 0.179],
          ],
          titanium,
          14,
          v3(c.x, c.y),
        )
        bulb(c, v3(0.098, 0.098, 0.106), glass, 12)
        loop(0.086, 0.239, 0.015, film, 20, v3(c.x, c.y))
        bulb(c.clone().add(v3(0, 0, 0.084)), 0.032, signal, 6)
      },
      0.2,
    )
  if (type === 4) {
    // The stator and floating shuttle have interleaving teeth.
    for (const sign of [-1, 1]) {
      const x = sign * 0.458
      pad(x, 0, 0.254, 0.086, 0.596, 0.092, enamel)
      pad(x, 0, 0.308, 0.063, 0.535, 0.016, ink)
      for (const direction of [-1, 1]) {
        pad(sign * 0.345, direction * 0.295, 0.259, 0.306, 0.072, 0.081, aluminium)
        pad(sign * 0.346, direction * 0.295, 0.305, 0.271, 0.016, 0.015, signal)
        fastener(v3(x, direction * 0.242, 0.316), 0.028)
      }
      for (let j = 0; j < 17; j++) {
        const y = (j - 8) * 0.026
        pad(sign * 0.374, y, 0.292, 0.14, 0.009, 0.042, titanium)
        pad(sign * 0.378, y, 0.313, 0.127, 0.006, 0.006, copper)
      }
    }
  }
  part('Rotor')

  if (type === 1) {
    for (const s of [-1, 1]) {
      const x = s * 0.381
      for (let j = 0; j < 4; j++) {
        const coil = (t) =>
          v3(
            x + Math.cos(tau * t * 6) * 0.103,
            -0.332 + j * 0.163 + 0.159 * t,
            0.292 + Math.sin(tau * t * 6) * 0.103,
          )
        cable(coil, 0.014, j % 2 ? copper : aluminium, 61, 6)
      }
      pad(0, s * 0.229, 0.254, 0.386, 0.047, 0.074, ink)
      pad(0, s * 0.229, 0.299, 0.261, 0.016, 0.041, signal)
    }
  } else if (type === 2) {
    circle(3, (a, i) => {
      const axis = radial(a, 0.383, 0.246)
      lathe(
        [
          [0.174, 0.211],
          [0.174, 0.294],
          [0.15, 0.319],
          [0.139, 0.319],
          [0.135, 0.241],
        ],
        ink,
        22,
        v3(axis.x, axis.y),
      )
      bulb(axis, v3(0.138, 0.138, 0.138), i === 0 ? film : glass, 15)
      loop(0.138, 0.302, 0.017, chrome, 27, v3(axis.x, axis.y))
      loop(0.089, 0.351, 0.007, i % 2 ? signal : copper, 24, v3(axis.x, axis.y))
      sector(a + 0.86, 0.382, 0.227, 0.301, 0.167, 0.064, enamel)
      sector(a + 0.86, 0.381, 0.26, 0.257, 0.061, 0.028, titanium)
      sector(a + 0.86, 0.381, 0.28, 0.119, 0.019, 0.011, signal)
      for (let j = 0; j < 8; j++)
        sector(a + 0.47 + j * 0.079, 0.517, 0.277, 0.071, 0.019, 0.069, j % 3 ? ink : chrome)
    })
    collar(0.184, 0.213, 0.191, 0.238, chrome, 40)
  } else if (type === 3) {
    collar(0.484, 0.548, 0.194, 0.241, titanium, 54)
    collar(0.188, 0.22, 0.189, 0.243, ink, 38)
    circle(9, (a, i) => {
      const pivot = radial(a, 0.507, 0.257)
      const hinge = radial(a + 0.293, 0.401, 0.308)
      const tip = radial(a + 0.216, 0.207, 0.267)
      const heel = radial(a + 0.475, 0.362, 0.301)
      sector(a, 0.504, 0.245, 0.086, 0.11, 0.047, ink)
      sector(a + 0.212, 0.26, 0.232, 0.113, 0.064, 0.06, aluminium)
      pipe(pivot, hinge, 0.021, titanium)
      pipe(hinge, heel, 0.026, copper)
      pipe(hinge, tip, 0.013, chrome)
      face(heel, hinge, tip, i % 3 ? film : enamel, rand(), radial(a + 0.359, 0.227, 0.253))
      fastener(pivot.clone().add(v3(0, 0, 0.012)), 0.035)
      bulb(hinge, 0.038, ink, 8)
      fastener(hinge.clone().add(v3(0, 0, 0.03)), 0.024)
      bulb(tip, 0.016, signal, 6)
      cable(
        (t) => radial(a + 0.042 - t * 0.26, 0.469 - 0.146 * t, 0.247 + 0.078 * Math.sin(Math.PI * t)),
        0.006,
        copper,
        12,
        5,
      )
    })
  } else if (type === 4) {
    for (const sign of [-1, 1]) {
      const x = sign * 0.235
      pad(x, 0, 0.27, 0.052, 0.485, 0.092, ink)
      pad(x, 0, 0.325, 0.023, 0.441, 0.024, signal)
      for (let j = 0; j < 16; j++) {
        const y = (j - 7.5) * 0.026
        pad(sign * 0.328, y, 0.293, 0.143, 0.009, 0.041, copper)
      }
      pad(0, sign * 0.235, 0.264, 0.494, 0.051, 0.078, titanium)
      for (let j = 0; j < 5; j++) {
        const y = sign * (0.269 + j * 0.037)
        pad(0, y, 0.279, 0.351, 0.011, 0.039, j % 2 ? ink : chrome)
        pad(0.169 * (j % 2 ? 1 : -1), y + 0.015 * sign, 0.278, 0.013, 0.04, 0.039, copper)
      }
      pad(0, sign * 0.475, 0.266, 0.424, 0.073, 0.086, ink)
      for (let j = -8; j <= 8; j++)
        pad(j * 0.021, sign * 0.475, 0.318, 0.014, 0.034, 0.021, j % 3 ? aluminium : signal)
    }
  } else if (type === 5) {
    collar(0.483, 0.536, 0.183, 0.248, ink, 48)
    loop(0.46, 0.233, 0.013, film, 48)
    circle(15, (a, i) => {
      const bloom = (t) =>
        radial(a + t * 1.61, 0.534 - 0.431 * t, 0.232 + 0.112 * t + 0.116 * Math.sin(Math.PI * t))
      cable(
        bloom,
        (t) => 0.013 + 0.021 * Math.sin(Math.PI * t),
        i % 3 ? chrome : film,
        22,
        6,
        (t) => t * 2.4,
        0.32,
      )
      cable(
        (t) =>
          radial(a + 0.06 + t * 1.61, 0.518 - 0.42 * t, 0.239 + 0.112 * t + 0.134 * Math.sin(Math.PI * t)),
        0.0038,
        i % 3 ? copper : signal,
        21,
        4,
      )
      sector(a, 0.508, 0.244, 0.077, 0.053, 0.041, aluminium)
      bulb(bloom(0.93), 0.024, i % 3 ? glass : signal, 8)
    })
    bulb(v3(0, 0, 0.276), v3(0.137, 0.137, 0.146), glass, 24)
    loop(0.107, 0.365, 0.012, titanium)
    loop(0.044, 0.411, 0.007, signal)
    bulb(v3(0, 0, 0.403), 0.034, film, 10)
  } else {
    const count = 27
    circle(count, (a, i) => {
      const outer = radial(a, 0.542, 0.227)
      const inner = radial(a + 0.202, 0.263, 0.237)
      const end = radial(a + tau / count, 0.53, 0.192)
      const tip = radial(a + 0.266, 0.279, 0.225)
      const m = i % 4 ? paint[type] : i % 8 ? chrome : aluminium
      face(outer, inner, tip, m, rand(), end)
      face(end, tip, outer.clone().add(v3(0, 0, -0.068)), ink)
      sector(a, 0.53, 0.209, 0.029, 0.042, 0.069, i % 2 ? titanium : ink)
      if (i % 3 === 0) sector(a, 0.314, 0.239, 0.094, 0.014, 0.011, i % 6 ? copper : chrome)
    })
    collar(0.259, 0.289, 0.202, 0.244, type === 0 ? ink : aluminium, 42)
    loop(0.44, 0.209, 0.008, chrome)
  }

  part('Jewel')
  circle(142, (a, i) => {
    const major = i % 7 === 0
    sector(a, 0.761, 0.19, major ? 0.094 : 0.044, major ? 0.012 : 0.006, 0.009, major ? signal : aluminium)
  })
  circle(12, (a, i) => {
    fastener(radial(a, 0.896, 0.157), 0.047)
    const p = radial(a, 0.456, 0.13)
    pipe(p, p.clone().add(v3(0, 0, 0.089)), 0.017, ink)
    if (i % 2) {
      bulb(radial(a + 0.086, 0.579, 0.173), 0.025, glass, 7)
      loop(0.034, 0.176, 0.008, titanium, 12, radial(a + 0.086, 0.579, 0))
    }
  })
  circle(
    6,
    (a, i) => {
      const p = radial(a, 0.688, 0.192)
      lathe(
        [
          [0.075, 0.091],
          [0.074, 0.188],
          [0.067, 0.199],
          [0.056, 0.202],
          [0.054, 0.176],
        ],
        copper,
        18,
        v3(p.x, p.y),
      )
      lathe(
        [
          [0.057, 0.177],
          [0.056, 0.191],
          [0.0, 0.186],
        ],
        ink,
        17,
        v3(p.x, p.y),
      )
      for (let j = 0; j < 7; j++) {
        const phi = a - 0.201 + j * 0.025
        sector(phi, 0.697, 0.157, 0.116, 0.012, 0.019, j === 3 ? signal : aluminium)
      }
    },
    0.19,
  )
  loop(0.157, 0.186, 0.012, glass)
  circle(52, (a, i) => sector(a, 0.183, 0.168, 0.02, 0.005, 0.076, i % 2 === 0 ? chrome : ink))
  part('Harness')
  for (const s of [-1, 1]) {
    const offset = type * 0.51
    const path = (t) =>
      radial(
        offset + s * (0.31 + t * 1.86),
        0.833 + 0.066 * Math.cos(t * 6),
        0.17 + 0.197 * Math.sin(t * Math.PI),
      )
    plait(path, 0.027, 6, 3)
    const a = path(0),
      b = path(1)
    for (const p of [a, b]) {
      bar(p, p.clone().add(v3(0, 0, 0.087)), 0.051, ink, 12)
      fastener(p.clone().add(v3(0, 0, 0.087)), 0.054)
    }
    const arc = (t) => radial(offset - s * (2 + 1.28 * t), 0.756, 0.176 + 0.087 * Math.sin(t * Math.PI))
    cable(arc, 0.036, sleeve, 18, 8)
    for (let i = 0; i < 4; i++)
      cable(
        (t) => arc(t).add(radial(offset - s * (2 + 1.28 * t), i * 0.015 - 0.017, 0.033)),
        0.0066,
        i % 2 ? copper : chrome,
        24,
        5,
      )
  }
  part('Forks')
  for (const s of [-1, 1]) {
    const x = s * 0.643
    pad(x, -0.148, 0.31, 0.21, 0.084, 0.069, aluminium)
    pad(x, -0.152, 0.35, 0.165, 0.036, 0.018, ink)
    pad(x, -0.147, 0.366, 0.091, 0.022, 0.008, signal)
    for (const dx of [-0.071, 0.071]) {
      pipe([x + dx, -0.144, 0.306], [x + dx, 0.139, 0.306], 0.023, chrome, 11)
      pipe([x + dx, 0.11, 0.306], [x + dx, 0.21, 0.306], 0.032, type === 2 ? copper : titanium, 11)
      fastener(v3(x + dx, -0.15, 0.358), 0.023)
    }
    const up = v3(x, 0.181, 0.321)
    pad(x, 0.174, 0.331, 0.198, 0.082, 0.045, paint[type])
    bulb(up, 0.068, chrome, 10)
    lathe(
      [
        [0.059, 0.355],
        [0.058, 0.399],
        [0.04, 0.401],
        [0.032, 0.392],
      ],
      ink,
      18,
      v3(x, 0.173),
    )
    fastener(v3(x, 0.173, 0.392), 0.038)
  }
  part('Regulator')
  const pivot = v3(0.378, 0.522, 0.254)
  const pivot2 = v3(-0.41, 0.587, 0.254)
  pipe(pivot, pivot2, 0.023, copper, 9)
  const spring = (t) =>
    v3(
      0.253 - 0.53 * t,
      0.533 + 0.04 * t + 0.051 * Math.cos(12 * t * tau),
      0.259 + 0.051 * Math.sin(12 * t * tau),
    )
  cable(spring, 0.011, aluminium, 126, 6)
  for (const p of [pivot, pivot2]) {
    lathe(
      [
        [0.107, 0.168],
        [0.107, 0.291],
        [0.083, 0.312],
        [0.071, 0.312],
        [0.068, 0.279],
      ],
      titanium,
      21,
      v3(p.x, p.y),
    )
    bulb(p, 0.076, ink, 10)
    fastener(p.clone().add(v3(0, 0, 0.073)), 0.046)
  }
  part('Cradle')
  for (const s of [-1, 1]) {
    pad(s * 0.911, 0, -0.021, 0.61, 1.31, 0.114, ink)
    pad(s * 1.176, 0, 0.018, 0.13, 1.25, 0.097, titanium)
    for (const t of [-1, 1]) {
      const x = s * 1.17,
        y = t * 0.47
      pipe([s * 0.338, t * 0.69, 0.048], [s * 1.083, t * 0.47, 0.033], 0.057, copper, 8)
      pad(x, y, 0.074, 0.19, 0.236, 0.13, chrome)
      fastener(v3(x, y, 0.14), 0.066)
      for (let j = 0; j < 3; j++) {
        const q = bez([
          [s * 0.84, t * 0.53, 0.046],
          [s * 1.24, y, 0.157 + j * 0.02],
          [s * 1.95, y * 0.68, 0.086 + j * 0.03],
          [s * 2.36, y * 0.71, -0.06],
        ])
        cable((t) => q.getPoint(t), 0.018, j === 0 ? sleeve : j === 1 ? chrome : ink, 14, 6)
      }
    }
    for (let j = -6; j <= 6; j++)
      pad(s * 1.066, j * 0.053, 0.063, 0.086, 0.017, 0.067, j % 3 === 0 ? aluminium : ink)
    pad(s * 1.009, 0, 0.093, 0.069, 0.543, 0.107, ink)
    pad(s * 1.011, 0, 0.147, 0.04, 0.31, 0.008, signal)
  }
  return { shapes: finish() }
}

const jewelVertex = `
  attribute vec2 alloy,mill;
  varying vec2 toolUV;
  attribute vec3 rim;
  varying vec2 finish;
  varying vec3 extent,anchor,relative,normalWorld;
  void main(){
    toolUV=mill*.37;
    finish=alloy;
    extent=rim;
    anchor=position;
    normalWorld=normalize(mat3(instanceMatrix)*normal);
    // Camera-relative transforms keep the 5th nested set of parts stable even 70 m out.
    relative=(instanceMatrix*vec4(position,1.)).xyz;
    gl_Position=projectionMatrix*vec4(mat3(viewMatrix)*relative,1.);
  }`
const jewelFragment = `
  varying vec2 finish;
  varying vec3 extent,anchor,relative,normalWorld;
  uniform sampler2D habitat;
  uniform vec3 glint;
  uniform float clock,flux,wire;
  #define MACHINED
  varying vec2 toolUV;
  ${layeredMetal}
  void main(){
    vec3 v=-normalize(relative);
    float k=finish.x;
    vec3 n=normalize(normalWorld);
    if (wire>.5) {
      gl_FragColor=vec4(mix(glint,vec3(.91,.95,1.),step(.6,finish.y))*(.46+.55*finish.y),1.);
      return;
    }
    if(k>17.5){
      float theta=atan(anchor.y,anchor.x);
      float ticks=theta*15.2788745;
      float aa=clamp(fwidth(ticks),.007,.5);
      float teeth=smoothstep(.067-aa,.068+aa,abs(fract(ticks)-.5));
      float defocus=smoothstep(.16,.5,aa);
      float edge=fifth(1.-abs(dot(v,n)));
      float current=.5+.5*cos(4.*theta-clock*2.1+length(anchor.xy)*9.);
      vec3 tube=sqrt(glint)*(.79+.14*flux+.21*current);
      gl_FragColor=vec4(tube*mix(.26+.75*teeth,.932,defocus)+edge*.34,1.);
      return;
    }
    float seam=min(extent.z,min(min(extent.x,1.-extent.x),min(extent.y,1.-extent.y)));
    vec3 c=finishLayer(habitat,relative,n,v,k,finish.y,seam,clock,flux);
    float under=1.-.39*exp(-abs(anchor.z)*10.9);
    float shroud=(1.-smoothstep(.09,.19,anchor.z))*smoothstep(.052,.136,length(anchor.xy));
    float rim=fifth(1.-clamp(abs(dot(n,v)),.0,1.));
    c*=under*(1.-.52*shroud);
    c+=glint*.043*(.12+rim+max(0.,.36-anchor.z));
    c+=vec3(.66,.74,.86)*.083*(.39+abs(n.y));
    gl_FragColor=vec4(c,1.);
  }`

function closeWork(renderer, maps, invalidate) {
  let scene,
    camera,
    lock,
    time = 0,
    energyAtRest = 0
  const baseScale = 0.126
  const descent = -Math.log(baseScale)
  const rig = new T.Group()
  const inside = new T.Scene()
  const pickRay = new T.Raycaster()
  const templates = []
  const shared = {
    ...maps,
    habitat: { value: null },
    clock: { value: 0 },
    glint: { value: new T.Color() },
    flux: { value: 0 },
    wire: { value: 0 },
  }
  const material = new T.ShaderMaterial({
    vertexShader: jewelVertex,
    fragmentShader: jewelFragment,
    uniforms: shared,
    side: T.DoubleSide,
  })
  let budget,
    nearby = []
  function assembly(type) {
    if (templates[type]) return templates[type]
    const { shapes } = instrument(type)
    const build = shapes.map((geometry, i) => {
      const count = [22, 7, 5, 4, 2, 3, 2, 3][i]
      const mesh = new T.InstancedMesh(geometry, material, count)
      mesh.frustumCulled = false
      mesh.name = geometry.name
      mesh.renderOrder = -3
      mesh.instanceMatrix.setUsage(T.DynamicDrawUsage)
      mesh.userData.mounts = []
      mesh.visible = false
      mesh.count = 0
      rig.add(mesh)
      return mesh
    })
    return (templates[type] = build)
  }
  const vector = v3(),
    projection = new T.Matrix4(),
    matrix = new T.Matrix4(),
    relative = new T.Matrix4()
  function emit(device, i, amount, slide) {
    const mesh = assembly(device.type)[i]
    if (mesh.count >= mesh.instanceMatrix.count) return
    relative.copy(device.placement)
    const e = relative.elements
    e[12] -= camera.position.x
    e[13] -= camera.position.y
    e[14] -= camera.position.z
    if (device.recess) relative.multiply(matrix.makeTranslation(0, 0, -device.recess))
    if (amount) relative.multiply(matrix.makeRotationZ(amount))
    else if (slide) relative.multiply(matrix.makeTranslation(0, slide, 0))
    mesh.setMatrixAt(mesh.count, relative)
    mesh.userData.mounts[mesh.count++] = device
    budget -= mesh.geometry.index.count / 3
  }
  function frameDevices(state, habitat, shelters, tint) {
    // Project sockets before allocating instance slots. Detail is proportional to apparent radius.
    const limited = maps.fineFinish.value < 0.74
    budget = lock ? (limited ? 57800 : 118000) : limited ? 14100 : 49300
    const pixels = renderer.domElement.height * 0.5 * camera.projectionMatrix.elements[5]
    projection.multiplyMatrices(camera.projectionMatrix, camera.matrixWorldInverse)
    nearby.length = 0
    for (const mesh of rig.children) {
      mesh.count = 0
      mesh.userData.mounts.length = 0
    }
    function collect(device) {
      const e = device.placement.elements
      const size = Math.hypot(e[0], e[1], e[2])
      const w = projection.elements
      const d = e[12] * w[3] + e[13] * w[7] + e[14] * w[11] + w[15]
      if (d <= 0.032 * size) return
      const radius = (pixels * size) / Math.max(d, 0.19 * size)
      if (radius < (limited ? 8 : 4)) return
      vector.set(e[12], e[13], e[14]).applyMatrix4(projection)
      const pad = radius * 3.61
      if (
        (Math.abs(vector.x) - 1) * renderer.domElement.width > pad ||
        (Math.abs(vector.y) - 1) * renderer.domElement.height > pad
      )
        return
      device.radius = radius
      device.distance = d / size
      // A recessed collar slides back on its axis as the viewer leans over its inner bearing.
      device.recess = lock && device.onAxis ? lock.recess * clamp((0.784 - device.distance) / 0.296) : 0
      const screen = Math.hypot(vector.x, vector.y)
      device.weight = Math.min(radius, pixels * 0.48) / (1 + screen * 0.59)
      if (lock && device.distance < 0.78) device.weight *= device.distance
      if (device === lock?.contact && device.distance > 1) device.weight *= 2.6
      if (lock && device.onAxis && device.distance > 0.64) device.weight *= 4
      nearby.push(device)
    }
    for (const { obj, bays } of shelters) {
      obj.updateMatrix()
      for (const socket of bays) {
        if (lock?.source === socket) continue
        socket.placement ??= new T.Matrix4()
        socket.placement.multiplyMatrices(obj.matrix, socket.base)
        collect(socket)
      }
    }
    if (lock) for (const d of lock.mounts) collect(d)
    else
      for (const d of nearby.slice()) {
        if (d.radius < 48) continue
        if (!d.first) d.first = mount(new T.Matrix4(), (d.type + 1) % 3)
        d.first.placement.copy(d.placement).multiply(matrix.makeTranslation(0, 0, 0.0596))
        d.first.placement.scale(vector.setScalar(baseScale))
        collect(d.first)
      }
    nearby.sort((a, b) => b.weight - a.weight)
    const limit = lock ? 16 : limited ? 18 : 44
    // Bearings sit in the throat of each larger instrument. Teeth and wires only appear once resolved.
    for (let j = 0; j < Math.min(nearby.length, limit); j++) {
      const device = nearby[j]
      if (budget <= 0) break
      const r = device.radius
      const phase = time * (0.55 + 0.23 * device.type) + device.type * 1.4
      const s = reduceMotion.matches ? 0 : Math.sin(phase * 3.61)
      emit(device, 0)
      if (device.distance < 0.29) continue
      if (r > (limited ? 20 : 14) || device.cradle) {
        emit(device, 1)
        if (device.cradle) emit(device, 7)
        if (device.type === 4) emit(device, 2, 0, s * 0.0035)
        else if (device.type === 1) emit(device, 2, 0, s * 0.013)
        else if (device.type === 3) emit(device, 2, 0.32 * Math.sin(phase) + 0.07 * s)
        else emit(device, 2, phase * (device.type === 2 ? -0.342 : 0.47) + s * 0.019)
        if (device.distance < 0.43) continue
        if (r > 32) emit(device, 5, 0, s * 0.069)
        if (r > 51) {
          emit(device, 6, s * 0.057)
          emit(device, 3)
        }
        if (r > 76) emit(device, 4)
      }
    }
    for (const mesh of rig.children) {
      mesh.visible = mesh.count > 0
      if (!mesh.visible) continue
      mesh.position.copy(camera.position)
      mesh.instanceMatrix.needsUpdate = true
      mesh.boundingSphere = null
    }
    material.wireframe = state.wire
    shared.wire.value = Number(state.wire)
    shared.clock.value = time
    shared.habitat.value = habitat
    shared.glint.value.set(tint)
    shared.flux.value = reduceMotion.matches ? 0 : energy
  }
  function mount(matrix, type, cradle = false) {
    return { placement: matrix, type, cradle }
  }
  function nest(contact) {
    const results = [contact]
    for (let depth = 1; depth <= 5; depth++) {
      const parent = results.at(-1)
      const m = parent.placement
      if (m.getMaxScaleOnAxis() < 0.000014) break
      const base = m.clone().multiply(new T.Matrix4().makeTranslation(0, 0, 0.0596))
      base.scale(v3(baseScale, baseScale, baseScale))
      base.multiply(new T.Matrix4().makeRotationZ(0.63 + depth * 0.73))
      results.push(mount(base, depth >= 3 ? depth : (parent.type + 1) % 3))
    }
    const levels = results.length
    for (const d of results) d.onAxis = true
    for (let i = 0; i < levels - 1; i++) {
      const body = results[i]
      for (let j = 0; j < 6; j++) {
        const a = 0.19 + (tau * j) / 6
        const m = body.placement
          .clone()
          .multiply(new T.Matrix4().makeTranslation(0.688 * Math.cos(a), 0.688 * Math.sin(a), 0.1865))
        m.scale(v3(0.051, 0.051, 0.051))
        results.push(mount(m, (body.type + j) % 3))
      }
    }
    return { results, levels }
  }

  function pick(x, y) {
    if (!scene || !camera) return
    const rect = renderer.domElement.getBoundingClientRect()
    const ndc = new T.Vector2((x * innerWidth) / rect.width, (y * innerHeight) / rect.height)
    pickRay.setFromCamera(ndc, camera)
    pickRay.near = camera.near
    pickRay.far = camera.far
    const candidates = []
    scene.traverseVisible((g) => {
      if (g.isMesh && !g.name.endsWith(' / underside') && g.name !== 'Sluice') candidates.push(g)
    })
    const hits = pickRay.intersectObjects(candidates, false)
    const hit = hits[0]
    if (!hit) return
    const m = hit.object
    const device = m.userData.mounts?.[hit.instanceId]
    if (device && device.radius < 520) return { device, point: hit.point }
    const eye = camera.position.clone().sub(hit.point).normalize()
    const n = hit.face.normal.clone()
    if (m.isInstancedMesh) {
      m.getMatrixAt(hit.instanceId, matrix)
      n.transformDirection(matrix)
    }
    n.transformDirection(m.matrixWorld)
    if (n.dot(eye) < 0) n.negate()
    // Bias only a very oblique pick so the approach won't skim through the underside.
    if (n.dot(eye) < 0.22) n.addScaledVector(eye, 0.24).normalize()
    const up = v3(0, 1).applyQuaternion(camera.quaternion)
    const right = up.clone().cross(n).normalize()
    const normalUp = n.clone().cross(right)
    const size = clamp(hit.distance * 0.0085, 0.0000026, 0.127)
    const base = new T.Matrix4()
      .makeBasis(right, normalUp, n)
      .setPosition(hit.point)
      .scale(v3(size, size, size))
    const type = Math.abs(Math.floor(hit.faceIndex * 0.79) + hit.face.b) % 3
    return { device: mount(base, type, true), point: hit.point }
  }
  function focus(x, y) {
    if (lock && Math.hypot(x, y) < 0.34) {
      if (lock.desired < lock.main - 0.05) lock.desired = lock.main
      else if (lock.desired > lock.end - 0.003) lock.desired = lock.main
      else lock.desired = Math.min(lock.end, Math.max(lock.main, lock.desired + descent))
      invalidate()
      return true
    }
    let hit = pick(x, y)
    // The passage axis is deliberately a hole. Give keyboard focus the nearest visible mechanism.
    if (!hit && !lock) {
      const nearest = nearby.find((d) => d.distance > 1)
      if (nearest) hit = { device: nearest }
      else
        for (const [u, v] of [
          [0.21, 0.08],
          [-0.29, -0.18],
          [0.58, -0.39],
          [-0.62, 0.49],
        ]) {
          hit = pick(u, v)
          if (hit) break
        }
    }
    if (!hit) return false
    const { device } = hit
    const anchor = device.placement.clone()
    const contact = mount(anchor, device.type, device.cradle)
    const face = v3(0, 0, 1).transformDirection(anchor)
    const center = v3(0, 0, 0.0596 / (1 - baseScale)).applyMatrix4(anchor)
    const origin = camera.position.clone()
    const gap = origin.distanceTo(center)
    const size = anchor.getMaxScaleOnAxis()
    const view = origin.clone().sub(center).normalize()
    const basis = camera.quaternion.clone()
    const up = v3(0, 1).applyQuaternion(basis)
    const right = up.clone().cross(face).normalize()
    const normalUp = face.clone().cross(right)
    const { results, levels } = nest(contact)
    const framing = Math.max(1.98, (1.395 * camera.projectionMatrix.elements[5]) / Math.min(1, camera.aspect))
    const main = Math.max(0.33, Math.log(gap / (size * framing)))
    const mounts = lock ? results.concat(lock.mounts.filter((d) => d !== device).slice(0, 42)) : results
    if (!lock) energyAtRest = energy
    lock = {
      source: device,
      basis,
      up,
      face,
      center,
      view,
      gap,
      right,
      normalUp,
      mounts,
      main,
      contact,
      yaw: 0,
      tilt: 0,
      idealYaw: 0,
      idealTilt: 0,
      zoom: 0,
      desired: Math.max(0.31, main - 0.78),
      end: Math.max(0.61, main + descent * (levels - 1) + 0.34),
    }
    invalidate()
    return true
  }
  function zoom(delta) {
    if (!lock) return false
    lock.desired = clamp(lock.desired + delta, -0.13, lock.end)
    invalidate()
    return lock.desired > -0.125
  }
  function orbit(dx, dy) {
    if (!lock) return
    lock.idealYaw = clamp(lock.idealYaw - dx, -1.24, 1.24)
    lock.idealTilt = clamp(lock.idealTilt + dy, -1.22, 1.22)
    invalidate()
  }
  function move(dt) {
    const a = lock
    const blend = reduceMotion.matches ? 1 : 1 - Math.exp(-Math.max(dt, 0.001) * 6.44)
    a.zoom += (a.desired - a.zoom) * blend
    a.yaw += (a.idealYaw - a.yaw) * blend
    a.tilt += (a.idealTilt - a.tilt) * blend
    const factor = clamp(1 - (a.main - a.zoom) / Math.min(1.63, a.main))
    const orient = factor * factor * (3 - 2 * factor)
    const mag = clamp(a.zoom * 1.18)
    const depth = a.gap * Math.exp(-a.zoom)
    const glide = reduceMotion.matches ? 0 : 0.045 * Math.sin(time * 0.5)
    const inclination = 0.24 + 0.18 * Math.cos((a.zoom - a.main) * 2.61)
    const dir = a.view.clone().lerp(a.face, orient).normalize()
    dir.applyAxisAngle(a.right, clamp(a.tilt + orient * glide, -1.25, 1.25))
    dir.applyAxisAngle(a.normalUp, clamp(a.yaw + orient * inclination, -1.26, 1.26))
    if (dir.dot(a.face) < 0.38) dir.addScaledVector(a.face, 0.38 - dir.dot(a.face)).normalize()
    const lean = clamp((0.946 - dir.dot(a.face)) / 0.45)
    a.recess = 0.176 * lean * lean * (3 - 2 * lean)
    camera.position.copy(a.center).addScaledVector(dir, depth)
    camera.up.copy(a.up)
    camera.lookAt(a.center)
    const aim = camera.quaternion.clone()
    camera.up.set(0, 1, 0)
    camera.quaternion.copy(a.basis).slerp(aim, mag)
    const p = camera.projectionMatrix.elements
    p[8] *= 1 - mag
    p[9] *= 1 - mag
    const far = camera.far
    const radius = a.contact.placement.getMaxScaleOnAxis()
    maps.section.value.set(a.center.x, a.center.y, a.center.z, mag * 1.04 * Math.min(radius, depth))
    const near = Math.max(0.00000003, depth * (0.008 + 0.033 * mag))
    camera.near = near
    p[10] = -(far + near) / (far - near)
    p[14] = (-2 * far * near) / (far - near)
    camera.projectionMatrixInverse.copy(camera.projectionMatrix).invert()
    maps.magnification.value = mag
    return (
      Math.abs(a.desired - a.zoom) + Math.abs(a.yaw - a.idealYaw) + Math.abs(a.tilt - a.idealTilt) > 0.0003
    )
  }
  function reset() {
    lock = null
    mode.busy = false
    maps.magnification.value = 0
    maps.section.value.w = 0
  }
  function render(next, cam, state, habitat, shelters = [], tint = 0x2698ff) {
    camera = cam
    if (!reduceMotion.matches) {
      time += state.delta
      if (lock) maps.exposureTime.value += state.delta
    }
    mode.busy = lock ? move(state.delta) : false
    camera.updateMatrixWorld()
    // Once the casing surrounds the frustum, only its internal assemblies can be seen.
    const enclosed = lock && lock.zoom > lock.main + 1.94 && !state.wire
    scene = enclosed ? inside : next
    if (rig.parent !== scene) scene.add(rig)
    frameDevices(state, habitat, enclosed ? [] : shelters, tint)
    renderer.render(scene, camera)
  }
  function detach() {
    reset()
    rig.removeFromParent()
    camera = scene = null
    nearby.length = 0
    shared.habitat.value = null
    for (const m of rig.children) m.userData.mounts.length = 0
  }
  function dispose() {
    detach()
    for (const mesh of rig.children) {
      mesh.geometry.dispose()
      mesh.dispose()
    }
    material.dispose()
  }
  const mode = {
    get active() {
      return !!lock
    },
    get heldEnergy() {
      return lock ? energyAtRest : energy
    },
    busy: false,
    render,
    detach,
    focus,
    reset,
    zoom,
    orbit,
    dispose,
  }
  return mode
}
