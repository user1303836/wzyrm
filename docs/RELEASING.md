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
   gh release view vX.Y.Z --json assets --jq '.assets[] | [.name, .size] | @tsv'
   ```
   - Update `site/public/assets/releases.js`: bump `fallback = catalog('X.Y.Z')` and update the 9 exact byte counts in `bytes` (`silicon`, `intel`, `windows`, `msi`, `linux`, `deb`, `android`, `extension`, `checksums`).
   - Update `site/test/release.mjs` (version and asset sizes) and `site/test/releases.test.mjs` (static fallback tag, floor checks, and mock release assertions).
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
