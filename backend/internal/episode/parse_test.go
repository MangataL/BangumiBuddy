package episode

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile/anito"
)

func TestExtractSeasonFromDir(t *testing.T) {
	testCases := []struct {
		name          string
		relPath       string
		wantSeason    int
		wantOK        bool
		wantAmbiguous bool
	}{
		{name: "no directory", relPath: "Show - 01.mkv"},
		{name: "unrelated directory", relPath: "Bonus/Show - 01.mkv"},
		{name: "S01 directory", relPath: "S01/Show - 01.mkv", wantSeason: 1, wantOK: true},
		{name: "S02 directory", relPath: "S02/Show - 01.mkv", wantSeason: 2, wantOK: true},
		{name: "S02E01 prefix directory", relPath: "S02E01/Show - 01.mkv", wantSeason: 2, wantOK: true},
		{name: "Season 2 directory", relPath: "Season 2/Show - 01.mkv", wantSeason: 2, wantOK: true},
		{name: "Season_02 directory", relPath: "Season_02/Show - 01.mkv", wantSeason: 2, wantOK: true},
		{name: "Season.02 directory", relPath: "Season.02/Show - 01.mkv", wantSeason: 2, wantOK: true},
		{name: "nested bracketed season", relPath: "Show [S03]/Show - 01.mkv", wantSeason: 3, wantOK: true},
		{name: "Chinese numeral season", relPath: "第二季/Show - 01.mkv", wantSeason: 2, wantOK: true},
		{name: "Chinese digit season", relPath: "第02季/Show - 01.mkv", wantSeason: 2, wantOK: true},
		{name: "ordinal season", relPath: "Frieren 2nd Season/Show - 01.mkv", wantSeason: 2, wantOK: true},
		{name: "ordinal suffix ignored when attached", relPath: "X2nd SeasonX/Show - 01.mkv"},
		{name: "conflicting segments", relPath: "S01/S02/Show - 01.mkv", wantAmbiguous: true},
		{name: "conflicting chinese segments", relPath: "第一季/第二季/Show - 01.mkv", wantAmbiguous: true},
		{name: "conflicting ordinal segments", relPath: "1st Season/2nd Season/Show - 01.mkv", wantAmbiguous: true},
		{name: "conflicting tokens in one segment", relPath: "S01-S02/Show - 01.mkv", wantAmbiguous: true},
		{name: "consistent repeated segments", relPath: "Season 2/S02/Show - 01.mkv", wantSeason: 2, wantOK: true},
		{name: "technical token FPS60 not matched", relPath: "FPS60/Show - 01.mkv"},
		{name: "absolute path matching Season 1", relPath: "/downloads/Show/Season 1/High - 01.mkv", wantSeason: 1, wantOK: true},
		{name: "absolute path nested S02 ancestor", relPath: "/downloads/Show/S02/1080p/High - 01.mkv", wantSeason: 2, wantOK: true},
		{name: "absolute path conflicting Season 1 and S02 ancestors", relPath: "/downloads/Show/Season 1/S02/1080p/High - 01.mkv", wantAmbiguous: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			season, ok, ambiguous := ExtractSeasonFromDir(tc.relPath)
			assert.Equal(t, tc.wantSeason, season)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantAmbiguous, ambiguous)
		})
	}
}

func TestHelpersAndIndexes(t *testing.T) {
	assert.Equal(t, []int{1, 2}, ParsedTorrentFile{Episode: 1, Episodes: []int{1, 2}}.AllEpisodes())
	assert.Equal(t, []int{3}, ParsedTorrentFile{Episode: 3}.AllEpisodes())
	assert.Nil(t, ParsedTorrentFile{}.AllEpisodes())

	assert.Equal(t, "Show/2/5", MakeNewFileID("Show", 2, 5))
	assert.Equal(t, "ANi", ReleaseGroupKey(subscriber.Bangumi{ReleaseGroup: "ANi", SubscriptionID: "sub-1"}))
	assert.Equal(t, "sub-1", ReleaseGroupKey(subscriber.Bangumi{SubscriptionID: "sub-1"}))

	assert.False(t, IsCollection("Show - 01-02.mkv"))
	assert.True(t, IsCollection("[ANi] Show 01-12 [1080P]"))
	assert.False(t, IsCollection("[ANi] Show - 01 [1080P]"))

	byOrigin, byID := BuildTransferIndexes([]transfer.FileTransferred{
		{OriginFile: "/dl/a/../ep1.mkv", NewFileID: "Show/1/1"},
		{OriginFile: "", NewFileID: ""},
	})
	assert.Contains(t, byOrigin, "/dl/ep1.mkv")
	assert.Contains(t, byID, "Show/1/1")
}

func TestParseTorrentMediaFiles(t *testing.T) {
	ctx := context.Background()
	parser := anito.NewParser()
	sub := subscriber.Bangumi{Name: "Frieren", Season: 2}

	t.Run("nil parser returns nil", func(t *testing.T) {
		files, count := ParseTorrentMediaFiles(ctx, nil, sub, downloader.Torrent{})
		assert.Nil(t, files)
		assert.Zero(t, count)
	})

	t.Run("parses media files and merges directory season", func(t *testing.T) {
		files, count := ParseTorrentMediaFiles(ctx, parser, sub, downloader.Torrent{
			Path: "/downloads",
			FileNames: []string{
				"",
				"notes.txt",
				"S02/[ANi] Frieren - 01 [1080P].mkv",
				"S01/S02/[ANi] Frieren - 02 [1080P].mkv",
				"S01/[ANi] Frieren S02E03 [1080P].mkv",
			},
		})
		require.Equal(t, 3, count)
		require.Len(t, files, 3)

		assert.Equal(t, 2, files[0].Season)
		assert.True(t, files[0].HasExplicitSeason)
		assert.Equal(t, []int{1}, files[0].AllEpisodes())
		assert.False(t, files[0].AmbiguousEpisodes)

		assert.True(t, files[1].AmbiguousEpisodes)
		assert.True(t, files[2].AmbiguousEpisodes)
	})

	t.Run("falls back to torrent name for single episode without file list", func(t *testing.T) {
		files, count := ParseTorrentMediaFiles(ctx, parser, sub, downloader.Torrent{
			Path: "/downloads",
			Name: "[ANi] Frieren - 05 [1080P]",
		})
		assert.Zero(t, count)
		require.Len(t, files, 1)
		assert.True(t, files[0].FromTorrentName)
		assert.Equal(t, []int{5}, files[0].AllEpisodes())
	})

	t.Run("skips fallback for collection or empty or unparseable torrent name", func(t *testing.T) {
		files, count := ParseTorrentMediaFiles(ctx, parser, sub, downloader.Torrent{
			Name: "[ANi] Frieren 01-12 [1080P]",
		})
		assert.Nil(t, files)
		assert.Zero(t, count)

		files, count = ParseTorrentMediaFiles(ctx, parser, sub, downloader.Torrent{
			Name: "Frieren Bonus",
		})
		assert.Nil(t, files)
		assert.Zero(t, count)
	})
}
