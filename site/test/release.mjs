// Public v0.4.35 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.35_aarch64.dmg', 27687091, '3ab1d05ad42f8e3624a36a1601bae5a3fbb62803dc1b250bd86da898871b3657'],
  ['wzyrm_0.4.35_x64.dmg', 29498082, 'af091b5baff617a7a8120d920c919de0280ac8aa51eee5d2cd508473f6572288'],
  ['wzyrm_0.4.35_x64-setup.exe', 19297086],
  ['wzyrm_0.4.35_x64_en-US.msi', 25989120],
  ['wzyrm_0.4.35_amd64.AppImage', 103320056],
  ['wzyrm_0.4.35_amd64.deb', 27221100],
  ['wzyrm-android-v0.4.35.apk', 2759423],
  ['wzyrm-browser-extension-v0.4.35.zip', 71076],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.35_aarch64.app.tar.gz', 27332076]
];

export function release(version = '0.4.35') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.35', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
