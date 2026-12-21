export const repository = 'https://github.com/user1303836/wzyrm';
export const latest = repository + '/releases/latest';
export const endpoint = 'https://api.github.com/repos/user1303836/wzyrm/releases/latest';

function catalog(version) {
  const tag = 'v' + version;
  const base = 'wzyrm_' + version;
  const filenames = {
    silicon: base + '_aarch64.dmg',
    intel: base + '_x64.dmg',
    windows: base + '_x64-setup.exe',
    msi: base + '_x64_en-US.msi',
    linux: base + '_amd64.AppImage',
    deb: base + '_amd64.deb',
    android: `wzyrm-android-${tag}.apk`,
    extension: `wzyrm-browser-extension-${tag}.zip`,
    checksums: 'SHA256SUMS.txt'
  };
  const assets = {};
  for (const [id, name] of Object.entries(filenames)) {
    assets[id] = { name, url: `${repository}/releases/download/${tag}/${name}` };
  }
  return { tag, assets };
}

export const fallback = catalog('0.4.16');
const bytes = {
  silicon: 26214915, intel: 27954477, windows: 18206429, msi: 24559616, linux: 101968376,
  deb: 25742762, android: 2710563, extension: 70769, checksums: 2019
};
for (const [id, size] of Object.entries(bytes)) fallback.assets[id].size = size;
fallback.assets.silicon.sha256 = '2674647d6682da02f424e7b5845e1f247dea8cb13732d50a33abfa38416a35f7';
fallback.assets.intel.sha256 = '8b75797f6476e559cc1637fdd11a2b75fbd41691a5fa59873d9810a1469613f7';

// Keep the checksums, version label and every installer on the same published tag.
export function resolveRelease(data) {
  if (!data || data.draft || data.prerelease || !Array.isArray(data.assets)) return fallback;
  const tag = data.tag_name;
  if (typeof tag !== 'string' || !/^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(tag)) return fallback;
  const parts = tag.slice(1).split('.').map(Number);
  const floor = fallback.tag.slice(1).split('.').map(Number);
  if (parts.some(part => !Number.isSafeInteger(part))) return fallback;
  const difference = parts.findIndex((value, i) => value !== floor[i]);
  if (difference !== -1 && parts[difference] < floor[difference]) return fallback;

  const release = catalog(tag.slice(1));
  for (const [id, asset] of Object.entries(release.assets)) {
    const matches = data.assets.filter(item => item?.name === asset.name);
    const file = matches[0];
    if (matches.length !== 1 || file.state !== 'uploaded' || file.browser_download_url !== asset.url ||
        !Number.isSafeInteger(file.size) || file.size <= 0) return fallback;
    asset.size = file.size;
    if (id === 'silicon' || id === 'intel') {
      if (tag === fallback.tag) {
        if (file.size !== fallback.assets[id].size) return fallback;
        asset.sha256 = fallback.assets[id].sha256;
      } else if (typeof file.digest === 'string' && /^sha256:[a-f0-9]{64}$/.test(file.digest)) {
        asset.sha256 = file.digest.slice(7);
      }
    }
  }
  return release;
}

export async function checkMacDownload(file, release) {
  const candidates = ['silicon', 'intel'].filter(id => release.assets[id].size === file.size);
  const mismatch = `This file doesn’t match either ${release.tag} disk image. Don’t open it. Check the version and source.`;
  const unavailable = 'The browser check is unavailable for this release. See SHA256SUMS.txt.';
  if (!candidates.length) return mismatch;
  if (file.size > 256 * 1024 * 1024 || !candidates.some(id => release.assets[id].sha256)) return unavailable;
  const hash = await crypto.subtle.digest('SHA-256', await file.arrayBuffer());
  const hex = [...new Uint8Array(hash)].map(byte => byte.toString(16).padStart(2, '0')).join('');
  const id = candidates.find(id => release.assets[id].sha256 === hex);
  if (!id) return candidates.every(id => release.assets[id].sha256) ? mismatch : unavailable;
  const chip = id === 'silicon' ? 'Apple silicon' : 'Intel';
  return `Matches wzyrm ${release.tag} for ${chip} (${release.assets[id].name}). This checks the disk image only.`;
}

export async function latestRelease() {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 4000);
  try {
    const response = await fetch(endpoint, {
      credentials: 'omit', referrerPolicy: 'no-referrer', redirect: 'error', signal: controller.signal
    });
    if (response.ok) return resolveRelease(await response.json());
  } catch {
    // The initial HTML already includes working versioned URLs.
  } finally {
    clearTimeout(timeout);
  }
  return fallback;
}

export function fileSize(bytes) {
  if (bytes < 1e6) return Math.ceil(bytes / 1e3) + ' KB';
  return (bytes / 1e6).toFixed(bytes < 1e7 ? 1 : 0) + ' MB';
}

export function applyRelease(release) {
  for (const el of document.querySelectorAll('[data-release]')) el.textContent = release.tag;
  for (const link of document.querySelectorAll('a[data-asset]')) {
    link.href = release.assets[link.dataset.asset].url;
  }
  for (const el of document.querySelectorAll('[data-size]')) {
    el.textContent = fileSize(release.assets[el.dataset.size].size);
  }
}
