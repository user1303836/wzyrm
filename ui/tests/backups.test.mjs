import assert from 'node:assert/strict';
import test from 'node:test';
import {
  backupDate, backupError, backupProgress, backupTitle, count, destinationName, linkedCount, unavailableReason
} from '../src/lib/backups.ts';

test('backup status keeps a previous success distinct from the latest attempt', () => {
  const time = new Date().toISOString();
  const firstFailure = { last_attempt_at: time, last_status: 'failed', verification_level: 'unverified' };
  assert.equal(backupTitle(firstFailure), 'Waiting for the first backup');
  const saved = { ...firstFailure, last_success_at: time, verification_level: 'folder_verified' };
  assert.equal(backupTitle(saved), 'Saved to backup folder');
  assert.equal(backupTitle({ ...saved, synced_folder: true }), 'Saved to synced folder · Cloud upload unconfirmed');
  assert.equal(backupTitle({ ...saved, verification_level: 'cloud_verified' }), 'Last verified cloud backup');
  assert.match(backupDate(time), /^Today at /);
  assert.equal(backupError('backup folder unavailable. Reconnect the drive'), 'Backup folder unavailable. Reconnect the drive.');
  assert.equal(backupError('The previous backup was interrupted.'), 'The previous backup was interrupted.');
});

test('cloud options distinguish registration and loopback restrictions', () => {
  assert.match(unavailableReason({ configured: false }, true), /isn’t set up/);
  const p = { configured: true, local_only: true };
  assert.match(unavailableReason(p, false), /hub computer/);
  assert.equal(unavailableReason(p, true), '');
  assert.equal(unavailableReason({ configured: true, local_only: false }, false), '');
  assert.deepEqual(['gdrive', 'dropbox', 'onedrive', 'folder'].map(destinationName), ['Google Drive', 'Dropbox', 'OneDrive', 'Backup folder']);
});

test('backup coverage and progress distinguish file counts and byte totals', () => {
  assert.equal(linkedCount({ linked_excluded: 2, linked_unavailable: 1, linked_included: 3 }), 6);
  assert.equal(count(1, 'file'), '1 file');
  assert.equal(count(7, 'recovery point'), '7 recovery points');
  assert.equal(backupProgress({ phase: 'originals', completed: 1024, total: 2048 }), 'Protecting originals · 1.0 KB of 2.0 KB');
  assert.equal(backupProgress({ phase: 'restoring', completed: 1, total: 2 }), 'Restoring files · 1 of 2');
  assert.equal(backupProgress({ phase: 'verifying_files', completed: 1, total: 6 }), 'Verifying files · 1 of 6');
  assert.equal(backupProgress({ phase: 'checking', completed: 0, total: 0 }), 'Checking backup files…');
});
