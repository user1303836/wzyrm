import type { Attachment } from './types';

const distance = 6;

function near(a: bigint, b: bigint) {
  let bits = a ^ b;
  for (let i = 0; bits && i < distance; i++) bits &= bits - 1n;
  return bits === 0n;
}

// The first tile in display order represents its component, even when a later image joins two stacks.
export function duplicateStacks<T extends { key: string; att?: Attachment }>(tiles: readonly T[]): T[][] {
  const parents = tiles.map((_, i) => i);
  function root(i: number) {
    while (parents[i] !== i) {
      parents[i] = parents[parents[i]];
      i = parents[i];
    }
    return i;
  }
  function join(i: number, j: number) {
    const a = root(i), b = root(j);
    parents[Math.max(a, b)] = Math.min(a, b);
  }

  const blobs = new Map<string, number>();
  const hashes = new Map<bigint, number>();
  // At most six changed bits leave at least one of seven disjoint bytes intact.
  const bands = Array.from({ length: distance + 1 }, () => new Map<string, number[]>());
  const values: bigint[] = [];
  for (const [i, { att }] of tiles.entries()) {
    if (att?.kind !== 'image') continue;
    if (att.blob_hash) {
      const same = blobs.get(att.blob_hash);
      if (same !== undefined) join(i, same);
      else blobs.set(att.blob_hash, i);
    }
    const raw = att.metadata?.dhash;
    if (typeof raw !== 'string' || !/^[a-f\d]{16}$/i.test(raw)) continue;
    const hex = raw.toLowerCase();
    const value = BigInt('0x' + hex);
    const same = hashes.get(value);
    if (same !== undefined) {
      join(i, same);
      continue;
    }
    hashes.set(value, i);
    values[i] = value;
    const candidates = new Set<number>();
    for (const [j, band] of bands.entries()) {
      const byte = hex.slice(2 * j, 2 * j + 2);
      const bucket = band.get(byte);
      if (bucket) {
        for (const index of bucket) candidates.add(index);
        bucket.push(i);
      } else band.set(byte, [i]);
    }
    for (const j of candidates) if (near(value, values[j])) join(i, j);
  }

  const groups = new Map<number, T[]>();
  for (const [i, tile] of tiles.entries()) {
    const lead = root(i);
    if (lead === i) groups.set(i, [tile]);
    else groups.get(lead)!.push(tile);
  }
  return [...groups.values()];
}
