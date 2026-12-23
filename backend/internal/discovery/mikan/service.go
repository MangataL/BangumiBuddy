package mikan

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/network"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

const (
	defaultBatchConcurrency     = 3
	maxBatchReleaseGroupEntries = 30
	site                        = "蜜柑计划"
)

var numericID = regexp.MustCompile(`^[0-9]+$`)

type Service struct {
	mu            sync.RWMutex
	baseURL       string
	network       network.HTTPClientProvider
	subscriptions discovery.SubscriptionLister
	seasons       *discovery.Cache[[]discovery.BangumiCandidate]
	searches      *discovery.Cache[discovery.SearchResp]
	previews      *discovery.Cache[bangumiPage]
	pages         *discovery.Cache[bangumiPage]
	tables        *discovery.Cache[discovery.GroupResources]
	batchSlots    chan struct{}
	tableSlots    chan struct{}
}

func New(config discovery.Config, subscriptions discovery.SubscriptionLister, provider network.HTTPClientProvider) *Service {
	return &Service{
		baseURL:       normalizeBaseURL(config.MikanHost),
		network:       provider,
		subscriptions: subscriptions,
		seasons:       discovery.NewCache[[]discovery.BangumiCandidate](32, 15*time.Minute),
		searches:      discovery.NewCache[discovery.SearchResp](32, 3*time.Minute),
		previews:      discovery.NewCache[bangumiPage](256, 5*time.Minute),
		pages:         discovery.NewCache[bangumiPage](32, 5*time.Minute),
		tables:        discovery.NewCache[discovery.GroupResources](128, 5*time.Minute),
		batchSlots:    make(chan struct{}, defaultBatchConcurrency),
		tableSlots:    make(chan struct{}, 4),
	}
}

func (s *Service) Reload(config interface{}) error {
	cfg, ok := config.(*discovery.Config)
	if !ok {
		return errs.NewBadRequest("invalid discovery config")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.baseURL = normalizeBaseURL(cfg.MikanHost)
	s.seasons.Purge()
	s.searches.Purge()
	s.previews.Purge()
	s.pages.Purge()
	s.tables.Purge()
	return nil
}

func (s *Service) currentBaseURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.baseURL
}

func (s *Service) ListBangumis(ctx context.Context, req discovery.ListBangumiReq) ([]discovery.BangumiCandidate, error) {
	if req.Year <= 0 || req.Season == "" {
		return nil, errs.NewBadRequest("年份和季度不能为空")
	}
	base := s.currentBaseURL()
	query := url.Values{"year": {fmt.Sprint(req.Year)}, "seasonStr": {seasonLabel(req.Season)}}
	items, err := s.seasons.Load(ctx, base+"?"+query.Encode(), req.Refresh, func(ctx context.Context) ([]discovery.BangumiCandidate, error) {
		return network.ReadPage(ctx, s.network, site, base, "/Home/BangumiCoverFlowByDayOfWeek", query, func(body io.Reader) ([]discovery.BangumiCandidate, error) {
			return parseSeasonDocument(body, base)
		})
	})
	if err != nil {
		return nil, err
	}
	index, err := discovery.LoadSubscriptions(ctx, s.subscriptions, normalizeRSSKey)
	if err != nil {
		return nil, err
	}
	return index.EnrichCandidates(items), nil
}

func (s *Service) Search(ctx context.Context, req discovery.SearchReq) (discovery.SearchResp, error) {
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return discovery.SearchResp{}, errs.NewBadRequest("搜索关键词不能为空")
	}
	base := s.currentBaseURL()
	result, err := s.searches.Load(ctx, base+"\x00"+q, req.Refresh, func(ctx context.Context) (discovery.SearchResp, error) {
		return network.ReadPage(ctx, s.network, site, base, "/Home/Search", url.Values{"searchstr": {q}}, func(body io.Reader) (discovery.SearchResp, error) {
			return parseSearchDocument(body, base)
		})
	})
	if err != nil {
		return discovery.SearchResp{}, err
	}
	index, err := discovery.LoadSubscriptions(ctx, s.subscriptions, normalizeRSSKey)
	if err != nil {
		return discovery.SearchResp{}, err
	}
	result.Bangumis = index.EnrichCandidates(result.Bangumis)
	// Only fill missing metadata if the user has already visited this anime.
	for i := range result.Bangumis {
		item := &result.Bangumis[i]
		if page, ok := s.cachedPage(base, item.MikanBangumiID); ok {
			item.AirStartDate = cmp.Or(item.AirStartDate, page.detail.AirStartDate)
			item.PosterURL = cmp.Or(item.PosterURL, page.detail.PosterURL)
		}
	}
	return result.Paginated(req), nil
}

func (s *Service) BatchReleaseGroups(ctx context.Context, req discovery.BatchReleaseGroupsReq) (discovery.BatchReleaseGroupsResp, error) {
	ids, err := normalizeBatchBangumiIDs(req.BangumiIDs)
	if err != nil {
		return discovery.BatchReleaseGroupsResp{}, err
	}
	index, err := discovery.LoadSubscriptions(ctx, s.subscriptions, normalizeRSSKey)
	if err != nil {
		return discovery.BatchReleaseGroupsResp{}, err
	}

	base := s.currentBaseURL()
	results := make([]discovery.ReleaseGroupSummary, len(ids))
	failures := make([]error, len(ids))
	var workers sync.WaitGroup
	for i, id := range ids {
		if ctx.Err() != nil {
			break
		}
		workers.Go(func() {
			// Queue only batch work. A clicked title can always start its own
			// request or join an already running fetch for that title.
			select {
			case s.batchSlots <- struct{}{}:
				defer func() { <-s.batchSlots }()
			case <-ctx.Done():
				return
			}
			page, err := s.page(ctx, base, id, true)
			if err != nil {
				failures[i] = err
				return
			}
			results[i] = discovery.ReleaseGroupSummary{
				MikanBangumiID: id,
				ReleaseGroups:  index.EnrichReleaseGroups(id, page.detail.ReleaseGroups),
			}
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return discovery.BatchReleaseGroupsResp{}, err
	}
	resp := discovery.BatchReleaseGroupsResp{
		Items:    make([]discovery.ReleaseGroupSummary, 0, len(ids)),
		Failures: []discovery.ReleaseGroupSummaryFailure{},
	}
	for i, failure := range failures {
		if failure != nil {
			resp.Failures = append(resp.Failures, discovery.ReleaseGroupSummaryFailure{MikanBangumiID: ids[i], Message: failure.Error()})
		} else {
			resp.Items = append(resp.Items, results[i])
		}
	}
	return resp, nil
}

func (s *Service) BuildRSSLink(bangumiID, subgroupID string) (string, error) {
	bangumiID = strings.TrimSpace(bangumiID)
	subgroupID = strings.TrimSpace(subgroupID)
	if !numericID.MatchString(bangumiID) || !numericID.MatchString(subgroupID) {
		return "", errs.NewBadRequest("蜜柑番剧和字幕组 ID 必须是数字")
	}
	return buildRSSLink(s.currentBaseURL(), bangumiID, subgroupID), nil
}

func (s *Service) BuildCandidateRSS(req discovery.CandidateRSSReq) (string, error) {
	return s.BuildRSSLink(req.MikanBangumiID, req.MikanSubgroupID)
}

func normalizeBatchBangumiIDs(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, errs.NewBadRequest("至少需要一个蜜柑番剧ID")
	}
	if len(ids) > maxBatchReleaseGroupEntries {
		return nil, errs.NewBadRequest("单次最多加载30部番剧的字幕组")
	}
	seen := make(map[string]bool, len(ids))
	result := make([]string, 0, len(ids))
	for _, value := range ids {
		id := strings.TrimSpace(value)
		if !numericID.MatchString(id) {
			return nil, errs.NewBadRequest("蜜柑番剧 ID 必须是数字")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		result = append(result, id)
	}
	return result, nil
}

func seasonLabel(season discovery.Season) string {
	switch season {
	case discovery.SeasonWinter:
		return "冬"
	case discovery.SeasonSpring:
		return "春"
	case discovery.SeasonSummer:
		return "夏"
	case discovery.SeasonFall:
		return "秋"
	default:
		return string(season)
	}
}

func normalizeBaseURL(host string) string {
	mikanHost := strings.Trim(strings.TrimSpace(host), "/")
	if mikanHost == "" {
		mikanHost = discovery.DefaultMikanHost
	}
	return "https://" + mikanHost
}
