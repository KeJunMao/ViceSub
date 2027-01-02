# ViceSub Native

在 GTA VI 离线单机中，为路人、警员、无线电、电台节目和歌曲显示简中、繁中、原文或双语字幕。通过 [VISE](https://github.com/letilav0/VISE) 读取游戏正在播放的语音与进度，在游戏画面内绘制字幕。游玩时无需桌面客户端、麦克风、音频指纹或网络。

**[下载 Windows x64 原生版](https://github.com/KeJunMao/ViceSub/releases?q=Native) · [首次安装](docs/install.md#首次安装) · [升级与回滚](docs/install.md#升级) · [字幕设置](docs/usage.md) · [桌面版](../desktop/README.md)**

![不同声源同时出现时的字幕布局，使用合成测试台词](docs/layout.png)

## 安装

需要带中文字体的 Windows 11 x64、GTA VI `1.0.2.1` 和 VISE `1.3.0`。插件会拒绝其他游戏版本和不兼容的 VISE 宿主（要求 ABI 1.11 或更高的 1.x 版本）。

从 `0.3.2` 起，在[原生版发布页](https://github.com/KeJunMao/ViceSub/releases?q=Native)找到最近一条原生版发布说明，按下表选择一个文件即可。仓库的 **Latest** 用于桌面版更新。

| 你的情况 | 文件名中的标记 | 下载大小 |
| --- | --- | --- |
| 首次安装、从桌面版切换，或两项一起更新 | **Full** | 约 57.5 MiB |
| 只更新模组，含已有 `0.3.1` 标准字幕库的用户 | **Program** | 约 115 KiB |
| 只更新文案、歌词或时间轴 | **Subtitles** | 约 57.4 MiB |

1. 退出游戏，按[教程安装 VISE](docs/install.md#安装-vise)。以后升级无需重复安装 VISE。
2. 双击选好的 EXE，拖入启动器目录或 `vodka.exe`，核对版本后点击安装或更新。下次会记住目录。
3. 启动游戏，按 **Ctrl + Alt + E** 调整字幕。升级保留个人设置，程序和字幕独立校验。

安装器全程离线，直接安装预编译字幕，无需桌面版、Python、原始字幕包或游戏音频。若使用 `0.3.1` ZIP，请看[旧版教程](https://github.com/KeJunMao/ViceSub/blob/native-v0.3.1/native/docs/install.md)。

## 显示效果

| 频道 | 显示方式 |
| --- | --- |
| 人物对白 | 同时显示最多两人，警员优先。路人默认限 12 米，警员不额外限制距离。说话人标签跟随游戏设置。 |
| 警用调度 | 调度中心、空中调度、航空广播和警员通话共用左上角，左对齐，最多三句。已结束的通话默认调暗保留 3.5 秒，新通话优先。 |
| 电台节目 | 结合台号、音频资源和播放位置匹配。关台、切台或乘坐执法车辆及无电台车辆时清空节目和歌词。步行时尝试读取 12 米内最近的可用收音机。 |
| 歌词 | 当前句高亮，前后句平滑滚动，按可见文字宽度定位。 |

部分语音无法唯一识别，手机点播、播客和缺少播放进度的通话可能漏显。模组不会隐藏游戏自带字幕。详见[工作原理和限制](docs/usage.md#工作原理和限制)。遇到漏字或显示位置错误时，可按[排查漏字幕](docs/usage.md#排查漏字幕)开启中文诊断面板并标记当时的声音。

## 开发与许可

在 Windows x64 安装 [uv](https://docs.astral.sh/uv/) 后，在 `native/` 运行 `uv run --frozen python tools/build.py --test` 即可用合成数据编译和测试。参阅[设计与验证](docs/architecture.md)、[提交与发布流程](CONTRIBUTING.md)及[安全反馈](../SECURITY.md)。

本项目独立开发，代码采用 [GPL-3.0-only](LICENSE)。仓库和程序包不含字幕数据。完整包和字幕包包含预编译索引。VISE、安装器运行环境与字幕来源见[第三方声明](NOTICE.md)。
