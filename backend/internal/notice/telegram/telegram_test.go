package telegram

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/notice"
)

func TestFormatAndSendNoticeWashed(t *testing.T) {
	var sentTexts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"Bot","username":"bot"}}`))
			return
		}
		require.NoError(t, r.ParseForm())
		sentTexts = append(sentTexts, r.FormValue("text"))
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	t.Cleanup(server.Close)

	bot, err := tgbotapi.NewBotAPIWithClient("test-token", server.URL+"/bot%s/%s", server.Client())
	require.NoError(t, err)

	n := &notifier{bot: bot, cfg: Config{ChatID: 42}}
	req := notice.NoticeWashedReq{
		Mode:    "same_group_version",
		Trigger: "manual",
		Deleted: []notice.WashDeletedItem{
			{BangumiName: "Frieren", Season: 2, ReleaseGroup: "ANi", TargetName: "ep01.mkv", TargetType: "torrent"},
		},
	}
	require.NoError(t, n.NoticeWashed(context.Background(), req))
	require.Len(t, sentTexts, 1)
	assert.Contains(t, sentTexts[0], "🧹 自动洗版完成：同订阅版本清理")
	assert.Contains(t, sentTexts[0], "Frieren 第2季")

	assert.Contains(t, formatWashedMessage(notice.NoticeWashedReq{Mode: "scheduled_group", Error: errors.New("e")}), "❌ 自动洗版失败")
	assert.Contains(t, formatWashedMessage(notice.NoticeWashedReq{
		Mode:    "priority_episode",
		Deleted: req.Deleted,
		Error:   errors.New("e"),
	}), "⚠️ 自动洗版部分成功")
}
