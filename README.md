# ViceSub

为 GTA VI 的人物对白、警用调度、电台、播客和歌曲显示实时双语字幕。两个版本独立更新，选择一个使用即可。

| Windows x64 | 适用场景 | 下载与安装 |
| --- | --- | --- |
| **ViceSub Native 原生版** | 推荐用于 GTA VI `1.0.2.1` 离线单机与 VISE `0.5.2`。在游戏内读取播放进度并显示字幕。 | [下载原生版 ZIP](https://github.com/KeJunMao/ViceSub/releases/download/native-v0.3.1/ViceSubNative-0.3.1-windows-x64.zip) · [安装教程](native/docs/install.md) |
| **ViceSub Desktop 桌面版** | 不方便安装模组或游戏版本不同。通过 Windows 进程音频匹配字幕，无需修改游戏文件。 | [下载桌面版 EXE](https://github.com/KeJunMao/ViceSub/releases/download/v0.2.17/vicesub-0.2.17-windows-x64-setup.exe) · [使用指南](desktop/README.md) |

两个安装包都不含字幕库。首次使用可导入已有资源，或按安装提示确认下载。请保留原有数据，升级程序通常无需重新下载字幕。

## 从桌面版切换

1. 退出游戏和桌面版，保留 `GameSub`。按[教程](native/docs/install.md#安装-vise)准备 VISE。
2. 解压原生版 ZIP，双击 `Install.cmd`。选择启动器和游戏目录，按回车自动查找桌面版资源，也可直接拖入 `GameSub`。
3. 安装后进入游戏，按 **Ctrl + Alt + E** 编辑字幕。两版的布局设置独立保存。避免同时运行，以免出现双重字幕。

桌面版继续维护，可在「设置 → 应用更新」中独立升级。GitHub 的 **Latest** 保留给桌面版自动更新。原生版从上表下载，或查看[原生版发布记录](https://github.com/KeJunMao/ViceSub/releases?q=native-v)。

![原生版同时显示不同声源的字幕，使用合成测试台词](native/docs/layout.png)

[原生版说明](native/README.md) · [桌面版说明](desktop/README.md) · [问题反馈](https://github.com/KeJunMao/ViceSub/issues) · [参与贡献](CONTRIBUTING.md) · [安全反馈](SECURITY.md)

ViceSub 是独立开发的社区项目，代码采用 [GPL-3.0-only](LICENSE)。游戏、商标和第三方字幕资源归各自权利人所有。详见[第三方声明](native/NOTICE.md)。
