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
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/notice"
	"github.com/MangataL/BangumiBuddy/internal/scrape"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile/anito"
)

type spyWasher struct {
	calls []struct {
		hash string
		auto bool
	}
}

func (s *spyWasher) AfterTorrentTransfer(_ context.Context, torrentHash string, auto bool) {
	s.calls = append(s.calls, struct {
		hash string
		auto bool
	}{hash: torrentHash, auto: auto})
}

type spySubNotifier struct {
	notice.Empty
	subTransferredCalls int
	taskCalls           int
}

func (s *spySubNotifier) NoticeSubscriptionTransferred(context.Context, notice.NoticeSubscriptionTransferredReq) error {
	s.subTransferredCalls++
	return nil
}

func (s *spySubNotifier) NoticeTaskTransferred(context.Context, notice.NoticeTaskTransferredReq) error {
	s.taskCalls++
	return nil
}

type noopScraper struct {
	scrape.Interface
	addCalls int
}

func (n *noopScraper) Enable() bool { return true }
func (n *noopScraper) AddMetadataFillTask(context.Context, scrape.AddMetadataFillTaskReq) error {
	n.addCalls++
	return nil
}

func TestTransfer_SkippedEpisodeUpdatesSubscriberAutoStopAndTriggersWasher(t *testing.T) {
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
	subMock.EXPECT().HandleEpisodeTransferred(gomock.Any(), "sub-low", 12).Return(nil)

	tfRepo := NewMockTransferFilesRepo(ctrl)
	tfRepo.EXPECT().Get(gomock.Any(), GetFileTransferredReq{NewFileID: "Frieren/1/12"}).Return(FileTransferred{
		SubscriptionID: "sub-high",
		NewFile:        "/tv/Frieren/Season 1/Frieren S01E12.mkv",
		NewFileID:      "Frieren/1/12",
	}, nil)

	torrentOp := downloader.NewMockTorrentOperator(ctrl)
	torrentOp.EXPECT().List(gomock.Any(), gomock.Any()).Return([]downloader.Torrent{torrent}, 1, nil)
	torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "low-ep12", downloader.TorrentStatusTransferred, "", gomock.Any()).Return(nil)

	notifier := &spySubNotifier{}
	scraper := &noopScraper{}
	washerSpy := &spyWasher{}

	tr := &Transfer{
		config:          Config{TransferType: "hardlink"},
		torrentOperator: torrentOp,
		subscriber:      subMock,
		bfParser:        anito.NewParser(),
		transferFiles:   tfRepo,
		notifier:        notifier,
		scraper:         scraper,
		washer:          washerSpy,
	}

	tr.transferDownloaded(t.Context())

	assert.Equal(t, 0, notifier.subTransferredCalls, "skipped episode should not send transfer notice")
	assert.Equal(t, 0, scraper.addCalls, "skipped episode should not enqueue scrape task")
	require.Len(t, washerSpy.calls, 1)
	assert.Equal(t, "low-ep12", washerSpy.calls[0].hash)
	assert.True(t, washerSpy.calls[0].auto)
}

func TestTransfer_WashHookManualErrorAndMagnet(t *testing.T) {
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
		subMock.EXPECT().HandleEpisodeTransferred(gomock.Any(), "sub-a", 1).Return(nil)

		tfRepo := NewMockTransferFilesRepo(ctrl)
		tfRepo.EXPECT().Get(gomock.Any(), gomock.Any()).Return(FileTransferred{}, ErrFileTransferredNotFound).Times(2)
		tfRepo.EXPECT().Set(gomock.Any(), gomock.Any()).Return(nil)

		torrentOp := downloader.NewMockTorrentOperator(ctrl)
		torrentOp.EXPECT().Get(gomock.Any(), "h-manual").Return(torrent, nil)
		torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "h-manual", downloader.TorrentStatusTransferred, "", gomock.Any()).Return(nil)

		washerSpy := &spyWasher{}
		tr := &Transfer{
			config:          Config{TransferType: t.Name(), TVPath: library, TVFormat: "{origin_name}"},
			torrentOperator: torrentOp,
			subscriber:      subMock,
			bfParser:        anito.NewParser(),
			transferFiles:   tfRepo,
			notifier:        &spySubNotifier{},
			scraper:         &noopScraper{},
			washer:          washerSpy,
		}

		require.NoError(t, tr.Transfer(t.Context(), "h-manual"))
		require.Len(t, washerSpy.calls, 1)
		assert.Equal(t, "h-manual", washerSpy.calls[0].hash)
		assert.False(t, washerSpy.calls[0].auto)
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

		washerSpy := &spyWasher{}
		tr := &Transfer{
			torrentOperator: torrentOp,
			subscriber:      subMock,
			notifier:        &spySubNotifier{},
			washer:          washerSpy,
		}

		err := tr.transferTorrent(t.Context(), torrent, true)
		require.Error(t, err)
		assert.Empty(t, washerSpy.calls)
	})

	t.Run("magnet task does not invoke washer", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		torrent := downloader.Torrent{
			Hash: "h-magnet", TaskID: "task-1", SubscriptionID: "", Path: t.TempDir(),
			FileNames: []string{}, Status: downloader.TorrentStatusDownloaded,
		}

		torrentOp := downloader.NewMockTorrentOperator(ctrl)
		torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "h-magnet", downloader.TorrentStatusTransferred, "", gomock.Any()).Return(nil)

		washerSpy := &spyWasher{}
		tr := &Transfer{
			torrentOperator: torrentOp,
			magnetManager:   taskManagerStub{task: magnet.Task{DownloadType: downloader.DownloadTypeTV}},
			notifier:        &spySubNotifier{},
			washer:          washerSpy,
		}

		require.NoError(t, tr.transferTorrent(t.Context(), torrent, true))
		assert.Empty(t, washerSpy.calls)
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
		tfRepo.EXPECT().Get(gomock.Any(), gomock.Any()).Return(FileTransferred{}, ErrFileTransferredNotFound).Times(2)
		tfRepo.EXPECT().Set(gomock.Any(), gomock.Any()).Return(errors.New("sqlite busy"))

		torrentOp := downloader.NewMockTorrentOperator(ctrl)
		torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "h-set-err", downloader.TorrentStatusTransferredError, gomock.Any(), gomock.Any()).Return(nil)

		washerSpy := &spyWasher{}
		tr := &Transfer{
			config:          Config{TransferType: t.Name(), TVPath: library, TVFormat: "{origin_name}"},
			torrentOperator: torrentOp,
			subscriber:      subMock,
			bfParser:        anito.NewParser(),
			transferFiles:   tfRepo,
			notifier:        &spySubNotifier{},
			scraper:         &noopScraper{},
			washer:          washerSpy,
		}

		err := tr.transferTorrent(t.Context(), torrent, true)
		require.Error(t, err)
		assert.Empty(t, washerSpy.calls)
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
		tfRepo.EXPECT().Get(gomock.Any(), gomock.Any()).Return(FileTransferred{}, ErrFileTransferredNotFound).Times(2)

		torrentOp := downloader.NewMockTorrentOperator(ctrl)
		torrentOp.EXPECT().SetTorrentStatus(gomock.Any(), "h-rel-err", downloader.TorrentStatusTransferredError, gomock.Any(), gomock.Any()).Return(nil)

		washerSpy := &spyWasher{}
		tr := &Transfer{
			config:          Config{TransferType: t.Name(), TVPath: library, TVFormat: "{origin_name}"},
			torrentOperator: torrentOp,
			subscriber:      subMock,
			bfParser:        anito.NewParser(),
			transferFiles:   tfRepo,
			notifier:        &spySubNotifier{},
			scraper:         &noopScraper{},
			washer:          washerSpy,
		}

		err := tr.transferTorrent(t.Context(), torrent, true)
		require.Error(t, err)
		assert.Empty(t, washerSpy.calls)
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

type funcWasher func(ctx context.Context, torrentHash string, auto bool)

func (f funcWasher) AfterTorrentTransfer(ctx context.Context, torrentHash string, auto bool) {
	f(ctx, torrentHash, auto)
}
