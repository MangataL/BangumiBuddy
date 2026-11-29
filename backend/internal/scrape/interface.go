package scrape

import (
	"context"
)

type Interface interface {
	// ListTasks 获取刮削任务列表
	ListTasks(ctx context.Context) ([]MetadataCheckTask, error)
	// TriggerScrape 触发单个任务刮削
	TriggerScrape(ctx context.Context, id uint) error
	// TriggerScrapeAll 触发全部任务刮削
	TriggerScrapeAll(ctx context.Context) error
}
