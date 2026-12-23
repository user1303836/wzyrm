// Public v0.4.24 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.24_aarch64.dmg', 26426253, '9307c812062e7e348a9eaa1fbafe01f12f40a74299b2f1c02ddba0b2dc5479ad'],
  ['wzyrm_0.4.24_x64.dmg', 28107506, '659bac4b19ec6dedc7247080491f1b2a37a908de90b3f4a471aa2eb5e3e2e16f'],
  ['wzyrm_0.4.24_x64-setup.exe', 18401590],
  ['wzyrm_0.4.24_x64_en-US.msi', 24797184],
  ['wzyrm_0.4.24_amd64.AppImage', 102164984],
  ['wzyrm_0.4.24_amd64.deb', 25962450],
  ['wzyrm-android-v0.4.24.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.24.zip', 70770],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.24_aarch64.app.tar.gz', 26047041]
];

export function release(version = '0.4.24') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.24', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
