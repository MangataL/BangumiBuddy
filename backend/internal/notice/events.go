package notice

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/types"
)

func Subscribe(bus *events.Bus, notifier Notifier) {
	h := eventHandler{notifier}
	bus.SubscriptionFileProcessed.Subscribe(h.subscriptionFile)
	bus.MagnetTaskTransferProcessed.Subscribe(h.magnetTask)
	bus.RSSDownloadSubmissionFinished.Subscribe(h.rssDownload)
	bus.TorrentDownloadStatusChanged.Subscribe(h.downloadStatus)
	bus.WashRunFinished.Subscribe(h.washRun)
}

type eventHandler struct{ Notifier }

func (h eventHandler) subscriptionFile(ctx context.Context, e events.SubscriptionFileProcessed) error {
	if e.Media == nil || e.Outcome == events.FileSkippedByPriority ||
		(e.Outcome == events.FileFailed && e.PreviousStatus == types.TorrentStatusTransferredError) {
		return nil
	}
	return h.NoticeSubscriptionTransferred(ctx, NoticeSubscriptionTransferredReq{
		RSSGUID: e.RSSGUID, FileName: e.FileName, MediaFilePath: e.LibraryPath, Error: e.Err,
		BangumiName: e.Media.Name, Season: e.Media.Season, ReleaseGroup: e.Media.ReleaseGroup, Poster: e.Media.PosterURL,
	})
}

func (h eventHandler) magnetTask(ctx context.Context, e events.MagnetTaskTransferProcessed) error {
	if e.Media == nil || (e.Err != nil && e.PreviousStatus == types.TorrentStatusTransferredError) {
		return nil
	}
	return h.NoticeTaskTransferred(ctx, NoticeTaskTransferredReq{
		BangumiName: e.Media.Name, TorrentName: e.TorrentName, Error: e.Err, Warning: e.Warning, MediaFilePaths: e.Transferred,
	})
}

func (h eventHandler) rssDownload(ctx context.Context, e events.RSSDownloadSubmissionFinished) error {
	return h.NoticeSubscriptionUpdated(ctx, NoticeSubscriptionUpdatedReq{
		BangumiName: e.Media.Name, Season: e.Media.Season, ReleaseGroup: e.Media.ReleaseGroup,
		RSSGUID: e.RSSGUID, Poster: e.Media.PosterURL, Error: e.Err,
	})
}

func (h eventHandler) downloadStatus(ctx context.Context, e events.TorrentDownloadStatusChanged) error {
	if e.Status != types.TorrentStatusDownloadError && e.Status != types.TorrentStatusDownloaded {
		return nil
	}
	return h.NoticeDownloaded(ctx, NoticeDownloadedReq{
		RSSGUID: e.RSSGUID, TorrentName: e.TorrentName, Failed: e.Status == types.TorrentStatusDownloadError,
		FailDetail: e.Detail, Cost: e.Cost, Size: e.Size,
	})
}

func (h eventHandler) washRun(ctx context.Context, e events.WashRunFinished) error {
	// 整个订阅已删除时，通知只列订阅。部分删除时逐个列出种子。
	deletedSubscriptions := make(map[string]bool)
	for _, item := range e.Deleted {
		if item.TargetType == events.WashTargetSubscription {
			deletedSubscriptions[item.SubscriptionID] = true
		}
	}
	req := NoticeWashedReq{Mode: string(e.Mode), Trigger: string(e.Trigger)}
	for _, item := range e.Deleted {
		if item.TargetType == events.WashTargetTorrent && deletedSubscriptions[item.SubscriptionID] {
			continue
		}
		req.Deleted = append(req.Deleted, WashDeletedItem{
			BangumiName: item.BangumiName, Season: item.Season, ReleaseGroup: item.ReleaseGroup,
			TargetName: item.TargetName, TargetType: string(item.TargetType), Reason: item.Reason,
		})
	}
	if len(e.Failures) > 0 {
		lines := make([]string, 0, len(e.Failures))
		for _, f := range e.Failures {
			lines = append(lines, fmt.Sprintf("%s: %s", f.Name, f.Error))
		}
		req.Error = errors.New(strings.Join(lines, "\n"))
	}
	return h.NoticeWashed(ctx, req)
}
