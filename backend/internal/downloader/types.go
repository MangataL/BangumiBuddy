package downloader

import (
	"time"

	"github.com/MangataL/BangumiBuddy/internal/types"
)

// DownloadReq 下载请求参数
type DownloadReq struct {
	TorrentLink    string       // 种子链接
	Hash           string       // 种子哈希值
	SavePath       string       // 保存路径
	SubscriptionID string       // 订阅ID，通过订阅下载的会设置这个字段
	TaskID         string       // 任务ID，直接下载的会设置这个字段
	DownloadType   DownloadType // 下载类型
	RSSGUID        string       // 标记是哪个RSS项
	RSSPublishedAt *time.Time
	NotStart       bool // 是否不启动下载
}

// DownloadType 下载类型
type DownloadType string

const (
	DownloadTypeTV    DownloadType = "tv"
	DownloadTypeMovie DownloadType = "movie"
)

// DownloadStatus 下载状态信息
type DownloadStatus struct {
	Hash          string        // 种子哈希值
	Name          string        // 种子名称
	SavePath      string        // 保存路径
	Progress      float64       // 下载进度，0-1
	DownloadSpeed int64         // 下载速度，单位 bytes/s
	Status        TorrentStatus // 下载状态，如downloading, completed等
	Error         string        // 错误信息，如果有的话
	Cost          time.Duration // 下载耗时
	Size          int64         // 种子大小，单位 bytes
}

type SupplementResult struct {
	Ready        bool  // 本次补选的文件是否均已下载完成
	SelectedSize int64 // 补选后所有已选文件的总字节数
}

// TorrentFileSelection 种子文件下载选择
type TorrentFileSelection struct {
	FileName string // 文件名
	Download bool   // 是否下载
}

// TorrentFilter 种子过滤条件
type TorrentFilter struct {
	Hashes          []string        // 按种子哈希过滤
	Statuses        []TorrentStatus // 状态过滤
	SubscriptionID  string          // 按订阅ID过滤
	SubscriptionIDs []string        // 按多个订阅ID过滤
	TaskID          string          // 按任务ID过滤
	Page            types.Page      // 分页
	StartTime       time.Time       // 按创建时间过滤
	EndTime         time.Time       // 按更新时间过滤
	Order           types.Order     // 排序
	MagnetTask      *bool           // 是否是磁力任务
}

// Torrent 种子文件
type Torrent struct {
	Hash           string        // 哈希值
	Name           string        // 种子名称
	Path           string        // 文件路径
	Status         TorrentStatus // 种子状态
	StatusDetail   string        // 种子状态详情，一般用于存储错误信息
	SubscriptionID string        // 订阅ID，通过订阅下载的会设置这个字段
	TaskID         string        // 任务ID，直接下载的会设置这个字段
	TransferType   string        // 转移类型，用于获取转移文件
	RSSGUID        string        // 标记是哪个RSS项
	RSSPublishedAt *time.Time
	CreatedAt      time.Time // 创建时间
	UpdatedAt      time.Time // 更新时间
	FileNames      []string  // 种子文件名
}

// TorrentState 是轮询和磁力列表使用的本地状态，不包含文件清单。
type TorrentState struct {
	Hash         string
	TaskID       string
	Status       TorrentStatus
	StatusDetail string
	HasFiles     bool
}

func (t Torrent) State() TorrentState {
	return TorrentState{
		Hash: t.Hash, TaskID: t.TaskID, Status: t.Status,
		StatusDetail: t.StatusDetail, HasFiles: len(t.FileNames) > 0,
	}
}

type TorrentStatus = types.TorrentStatus

const (
	TorrentStatusDownloading      = types.TorrentStatusDownloading
	TorrentStatusDownloadPaused   = types.TorrentStatusDownloadPaused
	TorrentStatusDownloadError    = types.TorrentStatusDownloadError
	TorrentStatusDownloaded       = types.TorrentStatusDownloaded
	TorrentStatusTransferred      = types.TorrentStatusTransferred
	TorrentStatusTransferredError = types.TorrentStatusTransferredError
)

type SubscriptionTorrentSummary struct {
	Count int
	Names []string
}

// TransferAttemptedStatuses 返回经过转移处理的种子状态。
func TransferAttemptedStatuses() []TorrentStatus {
	return []TorrentStatus{TorrentStatusTransferred, TorrentStatusTransferredError}
}

// ParseTorrentRsp 解析种子响应
type ParseTorrentRsp struct {
	Hash      string
	Name      string
	FileNames []string
}
