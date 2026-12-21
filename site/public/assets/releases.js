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

export const fallback = catalog('0.4.17');
const bytes = {
  silicon: 26225859, intel: 27952763, windows: 18212336, msi: 24563712, linux: 101984760,
  deb: 25743052, android: 2710563, extension: 70770, checksums: 2019
};
for (const [id, size] of Object.entries(bytes)) fallback.assets[id].size = size;
fallback.assets.silicon.sha256 = '8154a23cb5c8f12484849997fa01b7f18197ffa6e9dbe6ce6e4b11ede8325c8b';
fallback.assets.intel.sha256 = '3ed8b328e2f90f736aab01d57b8404f4445ed9b722b377a3b30f40571e8a773e';

// Keep the version label and direct downloads on the same published tag.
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
