package mcp

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/meta"
)

func registerLibrary(c *catalog, d Dependencies) {
	registerLibraryDiscovery(c, d.Discovery, d.Parser)
	registerLibrarySubscriptionReads(c, d)
	registerLibrarySubscriptionWrites(c, d)
}

type libraryItems[T any] struct {
	Items []T `json:"items"`
}

func libraryServiceError(err error, message string) error {
	if err == nil {
		return nil
	}
	return errors.New(message)
}

type librarySeasonInput struct {
	Year   int              `json:"year" jsonschema:"年份，例如 2026"`
	Season discovery.Season `json:"season" jsonschema:"季度，取 winter、spring、summer 或 fall"`
}

type libraryMikanSearchInput struct {
	Query    string `json:"query" jsonschema:"番剧名或资源关键词"`
	Page     int    `json:"page,omitempty" jsonschema:"资源页码，从 1 开始"`
	PageSize int    `json:"pageSize,omitempty" jsonschema:"每页资源数，默认 20，最多 100"`
}

type libraryMikanAnimeInput struct {
	ID string `json:"mikanBangumiID" jsonschema:"蜜柑番剧 ID"`
}

type libraryReleaseGroupsInput struct {
	IDs []string `json:"mikanBangumiIDs" jsonschema:"蜜柑番剧 ID 列表，长度为 1 到 30"`
}

type libraryTMDBSearchInput struct {
	Query string `json:"query" jsonschema:"番剧或电影名称"`
	Kind  string `json:"kind,omitempty" jsonschema:"tv 搜索剧集，movie 搜索电影。省略时使用 tv"`
}

type libraryTMDBDetailsInput struct {
	ID   int    `json:"tmdbID" jsonschema:"TMDB ID"`
	Kind string `json:"kind,omitempty" jsonschema:"tv 查询剧集，movie 查询电影。省略时使用 tv"`
}

type libraryMikanResource struct {
	Title                 string                  `json:"title"`
	MikanSubgroupID       string                  `json:"mikanSubgroupID,omitempty"`
	MagnetLink            string                  `json:"magnetLink,omitempty" jsonschema:"仅含 BT 种子哈希的磁力链接"`
	Size                  string                  `json:"size"`
	PublishedAt           *time.Time              `json:"publishedAt,omitempty"`
	ReleaseGroup          string                  `json:"releaseGroup"`
	SuggestedDownloadType downloader.DownloadType `json:"suggestedDownloadType"`
}

type libraryMikanSearch struct {
	Bangumis         []discovery.BangumiCandidate `json:"bangumis"`
	Resources        []libraryMikanResource       `json:"resources"`
	BangumiTotal     int                          `json:"bangumiTotal"`
	ResourceTotal    int                          `json:"resourceTotal"`
	ResourcePage     int                          `json:"resourcePage"`
	ResourcePageSize int                          `json:"resourcePageSize"`
}

type libraryMikanAnime struct {
	MikanBangumiID   string                            `json:"mikanBangumiID"`
	Name             string                            `json:"name"`
	PosterURL        string                            `json:"posterURL"`
	AirStartDate     string                            `json:"airStartDate"`
	EpisodeTotalText string                            `json:"episodeTotalText"`
	Overview         string                            `json:"overview"`
	ReleaseGroups    []discovery.ReleaseGroupCandidate `json:"releaseGroups"`
	Resources        []libraryMikanResource            `json:"resources"`
}

func registerLibraryDiscovery(c *catalog, service discovery.Interface, parser meta.Parser) {
	const scope = mcpoauth.DiscoveryRead
	addTool(c, scope, "list_seasonal_anime", "按年份和季度列出蜜柑番剧及播出日期。", readOnly,
		func(ctx context.Context, in librarySeasonInput) (libraryItems[discovery.BangumiCandidate], error) {
			switch in.Season {
			case discovery.SeasonWinter, discovery.SeasonSpring, discovery.SeasonSummer, discovery.SeasonFall:
			default:
				return libraryItems[discovery.BangumiCandidate]{}, errors.New("季度必须是 winter、spring、summer 或 fall")
			}
			if in.Year <= 0 {
				return libraryItems[discovery.BangumiCandidate]{}, errors.New("年份必须为正整数")
			}
			items, err := service.ListBangumis(ctx, discovery.ListBangumiReq{Year: in.Year, Season: in.Season})
			return libraryItems[discovery.BangumiCandidate]{Items: libraryMikanCandidates(items)}, libraryServiceError(err, "读取蜜柑季度番剧失败")
		})
	addTool(c, scope, "search_mikan", "按关键词搜索蜜柑番剧和资源。分页参数作用于资源列表。", readOnly,
		func(ctx context.Context, in libraryMikanSearchInput) (libraryMikanSearch, error) {
			query := strings.TrimSpace(in.Query)
			if query == "" {
				return libraryMikanSearch{}, errors.New("请输入搜索关键词")
			}
			result, err := service.Search(ctx, discovery.SearchReq{Query: query, Page: in.Page, PageSize: in.PageSize})
			return libraryMikanSearch{
				Bangumis: libraryMikanCandidates(result.Bangumis), Resources: libraryMikanResources(result.Resources),
				BangumiTotal: result.BangumiTotal, ResourceTotal: result.ResourceTotal,
				ResourcePage: result.ResourcePage, ResourcePageSize: result.ResourcePageSize,
			}, libraryServiceError(err, "搜索蜜柑失败")
		})
	addTool(c, scope, "get_mikan_anime", "按蜜柑番剧 ID 查询详情、发布组和资源。", readOnly,
		func(ctx context.Context, in libraryMikanAnimeInput) (libraryMikanAnime, error) {
			id := strings.TrimSpace(in.ID)
			if id == "" {
				return libraryMikanAnime{}, errors.New("请输入蜜柑番剧 ID")
			}
			item, err := service.GetBangumiDetail(ctx, id)
			return libraryMikanAnime{
				MikanBangumiID: item.MikanBangumiID, Name: item.Name, PosterURL: libraryImageURL(item.PosterURL),
				AirStartDate: item.AirStartDate, EpisodeTotalText: item.EpisodeTotalText, Overview: item.Overview,
				ReleaseGroups: item.ReleaseGroups, Resources: libraryMikanResources(item.Resources),
			}, libraryServiceError(err, "读取蜜柑番剧详情失败")
		})
	addTool(c, scope, "list_release_groups", "批量查询蜜柑番剧的发布组和订阅状态。", readOnly,
		func(ctx context.Context, in libraryReleaseGroupsInput) (discovery.BatchReleaseGroupsResp, error) {
			if len(in.IDs) < 1 || len(in.IDs) > 30 {
				return discovery.BatchReleaseGroupsResp{}, errors.New("请提供 1 到 30 个蜜柑番剧 ID")
			}
			for _, id := range in.IDs {
				if strings.TrimSpace(id) == "" {
					return discovery.BatchReleaseGroupsResp{}, errors.New("蜜柑番剧 ID 不能为空")
				}
			}
			result, err := service.BatchReleaseGroups(ctx, discovery.BatchReleaseGroupsReq{BangumiIDs: in.IDs})
			result.Failures = slices.Clone(result.Failures)
			for i := range result.Failures {
				result.Failures[i].Message = "读取发布组失败"
			}
			return result, libraryServiceError(err, "查询蜜柑发布组失败")
		})
	addTool(c, scope, "search_tmdb", "按名称搜索 TMDB 剧集或电影。", readOnly,
		func(ctx context.Context, in libraryTMDBSearchInput) (libraryItems[meta.Meta], error) {
			query := strings.TrimSpace(in.Query)
			if query == "" {
				return libraryItems[meta.Meta]{}, errors.New("请输入搜索关键词")
			}
			var items []meta.Meta
			var err error
			switch in.Kind {
			case "", "tv":
				items, err = parser.SearchTVs(ctx, query)
			case "movie":
				items, err = parser.SearchMovies(ctx, query)
			default:
				return libraryItems[meta.Meta]{}, errors.New("内容类型必须是 tv 或 movie")
			}
			items = append([]meta.Meta{}, items...)
			for i := range items {
				items[i] = libraryTMDBMeta(items[i])
			}
			return libraryItems[meta.Meta]{Items: items}, libraryServiceError(err, "搜索 TMDB 失败")
		})
	addTool(c, scope, "get_tmdb_details", "按 TMDB ID 查询剧集或电影的元数据。", readOnly,
		func(ctx context.Context, in libraryTMDBDetailsInput) (meta.Meta, error) {
			if in.ID <= 0 {
				return meta.Meta{}, errors.New("TMDB ID 必须为正整数")
			}
			var item meta.Meta
			var err error
			switch in.Kind {
			case "", "tv":
				item, err = parser.ParseTV(ctx, in.ID)
			case "movie":
				item, err = parser.ParseMovie(ctx, in.ID)
			default:
				return meta.Meta{}, errors.New("内容类型必须是 tv 或 movie")
			}
			return libraryTMDBMeta(item), libraryServiceError(err, "读取 TMDB 详情失败")
		})
}

func libraryMikanCandidates(items []discovery.BangumiCandidate) []discovery.BangumiCandidate {
	result := append([]discovery.BangumiCandidate{}, items...)
	for i := range result {
		result[i].PosterURL = libraryImageURL(result[i].PosterURL)
	}
	return result
}

func libraryMikanResources(items []discovery.ResourceCandidate) []libraryMikanResource {
	result := make([]libraryMikanResource, 0, len(items))
	for _, item := range items {
		result = append(result, libraryMikanResource{
			Title: item.Title, MikanSubgroupID: item.MikanSubgroupID, MagnetLink: libraryMagnet(item.MagnetLink),
			Size: item.Size, PublishedAt: item.PublishedAt, ReleaseGroup: item.ReleaseGroup,
			SuggestedDownloadType: item.SuggestedDownloadType,
		})
	}
	return result
}

var libraryBTTopic = regexp.MustCompile(`(?i)^urn:btih:([0-9a-f]{40}|[a-z2-7]{32})$`)

func libraryMagnet(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "magnet" {
		return ""
	}
	for _, topic := range u.Query()["xt"] {
		if libraryBTTopic.MatchString(topic) {
			return "magnet:?xt=" + topic
		}
	}
	return ""
}

func libraryImageURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

func libraryTMDBMeta(item meta.Meta) meta.Meta {
	item.PosterURL = libraryImageURL(item.PosterURL)
	item.BackdropURL = libraryImageURL(item.BackdropURL)
	item.Seasons = libraryTMDBSeasons(item.Seasons)
	return item
}

func libraryTMDBSeasons(seasons []meta.Season) []meta.Season {
	result := append([]meta.Season{}, seasons...)
	for i := range result {
		result[i].PosterURL = libraryImageURL(result[i].PosterURL)
	}
	return result
}
