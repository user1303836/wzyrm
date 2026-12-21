import { execFileSync } from 'node:child_process';
import { readFileSync, realpathSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { macDmgChecksums } from './macos-checksums.mjs';

const versionPattern = /^(?:0|[1-9]\d{0,8})(?:\.(?:0|[1-9]\d{0,8})){2}(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$/;

export function stampInstaller(source, tag, checksums) {
  const release = tag.replace(/^v/, '');
  const match = versionPattern.exec(release);
  if (!match || match[1]?.split('.').some(part => /^0\d+$/.test(part))) throw new Error('Invalid release tag');
  const { arm, intel } = macDmgChecksums(release, checksums);
  for (const [key, value] of Object.entries({ release, arm_sha: arm, intel_sha: intel })) {
    const assignment = new RegExp('^' + key + '=.*$', 'gm');
    if (source.match(assignment)?.length !== 1) throw new Error('Expected exactly one ' + key + ' pin in install.sh');
    source = source.replace(assignment, key + '=' + value);
  }
  execFileSync('sh', ['-n'], { input: source, stdio: 'pipe' });
  return source;
}

if (process.argv[1] && realpathSync(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const [tag, manifest, output] = process.argv.slice(2);
    if (!tag || !manifest || !output || process.argv.length !== 5) {
      throw new Error('Usage: node scripts/stamp-macos-installer.mjs vX.Y.Z SHA256SUMS.txt OUTPUT/install.sh');
    }
    const source = readFileSync(new URL('../install.sh', import.meta.url), 'utf8');
    const stamped = stampInstaller(source, tag, readFileSync(manifest, 'utf8'));
    writeFileSync(output, stamped, { flag: 'wx' });
  } catch (error) {
    console.error('Cannot stamp install.sh: ' + error.message);
    process.exitCode = 1;
  }
}
