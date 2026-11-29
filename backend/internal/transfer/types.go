package transfer

import "github.com/MangataL/BangumiBuddy/pkg/subtitle"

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

type GetFileTransferredReq struct {
	OriginFile string
	NewFileID  string
}

type ListFileTransferredReq struct {
	SubscriptionID string
	BangumiName    string
	Season         int
}

type DeleteFileTransferredReq struct {
	OriginFile     string
	NewFile        string
	NewFileID      string
	SubscriptionID string
}
