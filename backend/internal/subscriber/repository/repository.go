package repository

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/glebarez/go-sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/MangataL/BangumiBuddy/internal/subscriber"
)

var (
	_ subscriber.Repository          = &Repository{}
	_ subscriber.RSSRecordRepository = &Repository{}
)

// Repository 实现 subscriber.Repository 接口
type Repository struct {
	db *gorm.DB
}

// New 创建一个新的 Repository 实例
func New(db *gorm.DB) *Repository {
	db.AutoMigrate(&bangumiSchema{})
	db.AutoMigrate(&rssRecordSchema{})
	return &Repository{
		db: db,
	}
}

// Save 保存番剧信息
func (r *Repository) Save(ctx context.Context, bangumi subscriber.Bangumi) error {
	model := fromBangumi(bangumi)

	// 使用 upsert 操作，如果存在则更新，不存在则插入
	result := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "subscription_id"}},
		UpdateAll: true,
	}).Create(&model)

	if result.Error != nil {
		if err := (&sqlite.Error{}); errors.As(result.Error, &err) {
			if err.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
				return errors.New("订阅已存在")
			}
		}
		return fmt.Errorf("保存番剧信息失败: %w", result.Error)
	}

	return nil
}

// List 列出番剧信息
func (r *Repository) List(ctx context.Context, req subscriber.ListBangumiReq) ([]subscriber.Bangumi, error) {
	var models []bangumiSchema

	db := r.db.WithContext(ctx).Model(&bangumiSchema{})
	if req.SummaryOnly {
		db = db.Select("subscription_id", "name", "season", "active", "release_group", "priority")
	} else if req.CardsOnly {
		db = db.Select("subscription_id", "name", "season", "active", "release_group", "priority",
			"episode_total_num", "last_air_episode", "episode_offset", "created_at", "poster_url", "air_weekday")
	} else if req.DiscoveryOnly {
		db = db.Select("subscription_id", "rss_link", "release_group", "priority")
	}

	if req.Active != nil {
		db = db.Where("active = ?", *req.Active)
	}
	if req.FuzzName != "" {
		db = db.Where("name LIKE ?", "%"+req.FuzzName+"%")
	}
	if req.Name != "" {
		db = db.Where("name = ?", req.Name)
	}
	if req.Season != 0 {
		db = db.Where("season = ?", req.Season)
	}
	if len(req.SubscriptionIDs) > 0 {
		db = db.Where("subscription_id IN ?", req.SubscriptionIDs)
	}

	if err := db.Find(&models).Error; err != nil {
		return nil, fmt.Errorf("获取番剧列表失败: %w", err)
	}

	// 转换为业务模型
	bangumis := make([]subscriber.Bangumi, 0, len(models))
	for _, model := range models {
		bangumis = append(bangumis, toBangumi(model))
	}

	return bangumis, nil
}

// Get 获取单个番剧信息
func (r *Repository) Get(ctx context.Context, subscriptionID string) (subscriber.Bangumi, error) {
	var model bangumiSchema

	result := r.db.WithContext(ctx).
		Where("subscription_id = ?", subscriptionID).
		First(&model)

	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return subscriber.Bangumi{}, subscriber.ErrSubscriberNotFound
		}
		return subscriber.Bangumi{}, fmt.Errorf("获取番剧信息失败: %w", result.Error)
	}

	return toBangumi(model), nil
}

// Delete 删除番剧信息
func (r *Repository) Delete(ctx context.Context, subscriptionID string) error {
	_, err := r.deleteSubscription(ctx, subscriptionID, false)
	return err
}

// DeleteStoppedIfEmpty 在同一次写入中确认订阅仍已停止，并且没有普通种子或入库记录。
func (r *Repository) DeleteStoppedIfEmpty(ctx context.Context, subscriptionID string) (bool, error) {
	return r.deleteSubscription(ctx, subscriptionID, true)
}

func (r *Repository) deleteSubscription(ctx context.Context, id string, onlyIfEmpty bool) (bool, error) {
	var deleted bool
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Where("subscription_id = ?", id)
		if onlyIfEmpty {
			query = query.Where("active = ?", false).
				Where("NOT EXISTS (SELECT 1 FROM torrents WHERE subscription_id = ? AND task_id = '')", id).
				Where("NOT EXISTS (SELECT 1 FROM file_transferred WHERE subscription_id = ?)", id)
		}
		result := query.Delete(&bangumiSchema{})
		if result.Error != nil {
			return result.Error
		}
		deleted = result.RowsAffected > 0
		if onlyIfEmpty && !deleted {
			return nil
		}
		return tx.Where("subscription_id = ?", id).Delete(&rssRecordSchema{}).Error
	})
	return deleted && err == nil, err
}

// UpdateLastAirEpisode 更新番剧的最新集数
func (r *Repository) UpdateLastAirEpisode(ctx context.Context, subscriptionID string, episode int) error {
	return r.db.WithContext(ctx).Model(&bangumiSchema{}).Where("subscription_id = ? AND last_air_episode < ?", subscriptionID, episode).Update("last_air_episode", episode).Error
}

// UpdateEpisodeTotalNum 更新番剧总集数
func (r *Repository) UpdateEpisodeTotalNum(ctx context.Context, subscriptionID string, episodeTotalNum int) error {
	return r.db.WithContext(ctx).Model(&bangumiSchema{}).
		Where("subscription_id = ?", subscriptionID).
		Update("episode_total_num", episodeTotalNum).Error
}

// UpdateSettings 只更新配置字段。偏移量按库中当前进度一次性调整，不覆盖保存期间新入库的集数。
func (r *Repository) UpdateSettings(ctx context.Context, bangumi subscriber.Bangumi) error {
	b := fromBangumi(bangumi)
	result := r.db.WithContext(ctx).Model(&bangumiSchema{}).Where("subscription_id = ?", b.SubscriptionID).
		Updates(map[string]any{
			"active": b.Active, "priority": b.Priority, "air_weekday": b.AirWeekday,
			"include_regs": b.IncludeRegs, "exclude_regs": b.ExcludeRegs,
			"episode_location": b.EpisodeLocation, "episode_total_num": b.EpisodeTotalNum,
			"overview": b.Overview, "genres": b.Genres, "episode_offset": b.EpisodeOffset,
			"last_air_episode": gorm.Expr("last_air_episode + ? - COALESCE(episode_offset, 0)", b.EpisodeOffset),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return subscriber.ErrSubscriberNotFound
	}
	return nil
}

// IsProcessed 检查RSS条目是否已处理
func (r *Repository) IsProcessed(ctx context.Context, subscriptionID string, guid string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&rssRecordSchema{}).
		Where("subscription_id = ? AND guid = ?", subscriptionID, guid).
		Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("查询RSS记录失败: %w", err)
	}
	return count > 0, nil
}

// MarkProcessed 标记RSS条目为已处理
func (r *Repository) MarkProcessed(ctx context.Context, subscriptionID string, guid ...string) error {
	records := make([]rssRecordSchema, 0, len(guid))
	for _, g := range guid {
		records = append(records, rssRecordSchema{
			SubscriptionID: subscriptionID,
			GUID:           g,
		})
	}
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "subscription_id"}, {Name: "guid"}},
		DoNothing: true,
	}).Create(&records).Error
	if err != nil {
		return fmt.Errorf("创建RSS记录失败: %w", err)
	}
	return nil
}

// FindProcessedGUIDs 仅查询当前 RSS 的条目，使用订阅 ID 和 GUID 的联合索引。
func (r *Repository) FindProcessedGUIDs(ctx context.Context, subscriptionID string, guids []string) (map[string]bool, error) {
	processed := make(map[string]bool, len(guids))
	for batch := range slices.Chunk(guids, 500) {
		var matches []string
		err := r.db.WithContext(ctx).Model(&rssRecordSchema{}).
			Where("subscription_id = ? AND guid IN ?", subscriptionID, batch).
			Pluck("guid", &matches).Error
		if err != nil {
			return nil, fmt.Errorf("查询RSS记录失败: %w", err)
		}
		for _, guid := range matches {
			processed[guid] = true
		}
	}
	return processed, nil
}

// DeleteProcessed 删除RSS条目处理记录
func (r *Repository) DeleteProcessed(ctx context.Context, subscriptionID string, guid ...string) error {
	err := r.db.WithContext(ctx).
		Where("subscription_id = ? AND guid IN ?", subscriptionID, guid).
		Delete(&rssRecordSchema{}).Error
	if err != nil {
		return fmt.Errorf("删除RSS记录失败: %w", err)
	}
	return nil
}

// StopSubscription 停止订阅
func (r *Repository) StopSubscription(ctx context.Context, subscriptionID string) error {
	return r.db.WithContext(ctx).Model(&bangumiSchema{}).Where("subscription_id = ?", subscriptionID).Update("active", false).Error
}
