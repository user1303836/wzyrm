"""Run with /usr/bin/python3 -B scripts/test_macos_release.py on a Mac."""

import io
import json
from pathlib import Path
import platform
import plistlib
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import zipfile

import verify_macos_release as mac


SCRIPTS = Path(__file__).resolve().parent
TAURI = SCRIPTS.parent / "desktop/src-tauri"


def result(code, stdout):
    return subprocess.CompletedProcess([], code, stdout.encode(), b"")


class PolicyTests(unittest.TestCase):
    def test_only_the_full_distributor_verdict_is_expected(self):
        altered = "Scan completed, but failed because the software has been altered."
        mac.check_scan(result(70, "\rProgress: 1/1\n" + mac.DISTRIBUTOR), True)
        mac.check_scan(result(0, mac.ALLOWED), False)
        for code, verdict, adhoc in [
            (70, altered, True), (70, altered + "\n" + mac.DISTRIBUTOR, True),
            (70, mac.DISTRIBUTOR, False), (0, mac.ALLOWED, True),
            (1, mac.DISTRIBUTOR, True), (70, "", True),
        ]:
            with self.subTest(verdict=verdict), self.assertRaises(ValueError):
                mac.check_scan(result(code, verdict), adhoc)

    def test_no_extra_or_missing_policy_findings(self):
        def check(*findings):
            data = [{"SyspolicyCheckErrorLevel": level, "SyspolicyCheckShortError": text}
                    for level, text in findings]
            mac.check_distribution(result(70, json.dumps({"output": data})), True)

        ticket = ("Fatal", "Notary Ticket Missing")
        adhoc = ("Warning", "Adhoc Signed App")
        xprotect = ("Fatal", "Internal Xprotect Error")
        check(adhoc, ticket)
        check(ticket, xprotect)
        check(adhoc, ticket, xprotect)
        for findings in [[], [ticket], [xprotect], [adhoc, ticket, ("Fatal", "Altered")]]:
            with self.assertRaises(ValueError):
                check(*findings)

    def test_no_policy_override_or_other_denial(self):
        for verdict, source, override in [(True, "", False), (False, "revoked", False), (False, "", True)]:
            data = {"assessment:verdict": verdict, "assessment:override": override,
                    "assessment:authority": {"assessment:authority:source": source or "no usable signature"}}
            with patch.object(mac, "run", return_value=result(3, plistlib.dumps(data).decode())):
                with self.assertRaises(ValueError):
                    mac.assess("test.app", "execute", True)

    def test_no_quarantined_launch(self):
        with patch.object(mac, "attributes", return_value={mac.QUARANTINE}), patch.object(mac, "run") as run:
            with self.assertRaisesRegex(ValueError, "quarantined"):
                mac.check_launch(None, "1.2.3", platform.machine(), None)
            run.assert_not_called()


class ArchiveTests(unittest.TestCase):
    def test_rejects_unsafe_or_incomplete_updater(self):
        name = "wzyrm.app"
        reference = {name: (stat.S_IFDIR | 0o755, 0, None)}
        for entries in [[], [("../outside", tarfile.DIRTYPE)], [("/app", tarfile.DIRTYPE)],
                        [(name, tarfile.DIRTYPE)] * 2, [(name, tarfile.REGTYPE)],
                        [(name, tarfile.LNKTYPE)], [(name, tarfile.SYMTYPE)]]:
            with self.subTest(entries=entries), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                with tarfile.open(root / "update.tgz", "w:gz") as tar:
                    for path, kind in entries:
                        item = tarfile.TarInfo(path)
                        item.mode, item.type = 0o755, kind
                        tar.addfile(item)
                with self.assertRaises(ValueError):
                    mac.extract_update(root / "update.tgz", root, reference)

    def test_zip_rejects_unexpected_paths_and_modes(self):
        for name in ["../app", "wzyrm.app", "wzyrm.app/setup.command"]:
            stream = io.BytesIO()
            with zipfile.ZipFile(stream, "w") as archive:
                archive.writestr(name, b"")
            with self.assertRaises(ValueError):
                mac.check_zip(stream, {"wzyrm.app": (stat.S_IFDIR | 0o755, 0, None)})


@unittest.skipUnless(sys.platform == "darwin", "requires native signing and Gatekeeper")
class MacTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="wzyrm test ")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        app = self.root / "payload" / mac.APP
        self.app = app
        (app / mac.BIN).mkdir(parents=True)
        self.args = SimpleNamespace(version="1.2.3", arch="aarch64" if platform.machine() == "arm64" else "x64",
                                    expect_adhoc=True)
        plist = plistlib.loads((TAURI / "Info.plist").read_bytes())
        plist.update(CFBundleName="wzyrm", CFBundleIdentifier=mac.BUNDLE, CFBundlePackageType="APPL",
                     CFBundleExecutable="wzyrm-desktop", CFBundleVersion="1.2.3",
                     CFBundleShortVersionString="1.2.3", LSMinimumSystemVersion="13.0")
        (app / "Contents/Info.plist").write_bytes(plistlib.dumps(plist))
        desktop = app / mac.BIN / "wzyrm-desktop"
        source = self.root / "main.c"
        source.write_text("int main(void) { return 0; }")
        mac.run("xcrun", "clang", "-mmacosx-version-min=13.0", source, "-o", desktop)
        helper = self.root / "scripts/prepare-macos-sidecar.sh"
        helper.parent.mkdir()
        shutil.copy(SCRIPTS / helper.name, helper)
        target = "aarch64-apple-darwin" if self.args.arch == "aarch64" else "x86_64-apple-darwin"
        tauri = self.root / "desktop/src-tauri"
        binary = f"binaries/wzyrmd-{target}"
        (tauri / "binaries").mkdir(parents=True)
        shutil.copy(desktop, tauri / binary)
        output = mac.run("env", "-u", "APPLE_CERTIFICATE", "APPLE_SIGNING_IDENTITY=-", helper, target)
        bundle = json.loads(output.stdout)["bundle"]
        self.assertEqual(bundle["externalBin"], [])
        self.assertEqual(bundle["macOS"]["files"], {"MacOS/wzyrmd": binary})
        self.hub = app / mac.BIN / "wzyrmd"
        shutil.copy(tauri / binary, self.hub)
        self.seal()

    def seal(self):
        mac.run("codesign", "--force", "-s", "-", "--options", "runtime",
                "--entitlements", TAURI / "Entitlements.plist", self.app)

    def test_valid_seal_is_insufficient(self):
        mac.check_app(self.app, self.args)
        self.args.expect_adhoc = False
        with self.assertRaisesRegex(ValueError, "identity"):
            mac.check_app(self.app, self.args)
        self.args.expect_adhoc = True
        for expected, options in [
            ("entitlements", ["--options", "runtime", "--entitlements", TAURI / "Entitlements.plist"]),
            ("Hardened Runtime", []),
        ]:
            mac.run("codesign", "--force", "-s", "-", "-i", mac.BUNDLE + ".wzyrmd", *options, self.hub)
            self.seal()
            with self.assertRaisesRegex(ValueError, expected):
                mac.check_app(self.app, self.args)

    def test_wrong_metadata_architecture_and_unsafe_links(self):
        self.args.arch = "x64" if self.args.arch == "aarch64" else "aarch64"
        with self.assertRaisesRegex(ValueError, "architecture"):
            mac.check_app(self.app, self.args)
        mac.run("plutil", "-replace", "LSMinimumSystemVersion", "-string", "12.0",
                self.app / "Contents/Info.plist")
        self.seal()
        with self.assertRaisesRegex(ValueError, "LSMinimumSystemVersion"):
            mac.check_app(self.app, self.args)
        (self.app / "Contents/extra").symlink_to(self.hub)
        with self.assertRaisesRegex(ValueError, "Unsafe entry"):
            mac.inventory(self.app)

    def test_quarantined_zip_and_script_free_pkg(self):
        reference = mac.check_app(self.app, self.args)
        self.args.package = self.root / "test.zip"
        mac.run("ditto", "-c", "-k", "--keepParent", "--norsrc", self.app, self.args.package)
        copied = mac.check_container(self.args, self.root, reference, "0081", "Safari")
        with (copied / mac.BIN / "wzyrmd").open("ab") as hub:
            hub.write(b"changed")
        with self.assertRaises(ValueError):
            mac.check_app(copied, self.args, quarantined=True)
        self.args.package = self.root / "test.pkg"
        mac.run("pkgbuild", "--root", self.app.parent, "--install-location", "/Applications",
                "--identifier", mac.BUNDLE, "--version", self.args.version, self.args.package)
        mac.check_container(self.args, self.root, reference, "0083", "Google Chrome")


if __name__ == "__main__":
    unittest.main()
