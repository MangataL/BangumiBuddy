package anibt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	feed "github.com/MangataL/BangumiBuddy/internal/subscriber/rss/anibt"
)

type subscriptions []subscriber.Bangumi

func (s *subscriptions) List(context.Context, subscriber.ListBangumiReq) ([]subscriber.Bangumi, error) {
	return *s, nil
}

type upstream func(*http.Request) (int, string)

func (u upstream) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: u, Timeout: timeout}
}

func (u upstream) RoundTrip(req *http.Request) (*http.Response, error) {
	status, body := u(req)
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

const seasonJSON = `{"ok":true,"data":{"byWeekday":[
	{"weekday":0,"animes":[{"bgmId":35,"title":{"primary":"周日新番"},"hasRelease":true,"episodes":12,"premiereDate":"2026-10-04","premierePrecision":"day"}]},
	{"weekday":null,"animes":[{"bgmId":36,"title":{"chinese":"新剧场版"},"format":"MOVIE","premierePrecision":"month","premiereDate":"2026-10-01"},{"bgmId":37,"title":{"japanese":"未定"}}]}
]}}`

const groupJSON = `{"ok":true,"data":{"bgmId":35,"title":{"primary":"周日新番"},"groups":[
	{"name":"测试组","slug":"test-team","totalReleases":4,"publishedEpisodes":[49,50],"progressEpisodes":[2,1],"lastUpdatedAt":1797652992268,"items":[
		{"title":"周日新番 02","size":5242880,"publishedAt":1797652992268,"magnet":"magnet:?xt=urn:btih:abc"}
	]}
]}}`

const releaseRSS = `<rss xmlns:anibt="https://anibt.net/xmlns/rss/1.0/"><channel>
	<item><guid>rel_new</guid><title>新番 02</title><anibt:groupSlug>test-team</anibt:groupSlug><anibt:groupName>测试组</anibt:groupName>
	<torrent xmlns="https://anibt.moe/xmlns/0.1/"><infohash>0123456789abcdef0123456789abcdef01234567</infohash></torrent></item>
	<item><guid>rel_old</guid><title>新番 01</title><torrent><infohash>0123456789abcdef0123456789abcdef01234568</infohash></torrent></item>
</channel></rss>`

func TestListUsesSeparateIDsAndUpdatesLocalSubscriptions(t *testing.T) {
	var calls atomic.Int32
	subs := subscriptions{{SubscriptionID: "mikan", RSSLink: "https://mikanani.me/RSS/Bangumi?bangumiId=35&subgroupid=12"}}
	s := New(&subs, upstream(func(req *http.Request) (int, string) {
		calls.Add(1)
		if req.URL.String() != "https://anibt.net/api/seasons/anime?season=2026-FALL" {
			return 400, ""
		}
		return 200, seasonJSON
	}))
	req := discovery.ListBangumiReq{Year: 2026, Season: discovery.SeasonFall}
	items, err := s.ListBangumis(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, items, 3)
	require.Equal(t, time.Sunday, items[0].Weekday)
	require.Equal(t, "35", items[0].BgmID)
	require.Empty(t, items[0].MikanBangumiID)
	require.Zero(t, items[0].SubscribedGroupCount)
	require.Equal(t, "2026-10-04", items[0].AirStartDate)
	require.Equal(t, "全 12 集", items[0].EpisodeTotalText)
	require.Equal(t, time.Weekday(7), items[1].Weekday)
	require.Empty(t, items[1].AirStartDate)
	require.True(t, items[1].ReleaseGroupsKnownEmpty)
	require.Equal(t, time.Weekday(8), items[2].Weekday)
	subs = append(subs, subscriber.Bangumi{SubscriptionID: "new", RSSLink: feed.BaseURL + "/rss/anime.xml?groupSlug=test-team&bgmId=35"})
	items, err = s.ListBangumis(t.Context(), req)
	require.NoError(t, err)
	require.Equal(t, 1, items[0].SubscribedGroupCount)
	require.EqualValues(t, 1, calls.Load())
	req.Refresh = true
	_, err = s.ListBangumis(t.Context(), req)
	require.NoError(t, err)
	require.EqualValues(t, 2, calls.Load())
}

func TestUsesBroadcastWeekdayEvenWhenPremiereIsOnAnotherDay(t *testing.T) {
	s := New(&subscriptions{}, upstream(func(req *http.Request) (int, string) {
		return 200, `{"ok":true,"data":{"byWeekday":[
			{"weekday":2,"animes":[{"bgmId":123,"title":{"primary":"周二放送"},"premiereDate":"2026-10-03","premierePrecision":"day","hasRelease":true}]},
			{"weekday":null,"animes":[{"bgmId":456,"title":{"primary":"仅有首播日期"},"premiereDate":"2026-10-04","premierePrecision":"day"}]}
		]}}`
	}))
	items, err := s.ListBangumis(t.Context(), discovery.ListBangumiReq{Year: 2026, Season: discovery.SeasonFall})
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, time.Tuesday, items[0].Weekday)
	require.Equal(t, "2026-10-03", items[0].AirStartDate)
	require.Equal(t, time.Weekday(8), items[1].Weekday)
}

func TestResourcePrefixReusesPreview(t *testing.T) {
	var calls atomic.Int32
	s := New(&subscriptions{{SubscriptionID: "sub", RSSLink: "https://anibt.net/rss/anime.xml?bangumiId=35&subgroupid=test-team", Priority: 8}},
		upstream(func(req *http.Request) (int, string) {
			calls.Add(1)
			switch req.URL.RequestURI() {
			case "/api/anime/groups?bgmId=35":
				return 200, groupJSON
			case "/rss/anime.xml?bgmId=35&groupSlug=test-team":
				return 200, releaseRSS
			}
			return 404, ""
		}))
	detail, err := s.GetBangumiPreview(t.Context(), "35")
	require.NoError(t, err)
	require.Empty(t, detail.Resources)
	require.Len(t, detail.ReleaseGroups, 1)
	group := detail.ReleaseGroups[0]
	require.Equal(t, "test-team", group.GroupSlug)
	require.Equal(t, 4, group.ResourceCount)
	require.Equal(t, 2.0, group.LatestEpisode)
	require.Equal(t, "2026-12-19", group.UpdatedAt)
	require.Equal(t, "sub", group.SubscriptionID)
	require.Equal(t, 8, group.PreviousMaxPriority)
	page, err := s.GetGroupResources(t.Context(), "35", "test-team", 0)
	require.NoError(t, err)
	require.EqualValues(t, 1, calls.Load())
	require.Len(t, page.Resources, 1)
	require.Equal(t, "5.00 MB", page.Resources[0].Size)
	require.Equal(t, 100, page.NextTake)
	more, err := s.GetGroupResources(t.Context(), "35", "test-team", page.NextTake)
	require.NoError(t, err)
	require.Len(t, more.Resources, 2)
	require.Zero(t, more.NextTake)
	require.Equal(t, "AniBT 仅返回最近 2 条可用资源", more.Notice)
	require.Contains(t, more.Resources[0].MagnetLink, "btih:0123456789abcdef0123456789abcdef01234567")
	require.EqualValues(t, 2, calls.Load())
	link, err := s.BuildRSSLink("35", "test-team")
	require.NoError(t, err)
	require.Equal(t, "https://anibt.net/rss/anime.xml?bgmId=35&groupSlug=test-team", link)
	_, err = s.BuildRSSLink("35", "test-team&other=value")
	require.Error(t, err)
	_, err = s.GetGroupResources(t.Context(), "35", "test-team&other=value", 100)
	require.Error(t, err)
	require.EqualValues(t, 2, calls.Load())
}

func TestSearchKeepsPartialResultsAndRetriesOnlyFailedEndpoint(t *testing.T) {
	var titles, resources atomic.Int32
	s := New(&subscriptions{}, upstream(func(req *http.Request) (int, string) {
		switch req.URL.Path {
		case "/api/seasons/anime":
			if titles.Add(1) == 1 {
				return 429, ""
			}
			if req.URL.Query().Get("query") == "新番" {
				return 200, seasonJSON
			}
		case "/rss/magnets.xml":
			resources.Add(1)
			if req.URL.Query().Get("q") == "新番" {
				return 200, releaseRSS
			}
		}
		return 404, ""
	}))
	req := discovery.SearchReq{Query: " 新番 ", PageSize: 1}
	result, err := s.Search(t.Context(), req)
	require.NoError(t, err)
	require.NotEmpty(t, result.Warning)
	require.Equal(t, 2, result.ResourceTotal)
	require.Len(t, result.Resources, 1)
	require.Equal(t, "新番 02", result.Resources[0].Title)
	req.Page = 2
	result, err = s.Search(t.Context(), req)
	require.NoError(t, err)
	require.Empty(t, result.Warning)
	require.Len(t, result.Bangumis, 3)
	require.Equal(t, "新番 01", result.Resources[0].Title)
	require.EqualValues(t, 2, titles.Load())
	require.EqualValues(t, 1, resources.Load())
}
