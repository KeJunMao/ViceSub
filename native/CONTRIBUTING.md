# 参与 ViceSub Native

报告问题时请注明 Windows、游戏、VISE、模组和字幕库版本。安装问题请区分初装与升级，并说明是否使用缓存。识别问题请注明场景、声源、预期出现时间和实际表现。请勿上传原始日志、游戏录音、存档、字幕库或个人配置。安全问题请参阅[安全反馈](../SECURITY.md)。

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
| `tools/catalog.py`、`tools/resources.py` | 本机建库、分包版本和完整性、缓存复用 |
| `tools/setup.py`、`tools/install.py` | 玩家向导、命令行和带备份的文件替换 |
| `tools/build.py`、`tools/release.py` | 编译、校验、Windows 发行包 |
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

1. 从上游发布页核对每个分包的文件名、大小和 SHA-256，更新 `tools/resources.py` 中的 `VERSION` 和 `PACKS`。同步核对 `DESKTOP_FILES` 的解压后文件哈希，以及 `POLICE_SEGMENTS` 各条目在 ZIP 中的数据起点、大小和哈希。分段读取要求 ZIP 使用存储模式，数据本身为 zstd。同步更新安装说明和来源声明。
2. 分包哈希参与索引版本计算。若仅建库逻辑改变、旧索引也必须重建，递增 `BUILDER`。单纯修改插件或重新打包时保持它不变。二进制布局变化还要同步更新 C 解析器、Python 写入器和合成样本。
3. 使用新旧数据分别验证初装、离线升级、只缺一包、损坏重建、设置保留、回滚和卸载。相同内容改文件名后仍应复用。勿将个人的生成物或本地下载地址纳入版本库。

## 发布

1. `pyproject.toml` 中的 `project.version` 是插件、日志和发行包的版本来源。使用 `uv version X.Y.Z --default-index https://pypi.org/simple` 同步项目和锁文件，以 `chore(release)` 单独提交版本变更。
2. 在 `native/` 运行 `uv run --frozen python -m tools.release`，验证编译、测试、独立安装包和校验文件。首次打包会从 Python 官网获取固定版本的嵌入式运行环境，核验 SHA-256 后缓存到 `build/`。更换运行环境时同步更新 `tools/release.py` 与 [NOTICE.md](NOTICE.md)。
3. 检查 `dist/releases/` 下的 Windows ZIP 和 `.sha256`。常规 CI 使用合成样本验证升级、设置保留、回滚和卸载。可从仓库根目录执行 `git cliff --config native/cliff.toml --include-path 'native/**' native-v0.3.1..HEAD` 预览，请把起点换成上个原生版标签。
4. 同步两处下载链接，按[独立发布流程](../CONTRIBUTING.md#独立发布)推送匹配版本的 `native-vX.Y.Z` 标签。[原生版工作流](../.github/workflows/native.yml)仅在推送标签时发布，分支推送、PR 和手动运行只产生构建产物。

工作流按 [cliff.toml](cliff.toml) 从上一版本标签汇总改动，始终附上安装教程。构建作业只读，发布作业单独取得 `contents: write`，从构建产物再次验证 SHA-256 后创建 Release。无需个人令牌。发布前核对仓库已启用 Actions，并保护版本标签。ZIP 的 SHA-256 用于完整性检查，当前未提供代码签名。
