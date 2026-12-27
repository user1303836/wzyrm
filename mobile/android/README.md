# wzyrm for Android

Native Kotlin client targeting API 29–35, including Samsung Galaxy S25. Sideloadable directly as an APK with no Play Store account or keystore setup required.

Scan the hub’s QR code with your phone camera and choose **Pair in Android app**. You can also paste a fresh link into **Hub Settings** or select **Nearby on this Wi-Fi**. Compare the code with the computer, approve it and wait for your library to open. The app and Android share sheet now use the same saved connection. **Continue in browser** pairs that browser separately.

## What's Included

- **Edge-to-edge WebView hub client (`MainActivity`)** connects to your Tailscale Serve (`https://<host>.ts.net`) or LAN `wzyrmd` hub with live light/dark status-bar sync, an `<input type="file">` picker, external links opening in your default browser and native `DownloadManager` downloads.
  The activity handles system bars, cutouts and keyboard space once around the WebView. New saves appear automatically, including after you switch apps, unlock your phone or reconnect. Scroll back through history without reloading the page, then tap the new item count to jump to the latest save.
- **Verified in-app APK updates (`AppUpdater` + `MainActivity`):** Settings -> **Updates** checks for newer releases and downloads `wzyrm-android-vX.Y.Z.apk` strictly from official HTTPS GitHub release URLs into app-private `cacheDir/updates/`, verifies its SHA-256 digest (via release digest or `SHA256SUMS.txt`), and hands off to Android's package installer via a scoped `FileProvider` (guiding you through **Install unknown apps** once if needed and resuming automatically on return).
- **Native Android Share Sheet (`ShareActivity` + `UploadService` + `ChunkedUploader`):** Accepts `ACTION_SEND` and `ACTION_SEND_MULTIPLE` (links, text, images, 4K videos, audio, files) from Gallery, X, YouTube, SoundCloud, and Chrome. Streams files in resumable **4 MiB chunks** (`POST /api/v1/uploads` -> `PATCH /api/v1/uploads/{id}` -> `POST /api/v1/uploads/{id}/complete` -> `POST /api/v1/channels/{slug}/items` with `X-Device-Name: android`) inside a foreground `dataSync` service with a live progress notification—even with the screen off.
- **Recent channels and Quick Save.** The last four destinations come first. Tap **Quick Save** for one share, or enable **Quick Save on Share** in Hub Settings to skip the sheet and queue future shares in the last permanent channel. Scratchpad and channels with automatic expiry are one-time selections. If every channel is temporary, the share sheet stays open.
- **Transfer recovery.** Keep the sheet open while it copies files to private storage. **Waiting to sync** means the copy is on your phone. The app checks the original library ID when known. **Cancel** removes only the selected share. If an upload fails, tap **Retry** in its notification. If Android pauses uploads, reopen wzyrm and tap **Retry** or **Retry all**. The phone removes each copy after the hub confirms the save.
- **Copy to computer clipboard** applies to one share, including text, links and file uploads. Pair the phone and keep the receiver connected. The service sends `metadata.send_to_clipboard: true` only when selected. In **Recent**, tap Copy, Open, Share or Download to use items from your computer.
- **First-run Hub Setup (`SetupActivity`):** Paste your Tailscale/LAN URL + optional API token once, test live against `GET /api/v1/status`, and launch (re-accessible anytime via long-pressing the launcher icon -> **Hub Settings**, or from the offline screen). Testing or saving a different host, scheme or port clears the previous token. Enter the new hub’s token if needed.
- **Adaptive icon.** The [wzyrm mark](../../docs/assets/logo.svg) appears in the launcher, setup and share sheet. Themed icons and upload notifications use its silhouette.

## Build & Sideload from macOS (2 Steps)

### 1. Install JDK 17, Gradle, and Android Command-Line Tools

```bash
brew install openjdk@17 gradle
brew install --cask android-commandlinetools

export JAVA_HOME="$(brew --prefix openjdk@17)/libexec/openjdk.jdk/Contents/Home"
export ANDROID_HOME="$HOME/Library/Android/sdk"
export PATH="$JAVA_HOME/bin:$ANDROID_HOME/platform-tools:$PATH"

mkdir -p "$ANDROID_HOME"
yes | sdkmanager --sdk_root="$ANDROID_HOME" --licenses
sdkmanager --sdk_root="$ANDROID_HOME" "platform-tools" "platforms;android-35" "build-tools;35.0.0"
```

### 2. Run Unit Tests, Build APK & Install on Phone

```bash
cd mobile/android
./gradlew testDebugUnitTest assembleDebug
```

Output APKs:
- Debug: `mobile/android/app/build/outputs/apk/debug/app-debug.apk`
- Release (R8-minified, sideloadable): `./gradlew assembleRelease` -> `mobile/android/app/build/outputs/apk/release/app-release.apk`. See signing below. Optional version overrides are `-PversionName=0.2.0 -PversionCode=2`.

Install over USB (with USB Debugging enabled on your Galaxy S25):

```bash
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

Or drop the `.apk` into your `#_` wzyrm channel / Taildrop and tap to install directly on your phone.

## Updating from a preview

**Finish pending Android transfers before uninstalling v0.3.0–v0.3.2.** Check that the items reached your hub. These previews used different temporary debug certificates, so switching to the permanent key requires uninstalling the old app. This erases local transfers and pairing. Install the signed release and pair again.

## Release signing for maintainers

Use the existing permanent keystore. Only for the first release, if no key exists, generate it once and back it up securely with its passwords.

```bash
keytool -genkeypair -keystore "$HOME/wzyrm-release.jks" -storetype JKS \
  -alias wzyrm -keyalg RSA -keysize 4096 -validity 10000 -dname "CN=wzyrm"
```

Set `ANDROID_KEYSTORE_PATH` to the file, `ANDROID_KEY_ALIAS` to `wzyrm`, and supply `ANDROID_KEYSTORE_PASSWORD` and `ANDROID_KEY_PASSWORD` through the environment. Actions decodes `ANDROID_KEYSTORE_BASE64` as described in [Releasing](../../docs/RELEASING.md#android-signing-and-preview-migration).

Debug builds and unit tests need no credentials. For a **local test only**, with signing variables unset, use `./gradlew assembleRelease -PwzyrmAllowDebugReleaseSigning=true`. Never distribute that APK.
