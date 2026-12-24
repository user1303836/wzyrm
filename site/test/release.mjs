// Public v0.4.27 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.27_aarch64.dmg', 26961272, '1a2f86b5c875a80b20a50211b266096e8570c4e933e498d565186b467f98669d'],
  ['wzyrm_0.4.27_x64.dmg', 28705235, '24b434ef570c8394bcad271b05960bba7d610c7373b504f9160725e0ff8f4c69'],
  ['wzyrm_0.4.27_x64-setup.exe', 18719916],
  ['wzyrm_0.4.27_x64_en-US.msi', 25235456],
  ['wzyrm_0.4.27_amd64.AppImage', 102611448],
  ['wzyrm_0.4.27_amd64.deb', 26436494],
  ['wzyrm-android-v0.4.27.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.27.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.27_aarch64.app.tar.gz', 26580093]
];

export function release(version = '0.4.27') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.27', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
