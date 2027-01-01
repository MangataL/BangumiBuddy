package downloader

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// torrentSchema 是Torrent的数据库模型
type torrentSchema struct {
	ID             int        `gorm:"type:int;primaryKey;autoIncrement"`
	Hash           string     `gorm:"type:char(32);uniqueIndex"`
	Name           string     `gorm:"type:varchar(255)"`
	BangumiName    string     `gorm:"type:varchar(255)"`
	Path           string     `gorm:"type:varchar(2048)"`
	Status         string     `gorm:"type:varchar(255)"`
	StatusDetail   string     `gorm:"type:text"`
	SubscriptionID string     `gorm:"type:varchar(36);not null;index;default:''"`
	TaskID         string     `gorm:"type:varchar(36);not null;index;default:''"`
	TransferType   string     `gorm:"type:varchar(16)"`
	RSSGUID        string     `gorm:"type:varchar(255)"`
	RSSPublishedAt *time.Time `gorm:"column:rss_published_at;type:datetime"`
	CreatedAt      time.Time  `gorm:"type:datetime;autoCreateTime;index"`
	UpdatedAt      time.Time  `gorm:"type:datetime;autoUpdateTime"`
	FileNames      string     `gorm:"type:text"`
}

// TableName 指定表名
func (torrentSchema) TableName() string {
	return "torrents"
}

const fileNamesSeparator = "|#"

var ErrTorrentNotFound = errors.New("torrent not found")

// ToTorrent 将数据库模型转换为业务模型
func (m *torrentSchema) ToTorrent() Torrent {
	var fileNames []string
	if m.FileNames != "" {
		fileNames = strings.Split(m.FileNames, fileNamesSeparator)
	}
	var rssPublishedAt *time.Time
	if m.RSSPublishedAt != nil {
		t := *m.RSSPublishedAt
		rssPublishedAt = &t
	}
	return Torrent{
		Hash:           m.Hash,
		Path:           m.Path,
		Status:         TorrentStatus(m.Status),
		StatusDetail:   m.StatusDetail,
		SubscriptionID: m.SubscriptionID,
		TaskID:         m.TaskID,
		Name:           m.Name,
		TransferType:   m.TransferType,
		RSSGUID:        m.RSSGUID,
		RSSPublishedAt: rssPublishedAt,
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
		FileNames:      fileNames,
	}
}

// FromTorrent 将业务模型转换为数据库模型
func (m *torrentSchema) FromTorrent(t Torrent) {
	m.Hash = t.Hash
	m.Path = t.Path
	m.Status = string(t.Status)
	m.StatusDetail = t.StatusDetail
	m.SubscriptionID = t.SubscriptionID
	m.TaskID = t.TaskID
	m.TransferType = t.TransferType
	m.Name = t.Name
	m.RSSGUID = t.RSSGUID
	if t.RSSPublishedAt != nil {
		ts := *t.RSSPublishedAt
		m.RSSPublishedAt = &ts
	}
	m.FileNames = strings.Join(t.FileNames, fileNamesSeparator)
}

func NewTorrentOperator(db *gorm.DB) TorrentOperator {
	// 自动迁移表结构
	db.AutoMigrate(&torrentSchema{})
	return &torrentOperator{db: db}
}

type torrentOperator struct {
	db *gorm.DB
}

// SetTorrentStatus 设置种子文件状态
func (t *torrentOperator) SetTorrentStatus(ctx context.Context, hash string, status TorrentStatus, detail string, opts *SetTorrentStatusOptions) error {
	return updateStatus(t.db.WithContext(ctx), hash, status, detail, opts)
}

// SetSupplementStatus 与磁力任务选择在同一事务内提交，校验种子仍归当前任务。
func SetSupplementStatus(tx *gorm.DB, hash, taskID string, status TorrentStatus, completed []string) error {
	if len(completed) > 0 && status.IsDownloading() {
		tx = tx.Omit("status_detail")
	}
	return updateStatus(tx.Where("task_id = ?", taskID), hash, status, "", &SetTorrentStatusOptions{FileNames: completed})
}

func updateStatus(db *gorm.DB, hash string, status TorrentStatus, detail string, opts *SetTorrentStatusOptions) error {
	updates := map[string]interface{}{
		"status":        status,
		"status_detail": detail,
	}
	if opts != nil && opts.TransferType != "" {
		updates["transfer_type"] = opts.TransferType
	}
	if opts != nil && len(opts.FileNames) > 0 {
		updates["file_names"] = strings.Join(opts.FileNames, fileNamesSeparator)
	}
	write := db.Model(&torrentSchema{}).Where("hash = ?", hash).Updates(updates)
	if write.Error != nil {
		return write.Error
	}
	if write.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Save 保存种子文件信息
func (t *torrentOperator) Save(ctx context.Context, torrent Torrent) error {
	if torrent.Hash == "" {
		return errors.New("torrent hash cannot be empty")
	}

	model := &torrentSchema{}
	model.FromTorrent(torrent)

	// 使用Upsert操作，如果存在则更新，不存在则创建
	return t.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "hash"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"name":         model.Name,
			"bangumi_name": model.BangumiName,
			"path":         model.Path,
			"file_names":   gorm.Expr("COALESCE(NULLIF(file_names, ''), excluded.file_names)"),
			"status": gorm.Expr(`CASE 
				WHEN status IN (?, ?) THEN status 
				ELSE ? 
				END`, TorrentStatusTransferred, TorrentStatusTransferredError, model.Status),
			"status_detail":    model.StatusDetail,
			"subscription_id":  model.SubscriptionID,
			"task_id":          model.TaskID,
			"transfer_type":    model.TransferType,
			"rss_guid":         model.RSSGUID,
			"rss_published_at": gorm.Expr("COALESCE(?, rss_published_at)", model.RSSPublishedAt),
		}),
	}).Create(model).Error
}

// Get 获取种子文件信息
func (t *torrentOperator) Get(ctx context.Context, hash string) (Torrent, error) {
	if hash == "" {
		return Torrent{}, errors.New("hash cannot be empty")
	}

	var model torrentSchema
	err := t.db.WithContext(ctx).Where("hash = ?", hash).First(&model).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Torrent{}, fmt.Errorf("%w: %s", ErrTorrentNotFound, hash)
		}
		return Torrent{}, err
	}

	return model.ToTorrent(), nil
}

func applyStatusAndIDFilter(query *gorm.DB, filter TorrentFilter) *gorm.DB {
	if len(filter.Statuses) > 0 {
		statuses := make([]string, len(filter.Statuses))
		for i, status := range filter.Statuses {
			statuses[i] = string(status)
		}
		query = query.Where("status IN ?", statuses)
	}
	if len(filter.Hashes) > 0 {
		query = query.Where("hash IN ?", filter.Hashes)
	}
	if filter.SubscriptionID != "" {
		query = query.Where("subscription_id = ?", filter.SubscriptionID)
	}
	if len(filter.SubscriptionIDs) > 0 {
		query = query.Where("subscription_id IN ?", filter.SubscriptionIDs)
	}
	if filter.TaskID != "" {
		query = query.Where("task_id = ?", filter.TaskID)
	}
	return query
}

func applyTimeAndTaskFilter(query *gorm.DB, filter TorrentFilter) *gorm.DB {
	if !filter.StartTime.IsZero() {
		query = query.Where("created_at >= ?", filter.StartTime)
	}
	if !filter.EndTime.IsZero() {
		query = query.Where("created_at <= ?", filter.EndTime)
	}
	if filter.MagnetTask != nil {
		if *filter.MagnetTask {
			query = query.Where("task_id <> ''")
		} else {
			query = query.Where("task_id = ''")
		}
	}
	return query
}

func (t *torrentOperator) filtered(ctx context.Context, filter TorrentFilter) *gorm.DB {
	query := t.db.WithContext(ctx).Model(&torrentSchema{})
	return applyTimeAndTaskFilter(applyStatusAndIDFilter(query, filter), filter)
}

func (t *torrentOperator) ListStates(ctx context.Context, filter TorrentFilter) ([]TorrentState, error) {
	// SQLite 可直接从 BLOB 长度判断是否为空，历史 NULL 和空清单等价。
	query := t.filtered(ctx, filter).Select(
		"hash, task_id, status, status_detail, COALESCE(length(CAST(file_names AS BLOB)), 0) > 0 AS has_files")
	var states []TorrentState
	err := filter.Order.Apply(filter.Page.Apply(query)).Find(&states).Error
	return states, err
}

func (t *torrentOperator) UniqueTorrentHashes(ctx context.Context, hashes []string) (map[string]string, error) {
	keys := make(map[string]string, len(hashes))
	for batch := range slices.Chunk(hashes, 500) {
		// 历史表的唯一索引区分大小写。仅取哈希，已转移和已完成的行也参与消歧。
		var originals []string
		err := t.db.WithContext(ctx).Model(&torrentSchema{}).
			Where("hash COLLATE NOCASE IN ?", batch).
			Group("hash COLLATE NOCASE").Having("COUNT(*) = 1").
			Pluck("hash", &originals).Error
		if err != nil {
			return nil, err
		}
		for _, hash := range originals {
			keys[strings.ToLower(hash)] = hash
		}
	}
	return keys, nil
}

// List 列出所有种子文件
func (t *torrentOperator) List(ctx context.Context, filter TorrentFilter) ([]Torrent, int, error) {
	var models []torrentSchema
	query := t.filtered(ctx, filter)

	var total int64
	if !filter.Page.Empty() {
		if err := query.Count(&total).Error; err != nil {
			return nil, 0, err
		}
	}

	query = filter.Order.Apply(filter.Page.Apply(query))
	if err := query.Find(&models).Error; err != nil {
		return nil, 0, err
	}
	if filter.Page.Empty() {
		total = int64(len(models))
	}

	torrents := make([]Torrent, len(models))
	for i, model := range models {
		torrents[i] = model.ToTorrent()
	}

	return torrents, int(total), nil
}

func (t *torrentOperator) VisitTransferredFiles(ctx context.Context, subscriptionIDs []string, visit func(Torrent)) error {
	for ids := range slices.Chunk(subscriptionIDs, 500) {
		if err := t.visitTransferredBatch(ctx, ids, visit); err != nil {
			return err
		}
	}
	return nil
}

func (t *torrentOperator) visitTransferredBatch(ctx context.Context, ids []string, visit func(Torrent)) error {
	rows, err := t.db.WithContext(ctx).Model(&torrentSchema{}).
		Select("subscription_id, COALESCE(path, ''), file_names").
		Where("subscription_id IN ? AND status = ? AND file_names <> ''", ids, TorrentStatusTransferred).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()

	var item torrentSchema
	for rows.Next() {
		if err := rows.Scan(&item.SubscriptionID, &item.Path, &item.FileNames); err != nil {
			return err
		}
		visit(item.ToTorrent())
	}
	return rows.Err()
}

func (t *torrentOperator) SummarizeTransferAttemptedSubscriptions(
	ctx context.Context, subscriptionIDs []string, includeNames bool,
) (map[string]SubscriptionTorrentSummary, error) {
	summaries := make(map[string]SubscriptionTorrentSummary, len(subscriptionIDs))
	for _, id := range subscriptionIDs {
		summaries[id] = SubscriptionTorrentSummary{}
	}
	columns := "subscription_id, COUNT(*) AS count, COUNT(CASE WHEN status IN ? THEN 1 END) AS attempted"
	if includeNames {
		columns += ", json_group_array(COALESCE(NULLIF(name, ''), hash)) AS names"
	}
	for ids := range slices.Chunk(subscriptionIDs, 500) {
		var rows []struct {
			SubscriptionID string
			Count          int
			Attempted      int
			Names          []string `gorm:"serializer:json"`
		}
		err := t.db.WithContext(ctx).Model(&torrentSchema{}).
			Select(columns, TransferAttemptedStatuses()).
			Where("subscription_id IN ? AND task_id = ''", ids).
			Group("subscription_id").
			Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row.Attempted != row.Count {
				delete(summaries, row.SubscriptionID)
				continue
			}
			slices.Sort(row.Names)
			summaries[row.SubscriptionID] = SubscriptionTorrentSummary{Count: row.Count, Names: row.Names}
		}
	}
	return summaries, nil
}

// Delete 删除种子文件
func (t *torrentOperator) Delete(ctx context.Context, hash string) error {
	return t.db.WithContext(ctx).Where("hash = ?", hash).Delete(&torrentSchema{}).Error
}

func (t *torrentOperator) DeleteBySubscriptionID(ctx context.Context, subscriptionID string) error {
	return t.db.WithContext(ctx).Where("subscription_id = ?", subscriptionID).Delete(&torrentSchema{}).Error
}

func (t *torrentOperator) DeleteByTaskID(ctx context.Context, taskID string) error {
	return t.db.WithContext(ctx).Where("task_id = ?", taskID).Delete(&torrentSchema{}).Error
}
