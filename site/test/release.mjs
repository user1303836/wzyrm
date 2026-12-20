// Public v0.4.13 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.13_aarch64.dmg', 26137141, 'a3d3ace07d2f2d995ff5f5aa70b65399e187ee863bc177c684805233bb82c9f4'],
  ['wzyrm_0.4.13_x64.dmg', 27860327, '98062fb1c5909c7b002245a0bac74336de0031b60618c327e478ad6344aa6e14'],
  ['wzyrm_0.4.13_x64-setup.exe', 18149295],
  ['wzyrm_0.4.13_x64_en-US.msi', 24469504],
  ['wzyrm_0.4.13_amd64.AppImage', 101882360],
  ['wzyrm_0.4.13_amd64.deb', 25634676],
  ['wzyrm-android-v0.4.13.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.13.zip', 70770],
  ['SHA256SUMS.txt', 2019],
  ['wzyrm_0.4.13_aarch64.app.tar.gz', 25728018]
];

export function release(version = '0.4.13') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.13', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
