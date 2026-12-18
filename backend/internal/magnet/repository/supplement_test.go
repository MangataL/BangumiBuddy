package repository

import (
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
)

func TestSupplementCommitAndRecovery(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "supplement.db")
	open := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(path))
		require.NoError(t, err)
		conn, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		return db
	}
	db := open()
	torrents := downloader.NewTorrentOperator(db)
	repo := New(db)
	task := magnet.Task{TaskID: "task", Torrent: magnet.Torrent{Hash: "hash", Size: 100, Files: []magnet.TorrentFile{{FileName: "01.ass"}}}}
	require.NoError(t, repo.SaveTask(ctx, task))
	require.NoError(t, torrents.Save(ctx, downloader.Torrent{Hash: "hash", TaskID: "task", Status: downloader.TorrentStatusTransferredError, StatusDetail: "old", FileNames: []string{"01.mkv"}}))
	task.Torrent.Files[0].Download = true
	task.Torrent.Size = 200
	require.NoError(t, db.Exec("CREATE TRIGGER reject_status BEFORE UPDATE ON torrents BEGIN SELECT RAISE(ABORT,'fail'); END").Error)
	require.Error(t, repo.SaveSupplement(ctx, task, downloader.TorrentStatusDownloading, nil))
	before, err := repo.GetTask(ctx, "task")
	require.NoError(t, err)
	require.False(t, before.Torrent.Files[0].Download)
	require.Equal(t, int64(100), before.Torrent.Size)
	require.NoError(t, db.Exec("DROP TRIGGER reject_status").Error)
	require.NoError(t, repo.SaveSupplement(ctx, task, downloader.TorrentStatusDownloading, nil))
	reopened := open()
	after, err := New(reopened).GetTask(ctx, "task")
	require.NoError(t, err)
	require.True(t, after.Torrent.Files[0].Download)
	require.Equal(t, int64(200), after.Torrent.Size)
	state, err := downloader.NewTorrentOperator(reopened).Get(ctx, "hash")
	require.NoError(t, err)
	require.Equal(t, downloader.TorrentStatusDownloading, state.Status)
	require.Empty(t, state.StatusDetail)
	require.Equal(t, []string{"01.mkv"}, state.FileNames)
}
