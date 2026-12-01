package events

import (
	"time"

	"github.com/MangataL/BangumiBuddy/internal/types"
)

// Media 是处理发生时的媒体信息。
type Media struct {
	Name, ReleaseGroup, PosterURL string
	Season, TMDBID                int
}

type FileOutcome string

const (
	FileTransferred       FileOutcome = "transferred"
	FileSkippedByPriority FileOutcome = "skippedByPriority"
	FileFailed            FileOutcome = "failed"
)

type SubscriptionFileProcessed struct {
	SubscriptionID string
	Media          *Media // 查询订阅失败时为空
	Hash, RSSGUID  string
	FileName       string
	Episode        int
	LibraryPath    string
	Outcome        FileOutcome
	PreviousStatus types.TorrentStatus
	Err            error
}

func (e SubscriptionFileProcessed) EventKey() string { return e.Hash + "/" + e.FileName }

type SubscriptionTorrentTransferred struct {
	Hash string
	Auto bool
}

func (e SubscriptionTorrentTransferred) EventKey() string { return e.Hash }

type MagnetTaskTransferProcessed struct {
	Hash, TaskID   string
	TorrentName    string
	Media          *Media // 查询任务失败时为空
	PreviousStatus types.TorrentStatus
	Transferred    map[string]string // 源文件路径到入库路径
	Warning        string
	Err            error
}

func (e MagnetTaskTransferProcessed) EventKey() string { return e.Hash + "/" + e.TaskID }

type RSSDownloadSubmissionFinished struct {
	SubscriptionID string
	Media          Media
	Hash, RSSGUID  string
	Err            error
}

func (e RSSDownloadSubmissionFinished) EventKey() string { return e.SubscriptionID + "/" + e.RSSGUID }

type TorrentDownloadStatusChanged struct {
	Hash, TorrentName, RSSGUID string
	PreviousStatus, Status     types.TorrentStatus
	PreviousDetail, Detail     string
	Cost                       time.Duration
	Size                       int64
}

func (e TorrentDownloadStatusChanged) EventKey() string { return e.Hash }

type WashMode string
type WashTrigger string
type WashTargetType string

const (
	WashTargetTorrent      WashTargetType = "torrent"
	WashTargetSubscription WashTargetType = "subscription"
)

type WashDeletedItem struct {
	SubscriptionID string
	TargetID       string
	TargetName     string
	TargetType     WashTargetType
	BangumiName    string
	Season         int
	ReleaseGroup   string
	Reason         string
}

type WashFailure struct {
	TargetID string `json:"targetID"`
	Name     string `json:"name"`
	Error    string `json:"error"`
}

type WashRunFinished struct {
	Mode     WashMode
	Trigger  WashTrigger
	Deleted  []WashDeletedItem
	Failures []WashFailure
}

func (e WashRunFinished) EventKey() string {
	key := string(e.Mode) + "/" + string(e.Trigger)
	if len(e.Failures) > 0 {
		return key + "/" + e.Failures[0].TargetID
	}
	if len(e.Deleted) > 0 {
		return key + "/" + e.Deleted[0].TargetID
	}
	return key
}
