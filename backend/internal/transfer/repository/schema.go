package repository

import (
	"path/filepath"

	"github.com/MangataL/BangumiBuddy/internal/transfer"
)

type fileTransferredSchema struct {
	ID             uint    `gorm:"type:int;primaryKey;autoIncrement"`
	OriginFile     string  `gorm:"type:varchar(512);uniqueIndex"`
	NewFileID      *string `gorm:"type:varchar(512);uniqueIndex"`
	NewFile        string  `gorm:"type:varchar(512);uniqueIndex"`
	SubscriptionID string  `gorm:"type:varchar(36);index"`
	BangumiName    string  `gorm:"type:varchar(255);not null;index:idx_bangumi,priority:1"`
	Season         int     `gorm:"type:int;not null;index:idx_bangumi,priority:2"`
}

func (fileTransferredSchema) TableName() string {
	return "file_transferred"
}

func cleanPath(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

func toFileTransferred(schema fileTransferredSchema) transfer.FileTransferred {
	var newFileID string
	if schema.NewFileID != nil {
		newFileID = *schema.NewFileID
	}
	return transfer.FileTransferred{
		OriginFile:     schema.OriginFile,
		NewFileID:      newFileID,
		BangumiName:    schema.BangumiName,
		Season:         schema.Season,
		SubscriptionID: schema.SubscriptionID,
		NewFile:        schema.NewFile,
	}
}

func fromFileTransferred(fileTransferred transfer.FileTransferred) fileTransferredSchema {
	var newFileID *string
	if fileTransferred.NewFileID != "" {
		v := fileTransferred.NewFileID
		newFileID = &v
	}
	return fileTransferredSchema{
		OriginFile:     cleanPath(fileTransferred.OriginFile),
		NewFileID:      newFileID,
		BangumiName:    fileTransferred.BangumiName,
		Season:         fileTransferred.Season,
		SubscriptionID: fileTransferred.SubscriptionID,
		NewFile:        cleanPath(fileTransferred.NewFile),
	}
}
