import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const endpoint = 'https://api.github.com/repos/user1303836/homebrew-tap/contents/Casks/wzyrm.rb';
const stable = /^(?:0|[1-9]\d{0,8})\.(?:0|[1-9]\d{0,8})\.(?:0|[1-9]\d{0,8})$/;

export function renderCask(tag, checksums) {
  const version = tag.replace(/^v/, '');
  if (!stable.test(version)) throw new Error('Expected a stable version (vX.Y.Z)');
  const rows = checksums.split(/\r?\n/).map(line => line.trim().split(/[ \t]+/));
  function digest(arch) {
    const name = 'wzyrm_' + version + '_' + arch + '.dmg';
    const matches = rows.filter(([, file]) => file === name || file === '*' + name);
    if (matches.length !== 1 || matches[0].length !== 2 || !/^[a-f0-9]{64}$/i.test(matches[0][0])) {
      throw new Error('Missing, duplicate or invalid checksum for ' + name);
    }
    return matches[0][0].toLowerCase();
  }

  return `cask "wzyrm" do
  arch arm: "aarch64", intel: "x64"

  version "${version}"
  sha256 arm:   "${digest('aarch64')}",
         intel: "${digest('x64')}"

  url "https://github.com/user1303836/wzyrm/releases/download/v#{version}/wzyrm_#{version}_#{arch}.dmg"
  name "wzyrm"
  desc "Self-hosted media locker and personal archive"
  homepage "https://wzyrm.com/"

  auto_updates true
  depends_on macos: :ventura

  app "wzyrm.app"

  caveats <<~EOS
    This build is ad-hoc signed and has no Apple notarization.
    If macOS reports damage or malware, stop. See https://wzyrm.com/docs/#first-launch
  EOS
end
`;
}

export async function publishCask(tag, checksums, token, request = fetch) {
  if (!token) return 'Homebrew tap disabled (HOMEBREW_TAP_TOKEN is unset).';
  const content = renderCask(tag, checksums);
  const version = tag.replace(/^v/, '');
  const headers = {
    Accept: 'application/vnd.github+json',
    Authorization: 'Bearer ' + token,
    'Content-Type': 'application/json',
    'X-GitHub-Api-Version': '2026-03-10'
  };
  const send = options => request(endpoint, { headers, redirect: 'error', signal: AbortSignal.timeout(30000), ...options });
  const current = await send({ method: 'GET' });
  const change = { message: 'wzyrm ' + version, content: Buffer.from(content).toString('base64') };
  if (current.ok) {
    const file = await current.json();
    if (file.type !== 'file' || file.encoding !== 'base64' || !/^[a-f0-9]{40}(?:[a-f0-9]{24})?$/.test(file.sha)) {
      throw new Error('Unexpected tap file metadata');
    }
    const previous = Buffer.from(file.content, 'base64').toString('utf8');
    if (previous === content) return 'Homebrew cask is up to date.';
    const existing = previous.match(/^  version "([^"]+)"$/m)?.[1];
    if (!existing || !stable.test(existing)) throw new Error('Unexpected existing cask version');
    const parts = existing.split('.').map(Number);
    const next = version.split('.').map(Number);
    const i = parts.findIndex((part, index) => part !== next[index]);
    if (i === -1) throw new Error('Refusing to replace a different cask for the same version');
    if (parts[i] > next[i]) return 'Keeping newer Homebrew cask ' + existing + '.';
    change.sha = file.sha;
  } else if (current.status !== 404) {
    throw new Error('Reading the Homebrew tap failed (HTTP ' + current.status + ')');
  }

  const updated = await send({ method: 'PUT', body: JSON.stringify(change) });
  if (!updated.ok) throw new Error('Updating the Homebrew tap failed (HTTP ' + updated.status + ')');
  return 'Published wzyrm ' + version + ' to user1303836/homebrew-tap.';
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  try {
    const [tag, filename, mode] = process.argv.slice(2);
    if (!tag || !filename || process.argv.length > 5 || (mode !== undefined && mode !== '--publish')) {
      throw new Error('Usage: node scripts/render-homebrew-cask.mjs vX.Y.Z SHA256SUMS.txt [--publish]');
    }
    const sums = readFileSync(filename, 'utf8');
    if (mode === '--publish') console.log(await publishCask(tag, sums, process.env.HOMEBREW_TAP_TOKEN));
    else process.stdout.write(renderCask(tag, sums));
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
