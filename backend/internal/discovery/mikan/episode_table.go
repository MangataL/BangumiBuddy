package mikan

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/PuerkitoBio/goquery"
)

func (s *Service) expandEpisodeTable(ctx context.Context, baseURL, bangumiID string, link *goquery.Selection) error {
	original := link.PrevAllFiltered(".episode-table").First()
	groupID := link.AttrOr("data-subtitlegroupid", "")
	take, err := strconv.Atoi(link.AttrOr("data-take", ""))
	if err != nil || take <= 0 || groupID == "" ||
		original.Length() != 1 || pickResourceSubgroupID(original) != groupID {
		return fmt.Errorf("蜜柑番剧 %s 的字幕组资源展开链接无效", bangumiID)
	}

	for {
		table, err := s.fetchEpisodeTable(ctx, baseURL, bangumiID, groupID, take)
		if err != nil {
			return err
		}
		// Each full response prompts Mikan to request the same prefix plus 50 more rows.
		if table.Find("tbody > tr").Length() == take {
			take += 50
			continue
		}
		original.ReplaceWithSelection(table.SetAttr("data-subgroupid", groupID))
		return nil
	}
}

func (s *Service) fetchEpisodeTable(ctx context.Context, baseURL, bangumiID, groupID string, take int) (*goquery.Selection, error) {
	body, err := s.get(ctx, baseURL, "/Home/ExpandEpisodeTable", url.Values{
		"bangumiId":       {bangumiID},
		"subtitleGroupId": {groupID},
		"take":            {strconv.Itoa(take)},
	})
	if err != nil {
		return nil, err
	}
	defer body.Close()
	doc, err := goquery.NewDocumentFromReader(body)
	if err != nil {
		return nil, err
	}
	table := doc.Find(".episode-table")
	if table.Length() != 1 || table.Find("tbody").Length() != 1 {
		return nil, fmt.Errorf("蜜柑番剧 %s 字幕组 %s 缺少资源表", bangumiID, groupID)
	}
	return table, nil
}
