package scrape

import (
	"github.com/robfig/cron/v3"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/pkg/cronexpr"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

type DownloadType = downloader.DownloadType

// ScrapeStatus 刮削状态
type ScrapeStatus string

const (
	// ScrapeStatusPending 未刮削
	ScrapeStatusPending ScrapeStatus = "pending"
	// ScrapeStatusMissingTitle 缺少标题
	ScrapeStatusMissingTitle ScrapeStatus = "missingTitle"
	// ScrapeStatusMissingPlot 缺少简介
	ScrapeStatusMissingPlot ScrapeStatus = "missingPlot"
	// ScrapeStatusMissingImage 缺少海报
	ScrapeStatusMissingImage ScrapeStatus = "missingImage"
)

type AddMetadataFillTaskReq struct {
	TMDBID      int
	FilePath    string
	BangumiName string
	PosterURL   string
	Season      int
	Episode     int
}

const DefaultCheckCron = "0 1 * * *"

type Config struct {
	Enable    bool   `mapstructure:"enable" json:"enable" default:"false"`
	CheckCron string `mapstructure:"check_cron" json:"checkCron" default:"0 1 * * *"`
}

func (c Config) schedule() (cron.Schedule, error) {
	sched, err := cronexpr.Parse(c.CheckCron)
	if err != nil {
		return nil, errs.NewBadRequest("元数据补全 Cron 表达式格式错误，应为标准 5 段格式（分 时 日 月 周，如 " + DefaultCheckCron + "）")
	}
	return sched, nil
}

type MetadataCheckTask struct {
	ID          uint           `json:"id"`
	TMDBID      int            `json:"tmdbID"`
	FilePath    string         `json:"filePath"`
	BangumiName string         `json:"bangumiName"`
	PosterURL   string         `json:"posterURL"`
	Season      int            `json:"season"`
	Episode     int            `json:"episode"`
	Statuses    []ScrapeStatus `json:"statuses"`
}

var ErrTaskNotFound = errs.NewNotFound("任务未找到")
