import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash, generateKeyPairSync, sign } from 'node:crypto';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { generateManifest } from './generate-updater-manifest.mjs';

// Synthetic Tauri signatures. The test key exists only in this process.
const { publicKey, privateKey } = generateKeyPairSync('ed25519');
const encode = data => Buffer.from(data).toString('base64');
const id = Buffer.from('12345678');
const packet = Buffer.concat([Buffer.from('Ed'), id, Buffer.from(publicKey.export({ format: 'jwk' }).x, 'base64url')]);
const pubkey = encode(`untrusted comment: test public key\n${encode(packet)}\n`);
const mac = 'wzyrm_0.3.2_aarch64.app.tar.gz';
const intel = 'wzyrm_0.3.2_x64.app.tar.gz';
const nsis = 'wzyrm_0.3.2_x64-setup.exe';
const linux = 'wzyrm_0.3.2_amd64.AppImage';
const notes = '### Updates\n\n- Keep **formatting** & line breaks.\n- 日本語';

function fixture(t) {
  const dir = mkdtempSync(join(tmpdir(), 'wzyrm-manifest-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const args = {
    tag: 'v0.3.2', repo: 'user1303836/wzyrm', 'assets-dir': dir, 'notes-file': join(dir, 'notes.md'),
    'pub-date': '2026-12-15T18:00:00Z', out: join(dir, 'latest.json')
  };
  writeFileSync(args['notes-file'], notes + '\n');

  function add(name, version = args.tag.slice(1)) {
    const data = Buffer.from('bundle ' + name);
    const raw = sign(null, createHash('blake2b512').update(data).digest(), privateKey);
    const filename = name.endsWith('.app.tar.gz') ? 'wzyrm.app.tar.gz' : name;
    const comment = `timestamp:1797357600\tfile:${filename}\tversion:${version}`;
    const global = sign(null, Buffer.concat([raw, Buffer.from(comment)]), privateKey);
    const signature = encode([
      'untrusted comment: signature from tauri secret key',
      encode(Buffer.concat([Buffer.from('ED'), id, raw])),
      'trusted comment: ' + comment, encode(global), ''
    ].join('\n'));
    writeFileSync(join(dir, name), data);
    writeFileSync(join(dir, name + '.sig'), signature + '\r\n');
    return signature;
  }
  function run() {
    const command = fileURLToPath(new URL('./generate-updater-manifest.mjs', import.meta.url));
    const flags = Object.entries(args).flatMap(([key, value]) => ['--' + key, value]);
    return spawnSync(process.execPath, [command, ...flags], { encoding: 'utf8' });
  }
  async function generate() {
    await generateManifest(args, pubkey);
    return JSON.parse(readFileSync(args.out, 'utf8'));
  }
  return { dir, args, add, generate, run };
}

test('the four targets use exact GitHub URLs, distinct Mac archives and NSIS for Windows', async t => {
  const { add, args, generate } = fixture(t);
  const url = 'https://github.com/user1303836/wzyrm/releases/download/v0.3.2/';
  const platforms = {};
  for (const [target, asset] of [
    ['darwin-aarch64', mac], ['darwin-x86_64', intel], ['windows-x86_64', nsis], ['linux-x86_64', linux]
  ]) platforms[target] = { url: url + asset, signature: add(asset) };
  assert.notEqual(platforms['darwin-aarch64'].signature, platforms['darwin-x86_64'].signature);
  assert.deepEqual(await generate(), { version: '0.3.2', notes, pub_date: args['pub-date'], platforms });
});

test('MSI installs stay on MSI while the standard Windows target uses NSIS', async t => {
  const { add, generate } = fixture(t);
  const msi = 'wzyrm_0.3.2_x64_en-US.msi';
  const nsisSignature = add(nsis);
  const msiSignature = add(msi);
  const { platforms } = await generate();
  const url = 'https://github.com/user1303836/wzyrm/releases/download/v0.3.2/';
  assert.deepEqual(platforms['windows-x86_64'], { url: url + nsis, signature: nsisSignature });
  assert.deepEqual(platforms['windows-x86_64-msi'], { url: url + msi, signature: msiSignature });
});

test('a single platform and a prerelease tag produce a valid subset for a fork', async t => {
  const { add, args, generate } = fixture(t);
  args.tag = 'v1.2.3-rc.1';
  args.repo = 'fork/preview';
  const asset = 'wzyrm_1.2.3-rc.1_amd64.AppImage';
  const signature = add(asset);
  const result = await generate();
  assert.equal(result.version, '1.2.3-rc.1');
  assert.deepEqual(result.platforms, {
    'linux-x86_64': { url: 'https://github.com/fork/preview/releases/download/v1.2.3-rc.1/' + asset, signature }
  });
});

test('long notes are capped without splitting a Unicode character', async t => {
  const { add, args, generate } = fixture(t);
  add(mac);
  const keep = 'a'.repeat(4094) + '𐐀';
  writeFileSync(args['notes-file'], keep + 'more notes');
  assert.equal((await generate()).notes, keep + '…');
});

test('the CLI skips unsigned builds without writing a manifest', t => {
  const { args, run } = fixture(t);
  const result = run();
  assert.equal(result.status, 0, result.stderr);
  assert.match(result.stdout, /No \.sig files.*unsigned/i);
  assert.equal(existsSync(args.out), false);
});

test('standalone verification checks the embedded key, bytes, version and signed Mac filename', t => {
  const { dir, args, add } = fixture(t);
  const script = join(dir, 'scripts/generate-updater-manifest.mjs');
  const config = join(dir, 'desktop/src-tauri/tauri.conf.json');
  mkdirSync(join(dir, 'scripts'));
  mkdirSync(join(dir, 'desktop/src-tauri'), { recursive: true });
  copyFileSync(new URL('./generate-updater-manifest.mjs', import.meta.url), script);
  writeFileSync(config, JSON.stringify({ plugins: { updater: { pubkey } } }));
  const archive = join(dir, mac);
  const run = () => spawnSync(process.execPath, [script, '--verify-asset', archive, '0.3.2'], { encoding: 'utf8' });
  add(mac);
  const valid = run();
  assert.equal(valid.status, 0, valid.stderr);
  assert.match(valid.stdout, /Verified updater signature and signed version/);
  assert.equal(existsSync(args.out), false);
  writeFileSync(archive, 'changed');
  assert.match(run().stderr, /does not match the asset/);
  add(mac, '0.3.1');
  assert.match(run().stderr, /signed version/);
  add(mac, '0.3.2\tversion:0.3.3');
  assert.match(run().stderr, /signed version/);
  add(nsis);
  copyFileSync(join(dir, nsis), archive);
  copyFileSync(join(dir, nsis + '.sig'), archive + '.sig');
  assert.match(run().stderr, /signed Mac filename/);
  writeFileSync(archive + '.sig', 'a'.repeat(16385));
  assert.match(run().stderr, /small signature file/);
  add(mac);
  copyFileSync(new URL('../desktop/src-tauri/tauri.conf.json', import.meta.url), config);
  assert.match(run().stderr, /wrong updater key/);
});

test('empty, malformed and wrong-key signatures fail the CLI without writing a partial result', t => {
  const { dir, args, add, run } = fixture(t);
  for (const sig of ['', '!', encode('not a minisign signature'), add(mac)]) {
    writeFileSync(join(dir, mac + '.sig'), sig);
    const result = run();
    assert.equal(result.status, 1);
    assert.ok(result.stderr.includes(mac + '.sig'), result.stderr);
    assert.equal(existsSync(args.out), false);
  }
});

test('rejects changed bytes, missing assets, mismatched versions and ambiguous Mac filenames', async t => {
  const { dir, add, args, generate } = fixture(t);
  add(intel);
  add(mac);
  writeFileSync(join(dir, mac), 'other architecture');
  await assert.rejects(generate(), /does not match the asset/);
  rmSync(join(dir, mac));
  await assert.rejects(generate(), /ENOENT/);
  add(mac, '0.3.1');
  await assert.rejects(generate(), /signed version/);
  add(mac);
  add('wzyrm.app.tar.gz');
  await assert.rejects(generate(), /Unexpected updater asset/);
  assert.equal(existsSync(args.out), false);
});

test('rejects malformed release metadata', async t => {
  const { args, add, generate } = fixture(t);
  add(linux);
  for (const [key, value] of [
    ['repo', 'a/b/c'], ['repo', 'user/..'], ['tag', 'v01.1.1'], ['tag', 'v0.3.2-02'],
    ['pub-date', 'today'], ['pub-date', '2026-02-30T05:20:03Z'], ['pub-date', '2026-02-28T24:00:00Z']
  ]) {
    const old = args[key];
    args[key] = value;
    await assert.rejects(generate(), /Invalid/);
    args[key] = old;
  }
});
