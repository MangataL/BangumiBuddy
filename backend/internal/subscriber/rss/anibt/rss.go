// Package anibt reads AniBT's RSS extensions. Its GUID and enclosure name
// are release IDs, distinct from both the human title and the torrent hash.
package anibt

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/network"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

const (
	BaseURL    = "https://anibt.net"
	AnimePath  = "/rss/anime.xml"
	SearchPath = "/rss/magnets.xml"
)

var (
	validID   = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	validSlug = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	validHash = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
)

func ValidID(id string) bool { return validID.MatchString(id) }

func CandidateQuery(id, group string) (url.Values, error) {
	if !ValidID(id) || !validSlug.MatchString(group) {
		return nil, errs.NewBadRequest("AniBT 番剧或字幕组标识无效")
	}
	return url.Values{"bgmId": {id}, "groupSlug": {group}}, nil
}

func parseLink(link string) (url.Values, bool) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "anibt.net") || u.User != nil || u.Path != AnimePath {
		return nil, false
	}
	return u.Query(), true
}

func Identifiers(link string) (id, group string, ok bool) {
	query, ok := parseLink(link)
	if !ok {
		return "", "", false
	}
	id = cmp.Or(query.Get("bgmId"), query.Get("bangumiId"))
	group = cmp.Or(query.Get("groupSlug"), query.Get("subgroupSlug"), query.Get("subgroupid"))
	return id, group, ValidID(id) && validSlug.MatchString(group)
}

type Item struct {
	GUID       string `xml:"guid"`
	Title      string `xml:"title"`
	AnimeTitle string `xml:"animeTitle"`
	GroupName  string `xml:"groupName"`
	GroupSlug  string `xml:"groupSlug"`
	Size       int64  `xml:"fileSize"`
	InfoHash   string `xml:"torrent>infohash"`
	PubDate    string `xml:"pubDate"`
	Enclosure  struct {
		URL string `xml:"url,attr"`
	} `xml:"enclosure"`
}

func (i Item) PublishedAt() time.Time {
	t, _ := mail.ParseDate(i.PubDate)
	return t
}

func readItems(reader io.Reader) ([]Item, error) {
	var doc struct {
		XMLName xml.Name `xml:"rss"`
		Channel *struct {
			Items []Item `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.NewDecoder(reader).Decode(&doc); err != nil {
		return nil, err
	}
	if doc.Channel == nil {
		return nil, errors.New("missing AniBT RSS channel")
	}
	items := doc.Channel.Items
	valid := items[:0]
	for _, item := range items {
		if !validHash.MatchString(item.InfoHash) || item.Title == "" || item.GUID == "" {
			continue
		}
		item.InfoHash = strings.ToLower(item.InfoHash)
		valid = append(valid, item)
	}
	if len(items) > 0 && len(valid) == 0 {
		return nil, errors.New("missing AniBT RSS identifiers")
	}
	return valid, nil
}

func Fetch(ctx context.Context, provider network.HTTPClientProvider, path string, query url.Values) ([]Item, error) {
	return network.ReadPage(ctx, provider, "AniBT", BaseURL, path, query, readItems)
}

// Parser implements rss.Source for AniBT's anime RSS feeds.
type Parser struct {
	Network network.HTTPClientProvider
}

func (Parser) Match(link string) bool {
	_, ok := parseLink(link)
	return ok
}

func (p Parser) Parse(ctx context.Context, link string) (subscriber.RSS, error) {
	query, ok := parseLink(link)
	if !ok {
		return subscriber.RSS{}, errs.NewBadRequest("无效的 AniBT RSS 链接")
	}
	items, err := Fetch(ctx, p.Network, AnimePath, query)
	if err != nil {
		return subscriber.RSS{}, err
	}
	var rss subscriber.RSS
	for _, item := range items {
		if !strings.HasPrefix(item.Enclosure.URL, BaseURL+"/api/torrent/") {
			continue
		}
		if len(rss.Items) == 0 {
			rss.BangumiName, rss.ReleaseGroup = item.AnimeTitle, item.GroupName
		}
		rss.Items = append(rss.Items, subscriber.RSSItem{
			GUID: item.GUID, Title: item.Title, InfoHash: item.InfoHash,
			TorrentLink: item.Enclosure.URL, PublishedAt: item.PublishedAt(),
		})
	}
	if len(items) > 0 && len(rss.Items) == 0 {
		return subscriber.RSS{}, errs.NewBadRequest("AniBT 订阅缺少有效的种子地址")
	}
	return rss, nil
}
