from hashlib import sha256
import json
from pathlib import Path
import re
import subprocess
import tempfile

from tools import build, release


def run(executable, runner, action="--install", *args, success=True):
    result = subprocess.run([executable.resolve(), action, runner, *args], timeout=45,
                            capture_output=True, encoding="utf-8")
    if (result.returncode == 0) != success:
        raise RuntimeError(f"{executable.name} {action} exit {result.returncode}\n{result.stdout}\n{result.stderr}")
    return result.stdout if success else result.stderr


def rollback_id(output):
    match = re.search(r"Rollback ID (\d{8}T\d{12}Z)", output)
    if not match:
        raise AssertionError(output)
    return match[1]


def smoke(packages, code, subtitles):
    full = packages["Full"]
    program = packages["Program"]
    catalog = packages["Subtitles"]
    assert release.program_files(program) == code
    assert release.read_component(catalog, release.SUBTITLES) == subtitles
    assert release.read_component(full, release.PROGRAM + release.SUBTITLES) == code | subtitles
    assert program.stat().st_size < 1024 * 1024
    with tempfile.TemporaryDirectory() as workspace:
        runner = Path(workspace) / "中文 测试启动器"
        plugins = runner / "plugins"
        plugins.mkdir(parents=True)
        (runner / "vise_core.dll").touch()
        (runner / "vodka.exe").touch()
        backups = runner / "ViceSubNative-backups"
        plugin = plugins / build.PLUGIN
        index = plugins / release.INDEX
        settings = plugins / build.SETTINGS
        receipt = plugins / release.CATALOG_INFO
        program_info = plugins / release.PROGRAM_INFO
        for installer in (program, catalog):
            assert "完整包" in run(installer, runner, success=False)
        assert not list(plugins.iterdir()) and not backups.exists()
        first = rollback_id(run(full, runner / "vodka.exe"))
        for name, data in (code | subtitles).items():
            assert (plugins / name).read_bytes() == data
        settings.write_bytes(b"custom")
        assert "无需更改" in run(full, runner)
        assert list(backups.iterdir()) == [backups / first]
        assert build.VERSION in run(full, runner, "--status")

        plugin.write_bytes(b"previous")
        program_info.unlink()
        if sha256(subtitles[release.INDEX]).hexdigest() == "714f0e9ffd5e481d4c857da8d57aa3c59eb6028522b72d55f84fd6cf30c33183":
            receipt.unlink()
        modified = index.stat().st_mtime_ns
        upgrade = rollback_id(run(program, runner))
        assert index.stat().st_mtime_ns == modified and not (backups / upgrade / release.INDEX).exists()
        assert plugin.read_bytes() == code[build.PLUGIN] and settings.read_bytes() == b"custom"
        assert "无需更改" in run(program, runner)
        run(program, runner, "--restore", upgrade)
        assert plugin.read_bytes() == b"previous" and not program_info.exists()
        run(program, runner)

        older = b"VSNAT03\0" + bytes(64)
        index.write_bytes(older)
        original = json.loads(subtitles[release.CATALOG_INFO])
        receipt.write_text(json.dumps({**original, "version": "2025.1.1.1", "sha256": sha256(older).hexdigest()}))
        modified = plugin.stat().st_mtime_ns
        update = rollback_id(run(catalog, runner))
        assert plugin.stat().st_mtime_ns == modified and not (backups / update / build.PLUGIN).exists()
        assert index.read_bytes() == subtitles[release.INDEX] and settings.read_bytes() == b"custom"
        assert "无需更改" in run(catalog, runner)
        run(catalog, runner, "--restore", update)
        assert index.read_bytes() == older
        index.write_bytes(b"corrupted")
        assert "字幕" in run(program, runner, success=False)
        run(catalog, runner)
        assert index.read_bytes() == subtitles[release.INDEX]
        other = plugins / "other.asi"
        other.touch()
        uninstall = rollback_id(run(program, runner, "--uninstall"))
        assert not any((plugins / name).exists() for name in (build.PLUGIN, release.INDEX, release.CATALOG_INFO,
                                                               release.PROGRAM_INFO))
        assert settings.read_bytes() == b"custom" and other.is_file()
        run(full, runner, "--restore", uninstall)
        assert index.read_bytes() == subtitles[release.INDEX] and plugin.read_bytes() == code[build.PLUGIN]
        assert settings.read_bytes() == b"custom" and other.is_file()
        assert not list(runner.glob(".ViceSubNative*"))
    print("Verified all three offline installers, component isolation, repairs, rollback and uninstall")
