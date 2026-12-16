import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from tools import install, resources, setup


class InstallTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.runner = Path(folder.name) / "测试 启动器"
        self.source = Path(folder.name) / "dist"
        self.plugins = self.runner / "plugins"
        self.plugins.mkdir(parents=True)
        (self.runner / "vise_core.dll").touch()
        (self.source / "ViceSubNative").mkdir(parents=True)
        (self.source / install.CATALOG).write_bytes(b"VSNAT03\0" + bytes(64))
        (self.source / install.PLUGIN).write_bytes(b"plugin")
        (self.source / install.SETTINGS).write_bytes(b"defaults")
        self.index = self.plugins / install.CATALOG
        self.plugin = self.plugins / install.PLUGIN
        self.settings = self.plugins / install.SETTINGS
        self.receipt = self.plugins / install.RECEIPT
        self.audio = self.runner / "audio.rpf"
        self.audio.touch()
        self.enterContext(patch("tools.install.subprocess.check_output", return_value=b""))

    def test_fresh_install_repeat_and_undo(self):
        backup = install.install(self.runner, self.source)
        for name in install.FILES:
            self.assertEqual((self.plugins / name).read_bytes(), (self.source / name).read_bytes())
        self.assertIsNone(install.install(self.runner, self.source))
        self.assertEqual(list((self.runner / install.BACKUPS).iterdir()), [backup])
        reverse = install.restore(self.runner, backup.name)
        self.assertFalse(any((self.plugins / name).exists() for name in install.MANAGED))
        install.restore(self.runner, reverse.name)
        self.assertEqual(self.plugin.read_bytes(), b"plugin")

    def test_upgrade_and_restore_without_touching_preferences(self):
        self.settings.parent.mkdir()
        self.settings.write_bytes(b"custom")
        self.plugin.write_bytes(b"old")
        backup = install.install(self.runner, self.source)
        self.assertEqual(self.settings.read_bytes(), b"custom")
        self.assertEqual(self.plugin.read_bytes(), b"plugin")
        self.settings.write_bytes(b"edited")
        install.restore(self.runner, backup.name)
        self.assertEqual(self.plugin.read_bytes(), b"old")
        self.assertEqual(self.settings.read_bytes(), b"edited")
        self.assertFalse(self.index.exists())

    def test_uninstall_is_reversible_and_scoped(self):
        install.install(self.runner, self.source)
        other = self.plugins / "other.asi"
        other.touch()
        backup = install.uninstall(self.runner)
        self.assertTrue(self.settings.exists() and other.is_file())
        self.assertFalse(self.index.exists() or self.plugin.exists())
        self.assertIsNone(install.uninstall(self.runner))
        install.restore(self.runner, backup.name)
        self.assertTrue(self.plugin.is_file() and self.index.is_file())

    def test_failure_reverts_earlier_changes(self):
        original = Path.replace

        def fail_plugin(path, destination):
            if destination == self.plugin:
                raise PermissionError("in use")
            return original(path, destination)

        with patch.object(Path, "replace", fail_plugin), self.assertRaises(PermissionError):
            install.install(self.runner, self.source)
        self.assertFalse(any((self.plugins / name).exists() for name in install.MANAGED))
        self.assertFalse((self.runner / ".ViceSubNative.lock").exists())

    def test_restore_rejects_tampering_and_unmanaged_paths(self):
        self.plugin.write_bytes(b"before")
        backup = install.install(self.runner, self.source)
        (backup / install.PLUGIN).write_bytes(b"changed")
        with self.assertRaises(ValueError):
            install.restore(self.runner, backup.name)
        (backup / "manifest.json").write_text('{"../other": null}', encoding="utf-8")
        with self.assertRaises(ValueError):
            install.restore(self.runner, backup.name)
        with self.assertRaises(ValueError):
            install.restore(self.runner, "../outside")
        self.assertEqual(self.plugin.read_bytes(), b"plugin")

    def test_incomplete_source_does_not_touch_installation(self):
        self.plugin.write_bytes(b"old")
        (self.source / install.CATALOG).write_bytes(b"VSNAT03\0")
        with self.assertRaises(ValueError):
            install.install(self.runner, self.source)
        self.assertEqual(self.plugin.read_bytes(), b"old")

    def test_unexpected_settings_directory_stops_installation(self):
        self.settings.mkdir(parents=True)
        with self.assertRaises(ValueError):
            install.install(self.runner, self.source)
        self.assertFalse(self.plugin.exists() or self.index.exists())

    def test_corrupt_receipt_does_not_authorize_reuse(self):
        install.install(self.runner, self.source)
        self.receipt.write_bytes(b"invalid")
        self.assertFalse(resources.can_reuse(self.plugins))
        self.receipt.write_text(json.dumps(resources.index_info(self.index)), encoding="utf-8")
        self.assertTrue(resources.can_reuse(self.plugins))
        with patch("tools.resources.VERSION", "renamed"):
            self.assertTrue(resources.can_reuse(self.plugins))
        with patch("tools.resources.PACKS", resources.PACKS[:-1]):
            self.assertFalse(resources.can_reuse(self.plugins))

    def test_game_and_runner_checks(self):
        for name in (b'"Vodka.exe"', b'"game_scarlett_master.exe"'):
            with patch("tools.install.subprocess.check_output", return_value=name), self.assertRaises(RuntimeError):
                install.check_runner(self.runner)
        with patch("tools.install.subprocess.check_output", return_value=b'"vodka-launcher.exe"'):
            install.check_runner(self.runner)
        with self.assertRaises(ValueError):
            install.check_runner(self.plugins)

    def test_setup_reuses_verified_index_without_audio_or_network(self):
        def build(archives, audio, output):
            self.assertEqual(archives, {"Music": "verified"})
            self.assertEqual(audio, self.audio)
            output.write_bytes((self.source / install.CATALOG).read_bytes())

        with patch("tools.setup.catalog.build", side_effect=build) as builder, \
                patch("tools.resources.acquire", return_value={"Music": "verified"}) as acquire, \
                patch("tools.resources.urlopen", side_effect=AssertionError("Unexpected network")):
            setup.update(self.runner, self.source, self.audio, None, None)
            self.assertTrue(resources.can_reuse(self.plugins))
            self.settings.write_bytes(b"custom")
            self.plugin.write_bytes(b"older")
            modified = self.index.stat().st_mtime_ns
            backup = setup.update(self.runner, self.source, None, None, None)
            self.assertEqual(self.settings.read_bytes(), b"custom")
            self.assertEqual(self.index.stat().st_mtime_ns, modified)
            self.assertEqual(self.plugin.read_bytes(), b"plugin")
            self.assertFalse((backup / install.CATALOG).exists())
            self.assertIsNone(setup.update(self.runner, self.source, None, None, None))
            builder.assert_called_once()
            acquire.assert_called_once()
            with patch("tools.resources.BUILDER", "next"):
                self.assertFalse(resources.can_reuse(self.plugins))
            self.index.write_bytes(b"damaged")
            self.assertFalse(resources.can_reuse(self.plugins))
            with self.assertRaises(ValueError):
                setup.update(self.runner, self.source, None, None, None)

    def test_legacy_index_without_receipt_and_repair_missing_settings(self):
        install.install(self.runner, self.source)
        self.settings.unlink()
        with patch("tools.resources.LEGACY_INDEX", resources.index_info(self.index)), \
                patch("tools.resources.acquire", side_effect=AssertionError("Unexpected download")):
            setup.update(self.runner, self.source, None, None, None)
            self.assertEqual(self.settings.read_bytes(), b"defaults")
            self.assertFalse(self.receipt.exists())

    def test_package_verification(self):
        checksums = {name: install.digest(self.source / name) for name in (install.PLUGIN, install.SETTINGS)}
        manifest = {"version": "1.2.3", "files": checksums}
        (self.source / "package.json").write_text(json.dumps(manifest), encoding="utf-8")
        self.assertEqual(setup.verify_package(self.source), "1.2.3")
        (self.source / install.PLUGIN).write_bytes(b"damaged")
        with self.assertRaises(ValueError):
            setup.verify_package(self.source)
