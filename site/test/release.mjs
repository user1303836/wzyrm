// Public v0.4.11 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.11_aarch64.dmg', 25798244, 'ea65782e9f805b6147f6fed4af008df0c8c9d34f709b78397cce7279ec11d3ac'],
  ['wzyrm_0.4.11_x64.dmg', 27525064, '6036545e6f815c51bd46b4d9a622e8ea4290e30bb56b6b999c9870f1bf587fa7'],
  ['wzyrm_0.4.11_x64-setup.exe', 17890981],
  ['wzyrm_0.4.11_x64_en-US.msi', 24145920],
  ['wzyrm_0.4.11_amd64.AppImage', 101579256],
  ['wzyrm_0.4.11_amd64.deb', 25309158],
  ['wzyrm-android-v0.4.11.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.11.zip', 70062],
  ['SHA256SUMS.txt', 2019],
  ['wzyrm_0.4.11_aarch64.app.tar.gz', 25414636]
];

export function release(version = '0.4.11') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.11', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
