// Coordinates share the survey's origin. The collar grows around the mouth of the photographed nave.
const orbits = [
  { name: 'Outside', key: 'outside', target: [0, 0, -7], from: [19, 10, 39], radius: 18, bank: -0.14 },
  { name: 'Iris', key: 'iris', target: [-69, 7, -36], from: [-47, 12, 1], radius: 18, bank: 0.19 },
  { name: 'Shoal', key: 'shoal', target: [-4, 62, -48], from: [4, 37, -17], radius: 16, bank: -0.27 },
  { name: 'Spindle', key: 'spindle', target: [74, 1, -41], from: [52, 10, -3], radius: 22, bank: 0.25 },
  { name: 'Undertow', key: 'undertow', target: [6, -63, -33], from: [13, -42, 5], radius: 18, bank: -0.075 },
]

function forgeOrbit(id) {
  const rand = chamberRandom(0x5a731 + id * 3771)
  const { part, bar, bulb, chisel, radial, cable, tile, surface, finish } = ironwork(rand)
  const silver = 0,
    onyx = 1,
    shell = 2,
    cobalt = 3,
    vermilion = 4,
    glow = 5,
    sulphur = 6,
    ash = 7,
    lens = 9
  const half = Math.PI / 2
  const up = v3(0, 1, 0),
    axis = v3(0, 0, 1)
  const spine = (t) => Math.pow(Math.max(0, Math.sin(Math.PI * t)), 0.6)
  function rim(r, z, w, metal, span = tau, start = 0, tilt = 0, steps = 80, ratio = 1) {
    cable(
      (t) => radial(start + span * t, r, z).applyAxisAngle(up, tilt),
      w,
      metal,
      steps,
      6,
      () => 0,
      ratio,
    )
  }
  function strand(points, w, tone, steps = 26, segments = 5) {
    const c = bez(points)
    cable((t) => c.getPoint(t), w, tone, steps, segments)
  }
  function quill(centerline, width, metal, spin = 0, thick = 0.1, steps = 16, seed = rand()) {
    cable(
      centerline,
      (t) => (0.018 + spine(t) * (0.83 + 0.42 * t)) * width,
      metal,
      steps,
      8,
      (t) => spin + 1.5 * t,
      thick,
      seed,
    )
  }
  function fasten(a, b, r, tone, ring = 0) {
    const dir = b.clone().sub(a)
    bar(a, b, r, tone, 8)
    for (const k of [0.034, 0.087, 0.78, 0.813]) {
      const u = a.clone().addScaledVector(dir, k)
      bar(u, u.clone().addScaledVector(dir, 0.016), r * 1.44, ring, 10)
    }
  }
  if (id === 0) {
    part('Exuvia')
    for (let i = 0; i < 138; i++) {
      const angle = (tau * i) / 138
      const lift = 0.5 + 0.5 * Math.cos(angle * 2 + 0.83)
      const span = (7 + 23 * lift ** 1.7) * rand(0.79, 1.13)
      const base = rand(7.7, 8.8)
      const z = rand(-3.4, 0.9)
      const rise = 6.6 * Math.sin(angle * 3 + 0.7) - 8 * lift
      const curl = 0.61 - 0.31 * lift + 0.09 * Math.sin(6 * angle)
      const stem = (t) =>
        radial(
          angle + t * curl + 0.105 * Math.sin(t * Math.PI),
          base + t * span,
          z + rise * t * t + 2.9 * Math.sin(t * 4.1),
        )
      const metal =
        i % 47 === 2 ? vermilion : i % 13 < 2 ? cobalt : i % 7 === 1 ? shell : i % 4 === 1 ? onyx : silver
      quill(stem, 0.43 + lift * 0.58, metal, angle * 1.8, 0.095, 17)
      if (i % 3 === 0) cable((t) => stem(t).add(radial(angle + half, 0.34, -0.12)), 0.046, silver, 18, 5)
    }
    part('Unfolding')
    for (let i = 0; i < 96; i++) {
      const a = (tau * i) / 96,
        z = rand(-5, 0.2)
      const end = 10 + 3.55 * Math.sin(2 * a + 0.3)
      const f = (t) => radial(a + 0.45 * t, 7.71 + t * end, z + Math.sin(t * 4.18) * 4 + 1.76 * t)
      quill(f, 0.642, i % 6 === 0 ? cobalt : i % 4 === 0 ? onyx : silver, a * 2 + 0.3, 0.22, 12, i / 96)
    }
    part('Sternum')
    for (const [r, w, z, tone] of [
      [7.62, 0.11, 1.26, silver],
      [7.95, 0.052, 1.13, cobalt],
      [8.18, 0.28, 0.72, onyx],
      [8.57, 0.053, 0.48, silver],
      [8.4, 0.31, -2, silver],
      [9.2, 0.07, -2, vermilion],
      [10.5, 0.16, -8, silver],
      [9.5, 0.21, -10, onyx],
    ])
      rim(r, z, w, tone)
    for (let i = 0; i < 63; i++) {
      const a = (tau * i) / 63
      const n = radial(a, 1),
        t = radial(a + half, 1)
      const p = n.clone().multiplyScalar(8.25)
      tile(
        p,
        t.clone().multiplyScalar(0.35),
        n.clone().multiplyScalar(0.63),
        v3(0, 0, rand(0.64, 1.1)),
        i % 3 === 2 ? onyx : silver,
      )
      fasten(radial(a, 7.93, 0.84), radial(a + 0.21, 9.47, -10.1), 0.099, i % 5 ? onyx : silver)
      bar(radial(a, 8.69, 0.73), radial(a + 0.2, 11.6, -1.7), 0.13, i % 7 === 3 ? cobalt : silver, 7, 0.04)
    }
    for (let i = 0; i < 28; i++) {
      const a = (tau * i) / 28,
        z = rand(-71, -54)
      const f = (t) => radial(a + t * 1.16, 8.21 + Math.sin(t * 3.1) * 5.54, -8 + z * t)
      cable(f, i % 4 ? 0.047 : 0.48, i % 10 === 2 ? cobalt : silver, 18, 6)
    }
    for (let i = 0; i < 255; i++) {
      const a = rand(0, tau),
        s = rand(7.45, 13.5),
        z = rand(-76, -4)
      chisel(
        radial(a, s, z),
        radial(a + 0.24, s + rand(1.7, 9.4), z - rand(4, 17)),
        rand(0.3, 2.14),
        rand(0.21, 0.96),
        a,
        i % 12 === 3 ? cobalt : i % 4 === 1 ? onyx : silver,
      )
    }
  }
  if (id === 1) {
    part('Retina')
    bulb(v3(0, 0, -0.92), v3(10, 10, 3.4), onyx, 36)
    bulb(v3(0, 0, 1.41), v3(6.27, 6.27, 4.49), lens, 72)
    for (let i = 0; i < 85; i++) {
      const a = (tau * i) / 85
      const tooth = (t) => radial(a + 0.48 * t, 6.12 + t * 5, 0.87 + Math.sin(t * 3.14) * 2.61)
      quill(tooth, 0.84, i % 7 === 2 ? cobalt : i % 8 === 1 ? onyx : silver, a * 0.39, 0.18, 11, i / 85)
    }
    for (let i = 0; i < 12; i++) {
      rim(10 + i * 0.184, -1.7 + i * 0.12, i % 3 ? 0.061 : 0.15, i % 2 ? cobalt : silver)
    }
    part('Shutter')
    for (let i = 0; i < 81; i++) {
      const a = (tau * i) / 81
      const h = 13.4 + 4 * Math.sin(5 * a)
      const stem = (t) =>
        radial(a + t * 0.79, 10.9 + h * t, -1.68 - 8 * t * t + 4 * Math.sin(t * Math.PI) * Math.cos(3 * a))
      quill(stem, 1.8, i % 6 < 2 ? cobalt : i % 7 === 3 ? onyx : silver, a + 0.12, 0.13, 18, i / 81)
      if (i % 2)
        cable((t) => stem(t).add(radial(a + half, 1.24, 0.32)), 0.063, i % 4 === 1 ? silver : cobalt, 24, 5)
    }
    part('Diaphragm')
    for (let i = 0; i < 54; i++) {
      const a = (tau * i) / 54
      const p = radial(a, 13, -2.3)
      const tip = radial(a + 0.12, 6.04, 4.16)
      fasten(p, tip, i % 3 === 1 ? 0.45 : 0.23, i % 3 === 1 ? silver : onyx)
      bar(tip, radial(a + 0.16, 4.69, 4.72), 0.086, i % 6 === 3 ? vermilion : silver, 7, 0.02)
      const bend = radial(a + 0.22, 13.4, rand(4, 7))
      if (i % 3 !== 0)
        strand(
          [p, radial(a - 0.2, 15.2, 3.8), bend, p.clone().add(radial(a, 4, -3.27))],
          i % 3 === 1 ? 0.167 : 0.048,
          i % 5 ? cobalt : silver,
          24,
          7,
        )
    }
    for (let j = 0; j < 14; j++) {
      const a = (j * tau) / 14
      rim(13.8 + j * 0.73, -3, 0.076, j % 4 === 1 ? cobalt : silver, rand(2.1, 6), a, rand(-0.62, 0.62), 64)
    }
  }
  if (id === 2) {
    part('Mercury')
    // A flawed silver sphere extruded along eccentric latitudes.
    surface(
      85,
      112,
      (t) => {
        const a = (t - 0.5) * Math.PI
        const x = 9.7 * Math.sin(a),
          r = 9.7 * Math.cos(a)
        const dr = (Math.sin(29 * t) + 0.38 * Math.sin(88 * t)) * 0.14
        return (u) => {
          const dir = radial(u, 1)
          const h = r * (1 + 0.051 * Math.sin(3 * u + 7 * t) + 0.044 * Math.sin(11 * t)) + dr * r * 0.16
          const n = radial(u + dr * 0.24, Math.cos(a), Math.sin(a) + dr * 0.19).normalize()
          return [dir.multiplyScalar(h).add(v3(0.68 * Math.cos(6 * t), 0.4 * Math.sin(2 * u), x)), n]
        }
      },
      silver,
      0.76,
    )
    for (let j = 0; j < 3; j++) {
      const r = 11.32 + j * 0.51
      const line = (t) => {
        const a = t * tau
        return radial(a, r + 0.66 * Math.cos(3 * a), Math.cos(a * 2) * 2.32)
          .applyAxisAngle(up, 1.21)
          .applyAxisAngle(axis, -0.75)
      }
      cable(line, j === 0 ? 0.32 : 0.077, j === 1 ? glow : onyx, 80, 8)
    }
    part('Transit')
    for (let j = 0; j < 42; j++) {
      const a = (j * tau) / 42
      const p = radial(a, 16.5 + rand(-3, 5), rand(-5, 3))
      const w = rand(0.58, 2.3)
      bulb(p, v3(w, w * 1.08, w), j % 4 === 2 ? shell : silver, 19)
      for (let i = 0; i < 4; i++) {
        const s = w * rand(0.038, 0.42)
        bulb(p.clone().add(radial(a - i * 1.7, w + s, rand(0.03, 0.83))), s, i === 1 ? onyx : silver, 10)
      }
      const a1 = p.clone().add(v3(-2.03, rand(38, 91), -4.41))
      bar(a1, p, rand(0.012, 0.05), j % 9 === 8 ? vermilion : silver, 5)
      if (j % 4 === 0) bar(a1.clone().add(v3(7, -4, 0)), p, 0.018, onyx, 5)
    }
    part('Perihelion')
    for (let i = 0; i < 33; i++) {
      const a = i * 2.4
      const d = rand(23, 63)
      const p = radial(a, d, rand(-20, 5))
      const r = rand(0.14, 2.1)
      bulb(p, r, i % 9 === 1 ? vermilion : silver, 13)
      bar(p, p.clone().add(v3(-3, 61, -6)), 0.021, silver, 5)
    }
    for (let i = 0; i < 5; i++) {
      const x = rand(-1, 1)
      bar(
        v3(-114, 32 + x, 2.32),
        v3(117, -32 + x, 24),
        i === 0 ? 0.26 : 0.033,
        i === 0 ? glow : i === 1 ? vermilion : silver,
        7,
      )
    }
    for (let i = 0; i < 86; i++) {
      const a = (tau * i) / 86
      const p = radial(a, rand(14, 23), rand(-12, -6))
      const tip = radial(a + 0.3, rand(24, 38), rand(-18, -8))
      chisel(p, tip, rand(0.26, 1.3), 0.54, a, i % 5 === 2 ? shell : silver)
    }
  }
  if (id === 3) {
    const strandPoint = (a, r) => radial(a * 2, r + 0.42 * r * Math.cos(a * 3), r * 0.6 * Math.sin(3 * a))
    part('Axon')
    for (let k = 0; k < 11; k++) {
      const d = k * 0.91,
        r = 11.2 + 2.1 * Math.sin(3 * d)
      const helix = (t) => {
        const a = t * tau
        return strandPoint(a, r).add(radial(d + a * 7, 1.3, Math.sin(d + 3 * a) * 1.5))
      }
      cable(
        helix,
        k < 3 ? 0.89 : rand(0.055, 0.31),
        k % 4 === 2 ? sulphur : k % 2 ? silver : onyx,
        150,
        k < 3 ? 10 : 6,
        (t) => t * 31,
        k < 3 ? 0.63 : 0.93,
      )
    }
    part('Pinnae')
    for (let i = 0; i < 137; i++) {
      const a = (tau * i) / 137
      const center = strandPoint(a, 11.2)
      const tangent = strandPoint(a + 0.012, 11.2)
        .sub(center)
        .normalize()
      const wing = axis
        .clone()
        .cross(tangent)
        .normalize()
        .applyAxisAngle(tangent, a * 4.1 + 0.7)
      const f = (t) =>
        center
          .clone()
          .addScaledVector(wing, 0.75 + t * (5.87 + 1.32 * Math.cos(9 * a)))
          .addScaledVector(tangent, t * t * 6)
          .addScaledVector(axis, 1.05 * Math.sin(t * Math.PI))
      quill(
        f,
        1.094,
        i % 16 === 1 ? sulphur : i % 5 === 2 ? onyx : i % 7 === 3 ? shell : silver,
        a * 0.24,
        0.099,
        13,
        i / 137,
      )
      const blade = f(0.75)
      const tip = f(1.3)
      chisel(blade, tip, 0.36, 0.115, a, i % 10 === 0 ? sulphur : silver)
      if (i % 4 === 0) {
        bulb(center, 0.79, onyx, 12)
        cable((t) => f(t * 1.42).add(v3(0.34, 0.02, 0.21)), 0.042, i % 8 === 0 ? sulphur : silver, 12, 5)
      }
    }
    part('Shed')
    for (let i = 0; i < 240; i++) {
      const a = rand(0, tau),
        d = rand(19, 42)
      const b = radial(a, d, rand(-17, 3))
      const c = radial(a + 0.35, d * 0.81, b.z - rand(2, 4.3))
      chisel(
        b,
        c,
        rand(0.04, 1.29),
        rand(0.08, 0.32),
        a * 5,
        i % 23 === 1 ? sulphur : i % 4 === 1 ? onyx : silver,
      )
      if (i % 7 === 3) bar(b, radial(a - 0.48, d * 1.67, b.z - 13), 0.017, silver, 4)
    }
  }
  if (id === 4) {
    part('The seam')
    const ray = (x, y, z) => v3(x, y + 0.036 * x, z)
    for (let i = 0; i < 14; i++) {
      const y = Math.sin(i * 4.79) * 0.73,
        z = rand(-8, -2)
      bar(
        ray(-138, y, z),
        ray(136, y, z),
        i === 0 ? 0.54 : rand(0.025, 0.139),
        i % 4 === 0 ? glow : i % 3 ? silver : onyx,
        6,
      )
    }
    for (let i = 0; i < 25; i++) {
      const z = rand(-3, 5)
      const p = ray(rand(-15, 28), rand(-7, 7), z)
      fasten(
        p,
        ray(p.x + rand(-11, 11), p.y + rand(-23, 23), z + 4.2),
        rand(0.019, 0.18),
        i % 7 === 5 ? vermilion : silver,
      )
    }
    part('Downpour')
    for (let i = 0; i < 590; i++) {
      const x = rand(-62, 62),
        z = rand(-25, 9)
      const land = 2 + rand(0, 7) + Math.cos(x * 0.32) * 2 + Math.cos(z * 0.35) * 1.5
      const height = rand(8, 53)
      const w = rand(0.16, 1.47)
      const depth = w * rand(0.17, 1.6)
      if (Math.abs(x) < 12 && z > 0) continue
      const material = i % 27 === 4 ? vermilion : i % 5 === 4 ? onyx : i % 7 === 3 ? ash : silver
      for (const side of [-1, 1]) {
        const a = ray(x, side * land, z)
        const b = ray(x + 1.51 * side, side * (land + height), z - 1.4)
        const c = a.clone().lerp(b, 0.64)
        if (i % 3 === 0) tile(c, v3(w, 0, 0), b.clone().sub(c), v3(0, 0, depth), material)
        else chisel(a, b, w, depth, 0.21, material)
        if (i % 5 === 2) bar(a, b, 0.036, i % 13 === 1 ? glow : silver, 5)
        if (i % 4 === 0) bar(a, ray(-x * 0.8, side * land * 0.62, z - 12), 0.021, silver, 4)
      }
    }
    part('Tuning fork')
    for (let i = 0; i < 57; i++) {
      const a = (i * tau) / 57
      const u = radial(a, 1)
      const t = radial(a + half, 1)
      const center = radial(a, 7.2, 3.5)
      const length = rand(0.54, 2.5)
      tile(
        center,
        u.clone().multiplyScalar(length),
        t.clone().multiplyScalar(0.26),
        v3(0, 0, 2.14),
        i % 4 === 0 ? onyx : silver,
      )
      bar(radial(a, 7.1, 4.2), radial(a, 11.46, 1.28), 0.078, i % 5 === 1 ? glow : silver, 6)
    }
    for (let i = 0; i < 8; i++) rim(4 + 0.29 * i, 3 + 0.44 * i, 0.082, i % 2 ? glow : onyx)
    bulb(v3(0, 0, 3.21), 3.45, onyx, 32)
    for (let i = 0; i < 19; i++) {
      const a = rand(0, tau)
      cable(
        (t) =>
          radial(t * tau, 4.3 + 0.16 * Math.sin(3 * t * tau + a), 0)
            .applyAxisAngle(up, a)
            .add(v3(0, 0, 3.21)),
        i % 4 === 0 ? 0.1 : 0.037,
        i % 5 === 0 ? glow : silver,
        48,
        5,
      )
    }
  }
  if (id === 5) {
    part('Tethers')
    for (let i = 1; i < orbits.length; i++) {
      const target = point(orbits[i].target)
      const a = Math.atan2(target.y, target.x)
      const sign = i % 2 ? 1 : -1
      for (let k = 0; k < 27; k++) {
        const z = rand(-74, -6)
        const start = radial(a + rand(-1.2, 1.2), rand(8.3, 11.3), z)
        const q = target.clone().add(radial(a + rand(-1, 1), rand(2, 14), rand(-6, 6)))
        const mid = start
          .clone()
          .lerp(q, 0.5)
          .add(radial(a + sign * half, rand(0, 23), rand(-16, 11)))
        const hue =
          k === 2 || k === 4
            ? i === 3
              ? sulphur
              : i === 1
                ? cobalt
                : vermilion
            : k % 6 === 3
              ? onyx
              : silver
        if (k % 7 === 0) {
          fasten(start, q, rand(0.1, 0.46), hue)
        } else {
          const curve = bez([start, mid, q])
          cable((t) => curve.getPoint(t), k < 6 ? rand(0.1, 0.47) : rand(0.017, 0.08), hue, 20, 6)
        }
      }
    }
    part('Periphery')
    const world = v3(0, 0, -22)
    for (let i = 0; i < 26; i++) {
      const angle = rand(0, tau),
        slant = rand(-1.12, 1.08)
      const normal = radial(angle, Math.cos(slant), Math.sin(slant))
      const cross = up.clone().cross(normal).normalize()
      const anchor = world.clone().addScaledVector(normal, rand(130, 172))
      const scale = rand(0.24, 1.04)
      for (let j = 0; j < 109; j++) {
        const a = anchor
          .clone()
          .addScaledVector(cross, rand(-48, 48) * scale)
          .addScaledVector(up, rand(-8, 8) * scale)
        a.z += rand(-6, 6)
        const b = a
          .clone()
          .addScaledVector(normal, rand(-21, 11) * scale)
          .addScaledVector(cross, rand(-31, 16) * scale)
        b.y += scale * rand(-14, 22)
        const w = rand(0.14, 4.01) * scale
        chisel(
          a,
          b,
          w,
          0.43 * w,
          angle * 1.5,
          j % 27 === 1 ? cobalt : j % 6 === 2 ? ash : j % 3 ? silver : onyx,
        )
        if (j % 17 === 4) bar(a, b.clone().lerp(world, 0.17), rand(0.035, 0.16), silver, 4)
      }
      if (i % 4 !== 0)
        bar(
          anchor,
          world
            .clone()
            .sub(anchor)
            .add(v3(0, 125, -26)),
          rand(0.052, 0.14),
          i % 7 === 4 ? glow : silver,
          5,
        )
    }
    for (let i = 0; i < 16; i++) {
      const tilt = rand(-1.56, 1.56),
        twist = rand(-1.1, 1.1)
      const r = rand(112, 174)
      cable(
        (t) =>
          radial(t * tau, r, 0)
            .applyAxisAngle(up, tilt)
            .applyAxisAngle(axis, twist)
            .add(world),
        i % 5 === 0 ? 0.42 : 0.088,
        i % 4 === 1 ? onyx : silver,
        89,
        5,
      )
    }
  }
  return finish()
}
