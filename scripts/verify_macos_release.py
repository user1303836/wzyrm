"""Verify the exact Mac payloads before upload. Never install or approve an app."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import plistlib
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import time
import uuid
import xml.etree.ElementTree as ET
import zipfile


BUNDLE = "io.wzyrm.desktop"
APP = "wzyrm.app"
BIN = Path("Contents/MacOS")
ARCH = {"aarch64": "arm64", "x64": "x86_64"}
QUARANTINE = "com.apple.quarantine"
DISTRIBUTOR = ("Scan completed, but failed because the software is not signed by a "
               "distributor that meets the system Gatekeeper requirements.")
ALLOWED = "Scan completed and software is allowed by system policy."


def require(ok, message):
    if not ok:
        raise ValueError(message)


def run(*args, codes=(0,), timeout=90):
    result = subprocess.run(args, capture_output=True, timeout=timeout)
    if result.returncode not in codes:
        message = (result.stdout + result.stderr).decode(errors="replace").strip()
        raise ValueError(f"{args[0]} exited {result.returncode} for {args[-1]}: {message}")
    return result


def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(block)
    return h.digest()


def inventory(app):
    require(app.name == APP and app.is_dir() and not app.is_symlink(), f"Invalid bundle: {app}")
    entries = {}
    for path in [app, *app.rglob("*")]:
        info = path.lstat()
        mode = info.st_mode
        require((stat.S_ISDIR(mode) or (stat.S_ISREG(mode) and info.st_nlink == 1))
                and not mode & 0o7002,
                f"Unsafe entry: {path}")
        require(path.name != ".DS_Store" and not path.name.startswith("._")
                and path.name.isprintable(),
                f"Finder metadata in bundle: {path}")
        name = path.relative_to(app.parent).as_posix()
        entries[name] = (mode, info.st_size, digest(path)) if path.is_file() else (mode, 0, None)
    return entries


def attributes(app):
    return {line.rsplit(": ", 1)[-1] for line in run("xattr", "-r", app).stdout.decode().splitlines()}


def version_tuple(text):
    require(re.fullmatch(r"\d+\.\d+(?:\.\d+)?", text), f"Invalid system version: {text}")
    return tuple(int(part) for part in text.split(".")) + (0,) * (2 - text.count("."))


def check_binary(path, identifier, arch, adhoc, microphone):
    require(path.is_file() and os.access(path, os.X_OK), f"Missing executable: {path}")
    require(run("lipo", "-archs", path).stdout.decode().strip() == arch, f"Wrong architecture: {path}")
    build = run("xcrun", "vtool", "-show-build", path).stdout.decode()
    fields = dict(re.findall(r"^\s*(platform|minos|sdk)\s+(\S+)", build, re.M))
    require(fields.get("platform") == "MACOS", f"Expected a macOS Mach-O: {path}")
    signed = run("codesign", "-dvv", "--entitlements", "-", "--xml", path)
    signature = signed.stderr.decode()
    require(f"Identifier={identifier}" in signature.splitlines(), f"Wrong signing identifier: {path}")
    require(("Signature=adhoc" in signature.splitlines()) == adhoc, f"Unexpected signing identity: {path}")
    flags = re.search(r"^CodeDirectory .*? flags=0x([0-9a-f]+)\(", signature, re.M)
    require(flags and int(flags[1], 16) == (0x10002 if adhoc else 0x10000),
            f"Expected explicit signing with Hardened Runtime: {path}")
    if not adhoc:
        run("codesign", "--verify", "--strict", "-R=anchor apple generic and "
            "certificate leaf[field.1.2.840.113635.100.6.1.13] exists", path)
    runtime = re.search(r"^Runtime Version=(\S+)", signature, re.M)
    require(runtime and version_tuple(runtime[1]) == version_tuple(fields["sdk"]),
            f"Missing Hardened Runtime or wrong SDK in signature: {path}")
    entitlements = plistlib.loads(signed.stdout) if signed.stdout else {}
    expected = {"com.apple.security.device.audio-input": True} if microphone else {}
    require(entitlements == expected and all(v is True for v in entitlements.values()),
            f"Unexpected entitlements on {path.name}: {entitlements}")
    print(f"{identifier} ({arch}) min {fields['minos']}, SDK {fields['sdk']}, "
          f"runtime {runtime[1]}, entitlements {entitlements}")
    return version_tuple(fields["minos"])


def check_app(app, args, reference=None, quarantined=False):
    print(f"Checking {app}", flush=True)
    entries = inventory(app)
    if reference is not None:
        require(entries == reference, "Packaged bundle differs from build (files, modes or bytes)")
    attrs = attributes(app)
    require(not attrs.intersection({"com.apple.FinderInfo", "com.apple.ResourceFork"}),
            "Unexpected Finder info or resource fork in app")
    require((QUARANTINE in attrs) == quarantined, f"Unexpected quarantine state: {app}")
    plist = plistlib.loads((app / "Contents/Info.plist").read_bytes())
    for key, value in {
        "CFBundleIdentifier": BUNDLE, "CFBundleExecutable": "wzyrm-desktop",
        "CFBundlePackageType": "APPL", "CFBundleName": "wzyrm",
        "CFBundleVersion": args.version, "CFBundleShortVersionString": args.version,
        "LSMinimumSystemVersion": "13.0",
    }.items():
        require(plist.get(key) == value, f"Expected {key} = {value}")
    require(plist.get("NSMicrophoneUsageDescription", "").strip(), "Missing microphone purpose")
    require(plist.get("NSLocalNetworkUsageDescription", "").strip()
            and plist.get("NSBonjourServices") == ["_wzyrm._tcp"], "Missing local network declarations")
    require({p.name for p in (app / BIN).iterdir()} == {"wzyrm-desktop", "wzyrmd"},
            "Unexpected Contents/MacOS layout")
    run("codesign", "--verify", "--deep", "--strict", "--verbose=2", app)
    run("codesign", "--verify", "--strict", app / BIN / "wzyrmd")
    arch = ARCH[args.arch]
    desktop = check_binary(app / BIN / "wzyrm-desktop", BUNDLE, arch, args.expect_adhoc, True)
    hub = check_binary(app / BIN / "wzyrmd", BUNDLE + ".wzyrmd", arch, args.expect_adhoc, False)
    require(max(desktop, hub) == version_tuple(plist["LSMinimumSystemVersion"]),
            "Declared macOS minimum does not match the packaged executables")
    return entries


def quarantine(path, flags, agent, recursive=False):
    value = f"{flags};{int(time.time()):x};{agent};{str(uuid.uuid4()).upper()}"
    run("xattr", "-wr" if recursive else "-w", QUARANTINE, value, path)
    print(f"Testing {path.name} with quarantine {flags} ({agent})", flush=True)


def assess(path, kind, adhoc):
    context = ["--context", "context:primary-signature"] if kind == "open" else []
    result = run("spctl", "--assess", "--raw", "--type", kind, "--ignore-cache", "--no-cache",
                 *context, path, codes=(3,) if adhoc else (0,))
    assessment = plistlib.loads(result.stdout)
    source = assessment["assessment:authority"].get("assessment:authority:source")
    print(f"spctl {kind} exit {result.returncode}, verdict {assessment['assessment:verdict']}, source {source}")
    require(assessment["assessment:verdict"] is (not adhoc) and not assessment.get("assessment:override"),
            f"Unexpected policy verdict: {assessment}")
    if adhoc:
        require(source in (None, "no usable signature"), f"Unexpected rejection: {assessment}")


def check_scan(result, adhoc):
    lines = (result.stdout + result.stderr).decode().splitlines()
    verdicts = [s for s in lines if s and not re.fullmatch(r"Progress: \d+/\d+", s)]
    print(f"gktool exit {result.returncode}: {verdicts}")
    require(result.returncode == (70 if adhoc else 0) and verdicts == [DISTRIBUTOR if adhoc else ALLOWED],
            "Unexpected Gatekeeper scan result")


def check_distribution(result, adhoc):
    findings = [(item["SyspolicyCheckErrorLevel"], item["SyspolicyCheckShortError"])
                for item in json.loads(result.stdout)["output"]]
    print(f"syspolicy_check exit {result.returncode}: {findings}")
    if adhoc:
        allowed = {
            (("Fatal", "Notary Ticket Missing"), ("Warning", "Adhoc Signed App")),
            (("Fatal", "Internal Xprotect Error"), ("Fatal", "Notary Ticket Missing")),
            (("Fatal", "Internal Xprotect Error"), ("Fatal", "Notary Ticket Missing"), ("Warning", "Adhoc Signed App")),
        }
        require(result.returncode == 70 and tuple(sorted(findings)) in allowed,
                "Unexpected distribution policy findings")
    else:
        require(result.returncode == 0 and findings == [],
                "Unexpected distribution policy findings")


def check_policy(app, adhoc, flags):
    for path in [app, app / BIN / "wzyrm-desktop", app / BIN / "wzyrmd"]:
        value = run("xattr", "-p", QUARANTINE, path).stdout
        require(value.startswith((flags + ";").encode()), f"Missing {flags} quarantine on {path}")
    check_scan(run("gktool", "scan", app, codes=(0, 70)), adhoc)
    assess(app, "execute", adhoc)
    check_distribution(run("syspolicy_check", "distribution", "--json", app, codes=(0, 70)), adhoc)


def check_member(remaining, name, mode, size):
    require(name in remaining, f"Unexpected or duplicate archive member: {name!r}")
    expected, length, _ = remaining.pop(name)
    require(mode == expected and size == length, f"Wrong archive entry type, mode or size: {name}")


def extract_update(archive, parent, reference):
    # The updater strips exactly one path component. Write only known regular files.
    remaining = reference.copy()
    with tarfile.open(archive, "r|gz") as tar:
        for item in tar:
            require(item.isdir() or item.isreg(), f"Invalid updater entry: {item.name}")
            kind = stat.S_IFDIR if item.isdir() else stat.S_IFREG
            check_member(remaining, item.name, kind | item.mode, item.size)
            target = parent / item.name
            if item.isdir():
                target.mkdir(exist_ok=True)
            else:
                with tar.extractfile(item) as source, target.open("xb") as dest:
                    shutil.copyfileobj(source, dest)
            target.chmod(item.mode)
    require(not remaining, "Incomplete updater archive")


def check_zip(archive, reference):
    remaining = reference.copy()
    with zipfile.ZipFile(archive) as package:
        for item in package.infolist():
            require(item.filename == item.orig_filename, "Invalid ZIP filename")
            check_member(remaining, item.filename.removesuffix("/"), item.external_attr >> 16, item.file_size)
    require(not remaining, "Incomplete ZIP archive")


def copy_dmg(image, dest):
    run("hdiutil", "verify", "-quiet", image)
    mount = dest.parent / "mount"
    mount.mkdir()
    run("hdiutil", "attach", "-readonly", "-nobrowse", "-noautoopen", "-mountpoint", mount, image)
    try:
        require({p.name for p in mount.iterdir()} <= {APP, "Applications", ".VolumeIcon.icns"},
                "Unexpected entry on disk image")
        icon = mount / ".VolumeIcon.icns"
        require(not icon.is_symlink() and (not icon.exists() or icon.is_file()), "Unexpected volume icon")
        require(os.readlink(mount / "Applications") == "/Applications", "Wrong Applications link")
        inventory(mount / APP)
        run("ditto", mount / APP, dest)
    finally:
        run("hdiutil", "detach", mount)


def expand_pkg(package, dest, args, flags, agent):
    assess(package, "install", args.expect_adhoc)
    expanded = dest.parent / "expanded"
    run("pkgutil", "--expand-full", package, expanded)
    require({p.name for p in expanded.iterdir()} == {"PackageInfo", "Payload", "Bom"}
            and not any(p.is_symlink() for p in expanded.iterdir()),
            "Expected a single script-free component package")
    info = ET.parse(expanded / "PackageInfo").getroot()
    require(info.get("identifier") == BUNDLE and info.get("version") == args.version
            and info.get("install-location") == "/Applications" and info.find("scripts") is None,
            "Wrong package metadata")
    payload = expanded / "Payload"
    require(list(payload.iterdir()) == [payload / APP], "Unexpected package payload")
    (payload / APP).rename(dest)
    # Expanding a component package is not an Installer launch.
    inventory(dest)
    quarantine(dest, flags, agent, recursive=True)


def check_container(args, work, reference, flags, agent):
    trial = work / flags
    trial.mkdir()
    package = trial / ("download" + args.package.suffix)
    shutil.copyfile(args.package, package)
    quarantine(package, flags, agent)
    dest = trial / "Applications" / APP
    dest.parent.mkdir()
    if package.suffix == ".dmg":
        assess(package, "open", args.expect_adhoc)
        copy_dmg(package, dest)
    elif package.suffix == ".zip":
        check_zip(package, reference)
        run("ditto", "-x", "-k", package, dest.parent)
    else:
        expand_pkg(package, dest, args, flags, agent)
    check_app(dest, args, reference, quarantined=True)
    check_policy(dest, args.expect_adhoc, flags)
    return dest


def check_update(args, work, reference, destination):
    archive = args.updater
    signature = Path(str(archive) + ".sig")
    require(archive.is_file() and not archive.is_symlink() and signature.is_file()
            and not signature.is_symlink(), "Missing updater archive or signature")
    verified = run("node", Path(__file__).with_name("generate-updater-manifest.mjs"), "--verify-asset",
                   archive, args.version)
    require(verified.stdout.strip() == b"Verified updater signature and signed version.",
            "Updater verifier did not confirm the signature")
    print("Verified updater signature and signed version")
    staging = work / "staging"
    staging.mkdir()
    extract_update(archive, staging, reference)
    destination.rename(work / "backup")
    (staging / APP).rename(destination)
    check_app(destination, args, reference)
    check_scan(run("gktool", "scan", destination, codes=(0, 70)), False)
    return destination


def check_launch(app, version, arch, work):
    # Interactive Gatekeeper dialogs can block open indefinitely. Only launch
    # the locally built / authenticated updater copy in a fresh instance.
    require(platform.machine() == arch, f"Launch test needs a native {arch} runner")
    require(QUARANTINE not in attributes(app), "Refusing to launch a quarantined copy")
    output = work / "version.txt"
    # open -W can miss the exit of a process that returns this quickly.
    output.touch()
    run("open", "-n", "-g", "--stdout", output, app, "--args", "--version", timeout=30)
    deadline = time.monotonic() + 10
    while not output.read_bytes().endswith(b"\n") and time.monotonic() < deadline:
        time.sleep(0.05)
    require(output.read_text().strip() == f"wzyrm-desktop v{version}", "LaunchServices version mismatch")
    hub = run(app / BIN / "wzyrmd", "--version", timeout=10).stdout.decode().strip()
    require(re.fullmatch(r"wzyrmd v" + re.escape(version) + r"( \([^\n]+\))?", hub),
            f"Bundled hub version mismatch: {hub}")
    print(f"LaunchServices: {output.read_text().strip()}, {hub}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--expect-adhoc", action="store_true",
                        help="Require the specific untrusted ad-hoc verdict instead of Apple approval")
    parser.add_argument("--launch", action="store_true", help="Exercise --version on a native build runner")
    parser.add_argument("version")
    parser.add_argument("arch", choices=ARCH)
    parser.add_argument("app", type=Path)
    parser.add_argument("package", type=Path)
    parser.add_argument("updater", type=Path, nargs="?")
    args = parser.parse_args()
    require(re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?", args.version), "Invalid version")
    require(args.package.suffix in {".dmg", ".pkg", ".zip"} and args.package.is_file()
            and not args.package.is_symlink(), "Expected a regular DMG, ZIP or PKG")
    args.app = args.app.absolute()
    reference = check_app(args.app, args)
    require(run("spctl", "--status").stdout.strip() == b"assessments enabled",
            "This runner cannot verify Gatekeeper policy")
    with tempfile.TemporaryDirectory(prefix="wzyrm-verify-") as directory:
        work = Path(directory)
        for flags, agent in [("0081", "Safari"), ("0083", "Google Chrome")]:
            installed = check_container(args, work, reference, flags, agent)
        if args.updater:
            local = check_update(args, work, reference, installed)
        elif args.launch:
            local = work / APP
            run("ditto", args.app, local)
            check_app(local, args, reference)
        if args.launch:
            check_launch(local, args.version, ARCH[args.arch], work)
    print(f"Verified package integrity for {args.arch} v{args.version}")
    if args.expect_adhoc:
        print("::warning::Gatekeeper rejected the quarantined ad-hoc app. "
              "This build has no Developer ID or notarization. Finder launch and Open Anyway are unconfirmed.")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, KeyError, subprocess.TimeoutExpired, tarfile.TarError,
            zipfile.BadZipFile, plistlib.InvalidFileException, ET.ParseError) as error:
        sys.exit(f"macOS verification failed: {error}")
