// Public v0.4.7 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.7_aarch64.dmg', 25619154],
  ['wzyrm_0.4.7_x64.dmg', 26926126],
  ['wzyrm_0.4.7_x64-setup.exe', 17814180],
  ['wzyrm_0.4.7_x64_en-US.msi', 24064000],
  ['wzyrm_0.4.7_amd64.AppImage', 101476856],
  ['wzyrm_0.4.7_amd64.deb', 25193932],
  ['wzyrm-android-v0.4.7.apk', 2710567],
  ['wzyrm-browser-extension-v0.4.7.zip', 70060],
  ['SHA256SUMS.txt', 1999],
  ['wzyrm_0.4.7_aarch64.app.tar.gz', 25225380]
];

export function release(version = '0.4.7') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size]) => {
      const name = filename.replace('0.4.7', version);
      return {
        name, size, state: 'uploaded',
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
