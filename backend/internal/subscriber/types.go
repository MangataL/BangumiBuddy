package subscriber

import (
	"cmp"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/meta"
)

// Bangumi 番剧信息
type Bangumi struct {
	SubscriptionID  string       `json:"subscriptionID"`  // 订阅ID
	Name            string       `json:"name"`            // 番剧名称
	RSSLink         string       `json:"rssLink"`         // 番剧RSS链接
	Active          bool         `json:"active"`          // 订阅状态，true表示订阅中，false表示已停止
	IncludeRegs     []string     `json:"includeRegs"`     // 包含匹配，多个正则表达式，作用于RSS标题
	ExcludeRegs     []string     `json:"excludeRegs"`     // 排除匹配，多个正则表达式，作用于RSS标题
	Priority        int          `json:"priority"`        // 优先级，同一个番剧，优先级高的会覆盖优先级低的
	EpisodeOffset   int          `json:"episodeOffset"`   // 集数偏移
	Season          int          `json:"season"`          // 季数
	Year            string       `json:"year"`            // 年份
	TMDBID          int          `json:"tmdbID"`          // TMDB ID
	ReleaseGroup    string       `json:"releaseGroup"`    // 发布组
	EpisodeLocation string       `json:"episodeLocation"` // 集数位置
	PosterURL       string       `json:"posterURL"`       // 海报URL
	BackdropURL     string       `json:"backdropURL"`     // 背景图URL
	Overview        string       `json:"overview"`        // 简介
	Genres          string       `json:"genres"`          // 类型
	AirWeekday      time.Weekday `json:"airWeekday"`      // 播出时间
	EpisodeTotalNum int          `json:"episodeTotalNum"` // 集数总数
	LastAirEpisode  int          `json:"lastAirEpisode"`  // 最新下载集数
	CreatedAt       time.Time    `json:"-"`               // 创建时间
}

// ParserRSSReq 解析RSS请求
type ParserRSSReq struct {
	RSSLink string `form:"rss_link"`
	TMDBID  int    `form:"tmdb_id"`
}

// ParseRSSRsp 解析RSS返回的番剧信息
type ParseRSSRsp struct {
	Name               string        `json:"name"`
	Season             int           `json:"season"`
	Seasons            []meta.Season `json:"seasons"`
	RecommendationDate string        `json:"recommendationDate,omitempty"`
	Year               string        `json:"year"`
	TMDBID             int           `json:"tmdbID"`
	RSSLink            string        `json:"rssLink"`
	ReleaseGroup       string        `json:"releaseGroup"`
	EpisodeTotalNum    int           `json:"episodeTotalNum"`
	AirWeekday         *time.Weekday `json:"airWeekday"`
	PosterURL          string        `json:"posterURL"`
	BackdropURL        string        `json:"backdropURL"`
}

// RSS RSS信息
type RSS struct {
	BangumiName  string
	ReleaseGroup string
	Season       int
	Items        []RSSItem
}

// RSSItem RSS节点信息
type RSSItem struct {
	Title       string // 标题与 GUID 不同的源用于展示和过滤
	InfoHash    string // 种子文件名不是哈希时由源提供
	GUID        string
	TorrentLink string
	PublishedAt time.Time
}

func (item RSSItem) displayTitle() string {
	return cmp.Or(item.Title, item.GUID)
}

// SubscribeReq 订阅请求
type SubscribeReq struct {
	RSSLink         string       `json:"rssLink" binding:"required"`      // RSS链接
	Season          int          `json:"season" binding:"gt=0"`           // 季数
	IncludeRegs     []string     `json:"includeRegs"`                     // 包含匹配，多个正则表达式，作用于RSS标题
	ExcludeRegs     []string     `json:"excludeRegs"`                     // 排除匹配，多个正则表达式，作用于RSS标题
	EpisodeOffset   int          `json:"episodeOffset"`                   // 集数偏移
	Priority        int          `json:"priority"`                        // 优先级，同一个番剧，优先级高的会覆盖优先级低的
	TMDBID          int          `json:"tmdbID" binding:"required"`       // TMDB ID
	ReleaseGroup    string       `json:"releaseGroup" binding:"required"` // 发布组
	EpisodeLocation string       `json:"episodeLocation"`                 // 集数位置
	EpisodeTotalNum int          `json:"episodeTotalNum" binding:"gt=0"`  // 集数总数
	AirWeekday      time.Weekday `json:"airWeekday"`                      // 播出时间
}

// ListBangumiReq 查询番剧请求
type ListBangumiReq struct {
	Active          *bool    `json:"active" form:"active"`                              // 是否只查询活跃的订阅，nil表示不过滤
	FuzzName        string   `json:"fuzzName" form:"fuzz_name,omitempty"`               // 番剧名称，模糊搜索
	Name            string   `json:"name" form:"name,omitempty"`                        // 番剧名称，精确搜索
	Season          int      `json:"season" form:"season,omitempty"`                    // 季数
	SubscriptionIDs []string `json:"subscriptionIDs" form:"subscription_ids,omitempty"` // 订阅ID
	CardsOnly       bool     `json:"-" form:"-"`                                        // 仅首页卡片所需字段
	SummaryOnly     bool     `json:"-" form:"-"`                                        // 只返回订阅 ID、番名、季、启用状态、字幕组和优先级
	DiscoveryOnly   bool     `json:"-" form:"-"`                                        // 只读取发现页匹配订阅所需的字段
}

// UpdateSubscribeReq 更新订阅请求
type UpdateSubscribeReq struct {
	SubscriptionID  string       `json:"-"`               // 订阅ID
	Active          bool         `json:"active"`          // 订阅状态
	IncludeRegs     []string     `json:"includeRegs"`     // 包含匹配，多个正则表达式，作用于RSS标题
	ExcludeRegs     []string     `json:"excludeRegs"`     // 排除匹配，多个正则表达式，作用于RSS标题
	EpisodeOffset   int          `json:"episodeOffset"`   // 集数偏移
	Priority        int          `json:"priority"`        // 优先级，同一个番剧，优先级高的会覆盖优先级低的
	EpisodeLocation string       `json:"episodeLocation"` // 集数位置
	EpisodeTotalNum int          `json:"episodeTotalNum"` // 集数总数
	AirWeekday      time.Weekday `json:"airWeekday"`      // 播出时间
}

// PreviewRSSMatchReq 预览RSS匹配请求
type PreviewRSSMatchReq struct {
	RSSLink     string   `json:"rssLink"`
	IncludeRegs []string `json:"includeRegs"`
	ExcludeRegs []string `json:"excludeRegs"`
}

// RSSMatch RSS匹配
type RSSMatch struct {
	Title       string    `json:"title,omitempty"`
	GUID        string    `json:"guid"`
	Match       bool      `json:"match"`
	Processed   bool      `json:"processed"`
	PublishedAt time.Time `json:"publishedAt"`
}

// MarkRSSRecordReq 标记RSS记录请求
type MarkRSSRecordReq struct {
	SubscriptionID string   // 订阅ID
	GUIDs          []string // RSS条目GUID
	Processed      bool     // 是否已处理
}

// CalendarItem 订阅日历条目
type CalendarItem struct {
	BangumiName string `json:"bangumiName"`
	PosterURL   string `json:"posterURL"`
	Season      int    `json:"season"`
}
