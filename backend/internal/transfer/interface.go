package transfer

import (
	"context"
)

type Interface interface {
	Transfer(ctx context.Context, hash string) error
	// DeleteTransferFile 删除转移文件
	DeleteTransferFile(ctx context.Context, filePath string) error
	// GetTransferFile 获取转移文件，返回完整文件路径，如果文件不存在，返回 ErrTransferFileNotFound
	GetTransferFile(ctx context.Context, filePath string) (string, error)
	// ListSubscriptionFiles 按源文件路径返回订阅当前持有的转移记录。
	ListSubscriptionFiles(ctx context.Context, subscriptionID string) (map[string]FileTransferred, error)
	// DeleteTransferCache 删除转移缓存
	DeleteTransferCache(ctx context.Context, req DeleteFileTransferredReq) error
}
