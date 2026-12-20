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

export const fallback = catalog('0.4.13');
const bytes = {
  silicon: 26137141, intel: 27860327, windows: 18149295, msi: 24469504, linux: 101882360,
  deb: 25634676, android: 2710563, extension: 70770, checksums: 2019
};
for (const [id, size] of Object.entries(bytes)) fallback.assets[id].size = size;
fallback.assets.silicon.sha256 = 'a3d3ace07d2f2d995ff5f5aa70b65399e187ee863bc177c684805233bb82c9f4';
fallback.assets.intel.sha256 = '98062fb1c5909c7b002245a0bac74336de0031b60618c327e478ad6344aa6e14';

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
  const mismatch = `This file doesn’t match either ${release.tag} disk image. Check the version or download it again.`;
  const unavailable = 'The browser check is unavailable for this release. See SHA256SUMS.txt.';
  if (!candidates.length) return mismatch;
  if (file.size > 256 * 1024 * 1024 || !candidates.some(id => release.assets[id].sha256)) return unavailable;
  const hash = await crypto.subtle.digest('SHA-256', await file.arrayBuffer());
  const hex = [...new Uint8Array(hash)].map(byte => byte.toString(16).padStart(2, '0')).join('');
  const id = candidates.find(id => release.assets[id].sha256 === hex);
  if (!id) return candidates.every(id => release.assets[id].sha256) ? mismatch : unavailable;
  return `Matches the wzyrm ${release.tag} disk image for ${id === 'silicon' ? 'Apple silicon' : 'Intel'}. This checks the download only.`;
}

export async function latestRelease() {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 4000);
  try {
    const response = await fetch(endpoint, {
      credentials: 'omit', referrerPolicy: 'no-referrer', signal: controller.signal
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
