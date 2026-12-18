# 字体库

## Sub-features

空库、增量同步（基于 `(dev, ino, size, mod_time)` 指纹跳过未变文件、同盘移动/重命名更新路径、同名副本收敛与删后补位）与强制重建（`?force=true`）；多语言名称与同一家族按样式选字型；转移时从种子自动硬链接收录未收录字体到 `<FONT_DIR>/collected/`（跨盘回退复制）；WebUI/HTTP 与 MCP 手动上传/导入单字体与压缩包到 `<FONT_DIR>/uploaded/`；MCP 只读缺失字体检测（`check_subtitle_missing_fonts`，不提供 WebUI 入口）；升级旧库时对受影响用户的一次性提示。

## How to get to it (user POV)

- 进入 `/settings` → 工具设置 → 字体库：空库时点「初始化」，初始化后提供「上传字体」「同步」（增量）与「重建」（强制全量）。
- 磁力或订阅转移包含 `Fonts/` 或字体压缩包的种子时，未收录字体自动硬链接到字体库 `collected/` 并即时写入索引。
- MCP 客户端可通过 `check_subtitle_missing_fonts`（`library:read`）、`import_fonts`（`library:write`，支持 `sourcePath`、Base64 完整中文字体与公网 HTTPS 直链）和 `rebuild_font_index`（`library:write`，支持 `force`）完成缺字检测与补齐。
- 已有旧索引的用户登录后会收到重建提示。

## Driving it with verify.py

在手动实例读取空库状态，依次验证增量同步、同盘重命名、删除、强制重建与文件上传：

```sh
python "$driver" api "$session" GET /subtitle/meta-sets/stats
python "$driver" api "$session" POST /subtitle/meta-sets
python "$driver" api "$session" POST '/subtitle/meta-sets?force=true'
python "$driver" api "$session" GET '/subtitle/meta-sets/fonts?page=1&page_size=10'
python "$driver" api "$session" GET /subtitle/meta-sets/stats
```

- **增量同步**：首次同步返回 `{added, updated, removed, unchanged, failed, total}`；无改动再次同步 `unchanged == total`；同盘移动/重命名保留 inode 并返回 `updated: 1`；删除后返回 `removed: 1`；`?force=true` 全量重建。
- **种子自动硬链接入库**：对含 `Fonts/` 或字体压缩包的种子执行真实转移后，校验 `<FONT_DIR>/collected/` 目标与源文件的 `(st_dev, st_ino)` 一致、删除源文件后仍完整可读，且 `GET /subtitle/meta-sets/fonts` 立即可见。
- **手动上传**：通过 WebUI 上传弹窗或 `POST /apis/v1/subtitle/meta-sets/fonts`（`multipart/form-data`，字段 `files`）上传单字体与压缩包（`.zip`/`.tar.gz` 等），确认有效字体入库、`failedDetails` 保留压缩包内相对路径、重复导入被跳过。
- **MCP 链路**：经真实 OAuth 获取 `library:read` / `library:write` / `instance:admin` 令牌，调用 `check_subtitle_missing_fonts`（含内联 ASS 与种子只读叠加，验证下载目录无写入）、`import_fonts`（含完整大体积中文字体 Base64）与 `rebuild_font_index`，并验证按 scope 分层请求体上限（`instance:admin` 4MiB、`library:read` ~15.3MiB、`library:write` ~270.7MiB）。
- 日文别名与粗斜体是否可用，继续跑[实际渲染](subtitles.md)。

## Gotchas

- 空库无法验证升级提醒。该旅程需要一份由旧版本建立的非空索引、可重新扫描的原字体和独立浏览器配置。保留首次提示、同一浏览器再次打开页面的结果、重建后的统计；另用空库验证不会误提示。
- 完整中文字体经 MCP `import_fonts` 的 `contentBase64` 上传时体积会膨胀约 4/3（如 13.8MB 字体约 18.4MB JSON），反向代理也需放行对应请求体大小。
- 注意 `verify.py subtitles` 对下载目录 `.subset.*.ass` 的旧断言落后于直接原子写入媒体库的实现；验收像素回归时以媒体库实际入库 `.subset.*.ass` 为准进行 libass 渲染与负对照。
