import { HttpError } from './api.ts';

export type ChannelFolder = { local_folder: string; online: boolean };
export type FolderImportResult = { imported: number; skipped: number; errors: number; more?: boolean };

export function folderImportSummary(result: FolderImportResult) {
  const { imported, skipped, errors, more } = result;
  const lines = [`Imported ${imported} ${imported === 1 ? 'file' : 'files'}.`];
  if (skipped) lines.push(`Skipped ${skipped}.`);
  if (errors) lines.push(`Couldn’t read ${errors} ${errors === 1 ? 'file' : 'files'}.`);
  if (more) lines.push('Run import again to continue.');
  return lines.join(' ');
}

export function folderError(error: unknown) {
  if (error instanceof HttpError) {
    if (error.status === 403) return 'You need owner access to manage folders on this hub.';
    if (error.status === 404) return 'This channel or hub doesn’t support local folders.';
    if ([400, 409, 503].includes(error.status) && error.data?.error) return error.message;
  }
  return 'Couldn’t reach the folder. Check your hub connection and try again.';
}
