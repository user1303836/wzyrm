// Public v0.4.19 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.19_aarch64.dmg', 26238430, '61c8e346553a8e097532d9977573ecd0c079dd5cb3b8450d3cda608a4abd985e'],
  ['wzyrm_0.4.19_x64.dmg', 27962183, '9bdc4c47814463f66c872eeb3f5b2ad7d55337c7cd85412d3ed1abdaa50fd955'],
  ['wzyrm_0.4.19_x64-setup.exe', 18227440],
  ['wzyrm_0.4.19_x64_en-US.msi', 24580096],
  ['wzyrm_0.4.19_amd64.AppImage', 101976568],
  ['wzyrm_0.4.19_amd64.deb', 25759168],
  ['wzyrm-android-v0.4.19.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.19.zip', 70770],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.19_aarch64.app.tar.gz', 25850855]
];

export function release(version = '0.4.19') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.19', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
