package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"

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

	duplicateProjects, err := w.detectDuplicateProjects(ctx, bangumis)
	if err != nil {
		return nil, err
	}

	bangumiMap := make(map[episode.SeasonKey]BangumiBase)
	for _, bangumi := range bangumis {
		key := episode.SeasonKey{Name: bangumi.Name, Season: bangumi.Season}
		bangumiBase, ok := bangumiMap[key]
		if !ok {
			bangumiBase = BangumiBase{
				BangumiName:          bangumi.Name,
				Season:               bangumi.Season,
				PosterURL:            bangumi.PosterURL,
				BackdropURL:          bangumi.BackdropURL,
				Overview:             bangumi.Overview,
				Genres:               bangumi.Genres,
				AirWeekday:           bangumi.AirWeekday,
				ReleaseGroups:        make([]ReleaseGroupSubsription, 0),
				HasDuplicateEpisodes: duplicateProjects[key],
				CreatedAt:            bangumi.CreatedAt,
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

func (w *Web) loadDuplicateEpisodesForSub(
	ctx context.Context,
	bangumi subscriber.Bangumi,
	subscriptionID string,
	ts []downloader.Torrent,
) (map[string]subscriber.Bangumi, map[int]bool, error) {
	subs, err := w.subscriber.List(ctx, subscriber.ListBangumiReq{
		Name:   bangumi.Name,
		Season: bangumi.Season,
	})
	if err != nil {
		return nil, nil, err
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
		return subByID, make(map[int]bool), nil
	}

	otherTorrents, _, err := w.torrentOperator.List(ctx, downloader.TorrentFilter{
		SubscriptionIDs: otherSubIDs,
	})
	if err != nil {
		return nil, nil, err
	}
	allTorrents := make([]downloader.Torrent, 0, len(ts)+len(otherTorrents))
	allTorrents = append(allTorrents, ts...)
	allTorrents = append(allTorrents, otherTorrents...)
	return subByID, w.findDuplicateEpisodes(ctx, subByID, allTorrents), nil
}

func (w *Web) buildWebTorrent(ctx context.Context, bangumi subscriber.Bangumi, t downloader.Torrent, transferred map[string]transfer.FileTransferred) (Torrent, bool, error) {
	torrent := Torrent{
		Name:         t.Name,
		Hash:         t.Hash,
		Status:       t.Status,
		StatusDetail: t.StatusDetail,
		RSSGUID:      t.RSSGUID,
		CreatedAt:    t.CreatedAt,
	}
	if t.Status != downloader.TorrentStatusTransferred && t.Status != downloader.TorrentStatusTransferredError {
		ds, err := w.downloader.GetDownloadStatuses(ctx, []string{t.Hash})
		if err != nil {
			return Torrent{}, false, err
		}
		if len(ds) == 0 {
			return Torrent{}, false, nil
		}
		torrent.DownloadSpeed = ds[0].DownloadSpeed
		torrent.Progress = ds[0].Progress
		torrent.Status = ds[0].Status
		torrent.StatusDetail = ds[0].Error
	}

	torrent.Collection, torrent.EpisodePreview = w.torrentPreview(ctx, bangumi, t, transferred)
	return torrent, true, nil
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

	subByID, duplicateEpisodes, err := w.loadDuplicateEpisodesForSub(ctx, bangumi, subscriptionID, ts)
	if err != nil {
		return nil, err
	}
	activeByOrigin, activeByNewFileID, err := w.loadSeasonTransferIndexes(ctx, bangumi)
	if err != nil {
		return nil, err
	}

	torrents := make([]Torrent, 0, len(ts))
	for _, t := range ts {
		torrent, ok, err := w.buildWebTorrent(ctx, bangumi, t, transferred)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}

		w.enrichTorrentStatus(ctx, bangumi, t, subByID, duplicateEpisodes, activeByOrigin, activeByNewFileID, &torrent)
		torrents = append(torrents, torrent)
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

func (w *Web) torrentPreview(ctx context.Context, bangumi subscriber.Bangumi, torrent downloader.Torrent, transferred map[string]transfer.FileTransferred) (bool, EpisodePreview) {
	mediaFiles := w.mediaFileNames(ctx, torrent)
	if len(mediaFiles) > 1 {
		return true, EpisodePreview{}
	}
	if len(mediaFiles) == 1 {
		path := filepath.Join(torrent.Path, mediaFiles[0])
		return false, w.episodePreview(ctx, bangumi, path, transferred[path])
	}
	return false, EpisodePreview{}
}

func (w *Web) mediaFileNames(ctx context.Context, torrent downloader.Torrent) []string {
	names := torrent.FileNames
	if len(names) == 0 && (torrent.Status.IsDownloading() || torrent.Status == downloader.TorrentStatusDownloaded) {
		// 下载完成前，文件清单可能只在下载器里。
		var err error
		names, err = w.downloader.GetTorrentFileNames(ctx, torrent.Hash)
		if err != nil {
			log.Debugf(ctx, "获取种子 %s 的预览文件清单失败: %v", torrent.Hash, err)
			return nil
		}
	}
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
		if err := w.downloader.DeleteTorrent(ctx, req.Hash); err != nil {
			log.Warnf(ctx, "通过下载器删除种子失败，尝试手动清理: %v", err)
			for _, name := range torrent.FileNames {
				filePath := filepath.Join(torrent.Path, name)
				if err := os.Remove(filePath); err != nil && !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("手动清理原始文件失败: %w", err)
				}
			}
			return w.torrentOperator.Delete(ctx, req.Hash)
		}
	}
	return nil
}

func (w *Web) DeleteSubscription(ctx context.Context, subscriptionID string, deleteFiles bool) error {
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
	if err := w.transfer.DeleteTransferCache(ctx, transfer.DeleteFileTransferredReq{
		SubscriptionID: subscriptionID,
	}); err != nil {
		return err
	}
	if err := w.subscriber.DeleteSubscription(ctx, subscriptionID); err != nil {
		return err
	}
	return nil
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
	transferred, err := w.subscriptionTransfers(ctx, torrent.SubscriptionID)
	if err != nil {
		return nil, err
	}
	mediaFiles := w.mediaFileNames(ctx, torrent)
	files := make([]File, 0, len(mediaFiles))
	for _, name := range mediaFiles {
		path := filepath.Join(torrent.Path, name)
		record := transferred[path]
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
	transferredBySub := make(map[string]map[string]transfer.FileTransferred, len(subscriptionMap))
	for subID := range subscriptionMap {
		files, err := w.subscriptionTransfers(ctx, subID)
		if err != nil {
			return ListRecentUpdatedTorrentsResp{}, err
		}
		transferredBySub[subID] = files
	}
	torrentsResp := make([]RecentUpdatedTorrent, 0, len(torrents))
	for _, t := range torrents {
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
			collection, preview := w.torrentPreview(ctx, bangumi, t, transferredBySub[t.SubscriptionID])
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

	downloadTasks := make([]MagnetTask, 0, len(tasks))
	for _, task := range tasks {
		dt, err := w.getMagnetTask(ctx, task)
		if err != nil {
			return ListMagnetTasksResp{}, err
		}
		downloadTasks = append(downloadTasks, dt)
	}
	return ListMagnetTasksResp{
		Total: total,
		Tasks: downloadTasks,
	}, nil
}

func (w *Web) getMagnetTask(ctx context.Context, task magnet.Task) (MagnetTask, error) {
	dt := MagnetTask{
		Task: task,
	}

	// 如果任务状态不是 init success，说明还在等待解析或确认，不需要查询下载状态
	if task.Status != magnet.TaskStatusInitSuccess {
		return dt, nil
	}

	// 查询种子状态
	torrent, err := w.torrentOperator.Get(ctx, task.Torrent.Hash)
	if err != nil {
		log.Warnf(ctx, "查询种子状态失败: %v, taskID: %s, hash: %s", err, task.TaskID, task.Torrent.Hash)
		return dt, nil
	}

	dt.DownloadStatus = torrent.Status
	dt.DownloadStatusDetail = torrent.StatusDetail

	// 如果种子还在下载中，查询下载进度和大小
	if torrent.Status != downloader.TorrentStatusTransferred && torrent.Status != downloader.TorrentStatusTransferredError {
		ds, err := w.downloader.GetDownloadStatuses(ctx, []string{torrent.Hash})
		if err != nil {
			return MagnetTask{}, err
		}
		if len(ds) == 0 {
			return dt, nil
		}
		dt.DownloadSpeed = ds[0].DownloadSpeed
		dt.Progress = ds[0].Progress
		dt.DownloadStatus = ds[0].Status
		dt.DownloadStatusDetail = ds[0].Error
	}
	return dt, nil
}

func (w *Web) GetMagnetTask(ctx context.Context, taskID string) (MagnetTask, error) {
	task, err := w.magnet.GetTask(ctx, taskID)
	if err != nil {
		return MagnetTask{}, err
	}
	mt, err := w.getMagnetTask(ctx, task)
	if err != nil {
		return MagnetTask{}, err
	}
	return w.fillLinkFile(ctx, mt)
}

func (w *Web) fillLinkFile(ctx context.Context, mt MagnetTask) (MagnetTask, error) {
	torrent, err := w.torrentOperator.Get(ctx, mt.Torrent.Hash)
	if err != nil {
		return MagnetTask{}, err
	}

	// 尚未确认或完成下载的任务仍可编辑文件，两种状态都没有可转移文件。
	available, _ := mt.Task.TransferableFiles(torrent)
	for _, file := range available {
		mt.TransferableFiles = append(mt.TransferableFiles, file.FileName)
	}
	for i, file := range mt.Torrent.Files {
		if !magnet.IsMediaCandidate(file.FileName) {
			continue
		}
		mt.MediaCandidates = append(mt.MediaCandidates, file.FileName)
		if file.Media && file.Download {
			linkFile, err := w.transfer.GetTransferFile(ctx, filepath.Join(torrent.Path, file.FileName))
			if err != nil {
				if errors.Is(err, transfer.ErrFileTransferredNotFound) {
					mt.Torrent.Files[i].LinkFile = ""
					continue
				}
				return MagnetTask{}, err
			}
			mt.Torrent.Files[i].LinkFile = linkFile
		}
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

	path = filepath.Clean(path)
	entries, err := os.ReadDir(path)
	if err != nil {
		return ListDirsResp{}, err
	}

	dirs := make([]DirInfo, 0)
	files := make([]FileInfo, 0)

	for _, entry := range entries {
		fullPath := filepath.Join(path, entry.Name())
		if entry.IsDir() {
			hasDir, subtitleCount, _ := w.dirStats(fullPath)
			dirs = append(dirs, DirInfo{
				Path:          fullPath,
				Name:          entry.Name(),
				HasDir:        hasDir,
				SubtitleCount: subtitleCount,
			})
		} else if utils.IsSubtitleFile(entry.Name()) {
			info, _ := entry.Info()
			files = append(files, FileInfo{
				Path: fullPath,
				Name: entry.Name(),
				Size: info.Size(),
			})
		}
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

// dirStats 返回目录下是否包含子目录以及字幕文件数量
func (w *Web) dirStats(dirPath string) (bool, int, []string) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return false, 0, nil
	}

	var (
		hasDir        bool
		subtitleCount int
		subtitleFiles []string
	)
	for _, entry := range entries {
		if entry.IsDir() {
			hasDir = true
		}
		if utils.IsSubtitleFile(entry.Name()) {
			subtitleCount++
			subtitleFiles = append(subtitleFiles, entry.Name())
		}
	}

	return hasDir, subtitleCount, subtitleFiles
}
