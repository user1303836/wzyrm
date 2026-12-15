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
  return file.type.startsWith('image/') || /\.(png|jpe?g|webp|gif|avif|svg|bmp|heic)$/i.test(file.name);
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

// Match db.ParseInlineTags so splitting doesn't turn headings, color codes or URL fragments into tags.
function inlineTags(body: string) {
  const tags = new Set<string>();
  let inFence = false;
  for (const line of body.replace(/https?:\/\/[^\s<>()]+/g, ' ').split('\n')) {
    const trimmed = line.trim();
    if (trimmed.startsWith('```')) {
      inFence = !inFence;
      continue;
    }
    if (inFence || trimmed.startsWith('# ') || trimmed.startsWith('##')) continue;
    for (const [, name] of line.matchAll(/(?:^|[\s,(])#([a-zA-Z][a-zA-Z0-9_-]{1,39})\b/g)) {
      if (!/^[0-9a-f]{3}(?:[0-9a-f]{3}|[0-9a-f]{5})?$/i.test(name)) tags.add('#' + name.toLowerCase());
    }
  }
  return [...tags].join(' ');
}

export function planPosts(text: string, files: File[], split: boolean): CapturePost[] {
  const body = text.trim();
  if (!body && !files.length) return [];
  if (!split || files.length < 2) return [{ body, files }];
  const tags = inlineTags(body);
  return files.map((file, i) => ({ body: i === 0 ? body : tags, files: [file] }));
}
