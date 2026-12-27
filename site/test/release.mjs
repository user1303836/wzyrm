// Public v0.4.34 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.34_aarch64.dmg', 27675884, '42771fd0a9ed5ce01a4bbec023f278bf9d275b0ebde167321af7808767fe125d'],
  ['wzyrm_0.4.34_x64.dmg', 29484763, 'd8dc8d501afb90e8b07fce110df3551f1b6f2180ed70aa30367b4603d63ffa35'],
  ['wzyrm_0.4.34_x64-setup.exe', 19294647],
  ['wzyrm_0.4.34_x64_en-US.msi', 25980928],
  ['wzyrm_0.4.34_amd64.AppImage', 103320056],
  ['wzyrm_0.4.34_amd64.deb', 27211022],
  ['wzyrm-android-v0.4.34.apk', 2759423],
  ['wzyrm-browser-extension-v0.4.34.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.34_aarch64.app.tar.gz', 27321302]
];

export function release(version = '0.4.34') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.34', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
