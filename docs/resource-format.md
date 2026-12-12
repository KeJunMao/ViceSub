# 数据库与音频识别

以下数据来自本地四个 `2026.12.7` 原始 ZIP。轨道数和指纹行数仅描述这个版本。

| 资源 | 轨道 | 可检索指纹 | 帧号位数 | 轨道表所在文件 |
| --- | ---: | ---: | ---: | --- |
| Radio | 5,109 | 9,143,977 | 19 | `tracks.sqlite` |
| Music | 798 | 13,872,894 | 15 | `tracks.sqlite` |
| NPC | 35,485 | 17,937,521 | 10 | `fingerprints.sqlite` |
| Police | 1,128,799 | 181,680,987 | 10 | `unified.tracks.sqlite` |

## 更新与安装

[资源管理](../internal/setup) 按日期选择包含四个原包的最新正式版。标签格式为 `localizationplus-db-年.月.日`，文件名为 `LocalizationPlus-Database-类别-年.月.日.zip`。无法查询版本时，首次安装可使用内置的 `2026.12.7` 下载地址。

安装器只提取指定文件，在暂存目录试读指纹索引、轨道和字幕，再逐库替换。`.vicesub-version` 记录安装版本。外部目录只读，更新写入应用数据目录。自定义镜像应能直接通过原始文件名下载对应版本。

警频包需要额外重建索引。先解压两份 SQLite，再按 `recipe.json` 的 `block_tracks` 分块解码 zlib 数据。四个字节平面还原为小端增量，每条轨道独立累加得到 `frame << 20 | hash`。统计桶大小，跳过超过 `cap` 的桶，用前缀和计算写入位置，生成 `counts`、`offsets` 和 `packed` 三个 NPY 文件。

## 从声音到字幕

1. [音频采集](../internal/win) 获取目标进程及其子进程的声音，混合并降采样至 11,025 Hz。
2. [识别引擎](../internal/sub) 用 512 点频谱窗、256 样本帧移提取峰对。20 位指纹定位 `offsets` 中的区间，`packed` 的高位为轨道号，低位为帧号。按轨道和时间偏移投票，连续节目需再次命中并确认进度。
3. `tracks.n` 对应轨道号，`tracks.id` 关联 `subtitle_cue.audio_id`。警频按 `reference_sources.n` 查找 `canonical_source_id`，将多种音效版本映射到同一台词。Radio 的 `tracks.info.categories` 包含 `podcast` 时归入播客。
4. [字幕浮层](../app/hud.go) 按相对音轨起点的秒数 `[a,b)` 显示原文 `src` 和译文 `zh`。警频只提供整句时间轴。短促杂音会加快检索，具体文字仍由音轨匹配决定。

识别回归测试使用指纹合成信号。实机混音中的漏识别率和显示延迟需要另行测量。
