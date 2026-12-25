// Public v0.4.29 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.29_aarch64.dmg', 27101802, 'ecf4717f1dfb21af7ef00bf6e292a2b6a1a44d7d31900efc280b427abbb20681'],
  ['wzyrm_0.4.29_x64.dmg', 28858519, '5b4ccc0ac36643a938717e2700b662a87221a5feb243e4cacfa9ab9afde0c634'],
  ['wzyrm_0.4.29_x64-setup.exe', 18793903],
  ['wzyrm_0.4.29_x64_en-US.msi', 25337856],
  ['wzyrm_0.4.29_amd64.AppImage', 102726136],
  ['wzyrm_0.4.29_amd64.deb', 26560606],
  ['wzyrm-android-v0.4.29.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.29.zip', 71076],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.29_aarch64.app.tar.gz', 26704887]
];

export function release(version = '0.4.29') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.29', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
