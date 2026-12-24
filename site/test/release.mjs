// Public v0.4.25 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.25_aarch64.dmg', 26435171, 'db7a09c7e652aceb98fa6274c579228cac5ec93053f325e7d7449c14fbe82db4'],
  ['wzyrm_0.4.25_x64.dmg', 28123830, 'a9115f2c15a4f7a486e0bdbf1f9e685e31f1db693b5bf8e0ac560c6b2b8f6b8f'],
  ['wzyrm_0.4.25_x64-setup.exe', 18416592],
  ['wzyrm_0.4.25_x64_en-US.msi', 24809472],
  ['wzyrm_0.4.25_amd64.AppImage', 102197752],
  ['wzyrm_0.4.25_amd64.deb', 25969544],
  ['wzyrm-android-v0.4.25.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.25.zip', 70771],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.25_aarch64.app.tar.gz', 26058470]
];

export function release(version = '0.4.25') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.25', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
