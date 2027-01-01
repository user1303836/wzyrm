// Public v0.4.42 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.42_aarch64.dmg', 27833781, '1981ecb985b21086483adc1a6ffddd01ff3c5e855a6cae893b4ee13755e02f98'],
  ['wzyrm_0.4.42_x64.dmg', 29698613, 'af76ecb8a0f06c5c6dba09c7fe437809245621d7173b562130c5ad35b7b7a595'],
  ['wzyrm_0.4.42_x64-setup.exe', 19430723],
  ['wzyrm_0.4.42_x64_en-US.msi', 26152960],
  ['wzyrm_0.4.42_amd64.AppImage', 103467512],
  ['wzyrm_0.4.42_amd64.deb', 27384164],
  ['wzyrm-android-v0.4.42.apk', 2759455],
  ['wzyrm-browser-extension-v0.4.42.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.42_aarch64.app.tar.gz', 27486853]
];

export function release(version = '0.4.42') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.42', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
