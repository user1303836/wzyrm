// CSS pixels per second, independent of display refresh rate.
export function edgeVelocity(y: number, top: number, bottom: number, speed = 1200) {
  const band = Math.min(56, (bottom - top) / 3);
  if (band <= 0) return 0;
  const atEdge = (distance: number) => Math.min(1, Math.max(0, 1 - distance / band));
  return speed * (atEdge(bottom - y) - atEdge(y - top));
}

export function scrollStep(velocity: number, now: number, previous: number) {
  return velocity * (previous ? Math.min(40, Math.max(0, now - previous)) : 1000 / 60) / 1000;
}
