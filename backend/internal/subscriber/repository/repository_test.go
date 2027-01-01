package repository

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/MangataL/BangumiBuddy/internal/subscriber"
)

func setupTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)

	// 自动迁移表结构
	err = db.AutoMigrate(&bangumiSchema{})
	require.NoError(t, err)

	return db
}

func TestRepository_SaveAndGet(t *testing.T) {
	db := setupTestDB(t)
	repo := New(db)
	ctx := context.Background()

	// 测试数据
	bangumi := subscriber.Bangumi{
		SubscriptionID: "test-subscription-id",
		Name:           "测试番剧",
		RSSLink:        "https://example.com/rss",
		Active:         true,
		IncludeRegs:    []string{".*1080p.*", ".*HEVC.*"},
		ExcludeRegs:    []string{".*720p.*", ".*预告.*"},
		Priority:       10,
		EpisodeOffset:  0,
		Season:         1,
		Year:           "2023",
		TMDBID:         12345,
		ReleaseGroup:   "测试字幕组",
	}

	// 保存
	err := repo.Save(ctx, bangumi)
	assert.NoError(t, err)

	// 获取
	got, err := repo.Get(ctx, bangumi.SubscriptionID)
	assert.NoError(t, err)
	// 忽略 CreatedAt 进行比较，因为数据库存储可能存在精度差异
	bangumi.CreatedAt = got.CreatedAt
	assert.Equal(t, bangumi, got)

	// 更新
	bangumi.Name = "更新后的番剧名"
	err = repo.Save(ctx, bangumi)
	assert.NoError(t, err)

	// 再次获取
	got, err = repo.Get(ctx, bangumi.SubscriptionID)
	assert.NoError(t, err)
	bangumi.CreatedAt = got.CreatedAt
	assert.Equal(t, bangumi, got)
}

func TestRepository_List(t *testing.T) {
	db := setupTestDB(t)
	repo := New(db)
	ctx := context.Background()

	// 插入测试数据
	bangumis := []subscriber.Bangumi{
		{
			SubscriptionID: "sub1",
			Name:           "番剧1",
			RSSLink:        "https://example.com/rss1",
			Active:         true,
			IncludeRegs:    []string{".*1080p.*"},
			Season:         1,
			Year:           "2021",
			ReleaseGroup:   "ANi",
			Priority:       10,
		},
		{
			SubscriptionID: "sub2",
			Name:           "番剧2",
			RSSLink:        "https://example.com/rss2",
			Active:         true,
			IncludeRegs:    []string{".*1080p.*", ".*HEVC.*"},
			Season:         2,
			Year:           "2022",
		},
		{
			SubscriptionID: "sub3",
			Name:           "番剧3",
			RSSLink:        "https://example.com/rss3",
			Active:         false,
			ExcludeRegs:    []string{".*720p.*"},
			Season:         1,
			Year:           "2023",
		},
	}

	for _, b := range bangumis {
		err := repo.Save(ctx, b)
		require.NoError(t, err)
	}

	// 测试列表查询
	got, err := repo.List(ctx, subscriber.ListBangumiReq{})
	assert.NoError(t, err)
	assert.Len(t, got, 3)

	summaries, err := repo.List(ctx, subscriber.ListBangumiReq{
		SubscriptionIDs: []string{"sub1"}, SummaryOnly: true,
	})
	require.NoError(t, err)
	assert.Equal(t, []subscriber.Bangumi{{
		SubscriptionID: "sub1", Name: "番剧1", Season: 1, Active: true,
		ReleaseGroup: "ANi", Priority: 10,
	}}, summaries)

	discovery, err := repo.List(ctx, subscriber.ListBangumiReq{
		SubscriptionIDs: []string{"sub1"}, DiscoveryOnly: true,
	})
	require.NoError(t, err)
	assert.Equal(t, []subscriber.Bangumi{{
		SubscriptionID: "sub1", RSSLink: "https://example.com/rss1",
		ReleaseGroup: "ANi", Priority: 10,
	}}, discovery)
}

func TestRepository_UpdateEpisodeTotalNum(t *testing.T) {
	testCases := []struct {
		name      string
		oldTotal  int
		newTotal  int
		wantTotal int
	}{
		{
			name:      "when new total is greater then overwrites",
			oldTotal:  12,
			newTotal:  13,
			wantTotal: 13,
		},
		{
			name:      "when new total is less then overwrites",
			oldTotal:  13,
			newTotal:  12,
			wantTotal: 12,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t)
			repo := New(db)
			ctx := context.Background()
			bangumi := subscriber.Bangumi{
				SubscriptionID:  "sub-1",
				Name:            "测试番剧",
				RSSLink:         "https://example.com/rss",
				Active:          true,
				EpisodeTotalNum: tc.oldTotal,
			}
			require.NoError(t, repo.Save(ctx, bangumi))

			err := repo.UpdateEpisodeTotalNum(ctx, bangumi.SubscriptionID, tc.newTotal)

			require.NoError(t, err)
			got, err := repo.Get(ctx, bangumi.SubscriptionID)
			require.NoError(t, err)
			assert.Equal(t, tc.wantTotal, got.EpisodeTotalNum)
		})
	}
}

func TestRepository_RSSRecord(t *testing.T) {
	db := setupTestDB(t)
	repo := New(db)
	ctx := context.Background()

	subscriptionID := "test-subscription-id"
	guid1 := "test-guid-1"
	guid2 := "test-guid-2"

	// 测试标记处理
	err := repo.MarkProcessed(ctx, subscriptionID, guid1, guid2)
	assert.NoError(t, err)

	// 测试检查处理状态
	processed, err := repo.IsProcessed(ctx, subscriptionID, guid1)
	assert.NoError(t, err)
	assert.True(t, processed)

	guids, err := repo.FindProcessedGUIDs(ctx, subscriptionID, []string{guid1, guid2})
	assert.NoError(t, err)
	assert.Equal(t, map[string]bool{guid1: true, guid2: true}, guids)

	// 测试删除处理记录
	err = repo.DeleteProcessed(ctx, subscriptionID, guid1)
	assert.NoError(t, err)

	// 验证删除结果
	processed, err = repo.IsProcessed(ctx, subscriptionID, guid1)
	assert.NoError(t, err)
	assert.False(t, processed)

	processed, err = repo.IsProcessed(ctx, subscriptionID, guid2)
	assert.NoError(t, err)
	assert.True(t, processed)
}

func TestFindProcessedGUIDsRestrictsHistoryAndChunks(t *testing.T) {
	db := setupTestDB(t)
	repo := New(db)
	ctx := t.Context()
	require.NoError(t, repo.MarkProcessed(ctx, "a", "first", "last", "older"))
	require.NoError(t, repo.MarkProcessed(ctx, "b", "another"))
	queries := 0
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("count", func(*gorm.DB) { queries++ }))
	empty, err := repo.FindProcessedGUIDs(ctx, "a", nil)
	require.NoError(t, err)
	assert.Empty(t, empty)
	assert.Zero(t, queries)
	ids := make([]string, 503)
	ids[0], ids[1], ids[501], ids[502] = "first", "another", "first", "last"
	got, err := repo.FindProcessedGUIDs(ctx, "a", ids)
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"first": true, "last": true}, got)
	assert.Equal(t, 2, queries)
	require.NoError(t, db.Migrator().DropTable(&rssRecordSchema{}))
	_, err = repo.FindProcessedGUIDs(ctx, "a", ids)
	require.Error(t, err)
}

func TestCardProjectionKeepsGroupFieldsAndOmitsDetails(t *testing.T) {
	db := setupTestDB(t)
	repo := New(db)
	ctx := t.Context()
	row := subscriber.Bangumi{
		SubscriptionID: "one", Name: "示例", Season: 2, Active: true,
		Priority: 1, EpisodeOffset: -3, EpisodeTotalNum: 13, LastAirEpisode: 3,
		ReleaseGroup: "组", PosterURL: "/poster", AirWeekday: 4,
		RSSLink: "https://example.test/rss", IncludeRegs: []string{"long"},
		BackdropURL: "/backdrop", Overview: "简介",
	}
	require.NoError(t, repo.Save(ctx, row))
	full, err := repo.List(ctx, subscriber.ListBangumiReq{})
	require.NoError(t, err)
	require.Len(t, full, 1)
	require.Equal(t, row.Overview, full[0].Overview)
	cards, err := repo.List(ctx, subscriber.ListBangumiReq{CardsOnly: true})
	require.NoError(t, err)
	require.Len(t, cards, 1)
	require.Empty(t, cards[0].RSSLink)
	require.Empty(t, cards[0].IncludeRegs)
	require.Empty(t, cards[0].Overview)
	require.Empty(t, cards[0].BackdropURL)
	require.Equal(t, row.ReleaseGroup, cards[0].ReleaseGroup)
	require.Equal(t, row.EpisodeOffset, cards[0].EpisodeOffset)
	require.Equal(t, row.EpisodeTotalNum, cards[0].EpisodeTotalNum)
	require.Equal(t, row.LastAirEpisode, cards[0].LastAirEpisode)
	require.Equal(t, row.PosterURL, cards[0].PosterURL)
	require.Equal(t, row.AirWeekday, cards[0].AirWeekday)
	require.Equal(t, full[0].CreatedAt, cards[0].CreatedAt)
}

func TestUpdateSettingsDoesNotRecreateSubscriptionOrOverwriteProgress(t *testing.T) {
	ctx := t.Context()
	repo := New(setupTestDB(t))
	original := subscriber.Bangumi{
		SubscriptionID: "live", Name: "更新测试", ReleaseGroup: "Group", Season: 2, RSSLink: "rss",
		Active: true, Priority: 99, LastAirEpisode: 4, EpisodeOffset: 1, EpisodeTotalNum: 12, PosterURL: "poster",
	}
	require.NoError(t, repo.Save(ctx, original))
	settings := subscriber.Bangumi{SubscriptionID: "live", EpisodeOffset: -1, IncludeRegs: []string{"筛选"}, Overview: "新简介"}
	require.NoError(t, repo.UpdateLastAirEpisode(ctx, original.SubscriptionID, 9))
	for range 2 {
		require.NoError(t, repo.UpdateSettings(ctx, settings))
		got, err := repo.Get(ctx, original.SubscriptionID)
		require.NoError(t, err)
		assert.Equal(t, 7, got.LastAirEpisode)
		assert.Equal(t, -1, got.EpisodeOffset)
		assert.Equal(t, original.RSSLink, got.RSSLink)
		assert.Equal(t, original.PosterURL, got.PosterURL)
		assert.Equal(t, original.Name, got.Name)
		assert.Equal(t, original.Season, got.Season)
		assert.Equal(t, settings.IncludeRegs, got.IncludeRegs)
		assert.Equal(t, settings.Overview, got.Overview)
		assert.False(t, got.Active)
		assert.Zero(t, got.Priority)
		assert.Zero(t, got.EpisodeTotalNum)
	}
	require.NoError(t, repo.Delete(ctx, original.SubscriptionID))
	require.ErrorIs(t, repo.UpdateSettings(ctx, settings), subscriber.ErrSubscriberNotFound)
	_, err := repo.Get(ctx, original.SubscriptionID)
	require.ErrorIs(t, err, subscriber.ErrSubscriberNotFound)
}
