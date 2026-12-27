// Public v0.4.33 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.33_aarch64.dmg', 27633315, 'ad4ce2ddf27093e1f596b1c7e13f1886cf83ea49ca3fe5056dcb7ba9b6064477'],
  ['wzyrm_0.4.33_x64.dmg', 29448835, '2035b681e5acddeb93f5814d6f2c0666b66c8d375550f143bc4f0c52e46b2393'],
  ['wzyrm_0.4.33_x64-setup.exe', 19252870],
  ['wzyrm_0.4.33_x64_en-US.msi', 25931776],
  ['wzyrm_0.4.33_amd64.AppImage', 103262712],
  ['wzyrm_0.4.33_amd64.deb', 27164808],
  ['wzyrm-android-v0.4.33.apk', 2726743],
  ['wzyrm-browser-extension-v0.4.33.zip', 71076],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.33_aarch64.app.tar.gz', 27276514]
];

export function release(version = '0.4.33') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.33', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
