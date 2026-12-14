type Layer = (() => void) | false | null | undefined;

// Each scope lists its children first. Consume the event before teardown can move focus.
export function dismissLayer(event: KeyboardEvent, layers: Layer[], configured = false): boolean {
  if (event.defaultPrevented || event.isComposing || (!configured && event.key !== 'Escape')) return false;
  const close = layers.find((layer) => !!layer);
  if (!close) return false;
  event.preventDefault();
  event.stopImmediatePropagation();
  if (!event.repeat) close();
  return true;
}
