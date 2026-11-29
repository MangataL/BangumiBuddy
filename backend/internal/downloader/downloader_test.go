package downloader

import (
	"context"
	"errors"
	"testing"
	"time"

	sqlitedriver "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type stubDownloader struct {
	statuses    map[string]DownloadStatus
	statusErr   error
	addErr      error
	setLocErr   error
	nameErr     error
	addedStop   string
	addedSave   string
	updatedPath string
}

func (s *stubDownloader) GetTorrentFileNames(context.Context, string) ([]string, error) {
	return nil, nil
}
func (s *stubDownloader) GetDownloadStatuses(_ context.Context, hashes []string) ([]DownloadStatus, error) {
	if s.statusErr != nil {
		return nil, s.statusErr
	}
	var out []DownloadStatus
	for _, h := range hashes {
		if st, ok := s.statuses[h]; ok {
			out = append(out, st)
		}
	}
	return out, nil
}
func (s *stubDownloader) AddTorrent(_ context.Context, _, savePath, stopCondition string) error {
	s.addedSave = savePath
	s.addedStop = stopCondition
	return s.addErr
}
func (s *stubDownloader) SetLocation(_ context.Context, _, savePath string) error {
	s.updatedPath = savePath
	return s.setLocErr
}
func (s *stubDownloader) GetTorrentName(_ context.Context, hash string) (string, error) {
	if s.nameErr != nil {
		return "", s.nameErr
	}
	return "name-" + hash, nil
}
func (s *stubDownloader) ListTorrentsStatus(context.Context) ([]DownloadStatus, error) {
	return nil, nil
}
func (s *stubDownloader) SetTorrentFilePriorities(context.Context, string, []TorrentFileSelection) error {
	return nil
}
func (s *stubDownloader) DeleteTorrent(context.Context, string) error    { return nil }
func (s *stubDownloader) ContinueDownload(context.Context, string) error { return nil }

func TestManagerDownloadNewAndExisting(t *testing.T) {
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	op := NewTorrentOperator(db)

	dl := &stubDownloader{statuses: map[string]DownloadStatus{}}
	m := &Manager{
		downloader: dl,
		torrentOp:  op,
		config:     Config{TVSavePath: "/tv", MovieSavePath: "/movie"},
	}
	ctx := t.Context()
	pubAt := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)

	// Missing torrent link fails
	err = m.Download(ctx, DownloadReq{Hash: "h-empty"})
	require.Error(t, err)

	// New torrent (NotStart=true)
	require.NoError(t, m.Download(ctx, DownloadReq{
		Hash:           "h-new",
		TorrentLink:    "http://example.com/h-new.torrent",
		SavePath:       "Frieren/Season 1",
		DownloadType:   DownloadTypeTV,
		SubscriptionID: "sub-1",
		RSSGUID:        "guid-1",
		RSSPublishedAt: &pubAt,
		NotStart:       true,
	}))
	assert.Equal(t, "/tv/Frieren/Season 1", dl.addedSave)
	assert.Equal(t, "MetadataReceived", dl.addedStop)
	got, err := op.Get(ctx, "h-new")
	require.NoError(t, err)
	assert.Equal(t, TorrentStatusDownloadPaused, got.Status)
	require.NotNil(t, got.RSSPublishedAt)
	assert.True(t, got.RSSPublishedAt.Equal(pubAt))

	// Existing torrent with download error status updates location and saves status detail
	dl.statuses["h-exist"] = DownloadStatus{
		Hash:   "h-exist",
		Name:   "Exist Show",
		Status: TorrentStatusDownloadError,
		Error:  "disk full",
	}
	require.NoError(t, m.Download(ctx, DownloadReq{
		Hash:           "h-exist",
		SavePath:       "MovieA",
		DownloadType:   DownloadTypeMovie,
		SubscriptionID: "sub-2",
		RSSPublishedAt: &pubAt,
	}))
	assert.Equal(t, "/movie/MovieA", dl.updatedPath)
	got, err = op.Get(ctx, "h-exist")
	require.NoError(t, err)
	assert.Equal(t, TorrentStatusDownloadError, got.Status)
	assert.Equal(t, "disk full", got.StatusDetail)

	// Error propagation paths
	dl.statusErr = errors.New("status err")
	require.Error(t, m.Download(ctx, DownloadReq{Hash: "h-exist"}))
	dl.statusErr = nil

	dl.setLocErr = errors.New("setloc err")
	require.Error(t, m.Download(ctx, DownloadReq{Hash: "h-exist"}))
	dl.setLocErr = nil

	dl.addErr = errors.New("add err")
	require.Error(t, m.addNewTorrent(ctx, DownloadReq{Hash: "h-err", TorrentLink: "http://x"}))
	dl.addErr = nil

	dl.nameErr = errors.New("name err")
	require.Error(t, m.addNewTorrent(ctx, DownloadReq{Hash: "h-err", TorrentLink: "http://x"}))
}
