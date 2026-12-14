import type { Point, Size } from './lightboxZoom';

export const gridSize = 11;
const radius = Math.floor(gridSize / 2);

export function rgbaToHex(rgba: ArrayLike<number>): string {
  return '#' + [rgba[0], rgba[1], rgba[2]].map(value => value.toString(16).padStart(2, '0')).join('').toUpperCase();
}

export function pixelAt(cursor: Point, bounds: Size & { left: number; top: number }, image: Size): Point | null {
  const x = Math.floor((cursor.x - bounds.left) * image.width / bounds.width);
  const y = Math.floor((cursor.y - bounds.top) * image.height / bounds.height);
  return x >= 0 && x < image.width && y >= 0 && y < image.height ? { x, y } : null;
}

// Cache a small native-resolution tile so inspecting a large photograph doesn't double its memory.
export function pixelReader(image: HTMLImageElement) {
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = 512;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  if (!ctx) throw new Error('Could not read image pixels.');
  let left = Infinity;
  let top = Infinity;
  return ({ x, y }: Point) => {
    if (x - radius < left || y - radius < top || x + radius >= left + canvas.width || y + radius >= top + canvas.height) {
      left = x - canvas.width / 2;
      top = y - canvas.height / 2;
      ctx.clearRect(0, 0, canvas.width, canvas.height);
      ctx.drawImage(image, -left, -top, image.naturalWidth, image.naturalHeight);
    }
    const pixels = ctx.getImageData(x - left - radius, y - top - radius, gridSize, gridSize);
    const center = (radius * gridSize + radius) * 4;
    const rgba = pixels.data.subarray(center, center + 4);
    return { pixels, hex: rgbaToHex(rgba), rgb: `${rgba[0]}, ${rgba[1]}, ${rgba[2]}` };
  };
}
