package transfer

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
	assrepo "github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/repository"
)

func TestPrepareTempFontSubsetterAutoCollectsByHardLink(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	fontDir := filepath.Join(root, "fontlib")
	downloadDir := filepath.Join(root, "downloads")
	showDir := filepath.Join(downloadDir, "Show Name")
	require.NoError(t, os.MkdirAll(fontDir, 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(showDir, "Video"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(showDir, "Fonts"), 0755))

	fontData, err := os.ReadFile("../../pkg/subtitle/ass/testdata/方正隶变_GBK.ttf")
	require.NoError(t, err)
	otherData, err := os.ReadFile("../../pkg/subtitle/ass/testdata/multilingual.ttf")
	require.NoError(t, err)

	// 视频和字体在同级目录；同时在 Video 旁放一个不属于种子清单的无关字体
	srcFont := filepath.Join(showDir, "Fonts", "方正隶变_GBK.ttf")
	require.NoError(t, os.WriteFile(srcFont, fontData, 0644))
	require.NoError(t, os.WriteFile(filepath.Join(showDir, "Video", "ep01.mkv"), []byte("video"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(showDir, "Video", "unrelated.ttf"), otherData, 0644))

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fonts.db")))
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	repo, err := assrepo.New(db)
	require.NoError(t, err)
	fms := ass.NewFontMetaSet(fontDir, repo)
	subsetter := ass.NewSubsetter(fms, ass.FontSubsetterConfig{})

	tr := &Transfer{fontSubsetter: subsetter}
	torrent := downloader.Torrent{
		Path: downloadDir,
		FileNames: []string{
			"Show Name/Video/ep01.mkv",
			"Show Name/Fonts/方正隶变_GBK.ttf",
		},
	}

	tempSubsetter, closeFn := tr.prepareTempFontSubsetter(ctx, torrent)
	require.NotNil(t, tempSubsetter)
	closeFn()

	// 验证仅收录清单内的字体，不混入同目录无关字体，且使用硬链接
	stats, err := subsetter.GetFontMetaSetStats(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, stats.Total)
	require.True(t, stats.InitDone)

	collectedPath := filepath.Join(fontDir, "collected", "方正隶变_GBK.ttf")
	srcInfo, err := os.Stat(srcFont)
	require.NoError(t, err)
	dstInfo, err := os.Stat(collectedPath)
	require.NoError(t, err)
	require.True(t, os.SameFile(srcInfo, dstInfo))
	require.NoFileExists(t, filepath.Join(fontDir, "collected", "unrelated.ttf"))
}

func TestFindTorrentFontFiles_IsolatesArchiveAndBlocksZipSlip(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	downloadDir := filepath.Join(root, "downloads")
	showDir := filepath.Join(downloadDir, "Show")
	require.NoError(t, os.MkdirAll(showDir, 0755))

	sentinelPath := filepath.Join(downloadDir, "sentinel.ttf")
	require.NoError(t, os.WriteFile(sentinelPath, []byte("original-user-file"), 0644))

	fontData, err := os.ReadFile("../../pkg/subtitle/ass/testdata/multilingual.ttf")
	require.NoError(t, err)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w1, err := zw.Create("../sentinel.ttf")
	require.NoError(t, err)
	_, err = w1.Write(fontData)
	require.NoError(t, err)
	w2, err := zw.Create("nested/safe.ttf")
	require.NoError(t, err)
	_, err = w2.Write(fontData)
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	archivePath := filepath.Join(showDir, "Fonts.zip")
	require.NoError(t, os.WriteFile(archivePath, buf.Bytes(), 0644))

	torrent := downloader.Torrent{
		Path:      downloadDir,
		FileNames: []string{"Show/Fonts.zip"},
	}

	files, cleanup, err := FindTorrentFontFiles(ctx, torrent)
	require.NoError(t, err)
	require.Len(t, files, 2)
	for _, f := range files {
		// 解压文件必须位于系统临时目录，绝不写入下载目录
		rel, relErr := filepath.Rel(downloadDir, f)
		require.True(t, relErr != nil || filepath.IsAbs(rel) || len(rel) >= 2 && rel[:2] == "..")
	}
	cleanup()

	// 下载目录原有文件毫发无损，且未在下载目录留下任何临时目录
	gotSentinel, err := os.ReadFile(sentinelPath)
	require.NoError(t, err)
	require.Equal(t, []byte("original-user-file"), gotSentinel)
	entries, err := os.ReadDir(showDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	// 同时验证 extractArchive 直接拒绝 Zip Slip 路径穿越
	err = extractArchive(ctx, archivePath, t.TempDir())
	require.ErrorContains(t, err, "路径越界")
}
