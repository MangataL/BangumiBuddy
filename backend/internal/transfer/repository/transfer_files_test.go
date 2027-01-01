package repository

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/transfer"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

type legacyFileTransferredSchema struct {
	ID             uint   `gorm:"type:int;primaryKey;autoIncrement"`
	OriginFile     string `gorm:"type:varchar(512);uniqueIndex"`
	NewFileID      string `gorm:"type:varchar(512);uniqueIndex"`
	NewFile        string `gorm:"type:varchar(512);index"`
	SubscriptionID string `gorm:"type:varchar(36);index"`
	BangumiName    string `gorm:"type:varchar(255);not null;index:idx_bangumi,priority:1"`
	Season         int    `gorm:"type:int;not null;index:idx_bangumi,priority:2"`
}

func (legacyFileTransferredSchema) TableName() string {
	return "file_transferred"
}

func assertUniqueNewFileIndex(t *testing.T, db *gorm.DB) {
	t.Helper()
	type indexInfo struct {
		Name   string `gorm:"column:name"`
		Unique int    `gorm:"column:unique"`
	}
	var indexes []indexInfo
	require.NoError(t, db.Raw("PRAGMA index_list('file_transferred')").Scan(&indexes).Error)
	for _, idx := range indexes {
		if idx.Name == "idx_file_transferred_new_file" && idx.Unique == 1 {
			return
		}
	}
	t.Fatalf("expected unique index idx_file_transferred_new_file after migration, got %+v", indexes)
}

func TestLegacyTransferTableMigration(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)

	// 模拟旧版本表结构：new_file 非唯一索引、磁力任务写入了 hash-filename 到 new_file_id、
	// 且存在多条历史记录共指同一 new_file。
	require.NoError(t, db.AutoMigrate(&legacyFileTransferredSchema{}))

	dir := t.TempDir()
	srcOld := filepath.Join(dir, "old.mkv")
	srcNew := filepath.Join(dir, "new.mkv")
	dstLinked := filepath.Join(dir, "linked.mkv")
	dstFallback := filepath.Join(dir, "fallback.mkv")
	require.NoError(t, os.WriteFile(srcOld, []byte("old"), 0644))
	require.NoError(t, os.WriteFile(srcNew, []byte("new"), 0644))
	// 磁盘上的硬链接实际指向 ID 更小的 srcOld，迁移时应优先以磁盘链接为准保留它。
	require.NoError(t, os.Link(srcOld, dstLinked))

	require.NoError(t, db.Exec(`
		INSERT INTO file_transferred (origin_file, new_file_id, new_file, subscription_id, bangumi_name, season) VALUES
		(?, 'h1-old.mkv', ?, '', 'Show', 1),
		(?, 'h2-new.mkv', ?, '', 'Show', 1),
		('/dl/f1.mkv', 'h3-f1.mkv', ?, '', 'Show', 1),
		('/dl/f2.mkv', 'h4-f2.mkv', ?, '', 'Show', 1),
		('/dl/sub.mkv', 'Show/1/1', '/tv/Show S01E01.mkv', 'sub-1', 'Show', 1);
	`, srcOld, dstLinked, srcNew, dstLinked, dstFallback, dstFallback).Error)

	// 连续调用两次验证幂等迁移。
	repo := NewTransferFilesRepo(db)
	repo = NewTransferFilesRepo(db)
	assertUniqueNewFileIndex(t, db)

	// 1. 磁盘链接证据胜出：dstLinked 归 srcOld，且磁力行的 new_file_id 已置空。
	linkedRec, err := repo.Get(ctx, transfer.GetFileTransferredReq{NewFile: dstLinked})
	require.NoError(t, err)
	assert.Equal(t, srcOld, linkedRec.OriginFile)
	assert.Empty(t, linkedRec.NewFileID)

	// 2. 无磁盘证据时按 id DESC 保留最后写入的 /dl/f2.mkv。
	fallbackRec, err := repo.Get(ctx, transfer.GetFileTransferredReq{NewFile: dstFallback})
	require.NoError(t, err)
	assert.Equal(t, "/dl/f2.mkv", fallbackRec.OriginFile)
	assert.Empty(t, fallbackRec.NewFileID)

	// 3. 订阅行的 new_file_id 槽位原样保留。
	subRec, err := repo.Get(ctx, transfer.GetFileTransferredReq{NewFileID: "Show/1/1"})
	require.NoError(t, err)
	assert.Equal(t, "/dl/sub.mkv", subRec.OriginFile)

	// 4. 可继续写入多个 new_file_id 为空的磁力记录，不会触发唯一约束冲突。
	require.NoError(t, repo.Set(ctx, transfer.FileTransferred{
		OriginFile: "/dl/m1.mkv", NewFile: "/tv/m1.mkv", BangumiName: "M", Season: 1,
	}))
	require.NoError(t, repo.Set(ctx, transfer.FileTransferred{
		OriginFile: "/dl/m2.mkv", NewFile: "/tv/m2.mkv", BangumiName: "M", Season: 1,
	}))
}

func TestSetResolvesMultiUniqueKeyConflictsAndOriginFilesDel(t *testing.T) {
	ctx := t.Context()
	repo := NewTransferFilesRepo(openTestDB(t))

	require.NoError(t, repo.Set(ctx, transfer.FileTransferred{
		OriginFile: "/dl/a.mkv", NewFile: "/tv/e1.mkv", NewFileID: "Show/1/1", SubscriptionID: "sub-a", BangumiName: "Show", Season: 1,
	}))
	require.NoError(t, repo.Set(ctx, transfer.FileTransferred{
		OriginFile: "/dl/b.mkv", NewFile: "/tv/e2.mkv", NewFileID: "Show/1/2", SubscriptionID: "sub-b", BangumiName: "Show", Season: 1,
	}))

	// origin_a 改偏移后落到 slot2 + e2，旧版双 OnConflict 会死锁，单事务 Set 应一次性切换成功。
	require.NoError(t, repo.Set(ctx, transfer.FileTransferred{
		OriginFile: "/dl/a.mkv", NewFile: "/tv/e2.mkv", NewFileID: "Show/1/2", SubscriptionID: "sub-a", BangumiName: "Show", Season: 1,
	}))

	got, err := repo.Get(ctx, transfer.GetFileTransferredReq{NewFileID: "Show/1/2"})
	require.NoError(t, err)
	assert.Equal(t, "/dl/a.mkv", got.OriginFile)

	_, err = repo.Get(ctx, transfer.GetFileTransferredReq{OriginFile: "/dl/b.mkv"})
	assert.ErrorIs(t, err, transfer.ErrFileTransferredNotFound)

	// 批量按 OriginFiles 清理（用于删磁力任务但保留文件）。
	require.NoError(t, repo.Set(ctx, transfer.FileTransferred{
		OriginFile: "/dl/m1.mkv", NewFile: "/tv/m1.mkv", BangumiName: "M", Season: 1,
	}))
	require.NoError(t, repo.Set(ctx, transfer.FileTransferred{
		OriginFile: "/dl/m2.mkv", NewFile: "/tv/m2.mkv", BangumiName: "M", Season: 1,
	}))
	require.NoError(t, repo.Del(ctx, transfer.DeleteFileTransferredReq{
		OriginFiles: []string{"/dl/m1.mkv", "/dl/m2.mkv"},
	}))
	rows, err := repo.List(ctx, transfer.ListFileTransferredReq{BangumiName: "M"})
	require.NoError(t, err)
	assert.Empty(t, rows)
}

func TestLegacyTransferTableMigrationCleansEmptyNewFileAndBuildsUniqueIndex(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)

	require.NoError(t, db.AutoMigrate(&legacyFileTransferredSchema{}))
	require.NoError(t, db.Exec(`
		INSERT INTO file_transferred (origin_file, new_file_id, new_file, subscription_id, bangumi_name, season) VALUES
		('/dl/empty1.mkv', NULL, '', '', 'Show', 1),
		('/dl/empty2.mkv', NULL, '', '', 'Show', 1),
		('/dl/null.mkv', NULL, NULL, '', 'Show', 1),
		('/dl/valid.mkv', 'Show/1/1', '/tv/Show S01E01.mkv', 'sub-1', 'Show', 1);
	`).Error)

	repo := NewTransferFilesRepo(db)

	rows, err := repo.List(ctx, transfer.ListFileTransferredReq{BangumiName: "Show"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "/dl/valid.mkv", rows[0].OriginFile)

	assertUniqueNewFileIndex(t, db)
}

func TestVisitActiveSources(t *testing.T) {
	db := openTestDB(t)
	repo := NewTransferFilesRepo(db)
	require.NoError(t, db.Exec(`INSERT INTO file_transferred (origin_file,new_file,bangumi_name,season) VALUES
        ('/dl/a.mkv', '/library/a.mkv','测试',2),
        ('/dl/b.mkv', NULL,'测试',3),
        (NULL,'/library/old.mkv','旧版',1),
        ('', NULL,'空记录',1)`).Error)
	var got []transfer.FileTransferred
	visit := func(f transfer.FileTransferred) { got = append(got, f) }
	require.NoError(t, repo.VisitActiveSources(t.Context(), visit))
	require.ElementsMatch(t, []transfer.FileTransferred{
		{OriginFile: "/dl/a.mkv", BangumiName: "测试", Season: 2},
		{OriginFile: "/dl/b.mkv", BangumiName: "测试", Season: 3},
		{BangumiName: "旧版", Season: 1},
	}, got)
	require.NoError(t, db.Migrator().DropTable(&fileTransferredSchema{}))
	require.Error(t, repo.VisitActiveSources(t.Context(), visit))
}

func TestListByOriginFilesKeepsSubscriptionBoundary(t *testing.T) {
	repo := NewTransferFilesRepo(openTestDB(t))
	ctx := t.Context()
	for _, id := range []string{"a", "b", "c"} {
		require.NoError(t, repo.Set(ctx, transfer.FileTransferred{
			OriginFile: "/dl/" + id + ".mkv", NewFile: "/library/" + id + ".mkv", SubscriptionID: id,
		}))
	}
	rows, err := repo.List(ctx, transfer.ListFileTransferredReq{
		OriginFiles: []string{"/dl/tmp/../a.mkv", "/dl/b.mkv", "/dl/missing.mkv"},
	})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	rows, err = repo.List(ctx, transfer.ListFileTransferredReq{
		SubscriptionID: "b", OriginFiles: []string{"/dl/a.mkv", "/dl/b.mkv"},
	})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "b", rows[0].SubscriptionID)
	rows, err = repo.List(ctx, transfer.ListFileTransferredReq{OriginFiles: []string{}})
	require.NoError(t, err)
	assert.Empty(t, rows)
}
