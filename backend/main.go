// BangumiBuddy - 基于 Mikan 计划的智能追番管理系统
// Copyright (C) 2024 BangumiBuddy Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// You should have received a copy of the GNU General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package main

import (
	"cmp"
	"context"
	"embed"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	sqlitedriver "github.com/glebarez/sqlite"
	"go.uber.org/zap/zapcore"
	"golang.org/x/net/http/httpguts"
	"gorm.io/gorm"
	"k8s.io/utils/keymutex"

	"github.com/MangataL/BangumiBuddy/internal/auth"
	"github.com/MangataL/BangumiBuddy/internal/auth/crypto/pbkdf2"
	"github.com/MangataL/BangumiBuddy/internal/auth/token/jwt"
	"github.com/MangataL/BangumiBuddy/internal/discovery"
	discoveryanibt "github.com/MangataL/BangumiBuddy/internal/discovery/anibt"
	discoverymikan "github.com/MangataL/BangumiBuddy/internal/discovery/mikan"
	"github.com/MangataL/BangumiBuddy/internal/downloader"
	downloadadapter "github.com/MangataL/BangumiBuddy/internal/downloader/adapter"
	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	magnetrepo "github.com/MangataL/BangumiBuddy/internal/magnet/repository"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/meta/tmdb"
	"github.com/MangataL/BangumiBuddy/internal/network"
	"github.com/MangataL/BangumiBuddy/internal/notice"
	noticeadapter "github.com/MangataL/BangumiBuddy/internal/notice/adapter"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	ginrouter "github.com/MangataL/BangumiBuddy/internal/router/gin"
	mcprouter "github.com/MangataL/BangumiBuddy/internal/router/mcp"
	"github.com/MangataL/BangumiBuddy/internal/scrape"
	scraperepo "github.com/MangataL/BangumiBuddy/internal/scrape/repository"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	subscriberrepo "github.com/MangataL/BangumiBuddy/internal/subscriber/repository"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/rss"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/rss/anibt"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/rss/mikan"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/washer"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	_ "github.com/MangataL/BangumiBuddy/internal/transfer/hadrlink"
	transferrepo "github.com/MangataL/BangumiBuddy/internal/transfer/repository"
	_ "github.com/MangataL/BangumiBuddy/internal/transfer/softlink"
	"github.com/MangataL/BangumiBuddy/internal/upgrade"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile/anito"
	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
	assrepo "github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/repository"
)

//go:embed web
var html embed.FS

func mustLoad[T any](ctx context.Context, label string, fn func() (T, error)) T {
	v, err := fn()
	if err != nil {
		log.Fatalf(ctx, "%s failed %s", label, err)
	}
	return v
}

func setGinMode(dev bool) {
	gin.SetMode(gin.ReleaseMode)
	if dev {
		gin.SetMode(gin.DebugMode)
	}
}

func newGinEngine(dev bool) *gin.Engine {
	setGinMode(dev)
	r := gin.Default()
	if dev {
		r.Use(log.GinLogger())
	}
	r.Use(serverStatic("web", html))
	r.GET("/favicon.ico", serveFavicon)
	r.Use(log.GinRecovery())
	return r
}

func serveFavicon(c *gin.Context) {
	file, err := html.ReadFile("web/favicon.ico")
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	c.Data(http.StatusOK, "image/x-icon", file)
}

func registerRoutes(r *gin.Engine, router *ginrouter.Router) {
	r.POST("/apis/v1/token", router.Token)
	apisRouter := r.Group("/apis/v1", router.CheckToken)
	apisRouter.PUT("/user", router.UpdateUser)
	apisRouter.GET("/system/upgrade", router.GetUpgrade)
	apisRouter.PUT("/system/upgrade/acknowledgement", router.AcknowledgeUpgrade)

	// 注册配置相关路由
	apisRouter.GET("/config/tmdb", router.GetTMDBConfig)
	apisRouter.PUT("/config/tmdb", router.SetTMDBConfig)
	apisRouter.GET("/config/download/manager", router.GetDownloadManagerConfig)
	apisRouter.PUT("/config/download/manager", router.SetDownloadManagerConfig)
	apisRouter.GET("/config/download/downloader", router.GetDownloaderConfig)
	apisRouter.PUT("/config/download/downloader", router.SetDownloaderConfig)
	apisRouter.GET("/config/subscriber", router.GetSubscriberConfig)
	apisRouter.PUT("/config/subscriber", router.SetSubscriberConfig)
	apisRouter.GET("/config/wash", router.GetWashConfig)
	apisRouter.PUT("/config/wash", router.SetWashConfig)
	apisRouter.GET("/config/discovery", router.GetDiscoveryConfig)
	apisRouter.PUT("/config/discovery", router.SetDiscoveryConfig)
	apisRouter.GET("/config/network", router.GetNetworkConfig)
	apisRouter.PUT("/config/network", router.SetNetworkConfig)
	apisRouter.GET("/config/transfer", router.GetTransferConfig)
	apisRouter.PUT("/config/transfer", router.SetTransferConfig)
	apisRouter.GET("/config/notice", router.GetNoticeConfig)
	apisRouter.PUT("/config/notice", router.SetNoticeConfig)
	apisRouter.GET("/config/subtitle", router.GetSubtitleOperatorConfig)
	apisRouter.PUT("/config/subtitle", router.SetSubtitleOperatorConfig)
	apisRouter.GET("/config/scraper", router.GetScraperConfig)
	apisRouter.PUT("/config/scraper", router.SetScraperConfig)

	// 注册番剧相关路由
	apisRouter.GET("/bangumis/rss", router.ParseRSS)
	apisRouter.POST("/bangumis", router.Subscribe)
	apisRouter.GET("/bangumis/:id", router.GetBangumi)
	apisRouter.GET("/bangumis/base", router.ListBangumisBase)
	apisRouter.GET("/bangumis/cleanable", router.ListCleanableSubscriptions)
	apisRouter.GET("/bangumis", router.ListBangumis)
	apisRouter.PUT("/bangumis/:id", router.UpdateSubscription)
	apisRouter.DELETE("/bangumis/:id", router.DeleteSubscription)
	apisRouter.GET("/bangumis/:id/rss_match", router.GetRSSMatch)
	apisRouter.POST("/bangumis/rss_match/preview", router.PreviewRSSMatch)
	apisRouter.POST("/bangumis/:id/rss_match", router.MarkRSSRecord)
	apisRouter.POST("/bangumis/:id/download", router.HandleBangumiSubscription)
	apisRouter.GET("/bangumis/:id/torrents", router.GetBangumiTorrents)
	apisRouter.GET("/bangumis/:id/episodes", router.GetBangumiEpisodes)
	apisRouter.GET("/bangumis/calendar", router.GetSubscriptionCalendar)
	apisRouter.POST("/bangumis/wash", router.WashBangumis)

	// 注册发现相关路由
	router.RegisterCatalogs(apisRouter.Group("/discovery"))
	apisRouter.POST("/discovery/mikan/bangumis/release-groups/batch", router.BatchDiscoveryReleaseGroups)
	apisRouter.GET("/discovery/mikan/bangumis/:id", router.GetDiscoveryBangumi)

	// 注册torrent相关路由
	apisRouter.DELETE("/torrents/:hash", router.DeleteTorrent)
	apisRouter.POST("/torrents/:hash/transfer", router.Transfer)
	apisRouter.GET("/torrents/:hash/files", router.GetTorrentFiles)
	apisRouter.GET("/torrents/recent", router.ListRecentUpdatedTorrents)

	// 注册qbittorrent相关路由
	apisRouter.POST("/downloader/qbittorrent/check", router.CheckQBittorrentConnection)

	// 注册日志相关路由
	apisRouter.GET("/logs", ginrouter.GetLogContent)

	// 注册磁力任务相关路由
	apisRouter.POST("/magnets", router.AddMagnetTask)
	apisRouter.GET("/magnets", router.ListMagnetTasks)
	apisRouter.GET("/magnets/:id", router.GetMagnetTask)
	apisRouter.PUT("/magnet/init/:id", router.InitMagnetTask)
	apisRouter.POST("/magnets/:id/transfer", router.TransferMagnetFiles)
	apisRouter.PUT("/magnets/:id", router.UpdateMagnetTask)
	apisRouter.DELETE("/magnets/:id", router.DeleteMagnetTask)
	apisRouter.POST("/magnets/:id/subtitles", router.AddSubtitles)
	apisRouter.POST("/magnets/:id/subtitles/upload", router.UploadSubtitles)
	apisRouter.POST("/magnets/:id/subtitles/preview", router.PreviewAddSubtitles)
	apisRouter.GET("/magnets/:id/files", router.FindTaskSimilarFiles)

	// 注册元数据相关路由
	apisRouter.GET("/meta/tvs", router.SearchTVs)
	apisRouter.GET("/meta/movies", router.SearchMovies)
	apisRouter.GET("/meta/tv/:id", router.GetTVMeta)
	apisRouter.GET("/meta/movie/:id", router.GetMovieMeta)

	// 注册刮削任务相关路由
	apisRouter.GET("/scraper/tasks", router.ListScraperTasks)
	apisRouter.POST("/scraper/tasks/scrape", router.TriggerScrapeAll)
	apisRouter.POST("/scraper/tasks/:id/scrape", router.TriggerScrapeTask)

	// 注册工具相关路由
	apisRouter.GET("/utils/dirs", router.ListDirs)

	// 注册字幕相关路由
	apisRouter.POST("/subtitle/meta-sets", router.InitSubtitleMetaSet)
	apisRouter.GET("/subtitle/meta-sets/stats", router.GetSubtitleMetaSetStats)
	apisRouter.GET("/subtitle/meta-sets/fonts", router.ListFonts)
	apisRouter.POST("/subtitle/meta-sets/fonts", router.UploadFonts)

	r.NoRoute(func(c *gin.Context) {
		http.ServeFileFS(c.Writer, c.Request, html, "/web/index.html")
	})
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	initLogger(ctx)
	r := newGinEngine(os.Getenv("DEV") == "true")

	listener := mustLoad(ctx, "listen", func() (net.Listener, error) {
		return net.Listen("tcp", "[::]:6937")
	})
	defer listener.Close()

	db := mustLoad(ctx, "open db", func() (*gorm.DB, error) {
		return gorm.Open(sqlitedriver.Open(getDBPath()), &gorm.Config{
			SkipDefaultTransaction: true,
		})
	})

	upgrades := mustLoad(ctx, "prepare upgrade state", func() (*upgrade.Service, error) {
		return upgrade.Prepare(db)
	})

	configPath := getConfigPath()
	initConfig(ctx, configPath)
	conf := mustLoad(ctx, "init config", func() (*viper.Repo, error) {
		return viper.NewRepo(configPath)
	})
	authenticator := auth.New(auth.Dependencies{
		Config:        conf,
		Cipher:        pbkdf2.NewCipher(),
		TokenOperator: jwt.NewTokenOperator(),
	})
	bfParser := anito.NewParser()
	networkConfig := mustLoad(ctx, "get network config", conf.GetNetworkConfig)
	networkManager := mustLoad(ctx, "init network manager", func() (*network.Manager, error) {
		return network.NewManager(networkConfig)
	})
	conf.RegisterReloadable(viper.ComponentNameNetwork, networkManager)

	rssParser := rss.NewRouter(
		mikan.NewParser(bfParser, networkManager),
		anibt.Parser{Network: networkManager},
	)
	tmdbConfig := mustLoad(ctx, "get tmdb config", conf.GetTMDBConfig)
	metaParser := tmdb.NewParser(tmdbConfig, networkManager)
	conf.RegisterReloadable(viper.ComponentNameTMDB, metaParser)

	noticeConfig := mustLoad(ctx, "get notice config", conf.GetNoticeConfig)
	noticeAdapter := noticeadapter.NewAdapter(noticeConfig, networkManager, upgrades.DiscardPendingNotice)
	conf.RegisterReloadable(viper.ComponentNameNotice, noticeAdapter)

	downloaderConfig := mustLoad(ctx, "get downloader config", conf.GetDownloaderConfig)
	torrentOperator := downloader.NewTorrentOperator(db)
	downloadAdapter := downloadadapter.NewAdapter(downloaderConfig)
	conf.RegisterReloadable(viper.ComponentNameDownloader, downloadAdapter)

	bus := &events.Bus{}
	// 补下载、状态同步和转移按种子串行，避免旧任务回写覆盖新一轮下载。
	torrentLocks := keymutex.NewHashed(0)
	downloadManagerConfig := mustLoad(ctx, "get download manager config", conf.GetDownloadManagerConfig)
	downloadManager := downloader.NewManager(downloader.Dependency{
		TorrentLocks:    torrentLocks,
		Downloader:      downloadAdapter,
		TorrentOperator: torrentOperator,
		Config:          downloadManagerConfig,
		Events:          bus,
	})
	conf.RegisterReloadable(viper.ComponentNameDownloadManager, downloadManager)

	subscriberConfig := mustLoad(ctx, "get subscriber config", conf.GetSubscriberConfig)
	subscriberRepo := subscriberrepo.New(db)
	subscriberService := subscriber.NewSubscriber(subscriber.Dependency{
		RSSParser:           rssParser,
		MetaParser:          metaParser,
		Repository:          subscriberRepo,
		Downloader:          downloadManager,
		Config:              subscriberConfig,
		RSSRecordRepository: subscriberRepo,
		Events:              bus,
	})
	conf.RegisterReloadable(viper.ComponentNameSubscriber, subscriberService)

	discoveryConfig := mustLoad(ctx, "get discovery config", conf.GetDiscoveryConfig)
	discoveryService := discoverymikan.New(discoveryConfig, subscriberService, networkManager)
	conf.RegisterReloadable(viper.ComponentNameDiscovery, discoveryService)

	magnetService := magnet.New(magnet.Dependency{
		TorrentLocks:      torrentLocks,
		Downloader:        downloadManager,
		TorrentOp:         torrentOperator,
		MetaParser:        metaParser,
		Repository:        magnetrepo.New(db),
		BangumiFileParser: bfParser,
	})

	subtitleOperatorConfig := mustLoad(ctx, "get subtitle operator config", conf.GetSubtitleOperatorConfig)
	fontRepo := mustLoad(ctx, "init font db", func() (ass.FontMetaRepository, error) {
		return assrepo.New(db)
	})
	fontMetaSet := ass.NewFontMetaSet(getFontDir(), fontRepo)
	subtitleOperator := ass.NewSubsetter(fontMetaSet, subtitleOperatorConfig)
	conf.RegisterReloadable(viper.ComponentNameSubtitleOperator, subtitleOperator)

	scraperConfig := mustLoad(ctx, "get scraper config", conf.GetScraperConfig)
	scraperService := scrape.NewScraper(scrape.Dependency{
		Config:     scraperConfig,
		Repository: scraperepo.New(db),
		MetaParser: metaParser,
		Network:    networkManager,
	})
	conf.RegisterReloadable(viper.ComponentNameScraper, scraperService)

	washConfig := mustLoad(ctx, "get wash config", conf.GetWashConfig)
	transferFilesRepo := transferrepo.NewTransferFilesRepo(db)
	washerService := washer.New(washer.Dependency{
		Config:            washConfig,
		Subscriber:        subscriberRepo,
		Downloader:        downloadManager,
		TorrentOperator:   torrentOperator,
		TransferFiles:     transferFilesRepo,
		BangumiFileParser: bfParser,
		Events:            bus,
	})
	defer washerService.Close()
	conf.RegisterReloadable(viper.ComponentNameWash, washerService)

	transferConfig := mustLoad(ctx, "get transfer config", conf.GetTransferConfig)
	transferService := transfer.NewTransfer(transfer.Dependency{
		TorrentLocks:      torrentLocks,
		Config:            transferConfig,
		TorrentOperator:   torrentOperator,
		Subscriber:        subscriberService,
		TransferFiles:     transferFilesRepo,
		Events:            bus,
		MagnetManager:     magnetService,
		FontOperator:      subtitleOperator,
		BangumiFileParser: bfParser,
	})
	conf.RegisterReloadable(viper.ComponentNameTransfer, transferService)

	notice.Subscribe(bus, noticeAdapter)
	bus.SubscriptionFileProcessed.Subscribe(subscriberService.OnSubscriptionFileProcessed)
	bus.SubscriptionFileProcessed.Subscribe(scraperService.OnSubscriptionFileProcessed)
	bus.SubscriptionTorrentTransferred.Subscribe(washerService.OnSubscriptionTorrentTransferred)

	downloadManager.Start(ctx)
	subscriberService.Start(ctx)
	washerService.Start()
	transferService.Start(ctx)

	webService := web.New(web.Dependency{
		Discovery:         discoveryService,
		Subscriber:        subscriberService,
		Downloader:        downloadManager,
		TorrentOperator:   torrentOperator,
		Transfer:          transferService,
		Magnet:            magnetService,
		BangumiFileParser: bfParser,
	})

	router := ginrouter.New(ginrouter.Dependency{
		Authenticator: authenticator,
		Upgrade:       upgrades,
		ConfigRepo:    conf,
		Subscriber:    subscriberService,
		Discovery:     discoveryService,
		Catalogs: map[string]discovery.Catalog{
			"mikan": discoveryService,
			"anibt": discoveryanibt.New(subscriberService, networkManager),
		},
		Web:              webService,
		Magnet:           magnetService,
		Parser:           metaParser,
		SubtitleOperator: subtitleOperator,
		Scraper:          scraperService,
		Washer:           washerService,
	})
	registerRoutes(r, router)

	handler := r.Handler()
	if raw := os.Getenv("MCP_PUBLIC_URL"); raw != "" {
		origin, err := mcprouter.PublicOrigin(raw)
		if err != nil {
			log.Fatal(ctx, err)
		}
		oauth := mustLoad(ctx, "init MCP OAuth", func() (*mcpoauth.Server, error) {
			return mcpoauth.New(ctx, origin.String(), getDBPath(), authenticator)
		})
		defer oauth.Close()
		mux := http.NewServeMux()
		oauth.Register(mux)
		mcprouter.Register(mux, origin, cmp.Or(upgrade.BuildVersion, "dev"), oauth, mcprouter.Dependencies{
			ConfigRepo: conf, Subscriber: subscriberService, Discovery: discoveryService, Web: webService,
			Magnet: magnetService, Torrents: torrentOperator, Parser: metaParser, SubtitleOperator: subtitleOperator, Scraper: scraperService, Washer: washerService,
		})
		mux.HandleFunc("GET /mcp-consent", func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Cache-Control", "no-store")
			http.ServeFileFS(w, req, html, "/web/index.html")
		})
		mux.Handle("/", handler)
		handler = mux
	} else {
		r.Any(mcprouter.Path, gin.WrapH(http.NotFoundHandler()))
		r.Any("/oauth/*path", gin.WrapH(http.NotFoundHandler()))
		r.Any("/.well-known/*path", gin.WrapH(http.NotFoundHandler()))
	}

	if err := upgrades.RecordStartup(noticeConfig.VersionUpdatesEnabled()); err != nil {
		log.Fatalf(ctx, "record running version failed %s", err)
	}
	go upgrades.DeliverPendingNotice(ctx, noticeAdapter.NoticeVersionUpdated)
	if err := http.Serve(listener, handler); err != nil {
		log.Fatalf(ctx, "run server failed %s", err)
	}
}

func serverStatic(prefix string, embedFS embed.FS) gin.HandlerFunc {
	fsys, err := fs.Sub(embedFS, prefix)
	if err != nil {
		log.Fatalf(context.Background(), "create sub fs failed %s", err)
	}
	files := http.FS(fsys)
	server := http.FileServer(files)
	return func(c *gin.Context) {
		name := path.Clean(c.Request.URL.Path)
		f, err := files.Open(name)
		if err != nil {
			c.Next()
			return
		}
		defer f.Close()
		c.Abort()

		// 图标和占位图由服务器内嵌，保留短缓存以复用跨页面的图片。
		if name == "/favicon.ico" || name == "/placeholder.svg" {
			c.Header("Cache-Control", "public, max-age=3600")
		}

		// Vite 的构建资源带内容哈希，入口 HTML 仍需每次检查更新。
		if strings.HasPrefix(name, "/assets/") && (path.Ext(name) == ".js" || path.Ext(name) == ".css") {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
			c.Writer.Header().Add("Vary", "Accept-Encoding")
			if httpguts.HeaderValuesContainsToken(c.Request.Header.Values("Accept-Encoding"), "gzip") {
				if gz, err := files.Open(name + ".gz"); err == nil {
					defer gz.Close()
					c.Header("Content-Encoding", "gzip")
					http.ServeContent(c.Writer, c.Request, name, time.Time{}, gz)
					return
				}
			}
		}
		server.ServeHTTP(c.Writer, c.Request)
	}
}

const (
	defaultDBPath = "/data/data.db"
)

func getDBPath() string {
	if dbPath := os.Getenv("DB_PATH"); dbPath != "" {
		return dbPath
	}
	return defaultDBPath
}

const (
	defaultConfigPath = "/config/config.yaml"
)

func getConfigPath() string {
	if configPath := os.Getenv("CONFIG_FILE_PATH"); configPath != "" {
		return configPath
	}
	return defaultConfigPath
}

const (
	defaultFontDir = "/data/fonts"
)

func getFontDir() string {
	if fontDir := os.Getenv("FONT_DIR"); fontDir != "" {
		return fontDir
	}
	return defaultFontDir
}

func initConfig(ctx context.Context, path string) {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			configFile, err := os.Create(path)
			if err != nil {
				log.Fatalf(ctx, "create config file failed %s", err)
				return
			}
			_ = configFile.Close()
			return
		}
		log.Fatalf(ctx, "open config file failed %s", err)
	}
	_ = file.Close()
}

var logConfig = log.Config{
	Level:    zapcore.DebugLevel,
	Filename: "/data/log/log.log",
}

func initLogger(ctx context.Context) {
	if logPath := os.Getenv("LOG_FILE_PATH"); logPath != "" {
		logConfig.Filename = logPath
	}
	logger, err := logConfig.Build()
	if err != nil {
		log.Fatalf(ctx, "init logger failed %s", err)
	}
	log.SetLogger(logger)
}
