package mcpoauth

// Scope retains the original subscription-summary grant.
const (
	Scope               = "subscriptions:read"
	DiscoveryRead       = "discovery:read"
	SubscriptionDetails = "subscriptions:details"
	SubscriptionWrite   = "subscriptions:write"
	DownloadRead        = "downloads:read"
	DownloadWrite       = "downloads:write"
	MediaRead           = "media:read"
	MediaWrite          = "media:write"
	DeleteFiles         = "library:delete"
	SettingsRead        = "settings:read"
	SettingsWrite       = "settings:write"
	SystemRead          = "system:read"
)

type permission struct {
	Scope       string `json:"scope"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

var permissions = []permission{
	{Scope, "查看订阅摘要", "查看订阅的番名、季数、启用状态、字幕组和优先级。"},
	{DiscoveryRead, "查找番剧", "查询蜜柑番剧、字幕组及已有订阅标记，搜索 TMDB 元数据。"},
	{SubscriptionDetails, "查看订阅详情", "读取剧集、种子、匹配记录和订阅规则，解析并预览 RSS。"},
	{SubscriptionWrite, "管理订阅", "创建或修改订阅，更改 RSS 条目的处理状态。启用订阅后可自动下载。"},
	{DownloadRead, "查看下载", "查看种子、磁力任务、文件名和路径。"},
	{DownloadWrite, "管理下载和转移", "触发订阅下载，创建、初始化或更新磁力任务，将文件转入媒体库。"},
	{MediaRead, "查看媒体维护信息", "预览洗版和字幕匹配，查看刮削任务、字体和索引。"},
	{MediaWrite, "维护媒体库", "复制、覆盖或移动任务字幕，运行刮削任务，重建字体索引。"},
	{DeleteFiles, "删除任务和媒体文件", "删除订阅、种子或磁力任务，执行洗版。相关操作可能永久删除源文件或已入库文件。"},
	{SettingsRead, "查看实例配置", "读取下载、订阅、转移、通知等组件的配置。"},
	{SettingsWrite, "修改实例配置", "修改服务地址、凭据和媒体路径，也能启用自动洗版，影响整个实例。"},
	{SystemRead, "查看运行环境", "读取日志，浏览服务器目录，检查 qBittorrent 连接。"},
}

func SupportedScopes() []string {
	scopes := make([]string, 0, len(permissions))
	for _, p := range permissions {
		scopes = append(scopes, p.Scope)
	}
	return scopes
}
