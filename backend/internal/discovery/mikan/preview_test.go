package mikan

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

type transportProvider func(*http.Request) (*http.Response, error)

func (p transportProvider) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: fakeRoundTripper(p), Timeout: timeout}
}

const previewHTML = `<p class="bangumi-title">FX战士久留美</p>
<p>总集数：12</p>
<p>放送开始：10/1/2026</p>
<ul class="leftbar-nav">
<li class="leftbar-item"><a class="subgroup-name subgroup-615" data-anchor="#615">Kirara Fantasia</a><span class="date">12/19/2026</span></li>
<li class="leftbar-item"><a class="subgroup-name subgroup-583" data-anchor="#583">ANi</a></li>
</ul><p class="header2-desc">简介</p>
<div class="subgroup-text" id="615">`

func TestPreviewFinishesBeforeEpisodeBodyAndSharesBatchCache(t *testing.T) {
	requests := 0
	reader, writer := io.Pipe()
	defer writer.Close()
	provider := transportProvider(func(req *http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: 200, Body: reader}, nil
	})
	subs := &staticSubscriptionLister{}
	service := New(discovery.Config{}, subs, provider)
	go func() { _, _ = io.WriteString(writer, previewHTML) }()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	detail, err := service.GetBangumiPreview(ctx, "4059")
	require.NoError(t, err)
	require.Equal(t, "FX战士久留美", detail.Name)
	require.Equal(t, "简介", detail.Overview)
	require.Empty(t, detail.Resources)
	require.Len(t, detail.ReleaseGroups, 2)
	require.Equal(t, "615", detail.ReleaseGroups[0].MikanSubgroupID)
	require.Equal(t, "2026-12-19", detail.ReleaseGroups[0].UpdatedAt)
	require.False(t, detail.ReleaseGroups[0].Subscribed)
	subs.items = []subscriber.Bangumi{{SubscriptionID: "sub", Priority: 5, RSSLink: "https://example.com/RSS/Bangumi?subgroupid=615&bangumiId=4059"}}
	batch, err := service.BatchReleaseGroups(ctx, discovery.BatchReleaseGroupsReq{BangumiIDs: []string{"4059"}})
	require.NoError(t, err)
	require.Equal(t, "sub", batch.Items[0].ReleaseGroups[0].SubscriptionID)
	require.Equal(t, 5, batch.Items[0].ReleaseGroups[0].PreviousMaxPriority)
	require.Equal(t, 1, requests)
}

func TestPreviewFallsBackToFullDocumentWhenNavigationIsInvalid(t *testing.T) {
	body := strings.Replace(previewHTML, `data-anchor="#583"`, `data-anchor="?"`, 1) +
		`<a class="mikan-rss" href="/RSS/Bangumi?bangumiId=4059&subgroupid=615"></a></div>
		<div class="episode-table"><table><tr><td><a href="/Home/Episode/1">资源</a>
		<button data-clipboard-text="magnet:?xt=urn:btih:abc"></button></td></tr></table></div>`
	page, err := readBangumiPage(iotest.OneByteReader(strings.NewReader(body)), defaultTestBaseURL, "4059", true)
	require.NoError(t, err)
	require.False(t, page.directoryOnly)
	require.Len(t, page.detail.ReleaseGroups, 1)
	require.Len(t, page.detail.Resources, 1)
	require.Equal(t, "615", page.detail.Resources[0].MikanSubgroupID)
}

func TestSingleGroupLoadsIncreasingPrefixesAndCachesSeparately(t *testing.T) {
	const path = "/Home/ExpandEpisodeTable"
	requests := map[string]int{}
	provider := routeHTTPClientProvider{requests: requests, responses: map[string]string{
		path + "?bangumiId=4059&subtitleGroupId=615&take=1": `<div class="episode-table"><table><tbody>
		<tr><td><a href="/Home/Episode/1">第 1 集</a><button data-clipboard-text="magnet:?xt=urn:btih:1"></button></td></tr>
		</tbody></table></div>`,
		path + "?bangumiId=4059&subtitleGroupId=615&take=51": `<div class="episode-table"><table><tbody>
		<tr><td><a href="/Home/Episode/1">第 1 集</a><button data-clipboard-text="magnet:?xt=urn:btih:1"></button></td></tr>
		<tr><td><a href="/Home/Episode/2">第 2 集</a><button data-clipboard-text="magnet:?xt=urn:btih:2"></button></td></tr>
		</tbody></table></div>`,
	}}
	service := New(discovery.Config{}, &staticSubscriptionLister{}, provider)
	first, err := service.GetGroupResources(t.Context(), "4059", "615", 1)
	require.NoError(t, err)
	require.Len(t, first.Resources, 1)
	require.Equal(t, 51, first.NextTake)
	require.Equal(t, "615", first.Resources[0].MikanSubgroupID)
	second, err := service.GetGroupResources(t.Context(), "4059", "615", first.NextTake)
	require.NoError(t, err)
	require.Len(t, second.Resources, 2)
	require.Zero(t, second.NextTake)
	_, err = service.GetGroupResources(t.Context(), "4059", "615", 1)
	require.NoError(t, err)
	require.Equal(t, map[string]int{path: 2}, requests)
}

func TestSeasonUsesLocalSubscriptionsEvenOnCacheHit(t *testing.T) {
	requests := map[string]int{}
	const path = "/Home/BangumiCoverFlowByDayOfWeek"
	provider := routeHTTPClientProvider{requests: requests, responses: map[string]string{path: `<a href="/Home/Bangumi/1">番剧</a>`}}
	subs := &staticSubscriptionLister{}
	service := New(discovery.Config{}, subs, provider)
	req := discovery.ListBangumiReq{Year: 2026, Season: discovery.SeasonFall}
	first, err := service.ListBangumis(t.Context(), req)
	require.NoError(t, err)
	subs.items = []subscriber.Bangumi{
		{RSSLink: "https://mikanani.me/RSS/Bangumi?bangumiId=1&subgroupid=1"},
		{RSSLink: "https://anibt.net/rss/anime.xml?bangumiId=1&subgroupid=2"},
	}
	next, err := service.ListBangumis(t.Context(), req)
	require.NoError(t, err)
	require.Zero(t, first[0].SubscribedGroupCount)
	require.Equal(t, 1, next[0].SubscribedGroupCount)
	require.Equal(t, map[string]int{path: 1}, requests)
	req.Refresh = true
	_, err = service.ListBangumis(t.Context(), req)
	require.NoError(t, err)
	require.Equal(t, 2, requests[path])
	require.NoError(t, service.Reload(&discovery.Config{MikanHost: "example.com"}))
	req.Refresh = false
	_, err = service.ListBangumis(t.Context(), req)
	require.NoError(t, err)
	require.Equal(t, 3, requests[path])
}

func TestBodyTimeoutIsReportedAndNeverCached(t *testing.T) {
	requests := 0
	provider := transportProvider(func(req *http.Request) (*http.Response, error) {
		requests++
		body := io.MultiReader(strings.NewReader("<h1>未完成"), iotest.ErrReader(context.DeadlineExceeded))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
	})
	service := New(discovery.Config{}, &staticSubscriptionLister{}, provider)
	for range 2 {
		_, err := service.GetBangumiPreview(t.Context(), "1")
		code, message := errs.ParseError(err)
		require.Equal(t, http.StatusGatewayTimeout, code)
		require.Contains(t, message, "超时")
	}
	require.Equal(t, 2, requests)
}

func TestInteractivePreviewDoesNotWaitForBatch(t *testing.T) {
	started := make(chan struct{})
	provider := transportProvider(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/Home/Bangumi/9" {
			close(started)
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(previewHTML))}, nil
	})
	service := New(discovery.Config{}, &staticSubscriptionLister{}, provider)
	service.batchSlots = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := service.BatchReleaseGroups(ctx, discovery.BatchReleaseGroupsReq{BangumiIDs: []string{"1", "2"}})
		done <- err
	}()
	<-started
	click, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	_, err := service.GetBangumiPreview(click, "9")
	require.NoError(t, err)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
}

func TestLegacyPreviewUsesInlineRowsAndFallsBackToCreditsOnlyWithoutID(t *testing.T) {
	reqs := map[string]int{}
	service := New(discovery.Config{}, &staticSubscriptionLister{}, routeHTTPClientProvider{
		requests: reqs,
		responses: map[string]string{
			"/Home/Bangumi/35": `<h1>测试番</h1>
			<div class="subgroup-text" id="7"><span>月亮组</span></div>
			<table>
			<tr data-subgroupid="7"><td><a>【合作方】01</a><a href="magnet:?xt=urn:btih:1">磁力</a></td></tr>
			<tr data-subgroupid="8"><td><a>[月亮组] 其他组</a><a href="magnet:?xt=urn:btih:2">磁力</a></td></tr>
			<tr><td><a>【月亮组 & 合作方】02</a><a href="magnet:?xt=urn:btih:3">磁力</a></td></tr>
			</table>`,
		},
	})
	detail, err := service.GetBangumiPreview(t.Context(), "35")
	require.NoError(t, err)
	require.Empty(t, detail.Resources)
	rows, err := service.GetGroupResources(t.Context(), "35", "7", 0)
	require.NoError(t, err)
	require.Len(t, rows.Resources, 2)
	require.Contains(t, rows.Resources[0].Title, "01")
	require.Contains(t, rows.Resources[1].Title, "02")
	require.Equal(t, "7", rows.Resources[1].MikanSubgroupID)
	require.Equal(t, map[string]int{"/Home/Bangumi/35": 1}, reqs)
}
