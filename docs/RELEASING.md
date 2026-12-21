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
   Watch `.github/workflows/release.yml` in the **Actions** tab (or `gh run watch`). Once all matrix jobs finish, `publish` attaches `SHA256SUMS.txt` and promotes the draft release to public.
6. **Update the website (`site/`) release catalog and deploy:**
   Once `vX.Y.Z` is public on GitHub Releases, fetch the exact uploaded asset sizes and update the website's static fallback catalog so offline/rate-limited visitors and initial HTML links point directly to the new release:
   ```bash
   gh api repos/user1303836/wzyrm/releases/tags/vX.Y.Z --jq '.assets[] | [.name, .size, .digest] | @tsv'
   ```
   - Update `site/public/assets/releases.js`: bump `fallback = catalog('X.Y.Z')` and update the 9 exact byte counts in `bytes` (`silicon`, `intel`, `windows`, `msi`, `linux`, `deb`, `android`, `extension`, `checksums`).
   - Copy the two published DMG SHA-256 digests without the `sha256:` prefix into the matching `fallback.assets` entries. Check both against `SHA256SUMS.txt`. The Mac guide uses them for a local file check even when the GitHub API is unavailable.
   - Set `release=X.Y.Z` (no leading `v`), `arm_sha` (aarch64) and `intel_sha` (x64) in `site/public/install.sh` to match. The site build rejects inconsistent pins.
   - Update `site/test/release.mjs` (version, asset sizes and both DMG digests) and `site/test/releases.test.mjs` (static fallback tag, floor checks, and mock release assertions).
   - Confirm `site/package.json` matches `X.Y.Z` (already bumped by `./scripts/bump-version.sh`).
   - Verify and rebuild the website, then commit and redeploy (`site/` on Cloudflare Workers):
     ```bash
     npm --prefix site test && npm --prefix site run build
     ```

> **Manual re-run:** You can also trigger `.github/workflows/release.yml` from **Actions -> Release -> Run workflow** with an existing tag (`vX.Y.Z`).

---

## Published Release Assets

| Artifact | Platform |
| :--- | :--- |
| `wzyrm_X.Y.Z_aarch64.dmg` / `wzyrm_X.Y.Z_x64.dmg` | macOS Desktop (Apple Silicon / Intel, bundles `wzyrmd`) |
| `wzyrm_X.Y.Z_x64-setup.exe` / `wzyrm_X.Y.Z_x64_en-US.msi` | Windows x64 Desktop (bundles `wzyrmd.exe`) |
| `wzyrm_X.Y.Z_amd64.deb` / `wzyrm_X.Y.Z_amd64.AppImage` | Linux x64 Desktop (bundles `wzyrmd`) |
| `wzyrm_X.Y.Z_aarch64.app.tar.gz` / `wzyrm_X.Y.Z_x64.app.tar.gz` | macOS updater archives, renamed before the two build jobs' assets are combined |
| `*.sig` / `latest.json` | Tauri signatures for both Mac archives, NSIS, MSI and AppImage, plus the update manifest |
| `wzyrm-hub-vX.Y.Z-<os>-<arch>.tar.gz` (`.zip` on Windows) | Standalone `wzyrmd` + `wzyrm` CLI (5 targets) |
| `wzyrm-android-vX.Y.Z.apk` | Sideloadable Android APK (API 29–35 / Galaxy S25) |
| `wzyrm-browser-extension-vX.Y.Z.zip` | Unpacked MV3 browser extension |
| `ghcr.io/user1303836/wzyrm:vX.Y.Z` / `:latest` | Multi-arch Docker NAS image (`linux/amd64`, `linux/arm64`) |
| `SHA256SUMS.txt` | SHA-256 checksums for every other release asset, including `latest.json` |

### macOS distribution

Without Apple credentials, Tauri ad-hoc signs the bundled hub and then the app. Keep Hardened Runtime enabled. The seal lets macOS detect changes to the app. It supplies neither a Developer ID nor a notarization ticket. A self-signed certificate, ZIP or unsigned Installer package won’t establish an Apple-trusted publisher.

Check both executables with `otool -l` when changing toolchains. The desktop targets macOS 12, while the bundled hub built with [Go 1.27](https://go.dev/wiki/MinimumRequirements#macos) needs macOS 13. Keep the local setup instructions aligned with the higher minimum.

Both Mac jobs run `scripts/verify-macos-release.sh VERSION aarch64|x64 APP DMG [UPDATER.app.tar.gz]` before upload. The script verifies the disk image, checks the app copied from a read-only mount and compares each payload with the signed build. It checks the bundle ID, version, executable names, architecture and nested signatures. A separate Gatekeeper scan uses a quarantined temporary copy. For an ad-hoc build only, the expected unidentified-distributor result is permitted. An altered bundle or an unrecognized scan failure blocks upload. Both denials can return status 70, so preserve the diagnostic in build logs.

For a first-launch test, use a clean Mac or VM with normal Gatekeeper settings. Download the DMG through a browser, drag wzyrm to Applications and launch it there. Follow the [Mac first launch steps](GETTING_STARTED.md#mac-first-launch) for an unverified developer. Stop on a damage or malware alert and record its exact wording, OS build, architecture and DMG checksum. Confirm the bundled hub starts, then check an in-app update and restart from the previous release. A successful local build or unquarantined scan alone cannot confirm the browser flow.

### Mac Terminal installer

`site/public/install.sh` installs the stable release pinned in the site catalog. It checks the published checksum list and the downloaded DMG against the pin, verifies the mounted app and staged copy, and stops on quarantine or a failed Gatekeeper scan. These checks depend on a trusted installer. Review the script from a trusted revision before running it. A checksum or an ad-hoc signature alone cannot identify the publisher.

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
