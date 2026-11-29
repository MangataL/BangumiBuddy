package mcp

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/meta"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/web"
)

type librarySubscriptionID struct {
	SubscriptionID string `json:"subscriptionID" jsonschema:"订阅 ID"`
}

func (in librarySubscriptionID) validate() error {
	if strings.TrimSpace(in.SubscriptionID) == "" {
		return errors.New("请输入订阅 ID")
	}
	return nil
}

type librarySubscriptionGroupsInput struct {
	Name   string `json:"name,omitempty" jsonschema:"按番剧名模糊搜索"`
	Active *bool  `json:"active,omitempty" jsonschema:"true 仅列出启用的字幕组订阅，false 仅列出停用的订阅，省略则查看全部"`
}

type librarySubscription struct {
	SubscriptionID  string       `json:"subscriptionID"`
	Name            string       `json:"name"`
	Active          bool         `json:"active"`
	Season          int          `json:"season"`
	Year            string       `json:"year"`
	TMDBID          int          `json:"tmdbID"`
	ReleaseGroup    string       `json:"releaseGroup"`
	IncludeRegs     []string     `json:"includeRegs"`
	ExcludeRegs     []string     `json:"excludeRegs"`
	Priority        int          `json:"priority"`
	EpisodeOffset   int          `json:"episodeOffset"`
	EpisodeLocation string       `json:"episodeLocation"`
	EpisodeTotalNum int          `json:"episodeTotalNum"`
	LastAirEpisode  int          `json:"lastAirEpisode"`
	AirWeekday      time.Weekday `json:"airWeekday"`
	PosterURL       string       `json:"posterURL"`
	BackdropURL     string       `json:"backdropURL"`
	Overview        string       `json:"overview"`
	Genres          string       `json:"genres"`
}

type libraryRSSCandidate struct {
	BangumiID  string `json:"mikanBangumiID" jsonschema:"蜜柑番剧 ID"`
	SubgroupID string `json:"mikanSubgroupID" jsonschema:"蜜柑发布组 ID"`
}

type libraryRSSSource struct {
	RSSLink   *string              `json:"rssLink,omitempty" jsonschema:"RSS 的完整 HTTP 或 HTTPS 地址，与 candidate 二选一"`
	Candidate *libraryRSSCandidate `json:"candidate,omitempty" jsonschema:"蜜柑番剧和发布组，与 rssLink 二选一"`
}

type libraryParseRSSInput struct {
	libraryRSSSource
	TMDBID int `json:"tmdbID,omitempty" jsonschema:"指定 TMDB 剧集 ID。省略时按 RSS 番名搜索"`
}

type libraryParsedRSS struct {
	Name               string        `json:"name"`
	Season             int           `json:"season"`
	Seasons            []meta.Season `json:"seasons"`
	RecommendationDate string        `json:"recommendationDate,omitempty"`
	Year               string        `json:"year"`
	TMDBID             int           `json:"tmdbID"`
	ReleaseGroup       string        `json:"releaseGroup"`
	EpisodeTotalNum    int           `json:"episodeTotalNum"`
	AirWeekday         *time.Weekday `json:"airWeekday"`
	PosterURL          string        `json:"posterURL"`
	BackdropURL        string        `json:"backdropURL"`
}

type libraryPreviewRSSInput struct {
	libraryRSSSource
	IncludeRegs []string `json:"includeRegs,omitempty" jsonschema:"资源标题必须匹配的正则表达式"`
	ExcludeRegs []string `json:"excludeRegs,omitempty" jsonschema:"匹配任意一条就排除资源的正则表达式"`
}

type libraryRSSMatch struct {
	GUID        string    `json:"guid,omitempty"`
	ItemID      string    `json:"itemID,omitempty" jsonschema:"用于标记带链接的 RSS 条目"`
	Match       bool      `json:"match"`
	Processed   bool      `json:"processed"`
	PublishedAt time.Time `json:"publishedAt"`
}

type libraryEpisodeFile struct {
	SubscriptionID  string                   `json:"subscriptionID"`
	ReleaseGroup    string                   `json:"releaseGroup"`
	Priority        int                      `json:"priority"`
	TorrentHash     string                   `json:"torrentHash"`
	TorrentName     string                   `json:"torrentName"`
	Collection      bool                     `json:"collection"`
	FileName        string                   `json:"fileName"`
	LinkName        string                   `json:"linkName,omitempty"`
	TorrentStatus   downloader.TorrentStatus `json:"torrentStatus"`
	EffectiveStatus web.EpisodeFileStatus    `json:"effectiveStatus"`
	CreatedAt       time.Time                `json:"createdAt"`
}

type libraryEpisode struct {
	Episode            int                  `json:"episode"`
	Season             int                  `json:"season"`
	Duplicated         bool                 `json:"duplicated"`
	ActiveReleaseGroup string               `json:"activeReleaseGroup,omitempty"`
	Files              []libraryEpisodeFile `json:"files"`
}

type libraryEpisodes struct {
	BangumiName           string                        `json:"bangumiName"`
	Season                int                           `json:"season"`
	ReleaseGroups         []web.ReleaseGroupSubsription `json:"releaseGroups"`
	DuplicateEpisodeCount int                           `json:"duplicateEpisodeCount"`
	Episodes              []libraryEpisode              `json:"episodes"`
}

type libraryTorrent struct {
	Name               string                     `json:"name"`
	Hash               string                     `json:"hash"`
	Status             downloader.TorrentStatus   `json:"status"`
	DownloadSpeed      int64                      `json:"downloadSpeed"`
	Progress           float64                    `json:"progress"`
	CreatedAt          time.Time                  `json:"createdAt"`
	Collection         bool                       `json:"collection"`
	Season             int                        `json:"season"`
	Episode            int                        `json:"episode"`
	EffectiveStatus    web.TorrentEffectiveStatus `json:"effectiveStatus,omitempty"`
	ActiveReleaseGroup string                     `json:"activeReleaseGroup,omitempty"`
	Duplicated         bool                       `json:"duplicated,omitempty"`
}

func registerLibrarySubscriptionReads(c *catalog, d Dependencies) {
	const scope = mcpoauth.SubscriptionDetails
	addTool(c, scope, "list_subscription_groups", "按番剧和季分组列出订阅，包含各字幕组的订阅 ID、优先级和进度。", readOnly,
		func(ctx context.Context, in librarySubscriptionGroupsInput) (libraryItems[web.BangumiBase], error) {
			items, err := d.Web.ListBangumis(ctx, subscriber.ListBangumiReq{FuzzName: in.Name, Active: in.Active})
			items = append([]web.BangumiBase{}, items...)
			for i := range items {
				items[i].PosterURL = libraryImageURL(items[i].PosterURL)
				items[i].BackdropURL = libraryImageURL(items[i].BackdropURL)
			}
			return libraryItems[web.BangumiBase]{Items: items}, libraryServiceError(err, "读取订阅分组失败")
		})
	addTool(c, scope, "get_subscription", "读取指定订阅的匹配规则、集数、播出日和元数据。", readOnly,
		func(ctx context.Context, in librarySubscriptionID) (librarySubscription, error) {
			if err := in.validate(); err != nil {
				return librarySubscription{}, err
			}
			item, err := d.Subscriber.Get(ctx, in.SubscriptionID)
			return librarySubscriptionView(item), libraryServiceError(err, "读取订阅详情失败")
		})
	addTool(c, scope, "parse_subscription_rss", "解析 RSS 并推荐 TMDB 剧集和季。提供 RSS 地址或蜜柑候选项。此操作只读取来源和元数据。", readOnly,
		func(ctx context.Context, in libraryParseRSSInput) (libraryParsedRSS, error) {
			if err := in.libraryRSSSource.validate(); err != nil {
				return libraryParsedRSS{}, err
			}
			if in.TMDBID < 0 {
				return libraryParsedRSS{}, errors.New("TMDB ID 必须为正整数")
			}
			var item subscriber.ParseRSSRsp
			var err error
			if in.Candidate != nil {
				req := in.Candidate.request()
				req.TMDBID = in.TMDBID
				item, err = d.Web.ParseDiscoveryCandidateRSS(ctx, req)
			} else {
				item, err = d.Subscriber.ParseRSS(ctx, subscriber.ParserRSSReq{RSSLink: strings.TrimSpace(*in.RSSLink), TMDBID: in.TMDBID})
			}
			return libraryParsedRSS{
				Name: item.Name, Season: item.Season, Seasons: libraryTMDBSeasons(item.Seasons),
				RecommendationDate: item.RecommendationDate, Year: item.Year, TMDBID: item.TMDBID,
				ReleaseGroup: item.ReleaseGroup, EpisodeTotalNum: item.EpisodeTotalNum, AirWeekday: item.AirWeekday,
				PosterURL: libraryImageURL(item.PosterURL), BackdropURL: libraryImageURL(item.BackdropURL),
			}, libraryServiceError(err, "解析订阅 RSS 失败")
		})
	addTool(c, scope, "preview_rss_matches", "预览 RSS 当前条目对包含和排除规则的匹配结果。提供 RSS 地址或蜜柑候选项。", readOnly,
		func(ctx context.Context, in libraryPreviewRSSInput) (libraryItems[libraryRSSMatch], error) {
			link, err := in.rssLink(d.Discovery)
			if err != nil {
				return libraryItems[libraryRSSMatch]{}, err
			}
			items, err := d.Subscriber.PreviewRSSMatch(ctx, subscriber.PreviewRSSMatchReq{
				RSSLink: link, IncludeRegs: in.IncludeRegs, ExcludeRegs: in.ExcludeRegs,
			})
			return libraryItems[libraryRSSMatch]{Items: libraryRSSMatches(items)}, libraryServiceError(err, "预览 RSS 匹配失败")
		})
	addTool(c, scope, "list_rss_matches", "列出指定订阅当前 RSS 条目的匹配结果和已处理状态。", readOnly,
		func(ctx context.Context, in librarySubscriptionID) (libraryItems[libraryRSSMatch], error) {
			if err := in.validate(); err != nil {
				return libraryItems[libraryRSSMatch]{}, err
			}
			items, err := d.Subscriber.GetRSSMatch(ctx, in.SubscriptionID)
			return libraryItems[libraryRSSMatch]{Items: libraryRSSMatches(items)}, libraryServiceError(err, "读取 RSS 匹配失败")
		})
	addTool(c, scope, "list_subscription_episodes", "按集列出订阅所在番剧季的本地文件、字幕组和生效状态。", readOnly,
		func(ctx context.Context, in librarySubscriptionID) (libraryEpisodes, error) {
			if err := in.validate(); err != nil {
				return libraryEpisodes{}, err
			}
			items, err := d.Web.GetBangumiEpisodes(ctx, in.SubscriptionID)
			return libraryEpisodeView(items), libraryServiceError(err, "读取订阅单集失败")
		})
	addTool(c, scope, "list_subscription_torrents", "列出指定订阅的种子、下载进度和生效状态。", readOnly,
		func(ctx context.Context, in librarySubscriptionID) (libraryItems[libraryTorrent], error) {
			if err := in.validate(); err != nil {
				return libraryItems[libraryTorrent]{}, err
			}
			items, err := d.Web.GetBangumiTorrents(ctx, in.SubscriptionID)
			result := make([]libraryTorrent, 0, len(items))
			for _, item := range items {
				result = append(result, libraryTorrent{
					Name: item.Name, Hash: item.Hash, Status: item.Status, DownloadSpeed: item.DownloadSpeed,
					Progress: item.Progress, CreatedAt: item.CreatedAt, Collection: item.Collection,
					Season: item.Season, Episode: item.Episode, EffectiveStatus: item.EffectiveStatus,
					ActiveReleaseGroup: item.ActiveReleaseGroup, Duplicated: item.Duplicated,
				})
			}
			return libraryItems[libraryTorrent]{Items: result}, libraryServiceError(err, "读取订阅种子失败")
		})
}

func librarySubscriptionView(item subscriber.Bangumi) librarySubscription {
	return librarySubscription{
		SubscriptionID: item.SubscriptionID, Name: item.Name, Active: item.Active, Season: item.Season,
		Year: item.Year, TMDBID: item.TMDBID, ReleaseGroup: item.ReleaseGroup,
		IncludeRegs: append([]string{}, item.IncludeRegs...), ExcludeRegs: append([]string{}, item.ExcludeRegs...),
		Priority: item.Priority, EpisodeOffset: item.EpisodeOffset, EpisodeLocation: item.EpisodeLocation,
		EpisodeTotalNum: item.EpisodeTotalNum, LastAirEpisode: item.LastAirEpisode, AirWeekday: item.AirWeekday,
		PosterURL: libraryImageURL(item.PosterURL), BackdropURL: libraryImageURL(item.BackdropURL),
		Overview: item.Overview, Genres: item.Genres,
	}
}

var libraryMikanID = regexp.MustCompile(`^[0-9]+$`)

func (in libraryRSSSource) validate() error {
	if (in.RSSLink == nil) == (in.Candidate == nil) {
		return errors.New("请在 rssLink 和 candidate 中选择一项")
	}
	if in.Candidate != nil {
		req := in.Candidate.request()
		if !libraryMikanID.MatchString(req.MikanBangumiID) || !libraryMikanID.MatchString(req.MikanSubgroupID) {
			return errors.New("蜜柑番剧 ID 和发布组 ID 必须是数字字符串")
		}
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(*in.RSSLink))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("RSS 地址必须是有效的 HTTP 或 HTTPS URL")
	}
	return nil
}

func (in libraryRSSCandidate) request() discovery.CandidateRSSReq {
	return discovery.CandidateRSSReq{
		MikanBangumiID: strings.TrimSpace(in.BangumiID), MikanSubgroupID: strings.TrimSpace(in.SubgroupID),
	}
}

func (in libraryRSSSource) rssLink(service discovery.Interface) (string, error) {
	if err := in.validate(); err != nil {
		return "", err
	}
	if in.RSSLink != nil {
		return strings.TrimSpace(*in.RSSLink), nil
	}
	link, err := service.BuildCandidateRSS(in.Candidate.request())
	return link, libraryServiceError(err, "生成蜜柑 RSS 地址失败")
}

func libraryRSSMatches(items []subscriber.RSSMatch) []libraryRSSMatch {
	result := make([]libraryRSSMatch, 0, len(items))
	for _, item := range items {
		out := libraryRSSMatch{GUID: item.GUID, Match: item.Match, Processed: item.Processed, PublishedAt: item.PublishedAt}
		guid := strings.ToLower(strings.TrimSpace(item.GUID))
		if strings.Contains(guid, "://") || strings.HasPrefix(guid, "//") || strings.HasPrefix(guid, "magnet:") {
			out.GUID = ""
			out.ItemID = libraryRSSItemID(item.GUID)
		}
		result = append(result, out)
	}
	return result
}

func libraryRSSItemID(guid string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(guid)))
}

func libraryEpisodeView(item web.BangumiEpisodesResp) libraryEpisodes {
	result := libraryEpisodes{
		BangumiName: item.BangumiName, Season: item.Season, ReleaseGroups: item.ReleaseGroups,
		DuplicateEpisodeCount: item.DuplicateEpisodeCount, Episodes: make([]libraryEpisode, 0, len(item.Episodes)),
	}
	for _, ep := range item.Episodes {
		files := make([]libraryEpisodeFile, 0, len(ep.Files))
		for _, file := range ep.Files {
			files = append(files, libraryEpisodeFile{
				SubscriptionID: file.SubscriptionID, ReleaseGroup: file.ReleaseGroup, Priority: file.Priority,
				TorrentHash: file.TorrentHash, TorrentName: file.TorrentName, Collection: file.Collection,
				FileName: file.FileName, LinkName: file.LinkName, TorrentStatus: file.TorrentStatus,
				EffectiveStatus: file.EffectiveStatus, CreatedAt: file.CreatedAt,
			})
		}
		result.Episodes = append(result.Episodes, libraryEpisode{
			Episode: ep.Episode, Season: ep.Season, Duplicated: ep.Duplicated,
			ActiveReleaseGroup: ep.ActiveReleaseGroup, Files: files,
		})
	}
	return result
}
