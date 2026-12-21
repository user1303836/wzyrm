# Releasing `wzyrm`

`wzyrm` uses [Semantic Versioning](https://semver.org/) (`vX.Y.Z`) and automated GitHub Actions builds (`.github/workflows/release.yml`). Regular pushes to `main` intentionally trigger zero automatic GitHub Actions builds (`.github/workflows/ci.yml` runs only on PRs and manual `workflow_dispatch`); only cut/tag a release or trigger multi-platform builds when explicitly asked to publish. Pushing a version tag builds and publishes all platform binaries, desktop installers, the Android APK, the browser extension bundle, the multi-arch GHCR Docker NAS image, and `SHA256SUMS.txt` automatically.

---

## Standard Release Steps

1. **Ensure `main` is green:**
   ```bash
   git checkout main && git pull --ff-only
   make release-check
   ```
2. **Bump the version across every manifest:**
   ```bash
   ./scripts/bump-version.sh 0.2.0
   ```
   This updates `internal/version/version.go`, `desktop/src-tauri/tauri.conf.json`, `desktop/src-tauri/Cargo.toml`, `desktop/src-tauri/Cargo.lock`, `desktop/package.json`, `ui/package.json`, `site/package.json`, `extensions/browser/manifest.json`, `extensions/browser/popup.html`, and `mobile/android/app/build.gradle.kts`.
3. **Update `CHANGELOG.md`:**
   Move items from `## [Unreleased]` under `## [0.2.0] - YYYY-MM-DD`, update the comparison links at the bottom, and preview the extracted notes:
   ```bash
   ./scripts/extract-changelog.sh v0.2.0
   ```
4. **Commit, tag, and push:**
   ```bash
   git add -A
   git commit -m "chore(release): prepare v0.2.0"
   git tag -a v0.2.0 -m "wzyrm v0.2.0"
   git push origin main v0.2.0
   ```
5. **Verify the GitHub Actions release:**
   Watch `.github/workflows/release.yml` in the **Actions** tab (or `gh run watch`). Once all matrix jobs finish, `publish` stamps the [Mac Terminal installer](#mac-terminal-installer), attaches `install.sh` and `SHA256SUMS.txt` with the other assets and promotes the draft release to public.
6. **Update the website (`site/`) release catalog and deploy:**
   Once the stable release is public, run these commands from the repository root with the new tag. Verify that the latest installer matches the tagged asset before deploying.
   ```bash
   tag=vX.Y.Z
   dir=$(mktemp -d)
   gh api "repos/user1303836/wzyrm/releases/tags/$tag" --jq '.assets[] | [.name, .size, .digest] | @tsv'
   gh release download "$tag" --pattern SHA256SUMS.txt --pattern install.sh --dir "$dir"
   node scripts/stamp-macos-installer.mjs "$tag" "$dir/SHA256SUMS.txt" "$dir/expected.sh"
   cmp "$dir/expected.sh" "$dir/install.sh"
   curl -fsSL https://github.com/user1303836/wzyrm/releases/latest/download/install.sh -o "$dir/latest.sh"
   cmp "$dir/latest.sh" "$dir/install.sh"
   ```
   - Update `site/public/assets/releases.js`: bump `fallback = catalog('X.Y.Z')` and update the 9 exact byte counts in `bytes` (`silicon`, `intel`, `windows`, `msi`, `linux`, `deb`, `android`, `extension`, `checksums`).
   - Check the two published DMG SHA-256 digests against `SHA256SUMS.txt`. Copy them without the `sha256:` prefix into the matching `fallback.assets` entries.
   - Sync `release=X.Y.Z` (no `v`), `arm_sha` (aarch64) and `intel_sha` (x64) in root `install.sh` with the verified release copy. Review the diff and run `cmp install.sh "$dir/install.sh"`. The site build rejects any pin that differs from `site/public/assets/releases.js`.
   - Update `site/test/release.mjs` (version, asset sizes and both DMG digests) and `site/test/releases.test.mjs` (static fallback tag, floor checks, and mock release assertions).
   - Confirm `site/package.json` matches `X.Y.Z` (already bumped by `./scripts/bump-version.sh`).
   - Verify and rebuild the website, then commit and redeploy (`site/` on Cloudflare Workers):
     ```bash
     sh -n install.sh
     node --test scripts/test-macos-installer.mjs scripts/test-homebrew-cask.mjs scripts/test-updater-manifest.mjs
     npm --prefix site test && npm --prefix site run build
     cmp install.sh site/dist/install.sh
     ```

> **Manual re-run:** You can also trigger `.github/workflows/release.yml` from **Actions -> Release -> Run workflow** with an existing tag (`vX.Y.Z`).

---

## Published Release Assets

| Artifact | Platform |
| :--- | :--- |
| `install.sh` | macOS 13+ Terminal installer, pinned to both DMGs for this release |
| `wzyrm_X.Y.Z_aarch64.dmg` / `wzyrm_X.Y.Z_x64.dmg` | macOS Desktop (Apple Silicon / Intel, bundles `wzyrmd`) |
| `wzyrm_X.Y.Z_x64-setup.exe` / `wzyrm_X.Y.Z_x64_en-US.msi` | Windows x64 Desktop (bundles `wzyrmd.exe`) |
| `wzyrm_X.Y.Z_amd64.deb` / `wzyrm_X.Y.Z_amd64.AppImage` | Linux x64 Desktop (bundles `wzyrmd`) |
| `wzyrm_X.Y.Z_aarch64.app.tar.gz` / `wzyrm_X.Y.Z_x64.app.tar.gz` | macOS updater archives, renamed before the two build jobs' assets are combined |
| `*.sig` / `latest.json` | Tauri signatures for both Mac archives, NSIS, MSI and AppImage, plus the update manifest |
| `wzyrm-hub-vX.Y.Z-<os>-<arch>.tar.gz` (`.zip` on Windows) | Standalone `wzyrmd` + `wzyrm` CLI (5 targets) |
| `wzyrm-android-vX.Y.Z.apk` | Sideloadable Android APK (API 29–35 / Galaxy S25) |
| `wzyrm-browser-extension-vX.Y.Z.zip` | Unpacked MV3 browser extension |
| `ghcr.io/user1303836/wzyrm:vX.Y.Z` / `:latest` | Multi-arch Docker NAS image (`linux/amd64`, `linux/arm64`) |
| `SHA256SUMS.txt` | SHA-256 checksums for every other release asset, including `install.sh` and `latest.json` when present |

### macOS distribution

Both Mac executables target macOS 13. Check their deployment targets with `xcrun vtool -show-build` after toolchain changes. The Rust shell and Go hub may record different SDK and Hardened Runtime versions. Keep the microphone entitlement on the shell alone.

On macOS, `make build-desktop` builds the local app and DMG. For releases, the Apple silicon and Intel jobs each run `scripts/prepare-macos-sidecar.sh RUST_TARGET` and pass its JSON as a second Tauri configuration after `tauri.release.conf.json`. This signs the hub as `io.wzyrm.desktop.wzyrmd` and copies it through `macOS.files` before Tauri seals the app. Using only the release config would apply the shell’s entitlements to the hub. Without Apple credentials the workflow uses ad-hoc signatures. They protect bundle integrity but supply no Apple-trusted publisher or notarization ticket.

Run `/usr/bin/python3 -B scripts/test_macos_release.py` on a Mac. Inspect a local ad-hoc build from the repository root with the following command.

```sh
version=$(node -p "require('./desktop/package.json').version")
arch=aarch64
if [ "$(uname -m)" = x86_64 ]; then arch=x64; fi
bundle=desktop/src-tauri/target/release/bundle
./scripts/verify-macos-release.sh --expect-adhoc "$version" "$arch" \
  "$bundle/macos/wzyrm.app" "$bundle/dmg/wzyrm_${version}_${arch}.dmg"
```

The verifier requires Apple approval by default. Pass `--expect-adhoc` only for an intentional ad-hoc build. It requires the specific distributor rejection, reports it as a warning and blocks altered or unexpected results. Two temporary downloads carry Safari and Chrome quarantine flags before extraction. The verifier checks signatures, bytes, permissions, identifiers, minimum OS, architecture, entitlements and policy. ZIP and script-free component PKG inputs are also supported. A PKG is expanded and the test payload separately quarantined. No package is installed.

For an updater build, append the archive path with its adjacent `.sig`. The verifier authenticates the archive and signed version before extraction and checks replacement of a quarantined copy. Native release runners add `--launch` to run only the unquarantined local or verified replacement app with `--version` through LaunchServices and check the hub version. The publish job checks both sets of filenames and digests after artifact transfer. Keep the pinned release actions and CLI lockfile under review when upgrading tools.

Test browser downloads separately on a clean Mac or VM with normal Gatekeeper settings. Record the exact alert, OS build, chip, filename and SHA-256. Stop on damage, malware or a missing approval option. Where launch is permitted, confirm the bundled hub starts and an in-app update from the previous version can restart. A successful integrity check cannot establish Finder approval.

### Mac Terminal installer

The public command installs the latest stable release.

```sh
curl -fsSL https://github.com/user1303836/wzyrm/releases/latest/download/install.sh | sh
```

The [root script](https://github.com/user1303836/wzyrm/blob/main/install.sh) is the single source. On every tag, the `publish` job in `.github/workflows/release.yml` checks both verified Mac builds and generates `SHA256SUMS.txt`. It runs `scripts/stamp-macos-installer.mjs` with the tag and that list to write `all-assets/install.sh`. Missing, duplicate or malformed DMG digests and a failed `sh -n` stop publication. The job appends the stamped script’s own checksum to the list, then uploads both files with the release assets. It leaves the checkout unchanged.

After a stable release, sync the three root pins and the site catalog in step 6. The build copies the checked script to `site/dist/install.sh` so existing `wzyrm.com/install.sh` commands still work. Prereleases have their own tagged installer and stay off the stable site.

Review the script from a trusted revision before running it. It checks the published checksum list and the downloaded DMG against the pin, verifies the mounted app and staged copy, and stops on quarantine or a failed Gatekeeper scan. A checksum or an ad-hoc signature alone cannot identify the publisher.

The installer never launches an app, requests a password or changes security settings. It uses a writable system Applications folder or falls back to the user's Applications folder. Set `WZYRM_INSTALL_DIR` to an absolute path to choose a folder explicitly. Quit both the app and its bundled hub before updating. To select a different stable version, set both `WZYRM_VERSION` and its independently verified, architecture-specific `WZYRM_SHA256` (64 lowercase hex digits). An explicit version can downgrade an existing installation.

Run `node --test site/test/install.test.mjs` for the offline tests. On macOS, opt in to additional tests that mount disk images and check temporary installations without launching them. The local directory must contain both pinned DMGs and `SHA256SUMS.txt`. The live test downloads the pinned release for the current Mac.

```sh
WZYRM_TEST_DMG_DIR=/path/to/release WZYRM_TEST_LIVE_INSTALL=1 \
  node --test --test-name-pattern='native installer' site/test/install.test.mjs
```

### Optional Homebrew tap

Keep this channel off unless its first-launch behavior is acceptable. Current Homebrew quarantines casks. A custom tap supplies a package definition and digests, and the app still faces Gatekeeper. The cask targets Homebrew 6 or later and requires macOS 13 for the bundled hub. Check that the app's declared minimum agrees before enabling publication.

1. Create the public `user1303836/homebrew-tap` repository with an initial commit on its default branch.
2. In `user1303836/wzyrm`, add an Actions secret named `HOMEBREW_TAP_TOKEN` with a fine-grained GitHub token restricted to **Contents read and write** on **only** the tap repository. Protect release tags and review changes to the workflow and generator before providing this access. The tap's branch rules need to allow the update.
3. The next stable release creates or updates `Casks/wzyrm.rb` after GitHub publishes the release. No secret means no tap request. A tap failure happens after publication. Reconcile the existing file and rerun only the generator with the original checksums and `--publish` in a trusted environment. It refuses conflicting pins at the same version and skips older versions.

To preview locally, use `node scripts/render-homebrew-cask.mjs vX.Y.Z /path/to/SHA256SUMS.txt`. To seed manually, save that output to `Casks/wzyrm.rb` in the tap checkout, review and commit it. Run `node --test scripts/test-homebrew-cask.mjs` for offline generator and API checks. After publication, check the tap on a clean test Mac using a current Homebrew installation.

```sh
brew tap user1303836/tap
brew audit --cask --strict --online --arch=all user1303836/tap/wzyrm
brew style --cask user1303836/tap/wzyrm
brew install --cask user1303836/tap/wzyrm
```

For explicit updates use `brew upgrade --cask --greedy user1303836/tap/wzyrm` because the app also updates itself. Stop on damage, malware or a missing security exception. Never add a hook to remove quarantine.

### Desktop updates

Set `TAURI_SIGNING_PRIVATE_KEY` and `TAURI_SIGNING_PRIVATE_KEY_PASSWORD` in GitHub Actions. Keep the matching public key in `desktop/src-tauri/tauri.conf.json`. Tauri CLI 2.12+ signs the version along with each updater artifact. Without the signing key, the workflow builds ordinary installers and skips the updater archives, signatures and manifest.

Before publishing, `scripts/generate-updater-manifest.mjs` verifies the signatures, file contents and signed versions against the tag. Run `node --test scripts/test-updater-manifest.mjs` locally. On a stable release, verify [latest.json](https://github.com/user1303836/wzyrm/releases/latest/download/latest.json) points to both Mac architectures, Linux AppImage and Windows NSIS. An installer-specific entry keeps existing MSI installations on MSI. Prereleases stay off the stable feed.

---

## Signing Secrets

Updater signatures are independent of macOS Developer ID, notarization and Android signing.

| Secret(s) | Purpose |
| :--- | :--- |
| `APPLE_CERTIFICATE`, `APPLE_CERTIFICATE_PASSWORD`, `APPLE_SIGNING_IDENTITY` | macOS Developer ID code signing |
| `APPLE_ID`, `APPLE_PASSWORD`, `APPLE_TEAM_ID` | macOS Apple notarization |
| `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD` | Required for every release APK, including prereleases and manual rebuilds |
| `TAURI_SIGNING_PRIVATE_KEY`, `TAURI_SIGNING_PRIVATE_KEY_PASSWORD` | Sign desktop updates for in-app installation |

### Android signing and preview migration

Generate the permanent key **once**, only if there is no existing release key. Keep the keystore and passwords backed up securely outside the repository. Reuse this key for every update.

```bash
keytool -genkeypair -keystore "$HOME/wzyrm-release.jks" -storetype JKS \
  -alias wzyrm -keyalg RSA -keysize 4096 -validity 10000 -dname "CN=wzyrm"
base64 < "$HOME/wzyrm-release.jks" | tr -d '\n' | gh secret set ANDROID_KEYSTORE_BASE64
```

Set the remaining three Actions secrets to the store password, alias (`wzyrm`) and key password. The release job verifies the APK signature, rejects Android Debug certificates and compares the signer’s SHA-256 fingerprint with the configured key. Record the original fingerprint separately. Before publishing an update, compare it with `apksigner verify --print-certs` and test an in-place upgrade over the previous signed APK with a paired device and a pending share.

**v0.3.0–v0.3.2 preview users** should finish all pending Android transfers and verify them on the hub before uninstalling the debug-signed preview. Uninstalling erases unsent data and pairing. Install the permanently signed APK and pair again.
