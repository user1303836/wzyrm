// Public v0.4.38 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.38_aarch64.dmg', 27797281, '03bd1419318b17ffc3ad72c8843a4badf1a26a5686755c386cc750d5cbc1c221'],
  ['wzyrm_0.4.38_x64.dmg', 29628696, 'd03f2441e208b0b2649ee586c67a380fff37e4dcafe3893ddb2eb2c9acc77210'],
  ['wzyrm_0.4.38_x64-setup.exe', 19401301],
  ['wzyrm_0.4.38_x64_en-US.msi', 26112000],
  ['wzyrm_0.4.38_amd64.AppImage', 103438840],
  ['wzyrm_0.4.38_amd64.deb', 27345860],
  ['wzyrm-android-v0.4.38.apk', 2759423],
  ['wzyrm-browser-extension-v0.4.38.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.38_aarch64.app.tar.gz', 27449085]
];

export function release(version = '0.4.38') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.38', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
