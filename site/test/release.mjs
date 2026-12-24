// Public v0.4.26 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.26_aarch64.dmg', 26755364, 'e2d58b6b622f6a0ba6efe4767293436d0c88e0700c74240a7adcc84b29f7e04d'],
  ['wzyrm_0.4.26_x64.dmg', 28498707, '5b37b60a10df03d1c720e30943db2da56aa49e3ef8151c28c0a9dbc776c3c59d'],
  ['wzyrm_0.4.26_x64-setup.exe', 18550662],
  ['wzyrm_0.4.26_x64_en-US.msi', 25018368],
  ['wzyrm_0.4.26_amd64.AppImage', 102410744],
  ['wzyrm_0.4.26_amd64.deb', 26227820],
  ['wzyrm-android-v0.4.26.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.26.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.26_aarch64.app.tar.gz', 26382629]
];

export function release(version = '0.4.26') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.26', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
