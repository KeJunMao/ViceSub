# 来源与许可

ViceSub Native 是独立开发的社区模组，与游戏开发商、发行商和下列上游项目没有隶属或背书关系。

| 组件 | 来源与范围 |
| --- | --- |
| 模组、构建脚本与安装器 | [GPL-3.0-only](LICENSE)。发布版对应源代码可在同一 GitHub Release 的 **Source code** 中获取。 |
| VISE C ABI | [VISE v0.5.2](https://github.com/letilav0/VISE/tree/v0.5.2) 的 `sdk/include/vise.h`，保留原始 [MIT 许可证](third_party/vise/LICENSE)。玩家另行安装 VISE。 |
| 安装器运行环境 | Windows 包含 [Python 3.14.11 embeddable package (64-bit)](https://www.python.org/downloads/release/python-31411/)，原始文件随包放在 `runtime`，许可和组件声明见包内 `runtime/LICENSE.txt`。游戏运行时不加载 Python。 |
| 文案和时间轴 | 安装器可复用本地数据，或按需从 [LocalizationPlus 数据库发布页](https://github.com/liusihang/Veyra-LocalizationPlus/releases/tag/localizationplus-db-2026.12.7) 获取用户确认的原始归档或其中的条目。请遵守上游使用条件。 |

源码与 Windows 发行包均不附带游戏、启动器、VISE 核心、字体、字幕归档、录音或生成的字幕索引。这些资源的权利归各自权利人所有。文档配图使用本项目的合成测试台词。
