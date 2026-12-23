package discovery

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/MangataL/BangumiBuddy/internal/subscriber"
)

type SubscriptionLister interface {
	List(context.Context, subscriber.ListBangumiReq) ([]subscriber.Bangumi, error)
}

type RSSKey struct {
	BangumiID  string
	SubgroupID string
}

type SubscriptionIndex struct {
	counts                  map[string]int
	subscriptionIDsByRSSKey map[RSSKey]string
	maxPriorityBySubgroupID map[string]int
	maxPriorityByGroupName  map[string]int
}

func NewSubscriptionIndex(subscriptions []subscriber.Bangumi, parseKey func(string) (RSSKey, bool)) SubscriptionIndex {
	index := SubscriptionIndex{
		counts:                  make(map[string]int),
		subscriptionIDsByRSSKey: make(map[RSSKey]string, len(subscriptions)),
		maxPriorityBySubgroupID: make(map[string]int),
		maxPriorityByGroupName:  make(map[string]int),
	}
	for _, subscription := range subscriptions {
		if key, ok := parseKey(subscription.RSSLink); ok {
			if _, exists := index.subscriptionIDsByRSSKey[key]; !exists {
				index.counts[key.BangumiID]++
			}
			index.subscriptionIDsByRSSKey[key] = subscription.SubscriptionID
			recordMaxPriority(index.maxPriorityBySubgroupID, key.SubgroupID, subscription.Priority)
		}
		if name := normalizePriorityGroupName(subscription.ReleaseGroup); name != "" {
			recordMaxPriority(index.maxPriorityByGroupName, name, subscription.Priority)
		}
	}
	return index
}

func (index SubscriptionIndex) EnrichReleaseGroups(
	bangumiID string,
	groups []ReleaseGroupCandidate,
) []ReleaseGroupCandidate {
	result := make([]ReleaseGroupCandidate, 0, len(groups))
	for _, group := range groups {
		if id, ok := index.subscriptionIDsByRSSKey[RSSKey{
			BangumiID:  bangumiID,
			SubgroupID: cmp.Or(group.MikanSubgroupID, group.GroupSlug),
		}]; ok {
			group.Subscribed = true
			group.SubscriptionID = id
		}
		group.PreviousMaxPriority = index.previousMaxPriorityFor(group)
		result = append(result, group)
	}
	return result
}

func (index SubscriptionIndex) previousMaxPriorityFor(
	group ReleaseGroupCandidate,
) int {
	if priority, ok := index.maxPriorityBySubgroupID[cmp.Or(group.MikanSubgroupID, group.GroupSlug)]; ok {
		return priority
	}
	return index.maxPriorityByGroupName[normalizePriorityGroupName(group.Name)]
}

func recordMaxPriority(priorities map[string]int, key string, priority int) {
	current, exists := priorities[key]
	if !exists || priority > current {
		priorities[key] = priority
	}
}

var groupNameReplacer = strings.NewReplacer(
	" ", "",
	"\t", "",
	"\n", "",
	"【", "",
	"】", "",
	"[", "",
	"]", "",
	"(", "",
	")", "",
	"（", "",
	"）", "",
)

func normalizePriorityGroupName(name string) string {
	return strings.ToLower(groupNameReplacer.Replace(strings.TrimSpace(name)))
}

func LoadSubscriptions(ctx context.Context, lister SubscriptionLister, parseKey func(string) (RSSKey, bool)) (SubscriptionIndex, error) {
	items, err := lister.List(ctx, subscriber.ListBangumiReq{DiscoveryOnly: true})
	if err != nil {
		return SubscriptionIndex{}, err
	}
	return NewSubscriptionIndex(items, parseKey), nil
}

func (index SubscriptionIndex) EnrichCandidates(items []BangumiCandidate) []BangumiCandidate {
	result := slices.Clone(items)
	for i, item := range result {
		result[i].SubscribedGroupCount = index.counts[cmp.Or(item.MikanBangumiID, item.BgmID)]
	}
	return result
}
