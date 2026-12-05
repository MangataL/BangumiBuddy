package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/notice"
	"github.com/MangataL/BangumiBuddy/internal/notice/bark"
)

type spyNotifier struct {
	notice.Empty
	washedCalls []notice.NoticeWashedReq
}

func (s *spyNotifier) NoticeWashed(_ context.Context, req notice.NoticeWashedReq) error {
	s.washedCalls = append(s.washedCalls, req)
	return nil
}

func boolPtr(v bool) *bool { return &v }

func TestAdapter_NoticeWashedFiltering(t *testing.T) {
	deleted := []notice.WashDeletedItem{
		{BangumiName: "Frieren", Season: 1, ReleaseGroup: "B", TargetName: "ep01.mkv", TargetType: "torrent"},
	}
	washErr := errors.New("delete failed")

	testCases := []struct {
		name       string
		cfg        Config
		req        notice.NoticeWashedReq
		wantCalled bool
	}{
		{
			name:       "disabled adapter suppresses all",
			cfg:        Config{Enabled: false, NoticePoints: NoticePoints{Washed: boolPtr(true), Error: boolPtr(true)}},
			req:        notice.NoticeWashedReq{Mode: "priority_episode", Deleted: deleted},
			wantCalled: false,
		},
		{
			name:       "nil washed defaults to true for success",
			cfg:        Config{Enabled: true, NoticePoints: NoticePoints{Washed: nil, Error: boolPtr(false)}},
			req:        notice.NoticeWashedReq{Mode: "priority_episode", Deleted: deleted},
			wantCalled: true,
		},
		{
			name:       "washed false suppresses success",
			cfg:        Config{Enabled: true, NoticePoints: NoticePoints{Washed: boolPtr(false), Error: boolPtr(true)}},
			req:        notice.NoticeWashedReq{Mode: "priority_episode", Deleted: deleted},
			wantCalled: false,
		},
		{
			name:       "error only respects error true",
			cfg:        Config{Enabled: true, NoticePoints: NoticePoints{Washed: boolPtr(false), Error: boolPtr(true)}},
			req:        notice.NoticeWashedReq{Mode: "scheduled_group", Error: washErr},
			wantCalled: true,
		},
		{
			name:       "error only suppressed when error false even if washed true",
			cfg:        Config{Enabled: true, NoticePoints: NoticePoints{Washed: boolPtr(true), Error: boolPtr(false)}},
			req:        notice.NoticeWashedReq{Mode: "scheduled_group", Error: washErr},
			wantCalled: false,
		},
		{
			name:       "partial success sends when washed true and error false",
			cfg:        Config{Enabled: true, NoticePoints: NoticePoints{Washed: boolPtr(true), Error: boolPtr(false)}},
			req:        notice.NoticeWashedReq{Mode: "scheduled_group", Deleted: deleted, Error: washErr},
			wantCalled: true,
		},
		{
			name:       "partial success sends when washed false and error true",
			cfg:        Config{Enabled: true, NoticePoints: NoticePoints{Washed: boolPtr(false), Error: boolPtr(true)}},
			req:        notice.NoticeWashedReq{Mode: "scheduled_group", Deleted: deleted, Error: washErr},
			wantCalled: true,
		},
		{
			name:       "partial success suppressed when both washed and error false",
			cfg:        Config{Enabled: true, NoticePoints: NoticePoints{Washed: boolPtr(false), Error: boolPtr(false)}},
			req:        notice.NoticeWashedReq{Mode: "scheduled_group", Deleted: deleted, Error: washErr},
			wantCalled: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			spy := &spyNotifier{}
			a := &Adapter{
				config:   tc.cfg,
				notifier: spy,
			}

			require.NoError(t, a.NoticeWashed(t.Context(), tc.req))
			if tc.wantCalled {
				require.Len(t, spy.washedCalls, 1)
				assert.Equal(t, tc.req, spy.washedCalls[0])
			} else {
				assert.Empty(t, spy.washedCalls)
			}
		})
	}
}

func TestVersionNoticeOptOut(t *testing.T) {
	req := notice.VersionUpdate{Title: "升级", Body: "v1.3.0"}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		require.Equal(t, req.Title, payload["title"])
		require.Equal(t, req.Body, payload["body"])
		calls.Add(1)
	}))
	t.Cleanup(server.Close)
	cfg := Config{Enabled: true, Type: "bark", Bark: bark.Config{ServerPath: server.URL}}
	discards := 0
	a := NewAdapter(cfg, nil, func() error { discards++; return nil })
	require.NoError(t, a.NoticeVersionUpdated(t.Context(), req))
	require.EqualValues(t, 1, calls.Load())
	cfg.NoticePoints.VersionUpdated = boolPtr(false)
	require.NoError(t, a.Reload(&cfg))
	require.NoError(t, a.NoticeVersionUpdated(t.Context(), req))
	require.EqualValues(t, 1, calls.Load())
	require.Equal(t, 1, discards)
	cfg.NoticePoints.VersionUpdated = boolPtr(true)
	require.NoError(t, a.Reload(&cfg))
	require.NoError(t, a.NoticeVersionUpdated(t.Context(), req))
	require.EqualValues(t, 2, calls.Load())
	cfg.Enabled = false
	require.NoError(t, a.Reload(&cfg))
	require.NoError(t, a.NoticeVersionUpdated(t.Context(), req))
	require.EqualValues(t, 2, calls.Load())
	require.Equal(t, 2, discards)
}
