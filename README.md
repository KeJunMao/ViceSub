# ViceSub

为 GTA VI 的人物对白、警用调度、电台、播客和歌曲显示实时双语字幕。两个版本独立更新，选择一个使用即可。

| Windows x64 | 适用场景 | 下载与安装 |
| --- | --- | --- |
| **ViceSub Native 原生版** | 适用于 GTA VI `1.0.2.1` 离线单机，需要 VISE `1.3.0`。在游戏内读取播放进度并显示字幕。 | [原生版下载](https://github.com/KeJunMao/ViceSub/releases?q=Native) · [安装教程](native/docs/install.md) |
| **ViceSub Desktop 桌面版** | 不方便安装模组或游戏版本不同。通过 Windows 进程音频匹配字幕，无需修改游戏文件。 | [下载桌面版 EXE](https://github.com/KeJunMao/ViceSub/releases/download/v0.2.18/vicesub-0.2.18-windows-x64-setup.exe) · [使用指南](desktop/README.md) |

原生版从 `0.3.2` 起使用独立的预编译字幕。打开原生版发布说明，根据需要**只下载一个 EXE**。高级用户也可[手动安装插件和字幕](native/docs/install.md#手动安装)。桌面版继续在应用内管理自己的字幕资源。

| 首次安装或两项一起更新 | 只更新程序 | 只更新字幕 |
| --- | --- | --- |
| **Full**，约 57.5 MiB | **Program**，约 115 KiB | **Subtitles**，约 57.4 MiB |

已装 `0.3.1` 标准字幕的用户可直接用 **Program** 升级。若下载的是旧版 ZIP，请参阅 [0.3.1 安装说明](https://github.com/KeJunMao/ViceSub/blob/native-v0.3.1/native/docs/install.md)。

## 从桌面版切换

1. 退出游戏和桌面版，按[教程](native/docs/install.md#安装-vise)准备 VISE。
2. 双击原生版 **Full**，选择含 `vise_core.dll` 的启动器目录，点「安装或升级」。无需导入桌面版数据库、指定游戏音频或联网建库。
3. 安装后进入游戏，按 **Ctrl + Alt + E** 编辑字幕。两版的布局设置独立保存。避免同时运行，以免出现双重字幕。

桌面版继续维护，可在「设置 → 应用更新」中独立升级。GitHub 的 **Latest** 保留给桌面版自动更新。

![原生版同时显示不同声源的字幕，使用合成测试台词](native/docs/layout.png)

[原生版说明](native/README.md) · [桌面版说明](desktop/README.md) · [问题反馈](https://github.com/KeJunMao/ViceSub/issues) · [参与贡献](CONTRIBUTING.md) · [安全反馈](SECURITY.md)

ViceSub 是独立开发的社区项目，代码采用 [GPL-3.0-only](LICENSE)。游戏、商标和第三方字幕资源归各自权利人所有。详见[第三方声明](native/NOTICE.md)。

[![Listed on Awesome NSGo](https://awesomensgo.dev/badge.svg)](https://awesomensgo.dev/apps/vicesub)
