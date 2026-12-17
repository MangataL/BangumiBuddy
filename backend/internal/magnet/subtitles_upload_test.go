package magnet

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
)

type failingReader struct {
	prefix []byte
	sent   bool
}

func (r *failingReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		n := copy(p, r.prefix)
		return n, nil
	}
	return 0, errors.New("stream interrupted")
}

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

	t.Run("新建权限0644、覆盖保留0640，空流和中途断流不破坏旧文件且不留临时文件", func(t *testing.T) {
		freshPath := filepath.Join(dir, "Season 1", "fresh.srt")
		customModePath := filepath.Join(dir, "Season 1", "custom.srt")
		require.NoError(t, os.WriteFile(customModePath, []byte("keep-original"), 0640))
		require.NoError(t, os.Chmod(customModePath, 0640))

		// 1. 新建 0644 与覆盖保留 0640
		resp, err := m.UploadSubtitles(context.Background(), UploadSubtitlesReq{
			TaskID: "task-1",
			Subtitles: []UploadedSubtitle{
				{SourceName: "fresh.srt", TargetRelPath: "Season 1/fresh.srt", Size: 5, Content: strings.NewReader("hello")},
				{SourceName: "custom.srt", TargetRelPath: "Season 1/custom.srt", Size: 7, Content: strings.NewReader("updated")},
			},
		})
		require.NoError(t, err)
		require.Equal(t, 2, resp.SuccessCount)

		infoFresh, err := os.Stat(freshPath)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0644), infoFresh.Mode().Perm())

		infoCustom, err := os.Stat(customModePath)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0640), infoCustom.Mode().Perm())

		// 2. 空流与中途断流失败均保留旧文件且无 .bbsubupload-* 残留
		resp, err = m.UploadSubtitles(context.Background(), UploadSubtitlesReq{
			TaskID: "task-1",
			Subtitles: []UploadedSubtitle{
				{SourceName: "empty.srt", TargetRelPath: "Season 1/fresh.srt", Size: 0, Content: bytes.NewReader(nil)},
				{SourceName: "broken.srt", TargetRelPath: "Season 1/custom.srt", Size: 10, Content: &failingReader{prefix: []byte("partial")}},
			},
		})
		require.NoError(t, err)
		require.Equal(t, 0, resp.SuccessCount)
		require.Contains(t, resp.FailedDetails, "empty.srt")
		require.Contains(t, resp.FailedDetails, "broken.srt")

		gotFresh, err := os.ReadFile(freshPath)
		require.NoError(t, err)
		require.Equal(t, "hello", string(gotFresh))
		gotCustom, err := os.ReadFile(customModePath)
		require.NoError(t, err)
		require.Equal(t, "updated", string(gotCustom))

		entries, err := os.ReadDir(filepath.Join(dir, "Season 1"))
		require.NoError(t, err)
		for _, entry := range entries {
			require.False(t, strings.HasPrefix(entry.Name(), ".bbsubupload-"), "temp file leaked: %s", entry.Name())
		}
	})
}

func TestManager_AddSubtitles_SameFileAndHardlinkSafe(t *testing.T) {
	dir := t.TempDir()
	subPath := filepath.Join(dir, "Show - 01.ass")
	linkPath := filepath.Join(dir, "Show - 01.alias.ass")
	require.NoError(t, os.WriteFile(subPath, []byte("precious-subtitle"), 0644))
	require.NoError(t, os.Link(subPath, linkPath))

	m := New(Dependency{})
	// 默认保留原字幕，同路径与硬链接别名均不得截断清空
	resp := m.AddSubtitles(context.Background(), AddSubtitlesReq{
		SubtitleFiles: map[string]string{
			subPath:  subPath,
			linkPath: subPath,
		},
		PreserveOriginal: true,
	})
	require.Equal(t, 2, resp.SuccessCount)
	require.Empty(t, resp.FailedDetails)

	got, err := os.ReadFile(subPath)
	require.NoError(t, err)
	require.Equal(t, "precious-subtitle", string(got))

	// move 模式下同文件亦不得删除原文件
	resp = m.AddSubtitles(context.Background(), AddSubtitlesReq{
		SubtitleFiles:    map[string]string{subPath: subPath},
		PreserveOriginal: false,
	})
	require.Equal(t, 1, resp.SuccessCount)
	got, err = os.ReadFile(subPath)
	require.NoError(t, err)
	require.Equal(t, "precious-subtitle", string(got))

	// 大于 10MB 的服务器目录本地字幕（如 .sub）复制成功且内容完整，而浏览器上传同等大小仍被拒绝
	largeSrc := filepath.Join(dir, "large.sub")
	largeDst := filepath.Join(dir, "copied.sub")
	largePayload := bytes.Repeat([]byte("S"), int(MaxSubtitleFileSize)+128)
	require.NoError(t, os.WriteFile(largeSrc, largePayload, 0644))

	resp = m.AddSubtitles(context.Background(), AddSubtitlesReq{
		SubtitleFiles:    map[string]string{largeSrc: largeDst},
		PreserveOriginal: true,
	})
	require.Equal(t, 1, resp.SuccessCount)
	require.Empty(t, resp.FailedDetails)
	copiedData, err := os.ReadFile(largeDst)
	require.NoError(t, err)
	require.Equal(t, largePayload, copiedData)
}

func TestManager_Preview_LongestDottedPrefixAndZeroExtensionLevel(t *testing.T) {
	dir := t.TempDir()
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	top := downloader.NewMockTorrentOperator(ctrl)

	for _, order := range [][]TorrentFile{
		{
			{FileName: "Movies/Film.mkv", Media: true},
			{FileName: "Movies/Film.v2.mkv", Media: true},
		},
		{
			{FileName: "Movies/Film.v2.mkv", Media: true},
			{FileName: "Movies/Film.mkv", Media: true},
		},
	} {
		repo.EXPECT().GetTask(gomock.Any(), "task-prefix").Return(Task{
			TaskID:       "task-prefix",
			Status:       TaskStatusInitSuccess,
			DownloadType: downloader.DownloadTypeMovie,
			Torrent:      Torrent{Hash: "h1", Files: order},
		}, nil)
		top.EXPECT().Get(gomock.Any(), "h1").Return(downloader.Torrent{Path: dir}, nil)

		m := New(Dependency{Repository: repo, TorrentOp: top})
		resp, err := m.PreviewAddSubtitles(context.Background(), PreviewAddSubtitlesReq{
			TaskID:            "task-prefix",
			SubtitleFileNames: []string{"Film.v2.zh.srt"},
			DstPath:           "Movies",
		})
		require.NoError(t, err)
		got := resp.SubtileFiles["Film.v2.zh.srt"]
		require.Empty(t, got.Error)
		require.Equal(t, "Movies/Film.v2.mkv", got.MediaFilePath)
		require.Equal(t, "Movies/Film.v2.zh.srt", got.TargetRelPath)
	}

	// 扩展层级为 0 时非同名匹配在预览阶段直接报错
	zero := 0
	repo.EXPECT().GetTask(gomock.Any(), "task-ext0").Return(Task{
		TaskID:       "task-ext0",
		Status:       TaskStatusInitSuccess,
		DownloadType: downloader.DownloadTypeMovie,
		Torrent:      Torrent{Hash: "h2", Files: []TorrentFile{{FileName: "Show.mkv", Media: true}}},
	}, nil)
	top.EXPECT().Get(gomock.Any(), "h2").Return(downloader.Torrent{Path: dir}, nil)
	m := New(Dependency{Repository: repo, TorrentOp: top})
	resp, err := m.PreviewAddSubtitles(context.Background(), PreviewAddSubtitlesReq{
		TaskID:            "task-ext0",
		SubtitleFileNames: []string{"other.sc.ass"},
		DstPath:           "",
		ExtensionLevel:    &zero,
	})
	require.NoError(t, err)
	require.NotEmpty(t, resp.SubtileFiles["other.sc.ass"].Error)
	require.Empty(t, resp.SubtileFiles["other.sc.ass"].TargetRelPath)
	_ = io.EOF
}
