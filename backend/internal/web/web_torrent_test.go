package web

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sqlitedriver "github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	transferrepo "github.com/MangataL/BangumiBuddy/internal/transfer/repository"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile/anito"
)

func TestSubscriptionLiveStatuses(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	op := downloader.NewMockTorrentOperator(ctrl)
	sub := subscriber.NewMockInterface(ctrl)
	dl := downloader.NewMockInterface(ctrl)
	b := subscriber.Bangumi{SubscriptionID: "sub", Name: "Frieren", Season: 2}
	sub.EXPECT().Get(ctx, "sub").Return(b, nil).AnyTimes()
	sub.EXPECT().List(ctx, gomock.Any()).Return([]subscriber.Bangumi{b}, nil).AnyTimes()
	rows := []downloader.Torrent{
		{Hash: "AbC", FileNames: []string{"[ANi] Frieren - 03 [1080P].mkv"}, Status: downloader.TorrentStatusDownloading},
		{Hash: "missing", Status: downloader.TorrentStatusDownloaded},
		{Hash: "h2", FileNames: []string{"[ANi] Frieren - 04.mkv"}, Status: downloader.TorrentStatusDownloadPaused},
		{Hash: "local", Status: downloader.TorrentStatusTransferredError, StatusDetail: "权限错误"},
	}
	op.EXPECT().List(ctx, gomock.Any()).Return(rows, len(rows), nil).AnyTimes()
	w := New(Dependency{Subscriber: sub, Downloader: dl, TorrentOperator: op, Transfer: &stubTransfer{}, BangumiFileParser: anito.NewParser()})
	hashes := gomock.InAnyOrder([]string{"abc", "missing", "h2"})
	op.EXPECT().UniqueTorrentHashes(ctx, []string{"abc"}).Return(map[string]string{"abc": "AbC"}, nil)
	dl.EXPECT().GetDownloadStatuses(ctx, hashes).Return([]downloader.DownloadStatus{
		{Hash: "h2", Status: downloader.TorrentStatusDownloadError, Error: "磁盘已满"},
		{Hash: "abc", Status: downloader.TorrentStatusDownloading, DownloadSpeed: 1024, Progress: 0.5},
	}, nil)
	got, err := w.GetBangumiTorrents(ctx, "sub")
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.NotNil(t, got[0].SeasonEpisode)
	assert.Equal(t, "AbC", got[0].Hash)
	assert.Equal(t, int64(1024), got[0].DownloadSpeed)
	assert.Equal(t, 0.5, got[0].Progress)
	assert.Equal(t, 3, got[0].Episode)
	assert.Equal(t, 2, got[0].Season)
	assert.Equal(t, "h2", got[1].Hash)
	assert.Equal(t, "磁盘已满", got[1].StatusDetail)
	assert.Equal(t, "权限错误", got[2].StatusDetail)
	offline := errors.New("rpc fail")
	dl.EXPECT().GetDownloadStatuses(ctx, hashes).Return(nil, offline)
	_, err = w.GetBangumiTorrents(ctx, "sub")
	require.ErrorIs(t, err, offline)
}

func TestMagnetListBatchesLiveStatuses(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	op := downloader.NewTorrentOperator(db)
	repo := magnet.NewMockRepository(ctrl)
	dl := downloader.NewMockInterface(ctrl)
	var tasks []magnet.Task
	for _, row := range []downloader.Torrent{
		{Hash: "a", Status: downloader.TorrentStatusDownloading},
		{Hash: "b", Status: downloader.TorrentStatusDownloadPaused},
		{Hash: "ready", Status: downloader.TorrentStatusDownloaded, FileNames: []string{"one.mkv"}},
		{Hash: "done", Status: downloader.TorrentStatusTransferred},
		{Hash: "pending", Status: downloader.TorrentStatusDownloading},
		{Hash: "missing"},
	} {
		task := magnet.Task{TaskID: row.Hash, Status: magnet.TaskStatusInitSuccess, Torrent: magnet.Torrent{Hash: row.Hash, Size: 10}}
		if row.Hash == "pending" {
			task.Status = magnet.TaskStatusWaitingForConfirmation
		}
		if row.Hash != "missing" {
			require.NoError(t, op.Save(ctx, row))
		}
		tasks = append(tasks, task)
	}
	repo.EXPECT().ListTasks(ctx, gomock.Any()).Return(tasks, 15, nil)
	dl.EXPECT().GetDownloadStatuses(ctx, gomock.InAnyOrder([]string{"a", "b"})).Return([]downloader.DownloadStatus{
		{Hash: "b", Status: downloader.TorrentStatusDownloading, Size: 200, Progress: 0.25},
	}, nil)
	w := New(Dependency{Magnet: magnet.New(magnet.Dependency{Repository: repo}), Downloader: dl, TorrentOperator: op})
	var reads int
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:reads", func(*gorm.DB) { reads++ }))
	got, err := w.ListMagnetTasks(ctx, ListMagnetTasksReq{Page: 1, PageSize: 6})
	assert.Equal(t, 1, reads, "当前页应一次读取本地种子状态")
	require.NoError(t, err)
	require.Len(t, got.Tasks, 6)
	assert.Equal(t, 15, got.Total)
	assert.Equal(t, downloader.TorrentStatusDownloading, got.Tasks[0].DownloadStatus)
	assert.Equal(t, int64(10), got.Tasks[0].Torrent.Size)
	assert.Equal(t, int64(200), got.Tasks[1].Torrent.Size)
	assert.Equal(t, 0.25, got.Tasks[1].Progress)
	assert.Equal(t, 1.0, got.Tasks[2].Progress)
	assert.Equal(t, downloader.TorrentStatusTransferred, got.Tasks[3].DownloadStatus)
	assert.Empty(t, got.Tasks[4].DownloadStatus)
	assert.Empty(t, got.Tasks[5].DownloadStatus)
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

func TestEpisodeOverviewLoadsMissingFilesWithBoundedConcurrency(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	op := downloader.NewMockTorrentOperator(ctrl)
	sub := subscriber.NewMockInterface(ctrl)
	dl := downloader.NewMockInterface(ctrl)
	b := subscriber.Bangumi{SubscriptionID: "sub", Name: "Show", Season: 1}
	sub.EXPECT().Get(ctx, "sub").Return(b, nil)
	sub.EXPECT().List(ctx, gomock.Any()).Return([]subscriber.Bangumi{b}, nil)
	var rows []downloader.Torrent
	for i := 1; i <= 12; i++ {
		rows = append(rows, downloader.Torrent{Hash: fmt.Sprintf("%02d", i), SubscriptionID: "sub", Status: downloader.TorrentStatusDownloading})
	}
	op.EXPECT().List(ctx, gomock.Any()).Return(rows, len(rows), nil)
	var active, peak atomic.Int32
	overlap := make(chan struct{})
	var once sync.Once
	dl.EXPECT().GetTorrentFileNames(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, hash string) ([]string, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		if n > 1 {
			once.Do(func() { close(overlap) })
		}
		select {
		case <-overlap:
		case <-time.After(time.Second):
			once.Do(func() { close(overlap) })
			t.Error("预览请求彼此阻塞")
		}
		if hash == "07" {
			return nil, errors.New("unavailable")
		}
		return []string{"Sample - " + hash + ".mkv", "Other.txt"}, nil
	}).Times(len(rows))
	w := New(Dependency{Subscriber: sub, Downloader: dl, TorrentOperator: op, Transfer: &stubTransfer{}, BangumiFileParser: anito.NewParser()})
	got, err := w.GetBangumiEpisodes(ctx, "sub")
	require.NoError(t, err)
	require.Len(t, got.Episodes, 11)
	for _, ep := range got.Episodes {
		require.Len(t, ep.Files, 1)
		assert.NotEqual(t, 7, ep.Episode)
		assert.Equal(t, fmt.Sprintf("%02d", ep.Episode), ep.Files[0].TorrentHash)
	}
	assert.LessOrEqual(t, peak.Load(), int32(4))
}

type countingParser struct {
	bangumifile.Parser
	calls int
}

func (p *countingParser) Parse(ctx context.Context, name string, opts ...bangumifile.ParserOption) (bangumifile.BangumiFile, error) {
	p.calls++
	return p.Parser.Parse(ctx, name, opts...)
}

func TestTorrentsReuseCurrentGroupParsing(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	op := downloader.NewMockTorrentOperator(ctrl)
	sub := subscriber.NewMockInterface(ctrl)
	curr := subscriber.Bangumi{SubscriptionID: "current", Name: "番剧", Season: 1, ReleaseGroup: "A"}
	other := subscriber.Bangumi{SubscriptionID: "other", Name: "番剧", Season: 1, ReleaseGroup: "B", EpisodeOffset: 1}
	file := downloader.Torrent{SubscriptionID: "current", Hash: "h1", Path: "/dl", FileNames: []string{"Season 1/Show - 03.mkv"}, Status: downloader.TorrentStatusTransferred}
	otherFile := file
	otherFile.SubscriptionID, otherFile.Hash = "other", "h2"
	sub.EXPECT().Get(ctx, "current").Return(curr, nil).Times(2)
	sub.EXPECT().List(ctx, gomock.Any()).Return([]subscriber.Bangumi{curr, other}, nil)
	sub.EXPECT().List(ctx, gomock.Any()).Return([]subscriber.Bangumi{curr, {SubscriptionID: "other", Name: "番剧", Season: 1, ReleaseGroup: "B"}}, nil)
	op.EXPECT().List(ctx, gomock.Any()).Return([]downloader.Torrent{file}, 1, nil)
	op.EXPECT().List(ctx, gomock.Any()).Return([]downloader.Torrent{otherFile}, 1, nil)
	op.EXPECT().List(ctx, gomock.Any()).Return([]downloader.Torrent{file}, 1, nil)
	op.EXPECT().List(ctx, gomock.Any()).Return([]downloader.Torrent{otherFile}, 1, nil)
	p := &countingParser{Parser: anito.NewParser()}
	w := New(Dependency{Subscriber: sub, TorrentOperator: op, Transfer: &stubTransfer{}, BangumiFileParser: p})
	for _, duplicated := range []bool{false, true} {
		p.calls = 0
		rows, err := w.GetBangumiTorrents(ctx, "current")
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, duplicated, rows[0].Duplicated)
		require.NotNil(t, rows[0].SeasonEpisode)
		assert.Equal(t, 3, rows[0].Episode)
		assert.LessOrEqual(t, p.calls, 2, "同一组的重复判定、状态和单集预览应共用文件名解析")
	}
}

func TestRecentUpdatesBatchOnlyCurrentPageSingles(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	sub := subscriber.NewMockInterface(ctrl)
	op := downloader.NewMockTorrentOperator(ctrl)
	torrents := []downloader.Torrent{
		{Hash: "a", SubscriptionID: "a", Path: "/dl", FileNames: []string{"Show - 01.mkv", "subtitle.ass"}},
		{Hash: "b", SubscriptionID: "b", Path: "/dl", FileNames: []string{"Show - 02.mkv"}},
		{Hash: "pack", SubscriptionID: "a", FileNames: []string{"Show - 03.mkv", "Show - 04.mkv"}},
		{Hash: "missing", SubscriptionID: "orphan", Status: downloader.TorrentStatusDownloading},
	}
	op.EXPECT().List(ctx, gomock.Any()).Return(torrents, 19, nil)
	sub.EXPECT().List(ctx, gomock.Any()).Return([]subscriber.Bangumi{
		{SubscriptionID: "a", Name: "Show", Season: 2}, {SubscriptionID: "b", Name: "Show", Season: 2},
	}, nil)
	tr := &stubTransfer{files: []transfer.FileTransferred{
		{OriginFile: "/dl/Show - 01.mkv", SubscriptionID: "b", BangumiName: "Show", NewFile: "/library/1", NewFileID: "Show/2/1", Season: 2},
		{OriginFile: "/dl/Show - 02.mkv", SubscriptionID: "b", BangumiName: "Show", NewFile: "/library/2", NewFileID: "Show/1/6", Season: 1},
	}}
	w := New(Dependency{Subscriber: sub, TorrentOperator: op, Transfer: tr, BangumiFileParser: anito.NewParser()})
	page, err := w.ListRecentUpdatedTorrents(ctx, ListRecentUpdatedTorrentsReq{Page: 3, PageSize: 4})
	require.NoError(t, err)
	require.Equal(t, 19, page.Total)
	require.Len(t, page.Torrents, 4)
	assert.Nil(t, page.Torrents[0].TransferredEpisode)
	assert.Equal(t, &transfer.SeasonEpisode{Season: 1, Episode: 6}, page.Torrents[1].TransferredEpisode)
	assert.True(t, page.Torrents[2].Collection)
	assert.Nil(t, page.Torrents[3].Episode)
	require.Len(t, tr.requests, 1)
	assert.ElementsMatch(t, []string{"/dl/Show - 01.mkv", "/dl/Show - 02.mkv"}, tr.requests[0].OriginFiles)
}

func TestMagnetDetailBatchesSelectedMedia(t *testing.T) {
	tr := &stubTransfer{}
	mt := MagnetTask{}
	for i := range 503 {
		mt.Torrent.Files = append(mt.Torrent.Files, magnet.TorrentFile{FileName: fmt.Sprintf("ep%d.mkv", i), Download: true, Media: true})
	}
	mt.Torrent.Files[3].Download = false
	mt.Torrent.Files[10].Media = false
	w := &Web{transfer: tr}
	got, err := w.fillLinkFile(t.Context(), mt, downloader.Torrent{Path: "/dl"})
	require.NoError(t, err)
	require.Len(t, got.MediaCandidates, 503)
	require.Len(t, tr.requests, 2)
	assert.Len(t, tr.requests[0].OriginFiles, 500)
	assert.Len(t, tr.requests[1].OriginFiles, 1)
	for _, req := range tr.requests {
		assert.NotContains(t, req.OriginFiles, "/dl/ep3.mkv")
		assert.NotContains(t, req.OriginFiles, "/dl/ep10.mkv")
	}
}

func TestMagnetProgressUsesOriginalKeysAcrossAllStates(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	op := downloader.NewTorrentOperator(db)
	tasks := make([]MagnetTask, 0, 6)
	for _, key := range []string{"AbC", "abc", "dEF", "12F", "FFa", "fFA"} {
		row := downloader.Torrent{Hash: key, TaskID: key, Status: downloader.TorrentStatusDownloading}
		require.NoError(t, op.Save(ctx, row))
		tasks = append(tasks, localMagnetTask(magnet.Task{TaskID: key, Status: magnet.TaskStatusInitSuccess, Torrent: magnet.Torrent{Hash: key, Size: 10}}, row.State()))
	}
	require.NoError(t, op.Save(ctx, downloader.Torrent{Hash: "def", SubscriptionID: "other", Status: downloader.TorrentStatusTransferred}))
	response := []downloader.DownloadStatus{}
	for _, key := range []string{"ffa", "def", "12f", "abc"} {
		response = append(response, downloader.DownloadStatus{Hash: key, Status: downloader.TorrentStatusDownloaded, Progress: 1, Size: 99})
	}
	dl := downloader.NewMockInterface(gomock.NewController(t))
	dl.EXPECT().GetDownloadStatuses(ctx, gomock.InAnyOrder([]string{"abc", "def", "12f", "ffa"})).Return(response, nil)
	w := &Web{downloader: dl, torrentOperator: op}
	require.NoError(t, w.updateMagnetProgress(ctx, tasks))
	for _, task := range tasks {
		if task.TaskID == "abc" || task.TaskID == "12F" {
			assert.Equal(t, downloader.TorrentStatusDownloaded, task.DownloadStatus, task.TaskID)
			assert.Equal(t, int64(99), task.Torrent.Size)
		} else {
			assert.Equal(t, downloader.TorrentStatusDownloading, task.DownloadStatus, task.TaskID)
			assert.Equal(t, int64(10), task.Torrent.Size)
			assert.Zero(t, task.Progress)
		}
	}
}

func TestPreviewMediaOnlyResolvesMissingLegacyKeysInBatches(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	op := downloader.NewMockTorrentOperator(ctrl)
	dl := downloader.NewMockInterface(ctrl)
	rows := []downloader.Torrent{
		{Hash: "DUP", Status: downloader.TorrentStatusDownloading},
		{Hash: "Unique", Status: downloader.TorrentStatusDownloaded},
		{Hash: "Dup", Status: downloader.TorrentStatusDownloadPaused, FileNames: []string{"local.mkv"}},
		{Hash: "dup", Status: downloader.TorrentStatusDownloading},
	}
	op.EXPECT().UniqueTorrentHashes(ctx, gomock.Len(2)).Return(map[string]string{"unique": "Unique"}, nil)
	dl.EXPECT().GetTorrentFileNames(ctx, "dup").Return([]string{"exact.mkv"}, nil)
	dl.EXPECT().GetTorrentFileNames(ctx, "unique").Return([]string{"only.mkv"}, nil)
	w := &Web{downloader: dl, torrentOperator: op}
	files, err := w.previewMedia(ctx, rows)
	require.NoError(t, err)
	assert.Equal(t, [][]string{nil, {"only.mkv"}, {"local.mkv"}, {"exact.mkv"}}, files)
}

func TestAmbiguousStatusLookupKeepsExactKeysOnFailure(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	op := downloader.NewMockTorrentOperator(ctrl)
	dl := downloader.NewMockInterface(ctrl)
	w := &Web{torrentOperator: op, downloader: dl}
	for _, failed := range []bool{true, false} {
		rows := []downloader.Torrent{{Hash: "EX", Status: downloader.TorrentStatusDownloading}, {Hash: "Mix", Status: downloader.TorrentStatusDownloading}}
		dl.EXPECT().GetDownloadStatuses(ctx, []string{"ex", "mix"}).Return([]downloader.DownloadStatus{
			{Hash: "EX", Progress: .9}, {Hash: "ex", Progress: .3}, {Hash: "mix", Progress: .55},
		}, nil)
		if failed {
			op.EXPECT().UniqueTorrentHashes(ctx, gomock.InAnyOrder([]string{"ex", "mix"})).Return(nil, errors.New("read failed"))
		} else {
			op.EXPECT().UniqueTorrentHashes(ctx, gomock.InAnyOrder([]string{"ex", "mix"})).Return(map[string]string{"ex": "EX", "mix": "Mix"}, nil)
		}
		shown, live, err := w.visibleSubscriptionTorrents(ctx, rows)
		require.NoError(t, err)
		assert.Equal(t, .9, live["EX"].Progress)
		if failed {
			require.Len(t, shown, 1)
			assert.Equal(t, "EX", shown[0].Hash)
		} else {
			require.Len(t, shown, 2)
			assert.Equal(t, .55, live["Mix"].Progress)
		}
	}
}
