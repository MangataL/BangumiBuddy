package web

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
)

func TestListBangumisGroupsSubscriptionsByNameAndSeason(t *testing.T) {
	subscriptions := subscriber.NewMockInterface(gomock.NewController(t))
	req := subscriber.ListBangumiReq{}
	subscriptions.EXPECT().List(gomock.Any(), req).Return([]subscriber.Bangumi{
		{Name: "彻夜之歌", Season: 2, PosterURL: "poster-2", ReleaseGroup: "A", SubscriptionID: "s2-a"},
		{Name: "彻夜之歌", Season: 1, PosterURL: "poster-1", ReleaseGroup: "B", SubscriptionID: "s1-b"},
		{Name: "另一部番剧", Season: 1, ReleaseGroup: "A", SubscriptionID: "other"},
		{Name: "彻夜之歌", Season: 1, PosterURL: "poster-1", ReleaseGroup: "A", SubscriptionID: "s1-a"},
	}, nil)

	got, err := New(Dependency{Subscriber: subscriptions}).ListBangumis(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.ElementsMatch(t, []BangumiBase{
		{BangumiName: "彻夜之歌", Season: 1, PosterURL: "poster-1", ReleaseGroups: []ReleaseGroupSubsription{
			{ReleaseGroup: "A", SubscriptionID: "s1-a"}, {ReleaseGroup: "B", SubscriptionID: "s1-b"},
		}},
		{BangumiName: "彻夜之歌", Season: 2, PosterURL: "poster-2", ReleaseGroups: []ReleaseGroupSubsription{
			{ReleaseGroup: "A", SubscriptionID: "s2-a"},
		}},
		{BangumiName: "另一部番剧", Season: 1, ReleaseGroups: []ReleaseGroupSubsription{
			{ReleaseGroup: "A", SubscriptionID: "other"},
		}},
	}, got)
}

func TestWeb_ListDirs(t *testing.T) {
	tempDir := t.TempDir()

	// 创建测试目录结构
	// tempDir/
	//   empty_dir/
	//   dir_with_sub/
	//     sub_dir/
	//   dir_with_subs/
	//     test.ass
	//     test.srt
	//   dir_with_both/
	//     sub_dir2/
	//     test2.ass

	// 1. 空目录
	os.Mkdir(filepath.Join(tempDir, "empty_dir"), 0755)

	// 2. 只有子目录
	dirWithSub := filepath.Join(tempDir, "dir_with_sub")
	os.Mkdir(dirWithSub, 0755)
	os.Mkdir(filepath.Join(dirWithSub, "sub_dir"), 0755)

	// 3. 只有字幕文件
	dirWithSubs := filepath.Join(tempDir, "dir_with_subs")
	os.Mkdir(dirWithSubs, 0755)
	os.WriteFile(filepath.Join(dirWithSubs, "test.ass"), []byte(""), 0644)
	os.WriteFile(filepath.Join(dirWithSubs, "test.srt"), []byte(""), 0644)

	// 4. 既有子目录又有字幕
	dirWithBoth := filepath.Join(tempDir, "dir_with_both")
	os.Mkdir(dirWithBoth, 0755)
	os.Mkdir(filepath.Join(dirWithBoth, "sub_dir2"), 0755)
	os.WriteFile(filepath.Join(dirWithBoth, "test2.ass"), []byte(""), 0644)

	testCases := []struct {
		name    string
		fake    func(t *testing.T) Dependency
		path    string
		want    func(w *Web, base string) ListDirsResp
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "空路径-报错",
			fake: func(t *testing.T) Dependency {
				return Dependency{}
			},
			path: "",
			want: func(w *Web, base string) ListDirsResp {
				return ListDirsResp{}
			},
			wantErr: func(t assert.TestingT, err error, i ...interface{}) bool {
				return assert.Error(t, err) && assert.Contains(t, err.Error(), "有效")
			},
		},
		{
			name: "路径不存在-报错",
			fake: func(t *testing.T) Dependency {
				return Dependency{}
			},
			path: filepath.Join(tempDir, "non_existent"),
			want: func(w *Web, base string) ListDirsResp {
				return ListDirsResp{}
			},
			wantErr: assert.Error,
		},
		{
			name: "正常列出目录",
			fake: func(t *testing.T) Dependency {
				return Dependency{}
			},
			path: tempDir,
			want: func(w *Web, base string) ListDirsResp {
				return ListDirsResp{
					Dirs: []DirInfo{
						{
							Path:          filepath.Join(base, "dir_with_both"),
							Name:          "dir_with_both",
							HasDir:        true,
							SubtitleCount: 1,
						},
						{
							Path:          filepath.Join(base, "dir_with_sub"),
							Name:          "dir_with_sub",
							HasDir:        true,
							SubtitleCount: 0,
						},
						{
							Path:          filepath.Join(base, "dir_with_subs"),
							Name:          "dir_with_subs",
							HasDir:        false,
							SubtitleCount: 2,
						},
						{
							Path:          filepath.Join(base, "empty_dir"),
							Name:          "empty_dir",
							HasDir:        false,
							SubtitleCount: 0,
						},
					},
					FilePathSplit: string(filepath.Separator),
					FileRoots:     w.getFileRoots(),
					Files:         []FileInfo{},
				}
			},
			wantErr: assert.NoError,
		},
		{
			name: "列出包含字幕的目录",
			fake: func(t *testing.T) Dependency {
				return Dependency{}
			},
			path: dirWithSubs,
			want: func(w *Web, base string) ListDirsResp {
				return ListDirsResp{
					Dirs:          []DirInfo{},
					FilePathSplit: string(filepath.Separator),
					FileRoots:     w.getFileRoots(),
					Files: []FileInfo{
						{
							Path: filepath.Join(dirWithSubs, "test.ass"),
							Name: "test.ass",
							Size: 0,
						},
						{
							Path: filepath.Join(dirWithSubs, "test.srt"),
							Name: "test.srt",
							Size: 0,
						},
					},
				}
			},
			wantErr: assert.NoError,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			w := New(tc.fake(t)).(*Web)

			resp, err := w.ListDirs(context.Background(), tc.path)

			tc.wantErr(t, err)
			if err == nil {
				expected := tc.want(w, tempDir)
				assert.Equal(t, expected.FilePathSplit, resp.FilePathSplit)
				assert.Equal(t, expected.FileRoots, resp.FileRoots)
				// 目录顺序可能受系统影响，使用 ElementsMatch 比较
				assert.ElementsMatch(t, expected.Dirs, resp.Dirs)
				assert.ElementsMatch(t, expected.Files, resp.Files)
			}
		})
	}
}

func TestMagnetDownloadCompletionProgress(t *testing.T) {
	for _, status := range []downloader.TorrentStatus{downloader.TorrentStatusDownloading, downloader.TorrentStatusDownloaded} {
		t.Run(string(status), func(t *testing.T) {
			ctx := t.Context()
			ctrl := gomock.NewController(t)
			torrents := downloader.NewMockTorrentOperator(ctrl)
			client := downloader.NewMockInterface(ctrl)
			torrents.EXPECT().Get(ctx, "hash").Return(downloader.Torrent{Hash: "hash", Status: status}, nil)
			client.EXPECT().GetDownloadStatuses(ctx, []string{"hash"}).Return([]downloader.DownloadStatus{
				{Hash: "hash", Status: downloader.TorrentStatusDownloaded, Progress: 1},
			}, nil)
			repo := magnet.NewMockRepository(ctrl)
			repo.EXPECT().GetTask(ctx, "id").Return(magnet.Task{Status: magnet.TaskStatusInitSuccess, Torrent: magnet.Torrent{Hash: "hash"}}, nil)
			w := Web{torrentOperator: torrents, downloader: client, magnet: magnet.New(magnet.Dependency{Repository: repo})}
			task, err := w.GetMagnetTask(ctx, "id")
			require.NoError(t, err)
			assert.Equal(t, downloader.TorrentStatusDownloaded, task.DownloadStatus)
			assert.Equal(t, 1.0, task.Progress)
		})
	}
}

func TestRecentUpdatesEmptyPageSkipsSubscriptionLookup(t *testing.T) {
	ctrl := gomock.NewController(t)
	torrents := downloader.NewMockTorrentOperator(ctrl)
	torrents.EXPECT().List(gomock.Any(), gomock.Any()).Return([]downloader.Torrent{}, 7, nil)
	w := New(Dependency{TorrentOperator: torrents, Subscriber: subscriber.NewMockInterface(ctrl)})
	page, err := w.ListRecentUpdatedTorrents(t.Context(), ListRecentUpdatedTorrentsReq{Page: 2, PageSize: 10})
	require.NoError(t, err)
	require.Equal(t, 7, page.Total)
	require.Equal(t, []RecentUpdatedTorrent{}, page.Torrents)
}

func TestFillLinkFileClearsStaleLinkWhenRecordMissing(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	torrents := downloader.NewMockTorrentOperator(ctrl)
	torrents.EXPECT().Get(ctx, "hash").Return(downloader.Torrent{
		Hash: "hash", TaskID: "task-1", Path: "/downloads",
		Status: downloader.TorrentStatusTransferred, FileNames: []string{"ep1.mkv", "ep2.mkv"},
	}, nil)

	w := &Web{
		torrentOperator: torrents,
		transfer: &stubTransfer{files: []transfer.FileTransferred{
			{OriginFile: filepath.Join("/downloads", "ep2.mkv"), NewFile: "/library/S01E01.mkv"},
		}},
	}
	repo := magnet.NewMockRepository(ctrl)
	w.magnet = magnet.New(magnet.Dependency{Repository: repo})
	repo.EXPECT().GetTask(ctx, "task-1").Return(magnet.Task{
		TaskID: "task-1", Status: magnet.TaskStatusInitSuccess, DownloadType: downloader.DownloadTypeTV,
		Torrent: magnet.Torrent{
			Hash: "hash",
			Files: []magnet.TorrentFile{
				{FileName: "ep1.mkv", Media: true, Download: true, LinkFile: "/library/S01E01.mkv"},
				{FileName: "ep2.mkv", Media: true, Download: true},
			},
		},
	}, nil)
	got, err := w.GetMagnetTask(ctx, "task-1")
	require.NoError(t, err)
	assert.Empty(t, got.Torrent.Files[0].LinkFile)
	assert.Equal(t, "/library/S01E01.mkv", got.Torrent.Files[1].LinkFile)
}

func TestMagnetProgressUsesCurrentSelectedSize(t *testing.T) {
	for _, tc := range []struct {
		name       string
		live, want int64
	}{
		{"supplement in progress", 200, 200},
		{"size not reported", 0, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			ctrl := gomock.NewController(t)
			op := downloader.NewMockTorrentOperator(ctrl)
			client := downloader.NewMockInterface(ctrl)
			op.EXPECT().Get(ctx, "hash").Return(downloader.Torrent{Hash: "hash", Status: downloader.TorrentStatusDownloading}, nil)
			client.EXPECT().GetDownloadStatuses(ctx, []string{"hash"}).Return([]downloader.DownloadStatus{{Hash: "hash", Status: downloader.TorrentStatusDownloading, Progress: 0.5, Size: tc.live}}, nil)
			w := &Web{torrentOperator: op, downloader: client}
			task := magnet.Task{Status: magnet.TaskStatusInitSuccess, Torrent: magnet.Torrent{Hash: "hash", Size: 100}}
			repo := magnet.NewMockRepository(ctrl)
			repo.EXPECT().GetTask(ctx, "id").Return(task, nil)
			w.magnet = magnet.New(magnet.Dependency{Repository: repo})
			got, err := w.GetMagnetTask(ctx, "id")
			require.NoError(t, err)
			require.Equal(t, tc.want, got.Torrent.Size)
			require.Equal(t, 0.5, got.Progress)
		})
	}
}

func TestListDirsStopsCanceledRequest(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "subs"), 0700))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := (&Web{}).ListDirs(ctx, root)
	require.ErrorIs(t, err, context.Canceled)
}
