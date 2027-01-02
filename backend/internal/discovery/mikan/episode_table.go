package mikan

import (
	"context"
	"errors"
	"io"
	"net/url"
	"strconv"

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
		take = initialTake
	}
	return s.episodeTable(ctx, base, id, groupID, take)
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
			table := doc.Find("table.yz-table")
			if table.Length() != 1 || table.Find("tbody").Length() != 1 {
				return discovery.GroupResources{}, errors.New("missing Mikan episode table")
			}
			page := discovery.GroupResources{Resources: parseResourceCandidates(table, groupID)}
			// Mikan returns an increasing prefix, never a disjoint next page.
			if table.Find("tbody > tr").Length() == take && take < 5000 {
				page.NextTake = min(take+50, 5000)
			}
			return page, nil
		})
	})
}
