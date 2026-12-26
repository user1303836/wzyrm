// Public v0.4.30 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.30_aarch64.dmg', 27600401, '3a22af9086cbb42a03916adfb0733bbb4fbb861390beb292b551bf4302479d55'],
  ['wzyrm_0.4.30_x64.dmg', 29425020, 'e18fbb745641001ed33ecf35fb32c03952a08ff3ab376b53e07058ff71fdf584'],
  ['wzyrm_0.4.30_x64-setup.exe', 19238186],
  ['wzyrm_0.4.30_x64_en-US.msi', 25915392],
  ['wzyrm_0.4.30_amd64.AppImage', 103246328],
  ['wzyrm_0.4.30_amd64.deb', 27144466],
  ['wzyrm-android-v0.4.30.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.30.zip', 71076],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.30_aarch64.app.tar.gz', 27253472]
];

export function release(version = '0.4.30') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.30', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
