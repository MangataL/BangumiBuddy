package subscriber

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/meta"
)

func TestSubscriber_OnSubscriptionFileProcessed(t *testing.T) {
	const subscriptionID = "sub-1"
	ctx := context.Background()
	refreshErr := errors.New("tmdb unavailable")

	testCases := []struct {
		name    string
		episode int
		fake    func(t *testing.T) *Subscriber
	}{
		{
			name:    "when episode below total then refreshes tmdb total",
			episode: 5,
			fake: func(t *testing.T) *Subscriber {
				ctrl := gomock.NewController(t)
				t.Cleanup(ctrl.Finish)

				repo := NewMockRepository(ctrl)
				parser := meta.NewMockParser(ctrl)
				bangumi := Bangumi{SubscriptionID: subscriptionID, TMDBID: 95231, Season: 2, EpisodeTotalNum: 12}
				gomock.InOrder(
					repo.EXPECT().Get(ctx, subscriptionID).Return(bangumi, nil),
					repo.EXPECT().UpdateLastAirEpisode(ctx, subscriptionID, 5).Return(nil),
					parser.EXPECT().GetSeasonEpisodeTotalNum(ctx, 95231, 2, gomock.Any()).Return(12, nil),
				)
				return &Subscriber{repo: repo, metaParser: parser, config: Config{AutoStop: true}}
			},
		},
		{
			name:    "when auto stop disabled and tmdb total grows then updates total and keeps active",
			episode: 12,
			fake: func(t *testing.T) *Subscriber {
				ctrl := gomock.NewController(t)
				t.Cleanup(ctrl.Finish)

				repo := NewMockRepository(ctrl)
				parser := meta.NewMockParser(ctrl)
				bangumi := Bangumi{SubscriptionID: subscriptionID, TMDBID: 95231, Season: 2, EpisodeTotalNum: 12}
				gomock.InOrder(
					repo.EXPECT().Get(ctx, subscriptionID).Return(bangumi, nil),
					repo.EXPECT().UpdateLastAirEpisode(ctx, subscriptionID, 12).Return(nil),
					parser.EXPECT().GetSeasonEpisodeTotalNum(ctx, 95231, 2, gomock.Any()).Return(13, nil),
					repo.EXPECT().UpdateEpisodeTotalNum(ctx, subscriptionID, 13).Return(nil),
				)
				return &Subscriber{repo: repo, metaParser: parser, config: Config{AutoStop: false}}
			},
		},
		{
			name:    "when episode is below local total then refreshes tmdb total",
			episode: 10,
			fake: func(t *testing.T) *Subscriber {
				ctrl := gomock.NewController(t)
				t.Cleanup(ctrl.Finish)

				repo := NewMockRepository(ctrl)
				parser := meta.NewMockParser(ctrl)
				bangumi := Bangumi{SubscriptionID: subscriptionID, TMDBID: 95231, Season: 2, EpisodeTotalNum: 12}
				gomock.InOrder(
					repo.EXPECT().Get(ctx, subscriptionID).Return(bangumi, nil),
					repo.EXPECT().UpdateLastAirEpisode(ctx, subscriptionID, 10).Return(nil),
					parser.EXPECT().GetSeasonEpisodeTotalNum(ctx, 95231, 2, gomock.Any()).Return(13, nil),
					repo.EXPECT().UpdateEpisodeTotalNum(ctx, subscriptionID, 13).Return(nil),
				)
				return &Subscriber{repo: repo, metaParser: parser, config: Config{AutoStop: true}}
			},
		},
		{
			name:    "when auto stop enabled and tmdb total grows then keeps active",
			episode: 12,
			fake: func(t *testing.T) *Subscriber {
				ctrl := gomock.NewController(t)
				t.Cleanup(ctrl.Finish)

				repo := NewMockRepository(ctrl)
				parser := meta.NewMockParser(ctrl)
				bangumi := Bangumi{SubscriptionID: subscriptionID, TMDBID: 95231, Season: 2, EpisodeTotalNum: 12}
				gomock.InOrder(
					repo.EXPECT().Get(ctx, subscriptionID).Return(bangumi, nil),
					repo.EXPECT().UpdateLastAirEpisode(ctx, subscriptionID, 12).Return(nil),
					parser.EXPECT().GetSeasonEpisodeTotalNum(ctx, 95231, 2, gomock.Any()).Return(13, nil),
					repo.EXPECT().UpdateEpisodeTotalNum(ctx, subscriptionID, 13).Return(nil),
				)
				return &Subscriber{repo: repo, metaParser: parser, config: Config{AutoStop: true}}
			},
		},
		{
			name:    "when auto stop enabled and refreshed total is reached then stops subscription",
			episode: 12,
			fake: func(t *testing.T) *Subscriber {
				ctrl := gomock.NewController(t)
				t.Cleanup(ctrl.Finish)

				repo := NewMockRepository(ctrl)
				parser := meta.NewMockParser(ctrl)
				bangumi := Bangumi{SubscriptionID: subscriptionID, TMDBID: 95231, Season: 2, EpisodeTotalNum: 12}
				gomock.InOrder(
					repo.EXPECT().Get(ctx, subscriptionID).Return(bangumi, nil),
					repo.EXPECT().UpdateLastAirEpisode(ctx, subscriptionID, 12).Return(nil),
					parser.EXPECT().GetSeasonEpisodeTotalNum(ctx, 95231, 2, gomock.Any()).Return(12, nil),
					repo.EXPECT().StopSubscription(ctx, subscriptionID).Return(nil),
				)
				return &Subscriber{repo: repo, metaParser: parser, config: Config{AutoStop: true}}
			},
		},
		{
			name:    "when refreshed total decreases and is reached then updates total and stops subscription",
			episode: 12,
			fake: func(t *testing.T) *Subscriber {
				ctrl := gomock.NewController(t)
				t.Cleanup(ctrl.Finish)

				repo := NewMockRepository(ctrl)
				parser := meta.NewMockParser(ctrl)
				bangumi := Bangumi{SubscriptionID: subscriptionID, TMDBID: 95231, Season: 2, EpisodeTotalNum: 13}
				gomock.InOrder(
					repo.EXPECT().Get(ctx, subscriptionID).Return(bangumi, nil),
					repo.EXPECT().UpdateLastAirEpisode(ctx, subscriptionID, 12).Return(nil),
					parser.EXPECT().GetSeasonEpisodeTotalNum(ctx, 95231, 2, gomock.Any()).Return(12, nil),
					repo.EXPECT().UpdateEpisodeTotalNum(ctx, subscriptionID, 12).Return(nil),
					repo.EXPECT().StopSubscription(ctx, subscriptionID).Return(nil),
				)
				return &Subscriber{repo: repo, metaParser: parser, config: Config{AutoStop: true}}
			},
		},
		{
			name:    "when refresh fails then stops by local total",
			episode: 12,
			fake: func(t *testing.T) *Subscriber {
				ctrl := gomock.NewController(t)
				t.Cleanup(ctrl.Finish)

				repo := NewMockRepository(ctrl)
				parser := meta.NewMockParser(ctrl)
				bangumi := Bangumi{SubscriptionID: subscriptionID, TMDBID: 95231, Season: 2, EpisodeTotalNum: 12}
				gomock.InOrder(
					repo.EXPECT().Get(ctx, subscriptionID).Return(bangumi, nil),
					repo.EXPECT().UpdateLastAirEpisode(ctx, subscriptionID, 12).Return(nil),
					parser.EXPECT().GetSeasonEpisodeTotalNum(ctx, 95231, 2, gomock.Any()).Return(0, refreshErr),
					repo.EXPECT().StopSubscription(ctx, subscriptionID).Return(nil),
				)
				return &Subscriber{repo: repo, metaParser: parser, config: Config{AutoStop: true}}
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			subscriber := tc.fake(t)

			err := subscriber.OnSubscriptionFileProcessed(ctx, events.SubscriptionFileProcessed{SubscriptionID: subscriptionID, Outcome: events.FileTransferred, Episode: tc.episode})

			assert.NoError(t, err)
		})
	}
}

func TestSubscriber_FilterOnTitleAndDeduplicateOnID(t *testing.T) {
	ctrl := gomock.NewController(t)
	rec := NewMockRSSRecordRepository(ctrl)
	dl := downloader.NewMockInterface(ctrl)
	parser := NewMockRSSParser(ctrl)
	s := &Subscriber{rssRecord: rec, downloader: dl, rssParser: parser, events: &events.Bus{}}
	b := &Bangumi{SubscriptionID: "s", IncludeRegs: []string{"1080p"}}
	item := RSSItem{GUID: "rel_a", Title: "01 1080p", InfoHash: "abcdef0123456789abcdef0123456789abcdef01", TorrentLink: "https://anibt.net/api/torrent/rel_a.torrent"}
	parser.EXPECT().Parse(gomock.Any(), "rss").Return(RSS{Items: []RSSItem{item}}, nil)
	preview, err := s.PreviewRSSMatch(t.Context(), PreviewRSSMatchReq{RSSLink: "rss", IncludeRegs: b.IncludeRegs})
	require.NoError(t, err)
	require.Len(t, preview, 1)
	require.True(t, preview[0].Match)
	require.Equal(t, item.Title, preview[0].Title)
	require.Equal(t, item.GUID, preview[0].GUID)
	rec.EXPECT().IsProcessed(gomock.Any(), "s", "rel_a").Return(false, nil)
	dl.EXPECT().Download(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req downloader.DownloadReq) error {
		require.Equal(t, item.InfoHash, req.Hash)
		require.Equal(t, item.Title, req.RSSGUID)
		return nil
	})
	rec.EXPECT().MarkProcessed(gomock.Any(), "s", "rel_a").Return(nil)
	require.NoError(t, s.processRSSItem(t.Context(), b, item))
	item.Title = "01 720p"
	require.NoError(t, s.processRSSItem(t.Context(), b, item))
}

func TestSubscriber_HandleBangumiSubscriptionPassesRSSPublishedAt(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	rssParser := NewMockRSSParser(ctrl)
	rssRecord := NewMockRSSRecordRepository(ctrl)
	dl := downloader.NewMockInterface(ctrl)

	pubTime := time.Date(2026, 4, 10, 18, 30, 0, 0, time.UTC)
	bangumi := &Bangumi{
		SubscriptionID: "sub-1",
		Name:           "Frieren",
		Season:         1,
		RSSLink:        "https://example.com/rss",
		ReleaseGroup:   "ANi",
	}

	rssParser.EXPECT().Parse(gomock.Any(), bangumi.RSSLink).Return(RSS{
		Items: []RSSItem{
			{GUID: "ep01", TorrentLink: "https://example.com/hash1.torrent", PublishedAt: pubTime},
			{GUID: "ep02", TorrentLink: "https://example.com/hash2.torrent"},
		},
	}, nil)

	rssRecord.EXPECT().IsProcessed(gomock.Any(), "sub-1", "ep01").Return(false, nil)
	rssRecord.EXPECT().IsProcessed(gomock.Any(), "sub-1", "ep02").Return(false, nil)

	var captured []downloader.DownloadReq
	dl.EXPECT().Download(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req downloader.DownloadReq) error {
		captured = append(captured, req)
		return nil
	}).Times(2)

	var submitted []events.RSSDownloadSubmissionFinished
	rssRecord.EXPECT().MarkProcessed(gomock.Any(), "sub-1", "ep01").Do(func(context.Context, string, ...string) {
		require.Len(t, submitted, 1)
	}).Return(nil)
	rssRecord.EXPECT().MarkProcessed(gomock.Any(), "sub-1", "ep02").Do(func(context.Context, string, ...string) {
		require.Len(t, submitted, 2)
	}).Return(nil)
	bus := &events.Bus{}
	bus.RSSDownloadSubmissionFinished.Subscribe(func(_ context.Context, e events.RSSDownloadSubmissionFinished) error {
		submitted = append(submitted, e)
		return nil
	})
	s := &Subscriber{rssParser: rssParser, rssRecord: rssRecord, downloader: dl, events: bus}

	require.NoError(t, s.handleBangumiSubscription(t.Context(), bangumi))
	require.Len(t, captured, 2)
	require.NotNil(t, captured[0].RSSPublishedAt)
	assert.True(t, captured[0].RSSPublishedAt.Equal(pubTime))
	assert.Nil(t, captured[1].RSSPublishedAt)
	assert.Equal(t, bangumi.EventMedia(), submitted[0].Media)
	assert.Equal(t, "hash1", submitted[0].Hash)
	assert.Equal(t, "ep01", submitted[0].RSSGUID)

	item := RSSItem{GUID: "ep03", TorrentLink: "https://example.com/hash3.torrent"}
	failure := errors.New("downloader offline")
	rssRecord.EXPECT().IsProcessed(gomock.Any(), "sub-1", item.GUID).Return(false, nil)
	dl.EXPECT().Download(gomock.Any(), gomock.Any()).Return(failure)
	require.ErrorIs(t, s.processRSSItem(t.Context(), bangumi, item), failure)
	require.Len(t, submitted, 3)
	assert.ErrorIs(t, submitted[2].Err, failure)
	assert.Equal(t, "sub-1", submitted[2].SubscriptionID)
}
