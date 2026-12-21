#!/usr/bin/env bash
set -euo pipefail

if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
  echo "Usage: $0 <X.Y.Z> [android-version-code]" >&2
  exit 1
fi

NEW_VERSION="${1#v}"
ANDROID_CODE_OVERRIDE="${2:-}"

if ! [[ "$NEW_VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "error: invalid semver '$1' (expected X.Y.Z or X.Y.Z-prerelease)" >&2
  exit 1
fi

if [ -n "$ANDROID_CODE_OVERRIDE" ] && ! [[ "$ANDROID_CODE_OVERRIDE" =~ ^[1-9][0-9]*$ ]]; then
  echo "error: android-version-code must be a positive integer" >&2
  exit 1
fi

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"

python3 - "$ROOT_DIR" "$NEW_VERSION" "$ANDROID_CODE_OVERRIDE" <<'PY'
import json
import os
import re
import sys

root, new_ver, code_override = sys.argv[1], sys.argv[2], sys.argv[3]
mv3_ver = new_ver.split("-", 1)[0]

def replace_once(rel_path: str, pattern: str, replacement: str, flags: int = 0) -> None:
    full = os.path.join(root, rel_path)
    with open(full, "r", encoding="utf-8") as f:
        text = f.read()
    updated, count = re.subn(pattern, replacement, text, count=1, flags=flags)
    if count != 1:
        raise SystemExit(f"error: expected 1 match in {rel_path}, found {count}")
    with open(full, "w", encoding="utf-8") as f:
        f.write(updated)

def update_json_version(rel_path: str, ver: str) -> None:
    full = os.path.join(root, rel_path)
    with open(full, "r", encoding="utf-8") as f:
        data = json.load(f)
    if "version" not in data:
        raise SystemExit(f"error: missing 'version' key in {rel_path}")
    data["version"] = ver
    with open(full, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2, ensure_ascii=False)
        f.write("\n")

# 1. Go single-source version
replace_once(
    "internal/version/version.go",
    r'(Version\s*=\s*")([^"]+)(")',
    rf'\g<1>{new_ver}\g<3>',
)

# 2. Tauri desktop manifests
update_json_version("desktop/src-tauri/tauri.conf.json", new_ver)
update_json_version("desktop/package.json", new_ver)
replace_once(
    "desktop/src-tauri/Cargo.toml",
    r'(\[package\][^\[]*?^version\s*=\s*")([^"]+)(")',
    rf'\g<1>{new_ver}\g<3>',
    flags=re.MULTILINE | re.DOTALL,
)
replace_once(
    "desktop/src-tauri/Cargo.lock",
    r'(\[\[package\]\]\s+name = "wzyrm-desktop"\s+version = ")([^"]+)(")',
    rf'\g<1>{new_ver}\g<3>',
)

# 3. UI & website package.json
update_json_version("ui/package.json", new_ver)
update_json_version("site/package.json", new_ver)

# 4. Browser extension MV3 manifest (numeric X.Y.Z only) + popup footer badge
update_json_version("extensions/browser/manifest.json", mv3_ver)
replace_once(
    "extensions/browser/popup.html",
    r'(<span class="version mono">v)([^<]+)(</span>)',
    rf'\g<1>{new_ver}\g<3>',
)

# 5. Android app/build.gradle.kts
gradle_path = os.path.join(root, "mobile/android/app/build.gradle.kts")
with open(gradle_path, "r", encoding="utf-8") as f:
    gradle_text = f.read()

m_name = re.search(r'versionName\s*=\s*resolvedVersionName\s*\?:\s*"([^"]+)"', gradle_text)
m_code = re.search(r'versionCode\s*=\s*resolvedVersionCode\s*\?:\s*(\d+)', gradle_text)
if not m_name or not m_code:
    raise SystemExit("error: could not locate versionName/versionCode defaults in mobile/android/app/build.gradle.kts")

cur_name = m_name.group(1)
cur_code = int(m_code.group(1))
if code_override:
    next_code = int(code_override)
elif cur_name == new_ver:
    next_code = cur_code
else:
    next_code = cur_code + 1

gradle_text, n1 = re.subn(
    r'(versionCode\s*=\s*resolvedVersionCode\s*\?:\s*)\d+',
    rf'\g<1>{next_code}',
    gradle_text,
    count=1,
)
gradle_text, n2 = re.subn(
    r'(versionName\s*=\s*resolvedVersionName\s*\?:\s*")[^"]+(")',
    rf'\g<1>{new_ver}\g<2>',
    gradle_text,
    count=1,
)
if n1 != 1 or n2 != 1:
    raise SystemExit("error: failed to update Android versionCode/versionName")

with open(gradle_path, "w", encoding="utf-8") as f:
    f.write(gradle_text)

print(f"Bumped wzyrm to v{new_ver} (MV3: {mv3_ver}, Android versionCode: {next_code})")
if "-" not in new_ver:
    print(f"After v{new_ver} is published, sync root install.sh with the GitHub Release installer, site/public/assets/releases.js (version, asset bytes and DMG digests) and site/test/release*.mjs. Run `npm --prefix site test && npm --prefix site run build`.")
PY
