// Public v0.4.18 test catalog, including an updater file the site must ignore.
const files = [
  ['wzyrm_0.4.18_aarch64.dmg', 26231170, '12d336b375949961b915b19d75ba0241a558da33d875142beff3c92b882a1985'],
  ['wzyrm_0.4.18_x64.dmg', 27961008, '4fd4dc7a9af4a2e8d7f39a393b604b358e79068cab69d29368b084e65d346ff5'],
  ['wzyrm_0.4.18_x64-setup.exe', 18226147],
  ['wzyrm_0.4.18_x64_en-US.msi', 24571904],
  ['wzyrm_0.4.18_amd64.AppImage', 101992952],
  ['wzyrm_0.4.18_amd64.deb', 25751636],
  ['wzyrm-android-v0.4.18.apk', 2710563],
  ['wzyrm-browser-extension-v0.4.18.zip', 70770],
  ['SHA256SUMS.txt', 2096],
  ['wzyrm_0.4.18_aarch64.app.tar.gz', 25844012]
];

export function release(version = '0.4.18') {
  const tag = 'v' + version;
  return {
    tag_name: tag,
    draft: false,
    prerelease: false,
    assets: files.map(([filename, size, hash]) => {
      const name = filename.replace('0.4.18', version);
      return {
        name, size, state: 'uploaded',
        digest: name === filename && hash ? 'sha256:' + hash : null,
        browser_download_url: `https://github.com/user1303836/wzyrm/releases/download/${tag}/${name}`
      };
    })
  };
}
