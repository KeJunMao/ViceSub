# 安装 ViceSub Native

适用于 Windows 11 x64、GTA VI `1.0.2.1` 离线单机和 VISE `1.3.0`。以下步骤适用于 `0.3.2` 起的单文件安装器。下载的是 `0.3.1` ZIP 时请看[对应版本的安装说明](https://github.com/KeJunMao/ViceSub/blob/native-v0.3.1/native/docs/install.md)。

**[打开原生版发布页](https://github.com/KeJunMao/ViceSub/releases?q=Native)**，查看最近一条发布说明。每次只需下载表中一个 EXE。GitHub 的 **Latest** 留给桌面版，**Source code** 供开发者使用。

| 你的情况 | 下载 | 大小参考 |
| --- | --- | --- |
| 首次安装、从桌面版切换、两项一起更新或安装状态不明 | **Full** 完整包 | 57.5 MiB |
| 已有字幕，只更新程序 | **Program** 程序包 | 115 KiB |
| 已有兼容程序，只更新字幕 | **Subtitles** 字幕包 | 57.4 MiB |

程序和字幕分别编号。完整包文件名先写程序版本，再写字幕版本。若本次只更新一项，发布说明中另一项的链接会指向原来发布它的版本。大小以实际附件为准。

## 手动安装

提供独立附件的版本可跳过 EXE。退出游戏，备份现有文件，下载同一发布页的以下两个文件，按 `SHA256SUMS.txt` 校验后放到 VISE 所在目录。缺少的目录请自行创建。

| 附件 | 相对路径 |
| --- | --- |
| 插件 | `plugins/ViceSubNative.asi` |
| 字幕 | `plugins/ViceSubNative/catalog.vsc` |

保留已有的 `plugins/ViceSubNative/settings.ini`。首次使用可用默认设置，按 **Ctrl+Alt+E** 调整并保存。手动替换没有安装器的自动回滚记录。

**Linux / PengVIn**：使用 Proton/Wine 的 `run.sh` 时，可按 [VISE 上游说明](https://github.com/letilav0/VISE/tree/v1.3.0#linux-pengvin--xmem--linux-vesper) 安装 Windows x64 Runner Bundle，确保 Wine 环境有中文字体，再按上表放置文件。此路径尚未实测。原生 Linux ELF 宿主无法直接加载这个 Windows 插件。

## 安装 VISE

已安装 VISE `1.3.0` 且启动器目录中已有 `vise_core.dll` 和 `plugins` 时可跳过本节。升级 VISE 前请退出游戏并备份现有配置和插件。单独升级 VISE 无需重新下载字幕。

1. 在 [VISE 1.3.0 发布页](https://github.com/letilav0/VISE/releases/tag/v1.3.0) 下载 `VISE-Runner-Bundle-1.3.0-windows-x64.zip`。
2. 完整解压，双击 `Install-VISE.cmd`，输入 `1` 选择 **Install / Update VISE**。
3. 选择日常启动游戏的目录。列表里没有时输入 `B`，选择含有 `vodka.exe` 的文件夹。
4. 确认目录下出现 `vise_core.dll`、`profiles` 和 `plugins`。若曾安装占用相同音频接口的调试插件，请先将它们移出 `plugins`。

## 首次安装

1. 退出游戏、启动器和正在运行的 ViceSub 桌面版。双击 **Full** 完整包，无需解压或安装 Python。
2. 点击「浏览」选择启动器目录，或将文件夹、`vodka.exe` 拖进窗口。启动器可以和游戏本体分开存放。
3. 核对目录后点击「安装或升级」。系统会校验文件、备份改动并安装。成功后记下 `Rollback ID`。
4. 启动游戏，按 **Ctrl + Alt + E** 打开字幕编辑器。按 **Enter** 保存，按 **Esc** 取消。靠近交谈的路人或上车打开电台验证字幕，其他选项见[字幕与布局设置](usage.md)。

![游戏内编辑器的离线示意图](editor.png)

安装器不联网，不扫描桌面版数据库，也不要求选择 `audio.rpf`。安装成功后可移走 EXE。下次运行任一新版安装器时，窗口会尝试填入上次操作的目录，路径保存在 `%LOCALAPPDATA%\ViceSubNative\runner.txt`。换过启动器请重新选择。

## 升级

退出游戏，保留原来的 `plugins` 目录。双击对应的更新包，核对窗口中的已装版本和目标版本，再点「更新程序」或「更新字幕」。

- **从 0.3.1 升级**时，已有标准 `catalog.vsc` 就能用程序包直接升级，即使缺少 `catalog.json` 也能通过内容校验识别。字幕未变时无需下载字幕包。
- **程序包**保留字幕及其记录。已有 `settings.ini` 原样保留，缺失时补默认设置。
- **字幕包**只更新 `catalog.vsc` 和 `catalog.json`，不改动程序或个人设置。
- **完整包**分别检查程序和字幕。已识别的较新组件会保留，相同文件跳过写入。没有文件变化时不新增备份。
- **提示缺少另一组件**时，首次安装选完整包。已安装但文件损坏时可用对应组件包修复。两项都损坏时用完整包。

安装后的主要文件如下，旧版升级后可能没有字幕版本记录。

```text
vodka-win64\
├── vodka.exe
├── vise_core.dll
├── ViceSubNative-backups\
└── plugins\
    ├── ViceSubNative.asi
    └── ViceSubNative\
        ├── program.json
        ├── catalog.vsc
        ├── catalog.json
        └── settings.ini
```

## 回滚与卸载

退出游戏，用任意一个新版安装器选择原来的启动器目录。

- **回滚**时，在下拉列表选择要撤销的操作，点击「回滚」并确认。编号对应 `ViceSubNative-backups\编号`。每次仅撤销该次变更，连续回退应从最近一次开始。已存在的个人设置会保留。
- **卸载**时点击「卸载」并确认。删除插件、字幕和版本记录，保留设置、备份、VISE 及其他插件。若要恢复，可回滚卸载操作。
- **临时停用**时，将 `ViceSubNative.asi` 移出 `plugins`，需要时再放回。

## 校验安装包

安装器暂未提供代码签名。请从对应发布页获取 EXE 和同一版本的 `SHA256SUMS.txt`，在下载目录打开 PowerShell。按提示输入实际文件名，输出 `True` 后再运行。

```powershell
$file = Read-Host '安装包文件名（含 .exe）'
$line = Get-Content -LiteralPath SHA256SUMS.txt | Where-Object { $_.EndsWith("  $file") }
$line -and ((Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -eq ($line -split '\s+')[0])
```

## 常见问题

| 情况 | 处理方法 |
| --- | --- |
| 找不到启动器或 VISE | 安装 VISE `1.3.0` 后选择含 `vise_core.dll` 和 `plugins` 的启动器目录。不要选 `plugins` 本身。 |
| 提示占用或无法写入 | 退出游戏、启动器和其他安装窗口。确认该目录允许当前用户写入，并为暂存和备份留出空间。 |
| 没有模组记录 | 在启动器目录的 `vise.log` 中搜索 `[ViceSubNative] ready version=`。检查 VISE 和插件位置，确认没有多套一层目录。 |
| `Cannot open plugins/ViceSubNative/catalog.vsc` | 用字幕包修复，仍失败时核对游戏版本并使用完整包。 |
| `vise_plugin_init returned not_supported` | 使用 VISE 1.3.0 和 GTA VI 1.0.2.1 时，先将原生版程序更新到 0.3.7 或更高版本。若仍有 `Unsupported game image`，反馈该行的版本、镜像大小和时间戳。 |
| `VISE canvas bridge unavailable` 或 `Registration failed` | 核对游戏与 VISE 版本、`vise.ini` 中的 `enable_overlay`，移开冲突的调试插件。 |
| 编辑器可用但没有字幕 | 检查 `Enabled=1`、频道开关和可见度。路人默认限 12 米，关台会清空节目和歌词。 |
| 缺少说话人名称 | 在游戏设置中开启说话人显示，等游戏写入存档后再等几秒。 |

需要自行编译时，参阅[开发与打包流程](../CONTRIBUTING.md#本地开发)。
