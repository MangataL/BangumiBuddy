package mikan

import (
	"context"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/network"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

const initialTake = 65

func (s *Service) GetGroupResources(ctx context.Context, id, groupID string, take int) (discovery.GroupResources, error) {
	if !numericID.MatchString(id) || !numericID.MatchString(groupID) || take < 0 {
		return discovery.GroupResources{}, errs.NewBadRequest("蜜柑番剧、字幕组或资源条数无效")
	}
	base := s.currentBaseURL()
	if take == 0 {
		// If the full page is already available, keep its rows visible even
		// on mirrors that don't implement ExpandEpisodeTable.
		if page, ok := s.cachedPage(base, id); ok && !page.directoryOnly {
			rows := rowsForGroup(page.detail, groupID)
			if len(rows) > 0 {
				return discovery.GroupResources{Resources: rows, NextTake: page.expand[groupID]}, nil
			}
		}
		take = initialTake
	}
	return s.episodeTable(ctx, base, id, groupID, take)
}

var groupPunctuation = regexp.MustCompile(`[\s【】（）·・&＆+\[\]()]+`)

// Older mirrors may omit table group IDs. Use the title credit only for
// such rows, never to override an explicit ID (including co-releases).
func rowsForGroup(detail discovery.BangumiDetail, id string) []discovery.ResourceCandidate {
	normalize := func(name string) string {
		return strings.ToLower(groupPunctuation.ReplaceAllString(name, ""))
	}
	var name string
	for _, group := range detail.ReleaseGroups {
		if group.MikanSubgroupID == id {
			name = normalize(group.Name)
			break
		}
	}
	rows := []discovery.ResourceCandidate{}
	for _, row := range detail.Resources {
		if row.MikanSubgroupID == "" && name != "" {
			credit := normalize(row.ReleaseGroup)
			if credit != "" && (strings.Contains(credit, name) || strings.Contains(name, credit)) {
				row.MikanSubgroupID = id
			}
		}
		if row.MikanSubgroupID == id {
			rows = append(rows, row)
		}
	}
	return rows
}

func (s *Service) episodeTable(ctx context.Context, base, id, groupID string, take int) (discovery.GroupResources, error) {
	if take <= 0 || take > 5000 {
		return discovery.GroupResources{}, errs.NewBadRequest("请求的资源条数超出范围")
	}
	query := url.Values{
		"bangumiId":       {id},
		"subtitleGroupId": {groupID},
		"take":            {strconv.Itoa(take)},
	}
	return s.tables.Load(ctx, base+"?"+query.Encode(), false, func(ctx context.Context) (discovery.GroupResources, error) {
		select {
		case s.tableSlots <- struct{}{}:
			defer func() { <-s.tableSlots }()
		case <-ctx.Done():
			return discovery.GroupResources{}, ctx.Err()
		}
		return network.ReadPage(ctx, s.network, site, base, "/Home/ExpandEpisodeTable", query, func(body io.Reader) (discovery.GroupResources, error) {
			doc, err := goquery.NewDocumentFromReader(body)
			if err != nil {
				return discovery.GroupResources{}, err
			}
			table := doc.Find(".episode-table")
			if table.Length() != 1 || table.Find("tbody").Length() != 1 {
				return discovery.GroupResources{}, errors.New("missing Mikan episode table")
			}
			table.SetAttr("data-subgroupid", groupID)
			page := discovery.GroupResources{Resources: parseResourceCandidates(doc)}
			// Mikan returns an increasing prefix, never a disjoint next page.
			if table.Find("tbody > tr").Length() == take && take < 5000 {
				page.NextTake = min(take+50, 5000)
			}
			return page, nil
		})
	})
}
