package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/samber/lo"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/episode"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/internal/types"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

type Web struct {
	discovery       discovery.Interface
	subscriber      subscriber.Interface
	downloader      downloader.Interface
	torrentOperator downloader.TorrentOperator
	transfer        transfer.Interface
	magnet          magnet.Interface
	bfParser        bangumifile.Parser
}

type Dependency struct {
	Discovery         discovery.Interface
	Subscriber        subscriber.Interface
	Downloader        downloader.Interface
	TorrentOperator   downloader.TorrentOperator
	Transfer          transfer.Interface
	Magnet            magnet.Interface
	BangumiFileParser bangumifile.Parser
}

func New(dep Dependency) Interface {
	return &Web{
		discovery:       dep.Discovery,
		subscriber:      dep.Subscriber,
		downloader:      dep.Downloader,
		torrentOperator: dep.TorrentOperator,
		transfer:        dep.Transfer,
		magnet:          dep.Magnet,
		bfParser:        dep.BangumiFileParser,
	}
}

func (w *Web) ParseDiscoveryCandidateRSS(ctx context.Context, req discovery.CandidateRSSReq) (subscriber.ParseRSSRsp, error) {
	link, err := w.discovery.BuildCandidateRSS(req)
	if err != nil {
		return subscriber.ParseRSSRsp{}, err
	}
	return w.subscriber.ParseRSS(ctx, subscriber.ParserRSSReq{RSSLink: link, TMDBID: req.TMDBID})
}

func (w *Web) ListBangumis(ctx context.Context, req subscriber.ListBangumiReq) ([]BangumiBase, error) {
	bangumis, err := w.subscriber.List(ctx, req)
	if err != nil {
		return nil, err
	}

	bangumiMap := make(map[episode.SeasonKey]BangumiBase)
	for _, bangumi := range bangumis {
		key := episode.SeasonKey{Name: bangumi.Name, Season: bangumi.Season}
		bangumiBase, ok := bangumiMap[key]
		if !ok {
			bangumiBase = BangumiBase{
				BangumiName:   bangumi.Name,
				Season:        bangumi.Season,
				PosterURL:     bangumi.PosterURL,
				BackdropURL:   bangumi.BackdropURL,
				Overview:      bangumi.Overview,
				Genres:        bangumi.Genres,
				AirWeekday:    bangumi.AirWeekday,
				ReleaseGroups: make([]ReleaseGroupSubsription, 0),
				CreatedAt:     bangumi.CreatedAt,
			}
		}
		if bangumi.CreatedAt.After(bangumiBase.CreatedAt) {
			bangumiBase.CreatedAt = bangumi.CreatedAt
		}
		bangumiBase.ReleaseGroups = append(bangumiBase.ReleaseGroups, ReleaseGroupSubsription{
			ReleaseGroup:    bangumi.ReleaseGroup,
			EpisodeTotalNum: bangumi.EpisodeTotalNum,
			LastAirEpisode:  bangumi.LastAirEpisode,
			EpisodeOffset:   bangumi.EpisodeOffset,
			SubscriptionID:  bangumi.SubscriptionID,
			Priority:        bangumi.Priority,
			Active:          bangumi.Active,
		})
		bangumiMap[key] = bangumiBase
	}

	bangumiBases := make([]BangumiBase, 0, len(bangumiMap))
	for _, bangumi := range bangumiMap {
		bangumiBases = append(bangumiBases, bangumi)
	}
	slices.SortStableFunc(bangumiBases, func(b1, b2 BangumiBase) int {
		b1Active := getActive(b1.ReleaseGroups)
		b2Active := getActive(b2.ReleaseGroups)
		if b1Active && !b2Active {
			return -1
		}
		if !b1Active && b2Active {
			return 1
		}
		return cmp.Compare(b2.CreatedAt.UnixNano(), b1.CreatedAt.UnixNano())
	})
	for i := range bangumiBases {
		sortReleaseGroups(bangumiBases[i].ReleaseGroups)
	}
	return bangumiBases, nil
}

func getActive(releaseGroups []ReleaseGroupSubsription) bool {
	for _, rs := range releaseGroups {
		if rs.Active {
			return true
		}
	}
	return false
}

func (w *Web) loadSeasonTransferIndexes(
	ctx context.Context,
	bangumi subscriber.Bangumi,
) (map[string]transfer.FileTransferred, map[string]transfer.FileTransferred, error) {
	if w.transfer == nil {
		return nil, nil, nil
	}
	transferredFiles, err := w.transfer.ListTransferFiles(ctx, transfer.ListFileTransferredReq{
		BangumiName: bangumi.Name,
		Season:      bangumi.Season,
	})
	if err != nil {
		return nil, nil, err
	}
	byOrigin, byNewFileID := episode.BuildTransferIndexes(transferredFiles)
	return byOrigin, byNewFileID, nil
}

// torrentSeason 只在本次查询内复用当前字幕组的解析结果。不同组的定位规则和集数偏移可能不同。
type torrentSeason struct {
	subs         map[string]subscriber.Bangumi
	duplicates   map[int]bool
	currentFiles map[string][]episode.ParsedTorrentFile
}

func (w *Web) loadTorrentSeason(
	ctx context.Context,
	bangumi subscriber.Bangumi,
	subscriptionID string,
	ts []downloader.Torrent,
) (torrentSeason, error) {
	subs, err := w.subscriber.List(ctx, subscriber.ListBangumiReq{
		Name:   bangumi.Name,
		Season: bangumi.Season,
	})
	if err != nil {
		return torrentSeason{}, err
	}

	subByID := make(map[string]subscriber.Bangumi, len(subs)+1)
	subByID[bangumi.SubscriptionID] = bangumi
	otherSubIDs := make([]string, 0, len(subs))
	for _, sub := range subs {
		subByID[sub.SubscriptionID] = sub
		if sub.SubscriptionID != subscriptionID {
			otherSubIDs = append(otherSubIDs, sub.SubscriptionID)
		}
	}
	if len(otherSubIDs) == 0 {
		return torrentSeason{subs: subByID}, nil
	}

	otherTorrents, _, err := w.torrentOperator.List(ctx, downloader.TorrentFilter{
		SubscriptionIDs: otherSubIDs,
	})
	if err != nil {
		return torrentSeason{}, err
	}
	season := torrentSeason{
		subs: subByID, duplicates: make(map[int]bool),
		currentFiles: make(map[string][]episode.ParsedTorrentFile, len(ts)),
	}
	firstGroup := make(map[int]string)
	for _, t := range ts {
		files, _ := episode.ParseTorrentMediaFiles(ctx, w.bfParser, bangumi, t)
		if t.Hash != "" {
			season.currentFiles[t.Hash] = files
		}
		season.recordEpisodes(firstGroup, episode.ReleaseGroupKey(bangumi), files)
	}
	for _, t := range otherTorrents {
		if sub, ok := subByID[t.SubscriptionID]; ok {
			files, _ := episode.ParseTorrentMediaFiles(ctx, w.bfParser, sub, t)
			season.recordEpisodes(firstGroup, episode.ReleaseGroupKey(sub), files)
		}
	}
	return season, nil
}

func needsDownloadStatus(status downloader.TorrentStatus) bool {
	return status != downloader.TorrentStatusTransferred && status != downloader.TorrentStatusTransferredError
}

// 只有规范键和本地键不同才需要查库，已转移或不在当前页的其他同名记录也参与判断。
func (w *Web) uniqueHashes(ctx context.Context, hashes []string) map[string]string {
	if len(hashes) == 0 {
		return nil
	}
	originals, err := w.torrentOperator.UniqueTorrentHashes(ctx, hashes)
	if err != nil {
		log.Warnf(ctx, "核对历史种子哈希失败，跳过非精确匹配: %v", err)
		return nil
	}
	return originals
}

// 只合并出站请求。响应按原键归属，无法确认归属时沿用未查到该种子的行为。
func (w *Web) liveStatuses(ctx context.Context, hashes []string) (map[string]downloader.DownloadStatus, error) {
	if len(hashes) == 0 {
		return nil, nil
	}
	requested := make(map[string]bool, len(hashes))
	query := lo.UniqMap(hashes, func(hash string, _ int) string {
		requested[hash] = true
		return strings.ToLower(hash)
	})
	statuses, err := w.downloader.GetDownloadStatuses(ctx, query)
	if err != nil {
		return nil, err
	}
	byHash := make(map[string]downloader.DownloadStatus, len(statuses))
	var missing []string
	for _, status := range statuses {
		if requested[status.Hash] {
			byHash[status.Hash] = status
		} else {
			missing = append(missing, status.Hash)
		}
	}
	if len(missing) == 0 {
		return byHash, nil
	}
	originals := w.uniqueHashes(ctx, missing)
	for _, status := range statuses {
		raw := originals[strings.ToLower(status.Hash)]
		if _, exact := byHash[raw]; !exact && requested[raw] {
			status.Hash = raw
			byHash[raw] = status
		}
	}
	return byHash, nil
}

func (w *Web) visibleSubscriptionTorrents(ctx context.Context, ts []downloader.Torrent) ([]downloader.Torrent, map[string]downloader.DownloadStatus, error) {
	var hashes []string
	for _, t := range ts {
		if needsDownloadStatus(t.Status) && t.Hash != "" {
			hashes = append(hashes, t.Hash)
		}
	}
	live, err := w.liveStatuses(ctx, hashes)
	if err != nil {
		return nil, nil, err
	}
	if len(hashes) == 0 {
		return ts, nil, nil
	}
	visible := lo.Filter(ts, func(t downloader.Torrent, _ int) bool {
		_, found := live[t.Hash]
		return !needsDownloadStatus(t.Status) || found
	})
	return visible, live, nil
}

func subscriptionTorrent(t downloader.Torrent, live map[string]downloader.DownloadStatus) Torrent {
	torrent := Torrent{
		Name: t.Name, Hash: t.Hash, Status: t.Status, StatusDetail: t.StatusDetail,
		RSSGUID: t.RSSGUID, CreatedAt: t.CreatedAt,
	}
	if ds, ok := live[t.Hash]; ok && needsDownloadStatus(t.Status) {
		torrent.DownloadSpeed = ds.DownloadSpeed
		torrent.Progress = ds.Progress
		torrent.Status = ds.Status
		torrent.StatusDetail = ds.Error
	}
	return torrent
}

func (w *Web) GetBangumiTorrents(ctx context.Context, subscriptionID string) ([]Torrent, error) {
	ts, _, err := w.torrentOperator.List(ctx, downloader.TorrentFilter{
		SubscriptionID: subscriptionID,
		Order: types.Order{
			Field: "name",
			Way:   "desc",
		},
	})
	if err != nil {
		return nil, err
	}
	bangumi, err := w.getBangumi(ctx, subscriptionID)
	if err != nil {
		return nil, err
	}
	transferred, err := w.subscriptionTransfers(ctx, subscriptionID)
	if err != nil {
		return nil, err
	}

	season, err := w.loadTorrentSeason(ctx, bangumi, subscriptionID, ts)
	if err != nil {
		return nil, err
	}
	activeByOrigin, activeByNewFileID, err := w.loadSeasonTransferIndexes(ctx, bangumi)
	if err != nil {
		return nil, err
	}

	visible, live, err := w.visibleSubscriptionTorrents(ctx, ts)
	if err != nil {
		return nil, err
	}
	media, err := w.previewMedia(ctx, visible)
	if err != nil {
		return nil, err
	}
	torrents := make([]Torrent, len(visible))
	for i, t := range visible {
		torrent := subscriptionTorrent(t, live)
		parsed, ok := season.currentFiles[t.Hash]
		if !ok {
			parsed, _ = episode.ParseTorrentMediaFiles(ctx, w.bfParser, bangumi, t)
		}
		torrent.Collection, torrent.EpisodePreview = w.torrentPreview(ctx, bangumi, t.Path, media[i], transferred, parsed)
		season.enrichTorrentStatus(bangumi, t, parsed, activeByOrigin, activeByNewFileID, &torrent)
		torrents[i] = torrent
	}
	return torrents, nil
}

func (w *Web) subscriptionTransfers(ctx context.Context, id string) (map[string]transfer.FileTransferred, error) {
	files, err := w.transfer.ListTransferFiles(ctx, transfer.ListFileTransferredReq{SubscriptionID: id})
	if err != nil {
		return nil, err
	}
	byOrigin := make(map[string]transfer.FileTransferred, len(files))
	for _, file := range files {
		byOrigin[file.OriginFile] = file
	}
	return byOrigin, nil
}

func (w *Web) transfersForOrigins(ctx context.Context, paths []string) (map[string]transfer.FileTransferred, error) {
	byOrigin := make(map[string]transfer.FileTransferred, len(paths))
	for batch := range slices.Chunk(paths, 500) {
		records, err := w.transfer.ListTransferFiles(ctx, transfer.ListFileTransferredReq{OriginFiles: batch})
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			byOrigin[record.OriginFile] = record
		}
	}
	return byOrigin, nil
}

func transferForSubscription(records map[string]transfer.FileTransferred, path, subscriptionID string) transfer.FileTransferred {
	record := records[path]
	if record.SubscriptionID != subscriptionID {
		return transfer.FileTransferred{}
	}
	return record
}

func (w *Web) torrentPreview(ctx context.Context, bangumi subscriber.Bangumi, dir string, mediaFiles []string, transferred map[string]transfer.FileTransferred, parsed []episode.ParsedTorrentFile) (bool, EpisodePreview) {
	if len(mediaFiles) > 1 {
		return true, EpisodePreview{}
	}
	if len(mediaFiles) == 1 {
		path := filepath.Join(dir, mediaFiles[0])
		record := transferForSubscription(transferred, path, bangumi.SubscriptionID)
		// 仅复用同一个实际文件的正集数。种子名兜底、零或负偏移仍由预览逻辑单独处理。
		if len(parsed) == 1 && !parsed[0].FromTorrentName && parsed[0].OriginPath == path && parsed[0].Episode > 0 {
			return false, EpisodePreview{
				SeasonEpisode:      &transfer.SeasonEpisode{Season: bangumi.Season, Episode: parsed[0].Episode},
				TransferredEpisode: record.SubscriptionEpisode(),
			}
		}
		return false, w.episodePreview(ctx, bangumi, path, record)
	}
	return false, EpisodePreview{}
}

func needsPreviewFiles(t downloader.Torrent) bool {
	return len(t.FileNames) == 0 && (t.Status.IsDownloading() || t.Status == downloader.TorrentStatusDownloaded)
}

// qB 只能按单个 hash 查文件。只并发读取缺失的清单，结果按种子的原位置存放。
func (w *Web) previewMedia(ctx context.Context, torrents []downloader.Torrent) ([][]string, error) {
	files := make([][]string, len(torrents))
	var missing []int
	var aliases []string
	for i, t := range torrents {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if needsPreviewFiles(t) && t.Hash != "" {
			missing = append(missing, i)
			if t.Hash != strings.ToLower(t.Hash) {
				aliases = append(aliases, t.Hash)
			}
		} else {
			files[i] = mediaFileNames(t.FileNames)
		}
	}
	// 文件接口不返回哈希，必须在发请求前核对实际使用的小写键。
	owners := w.uniqueHashes(ctx, aliases)
	err := utils.ReadBatch(ctx, len(missing), func(index int) {
		i := missing[index]
		raw := torrents[i].Hash
		hash := strings.ToLower(raw)
		if raw != hash && owners[hash] != raw {
			return
		}
		names, err := w.downloader.GetTorrentFileNames(ctx, hash)
		if err != nil {
			log.Debugf(ctx, "获取种子 %s 的预览文件清单失败: %v", raw, err)
			return
		}
		files[i] = mediaFileNames(names)
	})
	return files, err
}

func mediaFileNames(names []string) []string {
	var media []string
	for _, name := range names {
		if utils.IsMediaFile(name) {
			media = append(media, name)
		}
	}
	return media
}

func (w *Web) episodePreview(ctx context.Context, bangumi subscriber.Bangumi, path string, record transfer.FileTransferred) EpisodePreview {
	return EpisodePreview{SeasonEpisode: w.previewSeasonEpisode(ctx, bangumi, path), TransferredEpisode: record.SubscriptionEpisode()}
}

func (w *Web) previewSeasonEpisode(ctx context.Context, bangumi subscriber.Bangumi, path string) *transfer.SeasonEpisode {
	bf, err := w.bfParser.Parse(ctx, filepath.Base(path),
		bangumifile.WithEpisodeLocation(bangumi.EpisodeLocation),
		bangumifile.WithEpisodeOffset(bangumi.EpisodeOffset),
	)
	if err != nil {
		return nil
	}
	return &transfer.SeasonEpisode{Season: bangumi.Season, Episode: bf.Episode}
}

func (w *Web) TransferMagnetFiles(ctx context.Context, taskID string, req transfer.MagnetTransferReq) (transfer.MagnetTransferResult, error) {
	return w.transfer.TransferMagnetFiles(context.WithoutCancel(ctx), taskID, req)
}

func (w *Web) TransferTorrent(ctx context.Context, hash string) error {
	// 已开始的手动转移需要在调用方断开后继续完成。
	return w.transfer.Transfer(context.WithoutCancel(ctx), hash)
}

func (w *Web) DeleteTorrent(ctx context.Context, req DeleteTorrentReq) error {
	torrent, err := w.torrentOperator.Get(ctx, req.Hash)
	if err != nil {
		return err
	}
	for _, name := range torrent.FileNames {
		filePath := filepath.Join(torrent.Path, name)
		if err := w.transfer.DeleteByOriginFile(ctx, filePath); err != nil {
			return fmt.Errorf("删除转移文件失败: %w", err)
		}
	}
	if req.DeleteOriginFiles {
		return w.downloader.DeleteTorrentOrCleanup(ctx, torrent)
	}
	return nil
}

func (w *Web) DeleteSubscription(ctx context.Context, subscriptionID string, deleteFiles bool) error {
	return w.subscriber.DeleteSubscription(ctx, subscriptionID, func() error {
		return w.cleanupSubscription(ctx, subscriptionID, deleteFiles)
	})
}

func (w *Web) cleanupSubscription(ctx context.Context, subscriptionID string, deleteFiles bool) error {
	if deleteFiles {
		files, _, err := w.torrentOperator.List(ctx, downloader.TorrentFilter{
			SubscriptionID: subscriptionID,
		})
		if err != nil {
			return err
		}
		for _, file := range files {
			if err := w.DeleteTorrent(ctx, DeleteTorrentReq{
				Hash:              file.Hash,
				DeleteOriginFiles: true,
			}); err != nil {
				return err
			}
		}
	} else {
		if err := w.torrentOperator.DeleteBySubscriptionID(ctx, subscriptionID); err != nil {
			return err
		}
	}
	return w.transfer.DeleteTransferCache(ctx, transfer.DeleteFileTransferredReq{
		SubscriptionID: subscriptionID,
	})
}

func (w *Web) GetBangumiTorrentFiles(ctx context.Context, hash string) ([]File, error) {
	torrent, err := w.torrentOperator.Get(ctx, hash)
	if err != nil {
		return nil, err
	}
	bangumi, err := w.getBangumi(ctx, torrent.SubscriptionID)
	if err != nil {
		return nil, err
	}
	media, err := w.previewMedia(ctx, []downloader.Torrent{torrent})
	if err != nil {
		return nil, err
	}
	mediaFiles := media[0]
	paths := make([]string, len(mediaFiles))
	for i, name := range mediaFiles {
		paths[i] = filepath.Join(torrent.Path, name)
	}
	transferred, err := w.transfersForOrigins(ctx, paths)
	if err != nil {
		return nil, err
	}
	files := make([]File, 0, len(paths))
	for _, path := range paths {
		record := transferForSubscription(transferred, path, torrent.SubscriptionID)
		files = append(files, File{
			FileName: path, LinkName: record.NewFile,
			EpisodePreview: w.episodePreview(ctx, bangumi, path, record),
		})
	}
	return files, nil
}

func (w *Web) getBangumi(ctx context.Context, subscriptionID string) (subscriber.Bangumi, error) {
	if subscriptionID != "" {
		subscription, err := w.subscriber.Get(ctx, subscriptionID)
		if err != nil {
			return subscriber.Bangumi{}, err
		}
		return subscription, nil
	}
	return subscriber.Bangumi{}, subscriber.ErrSubscriberNotFound
}

func (w *Web) recentMedia(ctx context.Context, torrents []downloader.Torrent, subs map[string]subscriber.Bangumi) ([][]string, map[string]transfer.FileTransferred, error) {
	// 维持原页下标；已删除订阅的历史条目仍显示，不再为它们查询下载器。
	known := make([]downloader.Torrent, len(torrents))
	for i, t := range torrents {
		if _, ok := subs[t.SubscriptionID]; ok {
			known[i] = t
		}
	}
	media, err := w.previewMedia(ctx, known)
	if err != nil {
		return nil, nil, err
	}
	paths := make([]string, 0, len(media))
	for i, names := range media {
		if len(names) == 1 {
			paths = append(paths, filepath.Join(torrents[i].Path, names[0]))
		}
	}
	records, err := w.transfersForOrigins(ctx, paths)
	return media, records, err
}

func (w *Web) ListRecentUpdatedTorrents(ctx context.Context, req ListRecentUpdatedTorrentsReq) (ListRecentUpdatedTorrentsResp, error) {
	torrents, total, err := w.torrentOperator.List(ctx, downloader.TorrentFilter{
		Page: types.Page{
			Num:  req.Page,
			Size: req.PageSize,
		},
		Order: types.Order{
			Field: "created_at",
			Way:   "desc",
		},
		StartTime:  req.StartTime,
		EndTime:    req.EndTime,
		MagnetTask: lo.ToPtr(false),
	})
	if err != nil {
		return ListRecentUpdatedTorrentsResp{}, err
	}
	if len(torrents) == 0 {
		return ListRecentUpdatedTorrentsResp{Total: total, Torrents: []RecentUpdatedTorrent{}}, nil
	}
	subscriptionIDSet := make(map[string]struct{})
	for _, t := range torrents {
		subscriptionIDSet[t.SubscriptionID] = struct{}{}
	}
	subscriptions, err := w.subscriber.List(ctx, subscriber.ListBangumiReq{
		SubscriptionIDs: lo.Keys(subscriptionIDSet),
	})
	if err != nil {
		return ListRecentUpdatedTorrentsResp{}, err
	}
	subscriptionMap := make(map[string]subscriber.Bangumi)
	for _, s := range subscriptions {
		subscriptionMap[s.SubscriptionID] = s
	}
	media, transferred, err := w.recentMedia(ctx, torrents, subscriptionMap)
	if err != nil {
		return ListRecentUpdatedTorrentsResp{}, err
	}
	torrentsResp := make([]RecentUpdatedTorrent, 0, len(torrents))
	for i, t := range torrents {
		bangumi, ok := subscriptionMap[t.SubscriptionID]
		item := RecentUpdatedTorrent{
			Hash:         t.Hash,
			PosterURL:    bangumi.PosterURL,
			BangumiName:  bangumi.Name,
			ReleaseGroup: bangumi.ReleaseGroup,
			Season:       bangumi.Season,
			CreatedAt:    t.CreatedAt,
			RSSItem:      t.RSSGUID,
			TorrentName:  t.Name,
			Status:       t.Status,
			StatusDetail: t.StatusDetail,
		}
		if ok {
			collection, preview := w.torrentPreview(ctx, bangumi, t.Path, media[i], transferred, nil)
			item.Collection = collection
			if preview.SeasonEpisode != nil {
				item.Episode = &preview.SeasonEpisode.Episode
			}
			item.TransferredEpisode = preview.TransferredEpisode
		}
		torrentsResp = append(torrentsResp, item)
	}
	return ListRecentUpdatedTorrentsResp{
		Total:    total,
		Torrents: torrentsResp,
	}, nil
}

// ListMagnetTasks implements Interface.
func (w *Web) ListMagnetTasks(ctx context.Context, req ListMagnetTasksReq) (ListMagnetTasksResp, error) {
	tasks, total, err := w.magnet.ListTasks(ctx, magnet.ListTasksReq{
		SummaryOnly: req.Summary,
		Page: types.Page{
			Num:  req.Page,
			Size: req.PageSize,
		},
		Order: types.Order{
			Field: "id",
			Way:   "desc",
		},
	})
	if err != nil {
		return ListMagnetTasksResp{}, err
	}

	torrents := w.magnetTorrents(ctx, tasks)
	downloadTasks := make([]MagnetTask, len(tasks))
	for i, task := range tasks {
		downloadTasks[i] = localMagnetTask(task, torrents[task.Torrent.Hash])
	}
	if err := w.updateMagnetProgress(ctx, downloadTasks); err != nil {
		return ListMagnetTasksResp{}, err
	}
	return ListMagnetTasksResp{Total: total, Tasks: downloadTasks}, nil
}

func (w *Web) magnetTorrents(ctx context.Context, tasks []magnet.Task) map[string]downloader.TorrentState {
	hashes := make([]string, 0, len(tasks))
	for _, task := range tasks {
		if task.Status == magnet.TaskStatusInitSuccess && task.Torrent.Hash != "" {
			hashes = append(hashes, task.Torrent.Hash)
		}
	}
	byHash := make(map[string]downloader.TorrentState, len(hashes))
	for batch := range slices.Chunk(hashes, 500) {
		rows, err := w.torrentOperator.ListStates(ctx, downloader.TorrentFilter{Hashes: batch})
		if err != nil {
			// 保留本地任务，让列表在种子状态不可用时仍然可读。
			log.Warnf(ctx, "查询磁力种子状态失败: %v", err)
			continue
		}
		for _, row := range rows {
			byHash[row.Hash] = row
		}
	}
	return byHash
}

func localMagnetTask(task magnet.Task, torrent downloader.TorrentState) MagnetTask {
	dt := MagnetTask{Task: task}
	if task.Status != magnet.TaskStatusInitSuccess {
		return dt
	}
	dt.DownloadStatus = torrent.Status
	dt.DownloadStatusDetail = torrent.StatusDetail
	if torrent.Status == downloader.TorrentStatusDownloaded && torrent.HasFiles {
		dt.Progress = 1
	}
	return dt
}

func (dt *MagnetTask) needsLiveProgress() bool {
	return dt.DownloadStatus != "" && dt.Progress != 1 && needsDownloadStatus(dt.DownloadStatus) && dt.Torrent.Hash != ""
}

func (w *Web) updateMagnetProgress(ctx context.Context, tasks []MagnetTask) error {
	var hashes []string
	for _, dt := range tasks {
		if dt.needsLiveProgress() {
			hashes = append(hashes, dt.Torrent.Hash)
		}
	}
	live, err := w.liveStatuses(ctx, hashes)
	if err != nil {
		return err
	}
	for i := range tasks {
		dt := &tasks[i]
		ds, ok := live[dt.Torrent.Hash]
		if !ok || !dt.needsLiveProgress() {
			continue
		}
		dt.DownloadSpeed = ds.DownloadSpeed
		dt.Progress = ds.Progress
		if ds.Size > 0 {
			dt.Torrent.Size = ds.Size
		}
		dt.DownloadStatus = ds.Status
		dt.DownloadStatusDetail = ds.Error
	}
	return nil
}

func (w *Web) GetMagnetTask(ctx context.Context, taskID string) (MagnetTask, error) {
	task, err := w.magnet.GetTask(ctx, taskID)
	if err != nil {
		return MagnetTask{}, err
	}
	torrent, err := w.torrentOperator.Get(ctx, task.Torrent.Hash)
	if err != nil {
		return MagnetTask{}, err
	}
	tasks := []MagnetTask{localMagnetTask(task, torrent.State())}
	if err := w.updateMagnetProgress(ctx, tasks); err != nil {
		return MagnetTask{}, err
	}
	return w.fillLinkFile(ctx, tasks[0], torrent)
}

func (w *Web) fillLinkFile(ctx context.Context, mt MagnetTask, torrent downloader.Torrent) (MagnetTask, error) {
	// 尚未确认或完成下载的任务仍可编辑文件，两种状态都没有可转移文件。
	mt.CompletedFiles = torrent.FileNames
	available, _ := mt.Task.TransferableFiles(torrent)
	for _, file := range available {
		mt.TransferableFiles = append(mt.TransferableFiles, file.FileName)
	}
	var paths []string
	var selected []int
	for i, file := range mt.Torrent.Files {
		if !magnet.IsMediaCandidate(file.FileName) {
			continue
		}
		mt.MediaCandidates = append(mt.MediaCandidates, file.FileName)
		if file.Media && file.Download {
			paths = append(paths, filepath.Join(torrent.Path, file.FileName))
			selected = append(selected, i)
		}
	}
	records, err := w.transfersForOrigins(ctx, paths)
	if err != nil {
		return MagnetTask{}, err
	}
	for i, index := range selected {
		// 记录被移除时也要清空旧链接。
		mt.Torrent.Files[index].LinkFile = records[paths[i]].NewFile
	}
	return mt, nil
}

func (w *Web) DeleteMagnetTask(ctx context.Context, taskID string, deleteFiles bool) error {
	if deleteFiles {
		files, _, err := w.magnet.ListTasks(ctx, magnet.ListTasksReq{
			TaskIDs: []string{taskID},
		})
		if err != nil {
			return err
		}
		for _, file := range files {
			if err := w.DeleteTorrent(ctx, DeleteTorrentReq{
				Hash:              file.Torrent.Hash,
				DeleteOriginFiles: true,
			}); err != nil {
				return err
			}
		}
	} else {
		torrents, _, err := w.torrentOperator.List(ctx, downloader.TorrentFilter{
			TaskID: taskID,
		})
		if err != nil {
			return err
		}
		var originFiles []string
		for _, t := range torrents {
			for _, name := range t.FileNames {
				originFiles = append(originFiles, filepath.Join(t.Path, name))
			}
		}
		if len(originFiles) > 0 {
			if err := w.transfer.DeleteTransferCache(ctx, transfer.DeleteFileTransferredReq{
				OriginFiles: originFiles,
			}); err != nil {
				return err
			}
		}
		if err := w.torrentOperator.DeleteByTaskID(ctx, taskID); err != nil {
			return err
		}
	}
	return w.magnet.DeleteTask(ctx, taskID)
}

func (w *Web) ListDirs(ctx context.Context, path string) (ListDirsResp, error) {
	if path == "" {
		return ListDirsResp{}, errors.New("请传入有效的路径")
	}

	if err := ctx.Err(); err != nil {
		return ListDirsResp{}, err
	}
	path = filepath.Clean(path)
	entries, err := os.ReadDir(path)
	if err != nil {
		return ListDirsResp{}, err
	}

	dirs := make([]DirInfo, 0)
	files := make([]FileInfo, 0)

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return ListDirsResp{}, err
		}
		if entry.IsDir() {
			dirs = append(dirs, DirInfo{Path: filepath.Join(path, entry.Name()), Name: entry.Name()})
		} else if utils.IsSubtitleFile(entry.Name()) {
			info, err := entry.Info()
			if err != nil {
				// 目录读取期间文件可能已移动。
				continue
			}
			files = append(files, FileInfo{
				Path: filepath.Join(path, entry.Name()),
				Name: entry.Name(),
				Size: info.Size(),
			})
		}
	}

	err = utils.ReadBatch(ctx, len(dirs), func(i int) {
		dirs[i].HasDir, dirs[i].SubtitleCount = dirStats(ctx, dirs[i].Path)
	})
	if err != nil {
		return ListDirsResp{}, err
	}
	return ListDirsResp{
		Dirs:          dirs,
		Files:         files,
		FilePathSplit: string(filepath.Separator),
		FileRoots:     w.getFileRoots(),
	}, nil
}

func (w *Web) getFileRoots() []string {
	if runtime.GOOS == "windows" {
		return w.getWindowsDrives()
	}
	return []string{"/"}
}

func (w *Web) getWindowsDrives() []string {
	drives := make([]string, 0, 26)
	for i := 'A'; i <= 'Z'; i++ {
		drive := string(i) + ":\\"
		if _, err := os.Stat(drive); err == nil {
			drives = append(drives, drive)
		}
	}
	return drives
}

// 子目录只需计数。分批读取，避免收集并排序每个子目录的完整清单。
func dirStats(ctx context.Context, dirPath string) (bool, int) {
	dir, err := os.Open(dirPath)
	if err != nil {
		return false, 0
	}
	defer dir.Close()

	hasDir, subtitles := false, 0
	for ctx.Err() == nil {
		entries, err := dir.ReadDir(256)
		if err != nil && !errors.Is(err, io.EOF) {
			return false, 0
		}
		for _, entry := range entries {
			hasDir = hasDir || entry.IsDir()
			if utils.IsSubtitleFile(entry.Name()) {
				subtitles++
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	return hasDir, subtitles
}
