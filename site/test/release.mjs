// Public v0.4.15 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.15_aarch64.dmg', 26209659, 'b81342dd3f48e14b967648f3566dd9453b5a0f1c0cf64868321a8449f9570a33'],
  ['wzyrm_0.4.15_x64.dmg', 27946211, '49024e360c9ce65ec8868cdbd5e533637457d6d25ed2024632471c59b1af9f94'],
  ['wzyrm_0.4.15_x64-setup.exe', 18195700],
  ['wzyrm_0.4.15_x64_en-US.msi', 24551424],
  ['wzyrm_0.4.15_amd64.AppImage', 101984760],
  ['wzyrm_0.4.15_amd64.deb', 25732830],
  ['wzyrm-android-v0.4.15.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.15.zip', 70770],
  ['SHA256SUMS.txt', 2019],
  ['wzyrm_0.4.15_aarch64.app.tar.gz', 25827296]
];

export function release(version = '0.4.15') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.15', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
