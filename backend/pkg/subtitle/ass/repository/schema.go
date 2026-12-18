package repository

import (
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
)

// fontMetaSchema 字体元数据数据库模型
type fontMetaSchema struct {
	ID                    uint   `gorm:"type:int;primaryKey;autoIncrement"`
	FamilyName            string `gorm:"type:varchar(255) COLLATE NOCASE;not null;index"`
	FullName              string `gorm:"column:full_name;type:varchar(255) COLLATE NOCASE;not null;uniqueIndex:idx_full_name"`
	PostScriptName        string `gorm:"type:varchar(255) COLLATE NOCASE;not null;index"`
	ChineseFamilyName     string `gorm:"type:varchar(255) COLLATE NOCASE;not null;default:'';index"`
	ChineseFullName       string `gorm:"type:varchar(255) COLLATE NOCASE;not null;default:'';index"`
	ChinesePostScriptName string `gorm:"type:varchar(255) COLLATE NOCASE;not null;default:''"`
	Path                  string `gorm:"type:varchar(512);not null;index"`
	Index                 int    `gorm:"type:int;not null;default:0"`
	FileDev               int64  `gorm:"type:bigint;not null;default:0"`
	FileIno               int64  `gorm:"type:bigint;not null;default:0"`
	FileSize              int64  `gorm:"type:bigint;not null;default:0"`
	FileModTime           int64  `gorm:"type:bigint;not null;default:0"`
	BoldWeight            int    `gorm:"type:int;not null;default:400"`
	Italic                bool   `gorm:"type:boolean;not null;default:false"`
	Type                  string `gorm:"type:varchar(16);not null"`
}

// TableName 设置表名
func (fontMetaSchema) TableName() string {
	return "fonts_meta"
}

// fromFontMeta 将业务模型转换为数据库模型
func fromFontMeta(fontMeta ass.FontMeta) fontMetaSchema {
	return fontMetaSchema{
		FamilyName:            fontMeta.FamilyName,
		FullName:              fontMeta.FullName,
		PostScriptName:        fontMeta.PostScriptName,
		ChineseFamilyName:     fontMeta.ChineseFamilyName,
		ChineseFullName:       fontMeta.ChineseFullName,
		ChinesePostScriptName: fontMeta.ChinesePostScriptName,
		Path:                  fontMeta.Location.Path,
		Index:                 fontMeta.Location.Index,
		FileDev:               int64(fontMeta.File.Dev),
		FileIno:               int64(fontMeta.File.Ino),
		FileSize:              fontMeta.File.Size,
		FileModTime:           fontMeta.File.ModTime,
		BoldWeight:            fontMeta.BoldWeight,
		Italic:                fontMeta.Italic,
		Type:                  string(fontMeta.Type),
	}
}

// toFontMeta 将数据库模型转换为业务模型
func toFontMeta(model fontMetaSchema) ass.FontMeta {
	return ass.FontMeta{
		FamilyName:            model.FamilyName,
		FullName:              model.FullName,
		PostScriptName:        model.PostScriptName,
		ChineseFamilyName:     model.ChineseFamilyName,
		ChineseFullName:       model.ChineseFullName,
		ChinesePostScriptName: model.ChinesePostScriptName,
		Location: ass.FontLocation{
			Path:  model.Path,
			Index: model.Index,
		},
		File: ass.FileFingerprint{
			Dev:     uint64(model.FileDev),
			Ino:     uint64(model.FileIno),
			Size:    model.FileSize,
			ModTime: model.FileModTime,
		},
		BoldWeight: model.BoldWeight,
		Italic:     model.Italic,
		Type:       ass.FontType(model.Type),
	}
}

// FontName records belong exclusively to the face kept in fonts_meta.
type fontNameSchema struct {
	FontID uint   `gorm:"primaryKey;autoIncrement:false"`
	Kind   uint16 `gorm:"primaryKey;autoIncrement:false;index:idx_font_name_lookup,priority:2"`
	Name   string `gorm:"primaryKey;index:idx_font_name_lookup,priority:1"`
}

func (fontNameSchema) TableName() string { return "font_names" }

// fontFileEntrySchema 记录所有成功解析字体文件的指纹及其提供的全部全名（含冲突落选候选），
// 用于增量同步收敛与来源变更/删除时的候选补位重选。
type fontFileEntrySchema struct {
	Path        string `gorm:"type:varchar(512);primaryKey"`
	FullName    string `gorm:"type:varchar(255) COLLATE NOCASE;primaryKey;index:idx_font_file_entry_full_name"`
	FileDev     int64  `gorm:"type:bigint;not null;default:0"`
	FileIno     int64  `gorm:"type:bigint;not null;default:0"`
	FileSize    int64  `gorm:"type:bigint;not null;default:0"`
	FileModTime int64  `gorm:"type:bigint;not null;default:0"`
}

func (fontFileEntrySchema) TableName() string { return "font_file_entries" }
