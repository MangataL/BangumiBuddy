package anibt

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/network"
	feed "github.com/MangataL/BangumiBuddy/internal/subscriber/rss/anibt"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

type Service struct {
	network       network.HTTPClientProvider
	subscriptions discovery.SubscriptionLister
	seasons       *discovery.Cache[listing]
	searches      *discovery.Cache[listing]
	previews      *discovery.Cache[animeGroups]
	resources     *discovery.Cache[[]discovery.ResourceCandidate]
}

func New(subscriptions discovery.SubscriptionLister, provider network.HTTPClientProvider) *Service {
	return &Service{
		network: provider, subscriptions: subscriptions,
		seasons:   discovery.NewCache[listing](32, 15*time.Minute),
		searches:  discovery.NewCache[listing](32, 3*time.Minute),
		previews:  discovery.NewCache[animeGroups](48, 5*time.Minute),
		resources: discovery.NewCache[[]discovery.ResourceCandidate](64, 3*time.Minute),
	}
}

func normalizeRSSKey(link string) (discovery.RSSKey, bool) {
	id, group, ok := feed.Identifiers(link)
	return discovery.RSSKey{BangumiID: id, SubgroupID: group}, ok
}

func readJSON[T any](ctx context.Context, provider network.HTTPClientProvider, path string, query url.Values) (T, error) {
	return network.ReadPage(ctx, provider, "AniBT", feed.BaseURL, path, query, func(reader io.Reader) (T, error) {
		var resp struct {
			OK   bool `json:"ok"`
			Data *T   `json:"data"`
		}
		var zero T
		if err := json.NewDecoder(reader).Decode(&resp); err != nil {
			return zero, err
		}
		if !resp.OK || resp.Data == nil {
			return zero, errors.New("invalid AniBT response")
		}
		return *resp.Data, nil
	})
}

type title struct{ Primary, Chinese, Japanese string }

func (t title) name() string {
	return cmp.Or(t.Chinese, t.Primary, t.Japanese)
}

type schedule struct {
	ByWeekday []struct {
		Weekday *time.Weekday
		Animes  []struct {
			BgmID                                          int
			Title                                          title
			Cover, Format, PremiereDate, PremierePrecision string
			Episodes                                       int
			HasRelease                                     bool
		}
	}
	Truncated bool
}

type listing struct {
	bangumis  []discovery.BangumiCandidate
	truncated bool
}

func (s *Service) list(ctx context.Context, cache *discovery.Cache[listing], query url.Values, refresh bool) (listing, error) {
	result, err := cache.Load(ctx, query.Encode(), refresh, func(ctx context.Context) (listing, error) {
		data, err := readJSON[schedule](ctx, s.network, "/api/seasons/anime", query)
		if err != nil {
			return listing{}, err
		}
		result := listing{bangumis: []discovery.BangumiCandidate{}, truncated: data.Truncated}
		for _, day := range data.ByWeekday {
			for _, anime := range day.Animes {
				if anime.BgmID <= 0 || anime.Title.name() == "" {
					continue
				}
				item := discovery.BangumiCandidate{
					BgmID: strconv.Itoa(anime.BgmID), Name: anime.Title.name(), PosterURL: anime.Cover,
					ReleaseGroupsKnownEmpty: !anime.HasRelease, Weekday: discovery.WeekdayOther,
				}
				if anime.Format == "MOVIE" {
					item.Weekday = discovery.WeekdayMovie
				} else if day.Weekday != nil && *day.Weekday >= time.Sunday && *day.Weekday <= time.Saturday {
					// A special premiere may air on a different day from the weekly slot.
					item.Weekday = *day.Weekday
				}
				if anime.PremierePrecision == "day" {
					item.AirStartDate = anime.PremiereDate
				}
				if anime.Episodes > 0 {
					item.EpisodeTotalText = fmt.Sprintf("全 %d 集", anime.Episodes)
				}
				result.bangumis = append(result.bangumis, item)
			}
		}
		return result, nil
	})
	if err != nil {
		return listing{}, err
	}
	index, err := discovery.LoadSubscriptions(ctx, s.subscriptions, normalizeRSSKey)
	if err != nil {
		return listing{}, err
	}
	result.bangumis = index.EnrichCandidates(result.bangumis)
	return result, nil
}

func (s *Service) ListBangumis(ctx context.Context, req discovery.ListBangumiReq) ([]discovery.BangumiCandidate, error) {
	switch req.Season {
	case discovery.SeasonWinter, discovery.SeasonSpring, discovery.SeasonSummer, discovery.SeasonFall:
	default:
		return nil, errs.NewBadRequest("无效的季度")
	}
	if req.Year < 1000 || req.Year > 9999 {
		return nil, errs.NewBadRequest("无效的年份")
	}
	season := fmt.Sprintf("%d-%s", req.Year, strings.ToUpper(string(req.Season)))
	result, err := s.list(ctx, s.seasons, url.Values{"season": {season}}, req.Refresh)
	return result.bangumis, err
}

// A title lookup and a release search are independent. Keep the successful
// half useful if the other endpoint fails, without caching a failed response.
func (s *Service) Search(ctx context.Context, req discovery.SearchReq) (discovery.SearchResp, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" || utf8.RuneCountInString(query) > 120 {
		return discovery.SearchResp{}, errs.NewBadRequest("AniBT 搜索关键词须为 1 至 120 个字符")
	}
	var result listing
	var resources []discovery.ResourceCandidate
	var listErr, rssErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		result, listErr = s.list(ctx, s.searches, url.Values{"query": {query}}, req.Refresh)
	})
	if len(query) <= 160 {
		wg.Go(func() {
			resources, rssErr = s.feedResources(ctx, feed.SearchPath, url.Values{"q": {query}}, req.Refresh)
		})
	} else {
		rssErr = errs.NewBadRequest("资源关键词超过 160 字节")
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return discovery.SearchResp{}, err
	}
	if listErr != nil && rssErr != nil {
		return discovery.SearchResp{}, listErr
	}
	resp := discovery.SearchResp{Bangumis: result.bangumis, Resources: resources}
	switch {
	case listErr != nil:
		resp.Bangumis = []discovery.BangumiCandidate{}
		resp.Warning = "番剧查询失败，仅显示资源。请稍后刷新。"
	case len(query) > 160:
		resp.Warning = "资源关键词超过 160 字节，仅显示番剧。"
	case rssErr != nil:
		resp.Warning = "资源查询失败，仅显示番剧。请稍后刷新。"
	case result.truncated:
		resp.Warning = "AniBT 仅返回前 50 部番剧，可缩短结果范围。"
	}
	return resp.Paginated(req), nil
}
