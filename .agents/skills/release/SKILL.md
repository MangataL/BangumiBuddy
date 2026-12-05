---
name: release
description: 手动整理 BangumiBuddy 中文更新说明并创建或更新发布 PR。仅在用户主动调用 release 时执行。
disable-model-invocation: true
---

# BangumiBuddy 发版准备

用户在 Codex 选择 `$release`，或在 Cursor、Gemini CLI 输入 `/release`，才开始以下步骤。讨论版本、引用命令示例或维护本 skill 时，只处理用户提出的问题。命令可附版本号或「仅预览」。

## 1. 采集待发布变更

从仓库根目录运行：

```sh
python3 -B .agents/skills/release/scripts/release.py inspect --format json
```

根据输出做前置判断：

- `commitCount == 0`：停止并告知用户自上一标签以来没有新提交。
- `baselineMatchesLatestTag == false`：停止并告知用户 `origin/main` 的 `backend/internal/upgrade/releases.json` 顶部版本与远端最新标签不一致，需要先在 `main` 同步基线再发版。
- 确定目标版本号：
  - 用户指定了版本号（如 `v1.2.6` 或 `1.2.6`）时，规范为 `vX.Y.Z` 使用。
  - 用户指定了 `patch`、`minor` 或 `major` 时，取 `nextVersions` 对应值。
  - 未指定时默认使用 `nextVersions.patch`（与仓库既有标签习惯一致）。若本版包含 `breakingChanges`，仍在提交 PR 后提示用户合并前可按需改为 `minor`。

## 2. 整理中文更新说明

阅读 `inspect` 返回的全部提交。遇到标题笼统或涉及界面、配置、API、兼容行为的提交，用 `git show --stat <hash>` 或查看对应 diff 核实实际行为，不要直接照抄提交标题。

数据结构与渲染规则以源码为准：

- 清单结构与版本校验见 [service.go](../../../backend/internal/upgrade/service.go)（`Release`、`prepare`、`validRelease`）。
- 应用内弹窗展示见 [version-updates.tsx](../../../webui/src/components/layouts/version-updates.tsx)（`changeGroups` 与纯文本 `<li>` 渲染）。

按以下规则生成单个版本的 JSON 对象：

- 字段只允许 `version`、`features`（新的功能）、`fixes`（缺陷修复）、`breakingChanges`（破坏性变更）。空分组省略。
- 使用面向最终用户的简体中文短句，以句号结尾。相关提交合并为一条，避免一提交一条。
- 仅使用纯文本，不要写入反引号、`**`、Markdown 链接或前导 `- `（应用内「版本与更新」会原样显示这些符号）。界面名称使用 `「」`，环境变量或配置键直接写原名。
- 同组内不能有重复文案。
- 内部重构、纯测试、CI、skill 和不影响运行行为的文档维护不要写进 `releases.json`。把这些被排除的提交按类别简短总结到临时文件 `omitted.md`，随 PR 正文一起供审阅者核对。

示例 JSON：

```json
{
  "version": "v1.2.6",
  "features": [
    "新增 MCP 接入。管理员配置 MCP_PUBLIC_URL 后，可在浏览器分别授予查看、管理订阅与媒体或管理实例权限。"
  ],
  "fixes": [
    "修复会话过期后需要登录两次的问题。"
  ],
  "breakingChanges": [
    "元数据补全的旧小时检查间隔已停用。未设置 Cron 时默认每天 01:00 执行。"
  ]
}
```

## 3. 校验并提交发布 PR

将 JSON 与 `omitted.md` 写入临时目录，调用 `submit`：

```sh
tmp=$(mktemp -d)
# 写入 "$tmp/entry.json" 与 "$tmp/omitted.md"
python3 -B .agents/skills/release/scripts/release.py submit \
  --entry "$tmp/entry.json" \
  --omitted "$tmp/omitted.md"
rm -rf "$tmp"
```

如果用户只想先预览差异和 PR 正文而不推送，追加 `--dry-run`。

`submit` 会在临时 worktree 中按顺序完成：

1. 基于 `origin/main`（若 `origin/release/<version>` 已有打开中的 PR，则基于该分支增量更新）写入 `backend/internal/upgrade/releases.json`，保留所有历史条目。
2. 执行结构校验：规范 SemVer、严格降序、纯文本约束、无重复文案、历史条目未改动、目标标签尚未存在于 `origin`。
3. 运行 `cd backend && go test ./internal/upgrade` 验证内嵌清单可正常启动。
4. 仅提交 `backend/internal/upgrade/releases.json`（提交信息 `release: vX.Y.Z`），非强制推送至 `origin/release/vX.Y.Z`。
5. 通过 `gh` 创建或更新标题为 `release: vX.Y.Z`、指向 `main` 的 PR，并在退出时清理临时 worktree。

## 4. 汇报与边界

完成后向用户返回 PR 链接、目标版本、提交范围、最终中文更新说明以及需要关注的破坏性变更。

边界约束：

- 不创建或推送 Git 标签，不构建或推送 Docker 镜像，不创建 GitHub Release。这些动作在合并发布 PR 后由发布流水线完成。
- 不向 `CHANGELOG.md` 写入未发布草稿，也不修改除 `backend/internal/upgrade/releases.json` 外的其他文件。
- 不使用 `--force` 推送。如果远端已存在同名 `release/<version>` 分支但没有打开中的 PR，`submit` 会直接报错退出，此时把分支状态报给用户处理。
