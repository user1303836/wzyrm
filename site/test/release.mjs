// Public v0.4.6 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.6_aarch64.dmg', 21581566],
  ['wzyrm_0.4.6_x64.dmg', 22874223],
  ['wzyrm_0.4.6_x64-setup.exe', 16463464],
  ['wzyrm_0.4.6_x64_en-US.msi', 22581248],
  ['wzyrm_0.4.6_amd64.AppImage', 100076024],
  ['wzyrm_0.4.6_amd64.deb', 23767166],
  ['wzyrm-android-v0.4.6.apk', 2706867],
  ['wzyrm-browser-extension-v0.4.6.zip', 52263],
  ['SHA256SUMS.txt', 1999],
  ['wzyrm_0.4.6_aarch64.app.tar.gz', 22156339]
];

export function release(version = '0.4.6') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size]) => {
      const name = filename.replace('0.4.6', version);
      return {
        name, size, state: 'uploaded',
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
