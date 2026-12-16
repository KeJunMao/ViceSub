import argparse
from contextlib import contextmanager
from datetime import datetime, timezone
from hashlib import file_digest
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile


DIST = Path(__file__).resolve().parents[1] / "dist"
CATALOG = "ViceSubNative/catalog.vsc"
SETTINGS = "ViceSubNative/settings.ini"
PLUGIN = "ViceSubNative.asi"
RECEIPT = "ViceSubNative/catalog.json"
FILES = (CATALOG, SETTINGS, PLUGIN)
MANAGED = (*FILES, RECEIPT)
BACKUPS = "ViceSubNative-backups"


def digest(path):
    with path.open("rb") as stream:
        return file_digest(stream, "sha256").hexdigest()


def target(root, name):
    path = root / name
    if (path.is_symlink() or path.is_junction() or not path.resolve().is_relative_to(root.resolve())
            or path.parent.is_symlink() or path.parent.is_junction()):
        raise ValueError(f"Unexpected target {path}")
    return path


def check_runner(runner):
    if not (runner / "vise_core.dll").is_file() or not target(runner, "plugins").is_dir():
        raise ValueError("请指定已安装 VISE 的启动器目录，里面应有 vise_core.dll 和 plugins。")
    check_game_closed()


def check_game_closed():
    tasklist = Path(os.environ["SystemRoot"]) / "System32/tasklist.exe"
    tasks = subprocess.check_output([tasklist, "/FO", "CSV", "/NH"]).lower()
    if any(name in tasks for name in (b'"vodka.exe"', b'"game_scarlett_master.exe"')):
        raise RuntimeError("请先退出游戏，再更改模组。")


@contextmanager
def exclusive_access(runner):
    lock = runner / ".ViceSubNative.lock"
    try:
        handle = os.open(lock, os.O_RDWR | os.O_CREAT | os.O_EXCL | os.O_TEMPORARY)
    except FileExistsError as error:
        raise RuntimeError("另一安装进程正在运行。") from error
    try:
        yield
    finally:
        os.close(handle)


def replace_set(runner, incoming):
    if not incoming or not set(incoming).issubset(MANAGED):
        raise ValueError("Invalid file list")
    with exclusive_access(runner):
        return apply_changes(runner, incoming)


def apply_changes(runner, incoming):
    plugins = runner / "plugins"
    backup = target(runner, BACKUPS) / datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%S%fZ")
    before = {}
    after = {}
    changes = []
    with tempfile.TemporaryDirectory(dir=runner) as workspace:
        stage = Path(workspace)
        for name, source in incoming.items():
            existing = target(plugins, name)
            previous = digest(existing) if existing.exists() else None
            expected = digest(source) if source is not None else None
            if previous == expected:
                continue
            before[name] = previous
            after[name] = expected
            (stage / name).parent.mkdir(exist_ok=True)
            if source is not None:
                shutil.copyfile(source, stage / name)
                if digest(stage / name) != expected:
                    raise OSError(f"Staging failed for {name}")
        if not before:
            return None
        backup.mkdir(parents=True)
        for name, previous in before.items():
            if previous is not None:
                saved = backup / name
                saved.parent.mkdir(exist_ok=True)
                shutil.copy2(plugins / name, saved)
                if digest(saved) != previous:
                    raise OSError(f"Backup failed for {name}")
        (backup / "manifest.json").write_text(json.dumps(before, indent=2), encoding="utf-8")
        try:
            for name, expected in after.items():
                path = target(plugins, name)
                path.parent.mkdir(exist_ok=True)
                if expected is not None:
                    (stage / name).replace(path)
                else:
                    path.unlink(missing_ok=True)
                changes.append(name)
                if (digest(path) if path.exists() else None) != expected:
                    raise OSError(f"Installation verification failed for {name}")
        except BaseException:
            for name in reversed(changes):
                path = target(plugins, name)
                if before[name]:
                    shutil.copy2(backup / name, stage / name)
                    (stage / name).replace(path)
                else:
                    path.unlink(missing_ok=True)
            raise
    return backup


def install(runner, source=DIST, *, catalog=None, receipt=None, reuse=False):
    incoming = {}
    if not reuse:
        index = catalog or target(source, CATALOG)
        with index.open("rb") as stream:
            if stream.read(8) != b"VSNAT03\0" or index.stat().st_size < 40:
                raise ValueError("Invalid catalog")
        incoming.update({CATALOG: index, RECEIPT: receipt})
    settings = target(runner / "plugins", SETTINGS)
    if settings.exists() and not settings.is_file():
        raise ValueError(f"Expected a configuration file at {settings}")
    if not settings.exists():
        incoming[SETTINGS] = target(source, SETTINGS)
    incoming[PLUGIN] = target(source, PLUGIN)
    return replace_set(runner, incoming)


def uninstall(runner):
    return replace_set(runner, {PLUGIN: None, CATALOG: None, RECEIPT: None})


def restore(runner, identifier):
    root = target(runner, BACKUPS)
    if not re.fullmatch(r"[0-9]{8}T[0-9]{12}Z", identifier):
        raise ValueError("Expected a backup ID")
    source = target(root, identifier)
    before = json.loads(target(source, "manifest.json").read_text(encoding="utf-8"))
    if not isinstance(before, dict) or not before or not set(before).issubset(MANAGED):
        raise ValueError("Invalid backup manifest")
    incoming = {}
    for name, expected in before.items():
        path = target(source, name)
        if (digest(path) if path.exists() else None) != expected:
            raise ValueError(f"Backup verification failed for {name}")
        incoming[name] = path if expected is not None else None
    return replace_set(runner, incoming)


def report(backup):
    if backup:
        print("Verified. Rollback ID", backup.name)
    else:
        print("文件已是目标状态，无需更改。")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("runner", type=Path)
    operation = parser.add_mutually_exclusive_group()
    operation.add_argument("--restore", metavar="BACKUP_ID")
    operation.add_argument("--uninstall", action="store_true")
    args = parser.parse_args()
    try:
        root = args.runner.resolve(strict=True)
        check_runner(root)
        if args.restore is not None:
            report(restore(root, args.restore))
        else:
            report(uninstall(root) if args.uninstall else install(root))
    except (OSError, RuntimeError, ValueError) as error:
        parser.error(str(error))
