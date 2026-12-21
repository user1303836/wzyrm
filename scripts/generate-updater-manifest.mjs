import { createHash, createPublicKey, verify } from 'node:crypto';
import { createReadStream, lstatSync, readFileSync, readdirSync, realpathSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';

const options = ['tag', 'repo', 'assets-dir', 'notes-file', 'pub-date', 'out'];
const tagPattern = /^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$/;

function decode(value) {
  const bytes = Buffer.from(value ?? '', 'base64');
  if (!bytes.length || bytes.toString('base64') !== value) throw new Error('Invalid base64');
  return bytes;
}

function signingKey(encoded) {
  const packet = decode(decode(encoded).toString().split(/\r?\n/)[1]);
  if (packet.length !== 42 || packet.toString('ascii', 0, 2) !== 'Ed') throw new Error('Invalid updater public key');
  return {
    id: packet.subarray(2, 10),
    key: createPublicKey({
      format: 'jwk',
      key: { kty: 'OKP', crv: 'Ed25519', x: packet.subarray(10).toString('base64url') }
    })
  };
}

async function verifyAsset(path, version, { key, id }) {
  const sidecar = lstatSync(path + '.sig');
  if (!sidecar.isFile() || sidecar.size > 16384 || !lstatSync(path).isFile()) {
    throw new Error('Expected a regular updater asset and a small signature file');
  }
  const signature = readFileSync(path + '.sig', 'utf8').trim();
  const lines = decode(signature).toString().trimEnd().split(/\r?\n/);
  if (lines.length !== 4 || !lines[0].startsWith('untrusted comment: ') || !lines[2].startsWith('trusted comment: ')) {
    throw new Error('Invalid minisign envelope');
  }
  const packet = decode(lines[1]);
  if (packet.length !== 74 || packet.toString('ascii', 0, 2) !== 'ED' || !packet.subarray(2, 10).equals(id)) {
    throw new Error('Invalid signature or wrong updater key');
  }
  // Tauri signs the BLAKE2b digest and separately signs the raw signature plus the trusted comment.
  const raw = packet.subarray(10);
  const comment = lines[2].slice('trusted comment: '.length);
  if (!verify(null, Buffer.concat([raw, Buffer.from(comment)]), key, decode(lines[3]))) {
    throw new Error('Invalid signature on the trusted comment');
  }
  const fields = comment.split('\t');
  const versions = fields.filter(field => field.startsWith('version:'));
  if (versions.length !== 1 || versions[0] !== 'version:' + version) throw new Error(`Expected signed version ${version}`);
  if (path.endsWith('.app.tar.gz')) {
    const files = fields.filter(field => field.startsWith('file:'));
    if (files.length !== 1 || files[0] !== 'file:wzyrm.app.tar.gz') throw new Error('Wrong signed Mac filename');
  }
  const hash = createHash('blake2b512');
  for await (const chunk of createReadStream(path)) hash.update(chunk);
  if (!verify(null, hash.digest(), key, raw)) throw new Error('Signature does not match the asset');
  return signature;
}

export async function generateManifest(args, pubkey) {
  for (const name of options) if (!args[name]) throw new Error(`Missing --${name}`);
  const { tag, repo, 'assets-dir': dir, 'notes-file': notesFile, 'pub-date': date, out } = args;
  const match = tagPattern.exec(tag);
  if (!match || match[4]?.split('.').some(part => /^0\d+$/.test(part))) throw new Error('Invalid release tag');
  if (!/^[\w-]+\/(?!\.{1,2}$)[\w.-]+$/.test(repo)) throw new Error('Invalid repository');
  const day = date.slice(0, 10);
  if (!/^\d{4}-\d\d-\d\dT(?:[01]\d|2[0-3]):\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(date)
    || !Number.isFinite(Date.parse(date)) || !new Date(day).toISOString().startsWith(day)) {
    throw new Error('Invalid publication date');
  }

  const files = readdirSync(dir).filter(name => name.endsWith('.sig')).sort();
  if (!files.length) {
    console.log('No .sig files found. Skipping latest.json for this unsigned build.');
    return;
  }

  const signer = signingKey(pubkey);
  const version = tag.slice(1);
  const prefix = `wzyrm_${version}_`;
  const targets = new Map([
    ['aarch64.app.tar.gz', 'darwin-aarch64'],
    ['x64.app.tar.gz', 'darwin-x86_64'],
    ['x64-setup.exe', 'windows-x86_64'],
    ['x64_en-US.msi', 'windows-x86_64-msi'],
    ['amd64.AppImage', 'linux-x86_64']
  ]);
  const platforms = {};
  for (const file of files) {
    const asset = file.slice(0, -4);
    const suffix = asset.slice(prefix.length);
    const target = targets.get(suffix);
    if (!asset.startsWith(prefix) || !target) throw new Error(`Unexpected updater asset: ${file}`);
    try {
      const signature = await verifyAsset(join(dir, asset), version, signer);
      platforms[target] = { signature, url: `https://github.com/${repo}/releases/download/${tag}/${asset}` };
    } catch (error) {
      throw new Error(`${file}: ${error.message}`);
    }
  }

  const text = Array.from(readFileSync(notesFile, 'utf8').trim());
  const notes = text.length > 4096 ? text.slice(0, 4095).join('') + '…' : text.join('');
  writeFileSync(out, JSON.stringify({ version, notes, pub_date: date, platforms }, null, 2) + '\n');
  console.log(`Wrote ${out} for ${Object.keys(platforms).join(', ')}`);
}

if (process.argv[1] && realpathSync(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const config = JSON.parse(readFileSync(new URL('../desktop/src-tauri/tauri.conf.json', import.meta.url), 'utf8'));
    const pubkey = config.plugins.updater.pubkey;
    if (process.argv[2] === '--verify-asset') {
      if (process.argv.length !== 5) throw new Error('Expected --verify-asset PATH VERSION');
      await verifyAsset(process.argv[3], process.argv[4], signingKey(pubkey));
      console.log('Verified updater signature and signed version.');
    } else {
      const { values } = parseArgs({ options: Object.fromEntries(options.map(name => [name, { type: 'string' }])) });
      await generateManifest(values, pubkey);
    }
  } catch (error) {
    console.error(`Updater verification failed: ${error.message}`);
    process.exitCode = 1;
  }
}
