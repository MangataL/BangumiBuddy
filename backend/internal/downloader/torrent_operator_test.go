package downloader

import (
	"testing"
	"time"

	sqlitedriver "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTorrentOperatorListBySubscriptionIDs(t *testing.T) {
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	op := NewTorrentOperator(db)
	ctx := t.Context()

	require.NoError(t, op.Save(ctx, Torrent{Hash: "h1", SubscriptionID: "sub-1", Name: "t1", Status: TorrentStatusTransferred}))
	require.NoError(t, op.Save(ctx, Torrent{Hash: "h2", SubscriptionID: "sub-2", Name: "t2", Status: TorrentStatusTransferred}))
	require.NoError(t, op.Save(ctx, Torrent{Hash: "h3", SubscriptionID: "sub-3", Name: "t3", Status: TorrentStatusTransferred}))

	torrents, total, err := op.List(ctx, TorrentFilter{
		SubscriptionIDs: []string{"sub-1", "sub-3"},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	require.Len(t, torrents, 2)
	assert.ElementsMatch(t, []string{"h1", "h3"}, []string{torrents[0].Hash, torrents[1].Hash})

	require.NoError(t, op.Save(ctx, Torrent{Hash: "h-task", TaskID: "task-1", Name: "t-task", Status: TorrentStatusDownloaded}))
	isMagnet := true
	notMagnet := false
	now := time.Now()
	taskList, taskTotal, err := op.List(ctx, TorrentFilter{
		Statuses:   []TorrentStatus{TorrentStatusDownloaded},
		TaskID:     "task-1",
		StartTime:  now.Add(-time.Hour),
		EndTime:    now.Add(time.Hour),
		MagnetTask: &isMagnet,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, taskTotal)
	require.Len(t, taskList, 1)

	subList, subTotal, err := op.List(ctx, TorrentFilter{
		SubscriptionID: "sub-2",
		MagnetTask:     &notMagnet,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, subTotal)
	require.Len(t, subList, 1)

	require.NoError(t, op.Save(ctx, Torrent{
		Hash: "h2-magnet", SubscriptionID: "sub-2", TaskID: "task-2",
	}))
	counts, err := op.SummarizeTransferAttemptedSubscriptions(ctx, []string{"sub-2", "sub-3", "missing"}, true)
	require.NoError(t, err)
	assert.Equal(t, map[string]SubscriptionTorrentSummary{"sub-2": {Count: 1, Names: []string{"t2"}}, "sub-3": {Count: 1, Names: []string{"t3"}}, "missing": {}}, counts)

	counts, err = op.SummarizeTransferAttemptedSubscriptions(ctx, nil, true)
	require.NoError(t, err)
	assert.Empty(t, counts)
}

func TestSummarizeTransferAttemptedSubscriptions(t *testing.T) {
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	op := NewTorrentOperator(db)
	ctx := t.Context()
	statuses := []TorrentStatus{
		TorrentStatusDownloading, TorrentStatusDownloadPaused, TorrentStatusDownloadError,
		TorrentStatusDownloaded, "", "future-status",
	}
	ids := []string{"empty", "processed", "legacy"}
	require.NoError(t, op.Save(ctx, Torrent{Hash: "done", SubscriptionID: "processed", Status: TorrentStatusTransferred}))
	require.NoError(t, op.Save(ctx, Torrent{Hash: "failed", SubscriptionID: "processed", Status: TorrentStatusTransferredError}))
	require.NoError(t, op.Save(ctx, Torrent{Hash: "legacy", SubscriptionID: "legacy"}))
	require.NoError(t, db.Exec("UPDATE torrents SET status = NULL WHERE hash = ?", "legacy").Error)
	for _, status := range statuses {
		id := "sub-" + string(status)
		ids = append(ids, id)
		require.NoError(t, op.Save(ctx, Torrent{Hash: id, SubscriptionID: id, Status: status}))
		require.NoError(t, op.Save(ctx, Torrent{Hash: id + "-done", SubscriptionID: id, Status: TorrentStatusTransferred}))
	}

	counts, err := op.SummarizeTransferAttemptedSubscriptions(ctx, ids, false)
	require.NoError(t, err)
	assert.Equal(t, map[string]SubscriptionTorrentSummary{"empty": {}, "processed": {Count: 2}}, counts)
}

func TestTorrentOperatorRSSPublishedAt(t *testing.T) {
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	op := NewTorrentOperator(db)
	ctx := t.Context()

	t1 := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)

	require.NoError(t, op.Save(ctx, Torrent{
		Hash:           "legacy",
		SubscriptionID: "sub-1",
		Name:           "legacy.mkv",
		Status:         TorrentStatusDownloading,
	}))
	legacyGot, err := op.Get(ctx, "legacy")
	require.NoError(t, err)
	assert.Nil(t, legacyGot.RSSPublishedAt)

	require.NoError(t, op.Save(ctx, Torrent{
		Hash:           "h1",
		SubscriptionID: "sub-1",
		Name:           "ep01.mkv",
		Status:         TorrentStatusDownloading,
		RSSPublishedAt: &t1,
	}))
	got, err := op.Get(ctx, "h1")
	require.NoError(t, err)
	require.NotNil(t, got.RSSPublishedAt)
	assert.True(t, got.RSSPublishedAt.Equal(t1))

	require.NoError(t, op.Save(ctx, Torrent{
		Hash:           "h1",
		SubscriptionID: "sub-1",
		Name:           "ep01-renamed.mkv",
		Status:         TorrentStatusDownloaded,
		RSSPublishedAt: nil,
	}))
	got, err = op.Get(ctx, "h1")
	require.NoError(t, err)
	assert.Equal(t, "ep01-renamed.mkv", got.Name)
	require.NotNil(t, got.RSSPublishedAt)
	assert.True(t, got.RSSPublishedAt.Equal(t1))

	require.NoError(t, op.Save(ctx, Torrent{
		Hash:           "h1",
		SubscriptionID: "sub-1",
		Name:           "ep01-updated.mkv",
		Status:         TorrentStatusDownloaded,
		RSSPublishedAt: &t2,
	}))
	got, err = op.Get(ctx, "h1")
	require.NoError(t, err)
	require.NotNil(t, got.RSSPublishedAt)
	assert.True(t, got.RSSPublishedAt.Equal(t2))
}
