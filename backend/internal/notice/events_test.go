package notice

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/types"
)

type recordedNotices struct {
	Empty
	files     []NoticeSubscriptionTransferredReq
	tasks     []NoticeTaskTransferredReq
	downloads []NoticeDownloadedReq
}

func (n *recordedNotices) NoticeSubscriptionTransferred(_ context.Context, req NoticeSubscriptionTransferredReq) error {
	n.files = append(n.files, req)
	return nil
}

func (n *recordedNotices) NoticeTaskTransferred(_ context.Context, req NoticeTaskTransferredReq) error {
	n.tasks = append(n.tasks, req)
	return nil
}

func (n *recordedNotices) NoticeDownloaded(_ context.Context, req NoticeDownloadedReq) error {
	n.downloads = append(n.downloads, req)
	return nil
}

func TestTransferAndDownloadNoticeGuards(t *testing.T) {
	var bus events.Bus
	n := &recordedNotices{}
	Subscribe(&bus, n)
	ctx := t.Context()
	fail := errors.New("disk full")
	media := &events.Media{Name: "Frieren"}
	file := events.SubscriptionFileProcessed{Media: media, Outcome: events.FileSkippedByPriority}
	bus.SubscriptionFileProcessed.Publish(ctx, file)
	file.Outcome, file.Err = events.FileFailed, fail
	bus.SubscriptionFileProcessed.Publish(ctx, file)
	file.PreviousStatus = types.TorrentStatusTransferredError
	bus.SubscriptionFileProcessed.Publish(ctx, file)
	file.Outcome, file.Err, file.LibraryPath = events.FileTransferred, nil, "library/01.mkv"
	bus.SubscriptionFileProcessed.Publish(ctx, file)
	bus.SubscriptionFileProcessed.Publish(ctx, events.SubscriptionFileProcessed{Outcome: events.FileFailed, Err: fail})
	require.Len(t, n.files, 2)
	require.ErrorIs(t, n.files[0].Error, fail)
	require.Equal(t, file.LibraryPath, n.files[1].MediaFilePath)
	require.NoError(t, n.files[1].Error)

	task := events.MagnetTaskTransferProcessed{Media: media, Transferred: map[string]string{"source": "library"}, Warning: "missing font", Err: fail}
	bus.MagnetTaskTransferProcessed.Publish(ctx, task)
	task.PreviousStatus = types.TorrentStatusTransferredError
	bus.MagnetTaskTransferProcessed.Publish(ctx, task)
	task.Err = nil
	bus.MagnetTaskTransferProcessed.Publish(ctx, task)
	bus.MagnetTaskTransferProcessed.Publish(ctx, events.MagnetTaskTransferProcessed{Err: fail})
	require.Len(t, n.tasks, 2)
	require.Equal(t, task.Transferred, n.tasks[0].MediaFilePaths)
	require.Equal(t, task.Warning, n.tasks[0].Warning)
	require.ErrorIs(t, n.tasks[0].Error, fail)
	require.NoError(t, n.tasks[1].Error)

	for _, status := range []types.TorrentStatus{types.TorrentStatusDownloadPaused, types.TorrentStatusDownloading, types.TorrentStatusDownloadError, types.TorrentStatusDownloaded} {
		bus.TorrentDownloadStatusChanged.Publish(ctx, events.TorrentDownloadStatusChanged{Status: status, Detail: "detail"})
	}
	require.Len(t, n.downloads, 2)
	require.True(t, n.downloads[0].Failed)
	require.Equal(t, "detail", n.downloads[0].FailDetail)
	require.False(t, n.downloads[1].Failed)
}
