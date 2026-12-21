// Public v0.4.16 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.16_aarch64.dmg', 26214915, '2674647d6682da02f424e7b5845e1f247dea8cb13732d50a33abfa38416a35f7'],
  ['wzyrm_0.4.16_x64.dmg', 27954477, '8b75797f6476e559cc1637fdd11a2b75fbd41691a5fa59873d9810a1469613f7'],
  ['wzyrm_0.4.16_x64-setup.exe', 18206429],
  ['wzyrm_0.4.16_x64_en-US.msi', 24559616],
  ['wzyrm_0.4.16_amd64.AppImage', 101968376],
  ['wzyrm_0.4.16_amd64.deb', 25742762],
  ['wzyrm-android-v0.4.16.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.16.zip', 70769],
  ['SHA256SUMS.txt', 2019],
  ['wzyrm_0.4.16_aarch64.app.tar.gz', 25828911]
];

export function release(version = '0.4.16') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.16', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
