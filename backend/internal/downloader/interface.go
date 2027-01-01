package downloader

import "context"

//go:generate mockgen -destination interface_mock.go -source $GOFILE -package $GOPACKAGE

// Interface 下载器接口，负责执行下载任务
type Interface interface {
	// Download 下载种子文件
	// req 包含下载所需的信息，如种子链接、保存路径等
	Download(ctx context.Context, req DownloadReq) error

	// GetDownloadStatuses 批量获取下载任务状态
	// 如果 hashes 为空，则返回所有下载任务的状态
	GetDownloadStatuses(ctx context.Context, hashes []string) ([]DownloadStatus, error)

	// GetTorrentFileNames 获取种子文件内容
	GetTorrentFileNames(ctx context.Context, hash string) ([]string, error)

	// SetTorrentFilePriorities 设置种子文件下载选择
	SetTorrentFilePriorities(ctx context.Context, hash string, files []TorrentFileSelection) error

	// SupplementTorrent 只追加下载指定文件，返回本批就绪状态及补选后的总大小。
	SupplementTorrent(ctx context.Context, hash string, names []string) (SupplementResult, error)

	// DeleteTorrentOrCleanup 删除下载任务、原始文件和种子记录。
	DeleteTorrentOrCleanup(ctx context.Context, torrent Torrent) error

	// ContinueDownload 继续下载种子文件
	ContinueDownload(ctx context.Context, hash string) error
}

type Closer interface {
	Close()
}

// TorrentOperator 种子文件操作接口，负责管理种子文件的元数据和状态
type TorrentOperator interface {
	// Save 保存种子文件信息
	Save(ctx context.Context, torrent Torrent) error

	// SetTorrentStatus 设置种子文件状态
	SetTorrentStatus(ctx context.Context, hash string, status TorrentStatus, detail string, opts *SetTorrentStatusOptions) error

	// Get 获取种子文件信息
	Get(ctx context.Context, hash string) (Torrent, error)

	// List 列出所有种子文件
	// filter 可以指定过滤条件，如状态、番剧名等
	List(ctx context.Context, filter TorrentFilter) ([]Torrent, int, error)

	// ListStates 只查询本地状态和清单是否就绪，避免读取并解析所有文件名。
	ListStates(ctx context.Context, filter TorrentFilter) ([]TorrentState, error)

	// UniqueTorrentHashes 仅当忽略大小写后全库唯一时，返回小写哈希对应的原始键。
	UniqueTorrentHashes(ctx context.Context, hashes []string) (map[string]string, error)

	// VisitTransferredFiles 逐条读取已转移种子的订阅 ID、下载路径与文件清单。回调期间不再访问数据库。
	VisitTransferredFiles(ctx context.Context, subscriptionIDs []string, visit func(Torrent)) error

	// SummarizeTransferAttemptedSubscriptions 只返回普通种子都经过转移处理的订阅及其种子数量，包括零种子订阅。
	SummarizeTransferAttemptedSubscriptions(ctx context.Context, subscriptionIDs []string, includeNames bool) (map[string]SubscriptionTorrentSummary, error)

	// Delete 删除种子文件
	Delete(ctx context.Context, hash string) error

	// DeleteBySubscriptionID 删除种子文件
	DeleteBySubscriptionID(ctx context.Context, subscriptionID string) error

	// DeleteByTaskID 删除种子文件
	DeleteByTaskID(ctx context.Context, taskID string) error
}

// SetTorrentStatusOptions 设置种子文件状态选项
type SetTorrentStatusOptions struct {
	TransferType string
	FileNames    []string
}
