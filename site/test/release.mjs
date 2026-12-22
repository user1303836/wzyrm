// Public v0.4.22 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.22_aarch64.dmg', 26330126, 'fbb1af8522bff80357295a4aa3a44453d6c39500cb4d4dfdcab88d3f7b71732a'],
  ['wzyrm_0.4.22_x64.dmg', 28084522, 'bfe899eb13ecec14a7a62188ba2cb6d831421bf66ed8e8e7cd9e26f3bdc8230b'],
  ['wzyrm_0.4.22_x64-setup.exe', 18311271],
  ['wzyrm_0.4.22_x64_en-US.msi', 24682496],
  ['wzyrm_0.4.22_amd64.AppImage', 102074872],
  ['wzyrm_0.4.22_amd64.deb', 25843954],
  ['wzyrm-android-v0.4.22.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.22.zip', 70771],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.22_aarch64.app.tar.gz', 25945308]
];

export function release(version = '0.4.22') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.22', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
