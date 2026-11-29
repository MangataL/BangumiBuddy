package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/meta"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/web"
)

const (
	libraryTestPrivateURL = "https://feed-user:feed-password@private.example/rss?token=mikan-secret"
	libraryTestHash       = "0123456789abcdef0123456789abcdef01234567"
)

func libraryTestSession(t *testing.T, d Dependencies) (*mcp.ClientSession, *catalog) {
	t.Helper()
	ctx := t.Context()
	c := &catalog{server: mcp.NewServer(&mcp.Implementation{Name: "library-test"}, nil), scopes: make(map[string]string)}
	registerLibrary(c, d)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server, err := c.server.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Close() })
	client, err := mcp.NewClient(&mcp.Implementation{Name: "library-test-client"}, nil).Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client, c
}

func libraryTestCall(t *testing.T, session *mcp.ClientSession, name string, args map[string]any, wantError bool) string {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.Equal(t, wantError, result.IsError, "%s: %v", name, result.Content)
	wire, err := json.Marshal(result)
	require.NoError(t, err)
	for _, secret := range []string{"mikan-secret", "feed-user", "feed-password", "tracker-secret"} {
		require.NotContains(t, string(wire), secret, name)
	}
	if wantError {
		return string(wire)
	}
	data, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.NotEqual(t, "null", string(data))
	return string(data)
}

func TestLibraryToolCatalog(t *testing.T) {
	session, c := libraryTestSession(t, Dependencies{})
	want := map[string]string{
		"list_seasonal_anime": mcpoauth.DiscoveryRead, "search_mikan": mcpoauth.DiscoveryRead,
		"get_mikan_anime": mcpoauth.DiscoveryRead, "list_release_groups": mcpoauth.DiscoveryRead,
		"search_tmdb": mcpoauth.DiscoveryRead, "get_tmdb_details": mcpoauth.DiscoveryRead,
		"list_subscription_groups": mcpoauth.SubscriptionDetails, "get_subscription": mcpoauth.SubscriptionDetails,
		"parse_subscription_rss": mcpoauth.SubscriptionDetails, "preview_rss_matches": mcpoauth.SubscriptionDetails,
		"list_rss_matches": mcpoauth.SubscriptionDetails, "list_subscription_episodes": mcpoauth.SubscriptionDetails,
		"list_subscription_torrents": mcpoauth.SubscriptionDetails,
		"create_subscription":        mcpoauth.SubscriptionWrite, "update_subscription": mcpoauth.SubscriptionWrite,
		"set_rss_processed": mcpoauth.SubscriptionWrite, "run_subscription_download": mcpoauth.DownloadWrite,
		"delete_subscription": mcpoauth.DeleteFiles,
	}
	require.Equal(t, want, c.scopes)
	list, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, list.Tools, len(want))
	for _, tool := range list.Tools {
		scope := want[tool.Name]
		require.NotEmpty(t, scope)
		require.NotNil(t, tool.InputSchema)
		require.NotNil(t, tool.OutputSchema)
		require.Equal(t, scope == mcpoauth.DiscoveryRead || scope == mcpoauth.SubscriptionDetails, tool.Annotations.ReadOnlyHint)
		require.Equal(t, scope == mcpoauth.DeleteFiles, *tool.Annotations.DestructiveHint)
	}
}

type libraryTestDiscovery struct {
	discovery.Interface
	t *testing.T
}

func (d libraryTestDiscovery) ListBangumis(_ context.Context, req discovery.ListBangumiReq) ([]discovery.BangumiCandidate, error) {
	assert.Equal(d.t, discovery.ListBangumiReq{Year: 2026, Season: discovery.SeasonFall}, req)
	return []discovery.BangumiCandidate{{Name: "番剧", MikanBangumiID: "1", PosterURL: "https://public.example/poster.jpg?token=mikan-secret"}}, nil
}

func (d libraryTestDiscovery) Search(_ context.Context, req discovery.SearchReq) (discovery.SearchResp, error) {
	assert.Equal(d.t, discovery.SearchReq{Query: "番剧", Page: 2, PageSize: 3}, req)
	return discovery.SearchResp{
		Resources:    []discovery.ResourceCandidate{libraryTestResource()},
		ResourcePage: 2, ResourcePageSize: 3, ResourceTotal: 4,
	}, nil
}

func (d libraryTestDiscovery) GetBangumiDetail(_ context.Context, id string) (discovery.BangumiDetail, error) {
	assert.Equal(d.t, "1", id)
	return discovery.BangumiDetail{MikanBangumiID: "1", Resources: []discovery.ResourceCandidate{libraryTestResource()}}, nil
}

func (d libraryTestDiscovery) BatchReleaseGroups(_ context.Context, req discovery.BatchReleaseGroupsReq) (discovery.BatchReleaseGroupsResp, error) {
	assert.Equal(d.t, []string{"1", "2"}, req.BangumiIDs)
	return discovery.BatchReleaseGroupsResp{
		Items:    []discovery.ReleaseGroupSummary{{MikanBangumiID: "1", ReleaseGroups: []discovery.ReleaseGroupCandidate{{Name: "组"}}}},
		Failures: []discovery.ReleaseGroupSummaryFailure{{MikanBangumiID: "2", Message: "读取失败: " + libraryTestPrivateURL}},
	}, nil
}

func (d libraryTestDiscovery) BuildCandidateRSS(req discovery.CandidateRSSReq) (string, error) {
	assert.Equal(d.t, discovery.CandidateRSSReq{MikanBangumiID: "1", MikanSubgroupID: "2"}, req)
	return libraryTestPrivateURL, nil
}

func libraryTestResource() discovery.ResourceCandidate {
	return discovery.ResourceCandidate{Title: "番剧 - 01", MagnetLink: "magnet:?xt=urn:btih:" + libraryTestHash + "&tr=https%3A%2F%2Ftracker.example%2Ftracker-secret"}
}

func TestLibraryDiscoveryCalls(t *testing.T) {
	parser := meta.NewMockParser(gomock.NewController(t))
	session, _ := libraryTestSession(t, Dependencies{Parser: parser, Discovery: libraryTestDiscovery{t: t}})

	season := libraryTestCall(t, session, "list_seasonal_anime", map[string]any{"year": 2026, "season": "fall"}, false)
	require.Contains(t, season, "https://public.example/poster.jpg")
	libraryTestCall(t, session, "list_seasonal_anime", map[string]any{"year": 2026}, true)
	search := libraryTestCall(t, session, "search_mikan", map[string]any{"query": "番剧", "page": 2, "pageSize": 3}, false)
	require.Contains(t, search, "magnet:?xt=urn:btih:"+libraryTestHash)
	require.Contains(t, search, `"resourceTotal":4`)
	anime := libraryTestCall(t, session, "get_mikan_anime", map[string]any{"mikanBangumiID": "1"}, false)
	require.Contains(t, anime, "番剧 - 01")
	groups := libraryTestCall(t, session, "list_release_groups", map[string]any{"mikanBangumiIDs": []string{"1", "2"}}, false)
	require.Contains(t, groups, `"message":"读取发布组失败"`)

	parser.EXPECT().SearchMovies(gomock.Any(), "电影").Return([]meta.Meta{{TMDBID: 3, ChineseName: "电影"}}, nil)
	movies := libraryTestCall(t, session, "search_tmdb", map[string]any{"query": "电影", "type": "movie"}, false)
	require.Contains(t, movies, `"tmdbID":3`)
	parser.EXPECT().ParseTV(gomock.Any(), 4).Return(meta.Meta{TMDBID: 4, Seasons: []meta.Season{{Number: 1}}}, nil)
	tv := libraryTestCall(t, session, "get_tmdb_details", map[string]any{"tmdbID": 4}, false)
	require.Contains(t, tv, `"number":1`)
	parser.EXPECT().ParseMovie(gomock.Any(), 3).Return(meta.Meta{}, errors.New(libraryTestPrivateURL))
	libraryTestCall(t, session, "get_tmdb_details", map[string]any{"tmdbID": 3, "type": "movie"}, true)
}

type libraryTestWeb struct {
	web.Interface
	t *testing.T
}

func (w libraryTestWeb) ParseDiscoveryCandidateRSS(_ context.Context, req discovery.CandidateRSSReq) (subscriber.ParseRSSRsp, error) {
	assert.Equal(w.t, discovery.CandidateRSSReq{MikanBangumiID: "1", MikanSubgroupID: "2", TMDBID: 3}, req)
	return subscriber.ParseRSSRsp{Name: "番剧", Season: 1, RSSLink: libraryTestPrivateURL}, nil
}

func (w libraryTestWeb) ListBangumis(_ context.Context, req subscriber.ListBangumiReq) ([]web.BangumiBase, error) {
	active := false
	assert.Equal(w.t, subscriber.ListBangumiReq{FuzzName: "番剧", Active: &active}, req)
	return []web.BangumiBase{{BangumiName: "番剧", ReleaseGroups: []web.ReleaseGroupSubsription{{SubscriptionID: "s1"}}}}, nil
}

func (w libraryTestWeb) GetBangumiEpisodes(_ context.Context, id string) (web.BangumiEpisodesResp, error) {
	assert.Equal(w.t, "s1", id)
	return web.BangumiEpisodesResp{Episodes: []web.BangumiEpisode{{Episode: 2, Files: []web.EpisodeFile{
		{RSSGUID: libraryTestPrivateURL, TorrentHash: libraryTestHash, CreatedAt: time.Now()},
	}}}}, nil
}

func (w libraryTestWeb) GetBangumiTorrents(_ context.Context, id string) ([]web.Torrent, error) {
	assert.Equal(w.t, "s1", id)
	return []web.Torrent{{Hash: libraryTestHash, RSSGUID: libraryTestPrivateURL, StatusDetail: "tracker-secret", Progress: 0.5}}, nil
}

func (w libraryTestWeb) DeleteSubscription(_ context.Context, id string, deleteFiles bool) error {
	switch id {
	case "s1":
		assert.False(w.t, deleteFiles)
	case "s2":
		assert.True(w.t, deleteFiles)
	default:
		w.t.Errorf("收到意外订阅 ID %q", id)
	}
	return nil
}

func TestLibrarySubscriptionCalls(t *testing.T) {
	subscriberService := subscriber.NewMockInterface(gomock.NewController(t))
	session, _ := libraryTestSession(t, Dependencies{
		Discovery: libraryTestDiscovery{t: t}, Subscriber: subscriberService, Web: libraryTestWeb{t: t},
	})
	id := map[string]any{"subscriptionID": "s1"}
	candidate := map[string]any{"mikanBangumiID": "1", "mikanSubgroupID": "2"}

	groups := libraryTestCall(t, session, "list_subscription_groups", map[string]any{"name": "番剧", "active": false}, false)
	require.Contains(t, groups, `"subscriptionID":"s1"`)
	subscription := subscriber.Bangumi{SubscriptionID: "s1", Name: "番剧", Season: 1, RSSLink: libraryTestPrivateURL}
	subscriberService.EXPECT().Get(gomock.Any(), "s1").Return(subscription, nil)
	item := libraryTestCall(t, session, "get_subscription", id, false)
	require.Contains(t, item, `"season":1`)
	require.NotContains(t, item, "rssLink")

	parsed := libraryTestCall(t, session, "parse_subscription_rss", map[string]any{"candidate": candidate, "tmdbID": 3}, false)
	require.Contains(t, parsed, `"name":"番剧"`)
	subscriberService.EXPECT().ParseRSS(gomock.Any(), subscriber.ParserRSSReq{RSSLink: libraryTestPrivateURL, TMDBID: 3}).
		Return(subscriber.ParseRSSRsp{Name: "番剧", Season: 1, RSSLink: libraryTestPrivateURL}, nil)
	parsed = libraryTestCall(t, session, "parse_subscription_rss", map[string]any{"rssLink": libraryTestPrivateURL, "tmdbID": 3}, false)
	require.Contains(t, parsed, `"season":1`)
	subscriberService.EXPECT().ParseRSS(gomock.Any(), subscriber.ParserRSSReq{RSSLink: libraryTestPrivateURL}).
		Return(subscriber.ParseRSSRsp{}, errors.New(libraryTestPrivateURL))
	libraryTestCall(t, session, "parse_subscription_rss", map[string]any{"rssLink": libraryTestPrivateURL}, true)
	libraryTestCall(t, session, "parse_subscription_rss", map[string]any{"candidate": candidate, "rssLink": libraryTestPrivateURL}, true)

	matches := []subscriber.RSSMatch{{GUID: "番剧 - 01", Match: true}, {GUID: libraryTestPrivateURL, Match: true, Processed: true}}
	subscriberService.EXPECT().PreviewRSSMatch(gomock.Any(), subscriber.PreviewRSSMatchReq{RSSLink: libraryTestPrivateURL, IncludeRegs: []string{"1080p"}}).
		Return(matches, nil)
	preview := libraryTestCall(t, session, "preview_rss_matches", map[string]any{"rssLink": libraryTestPrivateURL, "includeRegs": []string{"1080p"}}, false)
	require.Contains(t, preview, `"guid":"番剧 - 01"`)
	subscriberService.EXPECT().GetRSSMatch(gomock.Any(), "s1").Return(matches, nil).Times(2)
	rss := libraryTestCall(t, session, "list_rss_matches", id, false)
	var list struct {
		Items []struct {
			ItemID    string
			Processed bool
		}
	}
	require.NoError(t, json.Unmarshal([]byte(rss), &list))
	require.Len(t, list.Items, 2)
	require.True(t, list.Items[1].Processed)
	require.NotEmpty(t, list.Items[1].ItemID)

	episodes := libraryTestCall(t, session, "list_subscription_episodes", id, false)
	require.Contains(t, episodes, `"episode":2`)
	require.Contains(t, episodes, libraryTestHash)
	torrents := libraryTestCall(t, session, "list_subscription_torrents", id, false)
	require.Contains(t, torrents, `"progress":0.5`)

	subscriberService.EXPECT().Subscribe(gomock.Any(), subscriber.SubscribeReq{
		RSSLink: libraryTestPrivateURL, Season: 1, TMDBID: 3, ReleaseGroup: "组", EpisodeTotalNum: 12,
	}).Return(subscription, nil)
	created := libraryTestCall(t, session, "create_subscription", map[string]any{
		"candidate": candidate, "season": 1, "tmdbID": 3, "releaseGroup": "组", "episodeTotalNum": 12,
	}, false)
	require.Contains(t, created, `"subscriptionID":"s1"`)

	libraryTestCall(t, session, "update_subscription", map[string]any{"subscriptionID": "s1", "active": false}, true)
	subscriberService.EXPECT().UpdateSubscription(gomock.Any(), subscriber.UpdateSubscribeReq{
		SubscriptionID: "s1", Active: false, IncludeRegs: []string{}, ExcludeRegs: []string{"720p"}, EpisodeOffset: -2,
		Priority: 4, EpisodeLocation: "定位", EpisodeTotalNum: 12, AirWeekday: time.Friday,
	}).Return(nil)
	libraryTestCall(t, session, "update_subscription", map[string]any{
		"subscriptionID": "s1", "active": false, "includeRegs": []string{}, "excludeRegs": []string{"720p"},
		"episodeOffset": -2, "priority": 4, "episodeLocation": "定位", "episodeTotalNum": 12, "airWeekday": 5,
	}, false)

	subscriberService.EXPECT().MarkRSSRecord(gomock.Any(), subscriber.MarkRSSRecordReq{
		SubscriptionID: "s1", GUIDs: []string{"番剧 - 01", libraryTestPrivateURL}, Processed: false,
	}).Return(nil)
	libraryTestCall(t, session, "set_rss_processed", map[string]any{
		"subscriptionID": "s1", "guids": []string{"番剧 - 01"}, "itemIDs": []string{list.Items[1].ItemID}, "processed": false,
	}, false)

	subscriberService.EXPECT().HandleBangumiSubscription(gomock.Any(), "s1").Return(nil)
	libraryTestCall(t, session, "run_subscription_download", id, false)
	libraryTestCall(t, session, "delete_subscription", id, false)
	libraryTestCall(t, session, "delete_subscription", map[string]any{"subscriptionID": "s2", "deleteFiles": true}, false)
}
