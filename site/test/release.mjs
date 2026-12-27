// Public v0.4.37 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.37_aarch64.dmg', 27807063, '048eb56643c5a24eff1e8b70b09b727b4550b202d50de248850c34bb1632d2ba'],
  ['wzyrm_0.4.37_x64.dmg', 29621235, 'fabbe81afe470516645a5d54797513ac47726b9b83fcc87d472fd4ffeb0f701b'],
  ['wzyrm_0.4.37_x64-setup.exe', 19391021],
  ['wzyrm_0.4.37_x64_en-US.msi', 26099712],
  ['wzyrm_0.4.37_amd64.AppImage', 103426552],
  ['wzyrm_0.4.37_amd64.deb', 27331778],
  ['wzyrm-android-v0.4.37.apk', 2759423],
  ['wzyrm-browser-extension-v0.4.37.zip', 71075],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.37_aarch64.app.tar.gz', 27429107]
];

export function release(version = '0.4.37') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.37', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
