package notice

import (
	"fmt"
	"strings"
	"time"
)

type NoticeReq struct {
	Title   string
	Content string
}

type NoticeSubscriptionUpdatedReq struct {
	BangumiName  string
	Poster       string
	Season       int
	ReleaseGroup string
	RSSGUID      string
	Error        error
}

type DownloadStatus string

type NoticeDownloadedReq struct {
	RSSGUID     string
	TorrentName string
	Failed      bool
	FailDetail  string
	Cost        time.Duration
	Size        int64
}

type NoticeSubscriptionTransferredReq struct {
	RSSGUID       string
	FileName      string
	BangumiName   string
	Season        int
	ReleaseGroup  string
	Poster        string
	MediaFilePath string
	Error         error
}

type NoticeTaskTransferredReq struct {
	Warning        string
	BangumiName    string
	TorrentName    string
	Error          error
	MediaFilePaths map[string]string
}

type WashDeletedItem struct {
	BangumiName  string
	Season       int
	ReleaseGroup string
	TargetName   string
	TargetType   string // "subscription" or "torrent"
	Reason       string
}

type NoticeWashedReq struct {
	Mode    string
	Trigger string
	Deleted []WashDeletedItem
	Error   error
}

func WashModeLabel(mode string) string {
	switch mode {
	case "priority_episode":
		return "优先级单集洗版"
	case "scheduled_group":
		return "定时完结清理"
	case "same_group_version":
		return "同订阅版本清理"
	default:
		return mode
	}
}

func WashTriggerLabel(trigger string) string {
	switch trigger {
	case "auto_transfer":
		return "自动转移触发"
	case "scheduled":
		return "定时任务"
	case "manual":
		return "手动执行"
	default:
		return trigger
	}
}

func WashTargetTypeLabel(targetType string) string {
	switch targetType {
	case "subscription":
		return "订阅"
	case "torrent":
		return "种子"
	default:
		return targetType
	}
}

func FormatWashTitle(req NoticeWashedReq) string {
	modeLabel := WashModeLabel(req.Mode)
	switch {
	case len(req.Deleted) == 0 && req.Error != nil:
		return fmt.Sprintf("自动洗版失败：%s", modeLabel)
	case len(req.Deleted) > 0 && req.Error != nil:
		return fmt.Sprintf("自动洗版部分成功：%s", modeLabel)
	default:
		return fmt.Sprintf("自动洗版完成：%s", modeLabel)
	}
}

func appendWashDeletedLines(b *strings.Builder, items []WashDeletedItem, seasonFmt string) {
	fmt.Fprintf(b, "已清理: %d 项\n", len(items))
	for _, item := range items {
		season := fmt.Sprintf(seasonFmt, item.Season)
		fmt.Fprintf(b, "- [%s] %s %s (%s) %s",
			WashTargetTypeLabel(item.TargetType),
			item.BangumiName,
			season,
			item.ReleaseGroup,
			item.TargetName,
		)
		if item.Reason != "" {
			fmt.Fprintf(b, "（%s）", item.Reason)
		}
		b.WriteByte('\n')
	}
}

func FormatWashPlainText(req NoticeWashedReq, seasonFmt, errorPrefix string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "触发方式: %s\n", WashTriggerLabel(req.Trigger))
	if len(req.Deleted) > 0 {
		appendWashDeletedLines(&b, req.Deleted, seasonFmt)
	}
	if req.Error != nil {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s%s", errorPrefix, req.Error.Error())
	}
	return strings.TrimSpace(b.String())
}
