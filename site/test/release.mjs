// Public v0.4.28 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.28_aarch64.dmg', 27057788, '1b309bad517048012fcf8f6e53db909c3ddadd04508945ee79c02d0ffa7ccd1a'],
  ['wzyrm_0.4.28_x64.dmg', 28839478, '0048f6ac3a80ef35a72470af003cb2c2f02f00cbd13d4f8092c1f60949c4188f'],
  ['wzyrm_0.4.28_x64-setup.exe', 18790982],
  ['wzyrm_0.4.28_x64_en-US.msi', 25321472],
  ['wzyrm_0.4.28_amd64.AppImage', 102730232],
  ['wzyrm_0.4.28_amd64.deb', 26546062],
  ['wzyrm-android-v0.4.28.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.28.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.28_aarch64.app.tar.gz', 26690013]
];

export function release(version = '0.4.28') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.28', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
