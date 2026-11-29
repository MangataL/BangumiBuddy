package washer

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/episode"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
)

type parsedCandidateTorrent struct {
	torrent    downloader.Torrent
	sub        subscriber.Bangumi
	episodes   []int
	collection bool
}

type versionWashScope struct {
	subscription    subscriber.Bangumi
	excludeHash     string
	triggerEpisodes map[int]struct{}
}

type originOwnerKey struct {
	subscriptionID string
	originPath     string
}

type originTorrentEntry struct {
	torrent   downloader.Torrent
	ambiguous bool
}

func compareTorrentTime(newer, older downloader.Torrent) (strictlyNewer bool, timeBasis string, newTime, oldTime time.Time) {
	if newer.RSSPublishedAt != nil && !newer.RSSPublishedAt.IsZero() &&
		older.RSSPublishedAt != nil && !older.RSSPublishedAt.IsZero() {
		return newer.RSSPublishedAt.After(*older.RSSPublishedAt), TimeBasisRSSPublishedAt, *newer.RSSPublishedAt, *older.RSSPublishedAt
	}
	return newer.CreatedAt.After(older.CreatedAt), TimeBasisCreatedAt, newer.CreatedAt, older.CreatedAt
}

func formatGroupLabel(sub subscriber.Bangumi) string {
	name := sub.ReleaseGroup
	if name == "" {
		name = sub.SubscriptionID
	}
	return fmt.Sprintf("%s (优先级:%d)", name, sub.Priority)
}

func buildTorrentByOrigin(torrents []downloader.Torrent) map[originOwnerKey]originTorrentEntry {
	byOrigin := make(map[originOwnerKey]originTorrentEntry)
	for _, t := range torrents {
		for _, f := range t.FileNames {
			if f == "" {
				continue
			}
			key := originOwnerKey{
				subscriptionID: t.SubscriptionID,
				originPath:     filepath.Clean(filepath.Join(t.Path, f)),
			}
			existing, exists := byOrigin[key]
			if !exists {
				byOrigin[key] = originTorrentEntry{torrent: t}
				continue
			}
			if existing.torrent.Hash != t.Hash {
				existing.ambiguous = true
				byOrigin[key] = existing
			}
		}
	}
	return byOrigin
}

func defaultFileAccessible(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func extractTorrentEpisodeSet(
	ctx context.Context,
	parser bangumifile.Parser,
	sub subscriber.Bangumi,
	torrent downloader.Torrent,
) map[int]struct{} {
	parsedFiles, _ := episode.ParseTorrentMediaFiles(ctx, parser, sub, torrent)
	epSet := make(map[int]struct{}, len(parsedFiles))
	for _, pf := range parsedFiles {
		for _, ep := range pf.AllEpisodes() {
			if ep > 0 {
				epSet[ep] = struct{}{}
			}
		}
	}
	return epSet
}

func episodesIntersect(episodes []int, set map[int]struct{}) bool {
	for _, ep := range episodes {
		if _, ok := set[ep]; ok {
			return true
		}
	}
	return false
}

func hasOriginInIndex(torrent downloader.Torrent, activeByOrigin map[string]transfer.FileTransferred) bool {
	for _, f := range torrent.FileNames {
		if f == "" {
			continue
		}
		origin := filepath.Clean(filepath.Join(torrent.Path, f))
		if _, ok := activeByOrigin[origin]; ok {
			return true
		}
	}
	return false
}

func validateParsedFile(
	pf episode.ParsedTorrentFile,
	season int,
	activeByOrigin map[string]transfer.FileTransferred,
) bool {
	if pf.FromTorrentName || pf.AmbiguousEpisodes {
		return false
	}
	if pf.HasExplicitSeason && pf.Season != season {
		return false
	}
	_, active := activeByOrigin[pf.OriginPath]
	return !active
}

func addFileEpisodes(epSet map[int]struct{}, fileEps []int) bool {
	if len(fileEps) == 0 {
		return false
	}
	for _, ep := range fileEps {
		if ep <= 0 {
			return false
		}
		if _, dup := epSet[ep]; dup {
			return false
		}
		epSet[ep] = struct{}{}
	}
	return true
}

func collectStrictEpisodes(
	parsedFiles []episode.ParsedTorrentFile,
	season int,
	activeByOrigin map[string]transfer.FileTransferred,
) ([]int, bool) {
	epSet := make(map[int]struct{}, len(parsedFiles))
	for _, pf := range parsedFiles {
		if !validateParsedFile(pf, season, activeByOrigin) {
			return nil, false
		}
		if !addFileEpisodes(epSet, pf.AllEpisodes()) {
			return nil, false
		}
	}
	episodes := make([]int, 0, len(epSet))
	for ep := range epSet {
		episodes = append(episodes, ep)
	}
	slices.Sort(episodes)
	return episodes, true
}

func parseStrictCandidate(
	ctx context.Context,
	parser bangumifile.Parser,
	sub subscriber.Bangumi,
	torrent downloader.Torrent,
	activeByOrigin map[string]transfer.FileTransferred,
) (parsedCandidateTorrent, bool) {
	if torrent.SubscriptionID == "" || torrent.Status != downloader.TorrentStatusTransferred {
		return parsedCandidateTorrent{}, false
	}
	if hasOriginInIndex(torrent, activeByOrigin) {
		return parsedCandidateTorrent{}, false
	}

	parsedFiles, mediaFileCount := episode.ParseTorrentMediaFiles(ctx, parser, sub, torrent)
	if mediaFileCount == 0 || len(parsedFiles) == 0 {
		return parsedCandidateTorrent{}, false
	}

	episodes, ok := collectStrictEpisodes(parsedFiles, sub.Season, activeByOrigin)
	if !ok {
		return parsedCandidateTorrent{}, false
	}

	return parsedCandidateTorrent{
		torrent:    torrent,
		sub:        sub,
		episodes:   episodes,
		collection: episode.IsCollection(torrent.Name) || mediaFileCount > 1 || len(episodes) > 1,
	}, true
}

func subDisplayGroup(sub subscriber.Bangumi) string {
	if sub.ReleaseGroup != "" {
		return sub.ReleaseGroup
	}
	return sub.SubscriptionID
}

func indexSubsByID(subs []subscriber.Bangumi) map[string]subscriber.Bangumi {
	subByID := make(map[string]subscriber.Bangumi, len(subs))
	for _, sub := range subs {
		subByID[sub.SubscriptionID] = sub
	}
	return subByID
}

func lookupUnambiguousTorrent(
	torrentByOrigin map[originOwnerKey]originTorrentEntry,
	tf transfer.FileTransferred,
) (downloader.Torrent, bool) {
	entry, ok := torrentByOrigin[originOwnerKey{
		subscriptionID: tf.SubscriptionID,
		originPath:     filepath.Clean(tf.OriginFile),
	}]
	if !ok || entry.ambiguous {
		return downloader.Torrent{}, false
	}
	return entry.torrent, true
}

func isPriorityCandidateSub(
	t downloader.Torrent,
	tSub subscriber.Bangumi,
	triggerTorrent downloader.Torrent,
	triggerSub subscriber.Bangumi,
	triggerGroupKey string,
	auto bool,
) bool {
	if t.Hash == triggerTorrent.Hash {
		return auto
	}
	return episode.ReleaseGroupKey(tSub) != triggerGroupKey && tSub.Priority < triggerSub.Priority
}

type priorityReplacement struct {
	repTorrent downloader.Torrent
	repGroup   string
	hasRep     bool
	groups     []string
}

func (r *priorityReplacement) record(groupName string, activeTorrent *downloader.Torrent) {
	if activeTorrent == nil {
		if !r.hasRep {
			r.repGroup = groupName
		}
		return
	}
	at := *activeTorrent
	isLater := !r.hasRep || at.CreatedAt.After(r.repTorrent.CreatedAt) ||
		(at.CreatedAt.Equal(r.repTorrent.CreatedAt) && at.Hash < r.repTorrent.Hash)
	if isLater {
		r.repTorrent = at
		r.repGroup = groupName
		r.hasRep = true
	}
}

func matchPriorityEpisode(
	ep int,
	tSub subscriber.Bangumi,
	tGroupKey string,
	subByID map[string]subscriber.Bangumi,
	activeByNewFileID map[string]transfer.FileTransferred,
	torrentByOrigin map[originOwnerKey]originTorrentEntry,
	fileAccessible func(string) bool,
) (string, *downloader.Torrent, bool) {
	tf, ok := activeByNewFileID[episode.MakeNewFileID(tSub.Name, tSub.Season, ep)]
	if !ok || tf.NewFile == "" || !fileAccessible(tf.NewFile) {
		return "", nil, false
	}
	activeSub, ok := subByID[tf.SubscriptionID]
	if !ok || activeSub.Season != tSub.Season ||
		episode.ReleaseGroupKey(activeSub) == tGroupKey ||
		activeSub.Priority <= tSub.Priority {
		return "", nil, false
	}
	var activeTorrent *downloader.Torrent
	if at, found := lookupUnambiguousTorrent(torrentByOrigin, tf); found {
		activeTorrent = &at
	}
	return subDisplayGroup(activeSub), activeTorrent, true
}

func findPriorityReplacement(
	cand parsedCandidateTorrent,
	subByID map[string]subscriber.Bangumi,
	activeByNewFileID map[string]transfer.FileTransferred,
	torrentByOrigin map[originOwnerKey]originTorrentEntry,
	fileAccessible func(string) bool,
) (priorityReplacement, bool) {
	tGroupKey := episode.ReleaseGroupKey(cand.sub)
	groupSet := make(map[string]struct{})
	var rep priorityReplacement
	for _, ep := range cand.episodes {
		groupName, activeTorrent, ok := matchPriorityEpisode(
			ep, cand.sub, tGroupKey, subByID, activeByNewFileID, torrentByOrigin, fileAccessible,
		)
		if !ok {
			return priorityReplacement{}, false
		}
		groupSet[groupName] = struct{}{}
		rep.record(groupName, activeTorrent)
	}
	rep.groups = sortedMapKeys(groupSet)
	return rep, true
}

func sortedMapKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func buildPriorityTarget(cand parsedCandidateTorrent, rep priorityReplacement) WashTorrentTarget {
	target := WashTorrentTarget{
		Hash:            cand.torrent.Hash,
		SubscriptionID:  cand.torrent.SubscriptionID,
		BangumiName:     cand.sub.Name,
		Season:          cand.sub.Season,
		ReleaseGroup:    cand.sub.ReleaseGroup,
		Priority:        cand.sub.Priority,
		TorrentName:     cand.torrent.Name,
		RSSGUID:         cand.torrent.RSSGUID,
		Episodes:        cand.episodes,
		Collection:      cand.collection,
		OldTime:         cand.torrent.CreatedAt,
		ReplacedByGroup: rep.repGroup,
		Reason:          fmt.Sprintf("已被更高优先级字幕组(%s)覆盖", strings.Join(rep.groups, "、")),
	}
	if rep.hasRep {
		target.ReplacedByHash = rep.repTorrent.Hash
		target.ReplacedByName = rep.repTorrent.Name
		target.ReplacedByTime = rep.repTorrent.CreatedAt
	}
	return target
}

func collectPriorityTargets(
	ctx context.Context,
	parser bangumifile.Parser,
	subs []subscriber.Bangumi,
	torrents []downloader.Torrent,
	transferredFiles []transfer.FileTransferred,
	triggerTorrent downloader.Torrent,
	triggerSub subscriber.Bangumi,
	triggerEpSet map[int]struct{},
	auto bool,
	fileAccessible func(string) bool,
) []WashTorrentTarget {
	subByID := indexSubsByID(subs)
	activeByOrigin, activeByNewFileID := episode.BuildTransferIndexes(transferredFiles)
	torrentByOrigin := buildTorrentByOrigin(torrents)
	triggerGroupKey := episode.ReleaseGroupKey(triggerSub)

	targets := make([]WashTorrentTarget, 0)
	for _, t := range torrents {
		tSub, ok := subByID[t.SubscriptionID]
		if !ok || !isPriorityCandidateSub(t, tSub, triggerTorrent, triggerSub, triggerGroupKey, auto) {
			continue
		}
		cand, ok := parseStrictCandidate(ctx, parser, tSub, t, activeByOrigin)
		if !ok || !episodesIntersect(cand.episodes, triggerEpSet) {
			continue
		}
		if rep, ok := findPriorityReplacement(cand, subByID, activeByNewFileID, torrentByOrigin, fileAccessible); ok {
			targets = append(targets, buildPriorityTarget(cand, rep))
		}
	}
	return targets
}

func planPriorityEpisodeWash(
	ctx context.Context,
	parser bangumifile.Parser,
	subs []subscriber.Bangumi,
	torrents []downloader.Torrent,
	transferredFiles []transfer.FileTransferred,
	triggerTorrent downloader.Torrent,
	triggerSub subscriber.Bangumi,
	auto bool,
	fileAccessible func(string) bool,
) []WashTorrentTarget {
	if fileAccessible == nil {
		fileAccessible = defaultFileAccessible
	}
	if triggerTorrent.SubscriptionID == "" || triggerTorrent.Status != downloader.TorrentStatusTransferred {
		return make([]WashTorrentTarget, 0)
	}
	triggerEpSet := extractTorrentEpisodeSet(ctx, parser, triggerSub, triggerTorrent)
	if len(triggerEpSet) == 0 {
		return make([]WashTorrentTarget, 0)
	}

	targets := collectPriorityTargets(
		ctx, parser, subs, torrents, transferredFiles,
		triggerTorrent, triggerSub, triggerEpSet, auto, fileAccessible,
	)
	slices.SortStableFunc(targets, func(a, b WashTorrentTarget) int {
		return cmp.Or(
			cmp.Compare(a.Priority, b.Priority),
			cmp.Compare(a.OldTime.UnixNano(), b.OldTime.UnixNano()),
			cmp.Compare(a.Hash, b.Hash),
		)
	})
	return targets
}

func groupSubsBySeason(subs []subscriber.Bangumi) map[episode.SeasonKey][]subscriber.Bangumi {
	subsBySeason := make(map[episode.SeasonKey][]subscriber.Bangumi)
	for _, sub := range subs {
		key := episode.SeasonKey{Name: sub.Name, Season: sub.Season}
		subsBySeason[key] = append(subsBySeason[key], sub)
	}
	return subsBySeason
}

func seasonFileAccessibility(
	key episode.SeasonKey,
	transferredFiles []transfer.FileTransferred,
	fileAccessible func(string) bool,
) map[string]bool {
	accessibleBySub := make(map[string]bool)
	for _, tf := range transferredFiles {
		if tf.SubscriptionID == "" || tf.BangumiName != key.Name || tf.Season != key.Season {
			continue
		}
		if !accessibleBySub[tf.SubscriptionID] {
			accessibleBySub[tf.SubscriptionID] = tf.NewFile != "" && fileAccessible(tf.NewFile)
		}
	}
	return accessibleBySub
}

func allSubsStopped(groupSubs []subscriber.Bangumi) bool {
	for _, sub := range groupSubs {
		if sub.Active {
			return false
		}
	}
	return true
}

func planSeasonGroupWashTargets(
	groupSubs []subscriber.Bangumi,
	accessibleBySub map[string]bool,
) []WashSubscriptionTarget {
	activeLabelSet := make(map[string]struct{})
	var zeroSubs []subscriber.Bangumi
	for _, sub := range groupSubs {
		accessible, hasTransfer := accessibleBySub[sub.SubscriptionID]
		if !hasTransfer {
			zeroSubs = append(zeroSubs, sub)
			continue
		}
		if accessible {
			activeLabelSet[formatGroupLabel(sub)] = struct{}{}
		}
	}
	if len(activeLabelSet) == 0 || len(zeroSubs) == 0 {
		return nil
	}

	activeGroups := sortedMapKeys(activeLabelSet)
	reason := fmt.Sprintf("同季订阅均已停止，该订阅没有入库记录。媒体库仍有 %s 的文件", strings.Join(activeGroups, "、"))
	targets := make([]WashSubscriptionTarget, 0, len(zeroSubs))
	for _, sub := range zeroSubs {
		targets = append(targets, WashSubscriptionTarget{
			SubscriptionID: sub.SubscriptionID,
			BangumiName:    sub.Name,
			Season:         sub.Season,
			ReleaseGroup:   sub.ReleaseGroup,
			Priority:       sub.Priority,
			ActiveGroups:   slices.Clone(activeGroups),
			Reason:         reason,
		})
	}
	return targets
}

type versionReplacement struct {
	torrent          downloader.Torrent
	basis            string
	newTime, oldTime time.Time
}

func findVersionReplacement(
	cand parsedCandidateTorrent,
	activeByNewFileID map[string]transfer.FileTransferred,
	torrentByOrigin map[originOwnerKey]originTorrentEntry,
	fileAccessible func(string) bool,
) (versionReplacement, bool) {
	var rep versionReplacement
	for i, ep := range cand.episodes {
		tf, ok := activeByNewFileID[episode.MakeNewFileID(cand.sub.Name, cand.sub.Season, ep)]
		if !ok || tf.NewFile == "" || !fileAccessible(tf.NewFile) {
			return versionReplacement{}, false
		}
		active, ok := lookupUnambiguousTorrent(torrentByOrigin, tf)
		if !ok || active.Hash == cand.torrent.Hash {
			return versionReplacement{}, false
		}
		newer, basis, newTime, oldTime := compareTorrentTime(active, cand.torrent)
		if !newer {
			return versionReplacement{}, false
		}
		if i == 0 || newTime.After(rep.newTime) || (newTime.Equal(rep.newTime) && active.Hash < rep.torrent.Hash) {
			rep = versionReplacement{torrent: active, basis: basis, newTime: newTime, oldTime: oldTime}
		}
	}
	return rep, len(cand.episodes) > 0
}

func planSubscriptionVersionTargets(
	ctx context.Context,
	parser bangumifile.Parser,
	sub subscriber.Bangumi,
	torrents []downloader.Torrent,
	files []transfer.FileTransferred,
	scope *versionWashScope,
	fileAccessible func(string) bool,
) []WashTorrentTarget {
	activeByOrigin, activeByNewFileID := episode.BuildTransferIndexes(files)
	torrentByOrigin := buildTorrentByOrigin(torrents)
	var targets []WashTorrentTarget

	for _, t := range torrents {
		if scope != nil && scope.excludeHash != "" && t.Hash == scope.excludeHash {
			continue
		}
		cand, ok := parseStrictCandidate(ctx, parser, sub, t, activeByOrigin)
		if !ok {
			continue
		}
		if scope != nil && !episodesIntersect(cand.episodes, scope.triggerEpisodes) {
			continue
		}
		rep, ok := findVersionReplacement(cand, activeByNewFileID, torrentByOrigin, fileAccessible)
		if !ok {
			continue
		}
		targets = append(targets, WashTorrentTarget{
			Hash:            t.Hash,
			SubscriptionID:  t.SubscriptionID,
			BangumiName:     sub.Name,
			Season:          sub.Season,
			ReleaseGroup:    sub.ReleaseGroup,
			Priority:        sub.Priority,
			TorrentName:     t.Name,
			RSSGUID:         t.RSSGUID,
			Episodes:        cand.episodes,
			Collection:      cand.collection,
			TimeBasis:       rep.basis,
			OldTime:         rep.oldTime,
			ReplacedByHash:  rep.torrent.Hash,
			ReplacedByName:  rep.torrent.Name,
			ReplacedByGroup: subDisplayGroup(sub),
			ReplacedByTime:  rep.newTime,
			Reason:          fmt.Sprintf("已被同订阅更新版本(%s)覆盖", rep.torrent.Name),
		})
	}
	return targets
}

func planVersionWash(
	ctx context.Context,
	parser bangumifile.Parser,
	subs []subscriber.Bangumi,
	torrents []downloader.Torrent,
	transferredFiles []transfer.FileTransferred,
	scope *versionWashScope,
	fileAccessible func(string) bool,
) []WashTorrentTarget {
	targets := make([]WashTorrentTarget, 0)
	if fileAccessible == nil {
		fileAccessible = defaultFileAccessible
	}
	if len(subs) == 0 || len(torrents) == 0 || len(transferredFiles) == 0 {
		return targets
	}

	torrentsBySub := make(map[string][]downloader.Torrent)
	for _, torrent := range torrents {
		torrentsBySub[torrent.SubscriptionID] = append(torrentsBySub[torrent.SubscriptionID], torrent)
	}
	subByID := indexSubsByID(subs)
	filesBySub := make(map[string][]transfer.FileTransferred)
	for _, tf := range transferredFiles {
		sub, ok := subByID[tf.SubscriptionID]
		if ok && tf.BangumiName == sub.Name && tf.Season == sub.Season {
			filesBySub[tf.SubscriptionID] = append(filesBySub[tf.SubscriptionID], tf)
		}
	}
	for _, sub := range subs {
		files := filesBySub[sub.SubscriptionID]
		if len(files) == 0 {
			continue
		}
		targets = append(targets, planSubscriptionVersionTargets(
			ctx, parser, sub, torrentsBySub[sub.SubscriptionID], files, scope, fileAccessible,
		)...)
	}

	slices.SortStableFunc(targets, func(a, b WashTorrentTarget) int {
		return cmp.Or(
			cmp.Compare(a.BangumiName, b.BangumiName),
			cmp.Compare(a.Season, b.Season),
			cmp.Compare(a.ReleaseGroup, b.ReleaseGroup),
			cmp.Compare(a.OldTime.UnixNano(), b.OldTime.UnixNano()),
			cmp.Compare(a.Hash, b.Hash),
		)
	})
	return targets
}
