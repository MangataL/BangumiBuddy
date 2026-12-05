package transfer

import (
	"context"
)

type Interface interface {
	Transfer(ctx context.Context, hash string) error
	TransferMagnetFiles(ctx context.Context, taskID string, req MagnetTransferReq) (MagnetTransferResult, error)
	// DeleteByOriginFile 按下载源路径安全删除仍归该源所有的媒体库文件及孤儿附属文件。
	DeleteByOriginFile(ctx context.Context, originFile string) error
	// GetTransferFile 获取转移文件，返回完整文件路径，如果文件不存在，返回 ErrFileTransferredNotFound
	GetTransferFile(ctx context.Context, filePath string) (string, error)
	// ListTransferFiles 列出已转移的文件记录
	ListTransferFiles(ctx context.Context, req ListFileTransferredReq) ([]FileTransferred, error)
	// DeleteTransferCache 删除转移缓存
	DeleteTransferCache(ctx context.Context, req DeleteFileTransferredReq) error
}
