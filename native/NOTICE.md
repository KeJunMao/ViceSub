# 来源与许可

ViceSub Native 是独立开发的社区模组，与游戏开发商、发行商和下列上游项目没有隶属或背书关系。

| 组件 | 来源与范围 |
| --- | --- |
| 模组、构建脚本与安装器 | [GPL-3.0-only](LICENSE)。发布版对应源代码可在同一 GitHub Release 的 **Source code** 中获取。 |
| VISE C ABI | 采用上游的 [`sdk/include/vise.h`](https://github.com/letilav0/VISE/blob/v0.5.2/sdk/include/vise.h)，保留原始 [MIT 许可证](third_party/vise/LICENSE)。玩家另行安装 VISE `0.5.2` 及以上版本。 |
| 安装器运行环境 | 使用 Windows 自带的 .NET Framework 和 Windows Forms。安装、更新和游戏运行均无需 Python。 |
| 文案和时间轴 | 字幕索引由 [LocalizationPlus 数据库 2026.12.7](https://github.com/liusihang/Veyra-LocalizationPlus/releases/tag/localizationplus-db-2026.12.7) 的字幕、歌词、时间信息和对应游戏版本的资源目录特征生成。文案和歌词的权利归各自权利人所有，代码许可证不授予第三方内容的再分发权。 |

源码和程序更新包不含字幕索引。完整包和字幕更新包包含编译后的 `catalog.vsc`。所有包均不附带游戏、启动器、VISE 核心、字体、原始数据库或录音。分发包含第三方内容的包前，请确认相应的使用和分发条件。文档配图使用本项目的合成测试台词。
