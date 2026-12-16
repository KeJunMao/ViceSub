# ViceSub Native

在 GTA VI 离线单机中，为路人、警员、无线电、电台节目和歌曲显示简中、原文或双语字幕。通过 [VISE](https://github.com/letilav0/VISE) 读取游戏正在播放的语音与进度，在游戏画面内绘制字幕。游玩时无需桌面客户端、麦克风、音频指纹或网络。

**[下载 Windows x64 原生版 ZIP](https://github.com/KeJunMao/ViceSub/releases/download/native-v0.3.1/ViceSubNative-0.3.1-windows-x64.zip) · [首次安装](docs/install.md#首次安装) · [升级与回滚](docs/install.md#升级) · [字幕设置](docs/usage.md) · [桌面版](../desktop/README.md)**

![不同声源同时出现时的字幕布局，使用合成测试台词](docs/layout.png)

## 安装

已验证的环境为带中文字体的 Windows 11 x64、GTA VI `1.0.2.1` 和 VISE `0.5.2`。其他游戏版本不会启用音频观察器。

1. 退出游戏，按[教程安装 VISE](docs/install.md#安装-vise)。
2. 下载本页的原生版 ZIP，完整解压，双击 `Install.cmd`。仓库的 **Latest** 用于桌面版更新。
3. 将启动器目录拖入窗口。首次安装再指定游戏目录，按回车自动查找桌面版 `GameSub` 和缓存，或拖入已有资源目录。确认后才下载缺失的数据。
4. 启动游戏，按 **Ctrl + Alt + E** 调整各频道的位置、语言、颜色和大小。

**升级只需解压新版并再次运行 `Install.cmd`。** 安装器保留个人设置。已安装的字幕索引通过校验时，升级全程离线，也无需重新选择游戏目录。需要重建时按分包检查缓存，只下载缺失或损坏的部分。

## 显示效果

| 频道 | 显示方式 |
| --- | --- |
| 人物对白 | 同时显示最多两人，警员优先。路人默认限 12 米，警员不额外限制距离。说话人标签跟随游戏设置。 |
| 警用调度 | 调度中心、空中调度、航空广播和警员无线电共用三行，按实际播放进度确认，结束后淡出补位。 |
| 电台节目 | 结合台名、音频资源和播放位置匹配，关台或切台时清空。 |
| 歌词 | 当前句高亮，前后句平滑滚动，按可见文字宽度定位。 |

部分语音无法唯一识别，手机点播、播客和缺少播放进度的通话可能漏显。模组不会隐藏游戏自带字幕。详见[工作原理和限制](docs/usage.md#工作原理和限制)。

## 开发与许可

在 Windows x64 安装 [uv](https://docs.astral.sh/uv/) 后，在 `native/` 运行 `uv run --frozen python tools/build.py --test` 即可用合成数据编译和测试。参阅[设计与验证](docs/architecture.md)、[提交与发布流程](CONTRIBUTING.md)及[安全反馈](../SECURITY.md)。

本项目独立开发，代码采用 [GPL-3.0-only](LICENSE)。仓库和发布包均不包含游戏、字幕归档或生成的字幕索引。VISE、安装器运行环境与字幕来源见[第三方声明](NOTICE.md)。
