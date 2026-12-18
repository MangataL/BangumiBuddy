package repository

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/freetype"
)

func New(db *gorm.DB) (ass.FontMetaRepository, error) {
	// 自动迁移表结构
	if err := db.AutoMigrate(&fontMetaSchema{}, &fontNameSchema{}, &fontFileEntrySchema{}); err != nil {
		return nil, err
	}
	return &fontMetaRepository{db: db}, nil
}

type fontMetaRepository struct {
	db *gorm.DB
}

func (f *fontMetaRepository) Replace(ctx context.Context, fonts []ass.FontMeta) error {
	return f.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM font_names").Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM fonts_meta").Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM font_file_entries").Error; err != nil {
			return err
		}
		_, err := insertFontMetas(tx, fonts)
		return err
	})
}

func insertFontMetas(tx *gorm.DB, fonts []ass.FontMeta) (int, error) {
	var (
		aliases     []fontNameSchema
		fileEntries []fontFileEntrySchema
		addedFaces  int
	)
	for _, font := range fonts {
		if font.Location.Path != "" {
			fileEntries = append(fileEntries, fontFileEntrySchema{
				Path:        font.Location.Path,
				FullName:    font.FullName,
				FileDev:     int64(font.File.Dev),
				FileIno:     int64(font.File.Ino),
				FileSize:    font.File.Size,
				FileModTime: font.File.ModTime,
			})
		}
		face := fromFontMeta(font)
		result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "full_name"}}, DoNothing: true}).Create(&face)
		if result.Error != nil {
			return 0, result.Error
		}
		if result.RowsAffected == 0 {
			continue
		}
		addedFaces++
		for _, name := range font.Aliases {
			aliases = append(aliases, fontNameSchema{FontID: face.ID, Kind: name.Kind, Name: ass.FontNameKey(name.Value)})
		}
	}
	if len(fileEntries) > 0 {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(fileEntries, 200).Error; err != nil {
			return 0, err
		}
	}
	if len(aliases) == 0 {
		return addedFaces, nil
	}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(aliases, 200).Error; err != nil {
		return 0, err
	}
	return addedFaces, nil
}

func deletePaths(tx *gorm.DB, paths []string) error {
	const batchSize = 200
	for start := 0; start < len(paths); start += batchSize {
		end := min(start+batchSize, len(paths))
		batch := paths[start:end]
		if err := tx.Exec("DELETE FROM font_names WHERE font_id IN (SELECT id FROM fonts_meta WHERE path IN ?)", batch).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM fonts_meta WHERE path IN ?", batch).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM font_file_entries WHERE path IN ?", batch).Error; err != nil {
			return err
		}
	}
	return nil
}

func collectDeltaRemovePaths(delta ass.FontMetaDelta) []string {
	seen := make(map[string]struct{}, len(delta.RemovePaths)+len(delta.UpsertFonts))
	out := make([]string, 0, len(delta.RemovePaths)+len(delta.UpsertFonts))
	for _, p := range delta.RemovePaths {
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	for _, font := range delta.UpsertFonts {
		p := font.Location.Path
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	return out
}

func applyRenamePaths(tx *gorm.DB, renamePaths map[string]string) error {
	if len(renamePaths) == 0 {
		return nil
	}
	type idPath struct {
		ID   uint
		Path string
	}
	oldPaths := make([]string, 0, len(renamePaths))
	for oldPath := range renamePaths {
		oldPaths = append(oldPaths, oldPath)
	}
	var rows []idPath
	const batchSize = 200
	for start := 0; start < len(oldPaths); start += batchSize {
		end := min(start+batchSize, len(oldPaths))
		var chunk []idPath
		if err := tx.Model(&fontMetaSchema{}).Select("id, path").Where("path IN ?", oldPaths[start:end]).Find(&chunk).Error; err != nil {
			return err
		}
		rows = append(rows, chunk...)
	}
	byNewPath := make(map[string][]uint, len(renamePaths))
	for _, row := range rows {
		if newPath, ok := renamePaths[row.Path]; ok {
			byNewPath[newPath] = append(byNewPath[newPath], row.ID)
		}
	}
	for newPath, ids := range byNewPath {
		if err := tx.Model(&fontMetaSchema{}).Where("id IN ?", ids).Update("path", newPath).Error; err != nil {
			return err
		}
	}

	// 同步更新 font_file_entries：先读出快照并删除旧路径，再写入新路径，避免链式重命名互相冲突。
	var entryRows []fontFileEntrySchema
	for start := 0; start < len(oldPaths); start += batchSize {
		end := min(start+batchSize, len(oldPaths))
		var chunk []fontFileEntrySchema
		if err := tx.Where("path IN ?", oldPaths[start:end]).Find(&chunk).Error; err != nil {
			return err
		}
		entryRows = append(entryRows, chunk...)
	}
	if len(entryRows) > 0 {
		for start := 0; start < len(oldPaths); start += batchSize {
			end := min(start+batchSize, len(oldPaths))
			if err := tx.Exec("DELETE FROM font_file_entries WHERE path IN ?", oldPaths[start:end]).Error; err != nil {
				return err
			}
		}
		for i := range entryRows {
			if newPath, ok := renamePaths[entryRows[i].Path]; ok {
				entryRows[i].Path = newPath
			}
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(entryRows, 200).Error; err != nil {
			return err
		}
	}
	return nil
}

func (f *fontMetaRepository) ApplyDelta(ctx context.Context, delta ass.FontMetaDelta) (int, error) {
	var addedFaces int
	err := f.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if toRemove := collectDeltaRemovePaths(delta); len(toRemove) > 0 {
			if err := deletePaths(tx, toRemove); err != nil {
				return err
			}
		}
		if err := applyRenamePaths(tx, delta.RenamePaths); err != nil {
			return err
		}
		if len(delta.UpsertFonts) > 0 {
			var err error
			addedFaces, err = insertFontMetas(tx, delta.UpsertFonts)
			if err != nil {
				return err
			}
		}
		return nil
	})
	return addedFaces, err
}

func (f *fontMetaRepository) ListIndexedFiles(ctx context.Context) (map[string]ass.IndexedFileRecord, error) {
	type indexedRow struct {
		Path        string
		FullName    string
		FileDev     int64
		FileIno     int64
		FileSize    int64
		FileModTime int64
	}
	var rows []indexedRow
	err := f.db.WithContext(ctx).Raw(`
		SELECT path, full_name, file_dev, file_ino, file_size, file_mod_time FROM font_file_entries
		UNION ALL
		SELECT path, full_name, file_dev, file_ino, file_size, file_mod_time FROM fonts_meta
		WHERE path <> '' AND path NOT IN (SELECT path FROM font_file_entries)
	`).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("查询已索引字体文件失败: %w", err)
	}
	files := make(map[string]ass.IndexedFileRecord)
	for _, row := range rows {
		rec := files[row.Path]
		rec.Fingerprint = ass.FileFingerprint{
			Dev:     uint64(row.FileDev),
			Ino:     uint64(row.FileIno),
			Size:    row.FileSize,
			ModTime: row.FileModTime,
		}
		rec.FullNames = append(rec.FullNames, row.FullName)
		files[row.Path] = rec
	}
	return files, nil
}

// Find implements FontMetaRepository.
func (f *fontMetaRepository) Find(ctx context.Context, req ass.FindFontMetaReq) ([]ass.FontMeta, error) {
	var models []fontMetaSchema
	query := f.db.WithContext(ctx)
	byName := func(columns string, kind uint16, name string) {
		query = query.Where("("+columns+" OR id IN (SELECT font_id FROM font_names WHERE kind = ? AND name = ?))",
			name, name, kind, ass.FontNameKey(name))
	}
	if req.FullName != "" {
		byName("full_name = ? OR chinese_full_name = ?", freetype.NameIDFullName, req.FullName)
	}
	if req.PostScriptName != "" {
		byName("post_script_name = ? OR chinese_post_script_name = ?", freetype.NameIDPostScript, req.PostScriptName)
	}
	if req.FamilyName != "" {
		byName("family_name = ? OR chinese_family_name = ?", freetype.NameIDFamily, req.FamilyName)
	}
	if req.Type != "" {
		query = query.Where("type = ?", string(req.Type))
	}
	query = req.Page.Apply(query.Order("id ASC"))

	// 执行查询
	if err := query.Find(&models).Error; err != nil {
		return nil, fmt.Errorf("查询字体元数据失败: %w", err)
	}

	// 转换为业务模型
	fontMetas := make([]ass.FontMeta, 0, len(models))
	for _, model := range models {
		fontMetas = append(fontMetas, toFontMeta(model))
	}

	return fontMetas, nil
}

func (f *fontMetaRepository) Stats(ctx context.Context) (subtitle.FontMetaSetStats, error) {
	var stats subtitle.FontMetaSetStats
	err := f.db.WithContext(ctx).Raw("SELECT count(*) AS total, count(*) > 0 AND NOT EXISTS (SELECT 1 FROM font_names) AS needs_rebuild FROM fonts_meta").Scan(&stats).Error
	return stats, err
}
