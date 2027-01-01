package subscriber

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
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
	repo := NewMockRepository(ctrl)
	repo.EXPECT().Get(gomock.Any(), "s").Return(Bangumi{SubscriptionID: "s"}, nil)
	s := &Subscriber{repo: repo, rssRecord: rec, downloader: dl, rssParser: parser, events: &events.Bus{}}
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
	for _, title := range []string{"01 1080p", "01 720p"} {
		item.Title = title
		parser.EXPECT().Parse(gomock.Any(), b.RSSLink).Return(RSS{Items: []RSSItem{item}}, nil)
		require.NoError(t, s.handleBangumiSubscription(t.Context(), b))
	}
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

	rssRecord.EXPECT().FindProcessedGUIDs(gomock.Any(), "sub-1", []string{"ep01", "ep02"}).Return(nil, nil)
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
	repo := NewMockRepository(ctrl)
	repo.EXPECT().Get(gomock.Any(), "sub-1").Return(Bangumi{SubscriptionID: "sub-1"}, nil)
	s := &Subscriber{repo: repo, rssParser: rssParser, rssRecord: rssRecord, downloader: dl, events: bus}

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

func TestRSSRulesCombineLocalAndGlobalWithoutReusingStaleRules(t *testing.T) {
	ctrl := gomock.NewController(t)
	parser := NewMockRSSParser(ctrl)
	parser.EXPECT().Parse(gomock.Any(), "feed").Return(RSS{Items: []RSSItem{
		{GUID: "1", Title: "A Show 1080p"}, {GUID: "2", Title: "B Show 1080p"},
		{GUID: "3", Title: "A Other 1080p"}, {GUID: "4", Title: "A Show 720p"},
		{GUID: "5", Title: "A Show 1080p SP"}, {GUID: "A Show 1080p CUT"},
	}}, nil).Times(2)
	sub := &Subscriber{rssParser: parser, config: Config{IncludeRegs: []string{"Show", "1080[Pp]"}, ExcludeRegs: []string{"SP"}}}
	req := PreviewRSSMatchReq{RSSLink: "feed", IncludeRegs: []string{"^A"}, ExcludeRegs: []string{"CUT", "["}}
	got, err := sub.PreviewRSSMatch(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, got, 6)
	for i, m := range got {
		assert.Equal(t, i == 0, m.Match, m.GUID)
	}
	req.IncludeRegs = []string{"["}
	got, err = sub.PreviewRSSMatch(t.Context(), req)
	require.NoError(t, err)
	for _, m := range got {
		assert.False(t, m.Match, m.GUID)
	}
}

func TestRSSBatchSkipsHistoryAndRechecksNewItems(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	rec := NewMockRSSRecordRepository(ctrl)
	dl := downloader.NewMockInterface(ctrl)
	parser := NewMockRSSParser(ctrl)
	repo := NewMockRepository(ctrl)
	repo.EXPECT().Get(gomock.Any(), "sub").Return(Bangumi{SubscriptionID: "sub"}, nil)
	sub := &Subscriber{repo: repo, rssRecord: rec, downloader: dl, rssParser: parser, events: &events.Bus{}}
	b := &Bangumi{SubscriptionID: "sub", RSSLink: "feed", ExcludeRegs: []string{"720p"}}
	parser.EXPECT().Parse(ctx, "feed").Return(RSS{Items: []RSSItem{
		{GUID: "past"}, {GUID: "skip", Title: "720p"}, {GUID: "newly-marked"},
		{GUID: "fresh"}, {GUID: "fresh"},
	}}, nil)
	rec.EXPECT().FindProcessedGUIDs(ctx, "sub", []string{"past", "newly-marked", "fresh", "fresh"}).
		Return(map[string]bool{"past": true}, nil)
	gomock.InOrder(
		rec.EXPECT().IsProcessed(ctx, "sub", "newly-marked").Return(true, nil),
		rec.EXPECT().IsProcessed(ctx, "sub", "fresh").Return(false, nil),
		dl.EXPECT().Download(ctx, gomock.Any()).Return(nil),
		rec.EXPECT().MarkProcessed(ctx, "sub", "fresh").Return(nil),
		rec.EXPECT().IsProcessed(ctx, "sub", "fresh").Return(true, nil),
	)
	require.NoError(t, sub.handleBangumiSubscription(ctx, b))
}

func TestRSSBatchErrorFallsBackWithoutLosingIndependentItems(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	rec := NewMockRSSRecordRepository(ctrl)
	dl := downloader.NewMockInterface(ctrl)
	parser := NewMockRSSParser(ctrl)
	repo := NewMockRepository(ctrl)
	repo.EXPECT().Get(gomock.Any(), "sub").Return(Bangumi{SubscriptionID: "sub"}, nil)
	sub := &Subscriber{repo: repo, rssRecord: rec, downloader: dl, rssParser: parser, events: &events.Bus{}}
	parser.EXPECT().Parse(ctx, "feed").Return(RSS{Items: []RSSItem{{GUID: "bad"}, {GUID: "good"}}}, nil)
	failure := errors.New("database error")
	rec.EXPECT().FindProcessedGUIDs(ctx, "sub", gomock.Any()).Return(nil, failure)
	rec.EXPECT().IsProcessed(ctx, "sub", "bad").Return(false, failure)
	rec.EXPECT().IsProcessed(ctx, "sub", "good").Return(false, nil)
	dl.EXPECT().Download(ctx, gomock.Any()).Return(nil)
	rec.EXPECT().MarkProcessed(ctx, "sub", "good").Return(nil)
	err := sub.handleBangumiSubscription(ctx, &Bangumi{SubscriptionID: "sub", RSSLink: "feed"})
	require.ErrorIs(t, err, failure)
}

func TestDeleteWaitsForOwnRSSWriteOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := NewMockRepository(ctrl)
		records := NewMockRSSRecordRepository(ctrl)
		s := &Subscriber{repo: repo, rssRecord: records}
		ctx := t.Context()
		release := make(chan struct{})
		defer func() {
			select {
			case <-release:
			default:
				close(release)
			}
		}()
		marked, deleted := make(chan error, 1), make(chan error, 1)
		repo.EXPECT().Get(ctx, "a").Return(Bangumi{SubscriptionID: "a"}, nil)
		records.EXPECT().MarkProcessed(ctx, "a", "item").DoAndReturn(func(context.Context, string, ...string) error {
			<-release
			return nil
		})
		go func() {
			marked <- s.MarkRSSRecord(ctx, MarkRSSRecordReq{SubscriptionID: "a", Processed: true, GUIDs: []string{"item"}})
		}()
		synctest.Wait()
		called := false
		cleanup := func() error { called = true; return nil }
		repo.EXPECT().Delete(ctx, "a").Return(nil)
		go func() { deleted <- s.DeleteSubscription(ctx, "a", cleanup) }()
		synctest.Wait()
		require.False(t, called)
		otherErr := errors.New("cleanup failed")
		require.ErrorIs(t, s.DeleteSubscription(ctx, "b", func() error { return otherErr }), otherErr)
		repo.EXPECT().Delete(ctx, "b").Return(nil)
		require.NoError(t, s.DeleteSubscription(ctx, "b", func() error { return nil }))
		waiting, cancel := context.WithCancel(ctx)
		cancelled := make(chan error, 1)
		go func() { cancelled <- s.DeleteSubscription(waiting, "a", cleanup) }()
		synctest.Wait()
		cancel()
		require.ErrorIs(t, <-cancelled, context.Canceled)
		require.False(t, called)
		close(release)
		require.NoError(t, <-marked)
		require.NoError(t, <-deleted)
		require.True(t, called)
		repo.EXPECT().Get(ctx, "a").Return(Bangumi{}, ErrSubscriberNotFound)
		require.ErrorIs(t, s.MarkRSSRecord(ctx, MarkRSSRecordReq{SubscriptionID: "a", Processed: true, GUIDs: []string{"late"}}), ErrSubscriberNotFound)
	})
}

func TestSubscriptionDeletedWhileReadingFeedSkipsSubmission(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	parser := NewMockRSSParser(ctrl)
	sub := &Subscriber{rssParser: parser, repo: repo, downloader: downloader.NewMockInterface(ctrl), rssRecord: NewMockRSSRecordRepository(ctrl)}
	ctx := t.Context()
	repo.EXPECT().Get(ctx, "live").Return(Bangumi{SubscriptionID: "live", RSSLink: "feed"}, nil)
	parser.EXPECT().Parse(ctx, "feed").Return(RSS{Items: []RSSItem{{GUID: "not-yet-submitted"}}}, nil)
	repo.EXPECT().Get(ctx, "live").Return(Bangumi{}, ErrSubscriberNotFound)
	require.ErrorIs(t, sub.HandleBangumiSubscription(ctx, "live"), ErrSubscriberNotFound)
}
