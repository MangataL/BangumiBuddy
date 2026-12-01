package web

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/episode"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

func sortReleaseGroups(groups []ReleaseGroupSubsription) {
	slices.SortStableFunc(groups, func(rs1, rs2 ReleaseGroupSubsription) int {
		if rs1.Active && !rs2.Active {
			return -1
		}
		if !rs1.Active && rs2.Active {
			return 1
		}
		if rs1.Priority == rs2.Priority {
			return cmp.Compare(rs1.ReleaseGroup, rs2.ReleaseGroup)
		}
		return cmp.Compare(rs2.Priority, rs1.Priority)
	})
}

func indexActiveTransferOrigins(
	transferredFiles []transfer.FileTransferred,
) (map[string]struct{}, map[episode.SeasonKey]bool) {
	activeOrigins := make(map[string]struct{}, len(transferredFiles))
	hasActiveByProject := make(map[episode.SeasonKey]bool)
	for _, tf := range transferredFiles {
		if tf.OriginFile != "" {
			activeOrigins[filepath.Clean(tf.OriginFile)] = struct{}{}
		}
		if tf.BangumiName != "" && tf.Season > 0 && (tf.OriginFile != "" || tf.NewFile != "") {
			hasActiveByProject[episode.SeasonKey{Name: tf.BangumiName, Season: tf.Season}] = true
		}
	}
	return activeOrigins, hasActiveByProject
}

func hasOnlyInactiveMedia(t downloader.Torrent, activeOrigins map[string]struct{}) bool {
	hasMedia := false
	for _, f := range t.FileNames {
		if f == "" || !utils.IsMediaFile(f) {
			continue
		}
		hasMedia = true
		if _, active := activeOrigins[filepath.Clean(filepath.Join(t.Path, f))]; active {
			return false
		}
	}
	return hasMedia
}

func indexBangumisBySubID(bangumis []subscriber.Bangumi) (map[string]subscriber.Bangumi, []string) {
	subByID := make(map[string]subscriber.Bangumi, len(bangumis))
	subIDs := make([]string, 0, len(bangumis))
	for _, b := range bangumis {
		subByID[b.SubscriptionID] = b
		subIDs = append(subIDs, b.SubscriptionID)
	}
	return subByID, subIDs
}

func markInactiveProjectTorrents(
	torrents []downloader.Torrent,
	subByID map[string]subscriber.Bangumi,
	activeOrigins map[string]struct{},
	hasActiveByProject map[episode.SeasonKey]bool,
) map[episode.SeasonKey]bool {
	result := make(map[episode.SeasonKey]bool)
	for _, t := range torrents {
		sub, ok := subByID[t.SubscriptionID]
		if !ok {
			continue
		}
		key := episode.SeasonKey{Name: sub.Name, Season: sub.Season}
		if !result[key] && hasActiveByProject[key] && hasOnlyInactiveMedia(t, activeOrigins) {
			result[key] = true
		}
	}
	return result
}

func (w *Web) detectDuplicateProjects(ctx context.Context, bangumis []subscriber.Bangumi) (map[episode.SeasonKey]bool, error) {
	if w.torrentOperator == nil || w.transfer == nil || len(bangumis) == 0 {
		return make(map[episode.SeasonKey]bool), nil
	}

	subByID, subIDs := indexBangumisBySubID(bangumis)
	transferredFiles, err := w.transfer.ListTransferFiles(ctx, transfer.ListFileTransferredReq{})
	if err != nil {
		return nil, err
	}
	activeOrigins, hasActiveByProject := indexActiveTransferOrigins(transferredFiles)
	if len(hasActiveByProject) == 0 {
		return make(map[episode.SeasonKey]bool), nil
	}

	torrents, _, err := w.torrentOperator.List(ctx, downloader.TorrentFilter{
		SubscriptionIDs: subIDs,
		Statuses:        []downloader.TorrentStatus{downloader.TorrentStatusTransferred},
	})
	if err != nil {
		return nil, err
	}

	return markInactiveProjectTorrents(torrents, subByID, activeOrigins, hasActiveByProject), nil
}

func (w *Web) findDuplicateEpisodes(ctx context.Context, subByID map[string]subscriber.Bangumi, torrents []downloader.Torrent) map[int]bool {
	duplicates := make(map[int]bool)
	firstGroupByEp := make(map[int]string)

	for _, t := range torrents {
		sub, ok := subByID[t.SubscriptionID]
		if !ok {
			continue
		}
		groupKey := episode.ReleaseGroupKey(sub)
		parsedFiles, _ := episode.ParseTorrentMediaFiles(ctx, w.bfParser, sub, t)
		for _, pf := range parsedFiles {
			for _, ep := range pf.AllEpisodes() {
				if ep <= 0 || duplicates[ep] {
					continue
				}
				firstGroup, seen := firstGroupByEp[ep]
				if !seen {
					firstGroupByEp[ep] = groupKey
					continue
				}
				if firstGroup != groupKey {
					duplicates[ep] = true
				}
			}
		}
	}

	return duplicates
}

func lookupActiveTransferForEpisode(
	bangumi subscriber.Bangumi,
	ep int,
	activeByNewFileID map[string]transfer.FileTransferred,
) *transfer.FileTransferred {
	if ep <= 0 {
		return nil
	}
	tf, ok := activeByNewFileID[episode.MakeNewFileID(bangumi.Name, bangumi.Season, ep)]
	if !ok {
		return nil
	}
	return &tf
}

func resolveTransferredFileStatus(
	torrent downloader.Torrent,
	pf episode.ParsedTorrentFile,
	activeForEp *transfer.FileTransferred,
) (EpisodeFileStatus, string, *transfer.FileTransferred) {
	if activeForEp == nil {
		return EpisodeFileStatusUntransferred, "", nil
	}
	if pf.FromTorrentName && activeForEp.SubscriptionID == torrent.SubscriptionID {
		return EpisodeFileStatusActive, activeForEp.NewFile, activeForEp
	}
	return EpisodeFileStatusSuperseded, "", activeForEp
}

func resolveFileStatus(
	bangumi subscriber.Bangumi,
	torrent downloader.Torrent,
	pf episode.ParsedTorrentFile,
	ep int,
	activeByOrigin map[string]transfer.FileTransferred,
	activeByNewFileID map[string]transfer.FileTransferred,
) (EpisodeFileStatus, string, *transfer.FileTransferred) {
	if !pf.FromTorrentName {
		if tf, ok := activeByOrigin[pf.OriginPath]; ok {
			return EpisodeFileStatusActive, tf.NewFile, &tf
		}
	}

	activeForEp := lookupActiveTransferForEpisode(bangumi, ep, activeByNewFileID)
	switch torrent.Status {
	case downloader.TorrentStatusTransferred:
		return resolveTransferredFileStatus(torrent, pf, activeForEp)
	case downloader.TorrentStatusTransferredError, downloader.TorrentStatusDownloadError:
		return EpisodeFileStatusError, "", activeForEp
	case downloader.TorrentStatusDownloaded:
		return EpisodeFileStatusDownloaded, "", activeForEp
	default:
		return EpisodeFileStatusDownloading, "", activeForEp
	}
}

func wrapOptionalTransfer(active *transfer.FileTransferred) []transfer.FileTransferred {
	if active == nil {
		return nil
	}
	return []transfer.FileTransferred{*active}
}

func resolveParsedFileStatus(
	bangumi subscriber.Bangumi,
	torrent downloader.Torrent,
	pf episode.ParsedTorrentFile,
	activeByOrigin map[string]transfer.FileTransferred,
	activeByNewFileID map[string]transfer.FileTransferred,
) (EpisodeFileStatus, []transfer.FileTransferred) {
	if !pf.FromTorrentName {
		if tf, ok := activeByOrigin[pf.OriginPath]; ok {
			return EpisodeFileStatusActive, []transfer.FileTransferred{tf}
		}
	}
	eps := pf.AllEpisodes()
	if len(eps) == 0 {
		status, _, active := resolveFileStatus(bangumi, torrent, pf, 0, activeByOrigin, activeByNewFileID)
		return status, wrapOptionalTransfer(active)
	}
	var supersededBy []transfer.FileTransferred
	for _, ep := range eps {
		status, _, active := resolveFileStatus(bangumi, torrent, pf, ep, activeByOrigin, activeByNewFileID)
		if status == EpisodeFileStatusActive {
			return EpisodeFileStatusActive, wrapOptionalTransfer(active)
		}
		if status == EpisodeFileStatusSuperseded && active != nil {
			supersededBy = append(supersededBy, *active)
		}
	}
	if len(supersededBy) > 0 {
		return EpisodeFileStatusSuperseded, supersededBy
	}
	return EpisodeFileStatusUntransferred, nil
}

func hasDuplicateParsedEpisode(parsedFiles []episode.ParsedTorrentFile, duplicateEpisodes map[int]bool) bool {
	for _, pf := range parsedFiles {
		for _, ep := range pf.AllEpisodes() {
			if ep > 0 && duplicateEpisodes[ep] {
				return true
			}
		}
	}
	return false
}

func collectActiveReleaseGroups(
	subByID map[string]subscriber.Bangumi,
	activeForEps []transfer.FileTransferred,
	activeGroupsSet map[string]struct{},
) {
	for _, activeForEp := range activeForEps {
		if activeSub, ok := subByID[activeForEp.SubscriptionID]; ok && activeSub.ReleaseGroup != "" {
			activeGroupsSet[activeSub.ReleaseGroup] = struct{}{}
		}
	}
}

func applyEffectiveTorrentStatus(
	out *Torrent,
	total, activeCount, supersededCount int,
	activeGroupsSet map[string]struct{},
) {
	switch {
	case activeCount == total:
		out.EffectiveStatus = TorrentEffectiveStatusActive
	case activeCount > 0:
		out.EffectiveStatus = TorrentEffectiveStatusPartial
	case supersededCount > 0:
		out.EffectiveStatus = TorrentEffectiveStatusSuperseded
		if len(activeGroupsSet) > 0 {
			groups := make([]string, 0, len(activeGroupsSet))
			for g := range activeGroupsSet {
				groups = append(groups, g)
			}
			slices.Sort(groups)
			out.ActiveReleaseGroup = strings.Join(groups, "、")
		}
	default:
		out.EffectiveStatus = TorrentEffectiveStatusNone
	}
}

func summarizeParsedFileStatuses(
	bangumi subscriber.Bangumi,
	torrent downloader.Torrent,
	parsedFiles []episode.ParsedTorrentFile,
	subByID map[string]subscriber.Bangumi,
	activeByOrigin map[string]transfer.FileTransferred,
	activeByNewFileID map[string]transfer.FileTransferred,
) (activeCount int, supersededCount int, activeGroupsSet map[string]struct{}) {
	activeGroupsSet = make(map[string]struct{})
	for _, pf := range parsedFiles {
		status, activeForEps := resolveParsedFileStatus(bangumi, torrent, pf, activeByOrigin, activeByNewFileID)
		switch status {
		case EpisodeFileStatusActive:
			activeCount++
		case EpisodeFileStatusSuperseded:
			supersededCount++
			collectActiveReleaseGroups(subByID, activeForEps, activeGroupsSet)
		}
	}
	return activeCount, supersededCount, activeGroupsSet
}

func (w *Web) enrichTorrentStatus(
	ctx context.Context,
	bangumi subscriber.Bangumi,
	torrent downloader.Torrent,
	subByID map[string]subscriber.Bangumi,
	duplicateEpisodes map[int]bool,
	activeByOrigin map[string]transfer.FileTransferred,
	activeByNewFileID map[string]transfer.FileTransferred,
	out *Torrent,
) {
	parsedFiles, _ := episode.ParseTorrentMediaFiles(ctx, w.bfParser, bangumi, torrent)
	if len(parsedFiles) == 0 {
		out.Duplicated = out.SeasonEpisode != nil && out.Episode > 0 && duplicateEpisodes[out.Episode]
		if out.Status == downloader.TorrentStatusTransferred {
			out.EffectiveStatus = TorrentEffectiveStatusNone
		}
		return
	}

	out.Duplicated = hasDuplicateParsedEpisode(parsedFiles, duplicateEpisodes)
	if out.Status != downloader.TorrentStatusTransferred {
		return
	}

	activeCount, supersededCount, activeGroupsSet := summarizeParsedFileStatuses(
		bangumi, torrent, parsedFiles, subByID, activeByOrigin, activeByNewFileID,
	)
	applyEffectiveTorrentStatus(out, len(parsedFiles), activeCount, supersededCount, activeGroupsSet)
}

type episodeBucket struct {
	groups map[string]struct{}
	files  []EpisodeFile
}

func buildReleaseGroupSummary(
	subs []subscriber.Bangumi,
) ([]ReleaseGroupSubsription, map[string]subscriber.Bangumi, []string) {
	releaseGroups := make([]ReleaseGroupSubsription, 0, len(subs))
	subByID := make(map[string]subscriber.Bangumi, len(subs))
	subIDs := make([]string, 0, len(subs))
	for _, sub := range subs {
		subByID[sub.SubscriptionID] = sub
		subIDs = append(subIDs, sub.SubscriptionID)
		releaseGroups = append(releaseGroups, ReleaseGroupSubsription{
			SubscriptionID:  sub.SubscriptionID,
			ReleaseGroup:    sub.ReleaseGroup,
			EpisodeTotalNum: sub.EpisodeTotalNum,
			LastAirEpisode:  sub.LastAirEpisode,
			EpisodeOffset:   sub.EpisodeOffset,
			Priority:        sub.Priority,
			Active:          sub.Active,
		})
	}
	sortReleaseGroups(releaseGroups)
	return releaseGroups, subByID, subIDs
}

func isTorrentCollection(torrentName string, parsedFiles []episode.ParsedTorrentFile, mediaFileCount int) bool {
	if episode.IsCollection(torrentName) || mediaFileCount > 1 {
		return true
	}
	epSet := make(map[int]struct{})
	for _, pf := range parsedFiles {
		for _, ep := range pf.AllEpisodes() {
			if ep > 0 {
				epSet[ep] = struct{}{}
			}
		}
	}
	return len(epSet) > 1
}

func addParsedFileToBuckets(
	sub subscriber.Bangumi,
	t downloader.Torrent,
	pf episode.ParsedTorrentFile,
	isCollection bool,
	groupKey string,
	activeByOrigin map[string]transfer.FileTransferred,
	activeByNewFileID map[string]transfer.FileTransferred,
	buckets map[int]*episodeBucket,
) {
	seenEp := make(map[int]struct{})
	for _, ep := range pf.AllEpisodes() {
		if ep <= 0 {
			continue
		}
		if _, dup := seenEp[ep]; dup {
			continue
		}
		seenEp[ep] = struct{}{}

		bucket := buckets[ep]
		if bucket == nil {
			bucket = &episodeBucket{groups: make(map[string]struct{})}
			buckets[ep] = bucket
		}
		bucket.groups[groupKey] = struct{}{}

		effectiveStatus, linkName, _ := resolveFileStatus(sub, t, pf, ep, activeByOrigin, activeByNewFileID)
		bucket.files = append(bucket.files, EpisodeFile{
			SubscriptionID:  sub.SubscriptionID,
			ReleaseGroup:    sub.ReleaseGroup,
			Priority:        sub.Priority,
			TorrentHash:     t.Hash,
			TorrentName:     t.Name,
			RSSGUID:         t.RSSGUID,
			Collection:      isCollection,
			FileName:        pf.FileName,
			LinkName:        linkName,
			TorrentStatus:   t.Status,
			EffectiveStatus: effectiveStatus,
			CreatedAt:       t.CreatedAt,
		})
	}
}

func activeStatusRank(status EpisodeFileStatus) int {
	if status == EpisodeFileStatusActive {
		return 0
	}
	return 1
}

func sortEpisodeFiles(files []EpisodeFile) {
	slices.SortStableFunc(files, func(a, b EpisodeFile) int {
		return cmp.Or(
			cmp.Compare(activeStatusRank(a.EffectiveStatus), activeStatusRank(b.EffectiveStatus)),
			cmp.Compare(b.Priority, a.Priority),
			cmp.Compare(b.CreatedAt.UnixNano(), a.CreatedAt.UnixNano()),
			cmp.Compare(a.ReleaseGroup, b.ReleaseGroup),
			cmp.Compare(a.TorrentHash, b.TorrentHash),
			cmp.Compare(a.FileName, b.FileName),
		)
	})
}

func buildBangumiEpisodesList(
	bangumi subscriber.Bangumi,
	buckets map[int]*episodeBucket,
	subByID map[string]subscriber.Bangumi,
	activeByNewFileID map[string]transfer.FileTransferred,
) ([]BangumiEpisode, int) {
	episodes := make([]BangumiEpisode, 0, len(buckets))
	duplicateCount := 0
	for ep, bucket := range buckets {
		sortEpisodeFiles(bucket.files)
		duplicated := len(bucket.groups) >= 2
		if duplicated {
			duplicateCount++
		}
		activeReleaseGroup := ""
		if tf, ok := activeByNewFileID[episode.MakeNewFileID(bangumi.Name, bangumi.Season, ep)]; ok {
			if activeSub, ok := subByID[tf.SubscriptionID]; ok {
				activeReleaseGroup = activeSub.ReleaseGroup
			}
		}
		episodes = append(episodes, BangumiEpisode{
			Episode:            ep,
			Season:             bangumi.Season,
			Duplicated:         duplicated,
			ActiveReleaseGroup: activeReleaseGroup,
			Files:              bucket.files,
		})
	}
	slices.SortStableFunc(episodes, func(a, b BangumiEpisode) int {
		return cmp.Compare(a.Episode, b.Episode)
	})
	return episodes, duplicateCount
}

func (w *Web) GetBangumiEpisodes(ctx context.Context, subscriptionID string) (BangumiEpisodesResp, error) {
	bangumi, err := w.getBangumi(ctx, subscriptionID)
	if err != nil {
		return BangumiEpisodesResp{}, err
	}

	subs, err := w.subscriber.List(ctx, subscriber.ListBangumiReq{
		Name:   bangumi.Name,
		Season: bangumi.Season,
	})
	if err != nil {
		return BangumiEpisodesResp{}, err
	}

	releaseGroups, subByID, subIDs := buildReleaseGroupSummary(subs)
	resp := BangumiEpisodesResp{
		BangumiName:   bangumi.Name,
		Season:        bangumi.Season,
		ReleaseGroups: releaseGroups,
		Episodes:      make([]BangumiEpisode, 0),
	}
	if len(subIDs) == 0 {
		return resp, nil
	}

	torrents, _, err := w.torrentOperator.List(ctx, downloader.TorrentFilter{
		SubscriptionIDs: subIDs,
	})
	if err != nil {
		return BangumiEpisodesResp{}, err
	}

	activeByOrigin, activeByNewFileID, err := w.loadSeasonTransferIndexes(ctx, bangumi)
	if err != nil {
		return BangumiEpisodesResp{}, err
	}

	buckets := make(map[int]*episodeBucket)
	for _, t := range torrents {
		sub, ok := subByID[t.SubscriptionID]
		if !ok {
			continue
		}
		parsedFiles, mediaFileCount := episode.ParseTorrentMediaFiles(ctx, w.bfParser, sub, t)
		isCollection := isTorrentCollection(t.Name, parsedFiles, mediaFileCount)
		groupKey := episode.ReleaseGroupKey(sub)
		for _, pf := range parsedFiles {
			addParsedFileToBuckets(sub, t, pf, isCollection, groupKey, activeByOrigin, activeByNewFileID, buckets)
		}
	}

	resp.Episodes, resp.DuplicateEpisodeCount = buildBangumiEpisodesList(bangumi, buckets, subByID, activeByNewFileID)
	return resp, nil
}
