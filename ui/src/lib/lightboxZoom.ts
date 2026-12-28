export type Size = { width: number; height: number };
export type Point = { x: number; y: number };
export type Frame = { image: Size; viewport: Size; peer?: Size };
export type Transform = Point & { scale: number };

// A null view follows Fit on resize. Other views retain the driving image's pixel scale.
export type View = (Transform & { source: Size }) | null;
const steps = [1 / 16, 1 / 8, 1 / 4, 1 / 3, 1 / 2, 2 / 3, 0.75, 1, 1.25, 1.5, 2, 3, 4, 6, 8, 12, 16, 24, 32];

function contain(image: Size, viewport: Size) {
  return Math.min(viewport.width / image.width, viewport.height / image.height);
}

function relativeScale({ image, viewport }: Frame, other: Size) {
  return contain(image, viewport) / contain(other, viewport);
}

// Both panes reach the same limits. Fit never enlarges a proof, even beside a larger original.
export function fitScale(frame: Frame) {
  return Math.min(1, contain(frame.image, frame.viewport), frame.peer ? relativeScale(frame, frame.peer) : 1);
}

export function maxScale(frame: Frame) {
  return 32 * Math.max(1, frame.peer ? relativeScale(frame, frame.peer) : 1);
}

export function nextScale(frame: Frame, scale: number, direction: 1 | -1) {
  const fit = fitScale(frame);
  if (direction > 0) return steps.find(n => n > scale + 1e-6) ?? Math.min(scale * 2, maxScale(frame));
  if (scale > 32) return Math.max(scale / 2, 32);
  return Math.max(fit, steps.filter(n => n < scale - 1e-6).at(-1) ?? fit);
}

export function clampPan({ image, viewport }: Frame, { x, y, scale }: Transform): Transform {
  const limit = (offset: number, extent: number) => {
    const edge = Math.max(0, extent / 2);
    return edge ? Math.min(edge, Math.max(-edge, offset)) : 0;
  };
  return {
    scale,
    x: limit(x, image.width * scale - viewport.width),
    y: limit(y, image.height * scale - viewport.height)
  };
}

// Offsets in the shared view are fractions of the whole image, measured from its center.
export function transformFor(frame: Frame, view: View): Transform {
  const fit = fitScale(frame);
  if (!view) return { scale: fit, x: 0, y: 0 };
  const scale = Math.min(maxScale(frame), Math.max(fit, view.scale * relativeScale(frame, view.source)));
  return clampPan(frame, {
    scale,
    x: view.x * frame.image.width * scale,
    y: view.y * frame.image.height * scale
  });
}

function share(frame: Frame, transform: Transform): View {
  const { x, y, scale } = clampPan(frame, transform);
  return { source: frame.image, scale, x: x / (frame.image.width * scale), y: y / (frame.image.height * scale) };
}

export function panBy(frame: Frame, view: View, delta: Point): View {
  if (!view) return null;
  const { x, y, scale } = transformFor(frame, view);
  return share(frame, { scale, x: x + delta.x, y: y + delta.y });
}

export function zoomAt(frame: Frame, view: View, target: number, anchor: Point = { x: 0, y: 0 }): View {
  if (target <= fitScale(frame)) return null;
  const current = transformFor(frame, view);
  const scale = Math.min(maxScale(frame), target);
  const ratio = scale / current.scale;
  return share(frame, {
    scale,
    x: anchor.x + (current.x - anchor.x) * ratio,
    y: anchor.y + (current.y - anchor.y) * ratio
  });
}

export function actualSize(frame: Frame, view: View): View {
  return zoomAt(frame, view, 1) ?? { source: frame.image, scale: 1, x: 0, y: 0 };
}

export function doubleClickZoom(frame: Frame, view: View, anchor: Point): View {
  const fit = fitScale(frame);
  return transformFor(frame, view).scale > fit ? null : zoomAt(frame, null, fit === 1 ? 2 : 1, anchor);
}

export const PINCH_FIT_SNAP_RATIO = 1.01;

export function snapViewToFit(frame: Frame, view: View, ratio = PINCH_FIT_SNAP_RATIO): View {
  if (!view) return null;
  return transformFor(frame, view).scale <= fitScale(frame) * ratio ? null : view;
}

export function pinchZoom(frame: Frame, view: View, factor: number, anchor: Point): View {
  if (!(factor > 0) || !Number.isFinite(factor)) return view;
  const target = transformFor(frame, view).scale * factor;
  if (target <= fitScale(frame) * PINCH_FIT_SNAP_RATIO) return null;
  return zoomAt(frame, view, target, anchor);
}
