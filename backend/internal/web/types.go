package web

import (
	"time"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
)

type BangumiBase struct {
	BangumiName          string                    `json:"bangumiName"`
	Season               int                       `json:"season"`
	PosterURL            string                    `json:"posterURL"`
	BackdropURL          string                    `json:"backdropURL"`
	Overview             string                    `json:"overview"`
	Genres               string                    `json:"genres"`
	AirWeekday           time.Weekday              `json:"airWeekday"`
	ReleaseGroups        []ReleaseGroupSubsription `json:"releaseGroups"`
	HasDuplicateEpisodes bool                      `json:"hasDuplicateEpisodes"`
	CreatedAt            time.Time                 `json:"-"`
}

type ReleaseGroupSubsription struct {
	SubscriptionID  string `json:"subscriptionID"`
	ReleaseGroup    string `json:"releaseGroup"`
	EpisodeTotalNum int    `json:"episodeTotalNum"`
	LastAirEpisode  int    `json:"lastAirEpisode"`
	EpisodeOffset   int    `json:"episodeOffset,omitempty"`
	Priority        int    `json:"priority"`
	Active          bool   `json:"active"`
}

type TorrentEffectiveStatus string

const (
	TorrentEffectiveStatusActive     TorrentEffectiveStatus = "active"
	TorrentEffectiveStatusPartial    TorrentEffectiveStatus = "partial"
	TorrentEffectiveStatusSuperseded TorrentEffectiveStatus = "superseded"
	TorrentEffectiveStatusNone       TorrentEffectiveStatus = "none"
)

type Torrent struct {
	Name          string                   `json:"name"`
	Hash          string                   `json:"hash"`
	Status        downloader.TorrentStatus `json:"status"`
	StatusDetail  string                   `json:"statusDetail"`
	DownloadSpeed int64                    `json:"downloadSpeed"`
	Progress      float64                  `json:"progress"`
	RSSGUID       string                   `json:"rssGUID"`
	CreatedAt     time.Time                `json:"createdAt"`
	Collection    bool                     `json:"collection"`
	EpisodePreview
	EffectiveStatus    TorrentEffectiveStatus `json:"effectiveStatus,omitempty"`
	ActiveReleaseGroup string                 `json:"activeReleaseGroup,omitempty"`
	Duplicated         bool                   `json:"duplicated,omitempty"`
}

type EpisodeFileStatus string

const (
	EpisodeFileStatusActive        EpisodeFileStatus = "active"
	EpisodeFileStatusSuperseded    EpisodeFileStatus = "superseded"
	EpisodeFileStatusUntransferred EpisodeFileStatus = "untransferred"
	EpisodeFileStatusDownloading   EpisodeFileStatus = "downloading"
	EpisodeFileStatusDownloaded    EpisodeFileStatus = "downloaded"
	EpisodeFileStatusError         EpisodeFileStatus = "error"
)

type EpisodeFile struct {
	SubscriptionID  string                   `json:"subscriptionID"`
	ReleaseGroup    string                   `json:"releaseGroup"`
	Priority        int                      `json:"priority"`
	TorrentHash     string                   `json:"torrentHash"`
	TorrentName     string                   `json:"torrentName"`
	RSSGUID         string                   `json:"rssGUID"`
	Collection      bool                     `json:"collection"`
	FileName        string                   `json:"fileName"`
	LinkName        string                   `json:"linkName,omitempty"`
	TorrentStatus   downloader.TorrentStatus `json:"torrentStatus"`
	EffectiveStatus EpisodeFileStatus        `json:"effectiveStatus"`
	CreatedAt       time.Time                `json:"createdAt"`
}

type BangumiEpisode struct {
	Episode            int           `json:"episode"`
	Season             int           `json:"season"`
	Duplicated         bool          `json:"duplicated"`
	ActiveReleaseGroup string        `json:"activeReleaseGroup,omitempty"`
	Files              []EpisodeFile `json:"files"`
}

type BangumiEpisodesResp struct {
	BangumiName           string                    `json:"bangumiName"`
	Season                int                       `json:"season"`
	ReleaseGroups         []ReleaseGroupSubsription `json:"releaseGroups"`
	DuplicateEpisodeCount int                       `json:"duplicateEpisodeCount"`
	Episodes              []BangumiEpisode          `json:"episodes"`
}

type File struct {
	FileName string `json:"fileName"`
	LinkName string `json:"linkName"`
	EpisodePreview
}

type EpisodePreview struct {
	*transfer.SeasonEpisode
	TransferredEpisode *transfer.SeasonEpisode `json:"transferredEpisode,omitempty"`
}

type DeleteTorrentReq struct {
	Hash              string
	DeleteOriginFiles bool
}

type ListRecentUpdatedTorrentsReq struct {
	StartTime time.Time `form:"start_time"`
	EndTime   time.Time `form:"end_time"`
	Page      int       `form:"page"`
	PageSize  int       `form:"page_size"`
}

type ListRecentUpdatedTorrentsResp struct {
	Total    int                    `json:"total"`
	Torrents []RecentUpdatedTorrent `json:"torrents"`
}

type RecentUpdatedTorrent struct {
	Hash               string                   `json:"hash"`
	PosterURL          string                   `json:"posterURL"`
	BangumiName        string                   `json:"bangumiName"`
	ReleaseGroup       string                   `json:"releaseGroup"`
	Season             int                      `json:"season"`
	Episode            *int                     `json:"episode,omitempty"`
	TransferredEpisode *transfer.SeasonEpisode  `json:"transferredEpisode,omitempty"`
	Collection         bool                     `json:"collection"`
	CreatedAt          time.Time                `json:"createdAt"`
	RSSItem            string                   `json:"rssItem"`
	TorrentName        string                   `json:"torrentName"`
	Status             downloader.TorrentStatus `json:"status"`
	StatusDetail       string                   `json:"statusDetail"`
}

type MagnetTask struct {
	CompletedFiles       []string `json:"completedFiles,omitempty"`
	magnet.Task          `json:",inline"`
	DownloadStatus       downloader.TorrentStatus `json:"downloadStatus"`
	DownloadStatusDetail string                   `json:"downloadStatusDetail"`
	DownloadSpeed        int64                    `json:"downloadSpeed"`
	Progress             float64                  `json:"progress"`
	MediaCandidates      []string                 `json:"mediaCandidates,omitempty"`
	TransferableFiles    []string                 `json:"transferableFiles,omitempty"`
}

type ListMagnetTasksReq struct {
	Page     int `form:"page"`
	PageSize int `form:"page_size"`
}

type ListMagnetTasksResp struct {
	Total int          `json:"total"`
	Tasks []MagnetTask `json:"tasks"`
}

type ListDirsResp struct {
	Dirs          []DirInfo  `json:"dirs"`
	Files         []FileInfo `json:"files"`
	FilePathSplit string     `json:"filePathSplit"`
	FileRoots     []string   `json:"fileRoots"`
}

type DirInfo struct {
	Path          string `json:"path"`
	Name          string `json:"name"`
	HasDir        bool   `json:"hasDir"`
	SubtitleCount int    `json:"subtitleCount"`
}

type FileInfo struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}
