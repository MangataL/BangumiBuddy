package web

import (
	"context"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
)

type Interface interface {
	ParseDiscoveryCandidateRSS(ctx context.Context, req discovery.CandidateRSSReq) (subscriber.ParseRSSRsp, error)
	TransferMagnetFiles(ctx context.Context, taskID string, req transfer.MagnetTransferReq) (transfer.MagnetTransferResult, error)
	TransferTorrent(ctx context.Context, hash string) error
	ListBangumis(ctx context.Context, req subscriber.ListBangumiReq) ([]BangumiBase, error)
	ListCleanableSubscriptionIDs(ctx context.Context, req subscriber.ListBangumiReq) ([]string, error)
	GetBangumiTorrents(ctx context.Context, subscriptionID string) ([]Torrent, error)
	GetBangumiEpisodes(ctx context.Context, subscriptionID string) (BangumiEpisodesResp, error)
	DeleteTorrent(ctx context.Context, req DeleteTorrentReq) error
	DeleteSubscription(ctx context.Context, subscriptionID string, deleteFiles bool) error
	GetBangumiTorrentFiles(ctx context.Context, hash string) ([]File, error)
	ListRecentUpdatedTorrents(ctx context.Context, req ListRecentUpdatedTorrentsReq) (ListRecentUpdatedTorrentsResp, error)
	ListMagnetTasks(ctx context.Context, req ListMagnetTasksReq) (ListMagnetTasksResp, error)
	GetMagnetTask(ctx context.Context, taskID string) (MagnetTask, error)
	DeleteMagnetTask(ctx context.Context, taskID string, deleteFiles bool) error
	ListDirs(ctx context.Context, path string) (ListDirsResp, error)
}
