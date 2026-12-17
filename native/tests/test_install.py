import ctypes
from hashlib import sha256
import json
from pathlib import Path
import subprocess
import tempfile
import unittest

from tests.smoke import rollback_id, run
from tools import build, release


class InstallTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        workspace = tempfile.TemporaryDirectory()
        cls.addClassCleanup(workspace.cleanup)
        root = Path(workspace.name)
        build.BUILD.mkdir(exist_ok=True)
        stub = release.compile_installer()
        plugin = b"MZtest"
        defaults = b"defaults"
        data = b"VSNAT03\0" + bytes(48)
        info = dict(game="1.0.2.1", format="VSNAT03")
        cls.code = {
            build.PLUGIN: plugin, build.SETTINGS: defaults,
            release.PROGRAM_INFO: json.dumps(dict(info, version=build.VERSION, sha256=sha256(plugin).hexdigest(),
                                                  settings=sha256(defaults).hexdigest())).encode(),
        }
        cls.subtitles = {
            release.INDEX: data,
            release.CATALOG_INFO: json.dumps(dict(info, version="2026.1.1.1", sha256=sha256(data).hexdigest())).encode(),
        }
        cls.packages = release.package(stub, root, cls.code, cls.subtitles)
        cls.full = cls.packages["Full"]
        invalid = root / "invalid"
        invalid.mkdir()
        cls.damaged = release.package(stub, invalid, {**cls.code, build.PLUGIN: b"damaged"}, cls.subtitles)["Full"]

    def setUp(self):
        workspace = tempfile.TemporaryDirectory()
        self.addCleanup(workspace.cleanup)
        self.runner = Path(workspace.name) / "模拟 启动器"
        self.plugins = self.runner / "plugins"
        self.plugins.mkdir(parents=True)
        (self.runner / "vise_core.dll").touch()
        self.backups = self.runner / "ViceSubNative-backups"
        self.plugin = self.plugins / build.PLUGIN
        self.index = self.plugins / release.INDEX
        self.settings = self.plugins / build.SETTINGS

    def test_invalid_runner_and_existing_lock(self):
        self.assertIn("VISE", run(self.full, self.plugins, success=False))
        lock = self.runner / ".ViceSubNative.lock"
        handle = ctypes.windll.kernel32.CreateFileW(str(lock), 0x40000000, 0, None, 2, 0x80, None)
        self.assertNotEqual(handle, ctypes.c_void_p(-1).value)
        try:
            run(self.full, self.runner, success=False)
            self.assertTrue(lock.exists())
            self.assertFalse(list(self.plugins.iterdir()))
        finally:
            ctypes.windll.kernel32.CloseHandle(handle)
        self.assertTrue(lock.exists())
        run(self.full, self.runner)
        self.assertFalse(lock.exists())
        self.assertTrue(self.plugin.exists())

    def test_corrupted_package_does_not_modify_files(self):
        self.assertIn("校验失败", run(self.damaged, self.runner, success=False))
        self.assertFalse(self.backups.exists())
        self.assertFalse(list(self.plugins.iterdir()))

    def test_status_explains_companion_and_upgrade_without_writing(self):
        self.assertIn("完整包", run(self.packages["Program"], self.runner, "--status"))
        self.assertIn("将安装程序和字幕", run(self.full, self.runner, "--status"))
        self.assertFalse(self.backups.exists() or list(self.plugins.iterdir()))
        self.plugin.write_bytes(b"MZ[ViceSubNative] ready version=0.3.1 banks=10")
        run(self.packages["Subtitles"], self.runner)
        self.assertIn("只更新程序", run(self.full, self.runner, "--status"))
        run(self.packages["Program"], self.runner)
        self.assertIn("无需升级", run(self.full, self.runner, "--status"))
        self.index.unlink()
        self.assertIn("只更新字幕", run(self.full, self.runner, "--status"))

    def test_failed_replacement_rolls_back_earlier_writes(self):
        self.index.parent.mkdir(parents=True, exist_ok=True)
        self.index.write_bytes(b"VSNAT03\0" + bytes(40) + b"oldindex")
        self.plugin.write_bytes(b"old")
        with self.plugin.open("rb"):
            run(self.full, self.runner, success=False)
        self.assertEqual(self.plugin.read_bytes(), b"old")
        self.assertEqual(self.index.read_bytes(), b"VSNAT03\0" + bytes(40) + b"oldindex")
        self.assertFalse(self.settings.exists())
        self.assertFalse(list(self.runner.glob(".ViceSubNative*")))
        run(self.full, self.runner)
        self.assertEqual(self.index.read_bytes(), self.subtitles[release.INDEX])

    def test_backup_tampering_and_path_traversal(self):
        self.plugin.write_bytes(b"old")
        identifier = rollback_id(run(self.full, self.runner))
        backup = self.backups / identifier
        (backup / build.PLUGIN).write_bytes(b"changed")
        self.assertIn("校验", run(self.full, self.runner, "--restore", identifier, success=False))
        (backup / "manifest.json").write_text('{"../vise_core.dll":null}')
        run(self.full, self.runner, "--restore", identifier, success=False)
        run(self.full, self.runner, "--restore", "../outside", success=False)
        self.assertEqual(self.plugin.read_bytes(), self.code[build.PLUGIN])
        self.assertTrue((self.runner / "vise_core.dll").exists())

    def test_legacy_manifest_and_existing_preferences(self):
        self.plugin.write_bytes(b"MZ[ViceSubNative] ready version=0.3.1 banks=10")
        run(self.packages["Subtitles"], self.runner)
        self.assertFalse(self.settings.exists())
        run(self.packages["Program"], self.runner)
        self.settings.write_bytes(b"personal")
        identifier = "20261201T010203000000Z"
        backup = self.backups / identifier
        backup.mkdir()
        (backup / build.PLUGIN).write_bytes(b"previous")
        manifest = {build.PLUGIN: sha256(b"previous").hexdigest(), build.SETTINGS: None}
        (backup / "manifest.json").write_text(json.dumps(manifest))
        run(self.full, self.runner, "--restore", identifier)
        self.assertEqual(self.plugin.read_bytes(), b"previous")
        self.assertEqual(self.settings.read_bytes(), b"personal")

    def test_downgrade_skipped_and_missing_settings_repaired(self):
        run(self.full, self.runner)
        self.settings.unlink()
        run(self.packages["Program"], self.runner)
        self.assertEqual(self.settings.read_bytes(), self.code[build.SETTINGS])
        for name, version in ((release.PROGRAM_INFO, "99.0.0"), (release.CATALOG_INFO, "2099.1.1.1")):
            receipt = self.plugins / name
            values = json.loads(receipt.read_text())
            receipt.write_text(json.dumps({**values, "version": version}))
        self.assertIn("无需更改", run(self.full, self.runner))
        status = run(self.full, self.runner, "--status")
        self.assertIn("99.0.0", status)
        self.assertIn("2099.1.1.1", status)

    def test_unexpected_configuration_directory(self):
        self.settings.mkdir(parents=True)
        run(self.full, self.runner, success=False)
        self.assertFalse(self.plugin.exists() or self.index.exists())

    def test_rejects_junction(self):
        outside = self.runner / "other"
        outside.mkdir()
        subprocess.run(["cmd.exe", "/d", "/c", "mklink", "/J", self.index.parent, outside],
                       check=True, capture_output=True)
        run(self.full, self.runner, success=False)
        self.assertFalse(list(outside.iterdir()))
