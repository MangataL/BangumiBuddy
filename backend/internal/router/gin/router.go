package gin

import (
	"github.com/MangataL/BangumiBuddy/internal/auth"
	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/meta"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	"github.com/MangataL/BangumiBuddy/internal/scrape"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/washer"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/internal/upgrade"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
)

type Dependency struct {
	Upgrade          *upgrade.Service
	Authenticator    auth.Authenticator
	TorrentOperator  downloader.TorrentOperator
	ConfigRepo       *viper.Repo
	Subscriber       subscriber.Interface
	Discovery        discovery.Interface
	Web              web.Interface
	Transfer         transfer.Interface
	Magnet           magnet.Interface
	Parser           meta.Parser
	SubtitleOperator subtitle.Subsetter
	Scraper          scrape.Interface
	Washer           washer.Interface
}

func New(dep Dependency) *Router {
	return &Router{
		upgrade:           dep.Upgrade,
		authenticator:     dep.Authenticator,
		torrentOperator:   dep.TorrentOperator,
		repo:              dep.ConfigRepo,
		subscriber:        dep.Subscriber,
		discovery:         dep.Discovery,
		web:               dep.Web,
		transfer:          dep.Transfer,
		magnet:            dep.Magnet,
		metaParser:        dep.Parser,
		subtitleSubsetter: dep.SubtitleOperator,
		scraper:           dep.Scraper,
		washer:            dep.Washer,
	}
}

type Router struct {
	upgrade           *upgrade.Service
	authenticator     auth.Authenticator
	torrentOperator   downloader.TorrentOperator
	repo              *viper.Repo
	subscriber        subscriber.Interface
	discovery         discovery.Interface
	web               web.Interface
	transfer          transfer.Interface
	magnet            magnet.Interface
	metaParser        meta.Parser
	subtitleSubsetter subtitle.Subsetter
	scraper           scrape.Interface
	washer            washer.Interface
}
