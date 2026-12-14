const key = (library: string) => 'wzyrm_reading_v1:' + library;
export const readingLimit = 128;

type Position = [id: string, top: number];

function positions(library: string): Position[] {
  try {
    const rows = JSON.parse(localStorage.getItem(key(library)) ?? '[]');
    if (Array.isArray(rows)) return rows.slice(0, readingLimit).filter(row =>
      Array.isArray(row) && typeof row[0] === 'string' && row[0].length <= 256 &&
      Number.isFinite(row[1]) && row[1] >= 0);
  } catch {}
  return [];
}

function touch(library: string, rows: Position[], id: string, top: number) {
  const rest = rows.filter(row => row[0] !== id);
  if (top > 0) rest.unshift([id, top]);
  try { localStorage.setItem(key(library), JSON.stringify(rest.slice(0, readingLimit))); } catch {}
}

export function readingPosition(library: string | null, id: string, jump?: { highlightQuery?: unknown; quote?: unknown }) {
  if (!library || !id || jump?.highlightQuery || jump?.quote) return 0;
  const rows = positions(library);
  const top = rows.find(row => row[0] === id)?.[1] ?? 0;
  if (top && rows[0][0] !== id) touch(library, rows, id, top);
  return top;
}

export function saveReadingPosition(library: string | null, id: string, top: number) {
  if (!library || !id || id.length > 256 || !Number.isFinite(top)) return;
  touch(library, positions(library), id, top);
}
