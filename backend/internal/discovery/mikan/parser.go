package mikan

import (
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
)

func parseSearchDocument(reader io.Reader, baseURL string) (discovery.SearchResp, error) {
	doc, err := goquery.NewDocumentFromReader(reader)
	if err != nil {
		return discovery.SearchResp{}, err
	}
	return discovery.SearchResp{
		Bangumis:  parseBangumiCandidates(doc, baseURL),
		Resources: parseResourceCandidates(doc.Find("table.yz-table"), ""),
	}, nil
}

func parseSeasonDocument(reader io.Reader, baseURL string) ([]discovery.BangumiCandidate, error) {
	doc, err := goquery.NewDocumentFromReader(reader)
	if err != nil {
		return nil, err
	}
	return parseBangumiCandidates(doc, baseURL), nil
}

func parseBangumiCandidates(doc *goquery.Document, baseURL string) []discovery.BangumiCandidate {
	seen := map[string]bool{}
	candidates := make([]discovery.BangumiCandidate, 0)
	doc.Find(".yz-card[data-bangumi-id]").Each(func(_ int, card *goquery.Selection) {
		id := card.AttrOr("data-bangumi-id", "")
		name := cleanText(card.Find(".yz-card__title").First().Text())
		if !numericID.MatchString(id) || seen[id] || name == "" {
			return
		}
		seen[id] = true
		weekday, err := strconv.Atoi(card.Closest(".yz-dow").AttrOr("data-dayofweek", ""))
		if err != nil || weekday < 0 || weekday > int(discovery.WeekdayOther) {
			weekday = int(discovery.WeekdayOther)
		}
		candidates = append(candidates, discovery.BangumiCandidate{
			MikanBangumiID:          id,
			Name:                    name,
			PosterURL:               absoluteMikanURL(card.Find(".yz-poster img").AttrOr("src", ""), baseURL),
			Weekday:                 time.Weekday(weekday),
			ReleaseGroupsKnownEmpty: card.HasClass("yz-card--none"),
		})
	})
	return candidates
}

func summaryFromDocument(doc *goquery.Document, bangumiID, baseURL string) discovery.BangumiDetail {
	poster := doc.Find(".yz-banner__poster, .yz-mbanner__poster").AttrOr("src", "")
	detail := discovery.BangumiDetail{
		MikanBangumiID: bangumiID,
		Name:           cleanText(doc.Find("h1.yz-t-title").First().Text()),
		PosterURL:      absoluteMikanURL(poster, baseURL),
		Overview:       cleanText(doc.Find(".yz-banner__desc, .yz-mbangumi__desc").First().Text()),
	}
	meta := doc.Find(".yz-banner__meta, .yz-mbanner__meta").First()
	meta.ChildrenFiltered("span").Each(func(_ int, field *goquery.Selection) {
		value := strings.Join(strings.Fields(field.Text()), "")
		if date, ok := strings.CutSuffix(value, "开播"); ok {
			if start, err := time.Parse("2006年1月2日", date); err == nil {
				detail.AirStartDate = start.Format(time.DateOnly)
			}
		}
		if strings.HasPrefix(value, "共") && strings.HasSuffix(value, "集") {
			detail.EpisodeTotalText = strings.TrimSuffix(strings.TrimPrefix(value, "共"), "集")
		}
	})
	return detail
}

// PublishGroup links identify the publisher, not the RSS group.
func sectionGroupID(section *goquery.Selection) string {
	if key, ok := normalizeRSSKey(section.Find(".yz-gsec__rss").AttrOr("href", "")); ok {
		return key.SubgroupID
	}
	return section.AttrOr("data-subtitle-group-id", "")
}

func sectionGroups(doc *goquery.Document) []discovery.ReleaseGroupCandidate {
	groups := make([]discovery.ReleaseGroupCandidate, 0)
	seen := map[string]bool{}
	doc.Find(".yz-gsec").Each(func(_ int, section *goquery.Selection) {
		id := sectionGroupID(section)
		title := section.Find(".yz-gsec__title").First()
		if button := title.ChildrenFiltered("button").First(); button.Length() > 0 {
			title = button
		}
		name := cleanText(title.Text())
		if !numericID.MatchString(id) || seen[id] || name == "" {
			return
		}
		seen[id] = true
		groups = append(groups, discovery.ReleaseGroupCandidate{MikanSubgroupID: id, Name: name})
	})
	return groups
}

var releaseGroupPat = regexp.MustCompile(`^[\[【]([^\]】]+)[\]】]`)

// The mobile list duplicates the desktop table. Read each table row once.
func parseResourceCandidates(tables *goquery.Selection, groupID string) []discovery.ResourceCandidate {
	resources := make([]discovery.ResourceCandidate, 0)
	tables.Find("tbody > tr[data-magnet^='magnet:']").Each(func(_ int, row *goquery.Selection) {
		title := cleanText(row.Find(".yz-table__name").First().Text())
		if title == "" {
			return
		}
		resource := discovery.ResourceCandidate{
			Title:                 title,
			MikanSubgroupID:       row.AttrOr("data-subtitle-group-id", groupID),
			MagnetLink:            row.AttrOr("data-magnet", ""),
			Size:                  cleanText(row.Find(".yz-table__size").Text()),
			SuggestedDownloadType: discovery.SuggestDownloadType(title),
		}
		if matches := releaseGroupPat.FindStringSubmatch(title); len(matches) > 1 {
			resource.ReleaseGroup = matches[1]
		}
		raw := cleanText(row.Find(".yz-table__time").Text())
		if published, err := time.ParseInLocation("2006/1/2 15:04", raw, time.Local); err == nil {
			resource.PublishedAt = &published
		}
		resources = append(resources, resource)
	})
	return resources
}

func absoluteMikanURL(raw, baseURL string) string {
	if raw == "" {
		return ""
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	resolved, err := base.Parse(raw)
	if err != nil {
		return ""
	}
	return resolved.String()
}

func cleanText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
