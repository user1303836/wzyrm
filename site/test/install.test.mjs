import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  chmodSync, closeSync, cpSync, existsSync, mkdirSync, mkdtempSync, openSync, readdirSync, readFileSync,
  rmSync, symlinkSync, writeFileSync
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import test from 'node:test';
import { stampInstaller } from '../../scripts/stamp-macos-installer.mjs';
import { fallback } from '../public/assets/releases.js';

const installer = readFileSync(new URL('../../install.sh', import.meta.url), 'utf8');
const command = readFileSync(new URL('./fixtures/install-command.sh', import.meta.url), 'utf8');
const release = fallback.tag.slice(1);
const digest = value => createHash('sha256').update(value).digest('hex');
const read = path => readFileSync(path, 'utf8');

test('the shipped installer and website pin the same published release, with no shell hooks or security overrides', () => {
  for (const pin of ['release=' + release, 'arm_sha=' + fallback.assets.silicon.sha256,
    'intel_sha=' + fallback.assets.intel.sha256]) assert.ok(installer.split('\n').includes(pin), pin);
  assert.doesNotMatch(installer, /^\s*(sudo|eval|source|open|spctl|kill|pkill)\b|xattr\s+-\w*[dcrw]\w*\s+com\.apple|codesign\s+--sign/m);
  const headers = readFileSync(new URL('../public/_headers', import.meta.url), 'utf8');
  const global = headers.split('\n\n')[0];
  assert.match(global, /X-Content-Type-Options: nosniff/);
  assert.match(global, /frame-ancestors 'none'/);
  assert.match(global, /script-src 'self';/);
  const route = headers.split('\n/install.sh\n')[1].split('\n\n')[0];
  assert.match(route, /Content-Type: text\/plain; charset=utf-8/);
  assert.match(route, /Cache-Control: no-store, no-transform/);
  assert.match(route, /Content-Security-Policy: default-src 'none';.*sandbox/);
});

function lab(t, version = release) {
  const root = mkdtempSync(join(tmpdir(), 'wzyrm-install-test-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const path = (...parts) => join(root, ...parts);
  const dest = path('Install here');
  const target = join(dest, 'wzyrm.app');
  const source = path('source/wzyrm.app');
  const bin = join(source, 'Contents/MacOS');
  const tmp = path('tmp');
  for (const folder of [bin, path('bin'), path('release'), dest, tmp]) mkdirSync(folder, { recursive: true });
  const plist = [
    'CFBundleIdentifier io.wzyrm.desktop', 'CFBundleExecutable wzyrm-desktop',
    'CFBundleShortVersionString ' + version
  ].join('\n');
  writeFileSync(join(source, 'Contents/Info.plist'), plist);
  for (const file of ['wzyrm-desktop', 'wzyrmd']) writeFileSync(join(bin, file), 'new', { mode: 0o755 });
  for (const tool of ['uname', 'sw_vers', 'sysctl', 'curl', 'diskutil', 'hdiutil', 'plutil', 'codesign', 'ditto',
    'lsof', 'xattr', 'gktool', 'mv', 'open', 'sudo']) {
    writeFileSync(path('bin', tool), command, { mode: 0o755 });
  }
  const arm = 'wzyrm_' + version + '_aarch64.dmg';
  const intel = 'wzyrm_' + version + '_x64.dmg';
  const manifest = path('release/SHA256SUMS.txt');
  const row = digest(arm) + '  ' + arm;
  for (const name of [arm, intel]) writeFileSync(path('release', name), name);
  writeFileSync(manifest, [row, digest(intel).toUpperCase() + ' *' + intel, ''].join('\r\n'));

  // Substitute the system paths only in the test process. The public script never accepts a tool directory.
  const template = installer.replace('export PATH=/', 'export PATH="$LAB/bin":/')
    .replace('system_apps=/Applications', 'system_apps="$LAB/system"');
  const script = stampInstaller(template, version, read(manifest));
  assert.ok(script.includes('system_apps="$LAB/system"') && script.includes('export PATH="$LAB/bin":/'));
  function run(env = {}, input = script) {
    const result = spawnSync('/bin/sh', ['-s'], {
      cwd: root, input, encoding: 'utf8', timeout: 15000,
      env: {
        LAB: root, HOME: path('home'), TMPDIR: tmp, WZYRM_INSTALL_DIR: dest, VERSION: version, OS: 'Darwin',
        SYSTEM: '27.0.1', CPU: 'arm64', TRANSLATED: '0', MODERN: '1', FAULT: '', ...env
      }
    });
    assert.ifError(result.error);
    const calls = existsSync(path('calls')) ? read(path('calls')) : '';
    assert.doesNotMatch(calls, /^(open|sudo) /m);
    return { ...result, calls };
  }
  function previous() {
    cpSync(source, target, { recursive: true });
    writeFileSync(join(target, 'old'), 'previous');
  }
  function clean() {
    assert.deepEqual(readdirSync(tmp), []);
    assert.deepEqual(readdirSync(dest).filter(file => file.startsWith('.wzyrm-install')), []);
  }
  return { run, previous, clean, template, script, path, dest, target, bin, plist, source, manifest, arm, row };
}

for (const [system, cpu, translated, modern, expected] of [
  ['13.6', 'x86_64', '0', '0', 'x64'], ['14.0', 'arm64', '0', '0', 'aarch64'],
  ['15.7', 'x86_64', '1', '0', 'aarch64'], ['26.0', 'x86_64', '0', '0', 'x64'],
  ['27.0.1', 'arm64', '0', '1', 'aarch64']
]) {
  test('mock macOS ' + system + ' on ' + cpu + ' selects ' + expected + ' and mounts read-only', t => {
    const f = lab(t);
    const r = f.run({ SYSTEM: system, CPU: cpu, TRANSLATED: translated, MODERN: modern });
    assert.equal(r.status, 0, r.stderr);
    assert.equal(r.stderr, '');
    assert.ok(r.calls.includes('/wzyrm_' + release + '_' + expected + '.dmg'));
    assert.equal(r.calls.match(/^curl -q -fsSL --proto =https --proto-redir =https/gm)?.length, 2);
    assert.match(r.calls, modern === '1' ? /diskutil image attach --readOnly --nobrowse/ : /hdiutil attach -readonly/);
    assert.equal(r.calls.match(/^codesign --verify --deep --strict --architecture/gm)?.length, 2);
    assert.equal(r.calls.match(/^codesign --verify --strict --architecture .*\/wzyrmd$/gm)?.length, 2);
    assert.match(r.calls, /xattr -rs [^\n]+\ngktool scan /);
    assert.equal(read(join(f.target, 'Contents/MacOS/wzyrmd')), 'new');
    assert.ok(r.stdout.includes("open '" + f.target + "'"));
    f.clean();
  });
}

test('chooses a writable system folder or the personal Applications folder without a terminal', t => {
  for (const writable of [true, false]) {
    const f = lab(t);
    if (writable) mkdirSync(f.path('system'));
    const r = f.run({ WZYRM_INSTALL_DIR: '', FAULT: 'busy' });
    assert.equal(r.status, 0, r.stderr);
    assert.ok(existsSync(f.path(writable ? 'system' : 'home/Applications', 'wzyrm.app')));
    assert.match(r.calls, /hdiutil detach/);
    f.clean();
  }
});

test('an explicit path stays literal, including quotes and shell metacharacters, and never silently falls back', t => {
  const f = lab(t);
  const folder = f.path("It's here $(exit 1)");
  const r = f.run({ WZYRM_INSTALL_DIR: folder });
  assert.equal(r.status, 0, r.stderr);
  assert.ok(r.stdout.includes("open '" + folder.replaceAll("'", "'\\''") + "/wzyrm.app'"));
  const blocker = f.path('file');
  writeFileSync(blocker, '');
  assert.notEqual(f.run({ WZYRM_INSTALL_DIR: blocker }).status, 0);
  assert.equal(existsSync(f.path('home/Applications/wzyrm.app')), false);
  f.clean();
});

test('an explicitly chosen version requires its own matching trusted pin', t => {
  const f = lab(t, '9.3.7');
  const r = f.run({ WZYRM_VERSION: 'v9.3.7', WZYRM_SHA256: digest(f.arm) }, f.template);
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /Installed wzyrm v9\.3\.7/);
  f.clean();
});

test('a stamped prerelease installs its own DMG but cannot silently replace the stable version', t => {
  const version = '1.2.3-rc.1';
  const f = lab(t, version);
  f.previous();
  writeFileSync(join(f.target, 'Contents/Info.plist'), f.plist.replace(version, '1.2.3'));
  const blocked = f.run();
  assert.equal(blocked.status, 1);
  assert.doesNotMatch(blocked.calls, /curl /);
  assert.equal(read(join(f.target, 'old')), 'previous');
  const explicit = f.run({ WZYRM_VERSION: version });
  assert.equal(explicit.status, 0, explicit.stderr);
  assert.ok(explicit.stdout.includes('Installed wzyrm v' + version));
  f.clean();
});

test('unsupported platforms and malformed or conflicting inputs stop before any download', t => {
  const f = lab(t);
  for (const env of [
    { OS: 'Linux' }, { SYSTEM: '12.6' }, { CPU: 'powerpc' }, { WZYRM_INSTALL_DIR: '../folder' },
    { WZYRM_INSTALL_DIR: '/bad\npath' }, { WZYRM_VERSION: 'v1.2.3\n4.5.6' }, { WZYRM_VERSION: '00.1.2' },
    { WZYRM_VERSION: 'bad/../../$(x)' }, { WZYRM_VERSION: 'v9.8.7' }, { WZYRM_SHA256: 'c'.repeat(64) }
  ]) {
    const r = f.run(env);
    assert.equal(r.status, 1, JSON.stringify(env));
    assert.doesNotMatch(r.calls, /curl /);
    f.clean();
  }
});

test('truncated piped input cannot start an install', t => {
  const f = lab(t);
  const r = f.run({}, f.script.slice(0, f.script.indexOf('  installed=1')));
  assert.notEqual(r.status, 0);
  assert.equal(r.calls, '');
  f.clean();
});

test('missing, duplicate, malformed, untrusted and mismatched checksums fail before mounting', t => {
  const f = lab(t);
  f.previous();
  for (const data of ['', f.row + '\n' + f.row, 'bad  ' + f.arm, f.row + ' injected', digest('swapped') + '  ' + f.arm, f.row]) {
    writeFileSync(f.manifest, data);
    writeFileSync(f.path('release', f.arm), 'swapped');
    const r = f.run();
    assert.equal(r.status, 1, data);
    assert.match(r.stderr, /checksum|SHA-256/);
    assert.doesNotMatch(r.calls, /attach|codesign/);
    assert.equal(read(join(f.target, 'old')), 'previous');
    f.clean();
  }
});

test('a linked, missing, non-executable, misidentified or wrong-version bundle never reaches the destination', t => {
  for (const bad of ['symlink', 'missing', 'mode', 'identifier', 'version', 'executable']) {
    const f = lab(t);
    f.previous();
    const hub = join(f.bin, 'wzyrmd');
    if (bad === 'missing' || bad === 'symlink') rmSync(hub);
    if (bad === 'symlink') symlinkSync('wzyrm-desktop', hub);
    if (bad === 'mode') chmodSync(hub, 0o644);
    const change = { identifier: 'io.wzyrm.desktop', version: release, executable: 'wzyrm-desktop' }[bad];
    if (change) writeFileSync(join(f.source, 'Contents/Info.plist'), f.plist.replace(change, 'wrong'));
    const r = f.run();
    assert.equal(r.status, 1, bad);
    assert.equal(read(join(f.target, 'old')), 'previous');
    f.clean();
  }
});

for (const fault of ['network', 'quarantined-dmg', 'attach', 'source', 'copy', 'stage', 'hub', 'quarantine', 'unreadable',
  'policy', 'desktop', 'daemon', 'probe', 'late', 'move', 'interrupt']) {
  test('preserves the previous copy and cleans up after ' + fault, t => {
    const f = lab(t);
    f.previous();
    const r = f.run({ FAULT: fault });
    assert.equal(r.status, 1, r.stdout + r.stderr);
    assert.doesNotMatch(r.stdout, /Installed wzyrm/);
    assert.equal(read(join(f.target, 'old')), 'previous');
    if (fault === 'attach') assert.match(r.stderr, /fixture mount error/);
    if (fault === 'quarantined-dmg') assert.doesNotMatch(r.calls, /attach/);
    if (fault === 'quarantine') assert.match(r.calls, /ditto /);
    if (fault === 'policy') assert.match(r.stderr, /fixture policy denial/);
    if (fault === 'desktop' || fault === 'daemon') assert.doesNotMatch(r.calls, /curl /);
    if (fault === 'late') assert.match(r.stderr, /Quit wzyrm/);
    f.clean();
  });
}

test('leaves an unmountable image intact, with a recovery path', t => {
  const f = lab(t);
  const r = f.run({ FAULT: 'detach' });
  assert.equal(r.status, 1);
  assert.match(r.stderr, /fixture eject error.*\n[\s\S]*Eject the disk image/);
  assert.equal(readdirSync(f.path('tmp')).length, 1);
  assert.equal(existsSync(f.target), false);
});

test('does not follow a target symlink, replace unrelated files or enter another installation', t => {
  for (const kind of ['link', 'file', 'lock']) {
    const f = lab(t);
    if (kind === 'link') symlinkSync(f.source, f.target);
    if (kind === 'file') writeFileSync(f.target, 'do not replace');
    const lock = join(f.dest, '.wzyrm-install.lock');
    if (kind === 'lock') mkdirSync(lock);
    const r = f.run();
    assert.equal(r.status, 1, kind);
    if (kind === 'file') assert.equal(read(f.target), 'do not replace');
    if (kind === 'lock') assert.ok(existsSync(lock));
    assert.ok(existsSync(f.bin));
  }
});

test('a racing target is never overwritten and the previous copy remains recoverable', t => {
  const f = lab(t);
  f.previous();
  const r = f.run({ FAULT: 'conflict' });
  assert.equal(r.status, 1);
  assert.deepEqual(readdirSync(f.target), []);
  const backup = r.stderr.match(/Previous copy retained at (.*)\/previous.app/);
  assert.ok(backup, r.stderr);
  assert.equal(read(join(backup[1], 'previous.app/old')), 'previous');
});

test('a stale installer cannot silently downgrade an existing app', t => {
  const f = lab(t);
  f.previous();
  writeFileSync(join(f.target, 'Contents/Info.plist'), f.plist.replace(release, '999.0.0'));
  const r = f.run();
  assert.equal(r.status, 1);
  assert.match(r.stderr, /newer wzyrm/);
  assert.doesNotMatch(r.calls, /curl /);
  assert.equal(read(join(f.target, 'old')), 'previous');
  f.clean();
});

test('a successful upgrade replaces rather than merges the old app', t => {
  const f = lab(t);
  f.previous();
  writeFileSync(join(f.target, 'Contents/Info.plist'), f.plist.replace(release, '0.0.1'));
  const r = f.run();
  assert.equal(r.status, 0, r.stderr);
  assert.equal(existsSync(join(f.target, 'old')), false);
  assert.equal(read(join(f.target, 'Contents/MacOS/wzyrm-desktop')), 'new');
  f.clean();
});

function nativeInstall(t, cpu) {
  assert.equal(process.platform, 'darwin', 'Native installer checks need macOS');
  const root = mkdtempSync(join(tmpdir(), 'wzyrm-native-'));
  const dest = join(root, 'Applications');
  const app = join(dest, 'wzyrm.app');
  const temp = join(root, 'tmp');
  const home = join(root, 'home');
  mkdirSync(temp);
  mkdirSync(home);
  t.after(() => {
    assert.ok(!readdirSync(temp).some(file => file.startsWith('wzyrm-install.')), 'Check mounts before cleaning ' + root);
    rmSync(root, { recursive: true, force: true });
  });
  const env = { WZYRM_INSTALL_DIR: dest, TMPDIR: temp, HOME: home };
  let input = installer;
  if (cpu) {
    mkdirSync(join(root, 'bin'));
    for (const tool of ['curl', 'uname', 'sysctl']) writeFileSync(join(root, 'bin', tool), command, { mode: 0o755 });
    symlinkSync(resolve(process.env.WZYRM_TEST_DMG_DIR), join(root, 'release'));
    Object.assign(env, { LAB: root, CPU: cpu, OS: 'Darwin', TRANSLATED: '0', VERSION: release, FAULT: '' });
    input = installer.replace('export PATH=/', 'export PATH="$LAB/bin":/');
    assert.ok(input.includes('export PATH="$LAB/bin":/'));
  }
  const run = () => spawnSync('/bin/sh', ['-s'], { cwd: root, env, input, encoding: 'utf8', timeout: 300000 });
  const result = run();
  assert.ifError(result.error);
  assert.equal(result.status, 0, result.stderr);
  assert.doesNotMatch(result.stderr, /deprecated/i);
  assert.ok(result.stdout.includes("open '" + app + "'"));
  execFileSync('/usr/bin/codesign', ['--verify', '--deep', '--strict', app]);
  assert.doesNotMatch(execFileSync('/usr/bin/xattr', ['-lr', app], { encoding: 'utf8' }), /com\.apple\.quarantine/);
  for (const name of ['wzyrm-desktop', 'wzyrmd']) {
    const fd = openSync(join(app, 'Contents/MacOS', name), 'r');
    try {
      const inUse = run();
      assert.equal(inUse.status, 1);
      assert.match(inUse.stderr, /Quit wzyrm/);
      assert.doesNotMatch(inUse.stdout, /Downloading/);
    } finally {
      closeSync(fd);
    }
  }
  assert.deepEqual(readdirSync(dest), ['wzyrm.app']);
}

if (process.env.WZYRM_TEST_DMG_DIR) {
  for (const cpu of ['arm64', 'x86_64']) test('native installer with local ' + cpu + ' DMG', t => nativeInstall(t, cpu));
}
if (process.env.WZYRM_TEST_LIVE_INSTALL === '1') {
  test('native installer with live GitHub release', t => nativeInstall(t));
}
