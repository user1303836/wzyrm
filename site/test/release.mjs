// Public v0.4.39 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.39_aarch64.dmg', 27797120, '6485d5b7ef76cebee8b8da79d725deb5ccef7aa6c1d12295a04e7ba1dd7975c1'],
  ['wzyrm_0.4.39_x64.dmg', 29630288, '9b1837fcb3e10daffe39963a329beef4143f57c0c6e78fa8d89c98b17287ae7e'],
  ['wzyrm_0.4.39_x64-setup.exe', 19403528],
  ['wzyrm_0.4.39_x64_en-US.msi', 26116096],
  ['wzyrm_0.4.39_amd64.AppImage', 103442936],
  ['wzyrm_0.4.39_amd64.deb', 27346728],
  ['wzyrm-android-v0.4.39.apk', 2759423],
  ['wzyrm-browser-extension-v0.4.39.zip', 71076],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.39_aarch64.app.tar.gz', 27450027]
];

export function release(version = '0.4.39') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.39', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
