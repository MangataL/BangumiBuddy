package web

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	sqlitedriver "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	transferrepo "github.com/MangataL/BangumiBuddy/internal/transfer/repository"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile/anito"
)

type stubStatusDownloader struct {
	downloader.Interface
	statuses []downloader.DownloadStatus
	err      error
}

func (s *stubStatusDownloader) GetDownloadStatuses(context.Context, []string) ([]downloader.DownloadStatus, error) {
	return s.statuses, s.err
}

func TestBuildWebTorrentLiveStatuses(t *testing.T) {
	bangumi := subscriber.Bangumi{Name: "Frieren", Season: 2}
	downloading := downloader.Torrent{
		Hash:      "h1",
		Name:      "[ANi] Frieren - 03 [1080P].mkv",
		FileNames: []string{"[ANi] Frieren - 03 [1080P].mkv"},
		Status:    downloader.TorrentStatusDownloading,
	}

	dl := &stubStatusDownloader{
		statuses: []downloader.DownloadStatus{{
			Hash:          "h1",
			DownloadSpeed: 1024,
			Progress:      0.5,
			Status:        downloader.TorrentStatusDownloading,
		}},
	}
	w := &Web{downloader: dl, bfParser: anito.NewParser()}

	got, ok, err := w.buildWebTorrent(context.Background(), bangumi, downloading, nil)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(1024), got.DownloadSpeed)
	assert.Equal(t, 0.5, got.Progress)
	assert.Equal(t, 3, got.Episode)
	assert.Equal(t, 2, got.Season)

	dl.statuses = nil
	_, ok, err = w.buildWebTorrent(context.Background(), bangumi, downloading, nil)
	require.NoError(t, err)
	assert.False(t, ok)

	dl.err = errors.New("rpc fail")
	_, ok, err = w.buildWebTorrent(context.Background(), bangumi, downloading, nil)
	require.Error(t, err)
	assert.False(t, ok)
}

type absentTorrentDownloader struct{ downloader.Empty }

func (absentTorrentDownloader) GetDownloadStatuses(context.Context, []string) ([]downloader.DownloadStatus, error) {
	return nil, nil
}

func TestDeleteTorrent(t *testing.T) {
	for _, tc := range []struct {
		name          string
		deleteOrigins bool
	}{
		{"delete origins for absent torrent", true},
		{"delete transferred files only", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			op := downloader.NewTorrentOperator(db)
			records := transferrepo.NewTransferFilesRepo(db)
			w := New(Dependency{
				TorrentOperator: op,
				Downloader: downloader.NewManager(downloader.Dependency{
					Downloader: &absentTorrentDownloader{}, TorrentOperator: op,
				}),
				Transfer: transfer.NewTransfer(transfer.Dependency{TransferFiles: records}),
			})
			torrent := downloader.Torrent{Hash: "episode", Path: t.TempDir(), FileNames: []string{"pack/01.mkv"}}
			origin := filepath.Join(torrent.Path, torrent.FileNames[0])
			target := filepath.Join(t.TempDir(), "Show S01E01.mkv")
			require.NoError(t, os.MkdirAll(filepath.Dir(origin), 0755))
			require.NoError(t, os.WriteFile(origin, []byte("video"), 0644))
			require.NoError(t, os.Link(origin, target))
			require.NoError(t, op.Save(ctx, torrent))
			require.NoError(t, records.Set(ctx, transfer.FileTransferred{OriginFile: origin, NewFile: target}))

			require.NoError(t, w.DeleteTorrent(ctx, DeleteTorrentReq{Hash: torrent.Hash, DeleteOriginFiles: tc.deleteOrigins}))
			assert.NoFileExists(t, target)
			assert.DirExists(t, torrent.Path)
			_, err = op.Get(ctx, torrent.Hash)
			if tc.deleteOrigins {
				assert.ErrorIs(t, err, downloader.ErrTorrentNotFound)
				assert.NoFileExists(t, origin)
				assert.NoDirExists(t, filepath.Dir(origin))
			} else {
				assert.NoError(t, err)
				assert.FileExists(t, origin)
			}
		})
	}
}
