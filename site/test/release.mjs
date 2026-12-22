// Public v0.4.23 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.23_aarch64.dmg', 26346086, 'fa93a60c0f7e9c3793802df2d5d18b35a66dc984806e6e110af0bd7a1e749cdd'],
  ['wzyrm_0.4.23_x64.dmg', 28090927, '8754ff7338b54cd5cbbcedbde806d49c86e17ed747a88bb6d3046ee84f7f1f3c'],
  ['wzyrm_0.4.23_x64-setup.exe', 18317130],
  ['wzyrm_0.4.23_x64_en-US.msi', 24690688],
  ['wzyrm_0.4.23_amd64.AppImage', 102066680],
  ['wzyrm_0.4.23_amd64.deb', 25851734],
  ['wzyrm-android-v0.4.23.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.23.zip', 70770],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.23_aarch64.app.tar.gz', 25949349]
];

export function release(version = '0.4.23') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.23', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
