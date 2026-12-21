// Public v0.4.21 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.21_aarch64.dmg', 26302313, 'c047c264afc40da661dc4b065316172330dd05d583c9e04b4b8a4b610cc0c46d'],
  ['wzyrm_0.4.21_x64.dmg', 28062318, '2f385aa13e4aea589e5a4670065823e02da270da72b9bce0c10cb3ee3f60c6f1'],
  ['wzyrm_0.4.21_x64-setup.exe', 18285482],
  ['wzyrm_0.4.21_x64_en-US.msi', 24657920],
  ['wzyrm_0.4.21_amd64.AppImage', 102050296],
  ['wzyrm_0.4.21_amd64.deb', 25822144],
  ['wzyrm-android-v0.4.21.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.21.zip', 70770],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.21_aarch64.app.tar.gz', 25918088]
];

export function release(version = '0.4.21') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.21', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
