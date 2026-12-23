package anibt

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	feed "github.com/MangataL/BangumiBuddy/internal/subscriber/rss/anibt"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

const rssLimit = 100

type animeGroups struct {
	BgmID  int
	Title  title
	Groups []struct {
		Name, Slug       string
		LastUpdatedAt    int64
		TotalReleases    int
		ProgressEpisodes []float64
		Items            []struct {
			Title, Magnet     string
			PublishedAt, Size int64
		}
	}
}

func (s *Service) groups(ctx context.Context, id string) (animeGroups, error) {
	if !feed.ValidID(id) {
		return animeGroups{}, errs.NewBadRequest("无效的 Bangumi ID")
	}
	return s.previews.Load(ctx, id, false, func(ctx context.Context) (animeGroups, error) {
		data, err := readJSON[animeGroups](ctx, s.network, "/api/anime/groups", url.Values{"bgmId": {id}})
		if err == nil && strconv.Itoa(data.BgmID) != id {
			return animeGroups{}, errs.NewBadRequest("AniBT 未找到对应番剧")
		}
		return data, err
	})
}

func (s *Service) GetBangumiPreview(ctx context.Context, id string) (discovery.BangumiDetail, error) {
	data, err := s.groups(ctx, id)
	if err != nil {
		return discovery.BangumiDetail{}, err
	}
	index, err := discovery.LoadSubscriptions(ctx, s.subscriptions, normalizeRSSKey)
	if err != nil {
		return discovery.BangumiDetail{}, err
	}
	groups := make([]discovery.ReleaseGroupCandidate, 0, len(data.Groups))
	for _, g := range data.Groups {
		if g.Slug == "" || g.Name == "" {
			continue
		}
		group := discovery.ReleaseGroupCandidate{GroupSlug: g.Slug, Name: g.Name, ResourceCount: g.TotalReleases}
		// Multiple encodes of the same episode are counted as separate releases.
		for _, episode := range g.ProgressEpisodes {
			group.LatestEpisode = max(group.LatestEpisode, episode)
		}
		if g.LastUpdatedAt > 0 {
			group.UpdatedAt = time.UnixMilli(g.LastUpdatedAt).In(shanghai).Format(time.DateOnly)
		}
		groups = append(groups, group)
	}
	return discovery.BangumiDetail{
		BgmID: id, Name: data.Title.name(), ReleaseGroups: index.EnrichReleaseGroups(id, groups),
		Resources: []discovery.ResourceCandidate{},
	}, nil
}

var shanghai = time.FixedZone("CST", 8*60*60)

func resource(title, group, slug, magnet string, size int64, published time.Time) discovery.ResourceCandidate {
	item := discovery.ResourceCandidate{
		Title: title, GroupSlug: slug, ReleaseGroup: group, MagnetLink: magnet,
		SuggestedDownloadType: discovery.SuggestDownloadType(title),
	}
	if size > 0 {
		item.Size = utils.FormatFileSize(size)
	}
	if published.Unix() > 0 {
		item.PublishedAt = &published
	}
	return item
}

func (s *Service) BuildRSSLink(id, slug string) (string, error) {
	query, err := feed.CandidateQuery(id, slug)
	if err != nil {
		return "", err
	}
	return feed.BaseURL + feed.AnimePath + "?" + query.Encode(), nil
}

// The directory includes up to 30 releases per group. Only request a longer
// RSS prefix if the user explicitly asks for more.
func (s *Service) GetGroupResources(ctx context.Context, id, slug string, take int) (discovery.GroupResources, error) {
	query, err := feed.CandidateQuery(id, slug)
	if err != nil {
		return discovery.GroupResources{}, err
	}
	if take == rssLimit {
		rows, err := s.feedResources(ctx, feed.AnimePath, query, false)
		if err != nil {
			return discovery.GroupResources{}, err
		}
		page := discovery.GroupResources{Resources: rows}
		if len(rows) > 0 {
			if data, err := s.groups(ctx, id); err == nil {
				for _, g := range data.Groups {
					if g.Slug == slug && g.TotalReleases > len(rows) {
						page.Notice = fmt.Sprintf("AniBT 仅返回最近 %d 条可用资源", len(rows))
						break
					}
				}
			}
		}
		return page, nil
	}
	if take != 0 {
		return discovery.GroupResources{}, errs.NewBadRequest("无效的 AniBT 资源条数")
	}
	data, err := s.groups(ctx, id)
	if err != nil {
		return discovery.GroupResources{}, err
	}
	for _, g := range data.Groups {
		if g.Slug != slug {
			continue
		}
		page := discovery.GroupResources{Resources: make([]discovery.ResourceCandidate, 0, len(g.Items))}
		for _, item := range g.Items {
			if item.Title != "" && strings.HasPrefix(item.Magnet, "magnet:?xt=urn:btih:") {
				page.Resources = append(page.Resources, resource(item.Title, g.Name, g.Slug, item.Magnet, item.Size, time.UnixMilli(item.PublishedAt)))
			}
		}
		if len(page.Resources) < g.TotalReleases {
			page.NextTake = rssLimit
		}
		return page, nil
	}
	return discovery.GroupResources{}, errs.NewBadRequest("该番剧中未找到此字幕组")
}

func (s *Service) feedResources(ctx context.Context, path string, query url.Values, refresh bool) ([]discovery.ResourceCandidate, error) {
	return s.resources.Load(ctx, path+"?"+query.Encode(), refresh, func(ctx context.Context) ([]discovery.ResourceCandidate, error) {
		items, err := feed.Fetch(ctx, s.network, path, query)
		if err != nil {
			return nil, err
		}
		rows := make([]discovery.ResourceCandidate, 0, len(items))
		for _, item := range items {
			magnet := "magnet:?xt=urn:btih:" + item.InfoHash + "&dn=" + url.QueryEscape(item.Title)
			rows = append(rows, resource(item.Title, item.GroupName, item.GroupSlug, magnet, item.Size, item.PublishedAt()))
		}
		return rows, nil
	})
}
