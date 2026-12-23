package gin

import (
	"github.com/MangataL/BangumiBuddy/internal/auth"
	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/meta"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	"github.com/MangataL/BangumiBuddy/internal/scrape"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/washer"
	"github.com/MangataL/BangumiBuddy/internal/upgrade"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
)

type Dependency struct {
	Upgrade          *upgrade.Service
	Authenticator    auth.Authenticator
	ConfigRepo       *viper.Repo
	Subscriber       subscriber.Interface
	Discovery        discovery.Interface
	Catalogs         map[string]discovery.Catalog
	Web              web.Interface
	Magnet           magnet.Interface
	Parser           meta.Parser
	SubtitleOperator subtitle.Subsetter
	Scraper          scrape.Interface
	Washer           *washer.Service
}

func New(dep Dependency) *Router {
	catalogs := make(map[string]discovery.Catalog, len(dep.Catalogs)+1)
	for name, catalog := range dep.Catalogs {
		if catalog != nil {
			catalogs[name] = catalog
		}
	}
	if dep.Discovery != nil {
		if _, exists := catalogs["mikan"]; !exists {
			catalogs["mikan"] = dep.Discovery
		}
	}
	return &Router{
		upgrade:           dep.Upgrade,
		authenticator:     dep.Authenticator,
		repo:              dep.ConfigRepo,
		subscriber:        dep.Subscriber,
		discovery:         dep.Discovery,
		catalogs:          catalogs,
		web:               dep.Web,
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
	repo              *viper.Repo
	subscriber        subscriber.Interface
	discovery         discovery.Interface
	catalogs          map[string]discovery.Catalog
	web               web.Interface
	magnet            magnet.Interface
	metaParser        meta.Parser
	subtitleSubsetter subtitle.Subsetter
	scraper           scrape.Interface
	washer            *washer.Service
}
