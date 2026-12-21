// Public v0.4.20 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.20_aarch64.dmg', 26264077, '1da49ea02bf48538ce211111e2d10534e0b7636f06d524398be993b67ddf2852'],
  ['wzyrm_0.4.20_x64.dmg', 28004215, '28877e1d27d5e05ec71164c8eb4f36cb63dd8da85b11ffe02ab9e76d294455bc'],
  ['wzyrm_0.4.20_x64-setup.exe', 18255280],
  ['wzyrm_0.4.20_x64_en-US.msi', 24625152],
  ['wzyrm_0.4.20_amd64.AppImage', 101997048],
  ['wzyrm_0.4.20_amd64.deb', 25781068],
  ['wzyrm-android-v0.4.20.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.20.zip', 70771],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.20_aarch64.app.tar.gz', 25880970]
];

export function release(version = '0.4.20') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.20', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
