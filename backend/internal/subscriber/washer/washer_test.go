package washer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	sqlitedriver "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/notice"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	transferrepo "github.com/MangataL/BangumiBuddy/internal/transfer/repository"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile/anito"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

type memSubscriber struct {
	subscriber.Interface
	mu   sync.Mutex
	subs map[string]subscriber.Bangumi
}

func newMemSubscriber(subs ...subscriber.Bangumi) *memSubscriber {
	m := &memSubscriber{subs: make(map[string]subscriber.Bangumi, len(subs))}
	for _, s := range subs {
		m.subs[s.SubscriptionID] = s
	}
	return m
}

func (m *memSubscriber) Get(_ context.Context, id string) (subscriber.Bangumi, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.subs[id]
	if !ok {
		return subscriber.Bangumi{}, subscriber.ErrSubscriberNotFound
	}
	return s, nil
}

func (m *memSubscriber) List(_ context.Context, req subscriber.ListBangumiReq) ([]subscriber.Bangumi, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]subscriber.Bangumi, 0, len(m.subs))
	for _, s := range m.subs {
		if req.Name != "" && s.Name != req.Name {
			continue
		}
		if req.Season != 0 && s.Season != req.Season {
			continue
		}
		if req.Active != nil && s.Active != *req.Active {
			continue
		}
		if len(req.SubscriptionIDs) > 0 && !slices.Contains(req.SubscriptionIDs, s.SubscriptionID) {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func (m *memSubscriber) DeleteSubscription(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.subs, id)
	return nil
}

func (m *memSubscriber) setActive(id string, active bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.subs[id]; ok {
		s.Active = active
		m.subs[id] = s
	}
}

func (m *memSubscriber) has(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.subs[id]
	return ok
}

type fakeDownloader struct {
	downloader.Downloader
	mu              sync.Mutex
	torrentOp       downloader.TorrentOperator
	failHashes      map[string]error
	absentHashes    map[string]bool
	keepFilesHashes map[string]bool
	statusErrHashes map[string]error
	onDelete        func(hash string)
	deletedList     []string
}

func (f *fakeDownloader) GetDownloadStatuses(ctx context.Context, hashes []string) ([]downloader.DownloadStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	statuses := make([]downloader.DownloadStatus, 0, len(hashes))
	for _, h := range hashes {
		if err := f.statusErrHashes[h]; err != nil {
			return nil, err
		}
		if f.absentHashes[h] {
			continue
		}
		if t, err := f.torrentOp.Get(ctx, h); err == nil {
			statuses = append(statuses, downloader.DownloadStatus{
				Hash:     t.Hash,
				Name:     t.Name,
				SavePath: t.Path,
				Status:   t.Status,
			})
		}
	}
	return statuses, nil
}

func (f *fakeDownloader) DeleteTorrent(ctx context.Context, hash string) error {
	f.mu.Lock()
	err := f.failHashes[hash]
	keepFiles := f.keepFilesHashes[hash]
	onDelete := f.onDelete
	f.mu.Unlock()
	if err != nil {
		return err
	}
	if !keepFiles {
		t, getErr := f.torrentOp.Get(ctx, hash)
		if getErr == nil {
			for _, fn := range t.FileNames {
				if fn != "" {
					_ = os.Remove(filepath.Join(t.Path, fn))
				}
			}
		}
	}
	if onDelete != nil {
		onDelete(hash)
	}
	f.mu.Lock()
	f.deletedList = append(f.deletedList, hash)
	f.mu.Unlock()
	return nil
}

type spyNotifier struct {
	notice.Empty
	mu    sync.Mutex
	calls []notice.NoticeWashedReq
}

func (s *spyNotifier) NoticeWashed(_ context.Context, req notice.NoticeWashedReq) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, req)
	return nil
}

func (s *spyNotifier) snapshot() []notice.NoticeWashedReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]notice.NoticeWashedReq, len(s.calls))
	copy(out, s.calls)
	return out
}

type testEnv struct {
	t         *testing.T
	db        *gorm.DB
	sub       *memSubscriber
	torrentOp downloader.TorrentOperator
	dl        *fakeDownloader
	manager   *downloader.Manager
	tfRepo    transfer.TransferFilesRepo
	notifier  *spyNotifier
	bus       *events.Bus
	svc       *Service
	dlDir     string
	mediaDir  string
}

func newTestEnv(t *testing.T, cfg Config, nowFn func() time.Time, subs ...subscriber.Bangumi) *testEnv {
	t.Helper()
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	torrentOp := downloader.NewTorrentOperator(db)
	tfRepo := transferrepo.NewTransferFilesRepo(db)
	sub := newMemSubscriber(subs...)
	dl := &fakeDownloader{
		torrentOp:       torrentOp,
		failHashes:      make(map[string]error),
		absentHashes:    make(map[string]bool),
		keepFilesHashes: make(map[string]bool),
		statusErrHashes: make(map[string]error),
	}
	notifier := &spyNotifier{}
	bus := &events.Bus{}
	notice.Subscribe(bus, notifier)
	manager := downloader.NewManager(downloader.Dependency{
		Downloader:      dl,
		TorrentOperator: torrentOp,
	})

	svc := New(Dependency{
		Config:            cfg,
		Subscriber:        sub,
		Downloader:        manager,
		TorrentOperator:   torrentOp,
		TransferFiles:     tfRepo,
		BangumiFileParser: anito.NewParser(),
		Events:            bus,
	})
	bus.SubscriptionTorrentTransferred.Subscribe(svc.OnSubscriptionTorrentTransferred)
	svc.Start()
	t.Cleanup(svc.Close)

	return &testEnv{
		t:         t,
		db:        db,
		sub:       sub,
		torrentOp: torrentOp,
		dl:        dl,
		manager:   manager,
		tfRepo:    tfRepo,
		notifier:  notifier,
		bus:       bus,
		svc:       svc,
		dlDir:     t.TempDir(),
		mediaDir:  t.TempDir(),
	}
}

func TestParseWashCronAndValidate(t *testing.T) {
	base := time.Date(2026, 5, 10, 3, 30, 0, 0, time.Local) // Sunday
	validCases := []struct {
		input    string
		wantNext time.Time
	}{
		{"", time.Date(2026, 5, 10, 4, 0, 0, 0, time.Local)},
		{"0 4 * * *", time.Date(2026, 5, 10, 4, 0, 0, 0, time.Local)},
		{"30 5 * * 0", time.Date(2026, 5, 10, 5, 30, 0, 0, time.Local)},
		{"0 */6 * * *", time.Date(2026, 5, 10, 6, 0, 0, 0, time.Local)},
		{"15 2 1 * *", time.Date(2026, 6, 1, 2, 15, 0, 0, time.Local)},
	}
	for _, tc := range validCases {
		sched, err := ParseWashCron(tc.input)
		require.NoError(t, err, tc.input)
		assert.Equal(t, tc.wantNext, sched.Next(base), tc.input)
		assert.NoError(t, Config{ScheduledWashCron: tc.input}.Validate())
	}

	invalidCases := []string{"04:00", "* * * *", "0 0 4 * * *", "60 4 * * *", "0 24 * * *", "0 4 32 * *", "bad cron"}
	for _, input := range invalidCases {
		_, err := ParseWashCron(input)
		require.Error(t, err, input)
		code, _ := errs.ParseError(err)
		assert.Equal(t, http.StatusBadRequest, code, input)
		assert.Error(t, Config{ScheduledWashCron: input}.Validate())
	}
}

func (e *testEnv) addTorrent(torrent downloader.Torrent, createdAt time.Time) downloader.Torrent {
	e.t.Helper()
	if torrent.Path == "" {
		torrent.Path = e.dlDir
	}
	for _, fn := range torrent.FileNames {
		if fn == "" {
			continue
		}
		p := filepath.Join(torrent.Path, fn)
		require.NoError(e.t, os.MkdirAll(filepath.Dir(p), 0755))
		require.NoError(e.t, os.WriteFile(p, []byte("video"), 0644))
	}
	require.NoError(e.t, e.torrentOp.Save(e.t.Context(), torrent))
	if !createdAt.IsZero() {
		require.NoError(e.t, e.db.Exec("UPDATE torrents SET created_at = ? WHERE hash = ?", createdAt, torrent.Hash).Error)
	}
	got, err := e.torrentOp.Get(e.t.Context(), torrent.Hash)
	require.NoError(e.t, err)
	return got
}

func (e *testEnv) addTransferred(bangumi subscriber.Bangumi, torrent downloader.Torrent, fileName string, ep int) string {
	e.t.Helper()
	origin := filepath.Clean(filepath.Join(torrent.Path, fileName))
	seasonStr := strconv.Itoa(bangumi.Season)
	mediaPath := filepath.Join(e.mediaDir, bangumi.Name, "Season "+seasonStr, "S"+seasonStr+"E"+strconv.Itoa(ep)+".mkv")
	require.NoError(e.t, os.MkdirAll(filepath.Dir(mediaPath), 0755))
	require.NoError(e.t, os.WriteFile(mediaPath, []byte("media"), 0644))
	require.NoError(e.t, e.tfRepo.Set(e.t.Context(), transfer.FileTransferred{
		OriginFile:     origin,
		BangumiName:    bangumi.Name,
		Season:         bangumi.Season,
		SubscriptionID: bangumi.SubscriptionID,
		NewFile:        mediaPath,
		NewFileID:      bangumi.Name + "/" + seasonStr + "/" + strconv.Itoa(ep),
	}))
	return mediaPath
}

func TestMode1_PriorityEpisodeWash(t *testing.T) {
	subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
	subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
	subEq := subscriber.Bangumi{SubscriptionID: "sub-eq", Name: "Frieren", Season: 1, ReleaseGroup: "SweetSub", Priority: 10, Active: true}
	t1 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

	t.Run("high priority replaces low priority and preserves subscription and media file", func(t *testing.T) {
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)
		lowT := env.addTorrent(downloader.Torrent{
			Hash: "low-ep1", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		highT := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		mediaPath := env.addTransferred(subHigh, highT, "[ANi] Frieren - 01.mkv", 1)

		previewed := false
		env.bus.WashRunFinished.Subscribe(func(ctx context.Context, _ events.WashRunFinished) error {
			_, err := env.svc.RunManual(ctx, RunReq{Mode: ModeSameGroupVersion, DryRun: true})
			previewed = err == nil
			return err
		})
		done := make(chan struct{})
		go func() {
			env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highT.Hash, Auto: true})
			close(done)
		}()
		select {
		case <-done:
			require.True(t, previewed, "洗版结果的订阅者应能预览剩余目标")
		case <-time.After(3 * time.Second):
			t.Fatal("结果分发未完成，检查预览是否在等待洗版执行锁")
		}

		_, err := env.torrentOp.Get(t.Context(), lowT.Hash)
		assert.Error(t, err, "low-priority torrent should be deleted")
		assert.NoFileExists(t, filepath.Join(lowT.Path, lowT.FileNames[0]))
		assert.FileExists(t, mediaPath, "media library file must never be touched")
		assert.True(t, env.sub.has(subLow.SubscriptionID), "subscription must remain intact")

		notices := env.notifier.snapshot()
		require.Len(t, notices, 1)
		assert.Equal(t, string(ModePriorityEpisode), notices[0].Mode)
		assert.Len(t, notices[0].Deleted, 1)
		assert.Equal(t, "torrent", notices[0].Deleted[0].TargetType)
	})

	t.Run("reverse direction deletes skipped low priority torrent on auto transfer", func(t *testing.T) {
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)
		highT := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		lowT := env.addTorrent(downloader.Torrent{
			Hash: "low-ep1", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, highT, "[ANi] Frieren - 01.mkv", 1)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: lowT.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), lowT.Hash)
		assert.Error(t, err)
		_, err = env.torrentOp.Get(t.Context(), highT.Hash)
		assert.NoError(t, err)
	})

	t.Run("manual retry does not delete trigger torrent itself", func(t *testing.T) {
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)
		highT := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		lowT := env.addTorrent(downloader.Torrent{
			Hash: "low-ep1", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, highT, "[ANi] Frieren - 01.mkv", 1)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: lowT.Hash, Auto: false})

		_, err := env.torrentOp.Get(t.Context(), lowT.Hash)
		assert.NoError(t, err, "manual trigger must never delete trigger torrent")
		assert.Empty(t, env.notifier.snapshot())
	})

	t.Run("equal priority does not wash", func(t *testing.T) {
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subEq)
		eqT := env.addTorrent(downloader.Torrent{
			Hash: "eq-ep1", SubscriptionID: subEq.SubscriptionID, Name: "[SweetSub] Frieren - 01.mkv",
			FileNames: []string{"[SweetSub] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		highT := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, highT, "[ANi] Frieren - 01.mkv", 1)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highT.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), eqT.Hash)
		assert.NoError(t, err)
	})

	t.Run("partial collection and unparseable media files are not washed", func(t *testing.T) {
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)
		packT := env.addTorrent(downloader.Torrent{
			Hash: "low-pack", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren 01-02",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv", "[LoliHouse] Frieren - 02.mkv"},
			Status:    downloader.TorrentStatusTransferred,
		}, t1)
		unparseableT := env.addTorrent(downloader.Torrent{
			Hash: "low-sp", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren Bonus",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv", "NCOP.mkv"},
			Status:    downloader.TorrentStatusTransferred,
		}, t1)
		highT := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, highT, "[ANi] Frieren - 01.mkv", 1)
		env.addTransferred(subLow, packT, "[LoliHouse] Frieren - 02.mkv", 2)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highT.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), packT.Hash)
		assert.NoError(t, err, "partial collection must not be washed")
		_, err = env.torrentOp.Get(t.Context(), unparseableT.Hash)
		assert.NoError(t, err, "torrent with unparseable media file must not be washed")
	})

	t.Run("fallback cleanup removes torrent row when downloader confirms torrent absent and local files are already gone", func(t *testing.T) {
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)
		lowT := env.addTorrent(downloader.Torrent{
			Hash: "low-ep1", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		highT := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, highT, "[ANi] Frieren - 01.mkv", 1)
		require.NoError(t, os.Remove(filepath.Join(lowT.Path, lowT.FileNames[0])))
		env.dl.failHashes[lowT.Hash] = errors.New("torrent already removed")
		env.dl.absentHashes[lowT.Hash] = true

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highT.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), lowT.Hash)
		assert.Error(t, err)
		assert.NoFileExists(t, filepath.Join(lowT.Path, lowT.FileNames[0]))
	})
}

func TestMode2_ScheduledGroupWash(t *testing.T) {
	t1 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	t.Run("deletes 0-active stopped sub when all subs stopped and at least one sub is active in library", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}
		subC := subscriber.Bangumi{SubscriptionID: "sub-c", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}
		env := newTestEnv(t, Config{EnableScheduledGroupWash: true}, nil, subA, subB, subC)

		tA := env.addTorrent(downloader.Torrent{
			Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		tB := env.addTorrent(downloader.Torrent{
			Hash: "hb-1", SubscriptionID: subB.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		tC := env.addTorrent(downloader.Torrent{
			Hash: "hc-1", SubscriptionID: subC.SubscriptionID, Name: "[LoliHouse] Frieren - 13.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 13.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		mediaPath := env.addTransferred(subA, tA, "[ANi] Frieren - 01.mkv", 1)

		var runs []events.WashRunFinished
		env.bus.WashRunFinished.Subscribe(func(_ context.Context, e events.WashRunFinished) error {
			runs = append(runs, e)
			return nil
		})
		dryResp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeScheduledGroup, DryRun: true})
		require.NoError(t, err)
		assert.True(t, dryResp.DryRun)
		require.Len(t, dryResp.SubscriptionTargets, 2)
		assert.Equal(t, "sub-b", dryResp.SubscriptionTargets[0].SubscriptionID)
		assert.Equal(t, 1, dryResp.SubscriptionTargets[0].TorrentCount)
		assert.Equal(t, []string{"ANi (优先级:10)"}, dryResp.SubscriptionTargets[0].ActiveGroups)
		assert.Equal(t, "sub-c", dryResp.SubscriptionTargets[1].SubscriptionID)
		assert.Equal(t, 1, dryResp.SubscriptionTargets[1].TorrentCount)
		assert.Equal(t, []string{tB.Name}, dryResp.SubscriptionTargets[0].TorrentNames)
		assert.Equal(t, []string{tC.Name}, dryResp.SubscriptionTargets[1].TorrentNames)
		assert.Equal(t, 0, dryResp.DeletedSubscriptions)
		assert.True(t, env.sub.has("sub-b"))
		assert.Empty(t, env.notifier.snapshot())

		require.Empty(t, runs)

		raw, err := json.Marshal(dryResp)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"torrentNames":["[LoliHouse] Frieren - 01.mkv"]`)
		assert.Contains(t, string(raw), `"torrentTargets":[]`)
		assert.Contains(t, string(raw), `"failures":[]`)

		emptyResp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeScheduledGroup, DryRun: false})
		require.NoError(t, err)
		assert.Equal(t, 0, emptyResp.DeletedSubscriptions)
		assert.True(t, env.sub.has("sub-b"))

		require.Empty(t, runs)

		execResp, err := env.svc.RunManual(t.Context(), RunReq{
			Mode:                  ModeScheduledGroup,
			DryRun:                false,
			TargetSubscriptionIDs: []string{"sub-b", "sub-missing"},
		})
		require.NoError(t, err)
		assert.Equal(t, 1, execResp.DeletedSubscriptions)
		assert.Equal(t, 1, execResp.DeletedTorrents)
		assert.Equal(t, 1, execResp.SkippedCount)
		assert.False(t, env.sub.has("sub-b"))
		assert.True(t, env.sub.has("sub-a"))
		assert.True(t, env.sub.has("sub-c"))
		_, err = env.torrentOp.Get(t.Context(), tB.Hash)
		assert.Error(t, err)
		_, err = env.torrentOp.Get(t.Context(), tC.Hash)
		assert.NoError(t, err)
		assert.FileExists(t, mediaPath)

		require.Len(t, runs, 1)
		require.Len(t, runs[0].Deleted, 2)
		assert.Equal(t, tB.Hash, runs[0].Deleted[0].TargetID)
		assert.Equal(t, subB.SubscriptionID, runs[0].Deleted[1].TargetID)
		notices := env.notifier.snapshot()
		require.Len(t, notices, 1)
		assert.Equal(t, string(ModeScheduledGroup), notices[0].Mode)
		assert.Equal(t, string(TriggerManual), notices[0].Trigger)
		require.Len(t, notices[0].Deleted, 1)
		assert.Equal(t, "subscription", notices[0].Deleted[0].TargetType)
	})

	t.Run("active subscription still running blocks wash", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}
		env := newTestEnv(t, Config{}, nil, subA, subB)
		tA := env.addTorrent(downloader.Torrent{
			Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		env.addTransferred(subA, tA, "[ANi] Frieren - 01.mkv", 1)

		resp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeScheduledGroup, DryRun: true})
		require.NoError(t, err)
		assert.Empty(t, resp.SubscriptionTargets)
	})

	t.Run("all subscriptions having 0 active files blocks wash and never wipes show", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}
		env := newTestEnv(t, Config{}, nil, subA, subB)

		resp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeScheduledGroup, DryRun: true})
		require.NoError(t, err)
		assert.Empty(t, resp.SubscriptionTargets)
	})

	t.Run("split-cour same release group deletes 0-active Part 1 while keeping active Part 2", func(t *testing.T) {
		part1 := subscriber.Bangumi{SubscriptionID: "sub-p1", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		part2 := subscriber.Bangumi{SubscriptionID: "sub-p2", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		env := newTestEnv(t, Config{}, nil, part1, part2)

		tP2 := env.addTorrent(downloader.Torrent{
			Hash: "hp2-1", SubscriptionID: part2.SubscriptionID, Name: "[ANi] Frieren - 13.mkv",
			FileNames: []string{"[ANi] Frieren - 13.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		env.addTransferred(part2, tP2, "[ANi] Frieren - 13.mkv", 13)

		resp, err := env.svc.RunManual(t.Context(), RunReq{
			Mode:                  ModeScheduledGroup,
			DryRun:                false,
			TargetSubscriptionIDs: []string{"sub-p1"},
		})
		require.NoError(t, err)
		assert.Equal(t, 1, resp.DeletedSubscriptions)
		assert.False(t, env.sub.has("sub-p1"))
		assert.True(t, env.sub.has("sub-p2"))
	})
}

func TestScheduledGroupWashChecksOnlyCandidateSeasons(t *testing.T) {
	var subs []subscriber.Bangumi
	for season := 1; season <= 3; season++ {
		id := strconv.Itoa(season)
		subs = append(subs,
			subscriber.Bangumi{
				SubscriptionID: "keep-" + id, Name: "Frieren", Season: season,
				ReleaseGroup: "ANi", Priority: 10, Active: season == 3,
			},
			subscriber.Bangumi{
				SubscriptionID: "old-" + id, Name: "Frieren", Season: season,
				ReleaseGroup: "LoliHouse", Priority: 5,
			},
		)
	}
	env := newTestEnv(t, Config{}, nil, subs...)
	libraryFiles := make([]string, 0, 3)
	for _, sub := range subs {
		if sub.Priority == 5 {
			continue
		}
		fileName := sub.SubscriptionID + ".mkv"
		torrent := env.addTorrent(downloader.Torrent{
			Hash: sub.SubscriptionID, SubscriptionID: sub.SubscriptionID, Name: fileName,
			FileNames: []string{fileName}, Status: downloader.TorrentStatusTransferred,
		}, time.Now())
		libraryFiles = append(libraryFiles, env.addTransferred(sub, torrent, fileName, 1))
	}

	checkedFiles := make(map[string]bool)
	env.svc.fileAccessible = func(path string) bool {
		checkedFiles[path] = true
		return defaultFileAccessible(path)
	}
	preview, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeScheduledGroup, DryRun: true})
	require.NoError(t, err)
	require.Len(t, preview.SubscriptionTargets, 2)
	assert.Equal(t, "old-1", preview.SubscriptionTargets[0].SubscriptionID)
	assert.Equal(t, "old-2", preview.SubscriptionTargets[1].SubscriptionID)
	assert.Equal(t, map[string]bool{libraryFiles[0]: true, libraryFiles[1]: true}, checkedFiles)

	clear(checkedFiles)
	result, err := env.svc.RunManual(t.Context(), RunReq{
		Mode:                  ModeScheduledGroup,
		TargetSubscriptionIDs: []string{"old-2", "old-2", "missing"},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, result.DeletedSubscriptions)
	assert.Equal(t, 1, result.SkippedCount)
	assert.True(t, env.sub.has("old-1"))
	assert.False(t, env.sub.has("old-2"))
	assert.Equal(t, map[string]bool{libraryFiles[1]: true}, checkedFiles)
}

func TestMode3_SubscriptionVersionWash(t *testing.T) {
	subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
	subOther := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 5, Active: true}

	t1 := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 2, 2, 10, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)

	for _, trigger := range []string{"auto", "manual"} {
		t.Run(trigger+" replaces only the same subscription v1", func(t *testing.T) {
			env := newTestEnv(t, Config{EnableSameGroupVersionWash: true}, nil, subA, subOther)
			v1 := env.addTorrent(downloader.Torrent{
				Hash: "a-ep1-v1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
				FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t1)
			v2 := env.addTorrent(downloader.Torrent{
				Hash: "a-ep1-v2", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01v2.mkv",
				FileNames: []string{"[ANi] Frieren - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t2)
			otherT := env.addTorrent(downloader.Torrent{
				Hash: "b-ep1", SubscriptionID: subOther.SubscriptionID, Name: "other/[ANi] Frieren - 01.mkv",
				FileNames: []string{"other/[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t1)
			env.addTransferred(subA, v2, "[ANi] Frieren - 01v2.mkv", 1)

			if trigger == "auto" {
				env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: v2.Hash, Auto: true})
			} else {
				preview, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
				require.NoError(t, err)
				require.Len(t, preview.TorrentTargets, 1)
				assert.Equal(t, v1.Hash, preview.TorrentTargets[0].Hash)
				result, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, TargetHashes: []string{v1.Hash, otherT.Hash}})
				require.NoError(t, err)
				assert.Equal(t, 1, result.DeletedTorrents)
				assert.Equal(t, 1, result.SkippedCount)
			}

			_, err := env.torrentOp.Get(t.Context(), v1.Hash)
			assert.Error(t, err, "v1 should be deleted")
			_, err = env.torrentOp.Get(t.Context(), v2.Hash)
			assert.NoError(t, err, "v2 must stay")
			_, err = env.torrentOp.Get(t.Context(), otherT.Hash)
			assert.NoError(t, err, "another subscription with the same release group must survive")
		})
	}

	t.Run("collection replaces old single episodes", func(t *testing.T) {
		env := newTestEnv(t, Config{}, nil, subA)
		ep1 := env.addTorrent(downloader.Torrent{
			Hash: "ep1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		ep2 := env.addTorrent(downloader.Torrent{
			Hash: "ep2", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 02.mkv",
			FileNames: []string{"[ANi] Frieren - 02.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		pack := env.addTorrent(downloader.Torrent{
			Hash: "pack", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren 01-02",
			FileNames: []string{"[ANi] Frieren - 01 [BD].mkv", "[ANi] Frieren - 02 [BD].mkv"},
			Status:    downloader.TorrentStatusTransferred,
		}, t3)
		env.addTransferred(subA, pack, "[ANi] Frieren - 01 [BD].mkv", 1)
		env.addTransferred(subA, pack, "[ANi] Frieren - 02 [BD].mkv", 2)

		dryResp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
		require.NoError(t, err)
		require.Len(t, dryResp.TorrentTargets, 2)
		assert.ElementsMatch(t, []string{ep1.Hash, ep2.Hash}, []string{dryResp.TorrentTargets[0].Hash, dryResp.TorrentTargets[1].Hash})

		execResp, err := env.svc.RunManual(t.Context(), RunReq{
			Mode:         ModeSameGroupVersion,
			DryRun:       false,
			TargetHashes: []string{ep1.Hash, ep2.Hash, "stale-hash"},
		})
		require.NoError(t, err)
		assert.Equal(t, 2, execResp.DeletedTorrents)
		assert.Equal(t, 1, execResp.SkippedCount)
		_, err = env.torrentOp.Get(t.Context(), pack.Hash)
		assert.NoError(t, err)
	})

	t.Run("v2 collection replaces v1 collection", func(t *testing.T) {
		env := newTestEnv(t, Config{}, nil, subA)
		pack1 := env.addTorrent(downloader.Torrent{
			Hash: "pack-v1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren 01-02 v1",
			FileNames: []string{"v1/[ANi] Frieren - 01.mkv", "v1/[ANi] Frieren - 02.mkv"},
			Status:    downloader.TorrentStatusTransferred,
		}, t1)
		pack2 := env.addTorrent(downloader.Torrent{
			Hash: "pack-v2", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren 01-02 v2",
			FileNames: []string{"v2/[ANi] Frieren - 01.mkv", "v2/[ANi] Frieren - 02.mkv"},
			Status:    downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subA, pack2, "v2/[ANi] Frieren - 01.mkv", 1)
		env.addTransferred(subA, pack2, "v2/[ANi] Frieren - 02.mkv", 2)

		resp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
		require.NoError(t, err)
		require.Len(t, resp.TorrentTargets, 1)
		assert.Equal(t, pack1.Hash, resp.TorrentTargets[0].Hash)
		assert.True(t, resp.TorrentTargets[0].Collection)
		assert.Equal(t, []int{1, 2}, resp.TorrentTargets[0].Episodes)
	})

	t.Run("single v2 does not delete old collection with remaining active episodes", func(t *testing.T) {
		env := newTestEnv(t, Config{}, nil, subA)
		pack1 := env.addTorrent(downloader.Torrent{
			Hash: "pack-v1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren 01-02",
			FileNames: []string{"pack/[ANi] Frieren - 01.mkv", "pack/[ANi] Frieren - 02.mkv"},
			Status:    downloader.TorrentStatusTransferred,
		}, t1)
		ep1v2 := env.addTorrent(downloader.Torrent{
			Hash: "ep1-v2", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01v2.mkv",
			FileNames: []string{"[ANi] Frieren - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subA, ep1v2, "[ANi] Frieren - 01v2.mkv", 1)
		env.addTransferred(subA, pack1, "pack/[ANi] Frieren - 02.mkv", 2)

		resp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
		require.NoError(t, err)
		assert.Empty(t, resp.TorrentTargets)
	})

	t.Run("rss_published_at takes precedence when both present even if created_at is reversed", func(t *testing.T) {
		env := newTestEnv(t, Config{}, nil, subA)
		pubOld := t1
		pubNew := t2
		v1 := env.addTorrent(downloader.Torrent{
			Hash: "v1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			RSSPublishedAt: &pubOld,
		}, t3)
		v2 := env.addTorrent(downloader.Torrent{
			Hash: "v2", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01v2.mkv",
			FileNames: []string{"[ANi] Frieren - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
			RSSPublishedAt: &pubNew,
		}, t1)
		env.addTransferred(subA, v2, "[ANi] Frieren - 01v2.mkv", 1)

		resp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
		require.NoError(t, err)
		require.Len(t, resp.TorrentTargets, 1)
		assert.Equal(t, v1.Hash, resp.TorrentTargets[0].Hash)
		assert.Equal(t, TimeBasisRSSPublishedAt, resp.TorrentTargets[0].TimeBasis)
		assert.True(t, resp.TorrentTargets[0].OldTime.Equal(pubOld))
		assert.True(t, resp.TorrentTargets[0].ReplacedByTime.Equal(pubNew))
	})

	t.Run("falls back to created_at when either rss_published_at is nil", func(t *testing.T) {
		env := newTestEnv(t, Config{}, nil, subA)
		pubNew := t3
		v1 := env.addTorrent(downloader.Torrent{
			Hash: "v1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			RSSPublishedAt: nil,
		}, t2)
		v2 := env.addTorrent(downloader.Torrent{
			Hash: "v2", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01v2.mkv",
			FileNames: []string{"[ANi] Frieren - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
			RSSPublishedAt: &pubNew,
		}, t1)
		env.addTransferred(subA, v2, "[ANi] Frieren - 01v2.mkv", 1)

		resp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
		require.NoError(t, err)
		assert.Empty(t, resp.TorrentTargets)

		v3 := env.addTorrent(downloader.Torrent{
			Hash: "v3", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01v3.mkv",
			FileNames: []string{"[ANi] Frieren - 01v3.mkv"}, Status: downloader.TorrentStatusTransferred,
			RSSPublishedAt: nil,
		}, t3)
		env.addTransferred(subA, v3, "[ANi] Frieren - 01v3.mkv", 1)

		resp, err = env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
		require.NoError(t, err)
		require.Len(t, resp.TorrentTargets, 2)
		for _, target := range resp.TorrentTargets {
			assert.Equal(t, TimeBasisCreatedAt, target.TimeBasis)
		}
		assert.ElementsMatch(t, []string{v1.Hash, v2.Hash}, []string{resp.TorrentTargets[0].Hash, resp.TorrentTargets[1].Hash})
	})

	t.Run("manual empty targetHashes deletes nothing", func(t *testing.T) {
		env := newTestEnv(t, Config{}, nil, subA)
		v1 := env.addTorrent(downloader.Torrent{
			Hash: "v1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		v2 := env.addTorrent(downloader.Torrent{
			Hash: "v2", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01v2.mkv",
			FileNames: []string{"[ANi] Frieren - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subA, v2, "[ANi] Frieren - 01v2.mkv", 1)

		resp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: false})
		require.NoError(t, err)
		assert.Equal(t, 0, resp.DeletedTorrents)
		_, err = env.torrentOp.Get(t.Context(), v1.Hash)
		assert.NoError(t, err)
	})
}

func TestSchedulerAndReload(t *testing.T) {
	t.Run("reload validates config, updates cron schedule, and runs Mode 2 job", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}

		fixedNow := time.Date(2026, 5, 10, 3, 30, 0, 0, time.Local)
		env := newTestEnv(t, Config{
			EnableScheduledGroupWash: false,
			ScheduledWashCron:        "0 4 * * *",
		}, nil, subA, subB)
		assert.Empty(t, env.svc.cron.Entries())

		tA := env.addTorrent(downloader.Torrent{
			Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, fixedNow)
		env.addTransferred(subA, tA, "[ANi] Frieren - 01.mkv", 1)

		err := env.svc.Reload(&Config{
			EnableScheduledGroupWash: true,
			ScheduledWashCron:        "bad cron",
		})
		require.Error(t, err)
		assert.False(t, env.svc.getConfig().EnableScheduledGroupWash)
		assert.Empty(t, env.svc.cron.Entries())

		require.NoError(t, env.svc.Reload(&Config{
			EnableScheduledGroupWash: true,
			ScheduledWashCron:        "0 4 * * *",
		}))
		entries := env.svc.cron.Entries()
		require.Len(t, entries, 1)
		assert.Equal(t, time.Date(2026, 5, 10, 4, 0, 0, 0, time.Local), entries[0].Schedule.Next(fixedNow))
		assert.Equal(t, time.Date(2026, 5, 11, 4, 0, 0, 0, time.Local), entries[0].Schedule.Next(time.Date(2026, 5, 10, 4, 0, 0, 0, time.Local)))

		entries[0].Job.Run()
		assert.False(t, env.sub.has("sub-b"))
		assert.True(t, env.sub.has("sub-a"))

		notices := env.notifier.snapshot()
		require.Len(t, notices, 1)
		assert.Equal(t, string(TriggerScheduled), notices[0].Trigger)

		require.NoError(t, env.svc.Reload(&Config{
			EnableScheduledGroupWash: true,
			ScheduledWashCron:        "30 5 * * *",
		}))
		entries = env.svc.cron.Entries()
		require.Len(t, entries, 1)
		assert.Equal(t, time.Date(2026, 5, 10, 5, 30, 0, 0, time.Local), entries[0].Schedule.Next(fixedNow))

		require.NoError(t, env.svc.Reload(&Config{
			EnableScheduledGroupWash: false,
			ScheduledWashCron:        "30 5 * * *",
		}))
		assert.Empty(t, env.svc.cron.Entries())
	})
}

func TestSafetyInvariantsAndEdgeCases(t *testing.T) {
	t1 := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 2, 2, 10, 0, 0, 0, time.UTC)

	t.Run("magnet tasks are never touched by any mode", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}
		env := newTestEnv(t, Config{
			EnablePriorityEpisodeWash:  true,
			EnableSameGroupVersionWash: true,
		}, nil, subA, subB)

		magnetT := env.addTorrent(downloader.Torrent{
			Hash: "magnet-1", TaskID: "task-1", SubscriptionID: "", Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		tA := env.addTorrent(downloader.Torrent{
			Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subA, tA, "[ANi] Frieren - 01.mkv", 1)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: magnetT.Hash, Auto: true})
		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: tA.Hash, Auto: true})
		_, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
		require.NoError(t, err)

		_, err = env.torrentOp.Get(t.Context(), magnetT.Hash)
		assert.NoError(t, err, "magnet torrent must never be deleted")
	})

	t.Run("mode 3 manual transfer trigger excludes trigger torrent itself", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		env := newTestEnv(t, Config{EnableSameGroupVersionWash: true}, nil, subA)
		v1 := env.addTorrent(downloader.Torrent{
			Hash: "v1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		v2 := env.addTorrent(downloader.Torrent{
			Hash: "v2", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01v2.mkv",
			FileNames: []string{"[ANi] Frieren - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subA, v2, "[ANi] Frieren - 01v2.mkv", 1)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: v1.Hash, Auto: false})

		_, err := env.torrentOp.Get(t.Context(), v1.Hash)
		assert.NoError(t, err, "manual transfer trigger must not delete trigger torrent itself")
	})

	t.Run("mode 2 aborts subscription deletion when torrent deletion fails and sends failure notice", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}
		env := newTestEnv(t, Config{}, nil, subA, subB)

		tA := env.addTorrent(downloader.Torrent{
			Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		env.addTransferred(subA, tA, "[ANi] Frieren - 01.mkv", 1)

		// Create a non-empty directory at the torrent's file path so fallback os.Remove fails deterministically.
		nonEmptyDir := filepath.Join(env.dlDir, "locked_dir")
		require.NoError(t, os.MkdirAll(filepath.Join(nonEmptyDir, "child"), 0755))
		require.NoError(t, env.torrentOp.Save(t.Context(), downloader.Torrent{
			Hash: "hb-fail", SubscriptionID: subB.SubscriptionID, Name: "[LoliHouse] Frieren - 01",
			Path: env.dlDir, FileNames: []string{"locked_dir"}, Status: downloader.TorrentStatusTransferred,
		}))
		env.dl.failHashes["hb-fail"] = errors.New("torrent already removed")
		env.dl.absentHashes["hb-fail"] = true

		resp, err := env.svc.RunManual(t.Context(), RunReq{
			Mode:                  ModeScheduledGroup,
			DryRun:                false,
			TargetSubscriptionIDs: []string{"sub-b"},
		})
		require.NoError(t, err)
		assert.Equal(t, 0, resp.DeletedSubscriptions)
		require.Len(t, resp.Failures, 1)
		assert.Equal(t, "sub-b", resp.Failures[0].TargetID)
		assert.True(t, env.sub.has("sub-b"), "subscription row must remain when torrent deletion fails")

		notices := env.notifier.snapshot()
		require.Len(t, notices, 1)
		assert.Error(t, notices[0].Error)
	})
}

type testLinkTransfer struct{}

func (testLinkTransfer) Transfer(_ context.Context, src, dst string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return "", err
	}
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return src, os.Link(src, dst)
}

func TestRegression_ReviewFixes(t *testing.T) {
	t1 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 3, 3, 10, 0, 0, 0, time.UTC)

	t.Run("Fix1: transfer completes and triggers SubscriptionTorrentTransferred to wash low-priority torrent", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)

		lowT := env.addTorrent(downloader.Torrent{
			Hash: "low-ep1", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		highT := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusDownloaded,
		}, t2)

		transfer.RegisterFileTransfer(t.Name(), testLinkTransfer{})
		tr := transfer.NewTransfer(transfer.Dependency{
			Config: transfer.Config{
				Interval:     60,
				TVPath:       env.mediaDir,
				TVFormat:     "{name}/Season {season}/{name} {season_episode}",
				TransferType: t.Name(),
			},
			TorrentOperator:   env.torrentOp,
			Subscriber:        env.sub,
			TransferFiles:     env.tfRepo,
			Events:            env.bus,
			BangumiFileParser: anito.NewParser(),
		})

		require.NoError(t, tr.Transfer(t.Context(), highT.Hash))

		_, err := env.torrentOp.Get(t.Context(), lowT.Hash)
		assert.Error(t, err, "low-priority torrent should be washed after transfer completes")
		_, err = env.torrentOp.Get(t.Context(), highT.Hash)
		assert.NoError(t, err)
	})

	t.Run("Fix3: multi-episode single file requires all episodes superseded and ambiguous range is never washed", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)

		dualEp := env.addTorrent(downloader.Torrent{
			Hash: "low-01-02", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01+02.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01+02.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		ambigRange := env.addTorrent(downloader.Torrent{
			Hash: "low-01-04", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01-04.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01-04.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		high1 := env.addTorrent(downloader.Torrent{
			Hash: "hi-1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, high1, "[ANi] Frieren - 01.mkv", 1)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: high1.Hash, Auto: true})
		_, err := env.torrentOp.Get(t.Context(), dualEp.Hash)
		assert.NoError(t, err, "01+02.mkv must NOT be washed when only episode 1 is covered")

		high2 := env.addTorrent(downloader.Torrent{
			Hash: "hi-2", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 02.mkv",
			FileNames: []string{"[ANi] Frieren - 02.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t3)
		env.addTransferred(subHigh, high2, "[ANi] Frieren - 02.mkv", 2)

		high4 := env.addTorrent(downloader.Torrent{
			Hash: "hi-4", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 04.mkv",
			FileNames: []string{"[ANi] Frieren - 04.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t3)
		env.addTransferred(subHigh, high4, "[ANi] Frieren - 04.mkv", 4)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: high2.Hash, Auto: true})
		_, err = env.torrentOp.Get(t.Context(), dualEp.Hash)
		assert.Error(t, err, "01+02.mkv should be washed once both episode 1 and episode 2 are covered")

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: high4.Hash, Auto: true})
		_, err = env.torrentOp.Get(t.Context(), ambigRange.Hash)
		assert.NoError(t, err, "ambiguous multi-episode range 01-04.mkv must never be washed")
	})

	t.Run("scheduled group wash deletes torrents of a stopped subscription", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}

		t.Run("deletes present torrent with empty file metadata", func(t *testing.T) {
			env := newTestEnv(t, Config{}, nil, subA, subB)
			tA := env.addTorrent(downloader.Torrent{
				Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
				FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t1)
			env.addTransferred(subA, tA, "[ANi] Frieren - 01.mkv", 1)

			env.addTorrent(downloader.Torrent{
				Hash: "hb-processed", SubscriptionID: subB.SubscriptionID, Name: "[LoliHouse] Frieren - 01",
				FileNames: nil, Status: downloader.TorrentStatusTransferredError,
			}, t1)

			resp, err := env.svc.RunManual(t.Context(), RunReq{
				Mode:                  ModeScheduledGroup,
				TargetSubscriptionIDs: []string{"sub-b"},
			})
			require.NoError(t, err)
			assert.Equal(t, 1, resp.DeletedSubscriptions)
			assert.Equal(t, 1, resp.DeletedTorrents)
			assert.Empty(t, resp.Failures)
			assert.False(t, env.sub.has(subB.SubscriptionID))
		})

		t.Run("deletes stopped subscription even if another subscription records the same origin", func(t *testing.T) {
			env := newTestEnv(t, Config{}, nil, subA, subB)
			tA := env.addTorrent(downloader.Torrent{
				Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
				FileNames: []string{"shared.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t1)
			mediaPath := env.addTransferred(subA, tA, "shared.mkv", 1)

			tB := env.addTorrent(downloader.Torrent{
				Hash: "hb-dl-shared", SubscriptionID: subB.SubscriptionID, Name: "shared",
				FileNames: []string{"shared.mkv"}, Status: downloader.TorrentStatusTransferredError,
			}, t1)

			resp, err := env.svc.RunManual(t.Context(), RunReq{
				Mode:                  ModeScheduledGroup,
				TargetSubscriptionIDs: []string{"sub-b"},
			})
			require.NoError(t, err)
			assert.Equal(t, 1, resp.DeletedSubscriptions)
			assert.Equal(t, 1, resp.DeletedTorrents)
			assert.Empty(t, resp.Failures)
			assert.False(t, env.sub.has(subB.SubscriptionID))
			_, err = env.torrentOp.Get(t.Context(), tB.Hash)
			assert.Error(t, err)
			_, err = env.torrentOp.Get(t.Context(), tA.Hash)
			assert.NoError(t, err)
			assert.FileExists(t, mediaPath)
		})

		t.Run("deletes when GetDownloadStatuses confirms torrent absent from downloader", func(t *testing.T) {
			env := newTestEnv(t, Config{}, nil, subA, subB)
			tA := env.addTorrent(downloader.Torrent{
				Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
				FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t1)
			env.addTransferred(subA, tA, "[ANi] Frieren - 01.mkv", 1)

			env.addTorrent(downloader.Torrent{
				Hash: "hb-absent", SubscriptionID: subB.SubscriptionID, Name: "[LoliHouse] Frieren - 01",
				FileNames: nil, Status: downloader.TorrentStatusTransferredError,
			}, t1)
			env.dl.absentHashes["hb-absent"] = true

			resp, err := env.svc.RunManual(t.Context(), RunReq{
				Mode:                  ModeScheduledGroup,
				TargetSubscriptionIDs: []string{"sub-b"},
			})
			require.NoError(t, err)
			assert.Equal(t, 1, resp.DeletedSubscriptions)
			assert.False(t, env.sub.has("sub-b"))
		})

		t.Run("preserves subscription when downloader status is unavailable", func(t *testing.T) {
			env := newTestEnv(t, Config{}, nil, subA, subB)
			tA := env.addTorrent(downloader.Torrent{
				Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
				FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t1)
			env.addTransferred(subA, tA, "[ANi] Frieren - 01.mkv", 1)

			env.addTorrent(downloader.Torrent{
				Hash: "hb-offline", SubscriptionID: subB.SubscriptionID, Name: "[LoliHouse] Frieren - 01",
				FileNames: nil, Status: downloader.TorrentStatusTransferredError,
			}, t1)
			env.dl.statusErrHashes["hb-offline"] = errors.New("connection refused")

			resp, err := env.svc.RunManual(t.Context(), RunReq{
				Mode:                  ModeScheduledGroup,
				TargetSubscriptionIDs: []string{"sub-b"},
			})
			require.NoError(t, err)
			assert.Equal(t, 0, resp.DeletedSubscriptions)
			require.Len(t, resp.Failures, 1)
			assert.True(t, env.sub.has("sub-b"))
		})
	})

	t.Run("Fix6: cross-group origin path collision and same-sub ambiguity do not wash wrong torrent", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
		env := newTestEnv(t, Config{}, nil, subA, subB)

		tAOld := env.addTorrent(downloader.Torrent{
			Hash: "a-old", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"shared-ep01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		env.addTorrent(downloader.Torrent{
			Hash: "a-newer", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01v2.mkv",
			FileNames: []string{"[ANi] Frieren - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTorrent(downloader.Torrent{
			Hash: "b-newest-collision", SubscriptionID: subB.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"shared-ep01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t3)
		env.addTransferred(subA, tAOld, "shared-ep01.mkv", 1)

		resp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
		require.NoError(t, err)
		assert.Empty(t, resp.TorrentTargets, "newer torrent from another group sharing origin path must not cause Mode 3 wash")

		env2 := newTestEnv(t, Config{}, nil, subA)
		tDup1 := env2.addTorrent(downloader.Torrent{
			Hash: "a-dup-old", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"same-sub.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		env2.addTorrent(downloader.Torrent{
			Hash: "a-mid", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01v2.mkv",
			FileNames: []string{"[ANi] Frieren - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env2.addTorrent(downloader.Torrent{
			Hash: "a-dup-new", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01v3.mkv",
			FileNames: []string{"same-sub.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t3)
		env2.addTransferred(subA, tDup1, "same-sub.mkv", 1)

		resp2, err := env2.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
		require.NoError(t, err)
		assert.Empty(t, resp2.TorrentTargets, "ambiguous duplicate origin within same subscription must block Mode 3 wash")
	})

	t.Run("Fix7: offline or still-present downloader error does not fall back to local deletion", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}

		for _, tc := range []struct {
			name      string
			statusErr error
		}{
			{name: "downloader unreachable", statusErr: errors.New("connection refused")},
			{name: "torrent still exists in downloader", statusErr: nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)
				lowT := env.addTorrent(downloader.Torrent{
					Hash: "low-ep1", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
					FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
				}, t1)
				highT := env.addTorrent(downloader.Torrent{
					Hash: "high-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
					FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
				}, t2)
				env.addTransferred(subHigh, highT, "[ANi] Frieren - 01.mkv", 1)

				env.dl.failHashes[lowT.Hash] = errors.New("qbit timeout")
				if tc.statusErr != nil {
					env.dl.statusErrHashes[lowT.Hash] = tc.statusErr
				}

				env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highT.Hash, Auto: true})

				_, err := env.torrentOp.Get(t.Context(), lowT.Hash)
				assert.NoError(t, err, "DB row must stay intact when downloader deletion fails")
				assert.FileExists(t, filepath.Join(lowT.Path, lowT.FileNames[0]))
				notices := env.notifier.snapshot()
				require.Len(t, notices, 1)
				assert.Error(t, notices[0].Error)
				assert.Empty(t, notices[0].Deleted)
			})
		}
	})

	t.Run("Fix8: post-transfer Mode 1 and Mode 3 only wash candidates intersecting trigger episodes", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}

		env := newTestEnv(t, Config{
			EnablePriorityEpisodeWash:  true,
			EnableSameGroupVersionWash: true,
		}, nil, subHigh, subLow)

		lowEp1 := env.addTorrent(downloader.Torrent{
			Hash: "low-ep1", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		lowEp2 := env.addTorrent(downloader.Torrent{
			Hash: "low-ep2", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 02.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 02.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		lowPack := env.addTorrent(downloader.Torrent{
			Hash: "low-pack", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren 01-02",
			FileNames: []string{"pack/[LoliHouse] Frieren - 01.mkv", "pack/[LoliHouse] Frieren - 02.mkv"},
			Status:    downloader.TorrentStatusTransferred,
		}, t1)
		hiEp1v1 := env.addTorrent(downloader.Torrent{
			Hash: "hi-ep1-v1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		hiEp1v2 := env.addTorrent(downloader.Torrent{
			Hash: "hi-ep1-v2", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01v2.mkv",
			FileNames: []string{"[ANi] Frieren - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		hiEp2v1 := env.addTorrent(downloader.Torrent{
			Hash: "hi-ep2-v1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 02.mkv",
			FileNames: []string{"[ANi] Frieren - 02.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		hiEp2v2 := env.addTorrent(downloader.Torrent{
			Hash: "hi-ep2-v2", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 02v2.mkv",
			FileNames: []string{"[ANi] Frieren - 02v2.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t3)

		env.addTransferred(subHigh, hiEp1v2, "[ANi] Frieren - 01v2.mkv", 1)
		env.addTransferred(subHigh, hiEp2v2, "[ANi] Frieren - 02v2.mkv", 2)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: hiEp2v2.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), lowEp2.Hash)
		assert.Error(t, err, "low-priority E02 intersecting trigger must be washed")
		_, err = env.torrentOp.Get(t.Context(), lowPack.Hash)
		assert.Error(t, err, "low-priority 01-02 collection intersecting E02 and fully covered must be washed")
		_, err = env.torrentOp.Get(t.Context(), hiEp2v1.Hash)
		assert.Error(t, err, "same-group E02 v1 intersecting trigger must be washed")

		_, err = env.torrentOp.Get(t.Context(), lowEp1.Hash)
		assert.NoError(t, err, "unrelated low-priority E01 must NOT be washed when E02 transfers")
		_, err = env.torrentOp.Get(t.Context(), hiEp1v1.Hash)
		assert.NoError(t, err, "unrelated same-group E01 v1 must NOT be washed when E02 transfers")

		manualResp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeSameGroupVersion, DryRun: true})
		require.NoError(t, err)
		require.Len(t, manualResp.TorrentTargets, 1)
		assert.Equal(t, hiEp1v1.Hash, manualResp.TorrentTargets[0].Hash)
	})

	t.Run("Fix9: re-checks config after acquiring execMu for SubscriptionTorrentTransferred and TriggerScheduled", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}
		env := newTestEnv(t, Config{
			EnablePriorityEpisodeWash:  true,
			EnableScheduledGroupWash:   true,
			ScheduledWashCron:          "0 4 * * *",
			EnableSameGroupVersionWash: true,
		}, nil, subHigh, subLow)

		lowT := env.addTorrent(downloader.Torrent{
			Hash: "low-ep1", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		highT := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, highT, "[ANi] Frieren - 01.mkv", 1)

		env.svc.execMu.Lock()
		afterDone := make(chan struct{})
		go func() {
			env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highT.Hash, Auto: true})
			close(afterDone)
		}()
		schedDone := make(chan RunResp, 1)
		go func() {
			resp, err := env.svc.runScheduledGroup(t.Context(), TriggerScheduled, false, nil, "0 4 * * *")
			require.NoError(t, err)
			schedDone <- resp
		}()

		time.Sleep(30 * time.Millisecond)
		require.NoError(t, env.svc.Reload(&Config{
			EnablePriorityEpisodeWash:  false,
			EnableScheduledGroupWash:   true,
			ScheduledWashCron:          "0 5 * * *",
			EnableSameGroupVersionWash: false,
		}))
		env.svc.execMu.Unlock()

		<-afterDone
		schedResp := <-schedDone
		assert.Equal(t, 0, schedResp.DeletedSubscriptions)
		_, err := env.torrentOp.Get(t.Context(), lowT.Hash)
		assert.NoError(t, err, "disabled SubscriptionTorrentTransferred must not delete after waking up")
		assert.True(t, env.sub.has(subLow.SubscriptionID), "stale scheduled trigger must abort when schedule time changed")
	})

	t.Run("Fix12: partial Mode 2 deletion reports already-deleted torrents alongside failure", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}
		env := newTestEnv(t, Config{}, nil, subA, subB)

		tA := env.addTorrent(downloader.Torrent{
			Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		env.addTransferred(subA, tA, "[ANi] Frieren - 01.mkv", 1)

		tBOk := env.addTorrent(downloader.Torrent{
			Hash: "hb-1-ok", SubscriptionID: subB.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		tBFail := env.addTorrent(downloader.Torrent{
			Hash: "hb-2-fail", SubscriptionID: subB.SubscriptionID, Name: "[LoliHouse] Frieren - 02.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 02.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.dl.failHashes[tBFail.Hash] = errors.New("qbit timeout")

		var runs []events.WashRunFinished
		env.bus.WashRunFinished.Subscribe(func(_ context.Context, e events.WashRunFinished) error {
			runs = append(runs, e)
			return nil
		})
		resp, err := env.svc.RunManual(t.Context(), RunReq{
			Mode:                  ModeScheduledGroup,
			TargetSubscriptionIDs: []string{"sub-b"},
		})
		require.NoError(t, err)
		assert.Equal(t, 0, resp.DeletedSubscriptions)
		assert.Equal(t, 1, resp.DeletedTorrents)
		require.Len(t, resp.Failures, 1)
		assert.True(t, env.sub.has("sub-b"))
		_, err = env.torrentOp.Get(t.Context(), tBOk.Hash)
		assert.Error(t, err)
		_, err = env.torrentOp.Get(t.Context(), tBFail.Hash)
		assert.NoError(t, err)

		require.Len(t, runs, 1)
		require.Equal(t, resp.Failures, runs[0].Failures)
		require.Len(t, runs[0].Deleted, 1)
		assert.Equal(t, tBOk.Hash, runs[0].Deleted[0].TargetID)
		notices := env.notifier.snapshot()
		require.Len(t, notices, 1)
		assert.Error(t, notices[0].Error)
		require.Len(t, notices[0].Deleted, 1)
		assert.Equal(t, "torrent", notices[0].Deleted[0].TargetType)
		assert.Equal(t, tBOk.Name, notices[0].Deleted[0].TargetName)
	})
}

func TestRegression_ReviewRound2Fixes(t *testing.T) {
	t1 := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC)

	t.Run("Fix2: custom EpisodeLocation rejects multi-episode single file from wash", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true, EpisodeLocation: "- {ep}"}
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)

		dualEp := env.addTorrent(downloader.Torrent{
			Hash: "low-01-02", SubscriptionID: subLow.SubscriptionID, Name: "Show - 01+02.mkv",
			FileNames: []string{"Show - 01+02.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		high1 := env.addTorrent(downloader.Torrent{
			Hash: "hi-1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, high1, "[ANi] Frieren - 01.mkv", 1)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: high1.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), dualEp.Hash)
		assert.NoError(t, err, "multi-episode file matched via custom EpisodeLocation must not be washed")
	})

	t.Run("priority wash deletes candidate sharing a sidecar with another season", func(t *testing.T) {
		subS1High := subscriber.Bangumi{SubscriptionID: "sub-s1-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subS1Low := subscriber.Bangumi{SubscriptionID: "sub-s1-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
		subS2 := subscriber.Bangumi{SubscriptionID: "sub-s2", Name: "Frieren", Season: 2, ReleaseGroup: "ANi", Priority: 10, Active: true}
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subS1High, subS1Low, subS2)

		tS2 := env.addTorrent(downloader.Torrent{
			Hash: "s2-ep1", SubscriptionID: subS2.SubscriptionID, Name: "Shared - 01.mkv",
			FileNames: []string{"Shared - 01.mkv", "Shared - 01.sc.ass"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		env.addTransferred(subS2, tS2, "Shared - 01.mkv", 1)

		tS1Low := env.addTorrent(downloader.Torrent{
			Hash: "s1-lo-ep1", SubscriptionID: subS1Low.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv", "Shared - 01.sc.ass"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		tS1High := env.addTorrent(downloader.Torrent{
			Hash: "s1-hi-ep1", SubscriptionID: subS1High.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subS1High, tS1High, "[ANi] Frieren - 01.mkv", 1)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: tS1High.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), tS1Low.Hash)
		assert.Error(t, err)
		_, err = env.torrentOp.Get(t.Context(), tS2.Hash)
		assert.NoError(t, err)
	})

	t.Run("Fix4: dangling replacement symlink blocks Mode 1 and Mode 3 wash while valid symlink allows it", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
		env := newTestEnv(t, Config{
			EnablePriorityEpisodeWash:  true,
			EnableSameGroupVersionWash: true,
		}, nil, subHigh, subLow)

		lowT := env.addTorrent(downloader.Torrent{
			Hash: "low-ep1", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		highV1 := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1-v1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		highV2 := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1-v2", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01v2.mkv",
			FileNames: []string{"[ANi] Frieren - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)

		targetFile := filepath.Join(env.dlDir, "missing-high-source.mkv")
		linkPath := filepath.Join(env.mediaDir, "Frieren", "Season 1", "Frieren S01E01.mkv")
		require.NoError(t, os.MkdirAll(filepath.Dir(linkPath), 0755))
		require.NoError(t, os.Symlink(targetFile, linkPath))
		require.NoError(t, env.tfRepo.Set(t.Context(), transfer.FileTransferred{
			OriginFile:     filepath.Clean(filepath.Join(highV2.Path, highV2.FileNames[0])),
			BangumiName:    subHigh.Name,
			Season:         subHigh.Season,
			SubscriptionID: subHigh.SubscriptionID,
			NewFile:        linkPath,
			NewFileID:      "Frieren/1/1",
		}))

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highV2.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), lowT.Hash)
		assert.NoError(t, err, "low-priority playable torrent must not be washed when replacement is a dangling symlink")
		_, err = env.torrentOp.Get(t.Context(), highV1.Hash)
		assert.NoError(t, err, "same-group v1 torrent must not be washed when replacement is a dangling symlink")

		require.NoError(t, os.WriteFile(targetFile, []byte("playable"), 0644))
		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highV2.Hash, Auto: true})

		_, err = env.torrentOp.Get(t.Context(), lowT.Hash)
		assert.Error(t, err, "low-priority torrent should be washed once replacement symlink resolves to a file")
		_, err = env.torrentOp.Get(t.Context(), highV1.Hash)
		assert.Error(t, err, "same-group v1 torrent should be washed once replacement symlink resolves to a file")
	})

	t.Run("Fix6: Mode 2 re-verifies Active==false right before DeleteSubscription", func(t *testing.T) {
		subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
		subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}
		env := newTestEnv(t, Config{}, nil, subA, subB)

		tA := env.addTorrent(downloader.Torrent{
			Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		env.addTransferred(subA, tA, "[ANi] Frieren - 01.mkv", 1)

		env.addTorrent(downloader.Torrent{
			Hash: "hb-1", SubscriptionID: subB.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)

		env.dl.onDelete = func(hash string) {
			if hash == "hb-1" {
				env.sub.setActive("sub-b", true)
			}
		}

		resp, err := env.svc.RunManual(t.Context(), RunReq{
			Mode:                  ModeScheduledGroup,
			TargetSubscriptionIDs: []string{"sub-b"},
		})
		require.NoError(t, err)
		assert.Equal(t, 0, resp.DeletedSubscriptions)
		assert.Equal(t, 1, resp.SkippedCount)
		assert.True(t, env.sub.has("sub-b"), "subscription re-enabled mid-wash must not be deleted")
	})

	t.Run("Fix7: deleteTorrentSafely skips torrent reassigned to another subscription", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
		env := newTestEnv(t, Config{}, nil, subHigh, subLow)

		reassigned := env.addTorrent(downloader.Torrent{
			Hash: "reassigned-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)

		outcome, err := env.svc.deleteTorrentSafely(t.Context(), reassigned.Hash, subLow.SubscriptionID, downloader.TorrentStatusTransferred)
		require.NoError(t, err)
		assert.Equal(t, deleteOutcomeSkipped, outcome)
		_, err = env.torrentOp.Get(t.Context(), reassigned.Hash)
		assert.NoError(t, err)
		assert.FileExists(t, filepath.Join(reassigned.Path, reassigned.FileNames[0]))
	})

	t.Run("Fix9: absent torrent refuses os.Remove on lingering local files and cleans DB only after files are gone", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)

		lowT := env.addTorrent(downloader.Torrent{
			Hash: "low-qbit200", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
			FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		highT := env.addTorrent(downloader.Torrent{
			Hash: "high-ep1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, highT, "[ANi] Frieren - 01.mkv", 1)
		env.dl.absentHashes[lowT.Hash] = true

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highT.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), lowT.Hash)
		assert.NoError(t, err, "DB row must stay intact when absent torrent still has files on disk")
		assert.FileExists(t, filepath.Join(lowT.Path, lowT.FileNames[0]), "lingering file at stale path must not be deleted by os.Remove")

		require.NoError(t, os.Remove(filepath.Join(lowT.Path, lowT.FileNames[0])))
		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highT.Hash, Auto: true})

		_, err = env.torrentOp.Get(t.Context(), lowT.Hash)
		assert.Error(t, err, "DB row should be cleaned up once old path files are already gone")
	})
}

func TestRegression_ReviewRound3Fixes(t *testing.T) {
	t1 := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 5, 2, 10, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 5, 3, 10, 0, 0, 0, time.UTC)

	t.Run("Fix2: Chinese numeral multi-episode under custom EpisodeLocation washes only when all episodes are replaced", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true, EpisodeLocation: "第{ep}集"}
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)

		dualChinese := env.addTorrent(downloader.Torrent{
			Hash: "low-zh-12-13", SubscriptionID: subLow.SubscriptionID, Name: "Show 第十二集+第十三集.mkv",
			FileNames: []string{"Show 第十二集+第十三集.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		high12 := env.addTorrent(downloader.Torrent{
			Hash: "hi-12", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 12.mkv",
			FileNames: []string{"[ANi] Frieren - 12.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, high12, "[ANi] Frieren - 12.mkv", 12)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: high12.Hash, Auto: true})
		_, err := env.torrentOp.Get(t.Context(), dualChinese.Hash)
		assert.NoError(t, err, "Chinese multi-episode file must NOT be washed when only E12 is replaced")

		high13 := env.addTorrent(downloader.Torrent{
			Hash: "hi-13", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 13.mkv",
			FileNames: []string{"[ANi] Frieren - 13.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t3)
		env.addTransferred(subHigh, high13, "[ANi] Frieren - 13.mkv", 13)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: high13.Hash, Auto: true})
		_, err = env.torrentOp.Get(t.Context(), dualChinese.Hash)
		assert.Error(t, err, "Chinese multi-episode file should be washed once both E12 and E13 are replaced")
	})

	t.Run("Fix4: cross-season pack is rejected while untagged Season 2 torrent washes normally", func(t *testing.T) {
		subS1High := subscriber.Bangumi{SubscriptionID: "s1-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subS1Low := subscriber.Bangumi{SubscriptionID: "s1-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
		subS2High := subscriber.Bangumi{SubscriptionID: "s2-hi", Name: "Frieren", Season: 2, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subS2Low := subscriber.Bangumi{SubscriptionID: "s2-lo", Name: "Frieren", Season: 2, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subS1High, subS1Low, subS2High, subS2Low)

		crossSeasonPack := env.addTorrent(downloader.Torrent{
			Hash: "s1-cross-pack", SubscriptionID: subS1Low.SubscriptionID, Name: "Show S01+S02",
			FileNames: []string{"Show S01E01.mkv", "Show S02E01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		s1High := env.addTorrent(downloader.Torrent{
			Hash: "s1-hi-1", SubscriptionID: subS1High.SubscriptionID, Name: "[ANi] Show S01E01.mkv",
			FileNames: []string{"[ANi] Show S01E01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subS1High, s1High, "[ANi] Show S01E01.mkv", 1)

		s2LowUntagged := env.addTorrent(downloader.Torrent{
			Hash: "s2-lo-1", SubscriptionID: subS2Low.SubscriptionID, Name: "[LoliHouse] Show - 01.mkv",
			FileNames: []string{"[LoliHouse] Show - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		s2High := env.addTorrent(downloader.Torrent{
			Hash: "s2-hi-1", SubscriptionID: subS2High.SubscriptionID, Name: "[ANi] Show - 01.mkv",
			FileNames: []string{"[ANi] Show - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subS2High, s2High, "[ANi] Show - 01.mkv", 1)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: s1High.Hash, Auto: true})
		_, err := env.torrentOp.Get(t.Context(), crossSeasonPack.Hash)
		assert.NoError(t, err, "cross-season pack containing S02E01 under Season 1 must not be washed")

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: s2High.Hash, Auto: true})
		_, err = env.torrentOp.Get(t.Context(), s2LowUntagged.Hash)
		assert.Error(t, err, "untagged Season 2 torrent without explicit season marker should wash normally")
	})

	t.Run("Fix5: Mode 2 blocks DryRun and Execute when retained subscription media file is missing or dangling symlink", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			dangling bool
		}{
			{name: "missing library file", dangling: false},
			{name: "dangling library symlink", dangling: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: false}
				subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: false}
				env := newTestEnv(t, Config{}, nil, subA, subB)

				tA := env.addTorrent(downloader.Torrent{
					Hash: "ha-1", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
					FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
				}, t1)
				tB := env.addTorrent(downloader.Torrent{
					Hash: "hb-1", SubscriptionID: subB.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
					FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
				}, t1)

				mediaPath := filepath.Join(env.mediaDir, "Frieren", "Season 1", "Frieren S01E01.mkv")
				require.NoError(t, os.MkdirAll(filepath.Dir(mediaPath), 0755))
				missingTarget := filepath.Join(env.dlDir, "missing-target.mkv")
				if tc.dangling {
					require.NoError(t, os.Symlink(missingTarget, mediaPath))
				}
				require.NoError(t, env.tfRepo.Set(t.Context(), transfer.FileTransferred{
					OriginFile:     filepath.Clean(filepath.Join(tA.Path, tA.FileNames[0])),
					BangumiName:    subA.Name,
					Season:         subA.Season,
					SubscriptionID: subA.SubscriptionID,
					NewFile:        mediaPath,
					NewFileID:      "Frieren/1/1",
				}))

				dryResp, err := env.svc.RunManual(t.Context(), RunReq{Mode: ModeScheduledGroup, DryRun: true})
				require.NoError(t, err)
				assert.Empty(t, dryResp.SubscriptionTargets, "DryRun must return 0 targets when retained subscription has no accessible library file")

				execResp, err := env.svc.RunManual(t.Context(), RunReq{
					Mode:                  ModeScheduledGroup,
					DryRun:                false,
					TargetSubscriptionIDs: []string{subB.SubscriptionID},
				})
				require.NoError(t, err)
				assert.Empty(t, execResp.SubscriptionTargets)
				assert.Equal(t, 0, execResp.DeletedSubscriptions)
				assert.True(t, env.sub.has(subB.SubscriptionID), "Sub B must be preserved")
				_, err = env.torrentOp.Get(t.Context(), tB.Hash)
				assert.NoError(t, err, "Sub B torrent must be preserved")
				assert.FileExists(t, filepath.Join(tB.Path, tB.FileNames[0]))
			})
		}
	})

	t.Run("Fix6: torrent cleanup protects files at stale paths", func(t *testing.T) {
		t.Run("present torrent in downloader never triggers os.Remove on stale DB path", func(t *testing.T) {
			subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
			subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
			env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)

			staleDir := t.TempDir()
			unrelatedFile := filepath.Join(staleDir, "[LoliHouse] Frieren - 01.mkv")
			require.NoError(t, os.WriteFile(unrelatedFile, []byte("unrelated-reused-path"), 0644))
			require.NoError(t, env.torrentOp.Save(t.Context(), downloader.Torrent{
				Hash: "low-moved", SubscriptionID: subLow.SubscriptionID, Name: "[LoliHouse] Frieren - 01.mkv",
				Path: staleDir, FileNames: []string{"[LoliHouse] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			}))
			// Simulate torrent moved in qBittorrent: qBit reports it present and deletes at its real path, leaving staleDir untouched.
			env.dl.keepFilesHashes["low-moved"] = true

			highT := env.addTorrent(downloader.Torrent{
				Hash: "hi-1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
				FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t2)
			env.addTransferred(subHigh, highT, "[ANi] Frieren - 01.mkv", 1)

			env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: highT.Hash, Auto: true})

			_, err := env.torrentOp.Get(t.Context(), "low-moved")
			assert.Error(t, err, "DB row should be removed by downloader.DeleteTorrent")
			assert.FileExists(t, unrelatedFile, "unrelated file at stale DB Path must NEVER be deleted by os.Remove")
		})

		t.Run("absent torrent preserves lingering files and DB row until files are gone from disk", func(t *testing.T) {
			subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
			env := newTestEnv(t, Config{}, nil, subLow)

			tClean := env.addTorrent(downloader.Torrent{
				Hash: "absent-ok", SubscriptionID: subLow.SubscriptionID, Name: "ep1.mkv",
				FileNames: []string{"ep1.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t1)
			env.dl.absentHashes[tClean.Hash] = true

			outcome, err := env.svc.deleteTorrentSafely(t.Context(), tClean.Hash, subLow.SubscriptionID, downloader.TorrentStatusTransferred)
			require.Error(t, err)
			assert.Equal(t, deleteOutcomeFailed, outcome)
			assert.FileExists(t, filepath.Join(tClean.Path, "ep1.mkv"))
			preserved, getErr := env.torrentOp.Get(t.Context(), tClean.Hash)
			require.NoError(t, getErr, "DB row must stay intact when lingering file exists on disk")
			assert.Equal(t, []string{"ep1.mkv"}, preserved.FileNames)

			require.NoError(t, os.Remove(filepath.Join(tClean.Path, "ep1.mkv")))
			outcome, err = env.svc.deleteTorrentSafely(t.Context(), tClean.Hash, subLow.SubscriptionID, downloader.TorrentStatusTransferred)
			require.NoError(t, err)
			assert.Equal(t, deleteOutcomeDeleted, outcome)
			_, getErr = env.torrentOp.Get(t.Context(), tClean.Hash)
			assert.Error(t, getErr)
		})
	})
}

func TestRegression_ReviewRound4Fixes(t *testing.T) {
	t1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 6, 3, 10, 0, 0, 0, time.UTC)

	t.Run("Fix1: custom EpisodeLocation handles Chinese ideographic joiner, fractional episodes, and dot-separated tech tags", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLowZh := subscriber.Bangumi{SubscriptionID: "sub-lo-zh", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true, EpisodeLocation: "第{ep}集"}
		subLowDash := subscriber.Bangumi{SubscriptionID: "sub-lo-dash", Name: "Frieren", Season: 1, ReleaseGroup: "SweetSub", Priority: 5, Active: true, EpisodeLocation: "- {ep}"}
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLowZh, subLowDash)

		dualZh := env.addTorrent(downloader.Torrent{
			Hash: "low-zh-12-13", SubscriptionID: subLowZh.SubscriptionID, Name: "Show 第十二集、十三集.mkv",
			FileNames: []string{"Show 第十二集、十三集.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		fracEp := env.addTorrent(downloader.Torrent{
			Hash: "low-frac", SubscriptionID: subLowDash.SubscriptionID, Name: "Show - 01.5.mkv",
			FileNames: []string{"Show - 01.5.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		dot1080p := env.addTorrent(downloader.Torrent{
			Hash: "low-1080p", SubscriptionID: subLowDash.SubscriptionID, Name: "Show - 01.1080p.mkv",
			FileNames: []string{"Show - 01.1080p.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		dot264 := env.addTorrent(downloader.Torrent{
			Hash: "low-264", SubscriptionID: subLowDash.SubscriptionID, Name: "Show - 01.264.mkv",
			FileNames: []string{"Show - 01.264.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)

		hi1 := env.addTorrent(downloader.Torrent{
			Hash: "hi-1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 01.mkv",
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, hi1, "[ANi] Frieren - 01.mkv", 1)

		hi12 := env.addTorrent(downloader.Torrent{
			Hash: "hi-12", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 12.mkv",
			FileNames: []string{"[ANi] Frieren - 12.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, hi12, "[ANi] Frieren - 12.mkv", 12)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: hi1.Hash, Auto: true})
		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: hi12.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), dualZh.Hash)
		assert.NoError(t, err, "Show 第十二集、十三集.mkv must NOT be washed when only E12 is replaced")
		_, err = env.torrentOp.Get(t.Context(), fracEp.Hash)
		assert.NoError(t, err, "Show - 01.5.mkv must NOT be washed when E01 is replaced")
		_, err = env.torrentOp.Get(t.Context(), dot1080p.Hash)
		assert.Error(t, err, "Show - 01.1080p.mkv should wash normally when E01 is replaced")
		_, err = env.torrentOp.Get(t.Context(), dot264.Hash)
		assert.Error(t, err, "Show - 01.264.mkv should wash normally when E01 is replaced")

		hi13 := env.addTorrent(downloader.Torrent{
			Hash: "hi-13", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Frieren - 13.mkv",
			FileNames: []string{"[ANi] Frieren - 13.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t3)
		env.addTransferred(subHigh, hi13, "[ANi] Frieren - 13.mkv", 13)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: hi13.Hash, Auto: true})
		_, err = env.torrentOp.Get(t.Context(), dualZh.Hash)
		assert.Error(t, err, "Show 第十二集、十三集.mkv should wash once both E12 and E13 are replaced")
	})

	t.Run("Fix2: directory season mismatch and duplicate episode within same torrent block wash while matching Season 1 folder washes", func(t *testing.T) {
		subHigh := subscriber.Bangumi{SubscriptionID: "sub-hi", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
		subLow := subscriber.Bangumi{SubscriptionID: "sub-lo", Name: "Frieren", Season: 1, ReleaseGroup: "LoliHouse", Priority: 5, Active: true}
		env := newTestEnv(t, Config{EnablePriorityEpisodeWash: true}, nil, subHigh, subLow)

		crossSeasonDirPack := env.addTorrent(downloader.Torrent{
			Hash: "low-s1-s2-dirs", SubscriptionID: subLow.SubscriptionID, Name: "Show S01+S02 Pack",
			FileNames: []string{"S01/Show - 01.mkv", "S02/Show - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		dupEpSameSeason := env.addTorrent(downloader.Torrent{
			Hash: "low-dup-ep1", SubscriptionID: subLow.SubscriptionID, Name: "Show Main+Bonus",
			FileNames: []string{"Main/Show - 01.mkv", "Bonus/Show - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		singleS02Dir := env.addTorrent(downloader.Torrent{
			Hash: "low-s02-only", SubscriptionID: subLow.SubscriptionID, Name: "Show S02",
			FileNames: []string{"S02/Show - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)
		matchingS01Dir := env.addTorrent(downloader.Torrent{
			Hash: "low-s01-match", SubscriptionID: subLow.SubscriptionID, Name: "Show Season 1",
			FileNames: []string{"Season 1/Show - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t1)

		hi1 := env.addTorrent(downloader.Torrent{
			Hash: "hi-1", SubscriptionID: subHigh.SubscriptionID, Name: "[ANi] Show - 01.mkv",
			FileNames: []string{"[ANi] Show - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
		}, t2)
		env.addTransferred(subHigh, hi1, "[ANi] Show - 01.mkv", 1)

		env.bus.SubscriptionTorrentTransferred.Publish(t.Context(), events.SubscriptionTorrentTransferred{Hash: hi1.Hash, Auto: true})

		_, err := env.torrentOp.Get(t.Context(), crossSeasonDirPack.Hash)
		assert.NoError(t, err, "S01 + S02 multi-directory pack must NOT be washed")
		_, err = env.torrentOp.Get(t.Context(), dupEpSameSeason.Hash)
		assert.NoError(t, err, "torrent with duplicate episode across files must NOT be washed")
		_, err = env.torrentOp.Get(t.Context(), singleS02Dir.Hash)
		assert.NoError(t, err, "S02/Show - 01.mkv under Season 1 must NOT be washed")
		_, err = env.torrentOp.Get(t.Context(), matchingS01Dir.Hash)
		assert.Error(t, err, "Season 1/Show - 01.mkv under Season 1 should wash normally")
	})

	t.Run("Fix4: cleanup of absent torrents checks for lingering files", func(t *testing.T) {
		t.Run("absent torrent with lingering file at stale path returns WashFailure and preserves file and DB row", func(t *testing.T) {
			subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Show", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
			env := newTestEnv(t, Config{}, nil, subA)

			reusedDir := t.TempDir()
			v1 := env.addTorrent(downloader.Torrent{
				Hash: "v1-absent-reused", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Show - 01.mkv",
				Path: reusedDir, FileNames: []string{"[ANi] Show - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t1)
			v2 := env.addTorrent(downloader.Torrent{
				Hash: "v2-active", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Show - 01v2.mkv",
				FileNames: []string{"[ANi] Show - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t2)
			env.addTransferred(subA, v2, "[ANi] Show - 01v2.mkv", 1)
			env.dl.absentHashes[v1.Hash] = true

			resp, err := env.svc.RunManual(t.Context(), RunReq{
				Mode:         ModeSameGroupVersion,
				TargetHashes: []string{v1.Hash},
			})
			require.NoError(t, err)
			assert.Equal(t, 0, resp.DeletedTorrents)
			require.Len(t, resp.Failures, 1)
			assert.Equal(t, v1.Hash, resp.Failures[0].TargetID)
			assert.Contains(t, resp.Failures[0].Error, "无法确认归属")
			assert.FileExists(t, filepath.Join(reusedDir, "[ANi] Show - 01.mkv"))
			_, err = env.torrentOp.Get(t.Context(), v1.Hash)
			assert.NoError(t, err)
		})

		t.Run("absent torrent with files already gone on disk cleans DB row cleanly", func(t *testing.T) {
			subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Show", Season: 1, ReleaseGroup: "ANi", Priority: 10, Active: true}
			env := newTestEnv(t, Config{}, nil, subA)

			goneDir := t.TempDir()
			v1 := env.addTorrent(downloader.Torrent{
				Hash: "v1-absent-gone", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Show - 01.mkv",
				Path: goneDir, FileNames: []string{"[ANi] Show - 01.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t1)
			require.NoError(t, os.Remove(filepath.Join(goneDir, "[ANi] Show - 01.mkv")))
			v2 := env.addTorrent(downloader.Torrent{
				Hash: "v2-active", SubscriptionID: subA.SubscriptionID, Name: "[ANi] Show - 01v2.mkv",
				FileNames: []string{"[ANi] Show - 01v2.mkv"}, Status: downloader.TorrentStatusTransferred,
			}, t2)
			env.addTransferred(subA, v2, "[ANi] Show - 01v2.mkv", 1)
			env.dl.absentHashes[v1.Hash] = true

			resp, err := env.svc.RunManual(t.Context(), RunReq{
				Mode:         ModeSameGroupVersion,
				TargetHashes: []string{v1.Hash},
			})
			require.NoError(t, err)
			assert.Equal(t, 1, resp.DeletedTorrents)
			assert.Empty(t, resp.Failures)
			_, err = env.torrentOp.Get(t.Context(), v1.Hash)
			assert.Error(t, err)
		})
	})
}

func TestScheduledGroupTransferAttempts(t *testing.T) {
	kept := subscriber.Bangumi{SubscriptionID: "library", Name: "Frieren", Season: 1}
	mixed := subscriber.Bangumi{SubscriptionID: "mixed", Name: "Frieren", Season: 1}
	ready := subscriber.Bangumi{SubscriptionID: "ready", Name: "Frieren", Season: 1}
	env := newTestEnv(t, Config{EnableScheduledGroupWash: true}, nil, kept, mixed, ready)
	ctx := t.Context()

	add := func(id, hash string, status downloader.TorrentStatus) downloader.Torrent {
		return env.addTorrent(downloader.Torrent{
			Hash: hash, SubscriptionID: id, Status: status, FileNames: []string{hash + ".mkv"},
		}, time.Time{})
	}
	library := add(kept.SubscriptionID, "library-file", downloader.TorrentStatusTransferred)
	env.addTransferred(kept, library, library.FileNames[0], 1)
	add(mixed.SubscriptionID, "done", downloader.TorrentStatusTransferred)
	add(ready.SubscriptionID, "failed", downloader.TorrentStatusTransferredError)
	magnet := env.addTorrent(downloader.Torrent{
		Hash: "magnet", TaskID: "standalone", SubscriptionID: ready.SubscriptionID,
		Status: downloader.TorrentStatusDownloading, FileNames: []string{"magnet.mkv"},
	}, time.Time{})

	preview := func() []WashSubscriptionTarget {
		t.Helper()
		result, err := env.svc.RunManual(ctx, RunReq{Mode: ModeScheduledGroup, DryRun: true})
		require.NoError(t, err)
		return result.SubscriptionTargets
	}
	require.Len(t, preview(), 2)
	pending := add(mixed.SubscriptionID, "pending", downloader.TorrentStatusDownloaded)
	targets := preview()
	require.Len(t, targets, 1)
	assert.Equal(t, ready.SubscriptionID, targets[0].SubscriptionID)
	assert.Equal(t, []string{"failed"}, targets[0].TorrentNames)

	result, err := env.svc.RunManual(ctx, RunReq{Mode: ModeScheduledGroup, TargetSubscriptionIDs: []string{mixed.SubscriptionID}})
	require.NoError(t, err)
	assert.Equal(t, 1, result.SkippedCount)
	assert.Zero(t, result.DeletedTorrents)
	assert.True(t, env.sub.has(mixed.SubscriptionID))

	env.svc.runScheduledCronJob(env.svc.getConfig().ScheduledWashCron)
	assert.False(t, env.sub.has(ready.SubscriptionID))
	assert.True(t, env.sub.has(mixed.SubscriptionID))
	assert.Equal(t, []string{"failed"}, env.dl.deletedList)
	for _, hash := range []string{"done", "pending", magnet.Hash} {
		_, err := env.torrentOp.Get(ctx, hash)
		assert.NoError(t, err)
		assert.FileExists(t, filepath.Join(env.dlDir, hash+".mkv"))
	}

	require.NoError(t, env.torrentOp.SetTorrentStatus(ctx, pending.Hash, downloader.TorrentStatusTransferred, "", nil))
	targets = preview()
	require.Len(t, targets, 1)
	assert.Equal(t, mixed.SubscriptionID, targets[0].SubscriptionID)
	assert.Equal(t, 2, targets[0].TorrentCount)
	assert.Equal(t, []string{"done", "pending"}, targets[0].TorrentNames)
	env.svc.runScheduledCronJob(env.svc.getConfig().ScheduledWashCron)
	assert.False(t, env.sub.has(mixed.SubscriptionID))
	assert.ElementsMatch(t, []string{"failed", "done", "pending"}, env.dl.deletedList)
}

func TestScheduledGroupRechecksBeforeDeletingSubscription(t *testing.T) {
	keep := subscriber.Bangumi{SubscriptionID: "keep", Name: "Frieren", Season: 1}
	old := subscriber.Bangumi{SubscriptionID: "old", Name: "Frieren", Season: 1}
	env := newTestEnv(t, Config{}, nil, keep, old)
	library := env.addTorrent(downloader.Torrent{
		Hash: "library", SubscriptionID: keep.SubscriptionID, FileNames: []string{"library.mkv"}, Status: downloader.TorrentStatusTransferred,
	}, time.Time{})
	env.addTransferred(keep, library, library.FileNames[0], 1)
	env.addTorrent(downloader.Torrent{Hash: "old", SubscriptionID: old.SubscriptionID, Status: downloader.TorrentStatusTransferred}, time.Time{})
	env.dl.onDelete = func(_ string) {
		env.addTorrent(downloader.Torrent{Hash: "new", SubscriptionID: old.SubscriptionID, Status: downloader.TorrentStatusDownloaded}, time.Time{})
	}
	req := RunReq{Mode: ModeScheduledGroup, TargetSubscriptionIDs: []string{old.SubscriptionID}}
	result, err := env.svc.RunManual(t.Context(), req)
	require.NoError(t, err)
	assert.Equal(t, 1, result.DeletedTorrents)
	assert.Equal(t, 1, result.SkippedCount)
	assert.True(t, env.sub.has(old.SubscriptionID))
	_, err = env.torrentOp.Get(t.Context(), "new")
	require.NoError(t, err)

	env.dl.onDelete = nil
	require.NoError(t, env.torrentOp.SetTorrentStatus(t.Context(), "new", downloader.TorrentStatusTransferredError, "", nil))
	result, err = env.svc.RunManual(t.Context(), req)
	require.NoError(t, err)
	assert.Equal(t, 1, result.DeletedSubscriptions)
	assert.False(t, env.sub.has(old.SubscriptionID))
}

func TestScheduledGroupRechecksBeforeFirstTorrentDeletion(t *testing.T) {
	keep := subscriber.Bangumi{SubscriptionID: "library", Name: "Frieren", Season: 1}
	first := subscriber.Bangumi{SubscriptionID: "first", Name: "Frieren", Season: 1}
	next := subscriber.Bangumi{SubscriptionID: "next", Name: "Frieren", Season: 1}
	env := newTestEnv(t, Config{}, nil, keep, first, next)
	for _, sub := range []subscriber.Bangumi{keep, first, next} {
		torrent := env.addTorrent(downloader.Torrent{
			SubscriptionID: sub.SubscriptionID, Hash: sub.SubscriptionID, Status: downloader.TorrentStatusTransferred,
			FileNames: []string{sub.SubscriptionID + ".mkv"},
		}, time.Time{})
		if sub.SubscriptionID == keep.SubscriptionID {
			env.addTransferred(keep, torrent, torrent.FileNames[0], 1)
		}
	}
	env.dl.onDelete = func(hash string) {
		if hash == first.SubscriptionID {
			env.addTorrent(downloader.Torrent{
				Hash: "new", SubscriptionID: next.SubscriptionID, Status: downloader.TorrentStatusDownloading,
			}, time.Time{})
		}
	}
	result, err := env.svc.RunManual(t.Context(), RunReq{
		Mode: ModeScheduledGroup, TargetSubscriptionIDs: []string{first.SubscriptionID, next.SubscriptionID},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, result.DeletedSubscriptions)
	assert.Equal(t, 1, result.SkippedCount)
	assert.True(t, env.sub.has(next.SubscriptionID))
	assert.Equal(t, []string{first.SubscriptionID}, env.dl.deletedList)
	assert.FileExists(t, filepath.Join(env.dlDir, "next.mkv"))
}
