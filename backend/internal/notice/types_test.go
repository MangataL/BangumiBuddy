package notice

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWashLabels(t *testing.T) {
	assert.Equal(t, "优先级单集洗版", WashModeLabel("priority_episode"))
	assert.Equal(t, "定时完结清理", WashModeLabel("scheduled_group"))
	assert.Equal(t, "同订阅版本清理", WashModeLabel("same_group_version"))
	assert.Equal(t, "custom", WashModeLabel("custom"))

	assert.Equal(t, "自动转移触发", WashTriggerLabel("auto_transfer"))
	assert.Equal(t, "定时任务", WashTriggerLabel("scheduled"))
	assert.Equal(t, "手动执行", WashTriggerLabel("manual"))
	assert.Equal(t, "other", WashTriggerLabel("other"))

	assert.Equal(t, "订阅", WashTargetTypeLabel("subscription"))
	assert.Equal(t, "种子", WashTargetTypeLabel("torrent"))
	assert.Equal(t, "unknown", WashTargetTypeLabel("unknown"))
}

func TestFormatWashMessages(t *testing.T) {
	item := WashDeletedItem{
		BangumiName:  "Frieren",
		Season:       2,
		ReleaseGroup: "ANi",
		TargetName:   "ep01.mkv",
		TargetType:   "torrent",
		Reason:       "superseded",
	}

	assert.Equal(t, "自动洗版完成：优先级单集洗版", FormatWashTitle(NoticeWashedReq{
		Mode:    "priority_episode",
		Deleted: []WashDeletedItem{item},
	}))
	assert.Equal(t, "自动洗版部分成功：同订阅版本清理", FormatWashTitle(NoticeWashedReq{
		Mode:    "same_group_version",
		Deleted: []WashDeletedItem{item},
		Error:   errors.New("boom"),
	}))
	assert.Equal(t, "自动洗版失败：定时完结清理", FormatWashTitle(NoticeWashedReq{
		Mode:  "scheduled_group",
		Error: errors.New("boom"),
	}))

	body := FormatWashPlainText(NoticeWashedReq{
		Mode:    "priority_episode",
		Trigger: "auto_transfer",
		Deleted: []WashDeletedItem{item},
		Error:   errors.New("partial err"),
	}, "S%d", "错误详情:\n")
	assert.Contains(t, body, "触发方式: 自动转移触发")
	assert.Contains(t, body, "- [种子] Frieren S2 (ANi) ep01.mkv（superseded）")
	assert.Contains(t, body, "错误详情:\npartial err")
}
