package rss

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/subscriber"
)

type stubSource struct {
	prefix string
	name   string
}

func (s stubSource) Match(link string) bool {
	return strings.HasPrefix(link, s.prefix)
}

func (s stubSource) Parse(_ context.Context, link string) (subscriber.RSS, error) {
	return subscriber.RSS{BangumiName: s.name + ":" + link}, nil
}

type stubFallback struct{}

func (stubFallback) Parse(_ context.Context, link string) (subscriber.RSS, error) {
	return subscriber.RSS{BangumiName: "fallback:" + link}, nil
}

func TestRouterDispatchesByFirstMatchAndFallsBack(t *testing.T) {
	router := NewRouter(
		stubFallback{},
		stubSource{prefix: "https://anibt.net/", name: "anibt"},
		stubSource{prefix: "https://example.org/", name: "example"},
	)

	got, err := router.Parse(t.Context(), "https://anibt.net/rss/anime.xml?bgmId=1&groupSlug=g")
	require.NoError(t, err)
	require.Equal(t, "anibt:https://anibt.net/rss/anime.xml?bgmId=1&groupSlug=g", got.BangumiName)

	got, err = router.Parse(t.Context(), "https://example.org/feed.xml")
	require.NoError(t, err)
	require.Equal(t, "example:https://example.org/feed.xml", got.BangumiName)

	got, err = router.Parse(t.Context(), "https://mikanani.me/RSS/Bangumi?bangumiId=1&subgroupid=2")
	require.NoError(t, err)
	require.Equal(t, "fallback:https://mikanani.me/RSS/Bangumi?bangumiId=1&subgroupid=2", got.BangumiName)
}

func TestRouterErrorsWithoutMatchOrFallback(t *testing.T) {
	router := NewRouter(nil, stubSource{prefix: "https://anibt.net/", name: "anibt"})
	_, err := router.Parse(t.Context(), "https://unknown.example/rss")
	require.Error(t, err)
}
