# 磁力任务与转移

## Sub-features

添加磁力任务、确认媒体和集号、下载状态同步、手动转移、失败后重试，以及任务详情中的文件路径与警告。

## How to get to it (user POV)

进入 `/download` 点「添加磁力任务」，确认下载文件；下载完成后可从任务列表或详情点击「转移文件」。

## Driving it with verify.py

`verify.py subtitles` 从 `POST /magnets` 创建任务，使用返回的任务 ID 调用 `PUT /magnets/{id}` 确认开始下载。下载器同步后，通过 `POST /torrents/{hash}/transfer` 转移，通过 `GET /magnets/{id}` 重读状态和实际链接。确认入库视频与源视频指向同一文件，原字幕和生成的轨道均有正确的文件名。重试成功后警告应消失。对照 `actions.jsonl` 和 `library-files.json` 核查。

## Gotchas

详情可以先显示下载器的实时完成状态，后台稍后才把完整文件列表写入 SQLite。驱动只读等待这个前置条件。样例下载器提供本地种子状态与文件列表。真实 qBittorrent 鉴权、BT 下载、通知服务送达或列表与详情按钮是否响应，需分别用相应的外部实例或浏览器验收。

## 本地上传字幕并同步到媒体库

用 `verify.py serve` 启动隔离实例，初始化字体索引，确认字幕子集化已开启。创建并确认样例磁力任务，等 SQLite 持久化 `downloaded` 和 `Show.01.mkv`。在下载目录预置 `Show.01.tc.srt`，以便验证覆盖提示。

1. 在 Chrome 打开「磁力下载」→ 样例任务详情 →「转移字幕」。默认显示「本地上传」，单目录任务自动选中根目录。保存 `01-upload-tab.png`。
2. 从上传控件选择 `ep01.sc.ass` 和 `ep01.tc.srt`，点击「生成预览」。两条字幕都匹配 `Show.01.mkv`。SRT 显示「将覆盖已有字幕」，「同时同步到媒体库」默认勾选，页面没有「保留原字幕」。保存 `02-preview.png`。
3. 点击「确认转移」，确认浏览器先调用 `/magnets/{id}/subtitles/upload` 写入两条字幕，再调用 `/magnets/{id}/transfer` 同步一个视频。保存显示成功提示的 `03-after-sync.png`，核对两处字幕内容、`0644` 权限和[入库 ASS 子集附件](subtitles.md#本地上传-ass-的入库子集)。本路径的请求和落盘证据为 `web-ui-and-http.json`、`web-files.json`。

## MCP 预览并上传字幕

在另一个 `verify.py serve` 实例配置 HTTPS `MCP_PUBLIC_URL`，客户端通过回环 HTTP 发送匹配的 `Host`。确认样例任务已下载并落库，在下载目录放一条同名旧字幕。动态注册 OAuth 客户端，以 S256 PKCE 发起授权，通过 WebUI 登录接口取得会话 Bearer，经同意 API 授予 `library:read library:write` 后交换 MCP access token。

1. 在 `/mcp` 通过 Streamable HTTP 执行 `initialize`、`notifications/initialized` 和 `tools/list`，确认列表中有 `preview_subtitle_matches` 和 `upload_subtitles`。给预览工具传 `taskID` 和两个 `subtitleFileNames`，逐项核对 `targetRelPath`、`mediaFilePath` 和目标存在性。已有文件返回 `targetExists: true`，新路径可省略该字段。
2. 一条 SRT 用 UTF-8 `content`，另一条带 BOM 的 SRT 用 `contentBase64`，设置 `syncToLibrary: true`。应返回 `successCount: 2`、`sync.status: "synced"`。比对两处字幕字节与输入一致，权限为 `0644`。
3. 分别传入 `http://subs.example.com/a.ass` 和 `https://127.0.0.1/a.ass`。两次均应返回 MCP 工具错误，下载目录和媒体库文件清单、权限、摘要及修改时间均保持一致。保存 `mcp-oauth-and-rpc.json` 和 `mcp-files.json`，隐藏 Bearer、授权码和同意票据。

## 已入库磁力任务补下载

用隔离实例和可分批更新文件优先级、进度的 qB 样例服务。启用自动转移、硬链接和字幕子集化。准备两集视频、第一集同名的两条 ASS、一条 SRT、一个 FLAC 和含缺失字体的压缩包。样例服务与下载目录需要同步更新，默认的静态样例不能直接模拟分批完成。

1. 只选第一集，等详情 `GET /magnets/{id}` 返回 `transferred`，`completedFiles` 只有该视频。记录媒体库视频的 inode。只改字幕组并保存，确认 qB 文件优先级不变。
2. 在「磁力下载」打开任务详情，补勾附件，确认「更新」变成「更新并补下载」，提交并核对成功提示。通过同一任务的 `PUT /magnets/{id}` 补选其余字幕、音轨和第二集，暂不选字体。下载中仍能看到原视频的完成记录，第二集尚未入库。可在此时重启隔离实例，使用原库重新登录并确认继续下载。
3. 放入新增文件，令样例服务报告下载完成。严格模式应为 `transferredError` 并列出缺失字体。另起实例开启忽略缺字，状态应为 `transferred` 且有缺字警告，媒体库已有原字幕。
4. 补选字体包。分别验证由应用请求下载 ZIP，以及 qB 已手动下载好 `[Fonts].7z` 后在应用中勾选并更新。后者不应重复设置已有优先级。等待 `transferred`，核对详情有七项已完成文件且警告清空。首集视频 inode 不变，第二集、字幕和音轨与下载目录同源，两个 ASS 子集均已生成。使用 `render_proof.py` 对比三帧和另一条字幕，参考画面的差异像素应为零。
5. 可在第二步提交前让样例 qB 返回空文件列表。请求应失败，旧选择、完成清单和转移状态不变。恢复列表并重试成功后，取消已入库文件的勾选，确认原媒体库文件均保留。核对 `actions.jsonl`、`links.json` 和 `render.json`。
6. 用每项 100 B 的样例核对总大小。首集入库后为 100 B，补勾一条尚未下载的字幕，列表应显示 `50%` 和 `100 B / 200 B`，详情为 200 B。补选到六项并重启，核对列表、详情的 `torrent.size` 和 SQLite 的 `magnet_tasks.size` 均为 600。qB 已手动补齐的字体包只计一次，转移后为 700 B。另用不同大小的文件复测，确保大于 4 GiB 的总数也等于已选文件字节数之和。
