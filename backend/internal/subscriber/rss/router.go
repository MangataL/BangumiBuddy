package rss

import (
	"context"

	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

// Source parses RSS links that match its URL rules.
type Source interface {
	subscriber.RSSParser
	Match(link string) bool
}

// Router dispatches RSS links to the first matching Source and falls back to
// Fallback (typically the legacy Mikan/generic parser) when none matches.
type Router struct {
	Sources  []Source
	Fallback subscriber.RSSParser
}

// NewRouter builds an RSS Router with an ordered list of specialized sources
// and a default fallback parser.
func NewRouter(fallback subscriber.RSSParser, sources ...Source) Router {
	return Router{
		Sources:  sources,
		Fallback: fallback,
	}
}

func (r Router) Parse(ctx context.Context, link string) (subscriber.RSS, error) {
	for _, src := range r.Sources {
		if src != nil && src.Match(link) {
			return src.Parse(ctx, link)
		}
	}
	if r.Fallback != nil {
		return r.Fallback.Parse(ctx, link)
	}
	return subscriber.RSS{}, errs.NewBadRequest("不支持的 RSS 链接")
}
