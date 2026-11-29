package bark

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/notice"
)

func TestNoticeWashed(t *testing.T) {
	var payloads []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		payloads = append(payloads, body)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	n := NewBarkNotifier(Config{ServerPath: server.URL})
	err := n.NoticeWashed(context.Background(), notice.NoticeWashedReq{
		Mode:    "priority_episode",
		Trigger: "auto_transfer",
		Deleted: []notice.WashDeletedItem{
			{BangumiName: "Frieren", Season: 1, ReleaseGroup: "ANi", TargetName: "ep01.mkv", TargetType: "torrent", Reason: "superseded"},
		},
		Error: errors.New("partial error"),
	})
	require.NoError(t, err)
	require.Len(t, payloads, 1)
	assert.Equal(t, "自动洗版部分成功：优先级单集洗版", payloads[0]["title"])
	assert.Contains(t, payloads[0]["body"], "Frieren S1 (ANi) ep01.mkv")
}
