package scrape

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScraperCronSchedule(t *testing.T) {
	repo := setupScrapeTestRepository(t)
	s := NewScraper(Dependency{
		Config:     Config{Enable: true, CheckCron: DefaultCheckCron},
		Repository: repo,
	})
	defer s.Close()

	nextRun := func() time.Time {
		return s.cron.Entry(s.cronEntryID).Schedule.Next(time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local))
	}
	assert.Equal(t, time.Date(2026, 1, 1, 1, 0, 0, 0, time.Local), nextRun())

	require.NoError(t, s.Reload(&Config{Enable: true, CheckCron: "30 5 * * *"}))
	assert.Equal(t, time.Date(2026, 1, 1, 5, 30, 0, 0, time.Local), nextRun())
	assert.Len(t, s.cron.Entries(), 1)

	err := s.Reload(&Config{Enable: false, CheckCron: "04:00"})
	require.Error(t, err)
	assert.True(t, s.Enable(), "非法 Cron 不应覆盖原配置")
	assert.Equal(t, time.Date(2026, 1, 1, 5, 30, 0, 0, time.Local), nextRun())

	require.NoError(t, repo.Add(context.Background(), MetadataCheckTask{FilePath: "/media/a.mkv"}))
	require.NoError(t, s.Reload(&Config{Enable: false, CheckCron: DefaultCheckCron}))
	assert.False(t, s.Enable())
	tasks, err := repo.List(context.Background())
	require.NoError(t, err)
	assert.Empty(t, tasks, "关闭补全时清空待补全任务")
}
