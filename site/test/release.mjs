// Public v0.4.41 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.41_aarch64.dmg', 27821424, 'c74f57fd96c62555cf660e375f8a4f0f07cfe992dc4cf26797c13d089963bb4d'],
  ['wzyrm_0.4.41_x64.dmg', 29671818, 'cb2834042212a62e15c7f67e17138fadb63471ce045f848ed5a6d523d2476863'],
  ['wzyrm_0.4.41_x64-setup.exe', 19419416],
  ['wzyrm_0.4.41_x64_en-US.msi', 26140672],
  ['wzyrm_0.4.41_amd64.AppImage', 103447032],
  ['wzyrm_0.4.41_amd64.deb', 27365392],
  ['wzyrm-android-v0.4.41.apk', 2759455],
  ['wzyrm-browser-extension-v0.4.41.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.41_aarch64.app.tar.gz', 27469900]
];

export function release(version = '0.4.41') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.41', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
