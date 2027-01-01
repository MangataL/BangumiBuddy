package downloader

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	sqlitedriver "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/events"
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
func (s *stubDownloader) GetCompletedTorrentFileNames(context.Context, string) ([]string, error) {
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
func (s *stubDownloader) ListTorrentsStatus(context.Context, []string) ([]DownloadStatus, error) {
	return nil, nil
}
func (s *stubDownloader) SetTorrentFilePriorities(context.Context, string, []TorrentFileSelection) error {
	return nil
}
func (s *stubDownloader) DeleteTorrent(_ context.Context, hash string) error {
	delete(s.statuses, hash)
	return nil
}
func (s *stubDownloader) ContinueDownload(context.Context, string) error { return nil }

func TestManagerDeleteTorrentOrCleanup(t *testing.T) {
	const hash = "episode"
	setup := func(t *testing.T, torrent Torrent) (*Manager, *stubDownloader) {
		t.Helper()
		db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
		require.NoError(t, err)
		op := NewTorrentOperator(db)
		require.NoError(t, op.Save(t.Context(), torrent))
		dl := &stubDownloader{statuses: make(map[string]DownloadStatus)}
		return NewManager(Dependency{Downloader: dl, TorrentOperator: op}), dl
	}
	writeFile := func(t *testing.T, path string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
		require.NoError(t, os.WriteFile(path, []byte("video"), 0644))
	}

	t.Run("present torrent is removed by downloader", func(t *testing.T) {
		torrent := Torrent{Hash: hash}
		m, dl := setup(t, torrent)
		dl.statuses[hash] = DownloadStatus{Hash: hash}
		require.NoError(t, m.DeleteTorrentOrCleanup(t.Context(), torrent))
		assert.NotContains(t, dl.statuses, hash)
		_, err := m.torrentOp.Get(t.Context(), hash)
		assert.ErrorIs(t, err, ErrTorrentNotFound)
	})

	t.Run("only listed files and their empty parents are removed", func(t *testing.T) {
		base := t.TempDir()
		torrent := Torrent{Hash: hash, Path: base, FileNames: []string{"pack/season/01.mkv", "pack/season/02.mkv", "shared/03.mkv"}}
		m, _ := setup(t, torrent)
		for _, name := range torrent.FileNames {
			writeFile(t, filepath.Join(base, name))
		}
		writeFile(t, filepath.Join(base, "shared", "keep.mkv"))
		require.NoError(t, os.Mkdir(filepath.Join(base, "empty-sibling"), 0755))

		require.NoError(t, m.DeleteTorrentOrCleanup(t.Context(), torrent))
		assert.NoDirExists(t, filepath.Join(base, "pack"))
		assert.NoFileExists(t, filepath.Join(base, "shared", "03.mkv"))
		assert.FileExists(t, filepath.Join(base, "shared", "keep.mkv"))
		assert.DirExists(t, filepath.Join(base, "empty-sibling"))
		assert.DirExists(t, base)
		_, err := m.torrentOp.Get(t.Context(), hash)
		assert.ErrorIs(t, err, ErrTorrentNotFound)
	})

	t.Run("missing files and empty names are skipped", func(t *testing.T) {
		torrent := Torrent{Hash: hash, Path: t.TempDir(), FileNames: []string{"missing.mkv", ""}}
		m, _ := setup(t, torrent)
		require.NoError(t, m.DeleteTorrentOrCleanup(t.Context(), torrent))
		assert.DirExists(t, torrent.Path)
		_, err := m.torrentOp.Get(t.Context(), hash)
		assert.ErrorIs(t, err, ErrTorrentNotFound)
	})

	for _, unsafe := range []string{"../escape.mkv", ".", filepath.Join(t.TempDir(), "absolute.mkv")} {
		t.Run("invalid path "+filepath.Base(unsafe), func(t *testing.T) {
			base := filepath.Join(t.TempDir(), "downloads")
			torrent := Torrent{Hash: hash, Path: base, FileNames: []string{"keep.mkv", unsafe}}
			m, _ := setup(t, torrent)
			keep := filepath.Join(base, "keep.mkv")
			writeFile(t, keep)
			outside := filepath.Join(filepath.Dir(base), "escape.mkv")
			if filepath.IsAbs(unsafe) {
				outside = unsafe
			}
			writeFile(t, outside)

			require.Error(t, m.DeleteTorrentOrCleanup(t.Context(), torrent))
			assert.FileExists(t, outside)
			assert.FileExists(t, keep)
			_, err := m.torrentOp.Get(t.Context(), hash)
			assert.NoError(t, err)
		})
	}

	t.Run("status error preserves files and record", func(t *testing.T) {
		torrent := Torrent{Hash: hash, Path: t.TempDir(), FileNames: []string{"01.mkv"}}
		m, dl := setup(t, torrent)
		dl.statusErr = errors.New("offline")
		path := filepath.Join(torrent.Path, "01.mkv")
		writeFile(t, path)
		require.ErrorIs(t, m.DeleteTorrentOrCleanup(t.Context(), torrent), dl.statusErr)
		assert.FileExists(t, path)
		_, err := m.torrentOp.Get(t.Context(), hash)
		assert.NoError(t, err)
	})

	t.Run("file removal failure keeps the record for retry", func(t *testing.T) {
		torrent := Torrent{Hash: hash, Path: t.TempDir(), FileNames: []string{"01.mkv", "02.mkv"}}
		m, _ := setup(t, torrent)
		first := filepath.Join(torrent.Path, "01.mkv")
		blocked := filepath.Join(torrent.Path, "02.mkv")
		writeFile(t, first)
		writeFile(t, filepath.Join(blocked, "child"))
		require.Error(t, m.DeleteTorrentOrCleanup(t.Context(), torrent))
		assert.NoFileExists(t, first)
		_, err := m.torrentOp.Get(t.Context(), hash)
		require.NoError(t, err)

		require.NoError(t, os.RemoveAll(blocked))
		require.NoError(t, m.DeleteTorrentOrCleanup(t.Context(), torrent))
		_, err = m.torrentOp.Get(t.Context(), hash)
		assert.ErrorIs(t, err, ErrTorrentNotFound)
	})
}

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

type monitoredDownload struct {
	stubDownloader
	report          DownloadStatus
	listCalls       [][]string
	beforeList      func()
	beforeFileNames func()
	completedFiles  []string
	completedErr    error
}

func (m *monitoredDownload) ListTorrentsStatus(_ context.Context, hashes []string) ([]DownloadStatus, error) {
	m.listCalls = append(m.listCalls, hashes)
	if m.beforeList != nil {
		m.beforeList()
	}
	return []DownloadStatus{m.report}, nil
}

func (m *monitoredDownload) GetTorrentFileNames(context.Context, string) ([]string, error) {
	return []string{"ep.mkv", "unselected.mkv"}, nil
}

func (m *monitoredDownload) GetCompletedTorrentFileNames(context.Context, string) ([]string, error) {
	if m.beforeFileNames != nil {
		m.beforeFileNames()
	}
	return m.completedFiles, m.completedErr
}

func TestMonitorPublishesPersistedStatusChanges(t *testing.T) {
	const hash = "episode"
	ctx := t.Context()
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	op := NewTorrentOperator(db)
	dl := &monitoredDownload{
		report:         DownloadStatus{Hash: hash, Size: 12, Cost: time.Minute},
		completedFiles: []string{"ep.mkv"},
	}
	bus := &events.Bus{}
	m := NewManager(Dependency{Downloader: dl, TorrentOperator: op, Events: bus})
	var changes []events.TorrentDownloadStatusChanged
	bus.TorrentDownloadStatusChanged.Subscribe(func(ctx context.Context, e events.TorrentDownloadStatusChanged) error {
		row, err := op.Get(ctx, hash)
		if assert.NoError(t, err) {
			assert.Equal(t, e.Status, row.Status)
			assert.Equal(t, e.Detail, row.StatusDetail)
		}
		changes = append(changes, e)
		return nil
	})
	require.NoError(t, op.Save(ctx, Torrent{Hash: hash, Name: "episode", Status: TorrentStatusDownloading}))
	dl.report.Status = TorrentStatusDownloadPaused
	m.checkDownloadStatus()
	dl.report.Status, dl.report.Error = TorrentStatusDownloadError, "disk full"
	m.checkDownloadStatus()
	dl.report.Error = "offline"
	m.checkDownloadStatus()
	m.checkDownloadStatus() // 同一错误详情只发生一次状态变化
	dl.report.Status, dl.report.Error = TorrentStatusDownloaded, ""
	// 模拟取文件列表期间种子已被删除。UPDATE 正常执行但没有写入任何记录。
	dl.beforeFileNames = func() { assert.NoError(t, op.Delete(ctx, hash)) }
	m.checkDownloadStatus()
	require.Len(t, changes, 3)
	assert.Equal(t, TorrentStatusDownloadPaused, changes[0].Status)
	assert.Equal(t, TorrentStatusDownloadError, changes[2].PreviousStatus)
	assert.Equal(t, "disk full", changes[2].PreviousDetail)
	assert.Equal(t, "offline", changes[2].Detail)
	assert.Equal(t, dl.report.Cost, changes[2].Cost)
	assert.Equal(t, dl.report.Size, changes[2].Size)

	require.NoError(t, op.Save(ctx, Torrent{Hash: hash, Status: TorrentStatusDownloading}))
	dl.beforeFileNames = nil
	// SQLite 拒绝状态写入，种子及通知均停留在原状态。
	require.NoError(t, db.Exec("CREATE TRIGGER reject_update BEFORE UPDATE ON torrents BEGIN SELECT RAISE(ABORT, 'write failed'); END").Error)
	m.checkDownloadStatus()
	require.Len(t, changes, 3)
	row, err := op.Get(ctx, hash)
	require.NoError(t, err)
	require.Equal(t, TorrentStatusDownloading, row.Status)
	require.NoError(t, db.Exec("DROP TRIGGER reject_update").Error)
	m.checkDownloadStatus()
	require.Len(t, changes, 4)
	require.Equal(t, TorrentStatusDownloaded, changes[3].Status)
}

func TestMonitorRequiresCompletedSelectedFiles(t *testing.T) {
	for _, tc := range []struct {
		name           string
		completedFiles []string
		completedErr   error
		wantStatus     TorrentStatus
		wantFiles      []string
		wantEvents     int
	}{
		{
			name: "only completed selected files are saved", completedFiles: []string{"ep.mkv"},
			wantStatus: TorrentStatusDownloaded, wantFiles: []string{"ep.mkv"}, wantEvents: 1,
		},
		{
			name: "selected file incomplete", completedErr: errors.New("selected file is 50% complete"),
			wantStatus: TorrentStatusDownloading,
		},
		{
			name: "empty completed file list", completedFiles: []string{},
			wantStatus: TorrentStatusDownloading,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const hash = "episode"
			ctx := t.Context()
			db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			op := NewTorrentOperator(db)
			require.NoError(t, op.Save(ctx, Torrent{Hash: hash, Status: TorrentStatusDownloading}))
			dl := &monitoredDownload{
				report:         DownloadStatus{Hash: hash, Status: TorrentStatusDownloaded},
				completedFiles: tc.completedFiles,
				completedErr:   tc.completedErr,
			}
			bus := &events.Bus{}
			eventCount := 0
			bus.TorrentDownloadStatusChanged.Subscribe(func(context.Context, events.TorrentDownloadStatusChanged) error {
				eventCount++
				return nil
			})
			m := NewManager(Dependency{Downloader: dl, TorrentOperator: op, Events: bus})

			m.checkDownloadStatus()

			row, err := op.Get(ctx, hash)
			require.NoError(t, err)
			assert.Equal(t, tc.wantStatus, row.Status)
			assert.ElementsMatch(t, tc.wantFiles, row.FileNames)
			assert.Equal(t, tc.wantEvents, eventCount)
		})
	}
}

func (s *stubDownloader) SupplementTorrent(ctx context.Context, hash string, names []string) (SupplementResult, error) {
	return SupplementResult{}, nil
}

func TestMonitorPreservesReadyMagnetInventory(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	op := NewTorrentOperator(db)
	state := Torrent{Hash: "hash", TaskID: "task", Status: TorrentStatusDownloaded, FileNames: []string{"01.mkv", "Fonts.7z"}}
	require.NoError(t, op.Save(ctx, state))
	client := &monitoredDownload{report: DownloadStatus{Hash: state.Hash, Status: TorrentStatusDownloadPaused}}
	NewManager(Dependency{Downloader: client, TorrentOperator: op, Events: &events.Bus{}}).checkDownloadStatus()
	row, err := op.Get(ctx, state.Hash)
	require.NoError(t, err)
	require.Equal(t, state.Status, row.Status)
	require.Equal(t, state.FileNames, row.FileNames)
}

func TestMonitorSkipsHistoryAndRechecksChangedRows(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlitedriver.Open(filepath.Join(t.TempDir(), "monitor.db")), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	op := NewTorrentOperator(db)
	for i := range 50 {
		require.NoError(t, op.Save(ctx, Torrent{Hash: fmt.Sprintf("history-%d", i), Status: TorrentStatusTransferred}))
	}
	require.NoError(t, op.Save(ctx, Torrent{Hash: "error", Status: TorrentStatusTransferredError}))
	require.NoError(t, op.Save(ctx, Torrent{Hash: "ready", TaskID: "magnet", Status: TorrentStatusDownloaded, FileNames: []string{"ready.mkv"}}))
	dl := &monitoredDownload{report: DownloadStatus{Hash: "history-1", Status: TorrentStatusDownloading}}
	m := NewManager(Dependency{Downloader: dl, TorrentOperator: op, Events: &events.Bus{}})
	var reads atomic.Int32
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:reads", func(*gorm.DB) { reads.Add(1) }))
	m.checkDownloadStatus()
	assert.Empty(t, dl.listCalls, "没有候选种子时不应访问下载器")
	assert.Equal(t, int32(1), reads.Swap(0))

	require.NoError(t, op.Save(ctx, Torrent{Hash: "live", Status: TorrentStatusDownloading}))
	dl.report = DownloadStatus{Hash: "live", Status: TorrentStatusDownloading}
	m.checkDownloadStatus()
	assert.Equal(t, int32(1), reads.Swap(0), "状态未变时不应逐个查库")
	assert.Equal(t, [][]string{{"live"}}, dl.listCalls)
	dl.report.Status = TorrentStatusDownloadPaused
	dl.beforeList = func() { require.NoError(t, op.SetTorrentStatus(ctx, "live", TorrentStatusTransferred, "moved", nil)) }
	m.checkDownloadStatus()
	current, err := op.Get(ctx, "live")
	require.NoError(t, err)
	assert.Equal(t, TorrentStatusTransferred, current.Status)
	assert.Equal(t, "moved", current.StatusDetail)
}

func TestMonitorMatchesNormalizedHashAndUpdatesOriginalRecord(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlitedriver.Open(filepath.Join(t.TempDir(), "case.db")), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	op := NewTorrentOperator(db)
	require.NoError(t, op.Save(ctx, Torrent{Hash: "ABc", Status: TorrentStatusDownloading}))
	client := &monitoredDownload{report: DownloadStatus{Hash: "abc", Status: TorrentStatusDownloadPaused}}
	NewManager(Dependency{Downloader: client, TorrentOperator: op, Events: &events.Bus{}}).checkDownloadStatus()
	assert.Equal(t, [][]string{{"abc"}}, client.listCalls)
	row, err := op.Get(ctx, "ABc")
	require.NoError(t, err)
	assert.Equal(t, TorrentStatusDownloadPaused, row.Status)
}

func TestMonitorResolvesCaseVariantsBeforeUpdating(t *testing.T) {
	for _, tc := range []struct {
		name, other, report, changed string
		otherStatus                  TorrentStatus
	}{
		{"exact already transferred", "abc", "abc", "", TorrentStatusTransferred},
		{"exact also active", "abc", "abc", "abc", TorrentStatusDownloading},
		{"ambiguous fallback", "aBC", "abc", "", TorrentStatusDownloading},
		{"exact response is mixed case", "abc", "ABc", "ABc", TorrentStatusDownloading},
		{"second matching key is terminal", "aBC", "abc", "", TorrentStatusTransferred},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			raw, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = raw.Close() })
			op := NewTorrentOperator(db)
			original := []Torrent{
				{Hash: tc.other, SubscriptionID: "other", RSSGUID: "from-other", Status: tc.otherStatus},
				{Hash: "ABc", SubscriptionID: "alias", RSSGUID: "from-alias", Status: TorrentStatusDownloading},
			}
			for _, row := range original {
				require.NoError(t, op.Save(ctx, row))
			}
			client := &monitoredDownload{report: DownloadStatus{Hash: tc.report, Status: TorrentStatusDownloaded}, completedFiles: []string{"selected.mkv"}}
			bus := &events.Bus{}
			var changed []events.TorrentDownloadStatusChanged
			bus.TorrentDownloadStatusChanged.Subscribe(func(_ context.Context, e events.TorrentDownloadStatusChanged) error {
				changed = append(changed, e)
				return nil
			})
			NewManager(Dependency{Downloader: client, TorrentOperator: op, Events: bus}).checkDownloadStatus()
			if len(client.listCalls) > 0 {
				assert.Equal(t, [][]string{{"abc"}}, client.listCalls)
			}
			for _, row := range original {
				saved, err := op.Get(ctx, row.Hash)
				require.NoError(t, err)
				if row.Hash == tc.changed {
					require.Len(t, changed, 1)
					assert.Equal(t, row.Hash, changed[0].Hash)
					assert.Equal(t, row.RSSGUID, changed[0].RSSGUID)
					assert.Equal(t, TorrentStatusDownloaded, saved.Status)
					assert.Equal(t, client.completedFiles, saved.FileNames)
				} else {
					assert.Equal(t, row.Status, saved.Status)
					assert.Empty(t, saved.FileNames)
				}
			}
			if tc.changed == "" {
				assert.Empty(t, changed)
			}
		})
	}
}

type caseMonitorDownloads struct{ stubDownloader }

func (c caseMonitorDownloads) ListTorrentsStatus(_ context.Context, hashes []string) ([]DownloadStatus, error) {
	rows := make([]DownloadStatus, 0, len(hashes))
	for _, hash := range hashes {
		rows = append(rows, DownloadStatus{Hash: hash, Status: TorrentStatusDownloadPaused})
	}
	return rows, nil
}

func TestMonitorBatchesLegacyAliasChecks(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	raw.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = raw.Close() })
	op := NewTorrentOperator(db)
	var rows []torrentSchema
	for i := range 501 {
		rows = append(rows, torrentSchema{Hash: fmt.Sprintf("A%039x", i), Status: string(TorrentStatusDownloading)})
		if i < 500 {
			rows = append(rows, torrentSchema{Hash: fmt.Sprintf("a%039x", i), Status: string(TorrentStatusTransferred)})
		}
	}
	require.NoError(t, db.CreateInBatches(&rows, 100).Error)
	var reads, changes atomic.Int32
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:legacy-reads", func(*gorm.DB) { reads.Add(1) }))
	bus := &events.Bus{}
	bus.TorrentDownloadStatusChanged.Subscribe(func(_ context.Context, _ events.TorrentDownloadStatusChanged) error {
		changes.Add(1)
		return nil
	})
	NewManager(Dependency{Downloader: &caseMonitorDownloads{}, TorrentOperator: op, Events: bus}).checkDownloadStatus()
	t.Logf("legacy=501 conflicts=500 reads=%d events=%d", reads.Load(), changes.Load())
	assert.LessOrEqual(t, reads.Load(), int32(4), "一次候选查询、至多两批确认归属、一次锁内复查")
	assert.Equal(t, int32(1), changes.Load())
	changed, err := op.Get(ctx, fmt.Sprintf("A%039x", 500))
	require.NoError(t, err)
	assert.Equal(t, TorrentStatusDownloadPaused, changed.Status)
}
