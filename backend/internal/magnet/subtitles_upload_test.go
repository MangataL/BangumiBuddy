package magnet

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
)

func TestManager_PreviewAddSubtitles_WithSubtitleFileNames(t *testing.T) {
	dir := t.TempDir()
	seasonDir := filepath.Join(dir, "Season 1")
	require.NoError(t, os.MkdirAll(seasonDir, 0755))
	// 预设一个已存在的同名字幕，用于验证 TargetExists 标记
	require.NoError(t, os.WriteFile(filepath.Join(seasonDir, "Show - 01.sc.ass"), []byte("old"), 0644))

	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	repo.EXPECT().GetTask(gomock.Any(), "task-tv").Return(Task{
		TaskID:       "task-tv",
		Status:       TaskStatusInitSuccess,
		DownloadType: downloader.DownloadTypeTV,
		Torrent: Torrent{
			Hash: "hash-1",
			Files: []TorrentFile{
				{FileName: "Season 1/Show - 01.mkv", Season: 1, Episode: 1, Media: true, Download: true},
				{FileName: "Season 1/Show - 02.mkv", Season: 1, Episode: 2, Media: true, Download: true},
			},
		},
	}, nil).AnyTimes()
	top := downloader.NewMockTorrentOperator(ctrl)
	top.EXPECT().Get(gomock.Any(), "hash-1").Return(downloader.Torrent{Path: dir}, nil).AnyTimes()
	parser := bangumifile.NewMockParser(ctrl)
	parser.EXPECT().Parse(gomock.Any(), "ep01.sc.ass", gomock.Any(), gomock.Any()).Return(bangumifile.BangumiFile{Episode: 1}, nil)
	parser.EXPECT().Parse(gomock.Any(), "ep02.tc.ass", gomock.Any(), gomock.Any()).Return(bangumifile.BangumiFile{Episode: 2}, nil)

	m := New(Dependency{Repository: repo, TorrentOp: top, BangumiFileParser: parser})

	resp, err := m.PreviewAddSubtitles(context.Background(), PreviewAddSubtitlesReq{
		TaskID:            "task-tv",
		SubtitleFileNames: []string{"ep01.sc.ass", "ep02.tc.ass"},
		DstPath:           "Season 1",
	})
	require.NoError(t, err)
	require.Len(t, resp.SubtileFiles, 2)
	require.Equal(t, AddSubtitlesResult{
		SubtitleFile:  "ep01.sc.ass",
		NewFileName:   "Show - 01.sc.ass",
		TargetPath:    filepath.Join(seasonDir, "Show - 01.sc.ass"),
		TargetRelPath: "Season 1/Show - 01.sc.ass",
		MediaFileName: "Show - 01.mkv",
		MediaFilePath: "Season 1/Show - 01.mkv",
		TargetExists:  true,
	}, resp.SubtileFiles["ep01.sc.ass"])
	require.Equal(t, AddSubtitlesResult{
		SubtitleFile:  "ep02.tc.ass",
		NewFileName:   "Show - 02.tc.ass",
		TargetPath:    filepath.Join(seasonDir, "Show - 02.tc.ass"),
		TargetRelPath: "Season 1/Show - 02.tc.ass",
		MediaFileName: "Show - 02.mkv",
		MediaFilePath: "Season 1/Show - 02.mkv",
		TargetExists:  false,
	}, resp.SubtileFiles["ep02.tc.ass"])

	// 校验互斥与非法文件名
	_, err = m.PreviewAddSubtitles(context.Background(), PreviewAddSubtitlesReq{
		TaskID:            "task-tv",
		SubtitlePath:      dir,
		SubtitleFileNames: []string{"ep01.sc.ass"},
	})
	require.Error(t, err)

	for _, bad := range [][]string{
		{"../escape.ass"},
		{"sub/ep01.ass"},
		{"ep01.zip"},
		{"ep01.ass", "ep01.ass"},
	} {
		_, err = m.PreviewAddSubtitles(context.Background(), PreviewAddSubtitlesReq{
			TaskID:            "task-tv",
			SubtitleFileNames: bad,
			DstPath:           "Season 1",
		})
		require.Error(t, err, "expected error for %v", bad)
	}
}

func TestManager_UploadSubtitles(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "linked")))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "Season 1"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Season 1", "Show - 01.ass"), []byte("old-content"), 0644))

	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	repo.EXPECT().GetTask(gomock.Any(), "task-1").Return(Task{
		TaskID: "task-1",
		Status: TaskStatusInitSuccess,
		Torrent: Torrent{
			Hash: "hash-1",
		},
	}, nil).AnyTimes()
	top := downloader.NewMockTorrentOperator(ctrl)
	top.EXPECT().Get(gomock.Any(), "hash-1").Return(downloader.Torrent{Path: dir}, nil).AnyTimes()

	m := New(Dependency{Repository: repo, TorrentOp: top})

	t.Run("原子写入并支持覆盖已有字幕", func(t *testing.T) {
		resp, err := m.UploadSubtitles(context.Background(), UploadSubtitlesReq{
			TaskID: "task-1",
			Subtitles: []UploadedSubtitle{
				{
					SourceName:    "ep01.ass",
					TargetRelPath: "Season 1/Show - 01.ass",
					Size:          int64(len("new-ep01")),
					Content:       strings.NewReader("new-ep01"),
				},
				{
					SourceName:    "ep02.srt",
					TargetRelPath: "Season 2/Show - 02.srt",
					Size:          int64(len("new-ep02")),
					Content:       strings.NewReader("new-ep02"),
				},
			},
		})
		require.NoError(t, err)
		require.Equal(t, 2, resp.SuccessCount)
		require.Equal(t, []string{"ep01.ass", "ep02.srt"}, resp.SucceededSources)
		require.Empty(t, resp.FailedDetails)

		data1, err := os.ReadFile(filepath.Join(dir, "Season 1", "Show - 01.ass"))
		require.NoError(t, err)
		require.Equal(t, "new-ep01", string(data1))
		data2, err := os.ReadFile(filepath.Join(dir, "Season 2", "Show - 02.srt"))
		require.NoError(t, err)
		require.Equal(t, "new-ep02", string(data2))
	})

	t.Run("拦截路径穿越、符号链接、非法格式、重复目标与超限", func(t *testing.T) {
		badCases := []UploadSubtitlesReq{
			{
				TaskID: "task-1",
				Subtitles: []UploadedSubtitle{
					{SourceName: "a.ass", TargetRelPath: "../outside.ass", Content: strings.NewReader("x")},
				},
			},
			{
				TaskID: "task-1",
				Subtitles: []UploadedSubtitle{
					{SourceName: "a.ass", TargetRelPath: "/etc/passwd.ass", Content: strings.NewReader("x")},
				},
			},
			{
				TaskID: "task-1",
				Subtitles: []UploadedSubtitle{
					{SourceName: "a.ass", TargetRelPath: "linked/escape.ass", Content: strings.NewReader("x")},
				},
			},
			{
				TaskID: "task-1",
				Subtitles: []UploadedSubtitle{
					{SourceName: "a.txt", TargetRelPath: "Season 1/not-sub.txt", Content: strings.NewReader("x")},
				},
			},
			{
				TaskID: "task-1",
				Subtitles: []UploadedSubtitle{
					{SourceName: "a.ass", TargetRelPath: "Season 1/dup.ass", Content: strings.NewReader("1")},
					{SourceName: "b.ass", TargetRelPath: "Season 1/dup.ass", Content: strings.NewReader("2")},
				},
			},
			{
				TaskID: "task-1",
				Subtitles: []UploadedSubtitle{
					{SourceName: "big.ass", TargetRelPath: "Season 1/big.ass", Size: MaxSubtitleFileSize + 1, Content: bytes.NewReader(nil)},
				},
			},
		}
		for i, tc := range badCases {
			_, err := m.UploadSubtitles(context.Background(), tc)
			require.Error(t, err, "case %d should fail", i)
		}
		// 确认符号链接目录内无文件写入
		entries, err := os.ReadDir(outside)
		require.NoError(t, err)
		require.Empty(t, entries)
	})
}
