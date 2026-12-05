# Changelog

## 维护应用内更新说明

在 Codex 手动选择 `$release`，或在 Cursor、Gemini CLI 中输入 `/release`。可附正式版本号（如 `v1.2.6`），也可附「仅预览」。默认递增补丁版本。命令会从上个标签起整理中文说明，创建或更新指向 `main` 的 `release/vX.Y.Z` PR。

发布 PR 只在 `backend/internal/upgrade/releases.json` 顶部新增一个条目。请核对功能、修复与升级提醒。应用内「版本与更新」和 GitHub Release 共用这份清单。CI 运行前后端测试，启动 amd64 和 arm64 容器，并从应用 API 核对实际运行版本。

合并发布 PR 即确认发布。GitHub Actions 验证合并提交后，将对应镜像发布到 `mangatal/bangumi-buddy:vX.Y.Z`，创建 Git 标签和 GitHub Release，最后更新 `latest`。首次发布前，在仓库 Actions 的 Variables 中配置 `DOCKERHUB_USERNAME`，在 Secrets 中配置可推送该镜像的 `DOCKERHUB_TOKEN`。若任务中断，在原 Actions 运行页面重跑失败任务。


### [1.1.5](https://github.com/MangataL/BangumiBuddy/compare/v1.1.4...v1.1.5) (2025-11-15)


### Features

* 番剧转移与文件管理信息优化 ([84787d5](https://github.com/MangataL/BangumiBuddy/commit/84787d51b4ec7e739c9325b785761094544e9828))
    - 订阅文件管理页面增加展示识别的集数信息，查看文件转移情况界面优化同时增加展示识别的集数信息
    - 字幕转移功能优化：增加字幕集数偏移和定位，同时展示转移目录下的字幕数量
