package mcpoauth

const (
	LibraryRead   = "library:read"
	LibraryWrite  = "library:write"
	InstanceAdmin = "instance:admin"
)

type permission struct {
	Scope       string `json:"scope"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

var permissions = []permission{
	{
		Scope: LibraryRead, Label: "查看番剧与媒体",
		Description: "查找番剧，查看订阅、下载任务和文件路径，预览洗版和字幕匹配，查看刮削任务与字体索引。",
	},
	{
		Scope: LibraryWrite, Label: "管理订阅与媒体",
		Description: "管理订阅、下载和媒体文件，处理字幕、刮削和字体索引。删除订阅、种子、磁力任务或执行洗版时，可能永久删除原始文件和已入库文件。",
	},
	{
		Scope: InstanceAdmin, Label: "管理实例",
		Description: "查看和修改实例设置，包括凭据、媒体路径和自动洗版。可读取日志、浏览服务器目录并检查 qBittorrent 连接。",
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
