// Public v0.4.10 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.10_aarch64.dmg', 25756034],
  ['wzyrm_0.4.10_x64.dmg', 27492093],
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
    assets: files.map(([filename, size]) => {
      const name = filename.replace('0.4.10', version);
      return {
        name, size, state: 'uploaded',
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
