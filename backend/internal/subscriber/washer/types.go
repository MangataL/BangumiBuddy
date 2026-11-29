package washer

import (
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

const DefaultScheduledWashCron = "0 4 * * *"

var washCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

type Config struct {
	EnablePriorityEpisodeWash  bool   `mapstructure:"enable_priority_episode_wash" json:"enablePriorityEpisodeWash"`
	EnableScheduledGroupWash   bool   `mapstructure:"enable_scheduled_group_wash" json:"enableScheduledGroupWash"`
	ScheduledWashCron          string `mapstructure:"scheduled_wash_cron" json:"scheduledWashCron" default:"0 4 * * *"`
	EnableSameGroupVersionWash bool   `mapstructure:"enable_same_group_version_wash" json:"enableSameGroupVersionWash"`
}

func NormalizeWashCron(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return DefaultScheduledWashCron
	}
	return trimmed
}

func ParseWashCron(value string) (cron.Schedule, error) {
	spec := NormalizeWashCron(value)
	sched, err := washCronParser.Parse(spec)
	if err != nil {
		return nil, errs.NewBadRequest("定时洗版 Cron 表达式格式错误，应为标准 5 段格式（分 时 日 月 周，如 0 4 * * *）")
	}
	return sched, nil
}

func (c Config) Validate() error {
	_, err := ParseWashCron(c.ScheduledWashCron)
	return err
}

type Mode string

const (
	ModePriorityEpisode  Mode = "priority_episode"
	ModeScheduledGroup   Mode = "scheduled_group"
	ModeSameGroupVersion Mode = "same_group_version"
)

type Trigger string

const (
	TriggerAutoTransfer Trigger = "auto_transfer"
	TriggerScheduled    Trigger = "scheduled"
	TriggerManual       Trigger = "manual"
)

const (
	TimeBasisRSSPublishedAt = "rss_published_at"
	TimeBasisCreatedAt      = "created_at"
)

type RunReq struct {
	Mode                  Mode     `json:"mode"`
	DryRun                bool     `json:"dryRun"`
	TargetSubscriptionIDs []string `json:"targetSubscriptionIDs"`
	TargetHashes          []string `json:"targetHashes"`
}

type WashSubscriptionTarget struct {
	SubscriptionID string   `json:"subscriptionID"`
	BangumiName    string   `json:"bangumiName"`
	Season         int      `json:"season"`
	ReleaseGroup   string   `json:"releaseGroup"`
	Priority       int      `json:"priority"`
	TorrentCount   int      `json:"torrentCount"`
	TorrentNames   []string `json:"torrentNames,omitempty"`
	ActiveGroups   []string `json:"activeGroups"`
	Reason         string   `json:"reason"`
}

type WashTorrentTarget struct {
	Hash            string    `json:"hash"`
	SubscriptionID  string    `json:"subscriptionID"`
	BangumiName     string    `json:"bangumiName"`
	Season          int       `json:"season"`
	ReleaseGroup    string    `json:"releaseGroup"`
	Priority        int       `json:"priority"`
	TorrentName     string    `json:"torrentName"`
	RSSGUID         string    `json:"rssGUID"`
	Episodes        []int     `json:"episodes"`
	Collection      bool      `json:"collection"`
	TimeBasis       string    `json:"timeBasis"`
	OldTime         time.Time `json:"oldTime"`
	ReplacedByHash  string    `json:"replacedByHash"`
	ReplacedByName  string    `json:"replacedByName"`
	ReplacedByGroup string    `json:"replacedByGroup"`
	ReplacedByTime  time.Time `json:"replacedByTime"`
	Reason          string    `json:"reason"`
}

type WashFailure struct {
	TargetID string `json:"targetID"`
	Name     string `json:"name"`
	Error    string `json:"error"`
}

type RunResp struct {
	Mode                 Mode                     `json:"mode"`
	DryRun               bool                     `json:"dryRun"`
	SubscriptionTargets  []WashSubscriptionTarget `json:"subscriptionTargets"`
	TorrentTargets       []WashTorrentTarget      `json:"torrentTargets"`
	DeletedSubscriptions int                      `json:"deletedSubscriptions"`
	DeletedTorrents      int                      `json:"deletedTorrents"`
	SkippedCount         int                      `json:"skippedCount"`
	Failures             []WashFailure            `json:"failures"`
}

func newRunResp(mode Mode, dryRun bool) RunResp {
	return RunResp{
		Mode:                mode,
		DryRun:              dryRun,
		SubscriptionTargets: make([]WashSubscriptionTarget, 0),
		TorrentTargets:      make([]WashTorrentTarget, 0),
		Failures:            make([]WashFailure, 0),
	}
}
