package bangumifile

type BangumiFile struct {
	Season            int
	HasExplicitSeason bool
	Episode           int
	Episodes          []int
	AmbiguousEpisodes bool
	AnimeTitle        string
	ReleaseGroup      string
}
