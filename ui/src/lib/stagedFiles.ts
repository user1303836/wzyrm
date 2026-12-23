import { markdownTags, parseMarkdown } from './markdown.ts';

export interface CapturePost {
  body: string;
  files: File[];
  transferId?: string;
}

export type SavePosts = (posts: CapturePost[]) => Promise<number>;

export function clipboardFiles(data: DataTransfer): File[] {
  const files: File[] = [];
  for (const item of data.items ?? []) {
    if (item.kind !== 'file') continue;
    const file = item.getAsFile();
    if (file) files.push(file);
  }
  return files.length ? files : Array.from(data.files ?? []);
}

export function isStagedImage(file: File) {
  return file.type.startsWith('image/') || /\.(png|jpe?g|webp|gif|avif|svg|bmp|heic|heif)$/i.test(file.name);
}

export function nameClipboardImages(staged: File[], incoming: File[]): File[] {
  const used = new Set(staged.map(file => file.name.toLowerCase()));
  return incoming.map(file => {
    if (!isStagedImage(file)) return file;
    const name = file.name || `image.${file.type.slice(6).split('+')[0] || 'png'}`;
    const dot = name.lastIndexOf('.');
    const stem = dot > 0 ? name.slice(0, dot) : name;
    const ext = dot > 0 ? name.slice(dot) : '';
    let next = name;
    for (let number = 2; used.has(next.toLowerCase()); number++) next = `${stem}-${number}${ext}`;
    used.add(next.toLowerCase());
    return next === file.name ? file : new File([file], next, { type: file.type, lastModified: file.lastModified });
  });
}

export function moveFile<T>(files: T[], from: number, to: number): T[] {
  if (from < 0 || from >= files.length || to < 0 || to >= files.length || from === to) return files;
  const next = [...files];
  next.splice(to, 0, ...next.splice(from, 1));
  return next;
}

export function insertFile<T>(files: T[], from: number, gap: number): T[] {
  return moveFile(files, from, gap > from ? gap - 1 : gap);
}

export function keyboardMove<T>(files: T[], from: number, key: string): T[] {
  if (key !== 'ArrowLeft' && key !== 'ArrowRight') return files;
  return moveFile(files, from, from + (key === 'ArrowLeft' ? -1 : 1));
}

export function planPosts(text: string, files: File[], split: boolean): CapturePost[] {
  const body = text.trim();
  if (!body && !files.length) return [];
  if (!split || files.length < 2) return [{ body, files }];
  // Headings belong to the first file. Only copy prose tags to subsequent files.
  const tags = Array.from(markdownTags(parseMarkdown(body), false), name => '#' + name).join(' ');
  return files.map((file, i) => ({ body: i === 0 ? body : tags, files: [file] }));
}
