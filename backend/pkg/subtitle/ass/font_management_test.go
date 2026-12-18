package ass_test

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
	assrepo "github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/repository"
)

func newSQLiteFontMetaSet(t *testing.T, fontDir string) (*ass.FontMetaSet, ass.FontMetaRepository) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fonts.db")))
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	repo, err := assrepo.New(db)
	require.NoError(t, err)
	return ass.NewFontMetaSet(fontDir, repo), repo
}

func copyTestFont(t *testing.T, srcName, dstPath string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", srcName))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(dstPath), 0755))
	require.NoError(t, os.WriteFile(dstPath, data, 0644))
}

func makeFontZip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write(content)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestIncrementalSyncWithInodeRenameAndDelete(t *testing.T) {
	ctx := t.Context()
	fontDir := t.TempDir()
	font1 := filepath.Join(fontDir, "multi.ttf")
	font2 := filepath.Join(fontDir, "libian.ttf")
	copyTestFont(t, "multilingual.ttf", font1)
	copyTestFont(t, "方正隶变_GBK.ttf", font2)

	fms, repo := newSQLiteFontMetaSet(t, fontDir)

	// 1. 首次同步：全量初始化
	res, err := fms.Sync(ctx, false, false)
	require.NoError(t, err)
	require.Equal(t, 2, res.Added)
	require.Zero(t, res.Removed)
	require.EqualValues(t, 2, res.Total)

	// 2. 无变更再次同步：全部跳过
	res, err = fms.Sync(ctx, false, false)
	require.NoError(t, err)
	require.Zero(t, res.Added)
	require.Zero(t, res.Updated)
	require.Zero(t, res.Removed)
	require.Equal(t, 2, res.Unchanged)
	require.EqualValues(t, 2, res.Total)

	// 3. 同盘移动/重命名：Unix 下通过 (dev, ino, size, modTime) 免解析更新，无 inode 平台退化为删旧加新
	indexedBefore, err := repo.ListIndexedFiles(ctx)
	require.NoError(t, err)
	hasInode := indexedBefore[font1].Fingerprint.HasInode()

	movedPath := filepath.Join(fontDir, "sub", "multi_moved.ttf")
	require.NoError(t, os.MkdirAll(filepath.Dir(movedPath), 0755))
	require.NoError(t, os.Rename(font1, movedPath))

	res, err = fms.Sync(ctx, false, false)
	require.NoError(t, err)
	if hasInode {
		require.Zero(t, res.Added)
		require.Equal(t, 1, res.Updated)
		require.Zero(t, res.Removed)
	} else {
		require.Equal(t, 1, res.Added)
		require.Zero(t, res.Updated)
		require.Equal(t, 1, res.Removed)
	}
	require.Equal(t, 1, res.Unchanged)
	require.EqualValues(t, 2, res.Total)

	indexed, err := repo.ListIndexedFiles(ctx)
	require.NoError(t, err)
	_, hasMoved := indexed[movedPath]
	require.True(t, hasMoved)
	_, hasOld := indexed[font1]
	require.False(t, hasOld)

	// 4. 删除一个文件：增量移除
	require.NoError(t, os.Remove(font2))
	res, err = fms.Sync(ctx, false, false)
	require.NoError(t, err)
	require.Zero(t, res.Added)
	require.Zero(t, res.Updated)
	require.Equal(t, 1, res.Removed)
	require.Equal(t, 1, res.Unchanged)
	require.EqualValues(t, 1, res.Total)

	// 5. 强制全量重建
	res, err = fms.Sync(ctx, false, true)
	require.NoError(t, err)
	require.Equal(t, 1, res.Added)
	require.EqualValues(t, 1, res.Total)
}

func TestCollectFontsFromDirHardLinkAndDedup(t *testing.T) {
	ctx := t.Context()
	// 放同一父目录下确保在同一文件系统可硬链接。
	root := t.TempDir()
	fontDir := filepath.Join(root, "fonts")
	torrentDir := filepath.Join(root, "torrent_fonts")
	require.NoError(t, os.MkdirAll(fontDir, 0755))
	require.NoError(t, os.MkdirAll(torrentDir, 0755))

	// 主字体库初始仅有 multilingual.ttf
	copyTestFont(t, "multilingual.ttf", filepath.Join(fontDir, "multilingual.ttf"))
	fms, _ := newSQLiteFontMetaSet(t, fontDir)
	require.NoError(t, fms.Init(ctx, false))

	// 种子目录同时包含已收录字体和未收录字体
	srcExisting := filepath.Join(torrentDir, "multilingual.ttf")
	srcNew := filepath.Join(torrentDir, "方正隶变_GBK.ttf")
	copyTestFont(t, "multilingual.ttf", srcExisting)
	copyTestFont(t, "方正隶变_GBK.ttf", srcNew)

	res, err := fms.CollectFontsFromDir(ctx, torrentDir)
	require.NoError(t, err)
	require.Equal(t, 1, res.ImportedFiles)
	require.Equal(t, 1, res.AddedFaces)
	require.Equal(t, 1, res.SkippedFiles)
	require.EqualValues(t, 2, res.Total)

	collectedPath := filepath.Join(fontDir, "collected", "方正隶变_GBK.ttf")
	srcInfo, err := os.Stat(srcNew)
	require.NoError(t, err)
	dstInfo, err := os.Stat(collectedPath)
	require.NoError(t, err)
	require.True(t, os.SameFile(srcInfo, dstInfo), "同文件系统下应使用硬链接而非复制")

	// 删掉种子源文件后，硬链接保留的字体依然可用
	require.NoError(t, os.Remove(srcNew))
	_, err = os.Stat(collectedPath)
	require.NoError(t, err)

	// 再次收录同一批文件应全部跳过
	copyTestFont(t, "方正隶变_GBK.ttf", srcNew)
	res2, err := fms.CollectFontsFromDir(ctx, torrentDir)
	require.NoError(t, err)
	require.Zero(t, res2.ImportedFiles)
	require.Equal(t, 2, res2.SkippedFiles)

	// 后续增量同步应识别 collected 文件为未变化
	syncRes, err := fms.Sync(ctx, false, false)
	require.NoError(t, err)
	require.Zero(t, syncRes.Added)
	require.Zero(t, syncRes.Updated)
	require.Equal(t, 2, syncRes.Unchanged)
}

func TestImportFontsUploadAndArchiveAndPath(t *testing.T) {
	ctx := t.Context()
	fontDir := t.TempDir()
	fms, _ := newSQLiteFontMetaSet(t, fontDir)

	multiData, err := os.ReadFile(filepath.Join("testdata", "multilingual.ttf"))
	require.NoError(t, err)
	libianData, err := os.ReadFile(filepath.Join("testdata", "方正隶变_GBK.ttf"))
	require.NoError(t, err)

	archiveBytes := makeFontZip(t, map[string][]byte{
		"nested/方正隶变_GBK.ttf": libianData,
		"__MACOSX/._ghost.ttf": []byte("junk"),
		"README.txt":           []byte("ignore me"),
	})

	res, err := fms.ImportFonts(ctx, []subtitle.UploadedFont{
		{FileName: "multilingual.ttf", Size: int64(len(multiData)), Content: bytes.NewReader(multiData)},
		{FileName: "bundle.zip", Size: int64(len(archiveBytes)), Content: bytes.NewReader(archiveBytes)},
		{FileName: "bad.ttf", Size: 4, Content: bytes.NewReader([]byte("nope"))},
		{FileName: "note.txt", Size: 5, Content: bytes.NewReader([]byte("hello"))},
	})
	require.NoError(t, err)
	require.Equal(t, 2, res.ImportedFiles)
	require.Equal(t, 2, res.AddedFaces)
	require.Zero(t, res.SkippedFiles)
	require.EqualValues(t, 2, res.Total)
	require.Contains(t, res.FailedDetails, "bad.ttf")
	require.Contains(t, res.FailedDetails, "note.txt")

	// 从服务器路径重复导入应跳过
	importSrc := filepath.Join(t.TempDir(), "bundle.zip")
	require.NoError(t, os.WriteFile(importSrc, archiveBytes, 0644))
	pathRes, err := fms.ImportFontsFromPath(ctx, importSrc)
	require.NoError(t, err)
	require.Zero(t, pathRes.ImportedFiles)
	require.Equal(t, 1, pathRes.SkippedFiles)
	require.EqualValues(t, 2, pathRes.Total)

	// 同名不同内容文件冲突落盘应追加短哈希避免覆盖
	conflictDir := t.TempDir()
	fms2, _ := newSQLiteFontMetaSet(t, conflictDir)
	resFirst, err := fms2.ImportFonts(ctx, []subtitle.UploadedFont{
		{FileName: "same.ttf", Size: int64(len(multiData)), Content: bytes.NewReader(multiData)},
	})
	require.NoError(t, err)
	require.Equal(t, 1, resFirst.ImportedFiles)

	resSecond, err := fms2.ImportFonts(ctx, []subtitle.UploadedFont{
		{FileName: "same.ttf", Size: int64(len(libianData)), Content: bytes.NewReader(libianData)},
	})
	require.NoError(t, err)
	require.Equal(t, 1, resSecond.ImportedFiles)
	require.EqualValues(t, 2, resSecond.Total)

	entries, err := os.ReadDir(filepath.Join(conflictDir, "uploaded"))
	require.NoError(t, err)
	require.Len(t, entries, 2)
}

func TestCheckMissingFonts(t *testing.T) {
	ctx := t.Context()
	fontDir := t.TempDir()
	copyTestFont(t, "方正隶变_GBK.ttf", filepath.Join(fontDir, "方正隶变_GBK.ttf"))
	fms, _ := newSQLiteFontMetaSet(t, fontDir)
	require.NoError(t, fms.Init(ctx, false))

	subsetter := ass.NewSubsetter(fms, ass.FontSubsetterConfig{})
	dir := t.TempDir()

	subMissing := filepath.Join(dir, "ep01.ass")
	require.NoError(t, os.WriteFile(subMissing, []byte(`[Script Info]
Title: test

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Missing Font,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,-1,0,0,0,100,100,0,0,1,2,2,2,10,10,10,1
Style: Ok,方正隶变_GBK,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,2,2,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:05.00,Default,,0,0,0,,hello
Dialogue: 0,0:00:05.00,0:00:10.00,Ok,,0,0,0,,你好
`), 0644))

	subAlreadySubset := filepath.Join(dir, "ep02.ass")
	require.NoError(t, os.WriteFile(subAlreadySubset, []byte(`[Script Info]
Title: already subset

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Missing Font,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,2,2,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:05.00,Default,,0,0,0,,hello

[Fonts]
fontname: dummy_0.ttf
abcd
`), 0644))

	res, err := subsetter.CheckMissingFonts(ctx, []string{subMissing, subAlreadySubset, filepath.Join(dir, "ep03.srt")})
	require.NoError(t, err)
	require.Equal(t, 1, res.CheckedFiles)
	require.Equal(t, 2, res.SkippedFiles)
	require.True(t, res.HasMissing)
	require.Len(t, res.MissingFonts, 1)
	require.Equal(t, "Missing Font", res.MissingFonts[0].FontName)
	require.Equal(t, 700, res.MissingFonts[0].BoldWeight)
	require.Equal(t, "粗体", res.MissingFonts[0].StyleLabel)
	require.Equal(t, []string{subMissing}, res.MissingFonts[0].Files)
}

func TestIncrementalSyncScanErrorPreservesIndex(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	fontDir := filepath.Join(root, "fonts")
	require.NoError(t, os.MkdirAll(fontDir, 0755))
	fontPath := filepath.Join(fontDir, "multi.ttf")
	copyTestFont(t, "multilingual.ttf", fontPath)

	fms, _ := newSQLiteFontMetaSet(t, fontDir)
	require.NoError(t, fms.Init(ctx, false))

	// 移走整个根目录时应报错并完整保留旧索引，不能清库
	movedRoot := filepath.Join(root, "fonts_offline")
	require.NoError(t, os.Rename(fontDir, movedRoot))
	_, err := fms.Sync(ctx, false, false)
	require.Error(t, err)

	stats, err := fms.GetFontMetaSetStats(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, stats.Total)

	// 恢复目录并真实删空最后一个字体，应正常清理
	require.NoError(t, os.Rename(movedRoot, fontDir))
	require.NoError(t, os.Remove(fontPath))
	res, err := fms.Sync(ctx, false, false)
	require.NoError(t, err)
	require.Equal(t, 1, res.Removed)
	require.Zero(t, res.Total)
}

func TestIncrementalSyncDuplicateFilesAndReElection(t *testing.T) {
	ctx := t.Context()
	fontDir := t.TempDir()
	copyA := filepath.Join(fontDir, "a_copy.ttf")
	copyB := filepath.Join(fontDir, "b_copy.ttf")
	copyTestFont(t, "multilingual.ttf", copyA)
	copyTestFont(t, "multilingual.ttf", copyB)

	fms, _ := newSQLiteFontMetaSet(t, fontDir)
	res1, err := fms.Sync(ctx, false, false)
	require.NoError(t, err)
	require.Equal(t, 2, res1.Added)
	require.EqualValues(t, 1, res1.Total)

	// 第二次无改动同步应完全收敛（0 新增、2 未变），不重复解析落选副本
	res2, err := fms.Sync(ctx, false, false)
	require.NoError(t, err)
	require.Zero(t, res2.Added)
	require.Zero(t, res2.Updated)
	require.Zero(t, res2.Removed)
	require.Equal(t, 2, res2.Unchanged)
	require.EqualValues(t, 1, res2.Total)

	// 删除胜出文件 copyA，增量同步应自动让 copyB 补位胜出
	require.NoError(t, os.Remove(copyA))
	res3, err := fms.Sync(ctx, false, false)
	require.NoError(t, err)
	require.Equal(t, 1, res3.Removed)
	require.EqualValues(t, 1, res3.Total)

	meta, err := fms.FindFontMeta(ctx, ass.FindFontReq{Font: ass.Font{FontName: "Test Multi Regular"}})
	require.NoError(t, err)
	require.Equal(t, copyB, meta.Location.Path)
}

func TestImportReplacesStaleDeletedPathImmediately(t *testing.T) {
	ctx := t.Context()
	fontDir := t.TempDir()
	oldPath := filepath.Join(fontDir, "old_libian.ttf")
	copyTestFont(t, "方正隶变_GBK.ttf", oldPath)

	fms, _ := newSQLiteFontMetaSet(t, fontDir)
	require.NoError(t, fms.Init(ctx, false))

	// 删除磁盘原文件但未同步，随后手动上传补回同款字体
	require.NoError(t, os.Remove(oldPath))
	libianData, err := os.ReadFile(filepath.Join("testdata", "方正隶变_GBK.ttf"))
	require.NoError(t, err)

	importRes, err := fms.ImportFonts(ctx, []subtitle.UploadedFont{
		{FileName: "new_libian.ttf", Size: int64(len(libianData)), Content: bytes.NewReader(libianData)},
	})
	require.NoError(t, err)
	require.Equal(t, 1, importRes.ImportedFiles)
	require.Equal(t, 1, importRes.AddedFaces)

	// 无需额外同步，字幕预检立即可用
	sub := filepath.Join(t.TempDir(), "check.ass")
	require.NoError(t, os.WriteFile(sub, []byte(`[Script Info]
Title: ok
[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,方正隶变_GBK,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,2,2,10,10,10,1
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:05.00,Default,,0,0,0,,你好
`), 0644))
	subsetter := ass.NewSubsetter(fms, ass.FontSubsetterConfig{})
	checkRes, err := subsetter.CheckMissingFonts(ctx, []string{sub})
	require.NoError(t, err)
	require.False(t, checkRes.HasMissing)
}

func TestPlaceFontFileWhenShortHashOccupiedByDifferentContent(t *testing.T) {
	ctx := t.Context()
	fontDir := t.TempDir()
	uploadedDir := filepath.Join(fontDir, "uploaded")
	require.NoError(t, os.MkdirAll(uploadedDir, 0755))

	multiData, err := os.ReadFile(filepath.Join("testdata", "multilingual.ttf"))
	require.NoError(t, err)
	libianData, err := os.ReadFile(filepath.Join("testdata", "方正隶变_GBK.ttf"))
	require.NoError(t, err)

	sum := sha256.Sum256(multiData)
	shortHash := hex.EncodeToString(sum[:])[:8]

	// 用另一份内容预先占用原名和 8 位短哈希名
	occupied1 := filepath.Join(uploadedDir, "font.ttf")
	occupied2 := filepath.Join(uploadedDir, fmt.Sprintf("font_%s.ttf", shortHash))
	require.NoError(t, os.WriteFile(occupied1, libianData, 0644))
	require.NoError(t, os.WriteFile(occupied2, libianData, 0644))

	fms, _ := newSQLiteFontMetaSet(t, fontDir)
	res, err := fms.ImportFonts(ctx, []subtitle.UploadedFont{
		{FileName: "font.ttf", Size: int64(len(multiData)), Content: bytes.NewReader(multiData)},
	})
	require.NoError(t, err)
	require.Equal(t, 1, res.ImportedFiles)

	meta, err := fms.FindFontMeta(ctx, ass.FindFontReq{Font: ass.Font{FontName: "Test Multi Regular"}})
	require.NoError(t, err)
	require.NotEqual(t, occupied1, meta.Location.Path)
	require.NotEqual(t, occupied2, meta.Location.Path)
	gotBytes, err := os.ReadFile(meta.Location.Path)
	require.NoError(t, err)
	require.Equal(t, multiData, gotBytes)
	// 原占用文件未被覆盖
	stillLibian, err := os.ReadFile(occupied2)
	require.NoError(t, err)
	require.Equal(t, libianData, stillLibian)
}

func TestImportFailureDetailsPreserveDuplicateNames(t *testing.T) {
	ctx := t.Context()
	fontDir := t.TempDir()
	fms, _ := newSQLiteFontMetaSet(t, fontDir)

	archiveBytes := makeFontZip(t, map[string][]byte{
		"dir1/bad.ttf": []byte("broken1"),
		"dir2/bad.ttf": []byte("broken2"),
	})
	res, err := fms.ImportFonts(ctx, []subtitle.UploadedFont{
		{FileName: "bundle.zip", Size: int64(len(archiveBytes)), Content: bytes.NewReader(archiveBytes)},
		{FileName: "dup.ttf", Size: 4, Content: bytes.NewReader([]byte("bad1"))},
		{FileName: "dup.ttf", Size: 4, Content: bytes.NewReader([]byte("bad2"))},
	})
	require.NoError(t, err)
	require.Len(t, res.FailedDetails, 4)
	require.Contains(t, res.FailedDetails, "bundle.zip/dir1/bad.ttf")
	require.Contains(t, res.FailedDetails, "bundle.zip/dir2/bad.ttf")
	require.Contains(t, res.FailedDetails, "dup.ttf")
	require.Contains(t, res.FailedDetails, "dup.ttf (2)")
}

func TestIncrementalSyncFollowsSymlinkTargetFingerprint(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	ctx := t.Context()
	root := t.TempDir()
	fontDir := filepath.Join(root, "fonts")
	targetsDir := filepath.Join(root, "targets")
	require.NoError(t, os.MkdirAll(fontDir, 0755))
	require.NoError(t, os.MkdirAll(targetsDir, 0755))

	target1 := filepath.Join(targetsDir, "multi.ttf")
	target2 := filepath.Join(targetsDir, "libian.ttf")
	copyTestFont(t, "multilingual.ttf", target1)
	copyTestFont(t, "方正隶变_GBK.ttf", target2)

	linkPath := filepath.Join(fontDir, "active.ttf")
	require.NoError(t, os.Symlink(target1, linkPath))

	fms, _ := newSQLiteFontMetaSet(t, fontDir)
	require.NoError(t, fms.Init(ctx, false))

	_, err := fms.FindFontMeta(ctx, ass.FindFontReq{Font: ass.Font{FontName: "Test Multi Regular"}})
	require.NoError(t, err)

	// 切换符号链接指向另一款字体，增量同步应检测到变化并更新索引
	require.NoError(t, os.Remove(linkPath))
	require.NoError(t, os.Symlink(target2, linkPath))

	res, err := fms.Sync(ctx, false, false)
	require.NoError(t, err)
	require.Equal(t, 1, res.Updated)
	require.Zero(t, res.Unchanged)

	_, err = fms.FindFontMeta(ctx, ass.FindFontReq{Font: ass.Font{FontName: "方正隶变_GBK"}})
	require.NoError(t, err)
}
