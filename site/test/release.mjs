// Public v0.4.10 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.10_aarch64.dmg', 25756034, 'f6181ac99d4d45f98bb6bf0a64c06d1f03acddcddc42ddf679a9126de4ae9707'],
  ['wzyrm_0.4.10_x64.dmg', 27492093, 'afbfee77f3391cdfa2b5e0061f7ec0cfedcb0be009597b38466bad47605cc4b8'],
  ['wzyrm_0.4.10_x64-setup.exe', 17875854],
  ['wzyrm_0.4.10_x64_en-US.msi', 24113152],
  ['wzyrm_0.4.10_amd64.AppImage', 101566968],
  ['wzyrm_0.4.10_amd64.deb', 25277008],
  ['wzyrm-android-v0.4.10.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.10.zip', 70063],
  ['SHA256SUMS.txt', 2019],
  ['wzyrm_0.4.10_aarch64.app.tar.gz', 25374400]
];

export function release(version = '0.4.10') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.10', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
