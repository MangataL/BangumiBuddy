package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
	assrepo "github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/repository"
)

type torrentGetterStub struct {
	get func(hash string) (downloader.Torrent, error)
}

func (s torrentGetterStub) Get(_ context.Context, hash string) (downloader.Torrent, error) {
	return s.get(hash)
}

type taskGetterMagnetStub struct {
	magnet.Interface
	getTask func(id string) (magnet.Task, error)
}

func (s taskGetterMagnetStub) GetTask(_ context.Context, id string) (magnet.Task, error) {
	return s.getTask(id)
}

func newTestFontSubsetter(t *testing.T, fontDir string) *ass.Subsetter {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fonts.db")))
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	repo, err := assrepo.New(db)
	require.NoError(t, err)
	return ass.NewSubsetter(ass.NewFontMetaSet(fontDir, repo), ass.FontSubsetterConfig{})
}

func TestHandleCheckSubtitleMissingFontsAndImportFonts(t *testing.T) {
	ctx := t.Context()
	fontDir := t.TempDir()
	subsetter := newTestFontSubsetter(t, fontDir)

	libianData, err := os.ReadFile("../../../pkg/subtitle/ass/testdata/方正隶变_GBK.ttf")
	require.NoError(t, err)
	multiData, err := os.ReadFile("../../../pkg/subtitle/ass/testdata/multilingual.ttf")
	require.NoError(t, err)

	assContent := `[Script Info]
Title: check

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,方正隶变_GBK,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,2,2,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:05.00,Default,,0,0,0,,测试文字
`

	deps := Dependencies{SubtitleOperator: subsetter}

	// 1. 互斥校验
	_, err = handleCheckSubtitleMissingFonts(ctx, deps, checkSubtitleMissingFontsInput{})
	require.ErrorContains(t, err, "恰选其一")
	_, err = handleCheckSubtitleMissingFonts(ctx, deps, checkSubtitleMissingFontsInput{
		SubtitlePath: "/a.ass",
		Content:      assContent,
	})
	require.ErrorContains(t, err, "恰选其一")

	// 2. 内联 UTF-8 与 Base64 检测缺字
	res, err := handleCheckSubtitleMissingFonts(ctx, deps, checkSubtitleMissingFontsInput{Content: assContent})
	require.NoError(t, err)
	require.Equal(t, 1, res.CheckedFiles)
	require.True(t, res.HasMissing)
	require.Len(t, res.MissingFonts, 1)
	require.Equal(t, "方正隶变_GBK", res.MissingFonts[0].FontName)
	require.Equal(t, []string{"inline.ass"}, res.MissingFonts[0].Files)

	resB64, err := handleCheckSubtitleMissingFonts(ctx, deps, checkSubtitleMissingFontsInput{
		ContentBase64: base64.StdEncoding.EncodeToString([]byte(assContent)),
	})
	require.NoError(t, err)
	require.True(t, resB64.HasMissing)

	// 3. 按种子/任务检测时，叠加种子自带字体
	downloadDir := t.TempDir()
	showDir := filepath.Join(downloadDir, "Show")
	require.NoError(t, os.MkdirAll(filepath.Join(showDir, "fonts"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(showDir, "ep01.mkv"), []byte("v"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(showDir, "ep01.ass"), []byte(assContent), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(showDir, "fonts", "方正隶变_GBK.ttf"), libianData, 0644))

	torrent := downloader.Torrent{
		Hash: "hash-1",
		Path: downloadDir,
		FileNames: []string{
			"Show/ep01.mkv",
			"Show/ep01.ass",
			"Show/fonts/方正隶变_GBK.ttf",
		},
	}
	deps.Torrents = torrentGetterStub{get: func(hash string) (downloader.Torrent, error) {
		require.Equal(t, "hash-1", hash)
		return torrent, nil
	}}
	deps.Magnet = taskGetterMagnetStub{getTask: func(id string) (magnet.Task, error) {
		require.Equal(t, "task-1", id)
		return magnet.Task{TaskID: id, Status: magnet.TaskStatusInitSuccess, Torrent: magnet.Torrent{Hash: "hash-1"}}, nil
	}}

	taskRes, err := handleCheckSubtitleMissingFonts(ctx, deps, checkSubtitleMissingFontsInput{TaskID: "task-1"})
	require.NoError(t, err)
	require.True(t, taskRes.UsedTorrentFonts)
	require.False(t, taskRes.HasMissing)
	require.Equal(t, 1, taskRes.CheckedFiles)

	// 4. 服务器路径目录检测（仍未导入主库，应报缺字）
	dirRes, err := handleCheckSubtitleMissingFonts(ctx, deps, checkSubtitleMissingFontsInput{SubtitlePath: showDir})
	require.NoError(t, err)
	require.False(t, dirRes.UsedTorrentFonts)
	require.True(t, dirRes.HasMissing)
	require.Equal(t, []string{"ep01.ass"}, dirRes.MissingFonts[0].Files)

	// 5. MCP import_fonts 通过 Base64 + 公网 HTTPS 直链导入字体
	origClient := fontURLClient
	fontURLClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(multiData)),
				Header:     make(http.Header),
			}, nil
		}),
	}
	t.Cleanup(func() { fontURLClient = origClient })

	importRes, err := handleImportFonts(ctx, deps, importFontsInput{
		Files: []importFontFileItem{
			{FileName: "方正隶变_GBK.ttf", ContentBase64: base64.StdEncoding.EncodeToString(libianData)},
			{FileName: "multilingual.ttf", URL: "https://fonts.example.com/multilingual.ttf"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, 2, importRes.ImportedFiles)
	require.Equal(t, 2, importRes.AddedFaces)
	require.EqualValues(t, 2, importRes.Total)

	// 6. 导入后再次检测目录字幕，不再缺字
	dirResAfter, err := handleCheckSubtitleMissingFonts(ctx, deps, checkSubtitleMissingFontsInput{SubtitlePath: showDir})
	require.NoError(t, err)
	require.False(t, dirResAfter.HasMissing)
	require.Equal(t, 1, dirResAfter.CheckedFiles)

	// 7. 通过 sourcePath 重复导入应跳过，且非法 URL 被拦截
	pathImport, err := handleImportFonts(ctx, deps, importFontsInput{
		SourcePath: filepath.Join(showDir, "fonts", "方正隶变_GBK.ttf"),
	})
	require.NoError(t, err)
	require.Zero(t, pathImport.ImportedFiles)
	require.Equal(t, 1, pathImport.SkippedFiles)

	_, err = handleImportFonts(ctx, deps, importFontsInput{
		Files: []importFontFileItem{
			{FileName: "bad.ttf", URL: "http://127.0.0.1/bad.ttf"},
		},
	})
	require.ErrorContains(t, err, "公网 HTTPS")

	// 8. 下载中磁力任务（torrent.FileNames 为空）应校验确认状态、回退使用已选 task.Torrent.Files，并附未完成范围说明
	emptySubsetter := newTestFontSubsetter(t, t.TempDir())
	dlDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dlDir, "Show"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dlDir, "Show", "ep01.sc.ass"), []byte(assContent), 0644))

	taskStatus := magnet.TaskStatusWaitingForConfirmation
	dlDeps := Dependencies{
		SubtitleOperator: emptySubsetter,
		Torrents: torrentGetterStub{get: func(hash string) (downloader.Torrent, error) {
			return downloader.Torrent{Hash: hash, Path: dlDir}, nil
		}},
		Magnet: taskGetterMagnetStub{getTask: func(id string) (magnet.Task, error) {
			return magnet.Task{
				TaskID: id,
				Status: taskStatus,
				Torrent: magnet.Torrent{
					Hash: "hash-dl",
					Files: []magnet.TorrentFile{
						{FileName: "Show/ep01.mkv", Media: true, Download: true},
						{FileName: "Show/ep02.ass", Media: false, Download: true},
						{FileName: "Show/Fonts.zip", Media: false, Download: true},
					},
				},
			}, nil
		}},
	}
	// 未确认任务应拒绝检测（无论种子是否已提前带非空 FileNames）
	_, err = handleCheckSubtitleMissingFonts(ctx, dlDeps, checkSubtitleMissingFontsInput{TaskID: "task-dl"})
	require.ErrorContains(t, err, "尚未确认下载")

	unconfirmedWithFilesDeps := Dependencies{
		SubtitleOperator: emptySubsetter,
		Torrents: torrentGetterStub{get: func(hash string) (downloader.Torrent, error) {
			return downloader.Torrent{Hash: hash, Path: dlDir, FileNames: []string{"Show/ep01.mkv"}}, nil
		}},
		Magnet: dlDeps.Magnet,
	}
	_, err = handleCheckSubtitleMissingFonts(ctx, unconfirmedWithFilesDeps, checkSubtitleMissingFontsInput{TaskID: "task-dl"})
	require.ErrorContains(t, err, "尚未确认下载")

	// 已确认下载中：检出已上传旁挂字幕，并在 IncompleteWarning 说明尚未落盘的计划字幕与字体包
	taskStatus = magnet.TaskStatusInitSuccess
	dlRes, err := handleCheckSubtitleMissingFonts(ctx, dlDeps, checkSubtitleMissingFontsInput{TaskID: "task-dl"})
	require.NoError(t, err)
	require.Equal(t, 1, dlRes.CheckedFiles)
	require.True(t, dlRes.HasMissing)
	require.Equal(t, "方正隶变_GBK", dlRes.MissingFonts[0].FontName)
	require.Contains(t, dlRes.IncompleteWarning, "1 个计划字幕")
	require.Contains(t, dlRes.IncompleteWarning, "1 个计划字体/字体包")

	// 已确认下载中但尚无任何字幕落盘/上传：报错而非静默返回 hasMissing=false
	require.NoError(t, os.Remove(filepath.Join(dlDir, "Show", "ep01.sc.ass")))
	_, err = handleCheckSubtitleMissingFonts(ctx, dlDeps, checkSubtitleMissingFontsInput{TaskID: "task-dl"})
	require.ErrorContains(t, err, "尚未发现已落盘或已上传的字幕")

	// 已完成种子清单中的字体包被移走时，应在 _torrent_fonts 中给出诊断
	completedDeps := Dependencies{
		SubtitleOperator: emptySubsetter,
		Torrents: torrentGetterStub{get: func(hash string) (downloader.Torrent, error) {
			return downloader.Torrent{
				Hash:      hash,
				Path:      showDir,
				FileNames: []string{"ep01.ass", "Fonts.zip"},
			}, nil
		}},
	}
	missingFontArchiveRes, err := handleCheckSubtitleMissingFonts(ctx, completedDeps, checkSubtitleMissingFontsInput{TorrentHash: "hash-done"})
	require.NoError(t, err)
	require.Contains(t, missingFontArchiveRes.Errors, "_torrent_fonts")

	// 直接按 torrentHash 查询清单未就绪的种子应明确报错，不返回假阴性
	_, err = handleCheckSubtitleMissingFonts(ctx, dlDeps, checkSubtitleMissingFontsInput{TorrentHash: "hash-dl"})
	require.ErrorContains(t, err, "清单尚未就绪")
}
