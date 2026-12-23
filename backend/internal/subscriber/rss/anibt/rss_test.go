package anibt

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type testFeed string

func (f testFeed) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: f, Timeout: timeout}
}

func (f testFeed) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(f)))}, nil
}

const fixture testFeed = `<rss xmlns:anibt="https://anibt.net/xmlns/rss/1.0/"><channel>
	<title>字幕组 · 测试番</title><item>
	<guid isPermaLink="false">rel_a</guid>
	<title>[测试] 测试番 01 [1080p]</title>
	<pubDate>Sat, 19 Dec 2026 12:03:12 +0800</pubDate>
	<anibt:animeTitle>测试番</anibt:animeTitle>
	<anibt:groupName>字幕组</anibt:groupName>
	<torrent xmlns="https://anibt.moe/xmlns/0.1/"><infohash>ABCDEF0123456789ABCDEF0123456789ABCDEF01</infohash></torrent>
	<enclosure url="https://anibt.net/api/torrent/rel_a.torrent" type="application/x-bittorrent"/>
	</item></channel></rss>`

func TestParserSeparatesReleaseIDFromTorrentAndTitle(t *testing.T) {
	p := Parser{Network: fixture}
	link := "https://anibt.net/rss/anime.xml?bgmId=35&groupSlug=test"
	require.True(t, p.Match(link))

	rss, err := p.Parse(t.Context(), link)
	require.NoError(t, err)
	require.Equal(t, "测试番", rss.BangumiName)
	require.Equal(t, "字幕组", rss.ReleaseGroup)
	require.Len(t, rss.Items, 1)
	item := rss.Items[0]
	require.Equal(t, "rel_a", item.GUID)
	require.Equal(t, "[测试] 测试番 01 [1080p]", item.Title)
	require.Equal(t, "abcdef0123456789abcdef0123456789abcdef01", item.InfoHash)
	require.Equal(t, "2026-12-19T12:03:12+08:00", item.PublishedAt.Format(time.RFC3339))
	require.Equal(t, "https://anibt.net/api/torrent/rel_a.torrent", item.TorrentLink)

	for _, other := range []string{
		"https://mikanani.me/RSS/Bangumi?bangumiId=35&subgroupid=5",
		"https://anibt.net.example.org/rss/anime.xml?bgmId=35&groupSlug=test",
		"https://anibt.net@other.org/rss/anime.xml?bgmId=35&groupSlug=test",
	} {
		require.False(t, p.Match(other))
		_, err := p.Parse(t.Context(), other)
		require.Error(t, err)
		_, _, ok := Identifiers(other)
		require.False(t, ok)
	}
}

func TestParserRejectsMalformedRSS(t *testing.T) {
	for _, doc := range []string{
		"<html>rate limited</html>",
		strings.Replace(string(fixture), "ABCDEF", "invalid", 1),
		strings.Replace(string(fixture), "anibt.net/api/torrent/", "example.org/api/torrent/", 1),
	} {
		p := Parser{Network: testFeed(doc)}
		_, err := p.Parse(t.Context(), "https://anibt.net/rss/anime.xml?bgmId=35&groupSlug=test")
		require.Error(t, err)
	}
}
