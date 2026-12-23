package discovery

import (
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
)

type Season string

const (
	SeasonWinter Season = "winter"
	SeasonSpring Season = "spring"
	SeasonSummer Season = "summer"
	SeasonFall   Season = "fall"

	// Values outside the regular week follow Mikan's schedule categories.
	WeekdayMovie time.Weekday = 7
	WeekdayOther time.Weekday = 8
)

type BangumiCandidate struct {
	MikanBangumiID          string       `json:"mikanBangumiID,omitempty"`
	BgmID                   string       `json:"bgmID,omitempty"`
	Name                    string       `json:"name"`
	PosterURL               string       `json:"posterURL"`
	Weekday                 time.Weekday `json:"weekday"`
	AirStartDate            string       `json:"airStartDate"`
	EpisodeTotalText        string       `json:"episodeTotalText,omitempty"`
	SubscribedGroupCount    int          `json:"subscribedGroupCount,omitempty"`
	ReleaseGroupsKnownEmpty bool         `json:"releaseGroupsKnownEmpty,omitempty"`
}

type ListBangumiReq struct {
	Year    int    `form:"year" binding:"required"`
	Season  Season `form:"season" binding:"required"`
	Refresh bool   `form:"refresh"`
}

type SearchReq struct {
	Query    string `form:"q" binding:"required"`
	Page     int    `form:"page"`
	PageSize int    `form:"pageSize"`
	Refresh  bool   `form:"refresh"`
}

type ReleaseGroupCandidate struct {
	MikanSubgroupID     string  `json:"mikanSubgroupID,omitempty"`
	GroupSlug           string  `json:"groupSlug,omitempty"`
	Name                string  `json:"name"`
	UpdatedAt           string  `json:"updatedAt,omitempty"`
	ResourceCount       int     `json:"resourceCount,omitempty"`
	LatestEpisode       float64 `json:"latestEpisode,omitempty"`
	Subscribed          bool    `json:"subscribed"`
	SubscriptionID      string  `json:"subscriptionID,omitempty"`
	PreviousMaxPriority int     `json:"previousMaxPriority"`
}

type ResourceCandidate struct {
	Title                 string                  `json:"title"`
	MikanSubgroupID       string                  `json:"mikanSubgroupID,omitempty"`
	GroupSlug             string                  `json:"groupSlug,omitempty"`
	MagnetLink            string                  `json:"magnetLink"`
	Size                  string                  `json:"size"`
	PublishedAt           *time.Time              `json:"publishedAt"`
	ReleaseGroup          string                  `json:"releaseGroup"`
	SuggestedDownloadType downloader.DownloadType `json:"suggestedDownloadType"`
}

type GroupResources struct {
	Resources []ResourceCandidate `json:"resources"`
	NextTake  int                 `json:"nextTake,omitempty"`
	Notice    string              `json:"notice,omitempty"`
}

type SearchResp struct {
	Bangumis         []BangumiCandidate  `json:"bangumis"`
	Resources        []ResourceCandidate `json:"resources"`
	BangumiTotal     int                 `json:"bangumiTotal"`
	ResourceTotal    int                 `json:"resourceTotal"`
	ResourcePage     int                 `json:"resourcePage"`
	ResourcePageSize int                 `json:"resourcePageSize"`
	Warning          string              `json:"warning,omitempty"`
}

type BatchReleaseGroupsReq struct {
	BangumiIDs []string `json:"bangumiIDs" binding:"required,min=1,max=30,dive,required"`
}

type ReleaseGroupSummary struct {
	MikanBangumiID string                  `json:"mikanBangumiID"`
	ReleaseGroups  []ReleaseGroupCandidate `json:"releaseGroups"`
}

type ReleaseGroupSummaryFailure struct {
	MikanBangumiID string `json:"mikanBangumiID"`
	Message        string `json:"message"`
}

type BatchReleaseGroupsResp struct {
	Items    []ReleaseGroupSummary        `json:"items"`
	Failures []ReleaseGroupSummaryFailure `json:"failures"`
}

type BangumiDetail struct {
	MikanBangumiID   string                  `json:"mikanBangumiID,omitempty"`
	BgmID            string                  `json:"bgmID,omitempty"`
	Name             string                  `json:"name"`
	PosterURL        string                  `json:"posterURL"`
	AirStartDate     string                  `json:"airStartDate"`
	EpisodeTotalText string                  `json:"episodeTotalText"`
	Overview         string                  `json:"overview"`
	ReleaseGroups    []ReleaseGroupCandidate `json:"releaseGroups"`
	Resources        []ResourceCandidate     `json:"resources"`
}

type CandidateRSSReq struct {
	MikanBangumiID  string `json:"mikanBangumiID" binding:"required"`
	MikanSubgroupID string `json:"mikanSubgroupID" binding:"required"`
	TMDBID          int    `json:"tmdbID"`
}

func SuggestDownloadType(title string) downloader.DownloadType {
	switch {
	case strings.Contains(title, "剧场版"), strings.Contains(title, "劇場版"), strings.Contains(title, "电影"), strings.Contains(strings.ToLower(title), "movie"):
		return downloader.DownloadTypeMovie
	default:
		return downloader.DownloadTypeTV
	}
}
