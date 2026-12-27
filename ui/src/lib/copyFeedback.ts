export type CopySource = MouseEvent | KeyboardEvent | Element;
export type Point = { x: number; y: number };
export type CopyNotice = Point & { label: string };

export function copyFeedbackPosition({ x, y }: Point, width: number, height: number): Point {
  const clamp = (value: number, limit: number) => Math.max(16, Math.min(value, limit - 16));
  return { x: clamp(x, width), y: clamp(y < 36 ? y + 20 : y - 20, height) };
}

let show: ((notice: CopyNotice) => void) | undefined;

export function onCopyFeedback(listener: (notice: CopyNotice) => void) {
  show = listener;
  return () => { if (show === listener) show = undefined; };
}

// Snapshot the gesture before the clipboard promise settles or a menu unmounts.
export function copyFeedback(source: CopySource | null) {
  let point: Point | undefined;
  if (source instanceof MouseEvent && (source.detail || source.type === 'contextmenu')) {
    point = { x: source.clientX, y: source.clientY };
  } else {
    const target = source instanceof Element ? source : source?.target;
    if (target instanceof Element && target !== document.body) {
      const rect = target.getBoundingClientRect();
      point = { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
    }
  }
  return (label = 'Copied') => {
    if (point) show?.({ ...copyFeedbackPosition(point, window.innerWidth, window.innerHeight), label });
  };
}
