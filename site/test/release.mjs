// Public v0.4.32 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.32_aarch64.dmg', 27632813, 'f5d25658e03510af1eb4fca42a7f076f92ba4064ad3b390c72cb0f69a3ee421b'],
  ['wzyrm_0.4.32_x64.dmg', 29448103, '21c7707f84f4c9533c1c7ad1669def476d267f1ddb6c75f7184e9ecd5f1e901a'],
  ['wzyrm_0.4.32_x64-setup.exe', 19258282],
  ['wzyrm_0.4.32_x64_en-US.msi', 25931776],
  ['wzyrm_0.4.32_amd64.AppImage', 103258616],
  ['wzyrm_0.4.32_amd64.deb', 27164798],
  ['wzyrm-android-v0.4.32.apk', 2743800],
  ['wzyrm-browser-extension-v0.4.32.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.32_aarch64.app.tar.gz', 27276632]
];

export function release(version = '0.4.32') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.32', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
