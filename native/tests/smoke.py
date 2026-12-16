import json
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
from zipfile import ZipFile

from tools import build, install, resources


def run(script, runner, *args, success=True):
    result = subprocess.run([str(script), str(runner), *args], cwd=runner, timeout=45,
                            capture_output=True, encoding="utf-8")
    if (result.returncode == 0) != success:
        raise RuntimeError(f"Installer exit {result.returncode}\n{result.stdout}\n{result.stderr}")
    return result.stdout


def smoke(path):
    with tempfile.TemporaryDirectory() as workspace, ZipFile(path) as archive:
        root = Path(workspace) / "安装 测试"
        runner = root / "模拟 启动器"
        plugins = runner / "plugins"
        plugins.mkdir(parents=True)
        (runner / "vise_core.dll").touch()
        for item in archive.infolist():
            if item.filename.endswith((".rpf", ".sqlite", ".log", ".vsc", ".zst", ".pdb", ".part")):
                raise ValueError(f"Unexpected release file: {item.filename}")
        archive.extractall(root)
        script = root / path.stem / "Install.cmd"
        run(script, runner, "--offline", success=False)
        assert not list(plugins.iterdir())
        index = plugins / install.CATALOG
        index.parent.mkdir()
        shutil.copyfile(build.BUILD / "plugins" / install.CATALOG, index)
        (plugins / install.RECEIPT).write_text(json.dumps(resources.index_info(index)), encoding="utf-8")
        plugin = plugins / install.PLUGIN
        plugin.write_bytes(b"previous")
        settings = plugins / install.SETTINGS
        settings.write_bytes(b"custom")
        output = run(script, runner, "--offline")
        assert install.digest(plugin) == install.digest(build.DIST / install.PLUGIN)
        assert settings.read_bytes() == b"custom"
        assert "Rollback ID" not in run(script, runner, "--offline")
        identifier = re.search(r"Rollback ID (\w+)", output)
        assert identifier
        run(script, runner, "--restore", identifier[1])
        assert plugin.read_bytes() == b"previous"
        run(script, runner, "--uninstall")
        assert not plugin.exists() and not index.exists() and settings.read_bytes() == b"custom"
    print("Packaged installer passed offline upgrade, repeat, rollback and uninstall")


if __name__ == "__main__":
    smoke(Path(sys.argv[1]))
