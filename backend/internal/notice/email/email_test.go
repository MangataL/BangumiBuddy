package email

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/MangataL/BangumiBuddy/internal/notice"
)

func TestBuildWashedEmail(t *testing.T) {
	item := notice.WashDeletedItem{
		BangumiName:  "Frieren",
		Season:       2,
		ReleaseGroup: "ANi",
		TargetName:   "ep01.mkv",
		TargetType:   "torrent",
		Reason:       "superseded",
	}

	subject, body := buildWashedEmail(notice.NoticeWashedReq{
		Mode:    "priority_episode",
		Trigger: "auto_transfer",
		Deleted: []notice.WashDeletedItem{item},
	})
	assert.Equal(t, "自动洗版完成：优先级单集洗版", subject)
	assert.Contains(t, body, "Frieren 第2季")

	subject, body = buildWashedEmail(notice.NoticeWashedReq{
		Mode:    "same_group_version",
		Trigger: "manual",
		Deleted: []notice.WashDeletedItem{item},
		Error:   errors.New("partial fail"),
	})
	assert.Equal(t, "自动洗版部分成功：同订阅版本清理", subject)
	assert.Contains(t, body, "partial fail")

	subject, body = buildWashedEmail(notice.NoticeWashedReq{
		Mode:    "scheduled_group",
		Trigger: "scheduled",
		Error:   errors.New("total fail"),
	})
	assert.Equal(t, "自动洗版失败：定时完结清理", subject)
	assert.Contains(t, body, "total fail")
}
