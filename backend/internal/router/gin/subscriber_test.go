package gin

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/meta"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/washer"
)

func TestSubscriber_ParseRSS(t *testing.T) {
	initArgs := func(req subscriber.ParserRSSReq) args {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		u, _ := url.Parse("/bangumi/rss")
		q := u.Query()
		if req.RSSLink != "" {
			q.Set("rss_link", req.RSSLink)
		}
		if req.TMDBID != 0 {
			q.Set("tmdb_id", strconv.Itoa(req.TMDBID))
		}
		u.RawQuery = q.Encode()
		c.Request, _ = http.NewRequest("GET", u.String(), nil)
		return args{
			ctx:    c,
			writer: w,
		}
	}

	testCases := []struct {
		name       string
		args       args
		fake       func(t *testing.T) (subscriber.Interface, func())
		wantStatus int
		wantBody   string
	}{
		{
			name: "success",
			args: initArgs(subscriber.ParserRSSReq{
				RSSLink: "link",
				TMDBID:  1,
			}),
			fake: func(t *testing.T) (subscriber.Interface, func()) {
				ctrl := gomock.NewController(t)
				sm := subscriber.NewMockInterface(ctrl)
				sm.EXPECT().ParseRSS(gomock.Any(), subscriber.ParserRSSReq{
					RSSLink: "link",
					TMDBID:  1,
				}).Return(subscriber.ParseRSSRsp{
					Name:               "name",
					Season:             2,
					Seasons:            []meta.Season{{Number: 2, AirDate: "2024-07-04", EpisodeTotalNum: 12, PosterURL: "s2.jpg"}},
					RecommendationDate: "2024-07-05",
					EpisodeTotalNum:    12,
					PosterURL:          "s2.jpg",
					Year:               "2024",
					TMDBID:             1,
					RSSLink:            "link",
				}, nil).AnyTimes()
				return sm, ctrl.Finish
			},
			wantStatus: http.StatusOK,
			wantBody:   `{"name":"name","season":2,"seasons":[{"number":2,"airDate":"2024-07-04","airWeekday":null,"episodeTotalNum":12,"posterURL":"s2.jpg"}],"recommendationDate":"2024-07-05","year":"2024","tmdbID":1,"rssLink":"link","releaseGroup":"","episodeTotalNum":12,"airWeekday":null,"posterURL":"s2.jpg","backdropURL":""}`,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			dep, clo := tc.fake(t)
			defer clo()
			a := New(Dependency{
				Subscriber: dep,
			})

			a.ParseRSS(tc.args.ctx)

			assert.Equal(t, tc.wantStatus, tc.args.writer.Code)
			assert.JSONEq(t, tc.wantBody, tc.args.writer.Body.String())
		})
	}
}

type stubWasher struct {
	gotReq washer.RunReq
	resp   washer.RunResp
	err    error
}

func (s *stubWasher) AfterTorrentTransfer(context.Context, string, bool) {}
func (s *stubWasher) Reload(interface{}) error                           { return nil }
func (s *stubWasher) Close()                                             {}
func (s *stubWasher) RunManual(_ context.Context, req washer.RunReq) (washer.RunResp, error) {
	s.gotReq = req
	return s.resp, s.err
}

func TestSubscriber_WashBangumis(t *testing.T) {
	makeCtx := func(body string) args {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request, _ = http.NewRequest(http.MethodPost, "/apis/v1/bangumis/wash", bytes.NewBufferString(body))
		c.Request.Header.Set("Content-Type", "application/json")
		return args{ctx: c, writer: w}
	}

	t.Run("dryRun scheduled_group", func(t *testing.T) {
		sw := &stubWasher{
			resp: washer.RunResp{
				Mode:   washer.ModeScheduledGroup,
				DryRun: true,
				SubscriptionTargets: []washer.WashSubscriptionTarget{
					{
						SubscriptionID: "sub-b",
						BangumiName:    "Frieren",
						Season:         1,
						ReleaseGroup:   "LoliHouse",
						Priority:       5,
						TorrentCount:   2,
						ActiveGroups:   []string{"ANi (优先级:10)"},
						Reason:         "cleaned",
					},
				},
				TorrentTargets: []washer.WashTorrentTarget{},
				Failures:       []washer.WashFailure{},
			},
		}
		a := makeCtx(`{"mode":"scheduled_group","dryRun":true}`)
		r := New(Dependency{Washer: sw})
		r.WashBangumis(a.ctx)

		assert.Equal(t, http.StatusOK, a.writer.Code)
		assert.Equal(t, washer.ModeScheduledGroup, sw.gotReq.Mode)
		assert.True(t, sw.gotReq.DryRun)
		assert.JSONEq(t, `{"mode":"scheduled_group","dryRun":true,"subscriptionTargets":[{"subscriptionID":"sub-b","bangumiName":"Frieren","season":1,"releaseGroup":"LoliHouse","priority":5,"torrentCount":2,"activeGroups":["ANi (优先级:10)"],"reason":"cleaned"}],"torrentTargets":[],"deletedSubscriptions":0,"deletedTorrents":0,"skippedCount":0,"failures":[]}`, a.writer.Body.String())
	})

	t.Run("execute same_group_version", func(t *testing.T) {
		sw := &stubWasher{
			resp: washer.RunResp{
				Mode:                washer.ModeSameGroupVersion,
				DryRun:              false,
				SubscriptionTargets: []washer.WashSubscriptionTarget{},
				TorrentTargets:      []washer.WashTorrentTarget{},
				DeletedTorrents:     1,
				Failures:            []washer.WashFailure{},
			},
		}
		a := makeCtx(`{"mode":"same_group_version","dryRun":false,"targetHashes":["h1"]}`)
		r := New(Dependency{Washer: sw})
		r.WashBangumis(a.ctx)

		assert.Equal(t, http.StatusOK, a.writer.Code)
		assert.Equal(t, washer.ModeSameGroupVersion, sw.gotReq.Mode)
		assert.False(t, sw.gotReq.DryRun)
		assert.Equal(t, []string{"h1"}, sw.gotReq.TargetHashes)
	})

	t.Run("rejects unsupported modes with 400", func(t *testing.T) {
		for _, body := range []string{
			`{"mode":"priority_episode","dryRun":true}`,
			`{"mode":"unknown","dryRun":true}`,
			`{"mode":""}`,
		} {
			sw := &stubWasher{}
			a := makeCtx(body)
			r := New(Dependency{Washer: sw})
			r.WashBangumis(a.ctx)
			assert.Equal(t, http.StatusBadRequest, a.writer.Code, body)
		}
	})
}

func TestConfig_WashConfigEndpoints(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("{}\n"), 0644))
	repo, err := viper.NewRepo(cfgPath)
	require.NoError(t, err)

	r := New(Dependency{ConfigRepo: repo})

	wGet := httptest.NewRecorder()
	cGet, _ := gin.CreateTestContext(wGet)
	cGet.Request, _ = http.NewRequest(http.MethodGet, "/apis/v1/config/wash", nil)
	r.GetWashConfig(cGet)
	assert.Equal(t, http.StatusOK, wGet.Code)
	assert.JSONEq(t, `{"enablePriorityEpisodeWash":false,"enableScheduledGroupWash":false,"scheduledWashCron":"0 4 * * *","enableSameGroupVersionWash":false}`, wGet.Body.String())

	wPut := httptest.NewRecorder()
	cPut, _ := gin.CreateTestContext(wPut)
	cPut.Request, _ = http.NewRequest(http.MethodPut, "/apis/v1/config/wash", bytes.NewBufferString(`{"enablePriorityEpisodeWash":true,"enableScheduledGroupWash":true,"scheduledWashCron":"30 5 * * 0","enableSameGroupVersionWash":true}`))
	cPut.Request.Header.Set("Content-Type", "application/json")
	r.SetWashConfig(cPut)
	assert.Equal(t, http.StatusOK, wPut.Code)

	wGet2 := httptest.NewRecorder()
	cGet2, _ := gin.CreateTestContext(wGet2)
	cGet2.Request, _ = http.NewRequest(http.MethodGet, "/apis/v1/config/wash", nil)
	r.GetWashConfig(cGet2)
	assert.Equal(t, http.StatusOK, wGet2.Code)
	assert.JSONEq(t, `{"enablePriorityEpisodeWash":true,"enableScheduledGroupWash":true,"scheduledWashCron":"30 5 * * 0","enableSameGroupVersionWash":true}`, wGet2.Body.String())
}
