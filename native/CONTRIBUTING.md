# 参与 ViceSub Native

报告问题时请注明 Windows、游戏、VISE、模组和字幕库版本。安装问题请区分初装与升级，并说明下载的包类型。识别问题请注明场景、声源、预期出现时间和实际表现。请勿上传原始日志、游戏录音、存档、字幕库或个人配置。安全问题请参阅[安全反馈](../SECURITY.md)。

## 本地开发

在 Windows x64 上安装 [uv](https://docs.astral.sh/uv/getting-started/installation/)，从仓库的 `native/` 目录运行以下检查。项目使用 C17、Python 3.14 及以上版本和 `uv.lock` 锁定的 Zig 编译器。无需另装游戏、VISE 或字幕库。

```powershell
$env:PYTHONUTF8 = '1'
uv lock --check --default-index https://pypi.org/simple
uv run --frozen python tools/build.py --test
```

`build/` 存放测试宿主、合成数据和渲染结果。`dist/` 存放 `.asi`、默认设置和安装清单。音频、字幕、配置和日志样本请只放在忽略的 `local/` 下。请勿用私有镜像地址改写锁文件。

| 位置 | 职责 |
| --- | --- |
| `src/` | VISE 生命周期、音频事件、播放时间轴、HUD 和编辑器 |
| `config/settings.ini` | 首次安装的默认设置。调整时同步核对原生读取逻辑和[设置说明](docs/usage.md)。 |
| `tools/catalog.py`、`catalog.json` | 维护者离线建库，锁定独立的字幕版本与内容哈希 |
| `installer/` | Windows Forms 离线安装器、组件校验、备份和回滚 |
| `tools/build.py`、`tools/release.py`、`tools/notes.py` | 编译、校验、Windows 安装包和独立的下载入口 |
| `tests/` | 合成样本、模拟宿主、离线回放与安装包验证 |

新增游戏版本需要分别核对镜像版本、函数签名、音频目录格式和 VISE ABI。遇到未验证版本应拒绝启用观察器。改动建库规则或录音匹配时，另按[设计与验证](docs/architecture.md#验证步骤)检查本机真实数据。提交测试仅使用自制合成样本。

## 提交改动

每个 PR 聚焦一个问题。请说明动机、复现步骤、验证环境、结果和仍需实机确认的部分。界面改动请附合成样本的前后截图。

提交标题采用 Conventional Commits，格式为 `type(scope): 中文描述`。类型和可选作用域用小写英文，冒号后留一个空格。按独立改动拆分提交，合并为单个提交时请保留这一格式。

| 类型 | 更新说明 | 示例 |
| --- | --- | --- |
| `feat` | ✨ 新增功能 | `feat(install): 升级时复用已校验的字幕库` |
| `fix` | 🐛 问题修复 | `fix(radio): 关闭电台后立即收起歌词` |
| `perf` | ⚡ 性能优化 | `perf(hud): 减少切换歌词时的卡顿` |
| `refactor` | ♻️ 重构优化 | `refactor(editor): 统一各频道的布局保存行为` |
| `docs`、`ci`、`build`、`test`、`chore` | 不展示 | `chore(release): 发布 vX.Y.Z` |

前四类标题的中文描述会直接进入更新说明，请写明玩家能感知的变化。实现细节放在正文。维护类型单独提交。合并提交会跳过，未分类的历史标题归入「其他更新」。

## 更新字幕数据

仅维护字幕时需要本节。先核对[来源与许可](NOTICE.md)，将已验证的 `Music`、`NPC`、`Police`、`Radio` 四个 LocalizationPlus 原始 ZIP 放在 `local/resources`，每类一个。保持原文件名和压缩格式。按实际路径运行以下命令。

```powershell
$audio = 'D:\Games\GTA VI\audio.rpf'
uv run --frozen python tools/catalog.py --resources local/resources --audio "$audio"
uv run --frozen python tools/build.py --test --audio "$audio"
Get-FileHash -Algorithm SHA256 dist/ViceSubNative/catalog.vsc
```

只有索引内容改变时才更新 `catalog.json`。`version` 使用 `年.月.日.修订号`，同日修订递增。`sha256` 写入小写哈希，`release` 指向首次发布此内容的标签。只发布字幕时用 `native-catalog-v年.月.日.修订号`，与程序一起发布时用 `native-vX.Y.Z`。同步更新 `NOTICE.md`。若二进制布局改变，还需同步修改插件解析器、写入器、安装器和测试，并一起发布两个组件。

## 发布

| 本次改动 | 推送一个标签 | 云端复用 | 新附件 |
| --- | --- | --- | --- |
| 只更新程序 | `native-vX.Y.Z` | `catalog.json` 指向的字幕包 | 程序包和完整包 |
| 只更新字幕 | `native-catalog-vYYYY.M.D.N` | 当前程序版本已发布的程序包 | 字幕包和完整包 |
| 两者都更新或首次发布预编译字幕 | `native-vX.Y.Z` | 本次准备的字幕包 | 全部三个包 |

每次正式发布还会从完整包的同一份已校验数据导出 `ViceSubNative.asi` 和 `catalog.vsc`，两个文件均列入 `SHA256SUMS.txt`。无真实字幕的检查构建只导出程序安装包。

1. 程序更新时用 `uv version X.Y.Z --default-index https://pypi.org/simple` 同步 `pyproject.toml` 和 `uv.lock`，以 `chore(release)` 单独提交。只更新字幕时保持程序版本不变。
2. `uv run --frozen python -m tools.release` 使用合成字幕验证全部安装路径，仅导出程序包。需要本地生成三个真实安装包时，追加 `--catalog dist/ViceSubNative/catalog.vsc`。输出在 `dist/releases/程序版本-字幕版本/`。安装器由 Windows 自带的 .NET Framework 4.x `csc.exe` 编译。SHA-256 用于完整性检查，文件未做代码签名。
3. **仅首次提供或更换字幕时**，确认有权公开分发包含的字幕和歌词，再将验证过的 `ViceSubNative-Subtitles-字幕版本.exe` 上传至本仓库名为 `native-input` 的草稿 Release。只上传这一个文件。草稿保持未发布，不要将 `.vsc`、游戏或数据库提交到 Git。正式标签触发后，工作流会把输入用于构建产物和正式发布。
4. 按[独立发布流程](../CONTRIBUTING.md#独立发布)推送对应标签。发布说明从三个组件的实际来源生成下载和校验链接。确认每个链接可用，GitHub Latest 仍指向桌面版。不可覆盖已有正式标签。

例如，准备第一次字幕发布时，在 `native/` 运行以下命令。草稿已存在时跳过第一条。

```powershell
gh release create native-input --draft --latest=false --title 'Native release inputs' --notes 'Staging only'
gh release upload native-input dist/releases/0.3.2-2026.12.7.1/ViceSubNative-Subtitles-2026.12.7.1.exe
```

[原生版工作流](../.github/workflows/native.yml)的分支、PR 和手动检查不读取真实字幕。正式标签的输入作业为读取草稿使用 `contents: write`，不检出或执行仓库代码。只读构建作业按白名单读取组件包，核对清单和字幕哈希，重新构建完整包并测试。发布作业复核 `SHA256SUMS.txt`，用 `--latest=false` 创建 Release。请保护版本标签。
