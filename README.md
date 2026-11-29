# BangumiBuddy

<div align="center">

<img src="webui/public/logo.png" alt="Logo" width="200">

**基于 Mikan 计划的智能追番管理系统**

一站式番剧订阅、下载、整理、通知解决方案

[功能特性](#核心功能) | [快速开始](#快速开始) | [详细功能说明](./doc/详细功能说明.md)

</div>

![image](./doc/image/首页.png)

---

## 项目简介

BangumiBuddy 是一个自动化的番剧管理工具，通过 Mikan Project RSS 订阅实现番剧的自动追踪、下载和媒体库整理。支持与 qBittorrent 下载器集成，自动从 **TMDB** 获取元数据，并通过多种通知渠道推送更新状态。

## 核心功能

### 📺 番剧订阅自动化

- 基于 Mikan Project RSS 的自动订阅
- 支持正则表达式过滤规则（包含/排除），并支持跳过下载与重复下载
- 支持订阅多字幕组并设置媒体库优先级覆盖
- 自动集数识别与偏移设置
- 订阅日历视图，一目了然播出时间
- 自动停止订阅功能（完结后自动停止）

### 📥 下载器集成

- 支持集成 qBittorrent 下载器

### 📁 媒体库自动整理

- 支持硬链接和软链接两种转移模式实现保种
- 可自定义媒体库命名格式（番剧/剧场版），方便播放器刮削元数据
- 自动转移字幕和音频文件
- 字幕文件扩展重命名（简繁体命名适配不同媒体软件）
- ASS 字幕自动子集化
- 媒体库 nfo 元数据支持自动补全信息——用于媒体文件入库时 TMDB 元数据不全从而后续需要手动刷新的场景

### 🎯 磁力任务管理

- 手动添加磁力链接下载，用于 BD 资源/剧场版下载
- 灵活的文件选择和入库管理，简单资源自动识别，复杂资源手动界面调整，不再需要在文件系统中手动重命名
- 支持一键转移并重命名其他地方下载的字幕到资源保存目录
- 资源本身自带字体时会自动识别并用作当次子集化的字体库

### 🎬 元数据集成

- 集成 TMDB（The Movie Database）
- 自动获取海报、背景图、简介等信息
- 支持番剧和剧场版元数据搜索

### 🔔 多平台通知

支持三种通知方式：

- **Telegram Bot** - 即时推送到 Telegram
- **Email** - 邮件通知
- **Bark** - iOS 推送通知

可配置的通知节点：

- 订阅更新（新资源发布）
- 下载完成
- 媒体库转移完成
- 错误提醒

### 🌐 现代化 Web 界面

- 基于 React 19 + TypeScript 构建
- 响应式设计，支持移动端访问
- 暗色/亮色主题自动切换
- 直观的可视化配置界面

## 快速开始

### 使用 Docker 命令部署

```bash
docker run -d \
  --name bangumi-buddy \
  --restart unless-stopped \
  -e TZ=Asia/Shanghai \
  -p 6937:6937 \
  -v ./config:/config \
  -v ./data:/data \
  -v /path/to/download:/download \
  -v /path/to/media:/media \
  mangatal/bangumi-buddy:latest
```

请将 `/path/to/download` 和 `/path/to/media` 替换为你实际的下载目录和媒体库目录。各挂载路径的详细说明见下方 [路径挂载说明](#路径挂载说明)。

### 使用 Docker Compose 部署

#### 1. 创建 `docker-compose.yml` 文件

```yaml
version: "3"

services:
  bangumi-buddy:
    image: mangatal/bangumi-buddy:latest
    container_name: bangumi-buddy
    restart: unless-stopped
    environment:
      - TZ=Asia/Shanghai # 设置时区，可根据需要修改
    ports:
      - "6937:6937" # 映射端口，可自定义前面的端口号
    volumes:
      - ./config:/config # 配置文件目录，容器内挂在路径不可变
      - ./data:/data # 数据库和日志目录，容器内挂在路径不可变
      - /path/to/download:/download # 下载目录，可自定义（需与 qBittorrent 一致）
      - /path/to/media:/media # 媒体库目录，可自定义
      - ./xxx/fonts:/data/fonts # 字体库目录，用于字幕的子集化，可选配置，也可以直接复用/data的挂载点
```

#### 2. 启动容器

```bash
docker-compose up -d
```

#### 3. 访问 Web 界面

打开浏览器访问 `http://localhost:6937`

默认账户：

- 用户名：`admin`
- 密码：`admin123`

⚠️ **重要**: 首次登录后请立即修改密码！

### 连接 MCP 客户端

实例管理员在容器环境变量中设置 `MCP_PUBLIC_URL=https://buddy.example.com`，把域名替换为用户访问 BangumiBuddy 的 HTTPS 站点地址，然后重新创建容器。反向代理应将整个站点转发到 BangumiBuddy 并保留原始 `Host`，让客户端能访问 MCP 服务、OAuth 发现端点和网页登录页。未设置此变量时，实例不启用 MCP。

在支持远程 MCP 和 OAuth 自动发现的客户端中添加 Streamable HTTP 服务，地址填写 `https://buddy.example.com/mcp`。首次连接时，在浏览器中用 BangumiBuddy 账号登录，核对客户端和权限后点击“允许读取订阅”。客户端可以通过元数据文档（CIMD）标识自己，也可以动态注册（DCR）。匿名 DCR 每次注册接受一个回调地址，同一来源 IP 每分钟可注册一次。

授权的客户端可以调用 `list_subscriptions` 查看订阅，可按番名模糊搜索，也可按启用状态筛选。这个工具只返回订阅 ID、番名、季、启用状态、字幕组和优先级。直接从浏览器调用时，网页应与用户批准的 OAuth 回调地址同源。

OAuth 注册信息、签名密钥和续期状态保存在主数据库旁的 `<主数据库文件名>.oauth.sqlite`。重建容器时保留原有 `/data` 卷和站点地址，客户端就能继续使用已有授权。

### 路径挂载说明

| 容器路径      | 说明                                                 | 必需 |
| ------------- | ---------------------------------------------------- | ---- |
| `/config`     | 配置文件目录（config.yaml）                          | ✅   |
| `/data`       | 数据库和日志存储                                     | ✅   |
| `/download`   | 下载目录（需与 qBittorrent 一致）                    | ✅   |
| `/media`      | 媒体库输出目录(可选，按需可与下载目录挂载同一父路径) | ⬜   |
| `/data/fonts` | 字幕字体库目录（可选）                               | ⬜   |

**关键注意事项**：

- `download` 路径必须与 qBittorrent 容器挂载的下载路径**完全一致**
- 如果使用硬链接模式，下载目录和媒体库目录必须在同一文件系统上

### 配置 qBittorrent

在 Web 界面的「设置」→「下载器配置」中设置：

- **qBittorrent 地址**: `http://your-qbittorrent-host:8080`
- **用户名**: qBittorrent 的用户名
- **密码**: qBittorrent 的密码

## 使用流程

1. **配置下载器** - 连接 qBittorrent
2. **配置 TMDB** - 设置 TMDB API Token（用于获取元数据）
3. **配置通知**（可选）- 设置 Telegram/Email/Bark
4. **配置转移设置** - 设置媒体库路径和命名格式
5. **添加订阅** - 从 蜜柑计划 获取 RSS 链接
6. **开始使用** - 系统将自动下载和整理番剧

## 许可证

本项目采用 [GNU General Public License v3.0](LICENSE) 许可证。

<div align="center">

如果这个项目对你有帮助，请给一个 ⭐ Star 支持一下！

</div>
