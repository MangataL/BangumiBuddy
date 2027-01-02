package mikan

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
)

type captureHTTPClientProvider struct {
	request *http.Request
}

func (c *captureHTTPClientProvider) HTTPClient(time.Duration) *http.Client {
	return &http.Client{Transport: fakeRoundTripper(func(req *http.Request) (*http.Response, error) {
		c.request = req
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`<html><body></body></html>`)),
			Header:     make(http.Header),
		}, nil
	})}
}

func TestListBangumisUsesMikanSeasonToken(t *testing.T) {
	provider := &captureHTTPClientProvider{}
	service := New(discovery.Config{MikanHost: discovery.DefaultMikanHost}, &staticSubscriptionLister{}, provider)

	_, err := service.ListBangumis(context.Background(), discovery.ListBangumiReq{
		Year:   2026,
		Season: discovery.SeasonSummer,
	})

	require.NoError(t, err)
	require.NotNil(t, provider.request)
	assert.Equal(t, "/Home/BangumiCoverFlowByDayOfWeek", provider.request.URL.Path)
	assert.Equal(t, "2026", provider.request.URL.Query().Get("year"))
	assert.Equal(t, "夏", provider.request.URL.Query().Get("seasonStr"))
}

type routeHTTPClientProvider struct {
	responses map[string]string
	requests  map[string]int
	statuses  map[string]int
}

func (r routeHTTPClientProvider) HTTPClient(time.Duration) *http.Client {
	return &http.Client{Transport: fakeRoundTripper(func(req *http.Request) (*http.Response, error) {
		r.requests[req.URL.Path]++
		body, ok := r.responses[req.URL.RequestURI()]
		if !ok {
			body = r.responses[req.URL.Path]
		}
		status := r.statuses[req.URL.Path]
		if status == 0 {
			status = http.StatusOK
		}
		return &http.Response{
			StatusCode: status,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}
}

func TestListBangumisDoesNotFetchDetails(t *testing.T) {
	requests := map[string]int{}
	service := New(
		discovery.Config{MikanHost: discovery.DefaultMikanHost},
		&staticSubscriptionLister{},
		routeHTTPClientProvider{responses: map[string]string{
			"/Home/BangumiCoverFlowByDayOfWeek": `
				<section class="yz-dow" data-dayofweek="1">
					<li class="yz-card" data-bangumi-id="999">
						<a class="yz-card__title" href="/Home/Bangumi/999">欺诈游戏</a>
					</li>
				</section>`,
		}, requests: requests},
	)

	got, err := service.ListBangumis(context.Background(), discovery.ListBangumiReq{
		Year:   2026,
		Season: discovery.SeasonSummer,
	})

	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, 1, requests["/Home/BangumiCoverFlowByDayOfWeek"])
	assert.Zero(t, requests["/Home/Bangumi/999"])
}

func TestSearchPaginatesBangumisAndResources(t *testing.T) {
	service := New(
		discovery.Config{MikanHost: discovery.DefaultMikanHost},
		&staticSubscriptionLister{},
		routeHTTPClientProvider{
			responses: map[string]string{
				"/Home/Search": `
					<html><body>
						<li class="yz-card" data-bangumi-id="1"><a class="yz-card__title" href="/Home/Bangumi/1">番剧一</a></li>
						<li class="yz-card" data-bangumi-id="2"><a class="yz-card__title" href="/Home/Bangumi/2">番剧二</a></li>
						<li class="yz-card" data-bangumi-id="3"><a class="yz-card__title" href="/Home/Bangumi/3">番剧三</a></li>
						<table class="yz-table">
							<tr data-magnet="magnet:?xt=urn:btih:1"><td><a class="yz-table__name">[组一] 资源一</a></td></tr>
							<tr data-magnet="magnet:?xt=urn:btih:2"><td><a class="yz-table__name">[组二] 资源二</a></td></tr>
							<tr data-magnet="magnet:?xt=urn:btih:3"><td><a class="yz-table__name">[组三] 资源三</a></td></tr>
						</table>
					</body></html>`,
			},
			requests: map[string]int{},
		},
	)
	service.batchSlots = make(chan struct{}, 1)

	got, err := service.Search(context.Background(), discovery.SearchReq{
		Query:    "番剧",
		Page:     2,
		PageSize: 1,
	})

	require.NoError(t, err)
	assert.Equal(t, 3, got.BangumiTotal)
	assert.Equal(t, 3, got.ResourceTotal)
	assert.Equal(t, 2, got.ResourcePage)
	assert.Equal(t, 1, got.ResourcePageSize)
	require.Len(t, got.Bangumis, 3)
	assert.Equal(t, []string{"1", "2", "3"}, []string{
		got.Bangumis[0].MikanBangumiID,
		got.Bangumis[1].MikanBangumiID,
		got.Bangumis[2].MikanBangumiID,
	})
	require.Len(t, got.Resources, 1)
	assert.Equal(t, "[组二] 资源二", got.Resources[0].Title)
}

func TestSearchOnlyUsesCachedDetailsAndSharesPages(t *testing.T) {
	requests := map[string]int{}
	service := New(
		discovery.Config{MikanHost: discovery.DefaultMikanHost},
		&staticSubscriptionLister{},
		routeHTTPClientProvider{
			responses: map[string]string{
				"/Home/Search": `<li class="yz-card" data-bangumi-id="681"><a class="yz-card__title" href="/Home/Bangumi/681">哆啦A梦</a></li>`,
				"/Home/Bangumi/681": `
					<html><body>
						<section class="yz-banner">
							<img class="yz-banner__poster" src="/images/doraemon.jpg">
							<h1 class="yz-t-title">哆啦A梦</h1>
							<div class="yz-banner__meta"><span>2005 年 4 月 15 日开播</span></div>
						</section>
					</body></html>`,
			},
			requests: requests,
		},
	)

	got, err := service.Search(context.Background(), discovery.SearchReq{
		Query: "哆啦A梦",
	})

	require.NoError(t, err)
	require.Len(t, got.Bangumis, 1)
	assert.Empty(t, got.Bangumis[0].AirStartDate)
	assert.Zero(t, requests["/Home/Bangumi/681"])

	_, err = service.GetBangumiPreview(t.Context(), "681")
	require.NoError(t, err)
	got, err = service.Search(t.Context(), discovery.SearchReq{Query: " 哆啦A梦 ", Page: 2})
	require.NoError(t, err)
	assert.Equal(t, 1, requests["/Home/Search"])
	assert.Equal(t, "2005-04-15", got.Bangumis[0].AirStartDate)
	assert.Equal(t, "https://mikanani.me/images/doraemon.jpg", got.Bangumis[0].PosterURL)
	assert.Equal(t, 1, requests["/Home/Bangumi/681"])
}

func TestPaginateHandlesPagesBeyondIntegerMultiplicationRange(t *testing.T) {
	response := discovery.SearchResp{Resources: []discovery.ResourceCandidate{{Title: "1"}}}
	assert.Empty(t, response.Paginated(discovery.SearchReq{Page: int(^uint(0) >> 1), PageSize: 100}).Resources)
}

type staticSubscriptionLister struct {
	items []subscriber.Bangumi
	calls int
	mu    sync.Mutex
}

func (s *staticSubscriptionLister) List(
	context.Context,
	subscriber.ListBangumiReq,
) ([]subscriber.Bangumi, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return s.items, nil
}

func TestBatchReleaseGroupsDeduplicatesCachesAndAppliesSubscriptions(t *testing.T) {
	requests := map[string]int{}
	subscriptions := &staticSubscriptionLister{items: []subscriber.Bangumi{
		{
			SubscriptionID: "subscription-1",
			RSSLink:        "https://mikanani.me/RSS/Bangumi?bangumiId=1&subgroupid=10",
		},
	}}
	service := New(
		discovery.Config{MikanHost: discovery.DefaultMikanHost},
		subscriptions,
		routeHTTPClientProvider{
			responses: map[string]string{
				"/Home/Bangumi/1": detailDocument("番剧一", "10", "字幕组一"),
				"/Home/Bangumi/2": detailDocument("番剧二", "20", "字幕组二"),
			},
			requests: requests,
		},
	)
	service.batchSlots = make(chan struct{}, 1)

	got, err := service.BatchReleaseGroups(context.Background(), discovery.BatchReleaseGroupsReq{
		BangumiIDs: []string{"1", "1", "2"},
	})
	require.NoError(t, err)
	require.Len(t, got.Items, 2)
	require.Empty(t, got.Failures)
	assert.Equal(t, "1", got.Items[0].MikanBangumiID)
	require.Len(t, got.Items[0].ReleaseGroups, 1)
	assert.True(t, got.Items[0].ReleaseGroups[0].Subscribed)
	assert.Equal(t, "subscription-1", got.Items[0].ReleaseGroups[0].SubscriptionID)

	_, err = service.BatchReleaseGroups(context.Background(), discovery.BatchReleaseGroupsReq{
		BangumiIDs: []string{"1", "2"},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, requests["/Home/Bangumi/1"])
	assert.Equal(t, 1, requests["/Home/Bangumi/2"])
	assert.Equal(t, 2, subscriptions.calls)
}

func TestBatchReleaseGroupsReturnsPartialFailures(t *testing.T) {
	service := New(
		discovery.Config{MikanHost: discovery.DefaultMikanHost},
		&staticSubscriptionLister{},
		routeHTTPClientProvider{
			responses: map[string]string{
				"/Home/Bangumi/1": detailDocument("番剧一", "10", "字幕组一"),
			},
			requests: map[string]int{},
			statuses: map[string]int{"/Home/Bangumi/2": http.StatusBadGateway},
		},
	)
	service.batchSlots = make(chan struct{}, 1)

	got, err := service.BatchReleaseGroups(context.Background(), discovery.BatchReleaseGroupsReq{
		BangumiIDs: []string{"1", "2"},
	})

	require.NoError(t, err)
	require.Len(t, got.Items, 1)
	assert.Equal(t, "1", got.Items[0].MikanBangumiID)
	require.Len(t, got.Failures, 1)
	assert.Equal(t, "2", got.Failures[0].MikanBangumiID)
	assert.NotEmpty(t, got.Failures[0].Message)
}

type controlledConcurrencyProvider struct {
	mu       sync.Mutex
	active   int
	max      int
	requests int
	started  chan struct{}
	gate     <-chan struct{}
}

func (p *controlledConcurrencyProvider) HTTPClient(time.Duration) *http.Client {
	return &http.Client{Transport: fakeRoundTripper(func(req *http.Request) (*http.Response, error) {
		p.mu.Lock()
		p.active++
		p.requests++
		if p.active > p.max {
			p.max = p.active
		}
		p.mu.Unlock()
		p.started <- struct{}{}
		<-p.gate
		p.mu.Lock()
		p.active--
		p.mu.Unlock()
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(detailDocument(req.URL.Path, "10", "字幕组"))),
			Header:     make(http.Header),
		}, nil
	})}
}

func TestBatchReleaseGroupsLimitsConcurrency(t *testing.T) {
	gate := make(chan struct{})
	provider := &controlledConcurrencyProvider{
		started: make(chan struct{}, 4),
		gate:    gate,
	}
	service := New(discovery.Config{MikanHost: discovery.DefaultMikanHost}, &staticSubscriptionLister{}, provider)
	service.batchSlots = make(chan struct{}, 2)

	done := make(chan error, 1)
	go func() {
		_, err := service.BatchReleaseGroups(context.Background(), discovery.BatchReleaseGroupsReq{
			BangumiIDs: []string{"1", "2", "3", "4"},
		})
		done <- err
	}()

	for range 2 {
		select {
		case <-provider.started:
		case <-time.After(time.Second):
			t.Fatal("批量请求未按预期并发启动")
		}
	}
	close(gate)
	require.NoError(t, <-done)
	provider.mu.Lock()
	defer provider.mu.Unlock()
	assert.Equal(t, 2, provider.max)
}

func TestGetBangumiDetailDeduplicatesConcurrentRequests(t *testing.T) {
	gate := make(chan struct{})
	provider := &controlledConcurrencyProvider{
		started: make(chan struct{}, 2),
		gate:    gate,
	}
	service := New(discovery.Config{MikanHost: discovery.DefaultMikanHost}, &staticSubscriptionLister{}, provider)

	done := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := service.GetBangumiDetail(context.Background(), "1")
			done <- err
		}()
	}
	select {
	case <-provider.started:
	case <-time.After(time.Second):
		t.Fatal("详情请求未启动")
	}
	time.Sleep(20 * time.Millisecond)
	provider.mu.Lock()
	assert.Equal(t, 1, provider.requests)
	provider.mu.Unlock()
	close(gate)
	require.NoError(t, <-done)
	require.NoError(t, <-done)
}

func TestGetBangumiDetailLoadsAllReleaseGroupResources(t *testing.T) {
	row := func(group, episode int) string {
		return fmt.Sprintf(`<tr data-subtitle-group-id="%d" data-magnet="magnet:?xt=urn:btih:%d-%d">
			<td><a class="yz-table__name">第 %d 集</a></td></tr>`, group, group, episode, episode)
	}
	table := func(rows ...string) string {
		return `<table class="yz-table"><tbody>` + strings.Join(rows, "") + `</tbody></table>`
	}
	const expandPath = "/Home/ExpandEpisodeTable"
	requests := map[string]int{}
	statuses := map[string]int{expandPath: http.StatusBadGateway}
	service := New(discovery.Config{}, &staticSubscriptionLister{}, routeHTTPClientProvider{
		requests: requests,
		statuses: statuses,
		responses: map[string]string{
			"/Home/Bangumi/1": `<h1 class="yz-t-title">番剧</h1>
				<section class="yz-gsec" data-subtitle-group-id="10"><h2 class="yz-gsec__title">甲组</h2>` +
				table(row(10, 3)) +
				`<button class="js-more-episodes" data-take="2">显示更多</button></section>
				<section class="yz-gsec" data-subtitle-group-id="20"><h2 class="yz-gsec__title">乙组</h2>` +
				table(row(20, 1)) + `</section>`,
			expandPath + "?bangumiId=1&subtitleGroupId=10&take=2":  table(row(10, 3), row(10, 2)),
			expandPath + "?bangumiId=1&subtitleGroupId=10&take=52": table(row(10, 3), row(10, 2), row(10, 1)),
		},
	})

	summary, err := service.BatchReleaseGroups(context.Background(), discovery.BatchReleaseGroupsReq{BangumiIDs: []string{"1"}})
	require.NoError(t, err)
	require.Len(t, summary.Items, 1)
	assert.Zero(t, requests[expandPath])

	_, err = service.GetBangumiDetail(context.Background(), "1")
	require.Error(t, err)
	delete(statuses, expandPath)

	detail, err := service.GetBangumiDetail(context.Background(), "1")
	require.NoError(t, err)
	titles := map[string][]string{}
	for _, resource := range detail.Resources {
		titles[resource.MikanSubgroupID] = append(titles[resource.MikanSubgroupID], resource.Title)
	}
	assert.Equal(t, map[string][]string{
		"10": {"第 3 集", "第 2 集", "第 1 集"},
		"20": {"第 1 集"},
	}, titles)

	expandRequests := requests[expandPath]
	cachedDetail, err := service.GetBangumiDetail(context.Background(), "1")
	require.NoError(t, err)
	assert.Equal(t, detail.Resources, cachedDetail.Resources)
	assert.Equal(t, expandRequests, requests[expandPath])
}

func detailDocument(name, subgroupID, subgroupName string) string {
	return `<h1 class="yz-t-title">` + name + `</h1>
		<a class="yz-gnav__item" href="#` + subgroupID + `"><span>` + subgroupName + `</span></a>`
}
