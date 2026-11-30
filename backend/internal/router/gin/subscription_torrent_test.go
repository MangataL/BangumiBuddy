package gin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	transferrepo "github.com/MangataL/BangumiBuddy/internal/transfer/repository"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile/anito"
)

func TestSubscriptionTorrentPreviews(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "records.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	torrents := downloader.NewTorrentOperator(db)
	transfers := transferrepo.NewTransferFilesRepo(db)
	tr := transfer.NewTransfer(transfer.Dependency{Config: transfer.Config{Interval: 60}, TransferFiles: transfers})
	t.Cleanup(tr.Close)
	subBangumi := subscriber.Bangumi{
		SubscriptionID: "sub", Name: "Show/Part", ReleaseGroup: "SubGroupA", Season: 2, EpisodeLocation: "第{ep}话", EpisodeOffset: -2,
	}
	specialsBangumi := subscriber.Bangumi{SubscriptionID: "specials", Name: "Specials", ReleaseGroup: "SubGroupB", Season: 1}
	sub := subscriber.NewMockInterface(ctrl)
	sub.EXPECT().Get(gomock.Any(), "sub").Return(subBangumi, nil).AnyTimes()
	sub.EXPECT().Get(gomock.Any(), "specials").Return(specialsBangumi, nil).AnyTimes()
	sub.EXPECT().List(gomock.Any(), gomock.Any()).Return([]subscriber.Bangumi{subBangumi, specialsBangumi}, nil).AnyTimes()
	dl := downloader.NewMockInterface(ctrl)
	dl.EXPECT().GetDownloadStatuses(gomock.Any(), []string{"live"}).Return([]downloader.DownloadStatus{
		{Hash: "live", Status: downloader.TorrentStatusDownloading},
	}, nil).AnyTimes()
	dl.EXPECT().GetTorrentFileNames(gomock.Any(), "live").Return([]string{"Show 第12话.mkv"}, nil).AnyTimes()
	router := New(Dependency{Web: web.New(web.Dependency{
		Subscriber: sub, TorrentOperator: torrents, Downloader: dl, Transfer: tr, BangumiFileParser: anito.NewParser(),
	})})
	api := gin.New()
	api.GET("/bangumis/:id/torrents", router.GetBangumiTorrents)
	api.GET("/torrents/:hash/files", router.GetTorrentFiles)
	api.GET("/torrents/recent", router.ListRecentUpdatedTorrents)

	downloadDir := t.TempDir()
	single := "第99话/Show 第08话.MKV"
	zero := "Pack/Show 第02话.mkv"
	invalid := "第99话/Preview.mkv"
	other := "Pack/Show 第06话.mp4"
	for _, torrent := range []downloader.Torrent{
		{Hash: "single", RSSGUID: "single", Name: "合集 01-12", FileNames: []string{single, "subtitle.ass", "font.ttf"}},
		{Hash: "pack", RSSGUID: "pack", Name: "Single 第88话.mkv", FileNames: []string{zero, invalid, other}},
		{Hash: "no-media", RSSGUID: "no-media", Name: "Show 第99话.mkv", FileNames: []string{"第77话.ass"}},
		{Hash: "unknown", RSSGUID: "unknown", Name: "Show 第99话.mkv", FileNames: []string{"Trailer.mkv"}},
		{Hash: "negative", RSSGUID: "negative", FileNames: []string{"Show 第01话.mkv"}},
		{Hash: "missing", RSSGUID: "missing", Name: "Show 第99话.mkv"},
		{Hash: "live", RSSGUID: "live", Name: "Show 第99话.mkv", Status: downloader.TorrentStatusDownloading},
	} {
		if torrent.Status == "" {
			torrent.Status = downloader.TorrentStatusTransferred
		}
		torrent.SubscriptionID = "sub"
		torrent.Path = downloadDir
		require.NoError(t, torrents.Save(ctx, torrent))
	}
	require.NoError(t, torrents.Save(ctx, downloader.Torrent{
		Hash: "special", RSSGUID: "special", Path: downloadDir, SubscriptionID: "specials", Status: downloader.TorrentStatusTransferred,
		FileNames: []string{"Show S01E00.mkv"},
	}))

	storeTransfer := func(origin, subID, key, target string) {
		t.Helper()
		require.NoError(t, transfers.Set(ctx, transfer.FileTransferred{
			OriginFile: filepath.Join(downloadDir, origin), BangumiName: "Show/Part", Season: 1,
			NewFileID: key, SubscriptionID: subID, NewFile: target,
		}))
	}
	storeTransfer(single, "sub", "Show/Part/1/4", "custom.mkv")
	storeTransfer("Show 第01话.mkv", "sub", "Show/Part/1/-2", "old-offset.mkv")
	storeTransfer(zero, "sub", "Show/Part/1/0", "special.mkv")
	storeTransfer(invalid, "sub", "Show/Part/1/8", "old.mkv")
	storeTransfer(other, "sub", "Show/Part/1/5", "former.mkv")
	storeTransfer(other, "another-sub", "Show/Part/1/5", "someone-else.mkv")
	storeTransfer("Trailer.mkv", "sub", "broken", "opaque.mkv")

	type Episode struct {
		Season  *int `json:"season"`
		Episode *int `json:"episode"`
	}
	pair := func(season, number int) *Episode { return &Episode{&season, &number} }
	type row struct {
		*Episode
		Hash               string
		Collection         bool
		FileName, LinkName string
		TransferredEpisode *Episode
	}
	read := func(t *testing.T, path string) []row {
		t.Helper()
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var rows []row
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rows))
		return rows
	}
	t.Run("列表按实际视频数量分类并返回预览和已转移集数", func(t *testing.T) {
		rows := read(t, "/bangumis/sub/torrents")
		got := map[string]row{}
		for _, item := range rows {
			got[item.Hash] = item
		}
		assert.Equal(t, map[string]row{
			"single":   {Hash: "single", Episode: pair(2, 6), TransferredEpisode: pair(1, 4)},
			"pack":     {Hash: "pack", Collection: true},
			"live":     {Hash: "live", Episode: pair(2, 10)},
			"no-media": {Hash: "no-media"},
			"unknown":  {Hash: "unknown"},
			"negative": {Hash: "negative", Episode: pair(2, -1), TransferredEpisode: pair(1, -2)},
			"missing":  {Hash: "missing"},
		}, got)
		assert.Equal(t, []row{{Hash: "special", Episode: pair(1, 0)}}, read(t, "/bangumis/specials/torrents"))
	})
	t.Run("合集逐文件显示真实转移结果", func(t *testing.T) {
		assert.Equal(t, []row{
			{FileName: filepath.Join(downloadDir, zero), LinkName: "special.mkv", Episode: pair(2, 0), TransferredEpisode: pair(1, 0)},
			{FileName: filepath.Join(downloadDir, invalid), LinkName: "old.mkv", TransferredEpisode: pair(1, 8)},
			{FileName: filepath.Join(downloadDir, other), Episode: pair(2, 4)},
		}, read(t, "/torrents/pack/files"))
	})
	t.Run("单文件和下载中预览与列表一致", func(t *testing.T) {
		assert.Equal(t, []row{{FileName: filepath.Join(downloadDir, single), LinkName: "custom.mkv", Episode: pair(2, 6), TransferredEpisode: pair(1, 4)}}, read(t, "/torrents/single/files"))
		assert.Equal(t, []row{{FileName: filepath.Join(downloadDir, "Show 第12话.mkv"), Episode: pair(2, 10)}}, read(t, "/torrents/live/files"))
		assert.Equal(t, []row{{FileName: filepath.Join(downloadDir, "Trailer.mkv"), LinkName: "opaque.mkv"}}, read(t, "/torrents/unknown/files"))
		assert.Empty(t, read(t, "/torrents/no-media/files"))
	})
	t.Run("近期更新返回集数预览与合集标记", func(t *testing.T) {
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/torrents/recent?page=1&page_size=20", nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var resp struct {
			Torrents []struct {
				Hash               string   `json:"hash"`
				ReleaseGroup       string   `json:"releaseGroup"`
				RSSItem            string   `json:"rssItem"`
				TorrentName        string   `json:"torrentName"`
				Season             int      `json:"season"`
				Episode            *int     `json:"episode"`
				Collection         bool     `json:"collection"`
				TransferredEpisode *Episode `json:"transferredEpisode"`
			} `json:"torrents"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		got := map[string]row{}
		groups := map[string]string{}
		names := map[string]string{}
		for _, item := range resp.Torrents {
			var ep *Episode
			if item.Episode != nil {
				ep = pair(item.Season, *item.Episode)
			}
			got[item.Hash] = row{
				Episode: ep, Collection: item.Collection, TransferredEpisode: item.TransferredEpisode,
			}
			groups[item.Hash] = item.ReleaseGroup
			names[item.Hash] = item.TorrentName
		}
		assert.Equal(t, map[string]row{
			"single":   {Episode: pair(2, 6), TransferredEpisode: pair(1, 4)},
			"pack":     {Collection: true},
			"live":     {Episode: pair(2, 10)},
			"no-media": {},
			"unknown":  {},
			"negative": {Episode: pair(2, -1), TransferredEpisode: pair(1, -2)},
			"missing":  {},
			"special":  {Episode: pair(1, 0)},
		}, got)
		assert.Equal(t, "SubGroupA", groups["single"])
		assert.Equal(t, "合集 01-12", names["single"])
		assert.Equal(t, "SubGroupB", groups["special"])
	})
	t.Run("转移记录查询故障返回错误", func(t *testing.T) {
		require.NoError(t, db.Exec("DROP TABLE file_transferred").Error)
		for _, path := range []string{"/bangumis/sub/torrents", "/torrents/single/files", "/torrents/recent?page=1&page_size=5"} {
			w := httptest.NewRecorder()
			api.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			assert.Equal(t, http.StatusInternalServerError, w.Code, path)
		}
	})
}
