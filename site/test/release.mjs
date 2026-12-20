// Public v0.4.14 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.14_aarch64.dmg', 26193482, '34e952d1defbbc7fca7f0a830eb86c3597b4a8b82ddca7f0adb8545b6fd2ff65'],
  ['wzyrm_0.4.14_x64.dmg', 27939805, 'd849860fa5e8b440dc829b695d98447274201cac8502ae4fa6cd0887a361b208'],
  ['wzyrm_0.4.14_x64-setup.exe', 18205147],
  ['wzyrm_0.4.14_x64_en-US.msi', 24551424],
  ['wzyrm_0.4.14_amd64.AppImage', 101980664],
  ['wzyrm_0.4.14_amd64.deb', 25733286],
  ['wzyrm-android-v0.4.14.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.14.zip', 70770],
  ['SHA256SUMS.txt', 2019],
  ['wzyrm_0.4.14_aarch64.app.tar.gz', 25820851]
];

export function release(version = '0.4.14') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.14', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
