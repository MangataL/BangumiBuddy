package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/meta"
	"github.com/MangataL/BangumiBuddy/internal/notice"
	"github.com/MangataL/BangumiBuddy/internal/scrape"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile/anito"
)

type transferEvents struct {
	bus      events.Bus
	files    []events.SubscriptionFileProcessed
	torrents []events.SubscriptionTorrentTransferred
}

func observeTransfers() *transferEvents {
	seen := &transferEvents{}
	seen.bus.SubscriptionFileProcessed.Subscribe(func(_ context.Context, e events.SubscriptionFileProcessed) error {
		seen.files = append(seen.files, e)
		return nil
	})
	seen.bus.SubscriptionTorrentTransferred.Subscribe(func(_ context.Context, e events.SubscriptionTorrentTransferred) error {
		seen.torrents = append(seen.torrents, e)
		return nil
	})
	return seen
}

type fileNotices struct {
	notice.Empty
	files []notice.NoticeSubscriptionTransferredReq
}

func (n *fileNotices) NoticeSubscriptionTransferred(_ context.Context, req notice.NoticeSubscriptionTransferredReq) error {
	n.files = append(n.files, req)
	return nil
}

type scrapeQueue struct {
	scrape.Repository
	files []scrape.MetadataCheckTask
}

func (q *scrapeQueue) Add(_ context.Context, task scrape.MetadataCheckTask) error {
	q.files = append(q.files, task)
	return nil
}

func TestTransfer_SkippedEpisodeUpdatesSubscriptionAndCompletesTorrent(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	root := t.TempDir()
	fileName := "[LoliHouse] Frieren - 12.mkv"
	require.NoError(t, os.WriteFile(filepath.Join(root, fileName), []byte("video"), 0644))

	subLow := subscriber.Bangumi{
		SubscriptionID: "sub-low",
		Name:           "Frieren",
		Season:         1,
		ReleaseGroup:   "LoliHouse",
		Priority:       5,
	}
	subHigh := subscriber.Bangumi{
		SubscriptionID: "sub-high",
		Name:           "Frieren",
		Season:         1,
		ReleaseGroup:   "ANi",
		Priority:       10,
	}
	torrent := downloader.Torrent{
		Hash:           "low-ep12",
		SubscriptionID: subLow.SubscriptionID,
		Path:           root,
		FileNames:      []string{fileName},
		Status:         downloader.TorrentStatusDownloaded,
	}

	subMock := subscriber.NewMockInterface(ctrl)
	subMock.EXPECT().Get(gomock.Any(), "sub-low").Return(subLow, nil)
	subMock.EXPECT().Get(gomock.Any(), "sub-high").Return(subHigh, nil)

	tfRepo := NewMockTransferFilesRepo(ctrl)
	tfRepo.EXPECT().Get(gomock.Any(), GetFileTransferredReq{OriginFile: filepath.Join(root, fileName)}).Return(FileTransferred{}, ErrFileTransferredNotFound)
	tfRepo.EXPECT().Get(gomock.Any(), GetFileTransferredReq{NewFileID: "Frieren/1/12"}).Return(FileTransferred{
		OriginFile:     "/dl/high/Frieren - 12.mkv",
		SubscriptionID: "sub-high",
		NewFile:        "/tv/Frieren/Season 1/Frieren S01E12.mkv",
		NewFileID:      "Frieren/1/12",
	}, nil)

	torrentOp := downloader.NewMockTorrentOperator(ctrl)
	torrentOp.EXPECT().List(gomock.Any(), gomock.Any()).Return([]downloader.Torrent{torrent}, 1, nil)
	torrentOp.EXPECT().Get(gomock.Any(), torrent.Hash).Return(torrent, nil)
	torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "low-ep12", downloader.TorrentStatusTransferred, "", gomock.Any()).Return(nil)

	seen := observeTransfers()
	notifier := &fileNotices{}
	notice.Subscribe(&seen.bus, notifier)
	subRepo := subscriber.NewMockRepository(ctrl)
	subRepo.EXPECT().Get(gomock.Any(), "sub-low").Return(subLow, nil)
	subRepo.EXPECT().UpdateLastAirEpisode(gomock.Any(), "sub-low", 12).Return(nil)
	subRepo.EXPECT().UpdateEpisodeTotalNum(gomock.Any(), "sub-low", 12).Return(nil)
	subRepo.EXPECT().StopSubscription(gomock.Any(), "sub-low").Return(nil)
	metaParser := meta.NewMockParser(ctrl)
	metaParser.EXPECT().GetSeasonEpisodeTotalNum(gomock.Any(), subLow.TMDBID, subLow.Season, gomock.Any()).Return(12, nil)
	subService := subscriber.NewSubscriber(subscriber.Dependency{Repository: subRepo, MetaParser: metaParser, Config: subscriber.Config{AutoStop: true}})
	seen.bus.SubscriptionFileProcessed.Subscribe(subService.OnSubscriptionFileProcessed)
	queue := &scrapeQueue{}
	scraper := scrape.NewScraper(scrape.Dependency{Repository: queue, Config: scrape.Config{Enable: true}})
	t.Cleanup(scraper.Close)
	seen.bus.SubscriptionFileProcessed.Subscribe(scraper.OnSubscriptionFileProcessed)

	tr := NewTransfer(Dependency{
		Config:            Config{TransferType: "hardlink"},
		TorrentOperator:   torrentOp,
		Subscriber:        subMock,
		BangumiFileParser: anito.NewParser(),
		TransferFiles:     tfRepo,
		Events:            &seen.bus,
	})

	tr.transferDownloaded(t.Context())

	assert.Empty(t, notifier.files, "skipped episode should not send transfer notice")
	assert.Empty(t, queue.files, "skipped episode should not enqueue scrape task")
	require.Len(t, seen.torrents, 1)
	assert.Equal(t, "low-ep12", seen.torrents[0].Hash)
	assert.True(t, seen.torrents[0].Auto)
}

func TestTransfer_TorrentEventScope(t *testing.T) {
	t.Run("manual Transfer invokes washer with auto=false", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		root, library := t.TempDir(), t.TempDir()
		fileName := "[ANi] Frieren - 01.mkv"
		require.NoError(t, os.WriteFile(filepath.Join(root, fileName), []byte("video"), 0644))
		RegisterFileTransfer(t.Name(), taskTestLink{})

		sub := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10}
		torrent := downloader.Torrent{
			Hash: "h-manual", SubscriptionID: sub.SubscriptionID, Path: root,
			FileNames: []string{fileName}, Status: downloader.TorrentStatusDownloaded,
		}

		subMock := subscriber.NewMockInterface(ctrl)
		subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(sub, nil)

		tfRepo := NewMockTransferFilesRepo(ctrl)
		tfRepo.EXPECT().Get(gomock.Any(), gomock.Any()).Return(FileTransferred{}, ErrFileTransferredNotFound).AnyTimes()
		tfRepo.EXPECT().Set(gomock.Any(), gomock.Any()).Return(nil)

		torrentOp := downloader.NewMockTorrentOperator(ctrl)
		torrentOp.EXPECT().Get(gomock.Any(), "h-manual").Return(torrent, nil)
		torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "h-manual", downloader.TorrentStatusTransferred, "", gomock.Any()).Return(nil)

		seen := observeTransfers()
		tr := NewTransfer(Dependency{
			Config:            Config{TransferType: t.Name(), TVPath: library, TVFormat: "{origin_name}"},
			TorrentOperator:   torrentOp,
			Subscriber:        subMock,
			BangumiFileParser: anito.NewParser(),
			TransferFiles:     tfRepo,
			Events:            &seen.bus,
		})

		require.NoError(t, tr.Transfer(t.Context(), "h-manual"))
		require.Len(t, seen.torrents, 1)
		assert.Equal(t, "h-manual", seen.torrents[0].Hash)
		assert.False(t, seen.torrents[0].Auto)
	})

	t.Run("transfer error does not invoke washer", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		torrent := downloader.Torrent{
			Hash: "h-err", SubscriptionID: "sub-a", Path: t.TempDir(),
			FileNames: []string{"[ANi] Frieren - 01.mkv"}, Status: downloader.TorrentStatusDownloaded,
		}

		subMock := subscriber.NewMockInterface(ctrl)
		subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(subscriber.Bangumi{}, errors.New("db down"))

		torrentOp := downloader.NewMockTorrentOperator(ctrl)
		torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "h-err", downloader.TorrentStatusTransferredError, gomock.Any(), gomock.Any()).Return(nil)

		seen := observeTransfers()
		tr := NewTransfer(Dependency{
			TorrentOperator: torrentOp,
			Subscriber:      subMock,
			Events:          &seen.bus,
		})

		err := tr.transferTorrent(t.Context(), torrent, true)
		require.Error(t, err)
		assert.Empty(t, seen.torrents)
	})

	t.Run("magnet task does not invoke washer", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		torrent := downloader.Torrent{
			Hash: "h-magnet", TaskID: "task-1", SubscriptionID: "", Path: t.TempDir(),
			FileNames: []string{"readme.txt"}, Status: downloader.TorrentStatusDownloaded,
		}

		torrentOp := downloader.NewMockTorrentOperator(ctrl)
		torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "h-magnet", downloader.TorrentStatusTransferred, "", gomock.Any()).Return(nil)

		seen := observeTransfers()
		tr := NewTransfer(Dependency{
			TorrentOperator: torrentOp,
			MagnetManager:   taskManagerStub{task: magnet.Task{TaskID: torrent.TaskID, Status: magnet.TaskStatusInitSuccess, Torrent: magnet.Torrent{Hash: torrent.Hash}, DownloadType: downloader.DownloadTypeTV}},
			Events:          &seen.bus,
		})

		require.NoError(t, tr.transferTorrent(t.Context(), torrent, true))
		assert.Empty(t, seen.torrents)
	})

	t.Run("transferFiles.Set error fails transfer, rolls back library files, and skips washer", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		root, library := t.TempDir(), t.TempDir()
		fileName := "[ANi] Frieren - 01.mkv"
		subFileName := "[ANi] Frieren - 01.sc.ass"
		nfoFileName := "[ANi] Frieren - 01.nfo"
		require.NoError(t, os.WriteFile(filepath.Join(root, fileName), []byte("video"), 0644))
		require.NoError(t, os.WriteFile(filepath.Join(root, subFileName), []byte("sub"), 0644))
		require.NoError(t, os.WriteFile(filepath.Join(library, nfoFileName), []byte("nfo"), 0644))
		RegisterFileTransfer(t.Name(), taskTestLink{})

		sub := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10}
		torrent := downloader.Torrent{
			Hash: "h-set-err", SubscriptionID: sub.SubscriptionID, Path: root,
			FileNames: []string{fileName, subFileName}, Status: downloader.TorrentStatusDownloaded,
		}

		subMock := subscriber.NewMockInterface(ctrl)
		subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(sub, nil)

		tfRepo := NewMockTransferFilesRepo(ctrl)
		tfRepo.EXPECT().Get(gomock.Any(), gomock.Any()).Return(FileTransferred{}, ErrFileTransferredNotFound).AnyTimes()
		tfRepo.EXPECT().Set(gomock.Any(), gomock.Any()).Return(errors.New("sqlite busy"))

		torrentOp := downloader.NewMockTorrentOperator(ctrl)
		torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "h-set-err", downloader.TorrentStatusTransferredError, gomock.Any(), gomock.Any()).Return(nil)

		seen := observeTransfers()
		tr := NewTransfer(Dependency{
			Config:            Config{TransferType: t.Name(), TVPath: library, TVFormat: "{origin_name}"},
			TorrentOperator:   torrentOp,
			Subscriber:        subMock,
			BangumiFileParser: anito.NewParser(),
			TransferFiles:     tfRepo,
			Events:            &seen.bus,
		})

		err := tr.transferTorrent(t.Context(), torrent, true)
		require.Error(t, err)
		assert.Empty(t, seen.torrents)
		assert.NoFileExists(t, filepath.Join(library, fileName))
		assert.NoFileExists(t, filepath.Join(library, subFileName))
		assert.FileExists(t, filepath.Join(library, nfoFileName))
		assert.FileExists(t, filepath.Join(root, fileName))
	})

	t.Run("transferRelatedFiles failure rolls back created media and partial related files", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		root, library := t.TempDir(), t.TempDir()
		fileName := "[ANi] Frieren - 01.mkv"
		sub1 := "[ANi] Frieren - 01.sc.ass"
		sub2 := "[ANi] Frieren - 01.tc.ass"
		nfoFileName := "[ANi] Frieren - 01.nfo"
		require.NoError(t, os.WriteFile(filepath.Join(root, fileName), []byte("video"), 0644))
		require.NoError(t, os.WriteFile(filepath.Join(root, sub1), []byte("sub1"), 0644))
		require.NoError(t, os.WriteFile(filepath.Join(root, sub2), []byte("sub2"), 0644))
		require.NoError(t, os.WriteFile(filepath.Join(library, nfoFileName), []byte("nfo"), 0644))

		RegisterFileTransfer(t.Name(), failOnSuffixTransfer{failSuffix: ".tc.ass"})

		sub := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, ReleaseGroup: "ANi", Priority: 10}
		torrent := downloader.Torrent{
			Hash: "h-rel-err", SubscriptionID: sub.SubscriptionID, Path: root,
			FileNames: []string{fileName, sub1, sub2}, Status: downloader.TorrentStatusDownloaded,
		}

		subMock := subscriber.NewMockInterface(ctrl)
		subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(sub, nil)

		tfRepo := NewMockTransferFilesRepo(ctrl)
		tfRepo.EXPECT().Get(gomock.Any(), gomock.Any()).Return(FileTransferred{}, ErrFileTransferredNotFound).AnyTimes()

		torrentOp := downloader.NewMockTorrentOperator(ctrl)
		torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "h-rel-err", downloader.TorrentStatusTransferredError, gomock.Any(), gomock.Any()).Return(nil)

		seen := observeTransfers()
		tr := NewTransfer(Dependency{
			Config:            Config{TransferType: t.Name(), TVPath: library, TVFormat: "{origin_name}"},
			TorrentOperator:   torrentOp,
			Subscriber:        subMock,
			BangumiFileParser: anito.NewParser(),
			TransferFiles:     tfRepo,
			Events:            &seen.bus,
		})

		err := tr.transferTorrent(t.Context(), torrent, true)
		require.Error(t, err)
		assert.Empty(t, seen.torrents)
		assert.NoFileExists(t, filepath.Join(library, fileName))
		assert.NoFileExists(t, filepath.Join(library, sub1))
		assert.NoFileExists(t, filepath.Join(library, sub2))
		assert.FileExists(t, filepath.Join(library, nfoFileName))
	})
}

type failOnSuffixTransfer struct {
	failSuffix string
}

func (f failOnSuffixTransfer) Transfer(ctx context.Context, src, dst string) (string, error) {
	if filepath.Ext(src) != "" && len(src) >= len(f.failSuffix) && src[len(src)-len(f.failSuffix):] == f.failSuffix {
		return "", errors.New("disk full")
	}
	return (taskTestLink{}).Transfer(ctx, src, dst)
}

func TestTransfer_PartialSubscriptionAndFailedFinalWrite(t *testing.T) {
	for _, tc := range []struct {
		name              string
		secondFileMissing bool
		writeErr          error
	}{
		{name: "second file fails", secondFileMissing: true},
		{name: "final status write fails", writeErr: errors.New("database is locked")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			root, library := t.TempDir(), t.TempDir()
			first, second := "[ANi] Frieren - 01.mkv", "[ANi] Frieren - 02.mkv"
			require.NoError(t, os.WriteFile(filepath.Join(root, first), []byte("video"), 0600))
			RegisterFileTransfer(t.Name(), taskTestLink{})
			torrent := downloader.Torrent{
				Hash: "batch", Name: "pack", SubscriptionID: "sub", Path: root, Status: downloader.TorrentStatusDownloaded,
				FileNames: []string{first},
			}
			wantState := downloader.TorrentStatusTransferred
			if tc.secondFileMissing {
				torrent.FileNames = append(torrent.FileNames, second)
				wantState = downloader.TorrentStatusTransferredError
			}

			seen := observeTransfers()
			n := &fileNotices{}
			notice.Subscribe(&seen.bus, n)
			sub := subscriber.Bangumi{SubscriptionID: "sub", Name: "Frieren", Season: 1, TMDBID: 123}
			repo := subscriber.NewMockRepository(ctrl)
			repo.EXPECT().Get(gomock.Any(), "sub").Return(sub, nil).Times(len(torrent.FileNames) + 1)
			repo.EXPECT().UpdateLastAirEpisode(gomock.Any(), "sub", 1).Return(nil)
			tmdb := meta.NewMockParser(ctrl)
			tmdb.EXPECT().GetSeasonEpisodeTotalNum(gomock.Any(), 123, 1, gomock.Any()).Return(0, nil)
			subService := subscriber.NewSubscriber(subscriber.Dependency{Repository: repo, MetaParser: tmdb})
			seen.bus.SubscriptionFileProcessed.Subscribe(subService.OnSubscriptionFileProcessed)
			queue := &scrapeQueue{}
			scraper := scrape.NewScraper(scrape.Dependency{Repository: queue, Config: scrape.Config{Enable: true}})
			t.Cleanup(scraper.Close)
			seen.bus.SubscriptionFileProcessed.Subscribe(scraper.OnSubscriptionFileProcessed)

			files := NewMockTransferFilesRepo(ctrl)
			files.EXPECT().Get(gomock.Any(), gomock.Any()).Return(FileTransferred{}, ErrFileTransferredNotFound).AnyTimes()
			files.EXPECT().Set(gomock.Any(), gomock.Any()).Return(nil)
			op := downloader.NewMockTorrentOperator(ctrl)
			op.EXPECT().Get(gomock.Any(), torrent.Hash).Return(torrent, nil)
			op.EXPECT().SetTorrentStatus(gomock.Any(), torrent.Hash, wantState, gomock.Any(), gomock.Any()).DoAndReturn(
				func(context.Context, string, downloader.TorrentStatus, string, *downloader.SetTorrentStatusOptions) error {
					require.Len(t, seen.files, len(torrent.FileNames))
					require.Empty(t, seen.torrents)
					return tc.writeErr
				},
			)
			tr := NewTransfer(Dependency{
				Events: &seen.bus, TorrentOperator: op, Subscriber: subService, TransferFiles: files, BangumiFileParser: anito.NewParser(),
				Config: Config{TransferType: t.Name(), TVPath: library, TVFormat: "{origin_name}"},
			})
			err := tr.Transfer(t.Context(), torrent.Hash)
			require.Error(t, err)
			if tc.writeErr != nil {
				require.ErrorIs(t, err, tc.writeErr)
			}
			require.Empty(t, seen.torrents)
			require.Equal(t, events.FileTransferred, seen.files[0].Outcome)
			require.Equal(t, filepath.Join(library, first), seen.files[0].LibraryPath)
			require.FileExists(t, seen.files[0].LibraryPath)
			require.Len(t, queue.files, 1)
			require.Equal(t, seen.files[0].LibraryPath, queue.files[0].FilePath)
			require.Len(t, n.files, len(torrent.FileNames))
			if tc.secondFileMissing {
				require.Equal(t, events.FileFailed, seen.files[1].Outcome)
				require.Error(t, seen.files[1].Err)
				require.Error(t, n.files[1].Error)
				require.NoFileExists(t, filepath.Join(library, second))
			}
		})
	}
}

func TestTransfer_EmptySubscriptionManifestIsNotSuccess(t *testing.T) {
	for _, auto := range []bool{false, true} {
		status := downloader.TorrentStatusDownloading
		if auto {
			status = downloader.TorrentStatusDownloaded
		}
		op := downloader.NewMockTorrentOperator(gomock.NewController(t))
		op.EXPECT().Get(t.Context(), "empty").Return(downloader.Torrent{
			SubscriptionID: "sub", Hash: "empty", Status: status,
		}, nil)
		seen := observeTransfers()
		worker := NewTransfer(Dependency{TorrentOperator: op, Events: &seen.bus})
		require.ErrorContains(t, worker.transferWhole(t.Context(), "empty", auto), "清单")
		assert.Empty(t, seen.files)
		assert.Empty(t, seen.torrents)
	}
}
