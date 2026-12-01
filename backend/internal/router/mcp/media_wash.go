package mcp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/washer"
)

type previewWashInput struct {
	Mode washer.Mode `json:"mode" jsonschema:"洗版模式，scheduled_group 或 same_group_version"`
}

type applyWashInput struct {
	previewWashInput
	TargetSubscriptionIDs []string `json:"targetSubscriptionIDs,omitempty" jsonschema:"scheduled_group 模式下从预览选定的订阅 ID"`
	TargetHashes          []string `json:"targetHashes,omitempty" jsonschema:"same_group_version 模式下从预览选定的种子哈希"`
}

type publicWashTorrentTarget struct {
	Hash            string    `json:"hash"`
	SubscriptionID  string    `json:"subscriptionID"`
	BangumiName     string    `json:"bangumiName"`
	Season          int       `json:"season"`
	ReleaseGroup    string    `json:"releaseGroup"`
	Priority        int       `json:"priority"`
	TorrentName     string    `json:"torrentName"`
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

type washOutput struct {
	Mode                 washer.Mode                     `json:"mode"`
	DryRun               bool                            `json:"dryRun"`
	SubscriptionTargets  []washer.WashSubscriptionTarget `json:"subscriptionTargets"`
	TorrentTargets       []publicWashTorrentTarget       `json:"torrentTargets"`
	DeletedSubscriptions int                             `json:"deletedSubscriptions"`
	DeletedTorrents      int                             `json:"deletedTorrents"`
	SkippedCount         int                             `json:"skippedCount"`
	Failures             []washer.WashFailure            `json:"failures"`
}

func washSummary(result washer.RunResp) washOutput {
	out := washOutput{
		Mode: result.Mode, DryRun: result.DryRun,
		SubscriptionTargets:  result.SubscriptionTargets,
		TorrentTargets:       make([]publicWashTorrentTarget, 0, len(result.TorrentTargets)),
		DeletedSubscriptions: result.DeletedSubscriptions, DeletedTorrents: result.DeletedTorrents,
		SkippedCount: result.SkippedCount, Failures: make([]washer.WashFailure, 0, len(result.Failures)),
	}
	for _, t := range result.TorrentTargets {
		out.TorrentTargets = append(out.TorrentTargets, publicWashTorrentTarget{
			Hash: t.Hash, SubscriptionID: t.SubscriptionID, BangumiName: t.BangumiName,
			Season: t.Season, ReleaseGroup: t.ReleaseGroup, Priority: t.Priority, TorrentName: t.TorrentName,
			Episodes: t.Episodes, Collection: t.Collection, TimeBasis: t.TimeBasis, OldTime: t.OldTime,
			ReplacedByHash: t.ReplacedByHash, ReplacedByName: t.ReplacedByName, ReplacedByGroup: t.ReplacedByGroup,
			ReplacedByTime: t.ReplacedByTime, Reason: t.Reason,
		})
	}
	for _, failure := range result.Failures {
		failure.Error = "洗版目标删除失败"
		out.Failures = append(out.Failures, failure)
	}
	return out
}

func registerWashTools(c *catalog, service *washer.Service) {
	addTool(c, mcpoauth.LibraryRead, "preview_wash", "预览洗版候选项。scheduled_group 预览可删除的已停止订阅，same_group_version 预览可替换的旧版种子。", readOnly,
		func(ctx context.Context, in previewWashInput) (washOutput, error) {
			if in.Mode != washer.ModeScheduledGroup && in.Mode != washer.ModeSameGroupVersion {
				return washOutput{}, errors.New("洗版模式必须为 scheduled_group 或 same_group_version")
			}
			result, err := service.RunManual(ctx, washer.RunReq{Mode: in.Mode, DryRun: true})
			return mediaResult(washSummary(result), err, "预览洗版失败")
		})

	addTool(c, mcpoauth.LibraryWrite, "apply_wash", "执行选定的洗版目标。符合条件的下载器任务和原始文件会被删除，scheduled_group 模式还会删除符合条件的已停止订阅。", destructive,
		func(ctx context.Context, in applyWashInput) (washOutput, error) {
			switch in.Mode {
			case washer.ModeScheduledGroup:
				if !hasWashTargets(in.TargetSubscriptionIDs) || len(in.TargetHashes) != 0 {
					return washOutput{}, errors.New("scheduled_group 需要提供预览选定的订阅 ID")
				}
			case washer.ModeSameGroupVersion:
				if !hasWashTargets(in.TargetHashes) || len(in.TargetSubscriptionIDs) != 0 {
					return washOutput{}, errors.New("same_group_version 需要提供预览选定的种子哈希")
				}
			default:
				return washOutput{}, errors.New("洗版模式必须为 scheduled_group 或 same_group_version")
			}
			result, err := service.RunManual(ctx, washer.RunReq{
				Mode: in.Mode, TargetSubscriptionIDs: in.TargetSubscriptionIDs, TargetHashes: in.TargetHashes,
			})
			return mediaResult(washSummary(result), err, "执行洗版失败")
		})
}

func hasWashTargets(targets []string) bool {
	return len(targets) > 0 && !slices.ContainsFunc(targets, func(target string) bool {
		return strings.TrimSpace(target) == ""
	})
}
