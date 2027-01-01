package repository

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/magnet"
)

func TestListSummarySkipsManifestDecoding(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"))
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	repo := New(db)
	row := taskSchema{TaskID: "task", TorrentHash: "hash", TorrentName: "name", Size: 10,
		MagnetLink: "magnet:example", TorrentFiles: "invalid JSON"}
	require.NoError(t, db.Create(&row).Error)
	tasks, total, err := repo.ListTasks(t.Context(), magnet.ListTasksReq{SummaryOnly: true})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Len(t, tasks, 1)
	require.Equal(t, row.TorrentName, tasks[0].Torrent.Name)
	require.Equal(t, row.TorrentHash, tasks[0].Torrent.Hash)
	require.Equal(t, row.Size, tasks[0].Torrent.Size)
	require.Empty(t, tasks[0].MagnetLink)
	require.Nil(t, tasks[0].Torrent.Files)
	_, _, err = repo.ListTasks(t.Context(), magnet.ListTasksReq{})
	require.ErrorContains(t, err, "反序列化种子文件失败")
	_, err = repo.GetTask(t.Context(), row.TaskID)
	require.ErrorContains(t, err, "反序列化种子文件失败")
}
