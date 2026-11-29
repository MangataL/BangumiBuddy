package mcpoauth

import "slices"

const (
	LibraryRead   = "library:read"
	LibraryWrite  = "library:write"
	InstanceAdmin = "instance:admin"
)

// Tools keep their original capability IDs so existing grants retain their exact access.
const (
	SubscriptionRead    = "subscriptions:read"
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
	Scope        string `json:"scope"`
	Label        string `json:"label"`
	Description  string `json:"description"`
	capabilities []string
}

var permissions = []permission{
	{
		Scope: LibraryRead, Label: "查看番剧与媒体",
		Description:  "查找番剧，查看订阅、下载任务和文件路径，预览洗版和字幕匹配，查看刮削任务与字体索引。",
		capabilities: []string{SubscriptionRead, DiscoveryRead, SubscriptionDetails, DownloadRead, MediaRead},
	},
	{
		Scope: LibraryWrite, Label: "管理订阅与媒体",
		Description:  "管理订阅、下载和媒体文件，处理字幕、刮削和字体索引。删除订阅、种子、磁力任务或执行洗版时，可能永久删除原始文件和已入库文件。",
		capabilities: []string{SubscriptionWrite, DownloadWrite, MediaWrite, DeleteFiles},
	},
	{
		Scope: InstanceAdmin, Label: "管理实例",
		Description:  "查看和修改实例设置，包括凭据、媒体路径和自动洗版。可读取日志、浏览服务器目录并检查 qBittorrent 连接。",
		capabilities: []string{SettingsRead, SettingsWrite, SystemRead},
	},
}

// SupportedScopes lists the public scopes for new authorization requests and discovery.
func SupportedScopes() []string {
	scopes := make([]string, 0, len(permissions))
	for _, p := range permissions {
		scopes = append(scopes, p.Scope)
	}
	return scopes
}

// GrantScopes also includes scopes on tokens and signed consent tickets issued before grouping.
func GrantScopes() []string {
	scopes := SupportedScopes()
	for _, p := range permissions {
		scopes = append(scopes, p.capabilities...)
	}
	return scopes
}

func ScopeForCapability(capability string) string {
	for _, p := range permissions {
		if slices.Contains(p.capabilities, capability) {
			return p.Scope
		}
	}
	return ""
}
