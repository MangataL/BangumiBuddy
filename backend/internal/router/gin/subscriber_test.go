package gin

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/meta"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	subrepo "github.com/MangataL/BangumiBuddy/internal/subscriber/repository"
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

func TestSubscriber_WashBangumis(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "data.db")))
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	service := washer.New(washer.Dependency{
		Subscriber:      subrepo.New(db),
		TorrentOperator: downloader.NewTorrentOperator(db),
	})
	t.Cleanup(service.Close)

	for _, tc := range []struct {
		name    string
		service *washer.Service
		body    string
		status  int
		want    string
	}{
		{"preview", service, `{"mode":"scheduled_group","dryRun":true}`, http.StatusOK,
			`{"mode":"scheduled_group","dryRun":true,"subscriptionTargets":[],"torrentTargets":[],"deletedSubscriptions":0,"deletedTorrents":0,"skippedCount":0,"failures":[]}`},
		{"execute missing hash", service, `{"mode":"same_group_version","targetHashes":["h1"]}`, http.StatusOK,
			`{"mode":"same_group_version","dryRun":false,"subscriptionTargets":[],"torrentTargets":[],"deletedSubscriptions":0,"deletedTorrents":0,"skippedCount":1,"failures":[]}`},
		{"automatic mode", service, `{"mode":"priority_episode","dryRun":true}`, http.StatusBadRequest, `{"error":"不支持的洗版模式"}`},
		{"unknown mode", service, `{"mode":"unknown"}`, http.StatusBadRequest, `{"error":"不支持的洗版模式"}`},
		{"empty mode", nil, `{}`, http.StatusBadRequest, `{"error":"不支持的洗版模式"}`},
		{"missing service", nil, `{"mode":"scheduled_group"}`, http.StatusInternalServerError, `{"error":"洗版服务未初始化"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/apis/v1/bangumis/wash", bytes.NewBufferString(tc.body))
			New(Dependency{Washer: tc.service}).WashBangumis(c)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.JSONEq(t, tc.want, w.Body.String())
		})
	}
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
