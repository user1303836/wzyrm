// Public v0.4.12 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.12_aarch64.dmg', 26117433, 'f9fb5943c8524d03cc5030283048f12c573ce1c63e6d9c1c4e49fd1f8d8b9ac1'],
  ['wzyrm_0.4.12_x64.dmg', 27842952, '7b14d3d2782e0f2822cfefc5888d0116b85557a451c0fc054c98eb888d94eb06'],
  ['wzyrm_0.4.12_x64-setup.exe', 18143395],
  ['wzyrm_0.4.12_x64_en-US.msi', 24453120],
  ['wzyrm_0.4.12_amd64.AppImage', 101870072],
  ['wzyrm_0.4.12_amd64.deb', 25621442],
  ['wzyrm-android-v0.4.12.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.12.zip', 70574],
  ['SHA256SUMS.txt', 2019],
  ['wzyrm_0.4.12_aarch64.app.tar.gz', 25709005]
];

export function release(version = '0.4.12') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.12', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
