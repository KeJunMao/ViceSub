# 参与 ViceSub

反馈问题时请附上 Windows、ViceSub 和数据库版本。识别问题请注明频道、播放场景、预期出字时间和实际表现。请勿上传游戏录音、字幕库或个人配置。

## 本地开发

在 Windows x64 安装 [go.mod](go.mod) 指定的 Go 版本。从仓库根目录运行以下命令，NSGo 由 Go 工具依赖提供。

```powershell
$env:CGO_ENABLED = "0"
go test ./...
Set-Location app
go tool nsgo dev
```

在 `app/` 中运行 `go tool nsgo build -target windows_x64`，安装器输出到 `dist/releases/`。原始 ZIP 只放在仓库根目录的 `resources/`，`app/resources/` 会被 NSGo 打包。

## 提交改动

每个 PR 聚焦一个问题，说明复现步骤和验证结果。界面改动请附截图。提交前从根目录运行以下检查。

```powershell
gofmt -w app internal
go vet ./...
go test -count=1 ./...
Set-Location app
go tool nsgo check -target windows_x64
go tool nsgo test .
```

常规测试用本地 HTTP 服务模拟版本查询和下载，无需游戏或数据库。要复测[资源格式与识别](docs/resource-format.md)，把四个 `2026.12.7` 原包放入 `resources/`，在根目录运行以下命令。

```powershell
$env:VICESUB_TEST_DB = Join-Path $PWD ".nsgo\test-db"
go test -count=1 -timeout 10m ./internal/setup
go test -count=1 ./internal/sub ./app
```

使用空目录可完整复测安装。另设 `VICESUB_TEST_AUDIO=1` 后运行 `go test -count=1 ./internal/win ./internal/live` 可测试音频回环和重连，期间会播放测试音。

## 发布

[Windows 工作流](.github/workflows/windows.yml) 会在推送和 PR 时测试并打包。更新 [app/nsgo.yaml](app/nsgo.yaml) 中的版本号，推送同版本的 `vX.Y.Z` 标签即可发布 GitHub Release。
