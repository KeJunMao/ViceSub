# 参与 ViceSub

反馈问题时请附上 Windows、ViceSub 和数据库版本。识别问题请注明频道、播放场景、预期出字时间和实际表现。请勿上传游戏录音、字幕库或个人配置。

## 本地开发

在 Windows x64 安装 [go.mod](go.mod) 指定的 Go 版本。从仓库的 `desktop/` 目录运行以下命令，NSGo 由 Go 工具依赖提供。

```powershell
$env:CGO_ENABLED = "0"
go test ./...
Set-Location app
go tool nsgo dev
```

在 `app/` 中运行 `go tool nsgo build -target windows_x64`，安装器输出到 `dist/releases/`。原始 ZIP 只放在仓库根目录的 `resources/`，`app/resources/` 会被 NSGo 打包。

## 提交改动

每个 PR 聚焦一个问题，说明复现步骤和验证结果。界面改动请附截图。

提交标题遵循 Conventional Commits，格式为 `type(scope): 中文描述`。类型和作用域使用小写英文，作用域可省略。冒号后留一个空格。不同用途的改动分开提交，合并为单个提交时也请按此格式填写最终标题。

| 类型 | 更新说明 | 示例 |
| --- | --- | --- |
| `feat` | ✨ 新增功能 | `feat(recap): 支持搜索本次游戏字幕` |
| `fix` | 🐛 问题修复 | `fix(overlay): 避免字幕切换时游戏画面闪烁` |
| `perf` | ⚡ 性能优化 | `perf(audio): 降低音频匹配时的 CPU 占用` |
| `refactor` | ♻️ 重构优化 | `refactor(resource): 简化资源库下载流程` |
| `docs`、`ci`、`build`、`test`、`chore` | 不展示 | `chore(release): 发布 v0.2.14` |

更新说明直接使用标题中的中文描述。请把用户能感知的变化写在标题里，技术细节放在正文中。

提交前从 `desktop/` 运行以下检查。

```powershell
gofmt -w app internal
go vet ./...
go test -count=1 ./...
Set-Location app
go tool nsgo check -target windows_x64
go tool nsgo test .
```

常规测试用本地 HTTP 服务模拟版本查询和下载，无需游戏或数据库。可选的[真实资源验证](docs/resource-format.md)使用仓库根目录 `resources/` 中已有的四个 `2026.12.7` 原包，在 `desktop/` 运行以下命令。

```powershell
$env:VICESUB_TEST_DB = Join-Path $PWD "..\.nsgo\test-db"
go test -count=1 -timeout 10m ./internal/setup
go test -count=1 ./internal/sub ./app
```

使用空目录可完整复测安装。另设 `VICESUB_TEST_AUDIO=1` 后运行 `go test -count=1 ./internal/win ./internal/live` 可测试音频回环和重连，期间会播放测试音。

## 发布

[桌面版工作流](../.github/workflows/desktop.yml) 会在桌面版发生改动时测试并打包。更新 [app/nsgo.yaml](app/nsgo.yaml) 中的版本号及两处下载链接，按[独立发布流程](../CONTRIBUTING.md#独立发布)推送 `vX.Y.Z` 标签。

标签构建使用 git-cliff 和 [cliff.toml](cliff.toml) 汇总上一个 `vX.Y.Z` 标签以来的桌面版改动。GitHub Release 和应用内更新共用中文说明，发布页另附使用指南。从仓库根目录运行 `git cliff --config desktop/cliff.toml --include-path 'desktop/**' v0.2.17..HEAD` 可预览，请把起点换成上个桌面版标签。

Windows 正式版通过 WinSparkle 更新。`updates.automatic` 保持关闭，由 ViceSub 安排静默检查。`release.github` 和 `internal/update` 中的仓库地址应保持一致。工作流发布安装包、`.sha256` 和 `appcast-windows_x64.xml`。发布前会检查版本、安装包地址、大小、校验和与 Ed25519 签名。普通构建及 PR 不需要私钥。

发布私钥保存在 Actions Secret `NSGO_UPDATES_KEY`，公钥由 `updates.key` 固定。独立发行时用 `go tool nsgo keygen` 创建自己的密钥对，备份私钥并仅将公钥提交到仓库。更换公钥会影响已安装版本的验签，请勿在每次发布时重新生成。更新签名与 Windows Authenticode 代码签名相互独立。

本地验证时，在受信任的终端中通过环境变量提供 `NSGO_UPDATES_KEY`，从 `desktop/` 执行以下命令。使用独立的输出目录，避免读到旧安装包。

```powershell
Push-Location app
go tool nsgo build -target windows_x64 -output ../dist/update-check -release-notes ../README.md
Pop-Location
$env:VICESUB_RELEASE_DIR = Join-Path $PWD 'dist/update-check/releases'
go test -count=1 -run '^TestPublishedFeed$' ./internal/update
Remove-Item Env:VICESUB_RELEASE_DIR
```
