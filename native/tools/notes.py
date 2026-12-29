import os

from . import build, release


def render(project, tag, changes, metadata, program_version):
    subtitle_version = metadata["version"]
    program_tag = f"native-v{program_version}"
    subtitle_tag = metadata["release"]
    if tag == program_tag == subtitle_tag:
        tip = "本次同时提供程序和字幕。已装 0.3.1 标准字幕库的用户只需更新程序。" if (
            subtitle_version == "2026.12.7.1") else "本次程序和字幕均有更新。两项都需要时下载完整包即可。"
    elif tag == program_tag:
        tip = "**本次只更新程序。** 已有可用字幕库时只需下载程序包。"
    elif tag == subtitle_tag:
        tip = "**本次只更新字幕。** 已有兼容程序时只需下载字幕包。"
    else:
        raise ValueError("Release tag does not own either component")
    base = f"{project}/releases/download"
    rows = []
    for label, kind, source, version in (
        ("首次安装或两项一起升级", "Full", tag, f"{program_version}-{subtitle_version}"),
        ("仅更新程序", "Program", program_tag, program_version),
        ("仅更新字幕", "Subtitles", subtitle_tag, subtitle_version),
    ):
        url = f"{base}/{source}"
        name = f"ViceSubNative-{kind}-{version}.exe"
        rows.append(f"| {label} | [{name}]({url}/{name}) | [SHA-256]({url}/SHA256SUMS.txt) |")
    return f"""程序 **{program_version}** · 字幕 **{subtitle_version}** · GTA VI 1.0.2.1 离线单机 · VISE 1.2.1

{tip}

| 你的情况 | 只下载一个 EXE | 校验 |
| --- | --- | --- |
{chr(10).join(rows)}

退出游戏，双击安装器，选择含 `vise_core.dll` 的启动器目录。全程离线，保留已有设置。进入游戏按 **Ctrl + Alt + E** 编辑字幕。

**手动安装（Windows x64）** · [ViceSubNative.asi]({base}/{tag}/ViceSubNative.asi) · [catalog.vsc]({base}/{tag}/catalog.vsc) · [SHA-256]({base}/{tag}/SHA256SUMS.txt)

将插件放入 `plugins/`，字幕放入 `plugins/ViceSubNative/`。Linux 用户请先阅读 [PengVIn 兼容性说明]({project}/blob/{tag}/native/docs/install.md#手动安装)。

[安装与回滚]({project}/blob/{tag}/native/docs/install.md) · [桌面版]({project}/releases/latest)

{changes.strip()}
""".rstrip() + "\n"


if __name__ == "__main__":
    root = f"{os.environ['GITHUB_SERVER_URL']}/{os.environ['GITHUB_REPOSITORY']}"
    ref = os.environ["GITHUB_REF_NAME"]
    incoming = build.ROOT / "notes.md"
    changes = incoming.read_text(encoding="utf-8") if ref == release.PROGRAM_TAG and incoming.exists() else ""
    content = render(root, ref, changes, release.METADATA, build.VERSION)
    output = build.DIST / "publish"
    for file in output.glob("*.exe"):
        if f"/{ref}/{file.name})" not in content:
            raise ValueError(f"Missing installer link for {file.name}")
    (output / "notes.md").write_text(content, encoding="utf-8", newline="\n")
