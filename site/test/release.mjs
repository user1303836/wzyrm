// Public v0.4.17 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.17_aarch64.dmg', 26225859, '8154a23cb5c8f12484849997fa01b7f18197ffa6e9dbe6ce6e4b11ede8325c8b'],
  ['wzyrm_0.4.17_x64.dmg', 27952763, '3ed8b328e2f90f736aab01d57b8404f4445ed9b722b377a3b30f40571e8a773e'],
  ['wzyrm_0.4.17_x64-setup.exe', 18212336],
  ['wzyrm_0.4.17_x64_en-US.msi', 24563712],
  ['wzyrm_0.4.17_amd64.AppImage', 101984760],
  ['wzyrm_0.4.17_amd64.deb', 25743052],
  ['wzyrm-android-v0.4.17.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.17.zip', 70770],
  ['SHA256SUMS.txt', 2019],
  ['wzyrm_0.4.17_aarch64.app.tar.gz', 25833225]
];

export function release(version = '0.4.17') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.17', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
