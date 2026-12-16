# 参与 ViceSub

两个产品在 `main` 共同维护。开发命令分别在 [desktop/](desktop/CONTRIBUTING.md) 或 [native/](native/CONTRIBUTING.md) 执行。常规检查使用合成数据，无需游戏或字幕库。

## 提交改动

按独立改动拆分提交。标题采用 `type(scope): 简短中文描述`，类型与可选作用域用英文小写，例如 `fix(overlay): 避免切换字幕时画面闪烁`。

`feat`、`fix`、`perf`、`refactor` 的描述会直接进入所属产品的中文更新说明。请写明用户可感知的变化。维护类使用 `docs`、`ci`、`build`、`test` 或 `chore`。版本调整单独使用 `chore(release)`。请勿提交游戏、字幕库、个人设置、密钥或原始日志。

## 独立发布

| 产品 | 版本来源 | 正式标签 | 发布附件 |
| --- | --- | --- | --- |
| [Desktop](.github/workflows/desktop.yml) | `desktop/app/nsgo.yaml` | `vX.Y.Z` | EXE、SHA-256、签名更新清单 |
| [Native 程序](.github/workflows/native.yml) | `native/pyproject.toml` 和 `native/uv.lock` | `native-vX.Y.Z` | Program、Full、SHA-256，字幕同时变化时另附 Subtitles |
| [Native 字幕](.github/workflows/native.yml) | `native/catalog.json` | `native-catalog-vYYYY.M.D.N` | Subtitles、Full、SHA-256 |

1. 仅调整本次要发布的组件版本。桌面版同步根目录和产品 README 中的下载地址。原生版按[打包与发布流程](native/CONTRIBUTING.md#发布)准备资源，下载链接由工作流生成。
2. 完成对应产品检查，提交并推送 `main`。在已验证的提交上创建带注释的版本标签，例如 `git tag -a native-v0.3.2 -m "ViceSub Native v0.3.2"`。
3. 只推送这一个标签，例如 `git push origin native-v0.3.2`。两个产品可在同一提交分别打标签。PR、分支推送和手动运行只做构建检查。
4. 确认发布附件及校验值。GitHub Latest 必须指向桌面版，旧客户端依赖其 `appcast-windows_x64.xml`。原生版始终使用 `--latest=false`。

[发布范围脚本](.github/release-range.ps1) 按产品选取上一个可达的程序版本标签。git-cliff 2.14.2 只收录对应目录的改动。日常检查和桌面版发布不需要真实字幕。原生版推送正式标签时才读取已准备好的预编译字幕包。
