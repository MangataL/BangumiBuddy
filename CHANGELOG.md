# Changelog

## 维护应用内更新说明

发布前，在 `backend/internal/upgrade/releases.json` 顶部添加新版本，保留旧条目。用 `version` 填写完整标签（如 `v1.2.6`），用 `features`、`fixes` 和 `breakingChanges` 分别列出新的功能、缺陷修复和破坏性变更。没有内容的分组可以省略。发布脚本将传入的标签写入二进制文件，本地构建默认使用清单首项。


### [1.1.5](https://github.com/MangataL/BangumiBuddy/compare/v1.1.4...v1.1.5) (2025-11-15)


### Features

* 番剧转移与文件管理信息优化 ([84787d5](https://github.com/MangataL/BangumiBuddy/commit/84787d51b4ec7e739c9325b785761094544e9828))
    - 订阅文件管理页面增加展示识别的集数信息，查看文件转移情况界面优化同时增加展示识别的集数信息
    - 字幕转移功能优化：增加字幕集数偏移和定位，同时展示转移目录下的字幕数量
