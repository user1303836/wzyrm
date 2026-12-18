// Public v0.4.8 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.8_aarch64.dmg', 25625992],
  ['wzyrm_0.4.8_x64.dmg', 27431694],
  ['wzyrm_0.4.8_x64-setup.exe', 17817302],
  ['wzyrm_0.4.8_x64_en-US.msi', 24064000],
  ['wzyrm_0.4.8_amd64.AppImage', 101460472],
  ['wzyrm_0.4.8_amd64.deb', 25193496],
  ['wzyrm-android-v0.4.8.apk', 2710567],
  ['wzyrm-browser-extension-v0.4.8.zip', 70060],
  ['SHA256SUMS.txt', 1999],
  ['wzyrm_0.4.8_aarch64.app.tar.gz', 25228092]
];

export function release(version = '0.4.8') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size]) => {
      const name = filename.replace('0.4.8', version);
      return {
        name, size, state: 'uploaded',
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
