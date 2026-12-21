import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { stampInstaller } from './stamp-macos-installer.mjs';

const source = readFileSync(new URL('../install.sh', import.meta.url), 'utf8');
const arm = 'a1'.repeat(32);
const intel = 'b2'.repeat(32);
const sums = (version = '1.2.3') => [
  intel.toUpperCase() + ' *wzyrm_' + version + '_x64.dmg',
  intel + '  wzyrm_' + version + '_aarch64.dmg.sig',
  arm + '  wzyrm_' + version + '_aarch64.dmg',
  arm + '  wzyrm_0.9.8_x64.dmg',
  intel + '  install.sh',
  ''
].join('\r\n');

test('only the three pins change, using the exact DMG names, even with unrelated assets', () => {
  for (const version of ['1.2.3', '1.2.3-rc.2']) {
    const expected = source.replace(/^release=.+$/m, 'release=' + version)
      .replace(/^arm_sha=.+$/m, 'arm_sha=' + arm).replace(/^intel_sha=.+$/m, 'intel_sha=' + intel);
    const stamped = stampInstaller(source, 'v' + version, sums(version));
    assert.equal(stamped, expected);
    assert.equal(stampInstaller(stamped, version, sums(version)), stamped);
    execFileSync('sh', ['-n'], { input: stamped });
  }
});

test('missing, duplicate or malformed checksums fail for either Mac architecture', () => {
  for (const arch of ['aarch64', 'x64']) {
    const name = 'wzyrm_1.2.3_' + arch + '.dmg';
    const row = sums().split('\r\n').find(line => line.endsWith(name));
    for (const replacement of ['', row + '\n' + row, row + '\ninvalid  ' + name, row + ' trailing',
      'a'.repeat(63) + '  ' + name, 'a'.repeat(65) + '  ' + name, 'z'.repeat(64) + '  ' + name,
      row.replace(name, '../' + name), row.replace('1.2.3', '1.2.4')]) {
      assert.throws(() => stampInstaller(source, 'v1.2.3', sums().replace(row, replacement)),
        error => error.message.includes('checksum for ' + name));
    }
  }
});

test('invalid versions cannot be interpolated into shell code', () => {
  for (const tag of ['v1.2', 'v01.2.3', '1000000000.0.0', 'v1.2.3-rc.01', 'v1.2.3-rc..1',
    'v1.2.3\n', 'v1.2.3; exit', 'v1.2.3-$(id)', '../1.2.3']) {
    assert.throws(() => stampInstaller(source, tag, sums()), /Invalid release tag/);
  }
});

test('a missing or ambiguous pin or an invalid shell template stops stamping', () => {
  for (const key of ['release', 'arm_sha', 'intel_sha']) {
    for (const template of [source.replace('\n' + key + '=', '\nother='), source + key + '=duplicate\n']) {
      assert.throws(() => stampInstaller(template, 'v1.2.3', sums()), new RegExp('exactly one ' + key));
    }
  }
  assert.throws(() => stampInstaller(source + 'if true; then\n', 'v1.2.3', sums()), /sh -n/);
});

test('the CLI reads the root source and writes a new release file only after validation', t => {
  const dir = mkdtempSync(join(tmpdir(), 'wzyrm-stamp-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const script = fileURLToPath(new URL('./stamp-macos-installer.mjs', import.meta.url));
  const manifest = join(dir, 'SHA256SUMS.txt');
  const output = join(dir, 'install.sh');
  const run = () => spawnSync(process.execPath, [script, 'v1.2.3', manifest, output], { cwd: dir, encoding: 'utf8' });
  writeFileSync(manifest, '');
  const invalid = run();
  assert.equal(invalid.status, 1);
  assert.match(invalid.stderr, /checksum for wzyrm_1\.2\.3_aarch64\.dmg/);
  assert.ok(!existsSync(output));
  writeFileSync(manifest, sums());
  const result = run();
  assert.equal(result.status, 0, result.stderr);
  assert.equal(readFileSync(output, 'utf8'), stampInstaller(source, 'v1.2.3', sums()));
  assert.equal(readFileSync(manifest, 'utf8'), sums());
  assert.equal(run().status, 1);
  assert.equal(readFileSync(new URL('../install.sh', import.meta.url), 'utf8'), source);
});
