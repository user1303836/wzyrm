// Public v0.4.31 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.31_aarch64.dmg', 27604056, 'bc993ecf112728c6af5a04d1f59d7f48dfe59c658a36e7b17636f29bcc0c8a7b'],
  ['wzyrm_0.4.31_x64.dmg', 29427498, '2733df23bd963bb85ffd7e7c872148b1142fe407778554b4fe56945a7af0f62d'],
  ['wzyrm_0.4.31_x64-setup.exe', 19243257],
  ['wzyrm_0.4.31_x64_en-US.msi', 25915392],
  ['wzyrm_0.4.31_amd64.AppImage', 103238136],
  ['wzyrm_0.4.31_amd64.deb', 27145466],
  ['wzyrm-android-v0.4.31.apk', 2740828],
  ['wzyrm-browser-extension-v0.4.31.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.31_aarch64.app.tar.gz', 27259356]
];

export function release(version = '0.4.31') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.31', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
