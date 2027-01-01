package gin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/meta"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

type fakeDiscovery struct {
	discovery.Catalog
	rssLink  string
	buildRSS func(bangumiID, groupID string) (string, error)
	rssReq   discovery.CandidateRSSReq
	batchReq discovery.BatchReleaseGroupsReq
}

func (f *fakeDiscovery) ListBangumis(
	context.Context,
	discovery.ListBangumiReq,
) ([]discovery.BangumiCandidate, error) {
	return nil, nil
}

func (f *fakeDiscovery) Search(context.Context, discovery.SearchReq) (discovery.SearchResp, error) {
	return discovery.SearchResp{}, nil
}

func (f *fakeDiscovery) BatchReleaseGroups(
	_ context.Context,
	req discovery.BatchReleaseGroupsReq,
) (discovery.BatchReleaseGroupsResp, error) {
	f.batchReq = req
	return discovery.BatchReleaseGroupsResp{
		Items: []discovery.ReleaseGroupSummary{
			{
				MikanBangumiID: "681",
				ReleaseGroups: []discovery.ReleaseGroupCandidate{
					{MikanSubgroupID: "370", Name: "夜莺工作室"},
				},
			},
		},
		Failures: []discovery.ReleaseGroupSummaryFailure{},
	}, nil
}

func (f *fakeDiscovery) GetBangumiDetail(context.Context, string) (discovery.BangumiDetail, error) {
	return discovery.BangumiDetail{}, nil
}

func (f *fakeDiscovery) BuildRSSLink(bangumiID, groupID string) (string, error) {
	if f.buildRSS != nil {
		return f.buildRSS(bangumiID, groupID)
	}
	return f.rssLink + "?id=" + bangumiID + "&group=" + groupID, nil
}

func (f *fakeDiscovery) BuildCandidateRSS(req discovery.CandidateRSSReq) (string, error) {
	f.rssReq = req
	return f.rssLink, nil
}

type fakeSubscriber struct {
	req subscriber.ParserRSSReq
}

func (f *fakeSubscriber) ParseRSS(ctx context.Context, req subscriber.ParserRSSReq) (subscriber.ParseRSSRsp, error) {
	f.req = req
	return subscriber.ParseRSSRsp{
		Name:         "哆啦A梦",
		Seasons:      []meta.Season{{Number: 1, AirDate: "2005-04-15", PosterURL: "s1.jpg"}},
		TMDBID:       req.TMDBID,
		RSSLink:      req.RSSLink,
		ReleaseGroup: "夜莺工作室",
	}, nil
}

func (f *fakeSubscriber) Subscribe(context.Context, subscriber.SubscribeReq) (subscriber.Bangumi, error) {
	return subscriber.Bangumi{}, nil
}

func (f *fakeSubscriber) Get(context.Context, string) (subscriber.Bangumi, error) {
	return subscriber.Bangumi{}, nil
}

func (f *fakeSubscriber) List(context.Context, subscriber.ListBangumiReq) ([]subscriber.Bangumi, error) {
	return nil, nil
}

func (f *fakeSubscriber) UpdateSubscription(context.Context, subscriber.UpdateSubscribeReq) error {
	return nil
}

func (f *fakeSubscriber) DeleteSubscription(context.Context, string, func() error) error {
	return nil
}

func (f *fakeSubscriber) UpdateLastAirEpisode(context.Context, string, int) error {
	return nil
}

func (f *fakeSubscriber) GetRSSMatch(context.Context, string) ([]subscriber.RSSMatch, error) {
	return nil, nil
}

func (f *fakeSubscriber) PreviewRSSMatch(
	context.Context,
	subscriber.PreviewRSSMatchReq,
) ([]subscriber.RSSMatch, error) {
	return nil, nil
}

func (f *fakeSubscriber) HandleBangumiSubscription(context.Context, string) error {
	return nil
}

func (f *fakeSubscriber) MarkRSSRecord(context.Context, subscriber.MarkRSSRecordReq) error {
	return nil
}

func (f *fakeSubscriber) GetSubscriptionCalendar(context.Context) (map[time.Weekday][]subscriber.CalendarItem, error) {
	return nil, nil
}

func (f *fakeSubscriber) StopSubscription(context.Context, string) error {
	return nil
}

func (f *fakeSubscriber) AutoStopSubscription(context.Context, string) bool {
	return false
}

func TestRouter_ParseDiscoveryCandidateRSS(t *testing.T) {
	d := &fakeDiscovery{rssLink: "https://mikanani.me/RSS/Bangumi?bangumiId=681&subgroupid=370"}
	s := &fakeSubscriber{}
	router := New(Dependency{
		Web: web.New(web.Dependency{Discovery: d, Subscriber: s}),
	})
	body, err := json.Marshal(discovery.CandidateRSSReq{
		MikanBangumiID:  "681",
		MikanSubgroupID: "370",
		TMDBID:          18692,
	})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request, _ = http.NewRequest("POST", "/discovery/mikan/rss/parse", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	router.ParseDiscoveryCandidateRSS(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, discovery.CandidateRSSReq{
		MikanBangumiID:  "681",
		MikanSubgroupID: "370",
		TMDBID:          18692,
	}, d.rssReq)
	assert.Equal(t, subscriber.ParserRSSReq{
		RSSLink: "https://mikanani.me/RSS/Bangumi?bangumiId=681&subgroupid=370",
		TMDBID:  18692,
	}, s.req)
	var got subscriber.ParseRSSRsp
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, "夜莺工作室", got.ReleaseGroup)
	require.Len(t, got.Seasons, 1)
	assert.Equal(t, "s1.jpg", got.Seasons[0].PosterURL)
	assert.NotContains(t, w.Body.String(), "recommendationDate")
}

func TestRouter_BatchDiscoveryReleaseGroups(t *testing.T) {
	d := &fakeDiscovery{}
	router := New(Dependency{Discovery: d})
	body, err := json.Marshal(discovery.BatchReleaseGroupsReq{
		BangumiIDs: []string{"681", "999"},
	})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request, _ = http.NewRequest(
		http.MethodPost,
		"/discovery/mikan/bangumis/release-groups/batch",
		bytes.NewReader(body),
	)
	c.Request.Header.Set("Content-Type", "application/json")

	router.BatchDiscoveryReleaseGroups(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []string{"681", "999"}, d.batchReq.BangumiIDs)
	assert.Contains(t, w.Body.String(), `"mikanBangumiID":"681"`)
	assert.Contains(t, w.Body.String(), `"mikanSubgroupID":"370"`)
}

func (f *fakeDiscovery) GetBangumiPreview(_ context.Context, id string) (discovery.BangumiDetail, error) {
	return discovery.BangumiDetail{Name: f.rssLink + "-" + id}, nil
}

func (f *fakeDiscovery) GetGroupResources(_ context.Context, id, slug string, take int) (discovery.GroupResources, error) {
	return discovery.GroupResources{NextTake: take, Resources: []discovery.ResourceCandidate{{Title: f.rssLink + "-" + id + "-" + slug}}}, nil
}

func TestCatalogRoutes(t *testing.T) {
	sub := &fakeSubscriber{}
	mikanFake := &fakeDiscovery{
		rssLink: "mikan",
		buildRSS: func(id, group string) (string, error) {
			return "https://mikanani.me/RSS/Bangumi?bangumiId=" + id + "&subgroupid=" + group, nil
		},
	}
	anibtFake := &fakeDiscovery{
		rssLink: "anibt",
		buildRSS: func(id, group string) (string, error) {
			if group == "test&query=abc" {
				return "", errs.NewBadRequest("invalid group")
			}
			return "https://anibt.net/rss/anime.xml?bgmId=" + id + "&groupSlug=" + group, nil
		},
	}
	r := New(Dependency{
		Discovery: mikanFake,
		Catalogs: map[string]discovery.Catalog{
			"mikan": mikanFake,
			"anibt": anibtFake,
		},
		Subscriber: sub,
	})
	engine := gin.New()
	r.RegisterCatalogs(engine.Group("/discovery"))
	engine.GET("/discovery/mikan/bangumis/:id", r.GetDiscoveryBangumi)
	for _, tc := range []struct{ path, want string }{
		{"/mikan/bangumis/35/preview", "mikan-35"},
		{"/anibt/bangumis/35/preview", "anibt-35"},
		{"/anibt/bangumis/35/groups/test-team/resources?take=100", "anibt-35-test-team"},
		{"/mikan/bangumis/35/groups/615/resources?take=65", `"nextTake":65`},
	} {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest("GET", "/discovery"+tc.path, nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), tc.want)
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest("GET", "/discovery/other/bangumis/35/preview", nil))
	require.Equal(t, http.StatusNotFound, w.Code)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest("POST", "/discovery/mikan/rss/parse", bytes.NewBufferString(`{"mikanBangumiID":"35","mikanSubgroupID":"12","tmdbID":18692}`)))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "https://mikanani.me/RSS/Bangumi?bangumiId=35&subgroupid=12", sub.req.RSSLink)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest("POST", "/discovery/anibt/rss/parse", bytes.NewBufferString(`{"bgmID":"35","groupSlug":"test-team","tmdbID":18692}`)))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "https://anibt.net/rss/anime.xml?bgmId=35&groupSlug=test-team", sub.req.RSSLink)
	require.Equal(t, 18692, sub.req.TMDBID)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest("POST", "/discovery/anibt/rss/parse", bytes.NewBufferString(`{"bangumiID":"35","groupID":"test-team","tmdbID":18692}`)))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "https://anibt.net/rss/anime.xml?bgmId=35&groupSlug=test-team", sub.req.RSSLink)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest("POST", "/discovery/anibt/rss/parse", bytes.NewBufferString(`{"bgmID":"35","groupSlug":"test&query=abc"}`)))
	require.Equal(t, http.StatusBadRequest, w.Code)
}
