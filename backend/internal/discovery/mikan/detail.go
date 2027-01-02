package mikan

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"golang.org/x/sync/errgroup"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/network"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

type bangumiPage struct {
	detail        discovery.BangumiDetail
	directoryOnly bool
	expand        map[string]int
}

func (s *Service) cachedPage(base, id string) (bangumiPage, bool) {
	key := base + "/" + id
	if page, ok := s.pages.Get(key); ok {
		return page, true
	}
	return s.previews.Get(key)
}

func (s *Service) page(ctx context.Context, base, id string, preview bool) (bangumiPage, error) {
	if !numericID.MatchString(id) {
		return bangumiPage{}, errs.NewBadRequest("蜜柑番剧 ID 必须是数字")
	}
	if cached, ok := s.cachedPage(base, id); ok && (preview || !cached.directoryOnly) {
		return cached, nil
	}
	cache := s.pages
	if preview {
		cache = s.previews
	}
	return cache.Load(ctx, base+"/"+id, false, func(ctx context.Context) (bangumiPage, error) {
		return network.ReadPage(ctx, s.network, site, base, "/Home/Bangumi/"+id, nil, func(body io.Reader) (bangumiPage, error) {
			return readBangumiPage(body, base, id, preview)
		})
	})
}

// Mikan lists every group, its RSS anchor and its last update in the sidebar
// before the large episode tables. Stop at the first table section only if
// the directory is valid. Otherwise read the individual group sections.
func readBangumiPage(body io.Reader, base, id string, preview bool) (bangumiPage, error) {
	if preview {
		var prefix bytes.Buffer
		tokens := html.NewTokenizer(io.TeeReader(body, &prefix))
		for {
			kind := tokens.Next()
			if kind == html.ErrorToken {
				if err := tokens.Err(); err != io.EOF {
					return bangumiPage{}, err
				}
				break
			}
			if kind != html.StartTagToken {
				continue
			}
			token := tokens.Token()
			if !beginsResources(token) {
				continue
			}
			end := prefix.Len() - len(tokens.Buffered()) - len(tokens.Raw())
			doc, err := goquery.NewDocumentFromReader(bytes.NewReader(prefix.Bytes()[:end]))
			if err != nil {
				return bangumiPage{}, err
			}
			if groups := directoryGroups(doc); len(groups) > 0 {
				detail := summaryFromDocument(doc, id, base)
				detail.ReleaseGroups = groups
				return bangumiPage{detail: detail, directoryOnly: true}, nil
			}
			break
		}
		body = io.MultiReader(&prefix, body)
	}
	return readFullBangumiPage(body, base, id)
}

func readFullBangumiPage(body io.Reader, base, id string) (bangumiPage, error) {
	doc, err := goquery.NewDocumentFromReader(body)
	if err != nil {
		return bangumiPage{}, err
	}
	detail := summaryFromDocument(doc, id, base)
	detail.ReleaseGroups = directoryGroups(doc)
	if len(detail.ReleaseGroups) == 0 {
		detail.ReleaseGroups = sectionGroups(doc)
	}
	if detail.Name == "" && len(detail.ReleaseGroups) == 0 {
		return bangumiPage{}, errors.New("missing anime and group directory")
	}
	detail.Resources = []discovery.ResourceCandidate{}
	expand := make(map[string]int)
	sections := doc.Find(".yz-gsec")
	for i := range sections.Length() {
		section := sections.Eq(i)
		group := sectionGroupID(section)
		table := section.Find("table.yz-table")
		detail.Resources = append(detail.Resources, parseResourceCandidates(table, group)...)
		link := section.Find(".js-more-episodes")
		if link.Length() == 0 {
			continue
		}
		take, err := strconv.Atoi(link.AttrOr("data-take", ""))
		if err != nil || take <= 0 || !numericID.MatchString(group) ||
			table.Length() != 1 || section.AttrOr("data-subtitle-group-id", "") != group {
			return bangumiPage{}, errors.New("invalid Mikan episode table link")
		}
		expand[group] = take
	}
	return bangumiPage{detail: detail, expand: expand}, nil
}

func beginsResources(token html.Token) bool {
	if token.Data != "section" {
		return false
	}
	for _, attr := range token.Attr {
		if attr.Key == "class" {
			return slices.Contains(strings.Fields(attr.Val), "yz-gsec")
		}
	}
	return false
}

func directoryGroups(doc *goquery.Document) []discovery.ReleaseGroupCandidate {
	items := doc.Find(".yz-gnav__item")
	groups := make([]discovery.ReleaseGroupCandidate, 0, items.Length())
	seen := make(map[string]bool)
	for i := range items.Length() {
		item := items.Eq(i)
		anchor, ok := strings.CutPrefix(item.AttrOr("href", ""), "#")
		name := cleanText(item.Find("span").First().Text())
		if !ok || !numericID.MatchString(anchor) || name == "" {
			return nil
		}
		if seen[anchor] {
			continue
		}
		seen[anchor] = true
		group := discovery.ReleaseGroupCandidate{MikanSubgroupID: anchor, Name: name}
		group.UpdatedAt = groupUpdateDate(item.Find("time").First())
		groups = append(groups, group)
	}
	return groups
}

func groupUpdateDate(stamp *goquery.Selection) string {
	// Mikan omits the year from the visible text for current-year dates.
	for _, raw := range []string{stamp.AttrOr("title", ""), stamp.Text()} {
		if date, err := time.Parse("2006/1/2", strings.TrimSpace(raw)); err == nil {
			return date.Format(time.DateOnly)
		}
	}
	return ""
}

func (s *Service) GetBangumiPreview(ctx context.Context, id string) (discovery.BangumiDetail, error) {
	page, err := s.page(ctx, s.currentBaseURL(), id, true)
	if err != nil {
		return discovery.BangumiDetail{}, err
	}
	page.detail.Resources = []discovery.ResourceCandidate{}
	return s.withSubscriptions(ctx, page.detail)
}

func (s *Service) withSubscriptions(ctx context.Context, detail discovery.BangumiDetail) (discovery.BangumiDetail, error) {
	index, err := discovery.LoadSubscriptions(ctx, s.subscriptions, normalizeRSSKey)
	if err != nil {
		return discovery.BangumiDetail{}, err
	}
	detail.ReleaseGroups = index.EnrichReleaseGroups(detail.MikanBangumiID, detail.ReleaseGroups)
	return detail, nil
}

// GetBangumiDetail preserves the complete resource list for existing clients.
// Only the interactive catalog uses the lightweight preview.
func (s *Service) GetBangumiDetail(ctx context.Context, id string) (discovery.BangumiDetail, error) {
	base := s.currentBaseURL()
	page, err := s.page(ctx, base, id, false)
	if err != nil {
		return discovery.BangumiDetail{}, err
	}
	if len(page.expand) == 0 {
		return s.withSubscriptions(ctx, page.detail)
	}
	workers, workCtx := errgroup.WithContext(ctx)
	workers.SetLimit(3)
	expanded := make(map[string]*discovery.GroupResources, len(page.expand))
	for group, firstTake := range page.expand {
		result := &discovery.GroupResources{}
		expanded[group] = result
		workers.Go(func() error {
			take := firstTake
			for {
				table, err := s.episodeTable(workCtx, base, id, group, take)
				if err != nil {
					return err
				}
				if table.NextTake == 0 {
					*result = table
					return nil
				}
				take = table.NextTake
			}
		})
	}
	if err := workers.Wait(); err != nil {
		return discovery.BangumiDetail{}, err
	}
	detail := page.detail
	detail.Resources = make([]discovery.ResourceCandidate, 0, len(page.detail.Resources))
	for _, item := range page.detail.Resources {
		group := item.MikanSubgroupID
		if rows, ok := expanded[group]; ok {
			detail.Resources = append(detail.Resources, rows.Resources...)
			rows.Resources = nil
		} else {
			detail.Resources = append(detail.Resources, item)
		}
	}
	return s.withSubscriptions(ctx, detail)
}
