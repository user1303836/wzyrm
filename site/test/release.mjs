// Public v0.4.9 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.9_aarch64.dmg', 25738031],
  ['wzyrm_0.4.9_x64.dmg', 27456697],
  ['wzyrm_0.4.9_x64-setup.exe', 17845753],
  ['wzyrm_0.4.9_x64_en-US.msi', 24072192],
  ['wzyrm_0.4.9_amd64.AppImage', 101513720],
  ['wzyrm_0.4.9_amd64.deb', 25236136],
  ['wzyrm-android-v0.4.9.apk', 2710567],
  ['wzyrm-browser-extension-v0.4.9.zip', 70061],
  ['SHA256SUMS.txt', 1999],
  ['wzyrm_0.4.9_aarch64.app.tar.gz', 25337974]
];

export function release(version = '0.4.9') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size]) => {
      const name = filename.replace('0.4.9', version);
      return {
        name, size, state: 'uploaded',
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
