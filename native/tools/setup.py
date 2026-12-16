import argparse
from http.client import HTTPException
import json
from pathlib import Path
import sqlite3
import struct
import tempfile
from zipfile import BadZipFile

from . import catalog, install, resources


def verify_package(source):
    manifest = json.loads((source / "package.json").read_text(encoding="utf-8"))
    expected = {name: install.digest(install.target(source, name)) for name in (install.PLUGIN, install.SETTINGS)}
    if not isinstance(manifest, dict) or manifest.get("files") != expected:
        raise ValueError("模组文件校验失败，请重新解压完整的 Windows 安装包。")
    return manifest["version"]


def prompt_path(prompt):
    value = input(prompt).strip().strip('"')
    if not value:
        raise ValueError("未选择路径。")
    return Path(value)


def confirm(prompt):
    return input(f"{prompt} [y/N] ").strip().lower() == "y"


def update(runner, source, audio, folder, approve, *, interactive=False, rebuild=False):
    plugins = runner / "plugins"
    if not rebuild and resources.can_reuse(plugins):
        print("字幕库已校验，跳过下载和建库。")
        install.check_game_closed()
        return install.install(runner, source, reuse=True)

    print(f"需要在本机生成字幕库，使用 LocalizationPlus {resources.VERSION}。")
    if audio is None and interactive:
        audio = prompt_path("请拖入游戏目录或 audio.rpf，按回车确认 > ")
    if audio is None:
        raise ValueError("首次安装或重建需要 --audio 指定游戏的 audio.rpf。")
    if audio.is_dir():
        audio = audio / "audio.rpf"
    if not audio.is_file():
        raise FileNotFoundError(f"找不到 {audio}")
    if folder is None and interactive:
        value = input("可拖入 GameSub 或字幕 ZIP 所在文件夹，直接回车自动查找桌面版和缓存 > ").strip().strip('"')
        folder = Path(value) if value else None
    sources = resources.acquire(folder, approve)
    with tempfile.TemporaryDirectory() as workspace:
        index = Path(workspace) / "catalog.vsc"
        receipt = index.with_suffix(".json")
        print("正在建库，请勿关闭窗口。", flush=True)
        catalog.build(sources, audio, index)
        receipt.write_text(json.dumps(resources.index_info(index), indent=2), encoding="utf-8")
        install.check_game_closed()
        return install.install(runner, source, catalog=index, receipt=receipt)


def main():
    parser = argparse.ArgumentParser(description="ViceSub Native 安装及维护")
    parser.add_argument("runner", nargs="?", type=Path, help="已安装 VISE 的启动器目录")
    parser.add_argument("--audio", type=Path, help="游戏目录或 audio.rpf 文件")
    parser.add_argument("--resources", type=Path, help="桌面版 GameSub、其上级目录或 LocalizationPlus ZIP 所在目录")
    network = parser.add_mutually_exclusive_group()
    network.add_argument("--download", action="store_true", help="允许从上游下载缺失或损坏的分包")
    network.add_argument("--offline", action="store_true", help="仅使用已有索引、分包和缓存")
    operation = parser.add_mutually_exclusive_group()
    operation.add_argument("--restore", metavar="ID", help="撤销对应编号的操作")
    operation.add_argument("--uninstall", action="store_true", help="卸载插件和索引，保留设置")
    operation.add_argument("--rebuild", action="store_true", help="强制重新建库，仍复用已校验的 ZIP")
    args = parser.parse_args()
    interactive = args.runner is None
    try:
        print("ViceSub Native   |   GTA VI 1.0.2.1   |   VISE 0.5.2")
        runner = args.runner or prompt_path("请拖入启动器目录，按回车确认 > ")
        if runner.is_file() and runner.name.lower() == "vodka.exe":
            runner = runner.parent
        runner = runner.resolve(strict=True)
        install.check_runner(runner)
        installed = install.target(runner / "plugins", install.PLUGIN).is_file()
        action = "升级或修复" if installed else "首次安装"
        if interactive and args.restore is None and not (args.uninstall or args.rebuild):
            choice = input(f"1 {action}（默认）   2 回滚   3 卸载   0 退出 > ").strip()
            if choice == "2":
                args.restore = input("请输入要撤销的 Rollback ID > ").strip()
                if not args.restore:
                    raise ValueError("未填写回滚编号。")
            elif choice == "3":
                args.uninstall = True
            elif choice not in ("", "1"):
                return
        print(f"启动器  {runner}")
        if args.restore is not None:
            if interactive and not confirm("将恢复该操作修改的文件，可能覆盖后续更改。继续吗？"):
                return
            backup = install.restore(runner, args.restore)
        elif args.uninstall:
            if interactive and not confirm("将卸载模组并保留设置和缓存。继续吗？"):
                return
            backup = install.uninstall(runner)
        else:
            version = verify_package(install.DIST)
            print(f"{action} ViceSub Native {version}，保留现有设置。")

            def approve():
                return args.download or (interactive and not args.offline and confirm(
                    "确认有权使用这些字幕，并从 LocalizationPlus 的 GitHub 发布页下载上述分包吗？"))

            backup = update(runner, install.DIST, args.audio, args.resources, approve,
                            interactive=interactive, rebuild=args.rebuild)
            print("安装成功。进入游戏后按 Ctrl+Alt+E 打开字幕编辑器。")
        install.report(backup)
    except (EOFError, KeyboardInterrupt):
        parser.exit(1, "\n已取消。\n")
    except (OSError, RuntimeError, ValueError, KeyError, HTTPException, BadZipFile,
            sqlite3.Error, struct.error) as error:
        parser.exit(1, f"操作失败，{error}\n请参阅 docs/install.md 排查。\n")


if __name__ == "__main__":
    main()
