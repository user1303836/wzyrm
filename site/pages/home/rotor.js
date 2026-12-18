function forgeLeaf(index, group, tone) {
  const r1 = Math.abs(Math.sin(index * 149.42133 + 1)),
    r2 = Math.abs(Math.cos(index * 2.5233 + 1)),
    r3 = Math.abs(Math.sin(index * 439.122))
  const z = index % 2 ? 1 : -1
  const angle = tau * index * 0.381966
  const radial = (r, a, h) => v3(Math.cos(a) * r, Math.sin(a) * r, h)
  const curve = (a, b, c, d) => (t) => a + (b - a) * t + t * (1 - t) * (c + d * (t - 0.5))
  const segment = (wrap, span, depth, width, pitch, h, rate, delay, material) => {
    function at(t) {
      return radial(span(t), wrap(t), depth(t))
    }
    return { at, width, pitch, h, rate, delay, material }
  }
  if (group === 'armour') {
    const layer = (index - 10) % 8
    const j = Math.floor((index - 10) / 8)
    const a = (j / 56) * tau + 0.183 * layer
    const r = [0.19, 0.24, 0.37, 0.46, 0.82, 1.13, 1.32, 1.5][layer]
    const long = [0.17, 0.41, 0.61, 1.18, 1.1, 1.52, 1.79, 2.3][layer]
    const inset = [0.23, 0.12, -0.12, -0.16, -0.44, -0.65, -0.85, -1.18][layer]
    const surf = [3, 1, 2, 0, 1, 0, 0, 2][layer]
    const rate = [-1.04, 0.83, 0.16, -0.45, 0.26, 0.11, -0.2, 0.18][layer]
    const material =
      layer === 7 && j % 4 === 0 ? 0 : layer === 6 && j % 5 === 2 ? 1 : layer === 3 && j % 7 === 0 ? 2 : surf
    const sgn = layer % 3 === 0 ? -1 : 1
    const span = curve(r, r + long * (1 + 0.055 * Math.sin(j * 0.9 + 0.12 * layer)), 0.28 * r, 0)
    return segment(
      curve(a, a + 0.53 * sgn, -0.39 * sgn, 0),
      span,
      curve(
        inset,
        inset + (0.14 + 0.115 * layer) * (0.38 + 0.58 * Math.sin((j * tau * 4) / 56)),
        1.21 - r * 0.13,
        -0.4,
      ),
      (t) =>
        0.001 +
        (1 - t ** 3) *
          Math.min(0.32, span(t) * (0.04 + layer * 0.013)) *
          (0.15 + 0.85 * Math.sin(Math.PI * t) ** 0.45),
      (t) => sgn * (0.24 + 1.15 * t * t - 0.12 * Math.sin(5 * tau * t)),
      layer > 2 ? 0.23 : 0.67,
      rate,
      0.01 + layer * 0.027,
      material,
    )
  }
  if (group === 'flight' || group === 'rudder') {
    const primary = group === 'flight'
    const j = index - (primary ? 458 : 493)
    const a = primary ? (j / 35) * tau : (Math.floor(j / 2) * tau) / 27
    const sc = primary ? 1 : 0.73
    const s = primary ? 1 : z
    const l = primary
      ? 2.2 + Math.pow(Math.cos(a * 1.5), 2) * 1.78
      : 1.28 + 0.64 * (0.5 + 0.5 * Math.sin(a * 4))
    const start = primary ? 1.31 : 0.57
    return segment(
      curve(a, a + 0.96 * s, 0.46 * s, 0.1 * s),
      curve(start, l + 0.47, 0.9, -1.4),
      curve(primary ? -0.22 : 0.04, (primary ? 0.98 : 0.69) + s * (0.31 + 0.36 * Math.sin(a * 4)), 1, -1.6),
      (t) =>
        0.001 +
        sc * (0.22 + 0.076 * Math.sin(3 * a)) * (0.22 + 0.78 * Math.sin(t * Math.PI) ** 0.75) * (1 - t ** 3),
      (t) => s * (0.15 + 2.3 * t),
      0.22,
      primary ? 0.37 : s * 0.54,
      0.12 + 0.08 * r3,
      primary ? (index % 7 === 4 ? 1 : 0) : index % 3 === 0 ? 1 : 0,
    )
  }
  if (group === 'wire' || group === 'core') {
    const n = index % 5
    const thick = group === 'core'
    const r = thick ? 0.76 + 1.13 * r1 : 1.08 + 2.41 * r3
    const offset = angle * 0.3
    const h = 0.94 * r2 + 0.16
    return segment(
      curve(offset, offset + tau * (thick ? 1.43 : 0.17 + 0.16 * r1), 1.4, 0),
      (t) => r + (0.23 + 0.26 * r1) * Math.cos(t * tau * (thick ? 3 : 1.5) + angle),
      (t) => 0.33 + h * Math.sin(t * tau * (thick ? 3 : 1.5) + angle),
      (t) => (thick ? 0.011 + r2 * 0.01 : n === 0 ? 0.02 : 0.009),
      (t) => t * 0.2,
      0.92,
      0.12 * z,
      0.12 * r3,
      thick ? 1 : n === 1 ? 3 : n % 2 ? 1 : 0,
    )
  }
  const size = group === 'head' || group === 'horns' ? 1 : 1.17
  return segment(
    curve(angle, angle + z * 0.84, 0.3, 1.1),
    curve(0.69, 1.91 + 2.32 * r2, 0.28, 1.15),
    curve(-0.4, 0.1 + 1.38 * r3, 1.6, -0.9),
    (t) => size * (1 - t ** 1.5) * (0.03 + r1 * 0.09),
    (t) => r2 * 0.73 + t * 2.1,
    0.17,
    -0.11 - 0.34 * r1,
    0.11 + r2 * 0.13,
    index % 4 === 3 ? 1 : tone,
  )
}
