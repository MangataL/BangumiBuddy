package mikan

import (
	"strings"
	"testing"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var defaultTestBaseURL = normalizeBaseURL(discovery.DefaultMikanHost)

func TestScheduleDayOnlyComesFromItsOwnSection(t *testing.T) {
	got, err := parseSeasonDocument(strings.NewReader(`
		<section class="yz-dow" data-dayofweek="0"><li class="yz-card" data-bangumi-id="1"><span class="yz-card__title">周日播出</span></li></section>
		<section class="yz-dow" data-dayofweek="7"><li class="yz-card" data-bangumi-id="2"><span class="yz-card__title">剧场版</span></li></section>
		<section class="yz-dow"><li class="yz-card" data-bangumi-id="3"><span class="yz-card__title">星期一的故事</span></li></section>
		<section class="yz-dow" data-dayofweek="99"><li class="yz-card" data-bangumi-id="4"><span class="yz-card__title">待定</span></li></section>
	`), defaultTestBaseURL)
	require.NoError(t, err)
	require.Len(t, got, 4)
	assert.Equal(t, time.Sunday, got[0].Weekday)
	assert.Equal(t, discovery.WeekdayMovie, got[1].Weekday)
	assert.Equal(t, discovery.WeekdayOther, got[2].Weekday)
	assert.Equal(t, discovery.WeekdayOther, got[3].Weekday)
}

func TestParseSeasonDocumentYuzuCards(t *testing.T) {
	doc := strings.NewReader(`
		<section class="yz-page yz-dow" data-dayofweek="5">
			<ul class="yz-grid">
				<li class="yz-card" data-bangumiid="681" data-bangumi-id="681">
					<div class="yz-card__cover">
						<button class="yz-poster js-expand"><img loading="lazy" src="/images/Bangumi/dora.jpg?width=400&amp;format=webp"></button>
					</div>
					<div class="yz-card__body">
						<a class="yz-card__title" href="/Home/Bangumi/681">哆啦A梦</a>
						<button title="订阅"></button>
					</div>
				</li>
				<li class="yz-card yz-card--none" data-bangumi-id="1235">
					<span class="yz-poster greyout"><img src="/images/Bangumi/shin.jpg"></span>
					<div class="yz-card__title" title="蜡笔小新">蜡笔小新</div>
					<div class="yz-card__date">此番组下暂无作品</div>
				</li>
			</ul>
		</section>`)

	got, err := parseSeasonDocument(doc, "https://mikanime.tv")

	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "681", got[0].MikanBangumiID)
	assert.Equal(t, "哆啦A梦", got[0].Name)
	assert.Equal(t, time.Friday, got[0].Weekday)
	assert.Equal(t, "https://mikanime.tv/images/Bangumi/dora.jpg?width=400&format=webp", got[0].PosterURL)
	assert.False(t, got[0].ReleaseGroupsKnownEmpty)
	assert.Equal(t, "1235", got[1].MikanBangumiID)
	assert.Equal(t, "蜡笔小新", got[1].Name)
	assert.Equal(t, "https://mikanime.tv/images/Bangumi/shin.jpg", got[1].PosterURL)
	assert.True(t, got[1].ReleaseGroupsKnownEmpty)
}

func TestParseDetailDocumentYuzuPoster(t *testing.T) {
	for _, class := range []string{"yz-banner__poster", "yz-mbanner__poster"} {
		t.Run(class, func(t *testing.T) {
			doc := strings.NewReader(`
				<header><img src="/images/mikan-pic.png"></header>
				<h1 class="yz-t-title">哆啦A梦</h1><img class="` + class + `" src="/images/Bangumi/dora.jpg?width=400&amp;format=webp">`)
			page, err := readBangumiPage(doc, defaultTestBaseURL, "681", false)
			require.NoError(t, err)
			assert.Equal(t, "https://mikanani.me/images/Bangumi/dora.jpg?width=400&format=webp", page.detail.PosterURL)
		})
	}
}

func TestMissingPosterDoesNotUseSiteLogo(t *testing.T) {
	doc := strings.NewReader(`<header><img src="/images/mikan-pic.png"></header><h1 class="yz-t-title">番剧</h1>`)
	page, err := readBangumiPage(doc, defaultTestBaseURL, "681", false)
	require.NoError(t, err)
	assert.Empty(t, page.detail.PosterURL)
}

func TestYuzuSearchUsesDesktopRowsOnce(t *testing.T) {
	got, err := parseSearchDocument(strings.NewReader(`
		<li class="yz-card" data-bangumi-id="681"><a href="/Home/Bangumi/681">
			<span class="yz-poster"><img src="/images/dora.jpg"></span>
			<span class="yz-card__title">哆啦A梦</span>
		</a></li>
		<table class="yz-table"><tbody>
			<tr data-magnet="magnet:?xt=urn:btih:empty"><td></td></tr>
			<tr class="js-episode" data-magnet="magnet:?xt=urn:btih:abc">
				<td><a class="yz-table__name" href="/Home/Episode/abc">[字幕组] 剧场版 1GB</a></td>
				<td class="yz-table__size">540.2MB</td>
				<td class="yz-table__time"><time>2026/11/22 15:56</time></td>
				<td><button data-clipboard-text="magnet:?xt=urn:btih:abc"></button></td></tr>
		</tbody></table>
		<ul><li class="yz-mres"><a href="/Home/Episode/abc">[字幕组] 剧场版 1GB</a>
			<a href="magnet:?xt=urn:btih:abc">下载</a></li></ul>`), defaultTestBaseURL)
	require.NoError(t, err)
	require.Len(t, got.Bangumis, 1)
	assert.Equal(t, "681", got.Bangumis[0].MikanBangumiID)
	assert.Equal(t, discovery.WeekdayOther, got.Bangumis[0].Weekday)
	assert.Equal(t, "哆啦A梦", got.Bangumis[0].Name)
	assert.Equal(t, "https://mikanani.me/images/dora.jpg", got.Bangumis[0].PosterURL)
	require.Len(t, got.Resources, 1)
	row := got.Resources[0]
	assert.Equal(t, "[字幕组] 剧场版 1GB", row.Title)
	assert.Equal(t, "字幕组", row.ReleaseGroup)
	assert.Equal(t, downloader.DownloadTypeMovie, row.SuggestedDownloadType)
	assert.Equal(t, "540.2MB", row.Size)
	require.NotNil(t, row.PublishedAt)
	assert.Equal(t, "2026-11-22 15:56", row.PublishedAt.Format("2006-01-02 15:04"))
	assert.Equal(t, "magnet:?xt=urn:btih:abc", row.MagnetLink)
}
