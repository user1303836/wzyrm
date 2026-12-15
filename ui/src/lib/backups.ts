import { formatBytes, formatDateDivider, formatTimeShort } from './format.ts';
import type { BackupCoverage, BackupStatus, BackupDestination, BackupProvider } from './types';

export function backupDate(iso: string) {
  return formatDateDivider(iso) + ' at ' + formatTimeShort(iso);
}

export function backupError(text: string) {
  const value = text.trim() || 'Couldn’t reach the hub. Try again.';
  return value.charAt(0).toUpperCase() + value.slice(1) + (/[.!?]$/.test(value) ? '' : '.');
}

export function count(n: number, label: string) {
  return n.toLocaleString() + ' ' + label + (n === 1 ? '' : 's');
}

export function linkedCount(c: BackupCoverage) {
  return c.linked_included + c.linked_excluded + c.linked_unavailable;
}

export function backupTitle(s: BackupStatus) {
  if (!s.last_success_at) return 'Waiting for the first backup';
  if (s.verification_level === 'cloud_verified') return 'Last verified cloud backup';
  if (s.verification_level === 'folder_verified') {
    return s.synced_folder ? 'Saved to synced folder · Cloud upload unconfirmed' : 'Saved to backup folder';
  }
  return 'Last backup';
}

export function destinationName(provider?: BackupDestination) {
  switch (provider) {
    case 'gdrive': return 'Google Drive';
    case 'dropbox': return 'Dropbox';
    case 'onedrive': return 'OneDrive';
    default: return 'Backup folder';
  }
}

export function unavailableReason(p: BackupProvider, localHub: boolean) {
  if (!p.configured) return 'Sign-in isn’t set up on this hub';
  if (p.local_only && !localHub) return 'Sign in from the hub computer';
  return '';
}

const phases: Record<string, string> = {
  checking: 'Checking backup files',
  originals: 'Protecting originals',
  snapshot: 'Encrypting the library',
  publishing: 'Verifying the new recovery point',
  retention: 'Keeping the latest seven backups',
  verifying: 'Verifying the backup',
  verifying_files: 'Verifying files',
  restoring: 'Restoring files',
  reopening: 'Reopening the library',
  inspecting: 'Finding recovery points',
  configuring: 'Saving backup settings',
  disconnecting: 'Disconnecting'
};

export function backupProgress({ phase, completed, total }: BackupStatus['progress']) {
  const name = phase && phases[phase] || 'Checking the destination';
  if (!total) return name + '…';
  const format = phase === 'restoring' || phase === 'verifying_files' ? (n: number) => n.toLocaleString() : formatBytes;
  return name + ' · ' + format(completed) + ' of ' + format(total);
}
