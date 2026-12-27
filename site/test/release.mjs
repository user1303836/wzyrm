// Public v0.4.36 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.36_aarch64.dmg', 27739375, '4c236aacd5cadcd6208ac7d0ff8751cf791820f1d210e9922b2ee5f84f084827'],
  ['wzyrm_0.4.36_x64.dmg', 29515632, '53499ec0a62d69fe3a31f13670a9286af613f39d840d9e81fa32846d77f83cf0'],
  ['wzyrm_0.4.36_x64-setup.exe', 19319636],
  ['wzyrm_0.4.36_x64_en-US.msi', 26009600],
  ['wzyrm_0.4.36_amd64.AppImage', 103344632],
  ['wzyrm_0.4.36_amd64.deb', 27244052],
  ['wzyrm-android-v0.4.36.apk', 2759423],
  ['wzyrm-browser-extension-v0.4.36.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.36_aarch64.app.tar.gz', 27355884]
];

export function release(version = '0.4.36') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.36', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
