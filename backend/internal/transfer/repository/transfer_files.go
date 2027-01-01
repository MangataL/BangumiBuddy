package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/pkg/log"
)

func NewTransferFilesRepo(db *gorm.DB) transfer.TransferFilesRepo {
	if err := migrateLegacyTransferTable(db); err != nil {
		log.Errorf(context.Background(), "迁移历史 file_transferred 表失败: %v", err)
	}
	if err := db.AutoMigrate(&fileTransferredSchema{}); err != nil {
		log.Errorf(context.Background(), "自动迁移 file_transferred 表失败: %v", err)
	}
	return &transferFilesRepo{db: db}
}

func migrateLegacyTransferTable(db *gorm.DB) error {
	if !db.Migrator().HasTable(&fileTransferredSchema{}) {
		return nil
	}
	// 旧版磁力任务把 hash-filename 写进 new_file_id，将其置为 NULL 释放槽位语义。
	if err := db.Exec("UPDATE file_transferred SET new_file_id = NULL WHERE subscription_id = '' OR new_file_id = ''").Error; err != nil {
		return err
	}
	// 清理历史异常留存的空目标路径脏行，避免建 UNIQUE(new_file) 时冲突。
	if err := db.Exec("DELETE FROM file_transferred WHERE new_file = '' OR new_file IS NULL").Error; err != nil {
		return err
	}

	// 建 UNIQUE(new_file) 前，对历史上多条记录共指同一 new_file 的情况做去重。
	var dupPaths []string
	if err := db.Raw("SELECT new_file FROM file_transferred GROUP BY new_file HAVING COUNT(*) > 1").Scan(&dupPaths).Error; err != nil {
		return err
	}
	for _, path := range dupPaths {
		var rows []fileTransferredSchema
		if err := db.Where("new_file = ?", path).Order("id DESC").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) <= 1 {
			continue
		}
		winnerID := pickLegacyOwner(path, rows)
		var loserIDs []uint
		for _, row := range rows {
			if row.ID != winnerID {
				loserIDs = append(loserIDs, row.ID)
			}
		}
		if len(loserIDs) > 0 {
			if err := db.Where("id IN ?", loserIDs).Delete(&fileTransferredSchema{}).Error; err != nil {
				return err
			}
		}
	}

	// 若旧表上存在非唯一的 idx_file_transferred_new_file 索引，先删除以便 AutoMigrate 重建唯一索引。
	type indexInfo struct {
		Name   string `gorm:"column:name"`
		Unique int    `gorm:"column:unique"`
	}
	var indexes []indexInfo
	if err := db.Raw("PRAGMA index_list('file_transferred')").Scan(&indexes).Error; err != nil {
		return err
	}
	for _, idx := range indexes {
		if idx.Name == "idx_file_transferred_new_file" && idx.Unique == 0 {
			if err := db.Exec("DROP INDEX IF EXISTS idx_file_transferred_new_file").Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func pickLegacyOwner(newFile string, rows []fileTransferredSchema) uint {
	if dstInfo, err := os.Lstat(newFile); err == nil {
		if dstInfo.Mode()&os.ModeSymlink != 0 {
			if target, readErr := os.Readlink(newFile); readErr == nil {
				cleanTarget := filepath.Clean(target)
				for _, row := range rows {
					if filepath.Clean(row.OriginFile) == cleanTarget {
						return row.ID
					}
				}
			}
		} else if !dstInfo.IsDir() {
			for _, row := range rows {
				if srcInfo, statErr := os.Stat(row.OriginFile); statErr == nil && os.SameFile(srcInfo, dstInfo) {
					return row.ID
				}
			}
		}
	}
	// rows 已按 id DESC 排序，无法通过磁盘链接判定时保留最后写入的一条。
	return rows[0].ID
}

type transferFilesRepo struct {
	db *gorm.DB
}

func (r *transferFilesRepo) Set(ctx context.Context, fileTransferred transfer.FileTransferred) error {
	schema := fromFileTransferred(fileTransferred)
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		conflict := tx.Where("origin_file = ?", schema.OriginFile)
		if schema.NewFile != "" {
			conflict = conflict.Or("new_file = ?", schema.NewFile)
		}
		if schema.NewFileID != nil {
			conflict = conflict.Or("new_file_id = ?", *schema.NewFileID)
		}
		if err := conflict.Delete(&fileTransferredSchema{}).Error; err != nil {
			return err
		}
		return tx.Create(&schema).Error
	})
}

func (r *transferFilesRepo) Get(ctx context.Context, req transfer.GetFileTransferredReq) (transfer.FileTransferred, error) {
	var model fileTransferredSchema
	stmt := r.db.WithContext(ctx)
	if req.NewFileID != "" {
		stmt = stmt.Where("new_file_id = ?", req.NewFileID)
	}
	if req.OriginFile != "" {
		stmt = stmt.Where("origin_file = ?", cleanPath(req.OriginFile))
	}
	if req.NewFile != "" {
		stmt = stmt.Where("new_file = ?", cleanPath(req.NewFile))
	}

	if err := stmt.First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return transfer.FileTransferred{}, transfer.ErrFileTransferredNotFound
		}
		return transfer.FileTransferred{}, err
	}

	return toFileTransferred(model), nil
}

func (r *transferFilesRepo) List(ctx context.Context, req transfer.ListFileTransferredReq) ([]transfer.FileTransferred, error) {
	var models []fileTransferredSchema
	stmt := r.db.WithContext(ctx)
	if req.OriginFiles != nil {
		if len(req.OriginFiles) == 0 {
			return []transfer.FileTransferred{}, nil
		}
		paths := make([]string, len(req.OriginFiles))
		for i, origin := range req.OriginFiles {
			paths[i] = cleanPath(origin)
		}
		stmt = stmt.Where("origin_file IN ?", paths)
	}
	if req.NewFile != "" {
		stmt = stmt.Where("new_file = ?", cleanPath(req.NewFile))
	}
	if req.SubscriptionID != "" {
		stmt = stmt.Where("subscription_id = ?", req.SubscriptionID)
	}
	if req.BangumiName != "" {
		stmt = stmt.Where("bangumi_name = ?", req.BangumiName)
	}
	if req.Season != 0 {
		stmt = stmt.Where("season = ?", req.Season)
	}
	if err := stmt.Find(&models).Error; err != nil {
		return nil, err
	}

	fileTransferreds := make([]transfer.FileTransferred, 0, len(models))
	for _, model := range models {
		fileTransferreds = append(fileTransferreds, toFileTransferred(model))
	}

	return fileTransferreds, nil
}

func (r *transferFilesRepo) VisitActiveSources(ctx context.Context, visit func(transfer.FileTransferred)) error {
	// 旧记录可能只有目标文件。这些记录可证明本季已入库，但没有可索引的源路径。
	rows, err := r.db.WithContext(ctx).Model(&fileTransferredSchema{}).
		Select("COALESCE(origin_file, ''), bangumi_name, season").
		Where("origin_file <> '' OR new_file <> ''").Rows()
	if err != nil {
		return err
	}
	defer rows.Close()

	var file transfer.FileTransferred
	for rows.Next() {
		if err := rows.Scan(&file.OriginFile, &file.BangumiName, &file.Season); err != nil {
			return err
		}
		visit(file)
	}
	return rows.Err()
}

func (r *transferFilesRepo) Del(ctx context.Context, req transfer.DeleteFileTransferredReq) error {
	if req.NewFileID == "" && req.OriginFile == "" && len(req.OriginFiles) == 0 && req.SubscriptionID == "" && req.NewFile == "" {
		return nil
	}

	stmt := r.db.WithContext(ctx)
	if req.NewFileID != "" {
		stmt = stmt.Where("new_file_id = ?", req.NewFileID)
	}
	if req.NewFile != "" {
		stmt = stmt.Where("new_file = ?", cleanPath(req.NewFile))
	}
	if req.OriginFile != "" {
		stmt = stmt.Where("origin_file = ?", cleanPath(req.OriginFile))
	}
	if len(req.OriginFiles) > 0 {
		cleaned := make([]string, 0, len(req.OriginFiles))
		for _, p := range req.OriginFiles {
			if p != "" {
				cleaned = append(cleaned, cleanPath(p))
			}
		}
		if len(cleaned) == 0 {
			return nil
		}
		stmt = stmt.Where("origin_file IN ?", cleaned)
	}
	if req.SubscriptionID != "" {
		stmt = stmt.Where("subscription_id = ?", req.SubscriptionID)
	}
	if err := stmt.Delete(&fileTransferredSchema{}).Error; err != nil {
		return fmt.Errorf("删除文件转移记录失败: %w", err)
	}
	return nil
}
