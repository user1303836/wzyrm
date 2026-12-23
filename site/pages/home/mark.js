const T = window.__sculpt
const rad = Math.PI / 180
const tau = Math.PI * 2
const v3 = (x = 0, y = 0, z = 0) => new T.Vector3(x, y, z)
const point = (v) => (Array.isArray(v) ? v3(...v) : v.clone())
const bez = (ps) => new T.CatmullRomCurve3(ps.map(point), false, 'centripetal')

const wyrmSpine = bez([
  [-3.01, -0.76, -0.19],
  [-2.2, -1.35, -0.26],
  [-1.15, -1.7, -0.24],
  [0.4, -1.78, -0.06],
  [1.47, -1.38, 0.4],
  [1.77, -0.87, 0.53],
  [1.43, -0.37, 0.56],
  [0.57, -0.07, 0.49],
  [-0.76, 0.01, 0.08],
  [-1.66, 0.26, -0.2],
  [-1.91, 0.67, -0.25],
  [-1.6, 1.04, -0.21],
  [-0.62, 1.39, -0.06],
  [0.58, 1.5, 0.19],
  [1.65, 1.54, 0.44],
  [2.18, 1.53, 0.58],
])

function buildWyrm() {
  const coords = [],
    pieces = [],
    weights = [],
    triangles = [],
    rotor = [],
    drive = []
  let plume = 0
  let role = 'core',
    total = 0
  const chrome = 0,
    blue = 1,
    graphite = 2,
    ember = 3,
    alu = 4
  let seed = 27
  const rand = () => ((seed = (Math.imul(seed, 1664525) + 1013904223) | 0) >>> 0) / 4294967296
  const at = (c, dx, dy, dz) => [c.x + dx, c.y + dy, c.z + dz]
  const edge = (x, p = 0.67) => Math.sign(x) * Math.abs(x) ** p
  const oval = (c, d = 0) => {
    const side = v3(-c.y, c.x, 0)
    if (side.lengthSq() < 1e-8) side.set(0, 1, 0)
    side.normalize().applyAxisAngle(c, d)
    return [side, c.clone().cross(side).normalize()]
  }
  function sweep(ps, opts = {}) {
    const {
      w = 0.03,
      h = 1,
      tone = chrome,
      n = 18,
      m = 10,
      angle = 0,
      twist = 0,
      pow = 1,
      ripple = 0,
      count = 8,
      flutter = 0,
      groove = 0,
      bend = 0,
      open = 0,
    } = opts
    const path = ps.getPoint ? ps : bez(ps)
    const blade = forgeLeaf(total++, role, tone)
    const part = organs.indexOf(role),
      grain = (total * 0.618034) % 1
    for (let i = 0; i <= n; i++) {
      const t = i / n,
        center = path.getPoint(t),
        tangent = path.getTangent(t)
      const [Y, Z] = oval(tangent, angle + twist * t + bend * Math.sin(t * Math.PI))
      const width = (typeof w === 'function' ? w(t) : w) * (1 + ripple * Math.sin(count * t * tau))
      const thick = width * (typeof h === 'function' ? h(t) : h)
      const k0 = coords.length / 3
      const p = blade.at(t),
        v = blade
          .at(t + 0.001)
          .sub(blade.at(t - 0.001))
          .normalize()
      const [bladeY, bladeZ] = oval(v, blade.pitch(t))
      const thickness = blade.width(t)
      for (let j = 0; j < m; j++) {
        const a = (tau * j) / m
        const y = width * edge(Math.cos(a), pow)
        const z = thick * edge(Math.sin(a), pow) * (1 + groove * Math.sin(a * 6))
        coords.push(center.x + Y.x * y + Z.x * z, center.y + Y.y * y + Z.y * z, center.z + Y.z * y + Z.z * z)
        pieces.push(part, grain)
        weights.push(tone, flutter * t * t, open * t * t, role === 'flight' ? plume : -1)
        const dx = thickness * edge(Math.cos(a), pow)
        const dy = thickness * edge(Math.sin(a), pow) * blade.h
        rotor.push(
          p.x + bladeY.x * dx + bladeZ.x * dy,
          p.y + bladeY.y * dx + bladeZ.y * dy,
          p.z + bladeY.z * dx + bladeZ.z * dy,
        )
        drive.push(
          blade.rate,
          blade.delay,
          blade.material,
          role === 'armour' ? Math.floor((total - 11) / 8) % 16 : total % 16,
        )
        if (i) {
          const a = k0 + j - m,
            d = k0 + ((j + 1) % m) - m
          triangles.push(a, d, a + m, d, d + m, a + m)
        }
      }
    }
  }
  function quill(ps, w, clr = chrome, a = 0, twist = 0, options = {}) {
    return sweep(ps, {
      tone: clr,
      w: (t) => 0.0008 + w * (0.3 + 0.7 * Math.sin(Math.PI * Math.pow(t, 0.64)) ** 0.72) * (1 - t ** 3),
      h: 0.32,
      pow: 0.88,
      n: 17,
      m: 10,
      angle: a,
      twist,
      flutter: 0.07,
      ...options,
    })
  }
  function cable(ps, w, clr = blue, n = 38, extra = {}) {
    sweep(ps, { tone: clr, n, m: 7, w, ...extra })
  }
  function pod(p, rx, ry, rz, clr, rot = 0) {
    const dx = rx * Math.cos(rot),
      dy = rx * Math.sin(rot)
    sweep([at(p, -dx, -dy, 0), p, at(p, dx, dy, 0)], {
      tone: clr,
      w: (t) => ry * Math.sqrt(1 - (t * 2 - 1) ** 2),
      h: rz / ry,
      m: 18,
      n: 16,
    })
  }
  function bodyRad(u) {
    return 0.032 + 0.31 * Math.min(1, Math.pow(u * 3.75, 1.2)) * (1 + 0.12 * Math.cos(7 * u + 0.2)) + 0.07 * u
  }
  function axis(u) {
    const p = wyrmSpine.getPointAt(clamp(u)),
      v = wyrmSpine.getTangentAt(clamp(u)),
      [y, z] = oval(v)
    return { p, v, y, z, r: bodyRad(u) }
  }
  const local = ({ p, v, y, z }, x, b, d) =>
    p.clone().addScaledVector(v, x).addScaledVector(y, b).addScaledVector(z, d)
  const polar = (a, x, r, f) => local(a, x, r * Math.cos(f), r * Math.sin(f))
  function atU(u, r, f) {
    const a = axis(u)
    return polar(a, 0, a.r * r, f)
  }
  for (let j = 0; j < 10; j++) {
    const pts = []
    for (let i = 0; i <= 65; i++) {
      const u = i / 65
      pts.push(j === 0 ? axis(u).p : atU(u, 0.76, j * 2.0944 + u * 7 + j * 0.732))
    }
    sweep(pts, {
      tone: j === 0 ? graphite : j === 2 || j === 3 || j === 9 ? blue : j === 4 ? ember : chrome,
      n: 155,
      m: j === 0 ? 24 : 7,
      w: (t) => bodyRad(t) * (j === 0 ? 0.82 : 0.12),
    })
  }
  // The lamellae follow the centreline so there is a second finished face when turned over.
  role = 'armour'
  for (let i = 0; i < 56; i++) {
    const u = 1 - i / 56,
      a = axis(u),
      r = a.r
    const long = r * (1.4 + 0.22 * Math.sin(u * 8))
    for (let k = 0; k < 8; k++) {
      const f = (k * tau) / 8 + u * 3.2 + Math.sin(u * 20) * 0.2
      const clr = k === 6 || k === 2 ? (i % 8 === 2 ? chrome : blue) : i % 7 === 1 && k % 2 ? alu : chrome
      const sp = [
        polar(a, r * 0.38, r * 0.54, f),
        polar(a, 0, r * 0.87, f + 0.14),
        polar(a, -long * 0.54, r * 1.04, f + 0.27),
        polar(a, -long, r * (1.12 + 0.19 * rand()), f + 0.4),
      ]
      quill(sp, r * 0.45, clr, f + 1.46, 0.42, { m: 7, n: 7, h: 0.46, pow: 0.77 })
    }
  }
  // Fluted, tapering dorsal vanes are raked towards the tail.
  role = 'flight'
  for (let i = 0; i < 35; i++) {
    plume = i
    const u = 0.991 - i * 0.0178,
      a = axis(u)
    const upper = u > 0.72,
      tip = upper ? 1 : -1
    const l = 0.27 + 1.17 * clamp((u - 0.44) * 1.83) ** 1.35
    const d = upper ? 1 : 0.82
    const len = l * (0.92 + rand() * 0.18)
    const clr = i % 8 === 5 || i === 11 ? blue : chrome
    const f = 0.2 + 0.22 * Math.cos(i * 0.41)
    const start = polar(a, 0, a.r * 0.7, f)
    const A = polar(a, -0.24 * len, a.r + 0.13 * d, f + 0.22)
    const B = local(a, -0.76 * len, a.r + 0.35 * l, 0.21 * len * tip)
    const C = local(a, -1.22 * len, a.r + 0.45 * l + 0.13 * rand(), len * (0.3 * tip - 0.22))
    const line = [start, A, B, C]
    quill(line, 0.077 + 0.06 * l, clr, 0.19 + rand() * 0.18, 0.58, {
      n: 16,
      h: 0.4,
      flutter: 0.54,
      open: 0.2,
      groove: 0.04,
    })
    if (i % 3 === 0 || upper)
      cable([start, A, at(B, 0, 0.02, 0.07), C], 0.009, clr === blue ? alu : graphite, 17, {
        flutter: 0.54,
        open: 0.2,
      })
  }
  // A second set splays into a fan on both sides of the lower bend.
  role = 'rudder'
  for (let i = 0; i < 27; i++) {
    const u = 0.141 + i * 0.0099,
      a = axis(u)
    const width = Math.sin((i / 26) * Math.PI),
      length = 0.4 + 0.77 * width
    for (const sign of [-1, 1]) {
      const f = Math.PI + 0.15 * sign
      const clr = i % 5 === 1 ? blue : i % 4 === 0 ? graphite : chrome
      const parts = [
        polar(a, 0.06, 0.15, f),
        polar(a, -0.18, a.r, f + 0.12),
        local(a, -length * 0.56, -a.r - 0.15 * width, 0.25 * sign),
        local(a, -length, -a.r - 0.14 - 0.27 * width, 0.47 * sign),
      ]
      quill(parts, 0.112, clr, sign * 0.82, -0.35 * sign, { n: 12, flutter: -0.35, open: 0.04 })
    }
  }
  // The two horns echo the swept planes of the application icon.
  role = 'horns'
  const horns = [
    [
      [1.99, 1.62, 0.52],
      [1.36, 1.96, 0.25],
      [0.34, 2.34, -0.2],
      [-0.94, 2.39, -0.54],
      [-2.53, 2.16, -0.49],
    ],
    [
      [1.46, 1.58, 0.29],
      [0.71, 1.91, 0.1],
      [-0.64, 2.08, -0.15],
      [-1.76, 1.96, -0.46],
      [-3.04, 1.51, -0.25],
    ],
  ]
  for (const [j, ps] of horns.entries()) {
    quill(ps, 0.184, chrome, 0.16, 0.78, { n: 47, m: 14, pow: 0.7, flutter: 0.22, open: 0.26 })
    quill(
      ps.map(([x, y, z]) => [x, y - 0.108, z + 0.06]),
      0.091,
      blue,
      -0.13,
      0.65,
      { n: 38, h: 0.66, flutter: 0.22, open: 0.26 },
    )
    quill(
      ps.map(([x, y, z]) => [x, y + 0.061, z + 0.083]),
      0.042,
      alu,
      0.04,
      -0.25,
      { n: 32, flutter: 0.22, open: 0.26 },
    )
  }
  // Head, open lower jaw and hot cutting edge.
  role = 'head'
  pod(v3(2.03, 1.51, 0.55), 0.71, 0.373, 0.38, graphite, -0.05)
  quill(
    [
      [1.74, 1.45, 0.55],
      [2.31, 1.56, 0.54],
      [2.72, 1.58, 0.6],
      [3.07, 1.34, 0.72],
    ],
    0.276,
    chrome,
    0.04,
    0.24,
    { h: 1.1, pow: 0.57, n: 17, m: 16 },
  )
  quill(
    [
      [1.7, 1.38, 0.55],
      [2.24, 1.19, 0.54],
      [2.61, 1.24, 0.66],
      [3.06, 1.35, 0.72],
    ],
    0.137,
    chrome,
    0.08,
    -0.39,
    { h: 1.53, pow: 0.62 },
  )
  quill(
    [
      [1.55, 1.23, 0.69],
      [2.25, 1.18, 0.76],
      [2.71, 1.28, 0.81],
      [3.18, 1.34, 0.72],
    ],
    0.04,
    ember,
  )
  for (const sign of [-1, 1]) {
    const z = 0.55 + sign * 0.39
    quill(
      [
        [2.99, 1.36, 0.72],
        [2.66, 1.57, z - 0.17 * sign],
        [2.23, 1.76, z],
        [1.71, 1.87, z],
        [0.87, 2.13, 0.55 + sign * 0.74],
      ],
      0.105,
      chrome,
      0.3,
      sign * 0.65,
      { h: 0.74, n: 23 },
    )
    quill(
      [
        [2.8, 1.35, z],
        [2.32, 1.26, z],
        [1.85, 1.24, z],
        [1.2, 1.32, z + 0.05 * sign],
      ],
      0.095,
      blue,
      0.4,
      -0.65,
      { h: 0.73 },
    )
    pod(v3(2.34, 1.53, z), 0.252, 0.102, 0.065, graphite, -0.13)
    quill(
      [
        [2.11, 1.59, z + 0.064 * sign],
        [2.28, 1.55, z + 0.065 * sign],
        [2.65, 1.48, z + 0.068 * sign],
      ],
      0.071,
      ember,
      -0.2,
      0,
      { h: 0.57 },
    )
    pod(v3(2.28, 1.55, z + 0.105 * sign), 0.046, 0.045, 0.024, alu)
    for (let i = 0; i < 9; i++) {
      const y = 1.72 - i * 0.063,
        back = 1.87 - rand() * 0.35 - 0.035 * i
      quill(
        [
          [2.13, y, z],
          [back, y - 0.035, z + 0.14 * sign],
          [back - 0.5, y + 0.14 * (3 - i), z + 0.33 * sign],
          [back - 1, y + 0.155 * (3 - i), z + 0.39 * sign],
        ],
        0.078,
        i === 6 ? blue : chrome,
        0.52,
        -0.29,
        { flutter: 0.23, n: 11 },
      )
    }
    for (let j = 0; j < 4; j++) {
      const offset = 0.08 * j,
        z0 = z + sign * 0.09 * j
      const ps = [
        [2.81, 1.34, 0.69],
        [2.24, 1.05 + offset, z0],
        [1.73, 0.79 + offset, z0 + 0.34 * sign],
        [0.47, 0.77 + offset, z0 + 0.47 * sign],
        [-0.46, 0.91 + 0.15 * j, z0 + 0.23 * sign],
      ]
      quill(ps, 0.023 + j * 0.009, j === 2 ? blue : chrome, 0.1, 0.45, { n: 33, flutter: -0.16 })
    }
  }
  // Bundled conduits leave the armour, then lead back into crimped collars.
  role = 'wire'
  function conduit(ps, r, clr, shake = 0.09) {
    const c = bez(ps)
    cable(c, r, clr, 48, { m: 9, flutter: shake })
    for (const u of [0, 0.06, 0.945, 1]) {
      const p = c.getPoint(u),
        d = c.getTangent(u)
      const long = r * (u === 0 || u === 1 ? 4.8 : 1.68)
      const tab = [p.clone().addScaledVector(d, -long / 2), p, p.clone().addScaledVector(d, long / 2)]
      sweep(tab, {
        w: (t) => r * (1.15 + 0.35 * Math.sin(t * Math.PI) ** 0.3),
        tone: u === 0 || u === 1 ? graphite : chrome,
        n: 6,
        m: 10,
        ripple: 0.035,
        count: 2,
      })
    }
  }
  conduit(
    [
      [1.44, 1.42, 0.72],
      [0.87, 1.04, 1.12],
      [0.14, 0.7, 1.04],
      [-0.7, 0.8, 0.47],
      [-1.4, 1.27, 0.18],
    ],
    0.037,
    blue,
  )
  conduit(
    [
      [-1.1, 1.22, 0.1],
      [-2.11, 1.36, 0.24],
      [-2.74, 0.94, 0.47],
      [-2.72, 0.33, 0.56],
      [-2.02, -0.06, 0.41],
      [-1.25, 0.12, 0.32],
    ],
    0.044,
    blue,
  )
  conduit(
    [
      [-1.26, 1.32, 0.2],
      [-1.91, 1.49, 0.35],
      [-2.51, 1.01, 0.52],
      [-2.56, 0.31, 0.48],
      [-2.06, 0.04, 0.45],
      [-1.3, 0.08, 0.32],
    ],
    0.018,
    alu,
  )
  conduit(
    [
      [-1.64, 0.16, 0.17],
      [-0.72, -0.52, 0.5],
      [0.41, -0.65, 0.77],
      [1.36, -0.53, 0.91],
      [1.83, -1.02, 0.69],
    ],
    0.028,
    blue,
    0.14,
  )
  conduit(
    [
      [0.67, -0.09, 0.78],
      [1.56, -0.32, 1.14],
      [1.87, -1.17, 1.03],
      [1.6, -1.71, 0.74],
      [0.56, -2.04, 0.52],
      [-0.49, -1.89, 0.18],
    ],
    0.036,
    blue,
  )
  conduit(
    [
      [0.92, -0.13, 0.66],
      [2.11, -0.17, 0.5],
      [2.57, -0.58, 0.1],
      [2.44, -1.36, -0.23],
      [1.61, -1.93, -0.43],
      [0.42, -1.72, -0.27],
    ],
    0.041,
    blue,
  )
  conduit(
    [
      [1.98, -0.87, 0.49],
      [2.46, -0.65, 0.43],
      [2.53, -0.18, 0.22],
      [1.98, 0.013, 0.26],
      [1.32, -0.26, 0.41],
    ],
    0.018,
    ember,
  )
  for (let i = 0; i < 12; i++) {
    const s = rand(),
      b = rand() - 0.5
    const ps = [
      [-0.26, -1.75, 0.03],
      [-1.31, -1.53 + b * 0.43, 0.22 + b],
      [-2.4, -1.41 + b, 0.38 + b],
      [-2.93, -0.84 + b, 0.53 + b],
      [-3.2 + 0.09 * rand(), -0.48 + b + 0.6 * s, 0.2 + b],
    ]
    quill(ps, 0.008 + 0.045 * rand(), i % 3 === 2 ? blue : chrome, 0.3, 0.73, {
      h: 0.74,
      n: 28,
      flutter: 0.23,
    })
  }
  for (let i = 0; i < 6; i++) {
    const b = i * 0.041
    cable(
      [
        [-0.97, 0.14, 0.32],
        [-0.6, -0.32, 0.6],
        [-0.34, -0.66 + b, 0.49],
        [-0.64, -0.87 + b, 0.48],
        [-0.98, -0.84 + b, 0.38],
      ],
      0.012,
      i === 2 ? ember : i % 2 ? chrome : blue,
      24,
    )
  }
  const geom = new T.BufferGeometry()
  geom.setAttribute('position', new T.Float32BufferAttribute(coords, 3))
  geom.setAttribute('assembly', new T.Float32BufferAttribute(pieces, 2))
  geom.setAttribute('metal', new T.Float32BufferAttribute(weights, 4))
  geom.setIndex(triangles)
  geom.computeVertexNormals()
  const unfolded = new T.BufferGeometry()
  unfolded.setAttribute('position', new T.Float32BufferAttribute(rotor, 3))
  unfolded.setIndex(geom.index)
  unfolded.computeVertexNormals()
  geom.setAttribute('leaf', unfolded.attributes.position)
  geom.setAttribute('spokeNormal', unfolded.attributes.normal)
  geom.setAttribute('drive', new T.Float32BufferAttribute(drive, 4))
  geom.computeBoundingSphere()
  return geom
}

const vertex = `
 ${dissectVertex}
 attribute vec4 metal;
 uniform float crown[35];
 uniform vec4 pulse;
 varying float flare;
 attribute vec3 leaf;
 attribute vec3 spokeNormal;
 attribute vec4 drive;
 uniform float spectrum[16];
 uniform float openAmount;
 uniform float spin;
 mat2 turn(float angle){
  float c=cos(angle),s=sin(angle);
  return mat2(c,s,-s,c);
 }
 uniform vec4 inputSound;
 uniform float age;
 varying vec3 cameraToPoint;
 varying vec3 surface;
 varying vec3 loc;
 varying vec2 stampUV;
 varying float kind;
 void main(){
  vec3 p=position;
  float phase=p.x*2.13-age*3.2;
  float drift=(.31+metal.y)*inputSound.y;
  float kick=inputSound.x;
  if(metal.w>=0.){
   float b=crown[int(metal.w)]*metal.y*inputSound.z;
   p.y+=b*.71;
   p.x-=b*.41;
   p.z+=b*.29;
  }
  float strike=spectrum[int(drive.w)]*inputSound.z;
  p.xy+=vec2(-p.y,p.x)*(.014*strike+.14*metal.z*strike);
  p.z+=sign(p.z)*strike*(.022+abs(metal.y)*.74);
  p.y+=metal.y*strike*.83;
  p.y+=sin(phase+1.2*p.y)*drift*.43+kick*(metal.y+metal.z)*.85;
  p.x+=cos(phase*.69+p.z)*drift*.12+sign(p.x)*kick*.08;
  p.z+=sin(phase*.61+p.y)*drift*.5+sign(p.z)*kick*metal.y;
  p+=normal*inputSound.z*metal.z*.025;
  p.y+=inputSound.w*(metal.y*.57+.07*sin(position.x*2.3)*metal.z);
  p.z+=inputSound.w*metal.z*.46;
  vec3 norm=normal;
  kind=metal.x;
  flare=0.;
  if(pulse.w>0.) {
    float beat = pulse.x;
    float sweep = beat * 1.88 - p.y * 1.52 + p.x * .61;
    float tip = clamp(abs(metal.y) * 1.4 + metal.z*.8, .0, 1.);
    float lap = pow(max(0.,sin(sweep*.82)),6.);
    float near = 1.-smoothstep(.0,1.75,distance(position.xy,pulse.yz));
    float k = pulse.w * (1.-smoothstep(.0,.9,openAmount));
    float fan = .23*sin(sweep)+.46*lap+.41*near;
    p.z += k*(.16*sin(sweep)+.39*near+.41*tip*fan);
    p.y += k*(.103*cos(beat*1.7+p.x*1.24)+.66*metal.y*fan);
    p.x += k*(.12*sin(sweep*.72)+.19*fan*sign(p.x)*tip);
    norm.yz=turn(k*(.13*cos(sweep)+.24*fan))*norm.yz;
    norm.xz=turn(k*tip*(.32*sin(beat*2.1+p.y*2.)+.23*near))*norm.xz;
    flare = (lap*.42+near*.86)*tip*k;
  }
  if(openAmount>0.){
   float k=smoothstep(drive.y,.745+drive.y,openAmount);
   float travel=spin*drive.x;
   vec3 target=leaf;
   vec3 newNormal=spokeNormal;
   mat2 rotate=turn(travel);
   float ripple=sin(age*3.9+3.*target.x-1.8*target.y);
   target.z+=inputSound.y*ripple*.38+strike*.46*drive.x;
   target.xy=rotate*target.xy*(1.+inputSound.x*.064+.115*strike);
   newNormal.xy=rotate*newNormal.xy;
   p=mix(p,target,k);
   float push=sin(k*3.14159265);
   p.xy=turn(push*(1.1+drive.x*.5))*p.xy*(1.+push*(.35+drive.y*1.6));
   p.z+=push*2.79*drive.x;
   norm=mix(norm,newNormal,k);
   kind=mix(metal.x,drive.z,step(.52,k));
  }
  ${moveParts}
  loc=p;
  stampUV=position.xy/vec2(6.45,5.22)+.5;
  vec4 pos=modelViewMatrix*vec4(p,1.);
  cameraToPoint=pos.xyz;
  surface=normalMatrix*norm;
  gl_Position=projectionMatrix*pos;
 }`
const finish = `
 ${dissectFragment}
 varying float flare;
 varying vec3 cameraToPoint;
 varying vec3 surface;
 varying vec3 loc;
 varying vec2 stampUV;
 varying float kind;
 uniform vec4 inputSound;
 uniform sampler2D sleeve;
 uniform float hasCover;
 float slab(float v, float a, float w, float b){
  return 1.-smoothstep(w,w+b,abs(v-a));
 }
 void main(){
  vec3 V=normalize(cameraToPoint);
  vec3 N=normalize(surface)*(gl_FrontFacing?1.0:-1.0);
  vec3 r=reflect(V,N);
  float f=pow(1.-clamp(abs(dot(V,N)),0.,1.),3.7);
  float u=r.y+.17*r.z-.044*r.x+.078*sin(loc.x*4.+loc.y);
  float v=.85*r.x-.48*r.z;
  float L=0.033+.12*pow(.5+.5*r.y,2.);
  L+=.23*slab(u,.71,.16,.18);
  L+=.59*slab(u,.81,.118,.035);
  L+=.77*slab(u,.42,.048,.019);
  L+=.93*slab(u,-.54,.033,.024);
  L+=.5*slab(u,-.79,.024,.13);
  L+=.52*slab(v,-.61,.085,.021);
  L+=.51*slab(v,.65,.024,.032);
  L+=.59*slab(u,-.15,.012,.009);
  L+=.25*slab(u,.0,.018,.017);
  L+=.8*slab(r.z,.02,.018,.021);
  L+=.4*f;
  float shine=slab(r.x+.13*r.y,.05,.14,.08)*slab(u,.17,.15,.06);
  float cold=slab(v,.75,.1,.14)*slab(r.z,.25,.3,.3)+.48*slab(r.y-r.x*.3,-.29,.024,.035);
  vec3 c;
  if(kind<.5||kind>3.5){
   vec3 plane=mix(vec3(.81,.86,.96),vec3(1.,.993,.98),r.z*.5+.5);
   c=L*plane+.69*shine+vec3(.024,.2,.68)*cold;
   c+=vec3(.77,.11,.01)*slab(u,.06,.01,.012)*smoothstep(.39,.98,r.x);
   if(kind>3.5)c=mix(c,vec3(.97,1.,1.),.29);
  }else if(kind<1.5){
   float k=clamp(.21+.39*L+.46*r.z+.5*shine,.045,1.12);
   c=vec3(.009,.193,1.)*k+vec3(.07,.46,.99)*max(0.,L-.6)+vec3(.23,.33,.49)*f;
  }else if(kind<2.5){
   c=L*vec3(.13,.14,.19)+vec3(.22,.25,.39)*f+.075*shine;
  }else{
   c=vec3(1.,.14,.006)*(.87+.15*inputSound.x)+vec3(.06,.47,.1)*max(0.,L-.44);
  }
  if(hasCover>.5&&kind<2.5){
   vec2 icoord=stampUV+vec2(.023,-.036)*r.xy;
   vec3 swatch=texture2D(sleeve,icoord).rgb;
   vec3 reflection=texture2D(sleeve,.5+.45*r.xy).rgb;
   float spec=smoothstep(.69,1.34,L);
   vec3 varnish=(.31+L*.86)*(swatch*1.21+reflection*.48)+spec*vec3(.74,.81,.96)+vec3(.19,.22,.26)*f;
   c=mix(c,varnish,kind<.5?.86:.94);
  }
  c+=flare*vec3(.082,.24,.47);
  ${seeThrough}
  gl_FragColor=vec4(c,1.);
 }`

function createSculpture() {
  const canvas = $('animal')
  const cam = new T.PerspectiveCamera(28, 1, 0.04, 80)
  const scene = new T.Scene()
  const uniforms = {
    spectrum: { value: bands },
    crown: { value: new Float32Array(35) },
    pulse: { value: new T.Vector4() },
    sleeve: { value: null },
    hasCover: { value: 0 },
    age: { value: 0 },
    inputSound: { value: new T.Vector4() },
    openAmount: { value: 0 },
    spin: { value: 0 },
    chosen: { value: -1 },
    extent: { value: 0 },
    placements: { value: organs.map(() => new T.Matrix4()) },
    probe: { value: new T.Vector4() },
  }
  let molting = false,
    reveal = 0,
    spinning = 0,
    stamp = 0
  const root = new T.Group()
  scene.add(root)
  const dynamicPixels = pixelBudget(2850000, 680000)
  const pearl = makePearl(root)
  const cargo = specimenSet(scene, request)
  let pulseTime = 0,
    hot = -1
  const iris = new T.Vector2(),
    targetEye = new T.Vector2()
  const slit = $('slit')
  const ray = new T.Raycaster()
  const mouse = new T.Vector2()
  let sensitive = 0,
    raise = 0,
    greeting = 0,
    tapped = 0,
    activation = 0
  function hit(e) {
    if (!body || !renderer || canvas.hidden || open !== 1) return false
    mouse.set((2 * e.clientX) / w - 1, 1 - (2 * e.clientY) / h)
    ray.setFromCamera(mouse, cam)
    return !!ray.intersectObject(body, false).length
  }
  function sense(e) {
    if (study || e.pointerType === 'touch' || !stage?.open || molting || open !== 1 || reduceMotion.matches)
      return
    targetEye.set((e.clientX / w) * 2 - 1, 1 - (e.clientY / h) * 2)
    const b = $('molt').getBoundingClientRect()
    const d = Math.hypot(e.clientX - b.left - b.width / 2, e.clientY - b.top - b.height / 2)
    const near = clamp(1 - (d - 16) / Math.max(62, w * 0.093))
    if (sensitive !== near) {
      sensitive = near
      request()
    }
  }
  let renderer, body, material, geometry, study, scanner
  for (const panel of [$('frame'), $('downloads')]) panel.addEventListener('close', request)
  let jacket = null
  function dress(file) {
    jacket = file
    uniforms.sleeve.value?.dispose()
    uniforms.sleeve.value = null
    uniforms.hasCover.value = 0
    if (!file || !renderer) {
      request()
      return
    }
    const source = new Image()
    source.onload = () => {
      if (jacket !== file || (files[file.name] !== file && !fileURLs.has(file.src))) return
      const c = document.createElement('canvas')
      const s = Math.min(1, 1296 / Math.max(source.naturalWidth, source.naturalHeight))
      c.width = Math.max(1, Math.round(source.naturalWidth * s))
      c.height = Math.max(1, Math.round(source.naturalHeight * s))
      c.getContext('2d').drawImage(source, 0, 0, c.width, c.height)
      uniforms.sleeve.value = new T.CanvasTexture(c)
      uniforms.hasCover.value = 1
      request()
    }
    source.src = file.src
  }
  let open = 0,
    yaw = 0,
    pitch = 0,
    scale = 1,
    age = 0,
    lookX = 0,
    lookY = 0
  let w = 0,
    h = 0,
    frame = 0,
    smallBox,
    images = artworks,
    drawingWidth = 0,
    drawingHeight = 0
  const rail = $('lenses'),
    buttons = [],
    lead = []
  const points = [
    [-1.41, 1.39, -0.1],
    [-2.02, 0.66, 0.24],
    [-1.44, -1.61, 0.05],
    [1.72, 1.72, 0.6],
    [1.19, 1.19, 0.31],
    [1.48, -0.68, 0.3],
    [0.86, -1.6, 0.5],
  ]
  const ns = 'http://www.w3.org/2000/svg'
  const lines = document.createElementNS(ns, 'svg')
  lines.setAttribute('aria-hidden', 'true')
  rail.append(lines)
  function setArt(arr) {
    images = arr
    while (buttons.length > 0) {
      buttons.pop().remove()
      lead.pop().remove()
    }
    const cards = [
      specimens[0],
      artworks[0],
      specimens[1],
      specimens[2],
      artworks[1],
      artworks[5],
      specimens[3],
    ]
    const dropped = arr.filter((f) => !artworks.includes(f))
    for (let i = 0; i < Math.min(7, dropped.length); i++) cards[[0, 1, 4, 5, 2, 3, 6][i]] = dropped[i]
    cards.forEach((file, i) => {
      const path = document.createElementNS(ns, 'path')
      lines.append(path)
      lead.push(path)
      const btn = document.createElement('button'),
        img = new Image(),
        label = document.createElement('span')
      img.alt = file.name
      label.setAttribute('aria-hidden', 'true')
      img.src = file.preview || file.src
      img.draggable = false
      label.textContent = file.name
      btn.append(img, label)
      const id = specimens.indexOf(file)
      if (id >= 0) {
        btn.classList.add('relic')
        btn.dataset.specimen = id
        btn.setAttribute('aria-label', file.name)
      }
      btn.onclick = () => {
        if (id >= 0) btn.dispatchEvent(new CustomEvent('passage', { detail: id, bubbles: true }))
        else seeFile(file, images)
      }
      btn.onpointerenter = () => {
        hot = i
        path.classList.add('hot')
        request()
      }
      btn.onpointerleave = () => {
        if (hot === i) hot = -1
        path.classList.remove('hot')
        request()
      }
      btn.onfocus = btn.onpointerenter
      btn.onblur = btn.onpointerleave
      rail.append(btn)
      buttons.push(btn)
    })
    if (open) request()
  }
  setArt(images)
  function staticFallback() {
    scanner?.dispose()
    canvas.hidden = true
    document.body.classList.add('flat-art')
  }
  function restore() {
    if (!renderer) return
    canvas.hidden = false
    document.body.classList.remove('flat-art')
    request()
  }
  function lost(event) {
    event.preventDefault()
    staticFallback()
  }
  function install() {
    try {
      const context = canvas.getContext('webgl2', {
        alpha: true,
        antialias: true,
        powerPreference: 'low-power',
      })
      if (!context) throw Error('WebGL unavailable')
      renderer = new T.WebGLRenderer({
        canvas,
        context,
        antialias: true,
        alpha: true,
        powerPreference: 'low-power',
      })
      renderer.setClearColor(0, 0)
      geometry = buildWyrm()
      material = new T.ShaderMaterial({
        uniforms,
        vertexShader: vertex,
        fragmentShader: finish,
        side: T.DoubleSide,
      })
      body = new T.Mesh(geometry, material)
      body.frustumCulled = false
      root.add(body)
    } catch (e) {
      if (e.message !== 'WebGL unavailable') console.warn('Using the static crest', e)
      renderer = undefined
      staticFallback()
    }
  }
  install()
  canvas.addEventListener('webglcontextlost', lost)
  canvas.addEventListener('webglcontextrestored', restore)
  function bounds() {
    smallBox = $('wyrm').getBoundingClientRect()
    request()
  }
  function project() {
    const mobile = w <= 800 || w / h < 1,
      unit = Math.min(w / 1440, h / 900)
    const bw = mobile ? Math.min((w - 32) / 7, 76) : clamp(104 * unit, 53, 151)
    const bh = bw * (mobile ? 0.87 : 0.78)
    const centre = h * 0.487
    const alive = reduceMotion.matches ? 0 : 1
    const slitPoint = v3(0.37, -1.05, 0.17).applyMatrix4(root.matrixWorld).project(cam)
    const slitX = clamp(((1 + slitPoint.x) * w) / 2, 84, w - 84)
    const slitY = clamp(((1 - slitPoint.y) * h) / 2, 100, h - (mobile ? 239 : 105))
    const escape =
      mobile ||
      !renderer ||
      Math.abs(yaw - 9) > 27 ||
      Math.abs(pitch + 6) > 26 ||
      scale < 0.8 ||
      reveal > 0.15
    slit.classList.toggle('unmoored', escape)
    if (!escape) {
      slit.style.left = slitX + 'px'
      slit.style.top = slitY + 'px'
    } else {
      slit.style.left = slit.style.top = ''
    }
    slit.style.setProperty('--tear', String(1 + alive * (0.27 * Math.sin(pulseTime * 2.8) + energy * 0.57)))
    const step = Math.min(h * 0.176, bw * 1.24)
    buttons.forEach((btn, i) => {
      const side = i < 3 ? -1 : 1
      let bx = mobile
        ? w / 2 + (i - 3) * (bw + 0.65)
        : w / 2 + side * (0.435 * w - 0.23 * bw) - side * Math.cos(i + 4) * 0.013 * w
      let by = mobile ? h - 141 - bh * 0.6 : centre + step * (i < 3 ? i - 1 : i - 4.5)
      let tilt = mobile ? 0 : [-12, 3, -5, 5, -4, 7, 10][i]
      let ratio = 1,
        bank = 0
      const attach = point(points[i])
      if (reveal > 0 && !mobile && renderer) {
        const k = reveal * reveal * (3 - 2 * reveal)
        const theta = 2.24 + ([0, 1, 2, -1, -2, -3, -4][i] * tau) / 7 + spinning * 0.36
        const seat = v3(3.42 * Math.cos(theta), 3.42 * Math.sin(theta), 0.4)
        attach.lerp(seat.clone().multiplyScalar(0.62), k)
        const q = seat.applyMatrix4(root.matrixWorld)
        const depth = q.z / cam.position.z
        const ndc = q.project(cam)
        bx += (((1 + ndc.x) * w) / 2 - bx) * k
        by += (((1 - ndc.y) * h) / 2 - by) * k
        ratio += k * (clamp(1 / (1 - depth), 0.3, 2.6) - 1)
        tilt += k * (-theta / rad + 48 - tilt)
        bank = 35 * k * Math.sin(theta)
      }
      btn.style.width = bw + 'px'
      btn.style.height = bh + 'px'
      btn.style.transform =
        'translate3d(' +
        (bx - bw / 2) +
        'px,' +
        (by - bh / 2) +
        'px,0) perspective(410px) rotateZ(' +
        tilt +
        'deg) rotateY(' +
        bank +
        'deg) scale(' +
        ratio +
        ')'
      const id = +btn.dataset.specimen
      if (id >= 0 && renderer && !canvas.hidden) {
        const sway = Math.sin(i * 1.83 + pulseTime * 1.44)
        const size = (mobile ? 0.49 : 0.66) * bw * ratio * (1 + Number(i === hot) * (mobile ? 0.1 : 0.37))
        const depth = cam.position.z - 1.15 + 0.26 * sway
        const pixel = (2 * depth * Math.tan(cam.fov * rad * 0.5)) / h
        const x = (bx - w * 0.5 + alive * Math.cos(pulseTime + i * 3) * bw * 0.079) * pixel
        const y = (h * 0.5 - by + alive * sway * bh * 0.14) * pixel
        cargo.place(
          id,
          v3(x, y, cam.position.z - depth),
          size * pixel,
          pulseTime,
          Number(i === hot),
          iris.x,
          iris.y,
          bank * rad,
        )
      }
      if (mobile) return
      const p = attach.applyMatrix4(root.matrixWorld).project(cam)
      const px = clamp(((1 + p.x) * w) / 2, -w, w * 2),
        py = clamp(((1 - p.y) * h) / 2, -h, h * 2)
      lead[i].setAttribute(
        'd',
        'M' +
          bx +
          ' ' +
          by +
          ' C' +
          (bx - side * 105) +
          ' ' +
          (by + alive * (18 + energy * 57) * Math.sin(pulseTime * 2.72 + i * 3.4)) +
          ' ' +
          (px + side * 65) +
          ' ' +
          (py + (i % 2 ? 50 : -50)) +
          ' ' +
          px +
          ' ' +
          py,
      )
    })
    lines.style.display = mobile ? 'none' : ''
  }
  function paint(now = performance.now()) {
    frame = 0
    if ($('zone').open) return
    if ($('frame').open || $('downloads').open) return
    cargo.clear()
    uniforms.pulse.value.set(0, 0, 0, 0)
    if (study) {
      const { width, height } = study
      if (!width || !height) return
      const s = Math.min(Math.max(devicePixelRatio, 1.4), Math.sqrt(1960000 / (width * height)), 2.25)
      const rw = Math.round(width * s),
        rh = Math.round(height * s)
      if (rw !== drawingWidth || rh !== drawingHeight || !w) {
        scanner?.dispose()
        canvas.style.left = canvas.style.top = '0'
        canvas.style.width = width + 'px'
        canvas.style.height = height + 'px'
        renderer?.setSize(rw, rh, false)
        w = width
        h = height
        drawingWidth = rw
        drawingHeight = rh
      }
      const l = reduceMotion.matches ? 0 : 0.68
      uniforms.age.value = age
      uniforms.openAmount.value = 0
      uniforms.inputSound.value.set(energy * l, soundLevel * l, l, 0)
      illustrate(study, canvas.hidden ? null : scanner, cam, root, uniforms, now)
      if (scanner && !canvas.hidden && !reduceMotion.matches) schedule()
      return
    }
    if (!smallBox) return
    const prev = stamp || now - 16
    const delta = clamp((now - prev) / 1000, 0, 0.1)
    stamp = 0
    if (open === 1 && renderer && !canvas.hidden && !reduceMotion.matches) {
      pulseTime += delta * (1 + soundLevel * 0.54)
      iris.lerp(targetEye, 1 - Math.exp(-7 * delta))
      uniforms.pulse.value.set(pulseTime, iris.x * 4.9, iris.y * 3.52, 1)
      stamp = now
      request()
    }
    const kickstart = greeting ? clamp(1 - (now - greeting) / 1030) : 0
    const nudge = tapped ? clamp(1 - (now - tapped) / 410) : 0
    const want =
      reduceMotion.matches || open !== 1
        ? 0
        : Math.max(sensitive, Math.sin(kickstart * Math.PI) * 0.72, nudge)
    raise += (want - raise) * (1 - Math.exp(-14 * delta))
    if (Math.abs(want - raise) < 0.004) raise = want
    if (raise !== want || kickstart || nudge) {
      stamp = now
      request()
    }
    const aim = molting ? 1 : 0
    if (aim !== reveal || reveal > 0) {
      reveal = reduceMotion.matches || !renderer ? aim : clamp(reveal + (molting ? 1 : -1) * delta * 1.58)
      if (!reduceMotion.matches && reveal > 0 && renderer) {
        spinning = spinning + delta * (1.04 + energy * 1.4) * reveal
        stamp = now
        request()
      }
      if (reveal === 0) spinning = 0
    }
    uniforms.openAmount.value = reveal
    uniforms.spin.value = spinning
    const W = innerWidth,
      H = innerHeight
    const mobile = W <= 800 || W / H < 1
    const a = smallBox
    const padX = a.width * 0.085,
      padY = a.height * 0.16
    const smallWidth = a.width + 2 * padX,
      smallHeight = a.height + 2 * padY
    const newW = Math.max(1, Math.round(smallWidth + (W - smallWidth) * open)),
      newH = Math.max(1, Math.round(smallHeight + (H - smallHeight) * open))
    canvas.style.left = ((a.left - padX) * (1 - open)).toFixed(2) + 'px'
    canvas.style.top = ((a.top - padY) * (1 - open)).toFixed(2) + 'px'
    const budget = open === 1 && !reduceMotion.matches ? dynamicPixels(now) : 2850000
    if (newW !== w || newH !== h || open === 1) {
      w = newW
      h = newH
      canvas.style.width = w + 'px'
      canvas.style.height = h + 'px'
      if (renderer) {
        const large = open > 0.32
        const drawW = large ? W : Math.max(1, smallWidth),
          drawH = large ? H : Math.max(1, smallHeight)
        const dpr = Math.min(
          Math.max(devicePixelRatio, large ? 1.25 : 1.85),
          Math.sqrt((large ? budget : 550000) / (drawW * drawH)),
          2.15,
        )
        const rw = Math.round(drawW * dpr),
          rh = Math.round(drawH * dpr)
        if (rw !== drawingWidth || rh !== drawingHeight) {
          renderer.setSize(rw, rh, false)
          drawingWidth = rw
          drawingHeight = rh
        }
      }
      cam.aspect = w / h
      cam.updateProjectionMatrix()
    }
    const bigW = mobile ? 0.98 : 0.734,
      bigH = mobile ? clamp((H - 300) / H, 0.34, 0.7) : 0.815
    const width = (0.985 + open * (bigW - 0.985)) * (1 - (2 * padX * (1 - open)) / w),
      height = (0.98 + open * (bigH - 0.98)) * (1 - (2 * padY * (1 - open)) / h)
    const distance = Math.max(5.5 / height, 7.14 / (width * cam.aspect)) / (2 * Math.tan((cam.fov * rad) / 2))
    cam.position.z = distance
    const g = mobile ? open * clamp((115 - H * 0.04) / H, 0, 0.155) : 0
    root.position.set(0.02, distance * Math.tan((cam.fov * rad) / 2) * g * 2 + 0.035, 0)
    root.scale.setScalar((1 + (scale - 1) * open) * (1 - reveal * (mobile ? 0.15 : 0.092)))
    root.rotation.set(
      (pitch * open + (1 - open) * (-6 + lookY) - reveal * 22) * rad,
      (yaw * open + (1 - open) * (9 + lookX) + reveal * 7) * rad,
      (-4 + open * 6) * rad,
      'YXZ',
    )
    cam.updateMatrixWorld()
    root.updateMatrixWorld()
    uniforms.age.value = age
    const lively = reduceMotion.matches ? 0 : 1
    uniforms.inputSound.value.set(energy * lively, soundLevel * lively, lively, 0)
    uniforms.inputSound.value.w = raise
    pearl.render(reveal, raise, energy * lively, open, w, h, cam)
    if (open === 1) project()
    if (renderer && !canvas.hidden) renderer.render(scene, cam)
  }
  function request() {
    scanner?.invalidate()
    schedule()
  }
  function schedule() {
    if (!frame && !document.hidden) frame = requestAnimationFrame(paint)
  }
  function soundChanged(playing) {
    if (playing && !reduceMotion.matches) {
      age = performance.now() / 1000
      const wave = sound.peaks
      const relative = player.currentTime / (player.duration || sound.duration || 1)
      const score = uniforms.crown.value
      for (let i = 0; i < score.length; i++) {
        const tempo = Math.exp(-(((relative * 35 - i) * 0.6) ** 2))
        const a = wave?.[Math.floor((wave.length * i) / 35)] ?? 0.34
        score[i] = 0.54 * (a - 0.34) + tempo * 0.81
      }
    } else uniforms.crown.value.fill(0)
    if (renderer && (!reduceMotion.matches || !playing)) request()
  }
  function look(e) {
    if (study || open || !smallBox || reduceMotion.matches || e.pointerType === 'touch') return
    const a = smallBox
    const x = (e.clientX - a.left) / a.width - 0.5,
      y = (e.clientY - a.top) / a.height - 0.5
    const inBounds = Math.abs(x) < 0.6 && Math.abs(y) < 0.6
    const X = inBounds ? x * 64 : 0,
      Y = inBounds ? y * 44 : 0
    if (X !== lookX || Y !== lookY) {
      lookX = X
      lookY = Y
      request()
    }
  }
  function dismiss() {
    lookX = 0
    lookY = 0
    request()
  }
  window.addEventListener('pointermove', look)
  window.addEventListener('pointermove', sense)
  $('wyrm').addEventListener('pointerleave', dismiss)
  window.addEventListener('scroll', bounds, { passive: true })
  reduceMotion.addEventListener('change', request)
  window.addEventListener('resize', bounds)
  document.addEventListener('visibilitychange', request)
  const observer = new ResizeObserver(bounds)
  observer.observe($('wyrm'))
  bounds()
  return {
    sound: soundChanged,
    repaint: request,
    plate(next) {
      study = next
      scanner?.dispose()
      scanner = study && renderer ? createScanner(renderer, scene, cam, uniforms.probe) : null
      w = h = 0
      uniforms.chosen.value = -1
      pearl.show(!study)
      lookX = lookY = sensitive = 0
      bounds()
    },
    setArt,
    bounds,
    dress,
    hit,
    molt(enable) {
      if (enable) {
        activation = performance.now()
        sensitive = 0
        greeting = 0
      } else if (molting && performance.now() - activation < 160) tapped = performance.now()
      molting = enable
      request()
    },
    open(value, rx, ry, s) {
      if (value === 1 && open < 1 && !reduceMotion.matches) greeting = performance.now()
      if (value < 1) {
        sensitive = 0
        greeting = 0
        tapped = 0
      }
      open = value
      pitch = rx
      yaw = ry
      scale = s
      request()
    },
    dispose() {
      observer.disconnect()
      for (const panel of [$('frame'), $('downloads')]) panel.removeEventListener('close', request)
      cancelAnimationFrame(frame)
      canvas.removeEventListener('webglcontextlost', lost)
      canvas.removeEventListener('webglcontextrestored', restore)
      jacket = null
      uniforms.sleeve.value?.dispose()
      scanner?.dispose()
      material?.dispose()
      geometry?.dispose()
      renderer?.dispose()
      pearl.dispose()
      cargo.dispose()
      window.removeEventListener('pointermove', sense)
      window.removeEventListener('pointermove', look)
      $('wyrm').removeEventListener('pointerleave', dismiss)
      window.removeEventListener('resize', bounds)
      window.removeEventListener('scroll', bounds)
      reduceMotion.removeEventListener('change', request)
      document.removeEventListener('visibilitychange', request)
    },
  }
}
