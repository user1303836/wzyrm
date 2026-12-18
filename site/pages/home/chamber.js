// Survey coordinates are half resolution. Distances run down the negative Z axis.
const survey = { width: 1688, height: 720, x: 813, y: 519, focus: 800, water: 0.245 }
function sight(u, v, d) {
  return v3(((u - survey.x) * d) / survey.focus, ((survey.y - v) * d) / survey.focus, -d)
}
function chamberRandom(seed) {
  return (a = 0, b = 1) => {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0
    return a + ((b - a) * seed) / 4294967296
  }
}

function ironwork(random, bake = false, trim = false) {
  const groups = []
  let data
  function part(name) {
    data = { name, positions: [], normals: [], alloy: [], rim: [], mill: [], indices: [] }
    groups.push(data)
  }
  function vertex(p, n, tint, noise, u = 0.5, v = 0.5, w = 1, s = 0, t = 0) {
    const i = data.positions.length / 3
    data.positions.push(p.x, p.y, p.z)
    data.normals.push(n.x, n.y, n.z)
    data.alloy.push(tint, noise)
    if (trim) {
      data.rim.push(255 * u, 255 * v, 255 * w)
      data.mill.push(s, t)
    }
    return i
  }
  const normal = (a, b, c) => b.clone().sub(a).cross(c.clone().sub(a)).normalize()
  function face(a, b, c, material = 0, seed = random(), d) {
    const n = normal(a, b, c)
    if (n.lengthSq() === 0) return
    const width = trim ? a.distanceTo(b) : 0,
      height = trim ? a.distanceTo(d || c) : 0
    const along = width >= height
    const i = vertex(a, n, material, seed, 0, 0)
    vertex(b, n, material, seed, 1, 0, d ? 1 : 0, along ? width : 0, along ? 0 : width)
    const end = d ? width : 0
    vertex(c, n, material, seed, d ? 1 : 0, 1, d ? 1 : 0, along ? end : height, along ? height : end)
    data.indices.push(i, i + 1, i + 2)
    if (d) {
      vertex(d, n, material, seed, 0, 1, 1, along ? 0 : height, along ? height : 0)
      data.indices.push(i + 2, i + 3, i)
    }
  }
  function bar(a, b, r, material = 0, sides = 9, tail = r) {
    const axis = b.clone().sub(a).normalize()
    const tangent = (Math.abs(axis.y) < 0.94 ? v3(0, 1, 0) : v3(1, 0, 0)).cross(axis).normalize()
    const bitangent = axis.clone().cross(tangent)
    const seed = random()
    const first = data.positions.length / 3
    const length = trim ? a.distanceTo(b) : 0
    const stride = sides + Number(trim)
    let segments = 1
    if (bake && a.z < 0 && b.z < 0) {
      const span = survey.focus * Math.max(Math.abs(a.x / a.z - b.x / b.z), Math.abs(a.y / a.z - b.y / b.z))
      const error = span * Math.abs((a.z - b.z) / (a.z + b.z))
      segments = Math.min(120, Math.ceil(Math.sqrt(error / 0.36)) + 1)
    }
    for (let i = 0; i <= segments; i++) {
      const x = i / segments
      const t = segments > 1 ? (x * Math.sqrt(-a.z)) / ((1 - x) * Math.sqrt(-b.z) + x * Math.sqrt(-a.z)) : x
      const center = a.clone().lerp(b, t)
      const radius = r + (tail - r) * t
      const ring = first + i * stride
      for (let j = 0; j < stride; j++) {
        const ang = (j * tau) / sides
        const n = tangent.clone().multiplyScalar(Math.cos(ang)).addScaledVector(bitangent, Math.sin(ang))
        const k = vertex(
          center.clone().addScaledVector(n, radius),
          n,
          material,
          seed,
          t,
          0.5,
          1,
          t * length,
          ang * (0.5 * (r + tail)),
        )
        const next = ring + ((j + 1) % stride)
        if (i < segments && j < sides) data.indices.push(k, next, k + stride, next, next + stride, k + stride)
      }
    }
    if (sides > 10) {
      const end = first + segments * stride
      for (let j = 1; j < sides - 1; j++) {
        data.indices.push(first, first + j + 1, first + j, end, end + j, end + j + 1)
      }
    }
  }
  function chisel(a, b, width, thick, roll, material = 1, bend = 0) {
    const axis = b.clone().sub(a).normalize()
    const u = (Math.abs(axis.x) < 0.88 ? v3(1, 0, 0) : v3(0, 1, 0))
      .cross(axis)
      .normalize()
      .applyAxisAngle(axis, roll)
    const v = axis.clone().cross(u)
    const root = a.clone().lerp(b, random(0.12, 0.48))
    const tip = root.clone().lerp(b, random(0.04, 0.29))
    const ring = [
      root.clone().addScaledVector(u, width),
      tip.clone().addScaledVector(v, thick),
      root
        .clone()
        .addScaledVector(u, -width * 0.7)
        .addScaledVector(v, bend),
      root.clone().addScaledVector(v, -thick),
    ]
    const seed = random()
    for (let j = 0; j < 4; j++) {
      const l = ring[j],
        r = ring[(j + 1) % 4]
      face(a, r, l, material, seed)
      face(b, l, r, material, seed)
    }
  }
  function surface(length, steps, ring, alloy = 0, seed = random()) {
    let prev
    for (let i = 0; i <= length; i++) {
      const next = []
      const maker = ring(i / length)
      // Duplicate the seam so turned and drawn surfaces keep continuous machining coordinates.
      for (let j = 0; j < steps + Number(trim); j++) {
        const angle = (tau * j) / steps
        const [point, normal, s, t] = maker(angle)
        next.push(vertex(point, normal, alloy, seed, i / length, 0.5, 1, s ?? i / length, t ?? angle))
      }
      if (prev)
        for (let j = 0; j < steps; j++) {
          const k = (j + 1) % next.length
          data.indices.push(prev[j], next[j], prev[k], prev[k], next[j], next[k])
        }
      prev = next
    }
  }
  function bulb(center, scale, tint, segments = 16, seed = random()) {
    const s = typeof scale === 'number' ? v3(scale, scale, scale) : scale
    surface(
      Math.ceil(segments * 0.68),
      segments,
      (t) => {
        const a = Math.PI * (t - 0.5),
          rho = Math.cos(a)
        return (phi) => {
          const n = v3(Math.sin(phi) * rho, Math.sin(a), Math.cos(phi) * rho)
          return [center.clone().add(n.clone().multiply(s)), n.divide(s).normalize(), phi * s.x, a * s.y]
        }
      },
      tint,
      seed,
    )
  }
  function cable(fn, width, tint, n = 40, steps = 7, twist = () => 0, ratio = 1, seed = random()) {
    let side,
      last,
      distance = 0
    surface(
      n,
      steps,
      (t) => {
        const center = fn(t)
        if (trim && last) distance += center.distanceTo(last)
        last = center
        const axis = fn(Math.min(1, t + 0.001))
          .sub(fn(Math.max(0, t - 0.001)))
          .normalize()
        if (!side) side = Math.abs(axis.y) < 0.93 ? v3(0, 1, 0) : v3(0, 0, 1)
        side = side.addScaledVector(axis, -side.dot(axis)).normalize()
        const X = side.clone().applyAxisAngle(axis, twist(t))
        const Y = axis.clone().cross(X)
        const w = typeof width === 'function' ? width(t) : width
        return (a) => {
          const dx = Math.cos(a),
            dy = Math.sin(a)
          const p = center
            .clone()
            .addScaledVector(X, w * dx)
            .addScaledVector(Y, ratio * w * dy)
          const normal = X.clone()
            .multiplyScalar(dx)
            .addScaledVector(Y, dy / ratio)
            .normalize()
          return [p, normal, distance, a * w]
        }
      },
      tint,
      seed,
    )
  }
  function tile(origin, a, b, c, tint, seed = random()) {
    const corners = Array.from({ length: 8 }, (_, i) =>
      origin
        .clone()
        .addScaledVector(a, i & 1 ? 1 : -1)
        .addScaledVector(b, i & 2 ? 1 : -1)
        .addScaledVector(c, i & 4 ? 1 : -1),
    )
    for (const [i, j, k, l] of [
      [0, 2, 3, 1],
      [6, 4, 5, 7],
      [0, 4, 6, 2],
      [3, 7, 5, 1],
      [2, 6, 7, 3],
      [0, 1, 5, 4],
    ])
      face(corners[i], corners[j], corners[k], tint, seed, corners[l])
  }
  const radial = (a, r, z = 0) => v3(Math.cos(a) * r, Math.sin(a) * r, z)
  // Clip once in object space so depth testing can reject the hidden layers of the vault before shading.
  function waterline(g, y) {
    const { positions: p, normals: n, indices, alloy: m } = g
    const cut = []
    const height = (i) => p[i * 3 + 1] - y
    function edge(i, j) {
      const s = height(i) / (height(i) - height(j))
      const mix = (arr, a, b) => arr[a] + (arr[b] - arr[a]) * s
      const lerp = (arr, k) => mix(arr, 3 * i + k, 3 * j + k)
      const vertex = p.length / 3
      p.push(lerp(p, 0), y, lerp(p, 2))
      n.push(lerp(n, 0), lerp(n, 1), lerp(n, 2))
      if (trim) {
        g.rim.push(lerp(g.rim, 0), lerp(g.rim, 1), lerp(g.rim, 2))
        g.mill.push(mix(g.mill, 2 * i, 2 * j), mix(g.mill, 2 * i + 1, 2 * j + 1))
      }
      m.push(mix(m, 2 * i, 2 * j), mix(m, 2 * i + 1, 2 * j + 1))
      return vertex
    }
    for (let f = 0; f < indices.length; f += 3) {
      const a = indices[f],
        b = indices[f + 1],
        c = indices[f + 2]
      if (height(a) >= 0 && height(b) >= 0 && height(c) >= 0) cut.push(a, b, c)
      else if (height(a) >= 0 || height(b) >= 0 || height(c) >= 0) {
        const clipped = []
        for (let k = 0; k < 3; k++) {
          const u = indices[f + k],
            v = indices[f + ((k + 1) % 3)]
          if (height(u) >= 0) clipped.push(u)
          if (height(u) < 0 !== height(v) < 0) clipped.push(edge(u, v))
        }
        for (let k = 2; k < clipped.length; k++) cut.push(clipped[0], clipped[k - 1], clipped[k])
      }
    }
    g.indices = cut
  }
  function finish(floor) {
    return groups.map((g, i) => {
      if (floor !== undefined && i > 0 && i < groups.length - 1) waterline(g, floor)
      const geometry = new T.BufferGeometry()
      geometry.name = g.name
      geometry.setAttribute('position', new T.Float32BufferAttribute(g.positions, 3))
      geometry.setAttribute('normal', new T.Float32BufferAttribute(g.normals, 3))
      geometry.setAttribute('alloy', new T.Float32BufferAttribute(g.alloy, 2))
      if (trim) {
        geometry.setAttribute('rim', new T.BufferAttribute(Uint8Array.from(g.rim), 3, true))
        geometry.setAttribute('mill', new T.Float32BufferAttribute(g.mill, 2))
      }
      geometry.setIndex(g.indices)
      geometry.computeBoundingSphere()
      return geometry
    })
  }
  return { part, face, bar, chisel, surface, bulb, cable, tile, radial, finish }
}

function buildHall(bake = false) {
  const random = chamberRandom(0x77a91)
  const { part, face, bar, chisel, finish } = ironwork(random, bake)
  const h = survey.water
  // A tapered sleeve projects to each measured pair of endpoints, including the front rails outside the frame.
  function trace(x, y, d, X, Y, D, r, t = r, alloy = 0) {
    bar(
      sight(x, y, d),
      sight(X, Y, D),
      (r * d) / survey.focus,
      alloy,
      r > 8 ? 24 : r > 2 ? 12 : 6,
      (t * D) / survey.focus,
    )
  }
  part('01 / Portico')
  trace(49, 792, 1.43, 297, -64, 1.57, 38, 27, 0)
  trace(275, 761, 1.69, 439, -47, 1.81, 8.9, 8.1)
  trace(-100, 149, 1.97, 128, 740, 2.45, 13, 7, 2)
  trace(-33, 71, 2.38, 382, 557, 4.9, 4.8, 3.6)
  trace(-15, 32, 2.27, 396, 565, 5.18, 2, 2)
  trace(-10, 562, 2.83, 786, 527, 17.4, 4, 2.3)
  trace(272, 548, 5.75, 1094, 541, 8.91, 4.1, 4.1)
  trace(487, 533, 10.9, 1297, 554, 5.85, 2.5, 3.2)
  trace(465, 539, 8.5, 1434, 536, 8.6, 1.8, 3.2)
  trace(512, 531, 13.8, 1128, 532, 13.3, 1.8, 1.8)
  trace(596, 526, 25, 1022, 526, 21.4, 1.9, 1.9)
  trace(1479, -63, 2.03, 1612, 335, 2.22, 8.4, 8)
  trace(1290, -53, 2.95, 1404, 413, 3.73, 5.4, 5)
  trace(1100, -52, 4.15, 1202, 503, 4.94, 3.8, 3.5)
  trace(1006, -47, 5.96, 1048, 549, 7.5, 2.35, 2.6)
  trace(1138, -48, 4.48, 1280, 239, 4.94, 2.2, 1.7)
  trace(1093, -24, 6.32, 1157, 269, 6.72, 1.4, 1.5)
  trace(1051, 26, 6.5, 1111, 414, 6.9, 1.5, 1.3)

  part('02 / The fan')
  const ribs = [
    [54, -82, 2.7, 470, 555, 6.3, 20, 16, 2],
    [65, -52, 2.9, 518, 545, 7.15, 10, 6.2],
    [29, -105, 2.1, 565, 539, 8.97, 15.6, 8.4, 2],
    [112, -40, 2.56, 592, 541, 9.8, 9.8, 4.4],
    [157, -29, 2.93, 624, 542, 10, 11.5, 4.5, 0],
    [184, -39, 2.61, 658, 536, 11.4, 10.5, 3.9],
    [121, -108, 2.6, 677, 531, 12.4, 8.2, 3.9],
    [184, -33, 2.76, 710, 533, 13.2, 8.4, 3.5],
    [241, -12, 2.94, 758, 528, 18, 14, 3.9],
    [188, -32, 3.33, 789, 524, 23.8, 5, 1.9],
    [219, -43, 3.57, 799, 526, 22.9, 4, 1.4],
    [196, -68, 3.74, 813, 523, 28, 7, 1.2],
    [138, 16, 3.3, 636, 548, 8.7, 5, 3.7, 2],
    [286, 116, 3.85, 431, 551, 5.4, 7, 5.7, 2],
    [179, -2, 3.21, 494, 547, 6.7, 10, 3.3],
    [152, -12, 3.13, 560, 541, 8.5, 7, 3],
    [17, -16, 2.45, 524, 552, 6.3, 6, 4],
    [143, -61, 2.83, 689, 533, 14.22, 7, 4],
  ]
  for (const r of ribs) trace(...r)
  for (let i = 0; i < 25; i++) {
    const [x, y, d, X, Y, D] = ribs[3 + (i % 9)]
    const slip = random(-31, 31)
    trace(
      x + slip,
      y,
      d + random(0.06, 0.52),
      X + slip * 0.25,
      Y,
      D,
      random(1.3, 3),
      random(0.55, 1.48),
      i % 4 === 0 ? 2 : 0,
    )
  }
  part('03 / Cross stays')
  for (const s of [
    [-52, 57, 2.08, 977, 159, 8.54, 3, 1.1],
    [118, -28, 2.4, 1040, 126, 9.25, 4.1, 1.9],
    [354, -13, 3.5, 954, 114, 8.85, 3, 1.7],
    [484, -52, 3.76, 1136, 158, 7.96, 3.4, 1.8],
    [338, 260, 5.1, 913, 182, 7.5, 2.3, 1.4],
    [430, 304, 5.47, 973, 235, 9, 2, 1],
    [250, 192, 5.9, 986, 159, 9.1, 1.7, 0.8],
    [-34, 116, 2.57, 744, 156, 7.57, 3.9, 0.9],
    [33, -14, 2.51, 907, 454, 18.3, 1.35, 0.53],
    [336, 171, 5.4, 795, 433, 22, 0.83, 0.36],
    [998, 15, 5.24, 697, 471, 28, 2, 0.7],
    [991, 65, 6.16, 766, 476, 22.9, 1.7, 0.8],
    [954, 142, 8.25, 764, 530, 32, 2.5, 0.3],
    [952, 128, 8.3, 847, 526, 24, 1.4, 0.5],
    [246, 226, 4.99, 915, 331, 11.74, 1.6, 0.75],
  ])
    trace(...s)
  for (let i = 0; i < 39; i++) {
    const depth = random(4.7, 16)
    trace(
      -18,
      random(-90, 280),
      depth * 0.52,
      random(757, 1055),
      random(193, 410),
      depth + random(2, 12),
      random(0.7, 2),
      random(0.4, 1.35),
    )
  }
  part('04 / Suspension')
  for (const s of [
    [487, 125, 5, 524, 540, 7.1],
    [635, 207, 8.4, 610, 533, 12],
    [704, 236, 9.2, 690, 531, 11.7],
    [711, 255, 9.8, 702, 533, 13.7],
    [675, 262, 8.2, 655, 535, 12.8],
    [1012, 179, 8.5, 1012, 538, 9.7],
    [979, 249, 8.9, 988, 534, 12.81],
    [950, 237, 10, 969, 532, 12.15],
    [932, 242, 10.7, 951, 530, 13.26],
    [928, 229, 10.1, 938, 531, 12.1],
    [908, 259, 11.4, 910, 531, 15],
    [879, 287, 12.5, 885, 532, 17],
  ])
    trace(...s, 1.14, 0.83)
  for (const side of [-1, 1]) {
    for (let i = 0; i < 76; i++) {
      const d = 10.4 + i * 0.66 + random(0, 0.58)
      const length = random(2.74, 4.15)
      const x = (i % 9 === 0 ? 1.14 : 1.84) * side + random(-0.13, 0.19),
        y = length - h
      const start = v3(x + random(-0.22, 0.13), y, -d + 0.13)
      bar(start, v3(x, -h, -d), random(0.0048, 0.016), i % 4 === 0 ? 2 : 0, 6)
      if (i % 7 === 0) {
        bar(start, v3(0.51 * side, 0, -d - 6.2), 0.008, 0, 5)
        bar(start, v3(x, -h, -d - 5.2), 0.012, 2, 5)
      }
    }
  }

  part('05 / Eastern blades')
  function plate(coords, alloy = 1) {
    const p = coords.map((v) => sight(...v))
    const seed = random()
    const centre = p.reduce((v, t) => v.add(t), v3()).multiplyScalar(1 / p.length)
    centre.z += random(0.02, 0.19)
    const keel = centre.clone()
    keel.z -= random(0.28, 0.76)
    for (let i = 0; i < p.length; i++) {
      const a = p[i],
        b = p[(i + 1) % p.length]
      face(centre, a, b, alloy, seed)
      face(keel, b, a, alloy, seed)
    }
  }
  plate(
    [
      [1377, 316, 3.28],
      [1413, 257, 3.65],
      [1495, 310, 3.3],
      [1466, 405, 3.18],
      [1436, 438, 3.47],
    ],
    3,
  )
  for (let j = 0; j < 3; j++)
    trace(1378 + j * 11, 314 + j * 26, 3.23, 1494 - j * 9, 312 + j * 26, 3.19, 0.8, 0.8, 3)
  plate(
    [
      [1185, 458, 5.64],
      [1750, 4, 3.7],
      [1701, 88, 3.2],
      [1469, 211, 4],
    ],
    2,
  )
  plate(
    [
      [1210, 470, 5.12],
      [1363, 324, 4.5],
      [1319, 419, 4.67],
      [1345, 446, 4.21],
    ],
    2,
  )
  plate(
    [
      [1378, 405, 3.61],
      [1688, 206, 2.9],
      [1735, 289, 3.16],
      [1557, 391, 3.5],
    ],
    1,
  )
  plate(
    [
      [1435, 440, 3.71],
      [1699, 286, 2.96],
      [1768, 361, 2.85],
      [1633, 422, 3.45],
    ],
    2,
  )
  plate(
    [
      [1213, 475, 5.76],
      [1341, 447, 4.54],
      [1288, 517, 4.49],
      [1230, 501, 5.26],
    ],
    1,
  )
  plate(
    [
      [1285, 518, 4.34],
      [1457, 416, 3.87],
      [1366, 520, 4.22],
    ],
    1,
  )
  plate(
    [
      [1338, 553, 4.6],
      [1452, 438, 3.52],
      [1667, 555, 2.82],
      [1633, 580, 2.9],
      [1372, 571, 3.5],
    ],
    1,
  )
  plate(
    [
      [1430, 436, 3.59],
      [1621, 422, 3.23],
      [1698, 483, 2.78],
      [1565, 499, 3.17],
    ],
    1,
  )
  plate(
    [
      [1129, 535, 6],
      [1213, 467, 5.82],
      [1285, 521, 4.98],
      [1131, 558, 5.82],
    ],
    1,
  )
  for (let i = 0; i < 25; i++) {
    const p = i / 24
    const d = 4.6 + 14 * p * p
    const x = 1223 - 383 * p + random(-18, 18),
      y = 469 + 61 * p
    const span = random(425, 823) * (1 - p * 0.64)
    const edge = sight(x, y, d)
    const tip = sight(x + span, y - span * random(0.67, 1.29), d * random(0.4, 0.87))
    chisel(
      edge,
      tip,
      random(0.085, 0.43),
      random(0.045, 0.26),
      random(-0.44, 0.26),
      i % 7 === 2 ? 3 : i % 2 ? 1 : 2,
    )
    bar(edge, tip, random(0.005, 0.016), 0, 7)
  }

  part('06 / Cut banks')
  for (const sign of [-1, 1]) {
    for (let i = 0; i < 292; i++) {
      const d = (1.6 + (5.4 * (i + random())) / 292) ** 2
      const x = random(2.18, 3.8) * sign
      const y = random(-h, 0.86)
      const root = v3(x, y, -d)
      const direction = v3(sign * random(0.46, 3.5), random(0.24, 2.2), random(0.65, 4.5))
      const end = root.clone().add(direction)
      const alloy = i % 18 === 0 ? (sign === 1 ? 3 : 4) : i % 3 === 0 ? 2 : 1
      chisel(
        root,
        end,
        random(0.06, 0.54),
        random(0.04, 0.41),
        random(-0.54, 0.51),
        alloy,
        random(-0.4, 0.45),
      )
      if (i % 4 === 0) bar(root, end, random(0.004, 0.022), 0, 6)
    }
  }
  part('07 / Broken vault')
  for (let i = 0; i < 1950; i++) {
    const d = (2.55 + (5.15 * (i + random())) / 1950) ** 2
    const x = random(-5.7, 5.7)
    const y = 3.52 + 0.25 * Math.sin(x * 2 + d * 0.95) + random(-0.4, 1.02)
    const point = v3(x, y, -d)
    const b = v3(x + random(-1.44, 1.63), y + random(0.16, 1.1), -d + random(-2.32, 1.73))
    const w = random(0.014, 0.48)
    const tone = i % 24 === 0 ? (x < 0 ? 4 : 3) : x < -1.2 && i % 4 !== 0 ? 2 : 1
    chisel(point, b, w, w * random(0.04, 0.72), random(-Math.PI, Math.PI), tone, random(-0.17, 0.15))
  }
  for (let i = 0; i < 148; i++) {
    const d = random(5, 43)
    bar(
      v3(random(-6.7, -1), random(2, 4.3), -d),
      v3(random(0.2, 7.5), random(2.6, 4.2), -d - random(-4.5, 8)),
      random(0.002, 0.023),
      0,
      5,
    )
  }
  part('08 / Negative space')
  for (let i = 0; i < 154; i++) {
    const d = random(4.2, 9.2) ** 2
    const a = random(0, tau),
      depth = random(0.08, 0.22)
    const x = Math.cos(a) * 2.18,
      y = Math.sin(a) * 1.72 + 1.11
    const b = v3(x, y, -d)
    const c = v3(x * 0.75, y * 0.78, -d - random(0.32, 3.5))
    chisel(b, c, depth, depth * 0.31, random(-3, 3), i % 3 === 0 ? 0 : 2)
  }
  for (let i = 0; i < 42; i++) {
    const d = 16 + i * 1.57
    for (const sign of [-1, 1]) {
      const p = v3(1.34 * sign, 1.9, -d)
      const q = v3(0.43 * sign, 2.64, -d)
      bar(p, v3(1.6 * sign, -h, -d), 0.012, 0, 6)
      bar(p, q, 0.008, 0, 6)
      bar(q, v3(-q.x, 2.64, -d), 0.011, 0, 6)
      bar(p, v3(1.6 * sign, 0, -d - 1.52), 0.006, 0, 5)
      const s = v3(sign * 0.75, -h + 0.004, -d)
      bar(s, s.clone().add(v3(0, 0, -1.58)), 0.016, i % 5 ? 0 : 3, 8)
    }
  }
  // The shell catches the portions of the projection seen between the girders.
  part('09 / Nave')
  function skin(a, b, c, d, tone) {
    face(a, b, c, tone, random(), d)
  }
  for (const sign of [-1, 1]) {
    const side = sign * 6.2
    for (let i = 0; i < 42; i++) {
      const a = -i * 2,
        b = a - 2
      skin(v3(side, -h - 0.09, a), v3(side, 5.6, a), v3(side, 5.6, b), v3(side, -h - 0.09, b), 5)
    }
  }
  for (let i = 0; i < 42; i++) {
    const a = -i * 2,
      b = a - 2
    skin(v3(-6.2, 5.6, a), v3(6.2, 5.6, a), v3(6.2, 5.6, b), v3(-6.2, 5.6, b), 6)
  }
  skin(v3(-6.2, -h - 0.09, -84), v3(6.2, -h - 0.09, -84), v3(6.2, 5.6, -84), v3(-6.2, 5.6, -84), 5)
  return finish(-h)
}
