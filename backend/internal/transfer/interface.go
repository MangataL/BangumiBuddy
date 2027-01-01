package transfer

import (
	"context"
)

type Interface interface {
	Transfer(ctx context.Context, hash string) error
	TransferMagnetFiles(ctx context.Context, taskID string, req MagnetTransferReq) (MagnetTransferResult, error)
	// DeleteByOriginFile 按下载源路径安全删除仍归该源所有的媒体库文件及孤儿附属文件。
	DeleteByOriginFile(ctx context.Context, originFile string) error
	// ListTransferFiles 列出已转移的文件记录
	ListTransferFiles(ctx context.Context, req ListFileTransferredReq) ([]FileTransferred, error)
	// VisitActiveSources 逐条读取有效转移记录的源路径、番剧名和季度。回调期间不再访问数据库。
	VisitActiveSources(ctx context.Context, visit func(FileTransferred)) error
	// DeleteTransferCache 删除转移缓存
	DeleteTransferCache(ctx context.Context, req DeleteFileTransferredReq) error
}
