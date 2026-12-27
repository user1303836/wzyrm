import { canCopyBrowserImage, selectionCopyLabel } from './actionLabels.ts';
import type { Piece } from './pieces.ts';
import type { ShelfEntry } from './shelf.ts';
import type { Attachment, Item, ItemRef } from './types.ts';

export type ReferenceCopyUnit =
  | { kind: 'file'; file: Attachment; isRegion: boolean }
  | { kind: 'text'; text: string; isUrl: boolean; itemId: string };

export type CardCopyPlan =
  | { kind: 'selected'; available: true; label: string; files: Attachment[] }
  | { kind: 'text'; available: true; label: string; text: string }
  | { kind: 'file'; available: true; label: string; file: Attachment; isSavedRegion: boolean }
  | {
      kind: 'reference-files';
      available: true;
      label: string;
      files: Attachment[];
      hasRegion: boolean;
    }
  | {
      kind: 'reference-text';
      available: true;
      label: string;
      text: string;
      allUrls: boolean;
      count: number;
    }
  | {
      kind: 'reference-mixed';
      available: true;
      label: string;
      units: ReferenceCopyUnit[];
      hasRegion: boolean;
    }
  | {
      kind: 'unavailable';
      available: false;
      label: string;
      reason: string;
    };

export interface CardCopyInput {
  item: Item;
  selectedFiles: readonly Attachment[];
  visible: readonly Attachment[];
  savedRegion?: Attachment;
  collection: readonly ShelfEntry[];
  references: readonly ItemRef[];
  source: Piece | null;
  desktop: boolean;
  browserImageCopy?: boolean;
}

export function resolveCardCopyPlan({
  item,
  selectedFiles,
  visible,
  savedRegion,
  collection,
  references,
  source,
  desktop,
  browserImageCopy = canCopyBrowserImage()
}: CardCopyInput): CardCopyPlan {
  if (selectedFiles.length) {
    return {
      kind: 'selected',
      available: true,
      label: selectionCopyLabel(selectedFiles, desktop, browserImageCopy).label,
      files: [...selectedFiles]
    };
  }

  const directText = item.body.trim() ? item.body : item.links?.[0]?.url || '';
  if (directText) {
    return {
      kind: 'text',
      available: true,
      label: 'Copy content',
      text: directText
    };
  }

  const directFile = savedRegion || visible[0];
  if (directFile) {
    return {
      kind: 'file',
      available: true,
      label: 'Copy content',
      file: directFile,
      isSavedRegion: Boolean(savedRegion)
    };
  }

  const units: ReferenceCopyUnit[] = [];
  const seenFiles = new Set<string>();
  let offlineCount = 0;

  const pushFile = (file: Attachment, isRegion: boolean) => {
    if (file.source_offline) {
      offlineCount++;
      return;
    }
    if (seenFiles.has(file.id)) return;
    seenFiles.add(file.id);
    units.push({ kind: 'file', file, isRegion });
  };

  const pushItemText = (target: Item) => {
    if (target.body.trim()) {
      units.push({ kind: 'text', text: target.body, isUrl: false, itemId: target.id });
      return;
    }
    const url = target.links?.[0]?.canonical_url || target.links?.[0]?.url;
    if (url) {
      units.push({ kind: 'text', text: url, isUrl: true, itemId: target.id });
    }
  };

  if (collection.length) {
    for (const entry of collection) {
      if (entry.attachment) pushFile(entry.attachment, false);
      else if (entry.region) pushFile(entry.region, true);
      else if (entry.item.attachments?.length) {
        for (const att of entry.item.attachments) pushFile(att, false);
      } else {
        pushItemText(entry.item);
      }
    }
  } else if (!source && references.length) {
    for (const ref of references) {
      const target = ref.target;
      if (!target || target.deleted_at || target._queued) continue;
      if (target.attachments?.length) {
        for (const att of target.attachments) pushFile(att, false);
      } else {
        pushItemText(target);
      }
    }
  }

  if (!units.length) {
    const isRefPost =
      item.metadata?.kind === 'shelf_collection' ||
      source?.derived_kind === 'tab_collection' ||
      Boolean(item.refs?.some((ref) => ref.relation !== 'copy'));
    if (offlineCount > 0) {
      return {
        kind: 'unavailable',
        available: false,
        label: 'Copy unavailable: referenced files are offline',
        reason: 'Referenced files are offline'
      };
    }
    if (isRefPost) {
      return {
        kind: 'unavailable',
        available: false,
        label: 'Copy unavailable: referenced items unavailable',
        reason: 'Referenced items unavailable'
      };
    }
    return {
      kind: 'unavailable',
      available: false,
      label: 'Nothing to copy',
      reason: 'Nothing to copy'
    };
  }

  const fileUnits = units.filter((u): u is Extract<ReferenceCopyUnit, { kind: 'file' }> => u.kind === 'file');
  const textUnits = units.filter((u): u is Extract<ReferenceCopyUnit, { kind: 'text' }> => u.kind === 'text');

  if (fileUnits.length && !textUnits.length) {
    const files = fileUnits.map((u) => u.file);
    const hasRegion = fileUnits.some((u) => u.isRegion);
    const label = desktop
      ? files.length === 1
        ? files[0].kind === 'image'
          ? 'Copy referenced image'
          : 'Copy referenced file'
        : 'Copy referenced files'
      : files.length === 1 && files[0].kind === 'image' && browserImageCopy
        ? 'Copy referenced image'
        : files.length > 1
          ? 'Copy reference links'
          : 'Copy reference link';
    return { kind: 'reference-files', available: true, label, files, hasRegion };
  }

  if (textUnits.length && !fileUnits.length) {
    const allUrls = textUnits.every((u) => u.isUrl);
    const text = textUnits.map((u) => u.text).join(allUrls ? '\n' : '\n\n');
    const label = allUrls
      ? textUnits.length > 1
        ? 'Copy reference links'
        : 'Copy reference link'
      : 'Copy reference content';
    return { kind: 'reference-text', available: true, label, text, allUrls, count: textUnits.length };
  }

  return {
    kind: 'reference-mixed',
    available: true,
    label: desktop ? 'Copy referenced items' : 'Copy reference content',
    units,
    hasRegion: fileUnits.some((u) => u.isRegion)
  };
}

export function referenceCopyToast(result: string): string | null {
  if (result === 'File link copied') return 'Reference link copied';
  if (result === 'File links copied') return 'Reference links copied';
  return null;
}

export function formatMixedReferenceText(
  units: readonly ReferenceCopyUnit[],
  linkOf: (file: Attachment) => string
): string {
  return units.map((unit) => (unit.kind === 'file' ? linkOf(unit.file) : unit.text)).join('\n');
}
