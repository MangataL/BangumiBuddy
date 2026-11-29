package adapter

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/notice"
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
