package repository

import (
	"math"
	"path/filepath"
	"testing"

	glebarezsqlite "github.com/glebarez/sqlite"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/freetype"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestUpgradeAndRebuildFontNames(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fonts.db")))
	require.NoError(t, err)
	// 创建旧版本的表，验证升级、重复启动和重建前的名称查询。
	require.NoError(t, db.AutoMigrate(&fontMetaSchema{}))
	require.NoError(t, db.Create(&fontMetaSchema{FullName: "Old", ChineseFullName: "旧字体", Type: "ttf"}).Error)
	for range 2 {
		repo, err := New(db)
		require.NoError(t, err)
		stats, err := repo.Stats(ctx)
		require.NoError(t, err)
		require.True(t, stats.NeedsRebuild)
		found, err := repo.Find(ctx, ass.FindFontMetaReq{FullName: "旧字体"})
		require.NoError(t, err)
		require.Len(t, found, 1)
	}
	repo, err := New(db)
	require.NoError(t, err)
	first := ass.FontMeta{FullName: "Test", Type: ass.FontTypeTTF, Location: ass.FontLocation{Path: "first.ttf"},
		Aliases: []freetype.FontName{{Kind: freetype.NameIDFullName, Value: "日本語"}, {Kind: freetype.NameIDFamily, Value: "Семья"}, {Kind: freetype.NameIDFullName, Value: "ΛΟΓΟΣ"}}}
	second := ass.FontMeta{FullName: "Test", Type: ass.FontTypeTTF, Location: ass.FontLocation{Path: "second.ttf"},
		Aliases: []freetype.FontName{{Kind: freetype.NameIDFullName, Value: "別の名前"}}}
	require.NoError(t, repo.Replace(ctx, []ass.FontMeta{first, second}))
	stats, err := repo.Stats(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, stats.Total)
	require.False(t, stats.NeedsRebuild)
	for _, req := range []ass.FindFontMetaReq{{FullName: "日本語"}, {FamilyName: "семья"}, {FullName: "λογος"}} {
		found, err := repo.Find(ctx, req)
		require.NoError(t, err)
		require.Len(t, found, 1)
		require.Equal(t, "first.ttf", found[0].Location.Path)
	}
	for _, req := range []ass.FindFontMetaReq{{FullName: "別の名前"}, {FullName: "旧字体"}, {FullName: "Семья"}} {
		found, err := repo.Find(ctx, req)
		require.NoError(t, err)
		require.Empty(t, found)
	}
	// 在别名落库时模拟失败，旧索引仍完整可查。
	require.NoError(t, db.Exec("CREATE TRIGGER fail_alias BEFORE INSERT ON font_names BEGIN SELECT RAISE(ABORT,'test'); END").Error)
	require.Error(t, repo.Replace(ctx, []ass.FontMeta{second}))
	found, err := repo.Find(ctx, ass.FindFontMetaReq{FullName: "日本語"})
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.NoError(t, repo.Replace(ctx, nil))
	stats, err = repo.Stats(ctx)
	require.NoError(t, err)
	require.Zero(t, stats.Total)
	require.False(t, stats.NeedsRebuild)
}

func TestTempFontNameOnlyResolvesToKeptFile(t *testing.T) {
	repo := ass.NewMemoryRepository()
	first := ass.FontMeta{FullName: "A", Aliases: []freetype.FontName{{Kind: freetype.NameIDFullName, Value: "旧名称"}}}
	last := ass.FontMeta{FullName: "A", Location: ass.FontLocation{Path: "last.ttf"}, Aliases: []freetype.FontName{{Kind: freetype.NameIDFullName, Value: "別名"}}}
	require.NoError(t, repo.Replace(t.Context(), []ass.FontMeta{first, last}))
	found, err := repo.Find(t.Context(), ass.FindFontMetaReq{FullName: "旧名称"})
	require.NoError(t, err)
	require.Empty(t, found)
	found, err = repo.Find(t.Context(), ass.FindFontMetaReq{FullName: "別名"})
	require.NoError(t, err)
	require.Equal(t, []ass.FontMeta{last}, found)
}

func TestFullNameBeatsLocalizedAlias(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fonts.db")))
	require.NoError(t, err)
	global, err := New(db)
	require.NoError(t, err)
	temp := ass.NewMemoryRepository()
	alias := ass.FontMeta{FullName: "Alias Face", Type: ass.FontTypeTTF, Aliases: []freetype.FontName{{Kind: freetype.NameIDFullName, Value: "Requested"}}}
	exact := ass.FontMeta{FullName: "Requested", Type: ass.FontTypeTTF}
	req := ass.FindFontReq{Font: ass.Font{FontName: "requested"}}
	for _, repo := range []ass.FontMetaRepository{temp, global} {
		require.NoError(t, repo.Replace(ctx, []ass.FontMeta{alias, exact}))
		set := ass.NewFontMetaSet("", repo)
		for range 32 {
			got, err := set.FindFontMeta(ctx, req)
			require.NoError(t, err)
			require.Equal(t, exact.FullName, got.FullName)
		}
	}
	require.NoError(t, temp.Replace(ctx, []ass.FontMeta{alias}))
	set := ass.NewFontMetaSet("", ass.NewTempFontMetaRepository(temp, global))
	got, err := set.FindFontMeta(ctx, req)
	require.NoError(t, err)
	require.Equal(t, exact.FullName, got.FullName)

	exact.Type = ass.FontTypeOTF
	require.NoError(t, global.Replace(ctx, []ass.FontMeta{exact}))
	got, err = set.FindFontMeta(ctx, req)
	require.NoError(t, err)
	require.Equal(t, alias.FullName, got.FullName)
	req.UseOTF = true
	got, err = set.FindFontMeta(ctx, req)
	require.NoError(t, err)
	require.Equal(t, exact.FullName, got.FullName)
}

func TestPostScriptNameBeatsLocalizedAlias(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fonts.db")))
	require.NoError(t, err)
	global, err := New(db)
	require.NoError(t, err)
	temp := ass.NewMemoryRepository()
	const name = "StudioSans-Regular"
	req := ass.FindFontReq{Font: ass.Font{FontName: name}, UseOTF: true}
	exact := ass.FontMeta{FullName: "Studio Sans Regular", PostScriptName: name, Type: ass.FontTypeTTF}
	alias := ass.FontMeta{FullName: "Other Face", Type: ass.FontTypeTTF}
	for _, kind := range []uint16{freetype.NameIDFullName, freetype.NameIDPostScript} {
		alias.Aliases = []freetype.FontName{{Kind: kind, Value: name}}
		for _, repo := range []ass.FontMetaRepository{temp, global} {
			require.NoError(t, repo.Replace(ctx, []ass.FontMeta{alias, exact}))
			got, err := ass.NewFontMetaSet("", repo).FindFontMeta(ctx, req)
			require.NoError(t, err)
			require.Equal(t, exact.FullName, got.FullName)
		}
	}

	// 种子内的 TTF 别名和全局库中 OTF 的 PostScript 名重合。
	exact.Type = ass.FontTypeOTF
	require.NoError(t, global.Replace(ctx, []ass.FontMeta{exact}))
	require.NoError(t, temp.Replace(ctx, []ass.FontMeta{alias}))
	set := ass.NewFontMetaSet("", ass.NewTempFontMetaRepository(temp, global))
	got, err := set.FindFontMeta(ctx, req)
	require.NoError(t, err)
	require.Equal(t, exact.FullName, got.FullName)
}

func TestApplyDeltaAndListIndexedFiles(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "delta.db")))
	require.NoError(t, err)
	sqlRepo, err := New(db)
	require.NoError(t, err)

	for _, tc := range []struct {
		name string
		repo ass.FontMetaRepository
	}{
		{"sqlite", sqlRepo},
		{"memory", ass.NewMemoryRepository()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fp1 := ass.FileFingerprint{Dev: 1, Ino: 100, Size: 1024, ModTime: 1000}
			fp2 := ass.FileFingerprint{Dev: 1, Ino: 200, Size: 2048, ModTime: 2000}
			added, err := tc.repo.ApplyDelta(ctx, ass.FontMetaDelta{
				UpsertFonts: []ass.FontMeta{
					{FullName: "Alpha", Type: ass.FontTypeTTF, Location: ass.FontLocation{Path: "/fonts/a.ttf"}, File: fp1,
						Aliases: []freetype.FontName{{Kind: freetype.NameIDFullName, Value: "阿尔法"}}},
					{FullName: "Beta", Type: ass.FontTypeTTF, Location: ass.FontLocation{Path: "/fonts/b.ttf"}, File: fp2},
				},
			})
			require.NoError(t, err)
			require.Equal(t, 2, added)

			files, err := tc.repo.ListIndexedFiles(ctx)
			require.NoError(t, err)
			require.Equal(t, fp1, files["/fonts/a.ttf"].Fingerprint)
			require.Equal(t, fp2, files["/fonts/b.ttf"].Fingerprint)

			// 链式重命名 + 删除 + 新增同时提交
			fp3 := ass.FileFingerprint{Dev: 1, Ino: 300, Size: 3072, ModTime: 3000}
			added, err = tc.repo.ApplyDelta(ctx, ass.FontMetaDelta{
				RemovePaths: []string{"/fonts/b.ttf"},
				RenamePaths: map[string]string{"/fonts/a.ttf": "/fonts/sub/a_moved.ttf"},
				UpsertFonts: []ass.FontMeta{
					{FullName: "Gamma", Type: ass.FontTypeTTF, Location: ass.FontLocation{Path: "/fonts/c.ttf"}, File: fp3},
				},
			})
			require.NoError(t, err)
			require.Equal(t, 1, added)

			files, err = tc.repo.ListIndexedFiles(ctx)
			require.NoError(t, err)
			require.Len(t, files, 2)
			require.Equal(t, fp1, files["/fonts/sub/a_moved.ttf"].Fingerprint)
			require.Equal(t, fp3, files["/fonts/c.ttf"].Fingerprint)

			found, err := tc.repo.Find(ctx, ass.FindFontMetaReq{FullName: "阿尔法"})
			require.NoError(t, err)
			require.Len(t, found, 1)
			require.Equal(t, "/fonts/sub/a_moved.ttf", found[0].Location.Path)
		})
	}
}

func TestHighBitUint64FingerprintRoundTripWithProductionDriver(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(glebarezsqlite.Open(filepath.Join(t.TempDir(), "highbit.db")), &gorm.Config{
		SkipDefaultTransaction: true,
	})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	repo, err := New(db)
	require.NoError(t, err)

	fpHigh := ass.FileFingerprint{
		Dev:     uint64(1) << 63,
		Ino:     math.MaxUint64,
		Size:    4096,
		ModTime: 123456789,
	}
	require.NoError(t, repo.Replace(ctx, []ass.FontMeta{
		{FullName: "HighBitFont", Type: ass.FontTypeTTF, Location: ass.FontLocation{Path: "/nas/high.ttf"}, File: fpHigh},
	}))

	indexed, err := repo.ListIndexedFiles(ctx)
	require.NoError(t, err)
	require.Equal(t, fpHigh, indexed["/nas/high.ttf"].Fingerprint)

	found, err := repo.Find(ctx, ass.FindFontMetaReq{FullName: "HighBitFont"})
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Equal(t, fpHigh, found[0].File)

	// 同样验证 ApplyDelta 写入高位值
	fpDelta := ass.FileFingerprint{Dev: math.MaxUint64 - 1, Ino: (uint64(1) << 63) + 7, Size: 512, ModTime: 987654321}
	added, err := repo.ApplyDelta(ctx, ass.FontMetaDelta{
		UpsertFonts: []ass.FontMeta{
			{FullName: "HighBitDelta", Type: ass.FontTypeTTF, Location: ass.FontLocation{Path: "/nas/delta.ttf"}, File: fpDelta},
		},
	})
	require.NoError(t, err)
	require.Equal(t, 1, added)

	indexed, err = repo.ListIndexedFiles(ctx)
	require.NoError(t, err)
	require.Equal(t, fpDelta, indexed["/nas/delta.ttf"].Fingerprint)
}

func TestListIndexedFilesMergesLegacyRowsAfterPartialImport(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(glebarezsqlite.Open(filepath.Join(t.TempDir(), "legacy_merge.db")), &gorm.Config{
		SkipDefaultTransaction: true,
	})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	// 模拟从基线升级：已有 fonts_meta 和 font_names，但 font_file_entries 刚建表为空
	repo, err := New(db)
	require.NoError(t, err)
	require.NoError(t, db.Create(&fontMetaSchema{
		FullName: "LegacyA", Path: "/fonts/legacy_a.ttf", Type: "ttf",
	}).Error)
	require.NoError(t, db.Create(&fontMetaSchema{
		FullName: "LegacyB", Path: "/fonts/legacy_b.ttf", Type: "ttf",
	}).Error)

	// 先发生一次自动收录或手动导入，向 font_file_entries 写入 1 条新记录
	added, err := repo.ApplyDelta(ctx, ass.FontMetaDelta{
		UpsertFonts: []ass.FontMeta{
			{FullName: "NewC", Type: ass.FontTypeTTF, Location: ass.FontLocation{Path: "/fonts/uploaded/new_c.ttf"},
				File: ass.FileFingerprint{Dev: 1, Ino: 99, Size: 123, ModTime: 456}},
		},
	})
	require.NoError(t, err)
	require.Equal(t, 1, added)

	// ListIndexedFiles 必须同时返回 font_file_entries 新路径和尚未迁移的 fonts_meta 存量路径
	indexed, err := repo.ListIndexedFiles(ctx)
	require.NoError(t, err)
	require.Contains(t, indexed, "/fonts/uploaded/new_c.ttf")
	require.Contains(t, indexed, "/fonts/legacy_a.ttf")
	require.Contains(t, indexed, "/fonts/legacy_b.ttf")
	require.Equal(t, []string{"LegacyA"}, indexed["/fonts/legacy_a.ttf"].FullNames)
}
