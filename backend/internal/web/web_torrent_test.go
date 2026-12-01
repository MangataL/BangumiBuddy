package web

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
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
