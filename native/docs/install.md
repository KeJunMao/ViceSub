# 安装 ViceSub Native

适用环境为 Windows 11 x64、GTA VI `1.0.2.1` 离线单机和 VISE `0.5.2`。安装、升级、回滚和卸载前请退出游戏。

| 你的情况 | 从这里开始 |
| --- | --- |
| 第一次使用，尚未安装 VISE | [安装 VISE](#安装-vise) |
| 已有 VISE，想安装游戏内字幕 | [首次安装](#首次安装) |
| 已经装过 ViceSub Native | [升级](#升级) |
| 想在另一台电脑准备字幕或全程离线安装 | [离线准备字幕](#离线准备字幕) |
| 想恢复上个版本或移除模组 | [回滚与卸载](#回滚与卸载) |
| 下载的是 GitHub 的 Source code | [从源码安装](#从源码安装) |

## 安装 VISE

1. 打开 [VISE 0.5.2 发布页](https://github.com/letilav0/VISE/releases/tag/v0.5.2)，下载 `VISE-Runner-Bundle-0.5.2-windows-x64.zip`。
2. 将 ZIP 完整解压到临时目录，双击 `Install-VISE.cmd`，输入 `1` 选择 **Install / Update VISE**。
3. 选择平时启动游戏的目录。若列表中没有，输入 `B` 浏览并选择含有 `vodka.exe` 的文件夹。
4. 确认该目录下能看到 `vise_core.dll`、`profiles` 和 `plugins`。如果以前装过占用相同音频接口的调试插件，先将它们移出 `plugins`。

以下把含 `vodka.exe` 的目录称为**启动器目录**，含 `audio.rpf` 的目录称为**游戏目录**。两者可以位于不同的磁盘。

## 首次安装

1. 从[原生版主页](https://github.com/KeJunMao/ViceSub/tree/main/native)下载 `ViceSubNative-版本号-windows-x64.zip`。仓库的 **Latest** 用于桌面版自动更新。可从[原生版发布记录](https://github.com/KeJunMao/ViceSub/releases?q=native-v)获取同名 `.sha256` 文件，依照[校验安装包](#校验安装包)检查。
2. 将 ZIP **完整解压到一个新文件夹**，保留 `Install.cmd` 和 `runtime` 的相对位置。双击 `Install.cmd`。安装包自带运行环境，无需安装 Python、uv 或编译器。
3. 将启动器目录拖入窗口，按回车。输入 `1` 或直接回车。若终端不支持拖放，也可以粘贴完整路径。
4. 按提示拖入游戏目录或 `audio.rpf`，按回车。安装器只读访问该文件，无需复制。
5. 直接回车，自动查找桌面版资源和缓存。也可以拖入 `GameSub`、其上级目录或原始字幕 ZIP 所在文件夹。安装器列出缺少的文件和大小。确认有权使用这些字幕且愿意下载时输入 `y`，从 LocalizationPlus 的 GitHub 发布页补齐。
6. 等待建库和安装完成，记下 `Rollback ID`。看到安装成功的提示后可关闭窗口，进入游戏[验证字幕](#启动游戏验证)。

安装包不含字幕库。使用 `2026.12.7` 资源时，全新安装按需下载约 363 MB。已有同版完整桌面库时，通常仅需补约 90 MB 的警员语音元数据。已有四个原始 ZIP 可完全离线安装。桌面版文件只读，布局设置各自保存。使用原生版时请退出桌面版，避免字幕重复。

缓存位于 `%LOCALAPPDATA%\ViceSubNative\resources`，建库还需在 Windows 临时目录所在磁盘预留约 2.4 GB。中途下载失败后可重新运行。若网络不支持分段下载，可按[离线准备字幕](#离线准备字幕)导入完整的 Police ZIP。

安装完成后的主要文件如下。不要把整个安装包复制到 `plugins`。

```text
vodka-win64\
├── vodka.exe
├── vise_core.dll
├── ViceSubNative-backups\
└── plugins\
    ├── ViceSubNative.asi
    └── ViceSubNative\
        ├── catalog.vsc
        ├── catalog.json
        └── settings.ini
```

`catalog.vsc` 是本机生成的字幕索引，`catalog.json` 记录生成规则、分包内容对应的版本标识和索引校验值。旧安装可能没有这份记录。`settings.ini` 保存你的布局和语言偏好。

## 升级

退出游戏，下载并解压新版 Windows ZIP，双击新版 `Install.cmd`，选择原来的启动器目录，输入 `1`。**保留原模组目录和缓存，直接升级即可。**

| 本地状态 | 安装器的处理 |
| --- | --- |
| 字幕索引相同且校验通过 | 不访问网络，不读取游戏音频，也不重建索引。仅更新有变化的模组文件。 |
| 旧版缺少 `catalog.json` | 可以识别已验证的 `0.3.1` 标准索引。其他无法确认的索引需要重新生成一次。 |
| 分包内容或建库规则变化，或索引损坏 | 提示选择游戏目录。优先复用本地 ZIP 和缓存，哪一包缺失或校验失败才会询问下载哪一包。 |
| 分包文件改了版本号，内容没变 | 按类别、大小和 SHA-256 识别旧文件，校验相同即可复用。 |
| 重复安装相同文件 | 跳过写入，不新增备份。 |

升级保留已有 `settings.ini`，缺失时才补默认配置。可以删除解压后的安装包。保留下载缓存有助于之后离线重建。自行提供的 ZIP 会在原地读取，建议保留原文件夹。

## 离线准备字幕

从 [LocalizationPlus 数据库 2026.12.7 发布页](https://github.com/liusihang/Veyra-LocalizationPlus/releases/tag/localizationplus-db-2026.12.7) 准备以下四个 ZIP，放在同一个文件夹中，保持压缩和原文件名。手动准备其中一部分也可以。

```text
LocalizationPlus-Database-Music-2026.12.7.zip
LocalizationPlus-Database-NPC-2026.12.7.zip
LocalizationPlus-Database-Police-2026.12.7.zip
LocalizationPlus-Database-Radio-2026.12.7.zip
```

在解压后的安装包目录中打开 PowerShell。把以下示例路径改成实际位置。`--offline` 禁止下载，缺包时会列出文件名并停止。

```powershell
$runner = 'D:\Games\vodka-win64'
$audio = 'D:\Games\GTA VI\audio.rpf'
$resources = 'D:\Subtitles'
.\Install.cmd "$runner" --offline --audio "$audio" --resources "$resources"
```

仅更新模组时可执行 `.\Install.cmd "$runner" --offline`。在命令行指定启动器目录后默认禁止下载，显式加 `--download` 才允许补包。需要强制重建索引时加 `--rebuild` 并提供 `--audio`，已有分包仍会复用。

## 校验安装包

将 ZIP 和 `.zip.sha256` 放在同一目录，在该目录打开 PowerShell。将文件名中的版本号替换为实际值，输出 `True` 后再解压。如不一致，请停止安装并重新获取文件。

```powershell
$zip = 'ViceSubNative-0.3.1-windows-x64.zip'
$expected = ((Get-Content -LiteralPath "$zip.sha256" -Raw) -split '\s+')[0]
(Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash -eq $expected
```

## 启动游戏验证

1. 进入可控制角色的场景，关闭暂停菜单，让游戏保持前台。
2. 按 **Ctrl + Alt + E** 打开编辑器，周围无人说话时也会显示合成示例。拖动文字定位，拖动选框四角缩放。
3. 按 **Enter** 保存或 **Esc** 取消。靠近说话的路人或上车打开电台试听。更多选项见[字幕与布局设置](usage.md)。

![游戏内编辑器的离线示意图](editor.png)

也可在启动器目录的 `vise.log` 中搜索 `[ViceSubNative] ready version=`，核对实际加载版本。下次启动可能覆盖日志，反馈时只截取相关、已脱敏的几行。

## 回滚与卸载

- **回滚**时运行 `Install.cmd`，选原启动器目录，输入 `2`，填入要撤销的 `Rollback ID`。备份位于 `ViceSubNative-backups\编号`。每个编号只撤销该次改动，连续回退请从最新一次开始。撤销首次安装可能移除后续修改过的设置，请先另存 `settings.ini`。
- **卸载**时选择 `3`。移除插件、索引和索引记录，保留个人设置、备份、VISE 和其他插件。若要彻底清理，再自行移走 `settings.ini`、专用的下载缓存及不再需要的备份。
- **临时停用**时只需将 `ViceSubNative.asi` 移出 `plugins`。移回即可启用。

## 从源码安装

在 Windows x64 安装 [uv](https://docs.astral.sh/uv/getting-started/installation/)，从包含 `pyproject.toml` 的源码根目录运行以下命令。首次构建需要联网准备 Python 和锁定的 Zig 编译器。第二条命令启动与发行包相同的安装向导。

```powershell
uv run --frozen python tools/build.py --test
uv run --frozen python -m tools.setup
```

## 常见问题

| 情况 | 处理方法 |
| --- | --- |
| 缺少 `Install.cmd` 或找不到 `runtime` | 确认下载了 Windows ZIP，已完整解压，并从解压后的根目录运行。 |
| 找不到启动器或 VISE | 选含 `vise_core.dll` 和 `plugins` 的目录，确认 VISE 装在本次运行的启动器中。 |
| 无法下载或哈希校验失败 | 从上游发布页重新获取列出的 ZIP，按[离线准备字幕](#离线准备字幕)指定目录。无需清空其他分包。 |
| 提示音频包或录音不匹配 | 核对游戏版本和 `audio.rpf` 路径，检查是否使用受支持的字幕分包。 |
| 生成不了 `vise.log` 或没有模组记录 | 检查 VISE 和插件位置，确认目录没有多套一层 `plugins`，然后重启游戏。 |
| `Cannot open plugins/ViceSubNative/catalog.vsc` | 检查索引是否缺失，重新运行安装器修复。必要时按离线命令加 `--rebuild`。 |
| `VISE canvas bridge unavailable` 或 `Registration failed` | 核对游戏与 VISE 版本、`vise.ini` 中的 `enable_overlay`，移开冲突的调试插件。 |
| 编辑器可用但没有字幕 | 检查 `Enabled=1`、各频道开关和可见度。路人默认限 12 米，关台会清空节目和歌词。 |
| 缺少说话人名称 | 在游戏设置中开启说话人显示，等游戏写入存档后再等几秒。 |
