package web

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile/anito"
)

type stubTransfer struct {
	transfer.Interface
	files       []transfer.FileTransferred
	requests    []transfer.ListFileTransferredReq
	sourceScans int
}

func (s *stubTransfer) Transfer(context.Context, string) error { return nil }
func (s *stubTransfer) DeleteByOriginFile(context.Context, string) error {
	return nil
}
func (s *stubTransfer) ListTransferFiles(_ context.Context, req transfer.ListFileTransferredReq) ([]transfer.FileTransferred, error) {
	s.requests = append(s.requests, req)
	return s.files, nil
}
func (s *stubTransfer) VisitActiveSources(_ context.Context, visit func(transfer.FileTransferred)) error {
	s.sourceScans++
	for _, f := range s.files {
		if f.OriginFile != "" || f.NewFile != "" {
			visit(f)
		}
	}
	return nil
}
func (s *stubTransfer) DeleteTransferCache(context.Context, transfer.DeleteFileTransferredReq) error {
	return nil
}

func TestCardsSkipHistoryAndCleanableIDsRespectFilterAndSeason(t *testing.T) {
	ctrl := gomock.NewController(t)
	subs := subscriber.NewMockInterface(ctrl)
	torrents := downloader.NewMockTorrentOperator(ctrl)
	active := true
	req := subscriber.ListBangumiReq{Active: &active}
	items := []subscriber.Bangumi{
		{Name: "番剧", Season: 1, SubscriptionID: "a", Active: true},
		{Name: "番剧", Season: 1, SubscriptionID: "b", Active: true},
		{Name: "番剧", Season: 2, SubscriptionID: "c", Active: true},
	}
	subs.EXPECT().List(gomock.Any(), req).Return(items, nil)
	tr := &stubTransfer{files: []transfer.FileTransferred{
		{BangumiName: "番剧", Season: 1, OriginFile: "/dl/current.mkv"},
	}}
	w := New(Dependency{Subscriber: subs, TorrentOperator: torrents, Transfer: tr})
	cards, err := w.ListBangumis(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, cards, 2)
	assert.Empty(t, tr.requests)
	assert.Zero(t, tr.sourceScans)

	summary := req
	summary.SummaryOnly = true
	subs.EXPECT().List(gomock.Any(), summary).Return(items, nil)
	torrents.EXPECT().VisitTransferredFiles(gomock.Any(), []string{"a", "b"}, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ []string, visit func(downloader.Torrent)) error {
			visit(downloader.Torrent{SubscriptionID: "b", Path: "/dl", FileNames: []string{"old.mkv"}})
			return nil
		})
	ids, err := w.ListCleanableSubscriptionIDs(t.Context(), req)
	require.NoError(t, err)
	assert.Equal(t, 1, tr.sourceScans)
	assert.Empty(t, tr.requests)
	assert.ElementsMatch(t, []string{"a", "b"}, ids)
}

func TestListCleanableSubscriptionIDsByTransferFiles(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	subMock := subscriber.NewMockInterface(ctrl)
	torrentMock := downloader.NewMockTorrentOperator(ctrl)

	subMock.EXPECT().List(gomock.Any(), subscriber.ListBangumiReq{SummaryOnly: true}).Return([]subscriber.Bangumi{
		// 项目1：两个字幕组，组B第3集已完成但未在媒体库生效（且即使修改过 EpisodeOffset 也不受影响）
		{Name: "葬送的芙莉莲", Season: 1, ReleaseGroup: "字幕组A", SubscriptionID: "f-a", Priority: 10, Active: true, EpisodeOffset: -12},
		{Name: "葬送的芙莉莲", Season: 1, ReleaseGroup: "字幕组B", SubscriptionID: "f-b", Priority: 5, Active: true, EpisodeOffset: 5},
		// 项目2：两个字幕组，各自生效（且含一个未入库特典 SP 的同种子）
		{Name: "迷宫饭", Season: 1, ReleaseGroup: "字幕组A", SubscriptionID: "d-a", Priority: 10, Active: true},
		{Name: "迷宫饭", Season: 1, ReleaseGroup: "字幕组B", SubscriptionID: "d-b", Priority: 5, Active: true},
		// 项目3：单个字幕组，同集有 v1/v2，v2 在媒体库生效、v1 已完成未入库 -> 可清理
		{Name: "孤独摇滚", Season: 1, ReleaseGroup: "字幕组A", SubscriptionID: "b-a", Priority: 10, Active: true},
		// 项目4：只有一个未生效的已完成种子，但整个项目尚无任何媒体库生效文件 -> 不误标
		{Name: "无生效番", Season: 1, ReleaseGroup: "字幕组A", SubscriptionID: "n-a", Priority: 10, Active: true},
	}, nil)

	torrentMock.EXPECT().VisitTransferredFiles(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, ids []string, visit func(downloader.Torrent)) error {
			assert.ElementsMatch(t, []string{"f-a", "f-b", "d-a", "d-b", "b-a"}, ids)
			for _, t := range []downloader.Torrent{
				{
					Hash:           "h1",
					SubscriptionID: "f-a",
					Name:           "[A] Frieren - 03.mkv",
					Path:           "/downloads",
					FileNames:      []string{"[A] Frieren - 03.mkv"},
					Status:         downloader.TorrentStatusTransferred,
				},
				{
					Hash:           "h2",
					SubscriptionID: "f-b",
					Name:           "[B] Frieren - 03.mkv",
					Path:           "/downloads",
					FileNames:      []string{"[B] Frieren - 03.mkv"},
					Status:         downloader.TorrentStatusTransferred,
				},
				{
					Hash:           "h3",
					SubscriptionID: "d-a",
					Name:           "[A] Dungeon - 01",
					Path:           "/downloads",
					FileNames:      []string{"[A] Dungeon - 01.mkv", "[A] Dungeon - SP.mkv"},
					Status:         downloader.TorrentStatusTransferred,
				},
				{
					Hash:           "h4",
					SubscriptionID: "d-b",
					Name:           "[B] Dungeon - 02.mkv",
					Path:           "/downloads",
					FileNames:      []string{"[B] Dungeon - 02.mkv"},
					Status:         downloader.TorrentStatusTransferred,
				},
				{
					Hash:           "h5",
					SubscriptionID: "b-a",
					Name:           "[A] Bocchi - 01.mkv",
					Path:           "/downloads",
					FileNames:      []string{"[A] Bocchi - 01.mkv"},
					Status:         downloader.TorrentStatusTransferred,
				},
				{
					Hash:           "h6",
					SubscriptionID: "b-a",
					Name:           "[A] Bocchi - 01v2.mkv",
					Path:           "/downloads",
					FileNames:      []string{"[A] Bocchi - 01v2.mkv"},
					Status:         downloader.TorrentStatusTransferred,
				},
				{
					Hash:           "h7",
					SubscriptionID: "n-a",
					Name:           "[A] Empty - 01.mkv",
					Path:           "/downloads",
					FileNames:      []string{"[A] Empty - 01.mkv"},
					Status:         downloader.TorrentStatusTransferred,
				},
			} {
				visit(t)
			}
			return nil
		},
	)

	tr := &stubTransfer{
		files: []transfer.FileTransferred{
			{
				OriginFile:     filepath.Clean("/downloads/[A] Frieren - 03.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "f-a",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/S01E03.mkv",
				NewFileID:      "葬送的芙莉莲/1/3",
			},
			{
				OriginFile:     filepath.Clean("/downloads/[A] Dungeon - 01.mkv"),
				BangumiName:    "迷宫饭",
				Season:         1,
				SubscriptionID: "d-a",
				NewFile:        "/tv/迷宫饭/Season 1/S01E01.mkv",
				NewFileID:      "迷宫饭/1/1",
			},
			{
				OriginFile:     filepath.Clean("/downloads/[B] Dungeon - 02.mkv"),
				BangumiName:    "迷宫饭",
				Season:         1,
				SubscriptionID: "d-b",
				NewFile:        "/tv/迷宫饭/Season 1/S01E02.mkv",
				NewFileID:      "迷宫饭/1/2",
			},
			{
				OriginFile:     filepath.Clean("/downloads/[A] Bocchi - 01v2.mkv"),
				BangumiName:    "孤独摇滚",
				Season:         1,
				SubscriptionID: "b-a",
				NewFile:        "/tv/孤独摇滚/Season 1/S01E01.mkv",
				NewFileID:      "孤独摇滚/1/1",
			},
		},
	}

	w := New(Dependency{
		Subscriber:        subMock,
		TorrentOperator:   torrentMock,
		Transfer:          tr,
		BangumiFileParser: anito.NewParser(),
	})

	ids, err := w.ListCleanableSubscriptionIDs(t.Context(), subscriber.ListBangumiReq{})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"f-a", "f-b", "b-a"}, ids)
}

func TestGetBangumiEpisodes(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	subMock := subscriber.NewMockInterface(ctrl)
	torrentMock := downloader.NewMockTorrentOperator(ctrl)

	subA := subscriber.Bangumi{
		SubscriptionID: "sub-a",
		Name:           "葬送的芙莉莲",
		Season:         1,
		ReleaseGroup:   "字幕组A",
		Priority:       10,
		Active:         true,
	}
	subB := subscriber.Bangumi{
		SubscriptionID: "sub-b",
		Name:           "葬送的芙莉莲",
		Season:         1,
		ReleaseGroup:   "字幕组B",
		Priority:       5,
		Active:         true,
	}

	subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(subA, nil)
	subMock.EXPECT().List(gomock.Any(), subscriber.ListBangumiReq{
		Name:   "葬送的芙莉莲",
		Season: 1,
	}).Return([]subscriber.Bangumi{subB, subA}, nil)

	t1 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	torrentMock.EXPECT().List(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, filter downloader.TorrentFilter) ([]downloader.Torrent, int, error) {
			assert.ElementsMatch(t, []string{"sub-a", "sub-b"}, filter.SubscriptionIDs)
			return []downloader.Torrent{
				// 第 1 集：仅字幕组 A 有 v1 和 v2（同组多版本，不算跨组重复，但在总览中保留）
				{
					Hash:           "a-ep1-v1",
					SubscriptionID: "sub-a",
					Name:           "[A] Frieren - 01.mkv",
					Path:           "/dl/a",
					FileNames:      []string{"[A] Frieren - 01.mkv"},
					Status:         downloader.TorrentStatusTransferred,
					CreatedAt:      t1,
				},
				{
					Hash:           "a-ep1-v2",
					SubscriptionID: "sub-a",
					Name:           "[A] Frieren - 01v2.mkv",
					Path:           "/dl/a",
					FileNames:      []string{"[A] Frieren - 01v2.mkv"},
					Status:         downloader.TorrentStatusTransferred,
					CreatedAt:      t2,
				},
				// 第 3 集：字幕组 A 生效，字幕组 B 被覆盖
				{
					Hash:           "a-ep3",
					SubscriptionID: "sub-a",
					Name:           "[A] Frieren 01-12",
					Path:           "/dl/a",
					FileNames:      []string{"[A] Frieren - 03.mkv", "info.txt"},
					Status:         downloader.TorrentStatusTransferred,
					CreatedAt:      t1,
				},
				{
					Hash:           "b-ep3",
					SubscriptionID: "sub-b",
					Name:           "[B] Frieren - 03.mkv",
					Path:           "/dl/b",
					FileNames:      []string{"[B] Frieren - 03.mkv"},
					Status:         downloader.TorrentStatusTransferred,
					CreatedAt:      t2,
				},
				// 第 4、5 集：字幕组 B 合集种子包含第 4、5 集，字幕组 A 正在下载第 5 集
				{
					Hash:           "b-pack",
					SubscriptionID: "sub-b",
					Name:           "[B] Frieren S01 Pack",
					Path:           "/dl/b",
					FileNames:      []string{"[B] Frieren - 04.mkv", "[B] Frieren - 05.mkv", "README.txt"},
					Status:         downloader.TorrentStatusTransferred,
					CreatedAt:      t1,
				},
				{
					Hash:           "a-ep5",
					SubscriptionID: "sub-a",
					Name:           "[A] Frieren - 05.mkv",
					Path:           "/dl/a",
					Status:         downloader.TorrentStatusDownloading,
					CreatedAt:      t2,
				},
			}, 6, nil
		},
	)

	tr := &stubTransfer{
		files: []transfer.FileTransferred{
			{
				OriginFile:     filepath.Clean("/dl/a/[A] Frieren - 01v2.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "sub-a",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E01.mkv",
				NewFileID:      "葬送的芙莉莲/1/1",
			},
			{
				OriginFile:     filepath.Clean("/dl/a/[A] Frieren - 03.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "sub-a",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E03.mkv",
				NewFileID:      "葬送的芙莉莲/1/3",
			},
			{
				OriginFile:     filepath.Clean("/dl/b/[B] Frieren - 04.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "sub-b",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E04.mkv",
				NewFileID:      "葬送的芙莉莲/1/4",
			},
			{
				OriginFile:     filepath.Clean("/dl/b/[B] Frieren - 05.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "sub-b",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E05.mkv",
				NewFileID:      "葬送的芙莉莲/1/5",
			},
		},
	}

	dl := downloader.NewMockInterface(ctrl)
	dl.EXPECT().GetTorrentFileNames(gomock.Any(), "a-ep5").Return([]string{"[A] Frieren - 05.mkv"}, nil)
	w := New(Dependency{Downloader: dl,
		Subscriber:        subMock,
		TorrentOperator:   torrentMock,
		Transfer:          tr,
		BangumiFileParser: anito.NewParser(),
	})

	resp, err := w.GetBangumiEpisodes(t.Context(), "sub-a")
	require.NoError(t, err)
	assert.Equal(t, "葬送的芙莉莲", resp.BangumiName)
	assert.Equal(t, 1, resp.Season)
	assert.Equal(t, 2, resp.DuplicateEpisodeCount)
	require.Len(t, resp.ReleaseGroups, 2)
	assert.Equal(t, "字幕组A", resp.ReleaseGroups[0].ReleaseGroup)
	assert.Equal(t, "字幕组B", resp.ReleaseGroups[1].ReleaseGroup)

	// 返回全部本地有的 4 集：1、3、4、5
	require.Len(t, resp.Episodes, 4)

	ep1 := resp.Episodes[0]
	assert.Equal(t, 1, ep1.Episode)
	assert.False(t, ep1.Duplicated)

	ep3 := resp.Episodes[1]
	assert.Equal(t, 3, ep3.Episode)
	assert.True(t, ep3.Duplicated)
	assert.Equal(t, "字幕组A", ep3.ActiveReleaseGroup)
	require.Len(t, ep3.Files, 2)
	assert.Equal(t, "a-ep3", ep3.Files[0].TorrentHash)
	assert.False(t, ep3.Files[0].Collection)
	assert.Equal(t, EpisodeFileStatusActive, ep3.Files[0].EffectiveStatus)
	assert.Equal(t, "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E03.mkv", ep3.Files[0].LinkName)
	assert.Equal(t, "b-ep3", ep3.Files[1].TorrentHash)
	assert.Equal(t, EpisodeFileStatusSuperseded, ep3.Files[1].EffectiveStatus)

	ep4 := resp.Episodes[2]
	assert.Equal(t, 4, ep4.Episode)
	assert.False(t, ep4.Duplicated)
	require.Len(t, ep4.Files, 1)
	assert.True(t, ep4.Files[0].Collection)
	assert.Equal(t, EpisodeFileStatusActive, ep4.Files[0].EffectiveStatus)

	ep5 := resp.Episodes[3]
	assert.Equal(t, 5, ep5.Episode)
	assert.True(t, ep5.Duplicated)
	assert.Equal(t, "字幕组B", ep5.ActiveReleaseGroup)
	require.Len(t, ep5.Files, 2)
	assert.Equal(t, "b-pack", ep5.Files[0].TorrentHash)
	assert.True(t, ep5.Files[0].Collection)
	assert.Equal(t, EpisodeFileStatusActive, ep5.Files[0].EffectiveStatus)
	assert.Equal(t, "a-ep5", ep5.Files[1].TorrentHash)
	assert.False(t, ep5.Files[1].Collection)
	assert.Equal(t, EpisodeFileStatusDownloading, ep5.Files[1].EffectiveStatus)
}

func TestGetBangumiTorrentsEnrichesEffectiveStatusAndDuplicate(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	subMock := subscriber.NewMockInterface(ctrl)
	torrentMock := downloader.NewMockTorrentOperator(ctrl)

	subA := subscriber.Bangumi{
		SubscriptionID: "sub-a",
		Name:           "葬送的芙莉莲",
		Season:         1,
		ReleaseGroup:   "字幕组A",
		Priority:       10,
		Active:         true,
	}
	subB := subscriber.Bangumi{
		SubscriptionID: "sub-b",
		Name:           "葬送的芙莉莲",
		Season:         1,
		ReleaseGroup:   "字幕组B",
		Priority:       5,
		Active:         true,
	}

	torrentMock.EXPECT().List(gomock.Any(), gomock.Any()).Return([]downloader.Torrent{
		// 第 1 集：仅字幕组B有且已入库
		{
			Hash:           "b-ep1",
			SubscriptionID: "sub-b",
			Name:           "[B] Frieren - 01.mkv",
			Path:           "/dl/b",
			FileNames:      []string{"[B] Frieren - 01.mkv"},
			Status:         downloader.TorrentStatusTransferred,
		},
		// 第 2 集：被字幕组A覆盖
		{
			Hash:           "b-ep2",
			SubscriptionID: "sub-b",
			Name:           "[B] Frieren - 02.mkv",
			Path:           "/dl/b",
			FileNames:      []string{"[B] Frieren - 02.mkv"},
			Status:         downloader.TorrentStatusTransferred,
		},
		// 合集 03-04：03 被字幕组A覆盖，04 仍由字幕组B生效 => partial
		{
			Hash:           "b-pack",
			SubscriptionID: "sub-b",
			Name:           "[B] Frieren 03-04",
			Path:           "/dl/b",
			FileNames:      []string{"[B] Frieren - 03.mkv", "[B] Frieren - 04.mkv"},
			Status:         downloader.TorrentStatusTransferred,
		},
		// 第 5 集：已转移但媒体库里已删 => none
		{
			Hash:           "b-ep5",
			SubscriptionID: "sub-b",
			Name:           "[B] Frieren - 05.mkv",
			Path:           "/dl/b",
			FileNames:      []string{"[B] Frieren - 05.mkv"},
			Status:         downloader.TorrentStatusTransferred,
		},
	}, 4, nil)

	subMock.EXPECT().Get(gomock.Any(), "sub-b").Return(subB, nil)
	subMock.EXPECT().List(gomock.Any(), subscriber.ListBangumiReq{
		Name:   "葬送的芙莉莲",
		Season: 1,
	}).Return([]subscriber.Bangumi{subA, subB}, nil)

	torrentMock.EXPECT().List(gomock.Any(), downloader.TorrentFilter{
		SubscriptionIDs: []string{"sub-a"},
	}).Return([]downloader.Torrent{
		{
			Hash:           "a-ep2",
			SubscriptionID: "sub-a",
			Name:           "[A] Frieren - 02.mkv",
			Path:           "/dl/a",
			FileNames:      []string{"[A] Frieren - 02.mkv"},
			Status:         downloader.TorrentStatusTransferred,
		},
		{
			Hash:           "a-ep3",
			SubscriptionID: "sub-a",
			Name:           "[A] Frieren - 03.mkv",
			Path:           "/dl/a",
			FileNames:      []string{"[A] Frieren - 03.mkv"},
			Status:         downloader.TorrentStatusTransferred,
		},
	}, 2, nil)

	tr := &stubTransfer{
		files: []transfer.FileTransferred{
			{
				OriginFile:     filepath.Clean("/dl/b/[B] Frieren - 01.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "sub-b",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E01.mkv",
				NewFileID:      "葬送的芙莉莲/1/1",
			},
			{
				OriginFile:     filepath.Clean("/dl/a/[A] Frieren - 02.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "sub-a",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E02.mkv",
				NewFileID:      "葬送的芙莉莲/1/2",
			},
			{
				OriginFile:     filepath.Clean("/dl/a/[A] Frieren - 03.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "sub-a",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E03.mkv",
				NewFileID:      "葬送的芙莉莲/1/3",
			},
			{
				OriginFile:     filepath.Clean("/dl/b/[B] Frieren - 04.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "sub-b",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E04.mkv",
				NewFileID:      "葬送的芙莉莲/1/4",
			},
		},
	}

	w := New(Dependency{
		Subscriber:        subMock,
		TorrentOperator:   torrentMock,
		Transfer:          tr,
		BangumiFileParser: anito.NewParser(),
	})

	got, err := w.GetBangumiTorrents(t.Context(), "sub-b")
	require.NoError(t, err)
	require.Len(t, got, 4)

	byHash := make(map[string]Torrent)
	for _, item := range got {
		byHash[item.Hash] = item
	}

	assert.Equal(t, TorrentEffectiveStatusActive, byHash["b-ep1"].EffectiveStatus)
	assert.False(t, byHash["b-ep1"].Duplicated)

	assert.Equal(t, TorrentEffectiveStatusSuperseded, byHash["b-ep2"].EffectiveStatus)
	assert.Equal(t, "字幕组A", byHash["b-ep2"].ActiveReleaseGroup)
	assert.True(t, byHash["b-ep2"].Duplicated)

	assert.Equal(t, TorrentEffectiveStatusPartial, byHash["b-pack"].EffectiveStatus)
	assert.True(t, byHash["b-pack"].Duplicated)

	assert.Equal(t, TorrentEffectiveStatusNone, byHash["b-ep5"].EffectiveStatus)
	assert.False(t, byHash["b-ep5"].Duplicated)
}

func TestMultiEpisodeFileDuplicateDetectionAndOverview(t *testing.T) {
	subA := subscriber.Bangumi{
		SubscriptionID: "sub-a",
		Name:           "葬送的芙莉莲",
		Season:         1,
		ReleaseGroup:   "字幕组A",
		Priority:       10,
		Active:         true,
	}
	subB := subscriber.Bangumi{
		SubscriptionID: "sub-b",
		Name:           "葬送的芙莉莲",
		Season:         1,
		ReleaseGroup:   "字幕组B",
		Priority:       5,
		Active:         true,
	}
	t1 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

	torrentA := downloader.Torrent{
		Hash:           "a-ep1-2",
		SubscriptionID: "sub-a",
		Name:           "[A] Frieren - 01+02.mkv",
		Path:           "/dl/a",
		FileNames:      []string{"[A] Frieren - 01+02.mkv"},
		Status:         downloader.TorrentStatusTransferred,
		CreatedAt:      t1,
	}
	torrentB := downloader.Torrent{
		Hash:           "b-ep2",
		SubscriptionID: "sub-b",
		Name:           "[B] Frieren - 02.mkv",
		Path:           "/dl/b",
		FileNames:      []string{"[B] Frieren - 02.mkv"},
		Status:         downloader.TorrentStatusTransferred,
		CreatedAt:      t2,
	}
	tr := &stubTransfer{
		files: []transfer.FileTransferred{
			{
				OriginFile:     filepath.Clean("/dl/a/[A] Frieren - 01+02.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "sub-a",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E01.mkv",
				NewFileID:      "葬送的芙莉莲/1/1",
			},
			{
				OriginFile:     filepath.Clean("/dl/b/[B] Frieren - 02.mkv"),
				BangumiName:    "葬送的芙莉莲",
				Season:         1,
				SubscriptionID: "sub-b",
				NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E02.mkv",
				NewFileID:      "葬送的芙莉莲/1/2",
			},
		},
	}

	t.Run("no cleanable IDs while both torrents remain active in file_transferred", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		subMock := subscriber.NewMockInterface(ctrl)
		torrentMock := downloader.NewMockTorrentOperator(ctrl)
		subMock.EXPECT().List(gomock.Any(), subscriber.ListBangumiReq{SummaryOnly: true}).Return([]subscriber.Bangumi{subA, subB}, nil)
		torrentMock.EXPECT().VisitTransferredFiles(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, _ []string, visit func(downloader.Torrent)) error {
				visit(torrentA)
				visit(torrentB)
				return nil
			})

		w := New(Dependency{
			Subscriber:        subMock,
			TorrentOperator:   torrentMock,
			Transfer:          tr,
			BangumiFileParser: anito.NewParser(),
		})

		ids, err := w.ListCleanableSubscriptionIDs(t.Context(), subscriber.ListBangumiReq{})
		require.NoError(t, err)
		assert.Equal(t, []string{}, ids)
	})

	t.Run("GetBangumiTorrents uses the primary episode for duplicate detection", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		subMock := subscriber.NewMockInterface(ctrl)
		torrentMock := downloader.NewMockTorrentOperator(ctrl)
		torrentMock.EXPECT().List(gomock.Any(), gomock.Any()).Return([]downloader.Torrent{torrentA}, 1, nil)
		subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(subA, nil)
		subMock.EXPECT().List(gomock.Any(), subscriber.ListBangumiReq{Name: "葬送的芙莉莲", Season: 1}).Return([]subscriber.Bangumi{subA, subB}, nil)
		torrentMock.EXPECT().List(gomock.Any(), downloader.TorrentFilter{SubscriptionIDs: []string{"sub-b"}}).Return([]downloader.Torrent{torrentB}, 1, nil)

		w := New(Dependency{
			Subscriber:        subMock,
			TorrentOperator:   torrentMock,
			Transfer:          tr,
			BangumiFileParser: anito.NewParser(),
		})

		got, err := w.GetBangumiTorrents(t.Context(), "sub-a")
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.False(t, got[0].Duplicated)
		assert.Equal(t, TorrentEffectiveStatusActive, got[0].EffectiveStatus)
	})

	t.Run("GetBangumiEpisodes lists each file under its primary episode", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		subMock := subscriber.NewMockInterface(ctrl)
		torrentMock := downloader.NewMockTorrentOperator(ctrl)
		subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(subA, nil)
		subMock.EXPECT().List(gomock.Any(), subscriber.ListBangumiReq{Name: "葬送的芙莉莲", Season: 1}).Return([]subscriber.Bangumi{subA, subB}, nil)
		torrentMock.EXPECT().List(gomock.Any(), gomock.Any()).Return([]downloader.Torrent{torrentA, torrentB}, 2, nil)

		w := New(Dependency{
			Subscriber:        subMock,
			TorrentOperator:   torrentMock,
			Transfer:          tr,
			BangumiFileParser: anito.NewParser(),
		})

		resp, err := w.GetBangumiEpisodes(t.Context(), "sub-a")
		require.NoError(t, err)
		assert.Zero(t, resp.DuplicateEpisodeCount)
		require.Len(t, resp.Episodes, 2)

		ep1 := resp.Episodes[0]
		assert.Equal(t, 1, ep1.Episode)
		assert.False(t, ep1.Duplicated)
		require.Len(t, ep1.Files, 1)
		assert.Equal(t, "a-ep1-2", ep1.Files[0].TorrentHash)
		assert.Equal(t, "[A] Frieren - 01+02.mkv", ep1.Files[0].FileName)
		assert.False(t, ep1.Files[0].Collection)

		ep2 := resp.Episodes[1]
		assert.Equal(t, 2, ep2.Episode)
		assert.False(t, ep2.Duplicated)
		assert.Equal(t, "字幕组B", ep2.ActiveReleaseGroup)
		require.Len(t, ep2.Files, 1)
		assert.Equal(t, "b-ep2", ep2.Files[0].TorrentHash)
		assert.False(t, ep2.Files[0].Collection)
	})

	t.Run("GetBangumiEpisodes handles multi-episode file with custom EpisodeLocation", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		subACustom := subA
		subACustom.EpisodeLocation = "- {ep}"
		subBCustom := subB
		subBCustom.EpisodeLocation = "- {ep}"

		tACustom := downloader.Torrent{
			Hash:           "a-custom-1-2",
			SubscriptionID: subACustom.SubscriptionID,
			Name:           "Show - 01+02.mkv",
			Path:           "/dl/a",
			FileNames:      []string{"Show - 01+02.mkv"},
			Status:         downloader.TorrentStatusTransferred,
			CreatedAt:      t1,
		}
		tBCustom := downloader.Torrent{
			Hash:           "b-custom-2",
			SubscriptionID: subBCustom.SubscriptionID,
			Name:           "Show - 02.mkv",
			Path:           "/dl/b",
			FileNames:      []string{"Show - 02.mkv"},
			Status:         downloader.TorrentStatusTransferred,
			CreatedAt:      t2,
		}
		trCustom := &stubTransfer{
			files: []transfer.FileTransferred{
				{
					OriginFile:     filepath.Clean("/dl/a/Show - 01+02.mkv"),
					BangumiName:    "葬送的芙莉莲",
					Season:         1,
					SubscriptionID: subACustom.SubscriptionID,
					NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E01.mkv",
					NewFileID:      "葬送的芙莉莲/1/1",
				},
				{
					OriginFile:     filepath.Clean("/dl/b/Show - 02.mkv"),
					BangumiName:    "葬送的芙莉莲",
					Season:         1,
					SubscriptionID: subBCustom.SubscriptionID,
					NewFile:        "/tv/葬送的芙莉莲/Season 1/葬送的芙莉莲 S01E02.mkv",
					NewFileID:      "葬送的芙莉莲/1/2",
				},
			},
		}

		subMock := subscriber.NewMockInterface(ctrl)
		torrentMock := downloader.NewMockTorrentOperator(ctrl)
		subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(subACustom, nil)
		subMock.EXPECT().List(gomock.Any(), subscriber.ListBangumiReq{Name: "葬送的芙莉莲", Season: 1}).Return([]subscriber.Bangumi{subACustom, subBCustom}, nil)
		torrentMock.EXPECT().List(gomock.Any(), gomock.Any()).Return([]downloader.Torrent{tACustom, tBCustom}, 2, nil)

		w := New(Dependency{
			Subscriber:        subMock,
			TorrentOperator:   torrentMock,
			Transfer:          trCustom,
			BangumiFileParser: anito.NewParser(),
		})

		resp, err := w.GetBangumiEpisodes(t.Context(), "sub-a")
		require.NoError(t, err)
		assert.Zero(t, resp.DuplicateEpisodeCount)
		require.Len(t, resp.Episodes, 2)

		ep1 := resp.Episodes[0]
		assert.Equal(t, 1, ep1.Episode)
		assert.False(t, ep1.Duplicated)
		require.Len(t, ep1.Files, 1)
		assert.Equal(t, "a-custom-1-2", ep1.Files[0].TorrentHash)
		assert.False(t, ep1.Files[0].Collection)

		ep2 := resp.Episodes[1]
		assert.Equal(t, 2, ep2.Episode)
		assert.False(t, ep2.Duplicated)
		require.Len(t, ep2.Files, 1)
		assert.Equal(t, "b-custom-2", ep2.Files[0].TorrentHash)
		assert.False(t, ep2.Files[0].Collection)
	})
}
