// Public v0.4.40 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.40_aarch64.dmg', 27812977, '40d024c80e42b7c3015e603dd9ea091a607fba65a1d0a1cf3ae965520aea7066'],
  ['wzyrm_0.4.40_x64.dmg', 29648279, '579283880a2dee1507d4fd0952fae63659bde7975e7fcc7b805a15038b63a0b1'],
  ['wzyrm_0.4.40_x64-setup.exe', 19409021],
  ['wzyrm_0.4.40_x64_en-US.msi', 26128384],
  ['wzyrm_0.4.40_amd64.AppImage', 103442936],
  ['wzyrm_0.4.40_amd64.deb', 27359756],
  ['wzyrm-android-v0.4.40.apk', 2759455],
  ['wzyrm-browser-extension-v0.4.40.zip', 71076],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.40_aarch64.app.tar.gz', 27461271]
];

export function release(version = '0.4.40') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.40', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
