package transfer

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
)

type TransferReq struct {
}

type Meta struct {
	ChineseName     string
	Year            string
	Season          int
	EpisodeLocation string
	EpisodeOffset   int
	FileName        string
	FilePath        string
	SubscriptionID  string
	ReleaseGroup    string
	FontSubsetter   subtitle.Subsetter
	preparedSubsets map[string]preparedSubtitle
}

type DeletePriorityReq struct {
	NewFile        string
	SubscriptionID string
}

type Priority struct {
	NewFile        string
	SubscriptionID string
}

type FileTransferred struct {
	OriginFile     string
	BangumiName    string
	Season         int
	SubscriptionID string
	NewFile        string
	NewFileID      string
}

type SeasonEpisode struct {
	Season  int `json:"season"`
	Episode int `json:"episode"`
}

// SubscriptionEpisode 从订阅转移时保存的“番剧名/季/集”标识读取实际集数。
func (f FileTransferred) SubscriptionEpisode() *SeasonEpisode {
	if f.NewFile == "" || f.Season <= 0 {
		return nil
	}
	number, ok := strings.CutPrefix(f.NewFileID, fmt.Sprintf("%s/%d/", f.BangumiName, f.Season))
	if !ok {
		return nil
	}
	episode, err := strconv.Atoi(number)
	if err != nil {
		return nil
	}
	return &SeasonEpisode{Season: f.Season, Episode: episode}
}

type GetFileTransferredReq struct {
	OriginFile string
	NewFileID  string
	NewFile    string
}

type ListFileTransferredReq struct {
	OriginFiles    []string // nil 不限制，显式空列表不匹配任何记录
	NewFile        string
	SubscriptionID string
	BangumiName    string
	Season         int
}

type DeleteFileTransferredReq struct {
	OriginFile     string
	OriginFiles    []string
	NewFile        string
	NewFileID      string
	SubscriptionID string
}
