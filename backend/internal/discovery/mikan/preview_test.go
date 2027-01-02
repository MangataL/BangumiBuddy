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

const previewHTML = `<h1 class="yz-t-title">FX战士久留美</h1>
<div class="yz-banner__meta"><span>2026 年 10 月 1 日开播</span><span>共 12 集</span></div>
<div class="yz-banner__desc">简介</div>
<nav>
<a class="yz-gnav__item" href="#615"><span>Kirara Fantasia</span><time title="2026/12/19">12/19</time></a>
<a class="yz-gnav__item" href="#583"><span>ANi</span></a>
</nav>
<section class="yz-gsec" data-subtitle-group-id="615">`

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
	require.Empty(t, detail.ReleaseGroups[1].UpdatedAt)
	require.False(t, detail.ReleaseGroups[0].Subscribed)
	subs.items = []subscriber.Bangumi{{SubscriptionID: "sub", Priority: 5, RSSLink: "https://example.com/RSS/Bangumi?subgroupid=615&bangumiId=4059"}}
	batch, err := service.BatchReleaseGroups(ctx, discovery.BatchReleaseGroupsReq{BangumiIDs: []string{"4059"}})
	require.NoError(t, err)
	require.Equal(t, "sub", batch.Items[0].ReleaseGroups[0].SubscriptionID)
	require.Equal(t, "2026-12-19", batch.Items[0].ReleaseGroups[0].UpdatedAt)
	require.Equal(t, 5, batch.Items[0].ReleaseGroups[0].PreviousMaxPriority)
	require.Equal(t, 1, requests)
}

func TestFullDetailGroupDates(t *testing.T) {
	const body = `<nav>
		<a class="yz-gnav__item" href="#615"><span>Kirara Fantasia</span><time title="2027/01/02">01/02</time></a>
		<a class="yz-gnav__item" href="#583"><span>ANi</span><time title="invalid">2026/12/31</time></a>
		<a class="yz-gnav__item" href="#202"><span>生肉/不明字幕</span><time>01/02</time></a>
	</nav>`
	page, err := readBangumiPage(strings.NewReader(body), defaultTestBaseURL, "4184", false)
	require.NoError(t, err)
	require.Len(t, page.detail.ReleaseGroups, 3)
	require.Equal(t, "2027-01-02", page.detail.ReleaseGroups[0].UpdatedAt)
	require.Equal(t, "2026-12-31", page.detail.ReleaseGroups[1].UpdatedAt)
	require.Empty(t, page.detail.ReleaseGroups[2].UpdatedAt)
}

func TestPreviewFallsBackToFullDocumentWhenNavigationIsInvalid(t *testing.T) {
	body := strings.Replace(previewHTML, `href="#583"`, `href="?"`, 1) +
		`<h2 class="yz-gsec__title">Kirara Fantasia</h2>
		<a class="yz-gsec__rss" href="/RSS/Bangumi?bangumiId=4059&amp;subgroupid=615"></a>
		<table class="yz-table"><tr data-magnet="magnet:?xt=urn:btih:abc">
		<td><a class="yz-table__name">资源</a></td></tr></table></section>
		<section class="yz-gsec" data-subtitle-group-id="213">
			<div class="dropdown yz-gsec__title">
				<button>漫猫字幕组&amp;爱恋字幕组</button>
				<ul class="dropdown-menu"><li><a>爱恋字幕社</a></li><li><a>漫猫字幕组</a></li></ul>
			</div>
		</section>`
	page, err := readBangumiPage(iotest.OneByteReader(strings.NewReader(body)), defaultTestBaseURL, "4059", true)
	require.NoError(t, err)
	require.False(t, page.directoryOnly)
	require.Len(t, page.detail.ReleaseGroups, 2)
	require.Equal(t, "Kirara Fantasia", page.detail.ReleaseGroups[0].Name)
	require.Equal(t, "213", page.detail.ReleaseGroups[1].MikanSubgroupID)
	require.Equal(t, "漫猫字幕组&爱恋字幕组", page.detail.ReleaseGroups[1].Name)
	require.Len(t, page.detail.Resources, 1)
	require.Equal(t, "615", page.detail.Resources[0].MikanSubgroupID)
}

func TestSingleGroupLoadsIncreasingPrefixesAndCachesSeparately(t *testing.T) {
	const path = "/Home/ExpandEpisodeTable"
	requests := map[string]int{}
	provider := routeHTTPClientProvider{requests: requests, responses: map[string]string{
		path + "?bangumiId=4059&subtitleGroupId=615&take=1": `<table class="yz-table"><tbody>
		<tr data-magnet="magnet:?xt=urn:btih:1"><td><a class="yz-table__name">第 1 集</a></td></tr>
		</tbody></table>`,
		path + "?bangumiId=4059&subtitleGroupId=615&take=51": `<table class="yz-table"><tbody>
		<tr data-magnet="magnet:?xt=urn:btih:1"><td><a class="yz-table__name">第 1 集</a></td></tr>
		<tr data-magnet="magnet:?xt=urn:btih:2"><td><a class="yz-table__name">第 2 集</a></td></tr>
		</tbody></table>`,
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
	provider := routeHTTPClientProvider{requests: requests, responses: map[string]string{path: `<li class="yz-card" data-bangumi-id="1"><span class="yz-card__title">番剧</span></li>`}}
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
		body := io.MultiReader(strings.NewReader(`<h1 class="yz-t-title">未完成`), iotest.ErrReader(context.DeadlineExceeded))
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

func TestYuzuPreviewUsesDirectoryBeforeResourceTables(t *testing.T) {
	const prefix = `<h1 class="yz-t-title">哆啦A梦</h1>
		<div class="yz-banner__meta"><span>星期五放送</span>
			<span>2005 年 4 月 15 日开播</span><span>共 放送中 集</span></div>
		<div class="yz-banner__desc">番剧简介</div>
		<nav><a class="yz-gnav__item" href="#124"><span>夜莺工作室</span><time>2026/11/22</time></a>
		<a class="yz-gnav__item" href="#202"><span>生肉/不明字幕</span><time>2019/01/22</time></a></nav>
		<section class="yz-panel yz-gsec" data-subtitle-group-id="124">`
	body := io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(io.ErrUnexpectedEOF))
	page, err := readBangumiPage(body, defaultTestBaseURL, "681", true)
	require.NoError(t, err)
	require.True(t, page.directoryOnly)
	require.Equal(t, "2005-04-15", page.detail.AirStartDate)
	require.Equal(t, "放送中", page.detail.EpisodeTotalText)
	require.Equal(t, "番剧简介", page.detail.Overview)
	require.Equal(t, []discovery.ReleaseGroupCandidate{
		{MikanSubgroupID: "124", Name: "夜莺工作室", UpdatedAt: "2026-11-22"},
		{MikanSubgroupID: "202", Name: "生肉/不明字幕", UpdatedAt: "2019-01-22"},
	}, page.detail.ReleaseGroups)
}

func TestYuzuDetailUsesRSSGroupAndExpandsOnlyDesktopTable(t *testing.T) {
	const row = `<tr data-magnet="magnet:?xt=urn:btih:abc"><td><a class="yz-table__name">[合作组] 02</a></td></tr>`
	const detail = `<h1 class="yz-t-title">测试番</h1>
		<div class="yz-banner__meta"><span>2026 年 10 月 1 日开播</span><span>共 12 集</span></div>
		<section class="yz-gsec" data-subtitle-group-id="124">
			<h2 class="yz-gsec__title"><a href="/Home/PublishGroup/117">夜莺工作室</a></h2>
			<a class="yz-gsec__rss" href="/RSS/Bangumi?bangumiId=681&amp;subgroupid=124">RSS</a>
			<div class="js-episodes"><table class="yz-table"><tbody>` + row + `</tbody></table>
			<button class="js-more-episodes" data-take="65">显示更多</button>
		</section>
		<section class="yz-mpanel"><button class="js-more-episodes" data-take="65">查看更多</button></section>`
	const expanded = `<table class="yz-table"><tbody>` + row + `
		<tr data-magnet="magnet:?xt=urn:btih:def"><td><a class="yz-table__name">[合作组] 01</a></td></tr>
		</tbody></table>`
	requests := map[string]int{}
	service := New(discovery.Config{}, &staticSubscriptionLister{items: []subscriber.Bangumi{
		{SubscriptionID: "sub", RSSLink: "https://mikanani.me/RSS/Bangumi?bangumiId=681&subgroupid=124"},
	}}, routeHTTPClientProvider{requests: requests, responses: map[string]string{
		"/Home/Bangumi/681": detail,
		"/Home/ExpandEpisodeTable?bangumiId=681&subtitleGroupId=124&take=65": expanded,
	}})

	got, err := service.GetBangumiDetail(t.Context(), "681")
	require.NoError(t, err)
	require.Equal(t, "12", got.EpisodeTotalText)
	require.Len(t, got.ReleaseGroups, 1)
	require.Equal(t, "124", got.ReleaseGroups[0].MikanSubgroupID)
	require.Equal(t, "夜莺工作室", got.ReleaseGroups[0].Name)
	require.Equal(t, "sub", got.ReleaseGroups[0].SubscriptionID)
	require.Len(t, got.Resources, 2)
	require.Equal(t, "[合作组] 01", got.Resources[1].Title)
	for _, row := range got.Resources {
		require.Equal(t, "124", row.MikanSubgroupID)
	}
	require.Equal(t, 1, requests["/Home/ExpandEpisodeTable"])
}
