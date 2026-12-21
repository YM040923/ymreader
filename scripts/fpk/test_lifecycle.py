#!/usr/bin/env python3
"""Exercise fnOS install timing with a non-root package identity on Linux."""
import importlib.machinery
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

HERE = Path(__file__).resolve().parent


@unittest.skipUnless(os.name == "posix" and shutil.which("bash"), "Requires Linux and bash")
class InstallLifecycleTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="reader-fpk-lifecycle-")
        self.root = Path(self.temporary.name)
        self.root.chmod(0o755)
        self.uid = 65534 if os.geteuid() == 0 else os.geteuid()
        self.gid = 65534 if os.geteuid() == 0 else os.getegid()
        self.parent = self.root / "platform appdata"
        self.parent.mkdir()
        self.parent.chmod(0o555)
        self.pkgvar = self.parent / "ymreader"
        self.hooks = self.root / "cmd"
        shutil.copytree(HERE / "template/cmd", self.hooks)
        self.env = {**os.environ, "TRIM_PKGVAR": str(self.pkgvar)}

    def tearDown(self):
        self.parent.chmod(0o755)
        self.temporary.cleanup()

    def package_user(self):
        if os.geteuid() == 0:
            os.setgroups([])
            os.setgid(self.gid)
            os.setuid(self.uid)

    def run_hook(self, name, env=None):
        return subprocess.run(["bash", str(self.hooks / name)], env=env or self.env,
                              preexec_fn=self.package_user, capture_output=True, text=True)

    def platform_creates_data_directory(self):
        self.parent.chmod(0o755)
        self.pkgvar.mkdir()
        if os.geteuid() == 0:
            os.chown(self.pkgvar, self.uid, self.gid)
        self.parent.chmod(0o555)

    def test_install_init_before_platform_creates_data_directory(self):
        probe = subprocess.run(["mkdir", str(self.pkgvar)], env=self.env,
                               preexec_fn=self.package_user, capture_output=True, text=True)
        self.assertNotEqual(probe.returncode, 0, "Test parent must deny package-user writes")
        result = self.run_hook("install_init")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(self.pkgvar.exists(), "install_init must leave creation to fnOS")

    def test_install_callback_creates_writable_cache_and_preserves_data(self):
        self.platform_creates_data_directory()
        result = self.run_hook("install_callback")
        self.assertEqual(result.returncode, 0, result.stderr)
        for relative in ("data", "cache/thumbnails", "cache/pages"):
            folder = self.pkgvar / relative
            self.assertTrue(folder.is_dir(), relative)
            self.assertEqual(folder.stat().st_uid, self.uid)
        marker = self.pkgvar / "data/keep.db"
        marker.write_bytes(b"existing database")
        result = self.run_hook("install_callback")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(marker.read_bytes(), b"existing database")
        probe = subprocess.run(["bash", "-c", 'touch "$TRIM_PKGVAR/cache/pages/page-test"'],
                               env=self.env, preexec_fn=self.package_user, capture_output=True, text=True)
        self.assertEqual(probe.returncode, 0, probe.stderr)

    def test_upgrade_preserves_existing_database(self):
        self.platform_creates_data_directory()
        data = self.pkgvar / "data"
        data.mkdir()
        marker = data / "keep.db"
        marker.write_bytes(b"existing database")
        result = self.run_hook("upgrade_init")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(marker.read_bytes(), b"existing database")
        self.assertTrue((self.pkgvar / "cache/pages").is_dir())

    def test_install_callback_fails_if_platform_did_not_supply_data_directory(self):
        self.platform_creates_data_directory()
        env = {key: value for key, value in self.env.items() if key != "TRIM_PKGVAR"}
        result = self.run_hook("install_callback", env)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(list(self.pkgvar.iterdir()), [])


class PackageIdentityTests(unittest.TestCase):
    def setUp(self):
        loader = importlib.machinery.SourceFileLoader("build_fpk", str(HERE / "build-fpk.py"))
        spec = importlib.util.spec_from_loader("build_fpk", loader)
        self.build = importlib.util.module_from_spec(spec)
        loader.exec_module(self.build)
        self.release = json.loads((HERE / "release.json").read_text(encoding="utf-8"))
        # Synthetic input for offline parsing only; never passed to fnpack.
        self.version = "0.0.0"
        self.image = f"ghcr.io/ym040923/ymreader:v{self.version}@sha256:" + "ab" * 32

    def test_default_identity_is_independent(self):
        branding = self.build.resolve_branding({})
        self.assertEqual(branding["appname"], "ymreader")
        self.assertEqual(branding["display_name"], "YMReader")
        self.assertEqual(branding["desktop_app"], "ymreader.Application")
        self.assertEqual(branding["service_port"], "6682")
        for role in ("maintainer", "distributor"):
            self.assertEqual(branding[role], "YM040923")
            self.assertEqual(branding[role + "_url"], "https://github.com/YM040923/ymreader")
        description = self.build.read_description(branding)
        self.assertIn("https://github.com/YM040923/ymreader/issues", description)
        self.assertIn("6682", description)
        self.assertIn("NowenReader", description)
        self.assertIn("GPL-3.0", description)

    def test_native_manifest_uses_fnpack_numeric_versions(self):
        for version, expected in [("0.1.0-local", "0.1.0"), ("1.2.3", "1.2.3"), ("1.2.3-rc.2", "1.2.3-2002")]:
            self.assertEqual(self.build.native_manifest_version(version), expected)
        for invalid in ["1.2.3-rc", "1.2.3-beta.1000", "1.2", "bad\nappname=override"]:
            with self.assertRaises(ValueError):
                self.build.native_manifest_version(invalid)

    def test_native_elf_rejects_cross_arch_and_non_linux_binaries(self):
        from native.runtime import check_elf
        for platform, machine in [("x86", 62), ("arm", 183)]:
            elf = b"\x7fELF\x02\x01" + bytes(12) + machine.to_bytes(2, "little")
            check_elf(elf, platform, "server")
            with self.assertRaises(ValueError):
                check_elf(elf, "arm" if platform == "x86" else "x86", "server")
            with self.assertRaises(ValueError):
                check_elf(b"MZ", platform, "server")

    def test_image_requires_matching_stable_release_and_digest(self):
        self.assertNotIn("image", self.release)
        self.assertNotIn("version", self.release)
        self.build.validate_image(self.version, self.image)
        for image in (None, "", self.image.split("@")[0], self.image[:-1], self.image[:-1] + "z",
                      self.image.replace("ym040923", "another-owner"),
                      self.image.replace("v0.0.0", "latest"), self.image.replace("v0.0.0", "v0.0.1")):
            with self.subTest(image=image), self.assertRaises(ValueError):
                self.build.validate_image(self.version, image)
        with self.assertRaises(ValueError):
            self.build.validate_image("0.0.0-rc", self.image.replace("0.0.0", "0.0.0-rc"))

    def test_override_branding_for_a_fork(self):
        branding = self.build.resolve_branding(
            self.release, appname="ymreader-test", display_name="YM 阅读", port=6690,
            icon_prefix="ymreader-test-icon")
        self.assertEqual(branding["appname"], "ymreader-test")
        self.assertEqual(branding["icon_prefix"], "ymreader-test-icon")
        self.assertEqual(branding["display_name"], "YM 阅读")
        self.assertEqual(branding["desktop_app"], "ymreader-test.Application")
        self.assertEqual(branding["service_port"], "6690")

    def test_branding_rejects_invalid_values(self):
        with self.assertRaises(ValueError):
            self.build.resolve_branding(self.release, appname="nowen-reader")
        with self.assertRaises(ValueError):
            self.build.resolve_branding(self.release, port=0)
        with self.assertRaises(ValueError):
            self.build.resolve_branding(self.release, appname="Bad Name")
        with self.assertRaises(ValueError):
            self.build.resolve_branding(self.release, appname="ymreader", port=70000)
        with self.assertRaises(ValueError):
            self.build.resolve_branding(self.release, display_name="`broken`")

    def test_render_writes_override_identity(self):
        branding = self.build.resolve_branding(self.release, appname="ymreader", display_name="YM 阅读", port=6690)
        with tempfile.TemporaryDirectory() as temporary:
            source = Path(temporary) / "src"
            shutil.copytree(HERE / "template", source)
            description = self.build.read_description(branding)
            self.build.render_templates(source, self.version, self.image, description, branding)
            manifest = (source / "manifest").read_text(encoding="utf-8")
            ui = json.loads((source / "app/ui/config").read_text(encoding="utf-8"))
            compose = (source / "app/docker/docker-compose.yaml").read_text(encoding="utf-8")
            self.assertIn("appname               = ymreader", manifest)
            self.assertIn("service_port          = 6690", manifest)
            self.assertIn("ymreader.Application", ui[".url"])
            self.assertEqual(ui[".url"]["ymreader.Application"]["port"], "6690")
            self.assertIn("DATABASE_URL: /data/ymreader.db", compose)
            self.assertIn(f"image: {self.image}", compose)
            self.assertIn("container_name: ymreader", compose)
            self.assertIn("6690", description)
            self.assertIn("TRIM_PKGVAR", compose)
            resource = json.loads((source / "config/resource").read_text(encoding="utf-8"))
            self.assertEqual(resource["data-share"]["shares"], [{"name": "ymreader"}])
            self.assertEqual(resource["docker-project"]["projects"][0]["name"], "ymreader")
            self.assertNotIn("{{", manifest + compose + json.dumps(ui, ensure_ascii=False))

    def test_templates_are_parameterized(self):
        manifest = (HERE / "template/manifest").read_text(encoding="utf-8")
        ui = (HERE / "template/app/ui/config").read_text(encoding="utf-8")
        resource = (HERE / "template/config/resource").read_text(encoding="utf-8")
        compose = (HERE / "template/app/docker/docker-compose.yaml").read_text(encoding="utf-8")
        self.assertIn("{{APPNAME}}", manifest)
        self.assertIn("{{DISPLAY_NAME}}", manifest)
        self.assertIn("{{SERVICE_PORT}}", manifest)
        self.assertIn("{{DESKTOP_APP}}", ui)
        self.assertIn("{{APPNAME}}", resource)
        self.assertIn("{{APPNAME}}", compose)
        for text in (manifest, ui, resource, compose):
            self.assertNotIn("nowen-reader", text)


if __name__ == "__main__":
    unittest.main()
