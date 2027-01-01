package transfer

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mholt/archives"
	"github.com/pkg/errors"
	"github.com/samber/lo"
	"k8s.io/utils/keymutex"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

//go:generate mockgen -destination transfer_mock.go -source $GOFILE -package $GOPACKAGE

var _ Interface = (*Transfer)(nil)

func NewTransfer(dep Dependency) *Transfer {
	if dep.TorrentLocks == nil {
		dep.TorrentLocks = keymutex.NewHashed(0)
	}
	return &Transfer{
		torrentLocks:    dep.TorrentLocks,
		targetLocks:     keymutex.NewHashed(0),
		episodeLocks:    keymutex.NewHashed(0),
		config:          dep.Config,
		torrentOperator: dep.TorrentOperator,
		subscriber:      dep.Subscriber,
		bfParser:        dep.BangumiFileParser,
		transferFiles:   dep.TransferFiles,
		events:          dep.Events,
		magnetManager:   dep.MagnetManager,
		fontSubsetter:   dep.FontOperator,
	}
}

type subscriptionLookup interface {
	Get(context.Context, string) (subscriber.Bangumi, error)
}

type taskLookup interface {
	GetTask(context.Context, string) (magnet.Task, error)
	ListTasks(context.Context, magnet.ListTasksReq) ([]magnet.Task, int, error)
}

type torrentStore interface {
	Get(context.Context, string) (downloader.Torrent, error)
	List(context.Context, downloader.TorrentFilter) ([]downloader.Torrent, int, error)
	SetTorrentStatus(context.Context, string, downloader.TorrentStatus, string, *downloader.SetTorrentStatusOptions) error
}

type Dependency struct {
	TorrentLocks keymutex.KeyMutex
	Config
	TorrentOperator   torrentStore
	BangumiFileParser bangumifile.Parser
	Subscriber        subscriptionLookup
	TransferFiles     TransferFilesRepo
	Events            *events.Bus
	MagnetManager     taskLookup
	FontOperator      subtitle.Subsetter
}

type EpisodeParser interface {
	Parse(ctx context.Context, fileName string) (int, error)
}

type FileTransfer interface {
	Transfer(ctx context.Context, src, dst string) (originFile string, err error)
}

type TransferFilesRepo interface {
	Set(ctx context.Context, fileTransferred FileTransferred) error
	Get(ctx context.Context, req GetFileTransferredReq) (FileTransferred, error)
	List(ctx context.Context, req ListFileTransferredReq) ([]FileTransferred, error)
	VisitActiveSources(ctx context.Context, visit func(FileTransferred)) error
	Del(ctx context.Context, req DeleteFileTransferredReq) error
}

var ErrFileTransferredNotFound = errors.New("文件转移记录未找到")

type Config struct {
	Interval             int                  `mapstructure:"interval" json:"interval" default:"1"`
	TVPath               string               `mapstructure:"tv_path" json:"tvPath"`
	TVFormat             string               `mapstructure:"tv_format" json:"tvFormat" default:"{name}/Season {season}/{name} {season_episode}"`
	MoviePath            string               `mapstructure:"movie_path" json:"moviePath"`
	MovieFormat          string               `mapstructure:"movie_format" json:"movieFormat" default:"{name} ({year})"`
	TransferType         string               `mapstructure:"transfer_type" json:"transferType"`
	SubtitleRename       SubtitleRenameConfig `mapstructure:"subtitle_rename" json:"subtitleRename"`
	EnableSubtitleSubset bool                 `mapstructure:"enable_subtitle_subset" json:"enableSubtitleSubset"`
	IgnoreSubsetError    bool                 `mapstructure:"ignore_subset_error" json:"ignoreSubsetError"`
}

type SubtitleRenameConfig struct {
	Enabled                     bool     `mapstructure:"enabled" json:"enabled"`
	SimpleChineseRenameExt      string   `mapstructure:"simple_chinese_rename_ext" json:"simpleChineseRenameExt" default:".zh"`
	SimpleChineseExts           []string `mapstructure:"simple_chinese_exts" json:"simpleChineseExts" default:"[\".zh-cn\",\".zh-hans\",\".sc\"]"`
	TraditionalChineseExts      []string `mapstructure:"traditional_chinese_exts" json:"traditionalChineseExts" default:"[\".zh-tw\",\".zh-hk\",\".zh-hant\",\".tc\"]"`
	TraditionalChineseRenameExt string   `mapstructure:"traditional_chinese_rename_ext" json:"traditionalChineseRenameExt" default:".zh-hant"`
}

type Transfer struct {
	torrentLocks    keymutex.KeyMutex
	targetLocks     keymutex.KeyMutex
	episodeLocks    keymutex.KeyMutex
	ticker          *time.Ticker
	config          Config
	torrentOperator torrentStore
	magnetManager   taskLookup
	subscriber      subscriptionLookup
	bfParser        bangumifile.Parser
	transferFiles   TransferFilesRepo
	events          *events.Bus
	fontSubsetter   subtitle.Subsetter
}

func (t *Transfer) Start(ctx context.Context) {
	t.ticker = time.NewTicker(time.Duration(t.config.Interval) * time.Minute)
	go t.run(ctx)
}

func (t *Transfer) run(ctx context.Context) {
	defer t.ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-t.ticker.C:
			t.transferDownloaded(ctx)
		}
	}
}

func (t *Transfer) transferDownloaded(ctx context.Context) {
	torrents, _, err := t.torrentOperator.List(ctx, downloader.TorrentFilter{
		Statuses: []downloader.TorrentStatus{downloader.TorrentStatusDownloaded, downloader.TorrentStatusTransferredError},
	})
	if err != nil {
		log.Errorf(ctx, "transfer: list torrents failed: %v", err)
		return
	}
	for _, torrent := range torrents {
		if err := t.transferWhole(ctx, torrent.Hash, true); err != nil {
			log.Errorf(ctx, "转移种子(%s)失败: %v", torrent.Hash, err)
		}
	}
}

type transferError struct {
	errs    []error
	fileNum int
}

func (t *transferError) Append(err error, fileName string) {
	if t.fileNum == 1 {
		t.errs = append(t.errs, err)
	} else {
		t.errs = append(t.errs, fmt.Errorf("文件 %s 转移失败: %v", fileName, err))
	}
}

func (t *transferError) ErrorOrNil() error {
	if len(t.errs) == 0 {
		return nil
	}
	errMsg := ""
	for _, err := range t.errs {
		errMsg += err.Error() + ";"
	}
	return errors.New(errMsg)
}

func (t *Transfer) prepareTempFontSubsetter(ctx context.Context, torrent downloader.Torrent) (subtitle.Subsetter, func()) {
	if t.fontSubsetter == nil {
		return nil, func() {}
	}
	fontFiles, closeFunc, err := FindTorrentFontFiles(ctx, torrent)
	if err != nil {
		log.Warnf(ctx, "提取种子字体出现异常: %v", err)
	}
	if len(fontFiles) == 0 {
		return nil, closeFunc
	}
	log.Infof(ctx, "从种子中发现 %d 个字体文件", len(fontFiles))
	fontSubsetter, err := t.fontSubsetter.UsingTempFontFiles(ctx, fontFiles)
	if err != nil {
		log.Warnf(ctx, "使用种子临时字体创建字体库失败: %v", err)
	}
	if importRes, collectErr := t.fontSubsetter.CollectFontsFromFiles(ctx, fontFiles); collectErr != nil {
		log.Warnf(ctx, "自动收录种子字体失败: %v", collectErr)
	} else {
		if importRes.ImportedFiles > 0 {
			log.Infof(ctx, "已从种子自动收录 %d 个字体文件（新增 %d 条索引，跳过 %d 个已收录文件）",
				importRes.ImportedFiles, importRes.AddedFaces, importRes.SkippedFiles)
		}
		if len(importRes.FailedDetails) > 0 {
			log.Warnf(ctx, "自动收录种子字体存在 %d 个失败项: %s",
				len(importRes.FailedDetails), formatCollectFailures(importRes.FailedDetails, 5))
		}
	}
	return fontSubsetter, closeFunc
}

func formatCollectFailures(details map[string]string, maxItems int) string {
	names := make([]string, 0, len(details))
	for name := range details {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, min(len(names), maxItems))
	for i, name := range names {
		if i >= maxItems {
			parts = append(parts, fmt.Sprintf("... 共 %d 项", len(names)))
			break
		}
		parts = append(parts, fmt.Sprintf("%s(%s)", name, details[name]))
	}
	return strings.Join(parts, "; ")
}

func resolveTorrentTransferStatus(warning string, err error) (downloader.TorrentStatus, string) {
	if err == nil {
		return downloader.TorrentStatusTransferred, warning
	}
	detail := err.Error()
	if warning != "" {
		detail += "\n" + warning
	}
	return downloader.TorrentStatusTransferredError, detail
}

func (t *Transfer) transferTorrent(ctx context.Context, torrent downloader.Torrent, auto bool) error {
	if torrent.SubscriptionID == "" {
		_, err := t.transferMagnet(ctx, torrent, torrent.TaskID, nil, auto)
		return err
	}
	fontSubsetter, closeFunc := t.prepareTempFontSubsetter(ctx, torrent)
	defer closeFunc()
	err := t.transferTorrentForSubscribe(ctx, torrent, fontSubsetter, auto)
	if setErr := t.setTransferStatus(ctx, torrent, "", err); setErr != nil {
		return setErr
	}
	if err == nil {
		t.events.SubscriptionTorrentTransferred.Publish(ctx, events.SubscriptionTorrentTransferred{Hash: torrent.Hash, Auto: auto})
	}
	return err
}

func (t *Transfer) setTransferStatus(ctx context.Context, torrent downloader.Torrent, warning string, err error) error {
	transferState, transferDetail := resolveTorrentTransferStatus(warning, err)
	if setErr := t.torrentOperator.SetTorrentStatus(ctx, torrent.Hash, transferState, transferDetail, &downloader.SetTorrentStatusOptions{
		TransferType: t.config.TransferType,
	}); setErr != nil {
		return errors.WithMessagef(setErr, "设置种子(%s)转移状态失败", torrent.Hash)
	}
	return nil
}

func (t *Transfer) transferTorrentForSubscribe(ctx context.Context, torrent downloader.Torrent, fontSubsetter subtitle.Subsetter, auto bool) error {
	fileNames := torrent.FileNames
	transferErr := &transferError{fileNum: len(fileNames)}
	for _, fileName := range fileNames {
		path := filepath.Join(torrent.Path, fileName)
		if !utils.IsMediaFile(path) {
			continue
		}
		result, alreadyUpToDate := t.transferFileForSubscribe(ctx, torrent, path, fileName, fontSubsetter, auto)
		if alreadyUpToDate {
			continue
		}
		t.events.SubscriptionFileProcessed.Publish(ctx, result)
		if err := result.Err; err != nil {
			log.Errorf(ctx, "文件 %s 转移失败： %v", fileName, err)
			transferErr.Append(err, fileName)
		}
	}
	return transferErr.ErrorOrNil()
}

func (t *Transfer) transferFileForSubscribe(ctx context.Context, torrent downloader.Torrent, path, fileName string, fontSubsetter subtitle.Subsetter, auto bool) (events.SubscriptionFileProcessed, bool) {
	result := events.SubscriptionFileProcessed{
		SubscriptionID: torrent.SubscriptionID, Hash: torrent.Hash, RSSGUID: torrent.RSSGUID,
		FileName: fileName, PreviousStatus: torrent.Status, Outcome: events.FileFailed,
	}
	bangumi, err := t.subscriber.Get(ctx, torrent.SubscriptionID)
	if err != nil {
		result.Err = errors.WithMessage(err, "文件转移时获取番剧信息失败")
		return result, false
	}
	media := bangumi.EventMedia()
	result.Media = &media
	meta := Meta{
		ChineseName:     bangumi.Name,
		Year:            bangumi.Year,
		Season:          bangumi.Season,
		EpisodeLocation: bangumi.EpisodeLocation,
		EpisodeOffset:   bangumi.EpisodeOffset,
		FileName:        fileName,
		FilePath:        path,
		SubscriptionID:  torrent.SubscriptionID,
		ReleaseGroup:    bangumi.ReleaseGroup,
		FontSubsetter:   fontSubsetter,
	}
	log.Infof(ctx, "开始转移文件 %s", meta.FileName)
	bf, err := t.bfParser.Parse(ctx, meta.FileName,
		bangumifile.WithEpisodeLocation(meta.EpisodeLocation),
		bangumifile.WithEpisodeOffset(meta.EpisodeOffset),
	)
	if err != nil {
		result.Err = err
		return result, false
	}
	result.Episode = bf.Episode

	newFileID := fmt.Sprintf("%s/%d/%d", meta.ChineseName, meta.Season, result.Episode)
	newFilePathWithoutExt := t.generateNewFilePath(t.config.TVFormat, meta, result.Episode)

	_, newFilePath, outcome, err := t.reconcileOneMedia(ctx, meta, newFilePathWithoutExt, newFileID, bangumi.Priority, auto)
	if err != nil {
		result.Err = errors.WithMessage(err, "转移文件失败")
		return result, false
	}
	switch outcome {
	case reconcileSkippedByPriority:
		result.Outcome = events.FileSkippedByPriority
		return result, false
	case reconcileAlreadyUpToDate:
		return result, true
	default:
		result.Outcome, result.LibraryPath = events.FileTransferred, newFilePath
		return result, false
	}
}

type reconcileOutcome int

const (
	reconcileTransferred reconcileOutcome = iota
	reconcileSkippedByPriority
	reconcileAlreadyUpToDate
)

func (t *Transfer) getTransferRecord(ctx context.Context, req GetFileTransferredReq) (FileTransferred, bool, error) {
	rec, err := t.transferFiles.Get(ctx, req)
	if err != nil {
		if errors.Is(err, ErrFileTransferredNotFound) {
			return FileTransferred{}, false, nil
		}
		return FileTransferred{}, false, err
	}
	return rec, true, nil
}

func (t *Transfer) checkSubscriptionTakeover(ctx context.Context, occupant FileTransferred, newFileName string, newPriority int) (bool, error) {
	if occupant.SubscriptionID == "" {
		occupied, err := t.hasMagnetOwner(ctx, occupant)
		if err != nil {
			return false, errors.WithMessage(err, "确认磁力任务归属失败")
		}
		if occupied {
			return false, errors.Errorf("目标文件 %s 已被磁力任务占用，请先删除对应磁力任务", occupant.NewFile)
		}
		return true, nil
	}
	bangumi, err := t.subscriber.Get(ctx, occupant.SubscriptionID)
	if err != nil {
		if errors.Is(err, subscriber.ErrSubscriberNotFound) {
			return true, nil
		}
		return false, errors.WithMessage(err, "获取番剧信息失败")
	}
	if bangumi.Priority > newPriority {
		log.Infof(ctx, "文件 %s 已存在更高优先级的版本，跳过转移", newFileName)
		return false, nil
	}
	log.Infof(ctx, "文件 %s 优先级(%d)不低于现有文件优先级(%d)，将覆盖现有文件",
		newFileName, newPriority, bangumi.Priority)
	return true, nil
}

func (t *Transfer) reconcileOneMedia(
	ctx context.Context,
	meta Meta,
	newFilePathWithoutExt string,
	newFileID string,
	priority int,
	auto bool,
) (string, string, reconcileOutcome, error) {
	cleanOrigin := filepath.Clean(meta.FilePath)
	meta.FilePath = cleanOrigin
	// 补下载沿用已入库视频的目标，即使用户同时修改了集号或命名模板。
	automaticMagnet := auto && meta.SubscriptionID == ""
	if automaticMagnet {
		record, found, err := t.getTransferRecord(ctx, GetFileTransferredReq{OriginFile: cleanOrigin})
		if err != nil {
			return "", "", reconcileTransferred, err
		}
		if found {
			newFilePathWithoutExt = utils.GetFileBaseName(record.NewFile)
		}
	}
	newFilePath := filepath.Clean(newFilePathWithoutExt + filepath.Ext(meta.FileName))
	targetKey := filepath.Clean(newFilePathWithoutExt)

	// 种子锁 → 剧集锁 → 路径锁。清理旧路径时先释放新路径锁，同一时刻只持一把路径锁。
	if newFileID != "" {
		t.episodeLocks.LockKey(newFileID)
		defer t.episodeLocks.UnlockKey(newFileID)
	}

	var (
		written      map[string]struct{}
		crossCleanup []string
		outcome      reconcileOutcome
		reconcileErr error
	)

	func() {
		t.targetLocks.LockKey(targetKey)
		defer t.targetLocks.UnlockKey(targetKey)

		originRecord, hasOrigin, err := t.getTransferRecord(ctx, GetFileTransferredReq{OriginFile: cleanOrigin})
		if err != nil {
			reconcileErr = errors.WithMessage(err, "查询源转移记录失败")
			return
		}
		if automaticMagnet {
			if err := checkSupplementTarget(meta, originRecord, hasOrigin, newFilePath); err != nil {
				reconcileErr = err
				return
			}
		}
		if hasOrigin && originRecord.SubscriptionID == "" && meta.SubscriptionID != "" {
			if _, err := t.checkSubscriptionTakeover(ctx, originRecord, meta.FileName, priority); err != nil {
				reconcileErr = err
				return
			}
		}
		if auto && hasOrigin && originRecord.SubscriptionID == meta.SubscriptionID && filepath.Clean(originRecord.NewFile) == newFilePath {
			if _, statErr := os.Stat(newFilePath); statErr == nil {
				outcome = reconcileAlreadyUpToDate
				if meta.SubscriptionID == "" {
					outcome, reconcileErr = t.syncMagnetCompanions(ctx, meta, newFilePathWithoutExt)
				}
				return
			}
		}

		var displaced []FileTransferred
		addDisplaced := func(rec FileTransferred) {
			if filepath.Clean(rec.OriginFile) == cleanOrigin {
				return
			}
			for _, existing := range displaced {
				if filepath.Clean(existing.OriginFile) == filepath.Clean(rec.OriginFile) {
					return
				}
			}
			displaced = append(displaced, rec)
		}

		if newFileID != "" {
			slotRecord, hasSlot, err := t.getTransferRecord(ctx, GetFileTransferredReq{NewFileID: newFileID})
			if err != nil {
				reconcileErr = errors.WithMessage(err, "获取转移记录失败")
				return
			}
			if hasSlot && filepath.Clean(slotRecord.OriginFile) != cleanOrigin {
				allowed, err := t.checkSubscriptionTakeover(ctx, slotRecord, meta.FileName, priority)
				if err != nil {
					reconcileErr = err
					return
				}
				if !allowed {
					outcome = reconcileSkippedByPriority
					return
				}
				addDisplaced(slotRecord)
			}
		}

		targetRecord, hasTarget, err := t.getTransferRecord(ctx, GetFileTransferredReq{NewFile: newFilePath})
		if err != nil {
			reconcileErr = errors.WithMessage(err, "获取目标转移记录失败")
			return
		}
		if hasTarget && filepath.Clean(targetRecord.OriginFile) != cleanOrigin {
			if automaticMagnet {
				reconcileErr = errors.Errorf("补下载目标已被其他文件占用: %s", newFilePath)
				return
			}
			if meta.SubscriptionID != "" {
				allowed, err := t.checkSubscriptionTakeover(ctx, targetRecord, meta.FileName, priority)
				if err != nil {
					reconcileErr = err
					return
				}
				if !allowed {
					outcome = reconcileSkippedByPriority
					return
				}
			}
			addDisplaced(targetRecord)
		}

		if _, statErr := os.Stat(cleanOrigin); statErr != nil {
			reconcileErr = errors.Wrap(statErr, "无法读取下载文件")
			return
		}

		stage := newStageTracker()
		written = make(map[string]struct{})
		if !sameFileOnDisk(t.config.TransferType, cleanOrigin, newFilePath) {
			if err := stage.prepareOverwrite(newFilePath); err != nil {
				reconcileErr = errors.WithMessage(err, "准备覆盖目标文件失败")
				return
			}
			if _, err := GetFileTransfer(t.config.TransferType).Transfer(ctx, cleanOrigin, newFilePath); err != nil {
				stage.rollback(ctx)
				reconcileErr = errors.WithMessage(err, "文件转移失败")
				return
			}
		}
		written[newFilePath] = struct{}{}

		relatedFiles, err := t.transferRelatedFiles(ctx, meta, newFilePathWithoutExt, stage)
		if err != nil {
			stage.rollback(ctx)
			reconcileErr = errors.WithMessage(err, "转移相关文件失败")
			return
		}
		for _, f := range relatedFiles {
			written[filepath.Clean(f)] = struct{}{}
		}

		if err := t.transferFiles.Set(ctx, FileTransferred{
			OriginFile:     cleanOrigin,
			BangumiName:    meta.ChineseName,
			Season:         meta.Season,
			SubscriptionID: meta.SubscriptionID,
			NewFile:        newFilePath,
			NewFileID:      newFileID,
		}); err != nil {
			stage.rollback(ctx)
			reconcileErr = errors.WithMessage(err, "更新转移记录失败")
			return
		}
		stage.commit(ctx)

		// 同目标锁内的旧路径直接清理；跨目标锁的旧路径留到释放当前锁后再独立加锁并二次确认归属，避免 AB-BA 死锁。
		if hasOrigin && originRecord.NewFile != "" && filepath.Clean(originRecord.NewFile) != newFilePath {
			oldPath := filepath.Clean(originRecord.NewFile)
			if _, kept := written[oldPath]; !kept {
				oldKey := filepath.Clean(utils.GetFileBaseName(oldPath))
				if oldKey == targetKey {
					if err := os.Remove(oldPath); err != nil && !errors.Is(err, os.ErrNotExist) {
						log.Warnf(ctx, "删除已迁走旧媒体库文件 %s 失败: %v", oldPath, err)
					}
					cleanOrphansIfNoVideo(ctx, oldPath)
				} else {
					crossCleanup = append(crossCleanup, oldPath)
				}
			}
		}
		for _, old := range displaced {
			if old.NewFile == "" {
				continue
			}
			oldPath := filepath.Clean(old.NewFile)
			oldKey := filepath.Clean(utils.GetFileBaseName(oldPath))
			if oldKey == targetKey {
				if oldPath != newFilePath {
					if _, kept := written[oldPath]; !kept {
						if err := os.Remove(oldPath); err != nil && !errors.Is(err, os.ErrNotExist) {
							log.Warnf(ctx, "删除被替换旧媒体库文件 %s 失败: %v", oldPath, err)
						}
					}
				}
				cleanStaleCompanions(ctx, oldPath, written)
				cleanOrphansIfNoVideo(ctx, oldPath)
			} else {
				crossCleanup = append(crossCleanup, oldPath)
			}
		}
	}()

	if reconcileErr != nil {
		return "", "", reconcileTransferred, reconcileErr
	}
	if outcome != reconcileTransferred {
		return cleanOrigin, newFilePath, outcome, nil
	}
	for _, oldPath := range crossCleanup {
		t.cleanupUnownedOldPath(ctx, oldPath, written)
	}
	return cleanOrigin, newFilePath, reconcileTransferred, nil
}

func (t *Transfer) cleanupUnownedOldPath(ctx context.Context, oldPath string, keep map[string]struct{}) {
	oldKey := filepath.Clean(utils.GetFileBaseName(oldPath))
	t.targetLocks.LockKey(oldKey)
	defer t.targetLocks.UnlockKey(oldKey)

	if _, stillOwned, err := t.getTransferRecord(ctx, GetFileTransferredReq{NewFile: oldPath}); err != nil {
		log.Warnf(ctx, "确认旧媒体库文件 %s 归属失败，跳过清理: %v", oldPath, err)
		return
	} else if stillOwned {
		return
	}
	if _, kept := keep[oldPath]; !kept {
		if err := os.Remove(oldPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warnf(ctx, "删除旧媒体库文件 %s 失败: %v", oldPath, err)
		}
	}
	cleanOrphansIfNoVideo(ctx, oldPath)
}

// 生成新文件的路径，不包含扩展名
func (t *Transfer) generateNewFilePath(format string, meta Meta, episode int) string {
	result := t.replaceCommonVar(format, meta)

	episodeStr := strconv.Itoa(episode)
	result = strings.ReplaceAll(result, "{episode}", episodeStr)

	seasonStr := strconv.Itoa(meta.Season)
	result = strings.ReplaceAll(result, "{season}", seasonStr)

	seasonEpisode := fmt.Sprintf("S%sE%s", utils.FormatNumber(meta.Season), utils.FormatNumber(episode))
	result = strings.ReplaceAll(result, "{season_episode}", seasonEpisode)

	return filepath.Join(t.config.TVPath, result)
}

func (t *Transfer) replaceCommonVar(format string, meta Meta) string {
	result := strings.ReplaceAll(format, "{name}", meta.ChineseName)
	result = strings.ReplaceAll(result, "{year}", meta.Year)
	result = strings.ReplaceAll(result, "{release_group}", meta.ReleaseGroup)
	originName := utils.GetFileBaseName(meta.FileName)
	result = strings.ReplaceAll(result, "{origin_name}", originName)
	return result
}

// 视频已经入库，补下载的字幕、音轨仍需同步。沿用目标锁和回滚机制，保留原视频及其记录。
func (t *Transfer) syncMagnetCompanions(ctx context.Context, meta Meta, target string) (reconcileOutcome, error) {
	stage := newStageTracker()
	if _, err := t.transferRelatedFiles(ctx, meta, target, stage); err != nil {
		stage.rollback(ctx)
		return reconcileTransferred, errors.WithMessage(err, "同步关联文件失败")
	}
	if len(stage.entries) == 0 {
		return reconcileAlreadyUpToDate, nil
	}
	stage.commit(ctx)
	return reconcileTransferred, nil
}

func (t *Transfer) transferRelatedFiles(ctx context.Context, meta Meta, newFilePathWithoutExt string, stage *stageTracker) ([]string, error) {
	files, err := utils.FindSameBaseFiles(meta.FilePath)
	if err != nil {
		return nil, errors.WithMessage(err, "获取相关文件列表失败")
	}

	mediaBase := utils.GetFileBaseName(meta.FilePath)
	cleanOrigin := filepath.Clean(meta.FilePath)
	written := make(map[string]struct{})
	var transferred []string

	// 第一遍：需要字体子集化的字幕直接原子输出到媒体库，不再写入下载目录。
	if t.config.EnableSubtitleSubset {
		for _, file := range files {
			if filepath.Clean(file) == cleanOrigin {
				continue
			}
			suffix := strings.TrimPrefix(file, mediaBase)
			if !needsFontSubset(suffix) {
				continue
			}
			replaceDst := filepath.Clean(newFilePathWithoutExt + t.makeFileExt(suffix, true))
			newDst := filepath.Clean(newFilePathWithoutExt + t.makeFileExt(subtitle.SubtitleSubsetExt+suffix, true))
			tmpReplace := replaceDst + ".bbsubtmp"
			tmpNew := newDst + ".bbsubtmp"
			writtenTmp, subsetErr := t.subsetSubtitle(ctx, meta, file, tmpReplace, tmpNew)
			if subsetErr != nil {
				_ = os.Remove(tmpReplace)
				_ = os.Remove(tmpNew)
				if !t.config.IgnoreSubsetError {
					return transferred, errors.WithMessagef(subsetErr, "子集化字幕文件 %s 失败", file)
				}
				log.Warnf(ctx, "子集化字幕文件 %s 失败: %v，跳过", file, subsetErr)
				continue
			}
			if writtenTmp == "" || (writtenTmp != tmpReplace && writtenTmp != tmpNew) {
				continue
			}
			finalDst := replaceDst
			if writtenTmp == tmpNew {
				finalDst = newDst
			}
			if err := installSubset(stage, writtenTmp, finalDst); err != nil {
				return transferred, err
			}
			written[finalDst] = struct{}{}
			transferred = append(transferred, finalDst)
		}
	}

	// 第二遍：链接原始字幕和音轨；已被第一遍子集化覆盖或同目标重名的跳过。
	for _, file := range files {
		if filepath.Clean(file) == cleanOrigin {
			continue
		}
		fileExt := strings.TrimPrefix(file, mediaBase)
		isSubtitle := utils.IsSubtitleFile(fileExt)
		isAudio := utils.IsAudioFile(fileExt)
		if !isSubtitle && !isAudio {
			continue
		}

		dst := filepath.Clean(newFilePathWithoutExt + t.makeFileExt(fileExt, isSubtitle))
		if _, already := written[dst]; already {
			continue
		}
		log.Infof(ctx, "转移相关文件 %s 到 %s", file, dst)
		if !sameFileOnDisk(t.config.TransferType, file, dst) {
			if err := stage.prepareOverwrite(dst); err != nil {
				return transferred, errors.WithMessagef(err, "准备覆盖 %s 文件失败", dst)
			}
			if _, err := GetFileTransfer(t.config.TransferType).Transfer(ctx, file, dst); err != nil {
				return transferred, errors.WithMessagef(err, "转移 %s 文件失败", file)
			}
		}
		written[dst] = struct{}{}
		transferred = append(transferred, dst)
	}

	return transferred, nil
}

// 子集化产物不是源文件的链接，内容不变时保留已有文件。
func installSubset(stage *stageTracker, tmp, dst string) error {
	defer os.Remove(tmp)
	if info, err := os.Lstat(dst); err == nil && info.Mode().IsRegular() {
		if next, err := os.Stat(tmp); err == nil && next.Size() == info.Size() {
			old, oldErr := os.ReadFile(dst)
			data, readErr := os.ReadFile(tmp)
			if oldErr == nil && readErr == nil && bytes.Equal(old, data) {
				return nil
			}
		}
	}
	if err := stage.prepareOverwrite(dst); err != nil {
		return errors.WithMessagef(err, "准备写入子集化字幕 %s 失败", dst)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return errors.WithMessagef(err, "写入子集化字幕 %s 失败", dst)
	}
	return nil
}

func needsFontSubset(suffix string) bool {
	ext := strings.ToLower(filepath.Ext(suffix))
	return (ext == ".ass" || ext == ".ssa") && !strings.Contains(suffix, subtitle.SubtitleSubsetExt)
}

func (t *Transfer) makeFileExt(fileExt string, isSubtitle bool) string {
	if !isSubtitle || !t.config.SubtitleRename.Enabled {
		return fileExt
	}
	fileExt = strings.ToLower(fileExt)
	for _, ext := range t.config.SubtitleRename.SimpleChineseExts {
		if strings.Contains(fileExt, ext) {
			return strings.ReplaceAll(fileExt, ext, t.config.SubtitleRename.SimpleChineseRenameExt)
		}
	}
	for _, ext := range t.config.SubtitleRename.TraditionalChineseExts {
		if strings.Contains(fileExt, ext) {
			return strings.ReplaceAll(fileExt, ext, t.config.SubtitleRename.TraditionalChineseRenameExt)
		}
	}
	return fileExt
}

type taskMedia struct {
	kind downloader.DownloadType
	file magnet.TorrentFile
	meta Meta
}

func (t *Transfer) transferTaskFiles(ctx context.Context, torrent downloader.Torrent, task magnet.Task, selected []magnet.TorrentFile, fontSubsetter subtitle.Subsetter, auto bool) (events.MagnetTaskTransferProcessed, MagnetTransferResult) {
	files := MagnetTransferResult{Succeeded: []string{}, Skipped: []string{}, Failed: []MagnetTransferFailure{}}
	result := events.MagnetTaskTransferProcessed{
		Hash: torrent.Hash, TaskID: torrent.TaskID, TorrentName: torrent.Name, PreviousStatus: torrent.Status,
	}
	var err error
	result.Media = &events.Media{Name: task.Meta.ChineseName, TMDBID: task.Meta.TMDBID, ReleaseGroup: task.Meta.ReleaseGroup}
	if fontSubsetter == nil {
		fontSubsetter = t.fontSubsetter
	}
	var media []taskMedia
	for _, file := range selected {
		name := file.FileName
		meta := Meta{
			ChineseName:   task.Meta.ChineseName,
			Year:          task.Meta.Year,
			FileName:      name,
			FilePath:      filepath.Join(torrent.Path, name),
			ReleaseGroup:  task.Meta.ReleaseGroup,
			FontSubsetter: fontSubsetter,
		}
		if file.Meta != nil {
			meta.ChineseName = file.Meta.ChineseName
			meta.Year = file.Meta.Year
		}
		media = append(media, taskMedia{file.MediaType(task.DownloadType), file, meta})
	}

	if t.config.EnableSubtitleSubset {
		missing := prepareTaskSubtitles(ctx, torrent.Path, media, fontSubsetter)
		if len(missing) > 0 {
			if t.config.IgnoreSubsetError {
				result.Warning = "字幕子集化警告：" + missing.Error()
			} else {
				err = missing
				for _, m := range media {
					files.Failed = append(files.Failed, MagnetTransferFailure{m.file.FileName, missing.Error()})
				}
			}
		}
	}
	result.Transferred = make(map[string]string)
	if err == nil {
		transferErr := &transferError{fileNum: len(media)}
		for _, m := range media {
			var newPathWithoutExt string
			if m.kind == downloader.DownloadTypeTV {
				m.meta.Season = m.file.Season
				newPathWithoutExt = t.generateNewFilePath(t.config.TVFormat, m.meta, m.file.Episode)
			} else {
				newPathWithoutExt = filepath.Join(t.config.MoviePath, t.replaceCommonVar(t.config.MovieFormat, m.meta))
			}
			origin, dest, outcome, fileErr := t.reconcileOneMedia(ctx, m.meta, newPathWithoutExt, "", 0, auto)
			if fileErr != nil {
				log.Errorf(ctx, "文件 %s 转移失败：%v", m.file.FileName, fileErr)
				transferErr.Append(fileErr, m.file.FileName)
				files.Failed = append(files.Failed, MagnetTransferFailure{m.file.FileName, fileErr.Error()})
			} else if outcome == reconcileAlreadyUpToDate {
				files.Skipped = append(files.Skipped, m.file.FileName)
			} else {
				result.Transferred[origin] = dest
				files.Succeeded = append(files.Succeeded, m.file.FileName)
			}
		}
		err = transferErr.ErrorOrNil()
	}
	result.Err = err
	return result, files
}

// isFontArchive 判断文件名是否为包含 "fonts" 的压缩包
func isFontArchive(filename string) bool {
	// 确保只处理文件名，不包含路径
	baseName := filepath.Base(filename)

	// 检查文件名是否包含 "fonts"（不区分大小写）
	if !strings.Contains(strings.ToLower(baseName), "fonts") {
		return false
	}

	// 检查文件扩展名是否为压缩包格式
	ext := strings.ToLower(filepath.Ext(baseName))
	archiveExtensions := map[string]struct{}{
		".zip":     {},
		".rar":     {},
		".7z":      {},
		".tar":     {},
		".gz":      {},
		".tar.gz":  {},
		".bz2":     {},
		".tar.bz2": {},
		".xz":      {},
		".tar.xz":  {},
	}

	// 检查 .tar.gz 等复合扩展名
	if strings.HasSuffix(strings.ToLower(baseName), ".tar.gz") {
		return true
	}
	if strings.HasSuffix(strings.ToLower(baseName), ".tar.bz2") {
		return true
	}
	if strings.HasSuffix(strings.ToLower(baseName), ".tar.xz") {
		return true
	}

	_, isArchive := archiveExtensions[ext]
	return isArchive
}

const maxTorrentArchiveExtractBytes int64 = 512 * 1024 * 1024

// extractArchive 解压压缩包到指定目录（带路径穿越防护与体积上限）。
func extractArchive(ctx context.Context, archivePath, extractDir string) error {
	cleanRoot, err := filepath.Abs(extractDir)
	if err != nil {
		return errors.WithMessagef(err, "解析解压目录 %s 失败", extractDir)
	}

	// 打开压缩文件
	file, err := os.Open(archivePath)
	if err != nil {
		return errors.WithMessagef(err, "打开压缩文件 %s 失败", archivePath)
	}
	defer file.Close()

	// 识别压缩格式
	format, stream, err := archives.Identify(ctx, archivePath, file)
	if err != nil {
		return errors.WithMessagef(err, "识别压缩格式失败: %s", archivePath)
	}

	// 检查是否为支持的解压缩器
	extractor, ok := format.(archives.Extractor)
	if !ok {
		return errors.Errorf("不支持的压缩格式: %s", archivePath)
	}

	var totalExtracted int64
	err = extractor.Extract(ctx, stream, func(ctx context.Context, f archives.FileInfo) error {
		normalized := strings.ReplaceAll(f.NameInArchive, `\`, "/")
		targetPath := filepath.Clean(filepath.Join(cleanRoot, filepath.FromSlash(normalized)))
		rel, relErr := filepath.Rel(cleanRoot, targetPath)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return errors.Errorf("压缩包条目路径越界: %s", f.NameInArchive)
		}
		if f.IsDir() {
			return os.MkdirAll(targetPath, 0755)
		}
		if f.LinkTarget != "" {
			return nil
		}
		remaining := maxTorrentArchiveExtractBytes - totalExtracted
		if remaining <= 0 {
			return errors.Errorf("压缩包 %s 解压总大小超过上限", filepath.Base(archivePath))
		}
		// 创建目标文件所在的目录
		if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
			return err
		}
		outFile, err := os.Create(targetPath)
		if err != nil {
			return err
		}
		srcFile, err := f.Open()
		if err != nil {
			_ = outFile.Close()
			return err
		}
		limit := min(subtitle.MaxFontFileSize, remaining)
		n, copyErr := io.Copy(outFile, io.LimitReader(srcFile, limit+1))
		closeSrcErr := srcFile.Close()
		closeOutErr := outFile.Close()
		if copyErr != nil {
			_ = os.Remove(targetPath)
			return copyErr
		}
		if closeSrcErr != nil {
			_ = os.Remove(targetPath)
			return closeSrcErr
		}
		if closeOutErr != nil {
			_ = os.Remove(targetPath)
			return closeOutErr
		}
		if n > limit {
			_ = os.Remove(targetPath)
			return errors.Errorf("压缩包内文件 %s 超过大小上限", f.NameInArchive)
		}
		totalExtracted += n
		return nil
	})
	if err != nil {
		return errors.WithMessagef(err, "解压文件 %s 失败", archivePath)
	}

	return nil
}

// extractFontFilesIsolated 仅将压缩包内的受支持普通字体文件解压到隔离目录（扁平安全命名，防路径穿越和体积爆炸）。
func extractFontFilesIsolated(ctx context.Context, archivePath, extractDir string) ([]string, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return nil, errors.WithMessagef(err, "打开压缩文件 %s 失败", archivePath)
	}
	defer file.Close()

	format, stream, err := archives.Identify(ctx, archivePath, file)
	if err != nil {
		return nil, errors.WithMessagef(err, "识别压缩格式失败: %s", archivePath)
	}
	extractor, ok := format.(archives.Extractor)
	if !ok {
		return nil, errors.Errorf("不支持的压缩格式: %s", archivePath)
	}

	var (
		extractedFiles []string
		totalExtracted int64
		seq            int
	)
	err = extractor.Extract(ctx, stream, func(ctx context.Context, f archives.FileInfo) error {
		if f.IsDir() || f.LinkTarget != "" {
			return nil
		}
		normalized := strings.ReplaceAll(f.NameInArchive, `\`, "/")
		for _, seg := range strings.Split(normalized, "/") {
			if seg == "__MACOSX" {
				return nil
			}
		}
		base := filepath.Base(normalized)
		if base == "" || base == "." || base == ".." || strings.HasPrefix(base, "._") || !utils.IsFontFile(base) {
			return nil
		}
		remaining := maxTorrentArchiveExtractBytes - totalExtracted
		if remaining <= 0 {
			return errors.Errorf("压缩包 %s 解压总大小超过上限", filepath.Base(archivePath))
		}
		seq++
		subDir := filepath.Join(extractDir, fmt.Sprintf("%04d", seq))
		if err := os.MkdirAll(subDir, 0755); err != nil {
			return err
		}
		dstPath := filepath.Join(subDir, base)
		outFile, err := os.Create(dstPath)
		if err != nil {
			return err
		}
		srcFile, err := f.Open()
		if err != nil {
			_ = outFile.Close()
			return err
		}
		limit := min(subtitle.MaxFontFileSize, remaining)
		n, copyErr := io.Copy(outFile, io.LimitReader(srcFile, limit+1))
		closeSrcErr := srcFile.Close()
		closeOutErr := outFile.Close()
		if copyErr != nil {
			_ = os.Remove(dstPath)
			return copyErr
		}
		if closeSrcErr != nil {
			_ = os.Remove(dstPath)
			return closeSrcErr
		}
		if closeOutErr != nil {
			_ = os.Remove(dstPath)
			return closeOutErr
		}
		if n > limit {
			_ = os.Remove(dstPath)
			return errors.Errorf("压缩包内字体 %s 超过大小上限", base)
		}
		totalExtracted += n
		extractedFiles = append(extractedFiles, dstPath)
		return nil
	})
	if err != nil {
		return extractedFiles, errors.WithMessagef(err, "解压字体压缩包 %s 失败", filepath.Base(archivePath))
	}
	return extractedFiles, nil
}

// FindTorrentFontFiles 按种子清单精确提取归属该种子的字体文件及字体压缩包内字体。
// 压缩包始终解压至系统临时目录，绝不写入种子下载目录，保证只读检测安全和并发隔离。
func FindTorrentFontFiles(ctx context.Context, torrent downloader.Torrent) ([]string, func(), error) {
	files, _, closeFunc, err := InspectTorrentFontFiles(ctx, torrent, false)
	return files, closeFunc, err
}

// InspectTorrentFontFiles 按种子清单提取归属该种子的字体文件及字体压缩包内字体。
// 返回已提取字体列表、清单中尚未在磁盘存在的字体/字体包数量、清理函数及错误。
// 当 reportMissing 为 true 时，磁盘缺失的清单字体/字体包同时计入返回错误。
func InspectTorrentFontFiles(ctx context.Context, torrent downloader.Torrent, reportMissing bool) ([]string, int, func(), error) {
	closeFunc := func() {}
	if strings.TrimSpace(torrent.Path) == "" || len(torrent.FileNames) == 0 {
		return nil, 0, closeFunc, nil
	}

	cleanRoot, err := filepath.Abs(torrent.Path)
	if err != nil {
		return nil, 0, closeFunc, fmt.Errorf("解析种子目录失败: %w", err)
	}

	var (
		fontFiles    []string
		tempDirs     []string
		errsList     []string
		missingCount int
		seen         = make(map[string]struct{})
	)
	cleanupAll := func() {
		for _, dir := range tempDirs {
			if rmErr := os.RemoveAll(dir); rmErr != nil {
				log.Warnf(ctx, "清理临时字体目录 %s 失败: %v", dir, rmErr)
			}
		}
	}

	sortedNames := append([]string(nil), torrent.FileNames...)
	sort.Strings(sortedNames)

	for _, relName := range sortedNames {
		normalized := strings.ReplaceAll(relName, `\`, "/")
		fullPath := filepath.Clean(filepath.Join(cleanRoot, filepath.FromSlash(normalized)))
		rel, relErr := filepath.Rel(cleanRoot, fullPath)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		base := filepath.Base(fullPath)
		if strings.HasPrefix(base, "._") {
			continue
		}

		isFont := utils.IsFontFile(base)
		isArchive := !isFont && isFontArchive(base)
		if !isFont && !isArchive {
			continue
		}

		info, statErr := os.Stat(fullPath)
		if statErr != nil {
			if errors.Is(statErr, fs.ErrNotExist) {
				missingCount++
				if reportMissing {
					errsList = append(errsList, fmt.Sprintf("种子清单中的字体 %s 不存在或已被移走", base))
				}
			} else {
				errsList = append(errsList, fmt.Sprintf("读取 %s 失败: %v", base, statErr))
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}

		if isFont {
			if _, dup := seen[fullPath]; !dup {
				seen[fullPath] = struct{}{}
				fontFiles = append(fontFiles, fullPath)
			}
			continue
		}

		tempDir, mkErr := os.MkdirTemp("", "bb-torrent-fonts-*")
		if mkErr != nil {
			errsList = append(errsList, fmt.Sprintf("创建临时目录失败: %v", mkErr))
			continue
		}
		tempDirs = append(tempDirs, tempDir)
		extracted, extractErr := extractFontFilesIsolated(ctx, fullPath, tempDir)
		if extractErr != nil {
			errsList = append(errsList, extractErr.Error())
		}
		for _, f := range extracted {
			if _, dup := seen[f]; !dup {
				seen[f] = struct{}{}
				fontFiles = append(fontFiles, f)
			}
		}
	}

	if len(tempDirs) > 0 {
		closeFunc = cleanupAll
	}
	var retErr error
	if len(errsList) > 0 {
		retErr = errors.New(strings.Join(errsList, "; "))
	}
	return fontFiles, missingCount, closeFunc, retErr
}

// getCommonParent 计算多个目录的公共父目录
func getCommonParent(dirs []string, basePath string) string {
	dirs = lo.Uniq(dirs)
	if len(dirs) == 0 {
		return ""
	}
	if len(dirs) == 1 {
		return dirs[0]
	}

	// 清理basePath
	basePath = filepath.Clean(basePath)

	// 计算每个目录相对于basePath的路径
	var relPaths []string
	for _, dir := range dirs {
		dir = filepath.Clean(dir)

		// 检查目录是否在basePath下
		relPath, err := filepath.Rel(basePath, dir)
		if err != nil || strings.HasPrefix(relPath, "..") {
			// 如果目录不在basePath下，跳过
			continue
		}

		relPaths = append(relPaths, relPath)
	}

	if len(relPaths) == 0 {
		return basePath
	}

	// 找到相对路径的最长公共前缀
	commonPrefix := findLongestCommonPrefix(relPaths)

	// 将公共前缀与basePath组合
	if commonPrefix == "" {
		return basePath
	}

	return filepath.Join(basePath, commonPrefix)
}

// findLongestCommonPrefix 找到字符串数组的最长公共前缀
func findLongestCommonPrefix(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	if len(paths) == 1 {
		return paths[0]
	}

	// 分割所有路径
	parts := make([][]string, len(paths))
	for i, path := range paths {
		if path == "." {
			parts[i] = []string{}
		} else {
			parts[i] = strings.Split(path, string(filepath.Separator))
		}
	}

	// 找最短路径长度
	minLen := len(parts[0])
	for _, p := range parts[1:] {
		if len(p) < minLen {
			minLen = len(p)
		}
	}

	// 逐段比较，找到最长公共前缀
	var common []string
	for i := 0; i < minLen; i++ {
		segment := parts[0][i]
		allMatch := true
		for j := 1; j < len(parts); j++ {
			if parts[j][i] != segment {
				allMatch = false
				break
			}
		}
		if allMatch {
			common = append(common, segment)
		} else {
			break
		}
	}

	return filepath.Join(common...)
}

func (t *Transfer) getFontPath(ctx context.Context, torrent downloader.Torrent) (string, func(), error) {
	return FindTorrentFontDir(ctx, torrent)
}

// FindTorrentFontDir 查找种子目录中的字体目录（含解压后的字体压缩包目录），返回目录路径与清理函数。
func FindTorrentFontDir(ctx context.Context, torrent downloader.Torrent) (string, func(), error) {
	var fontDirs []string
	var tempDirs []string
	closeFunc := func() {} // 默认空实现

	// 确定要遍历的目录
	searchPath := getTorrentSearchPath(torrent)
	if searchPath == "" {
		// 种子没有目录层级，直接跳过
		return "", closeFunc, nil
	}

	walkErr := filepath.WalkDir(searchPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			log.Warnf(ctx, "遍历路径 %s 失败: %v", path, err)
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".fonts_extract_") {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()

		if utils.IsFontFile(name) {
			fontDirs = append(fontDirs, filepath.Dir(path))
			return nil
		}

		if isFontArchive(name) {
			tempDir, err := os.MkdirTemp(filepath.Dir(path), ".fonts_extract_")
			if err != nil {
				log.Warnf(ctx, "创建临时目录失败: %v", err)
				return nil
			}
			tempDirs = append(tempDirs, tempDir)

			if err := extractArchive(ctx, path, tempDir); err != nil {
				log.Warnf(ctx, "解压文件 %s 失败: %v", name, err)
				os.RemoveAll(tempDir)
				tempDirs = tempDirs[:len(tempDirs)-1]
				return nil
			}

			fontDirs = append(fontDirs, tempDir)
		}

		return nil
	})
	if walkErr != nil {
		return "", closeFunc, errors.WithMessage(walkErr, "遍历字体目录失败")
	}

	// 计算公共父目录
	commonParent := getCommonParent(fontDirs, searchPath)

	// 如果有临时目录需要清理，更新 closeFunc
	if len(tempDirs) > 0 {
		closeFunc = func() {
			for _, dir := range tempDirs {
				if err := os.RemoveAll(dir); err != nil {
					log.Warnf(ctx, "清理临时目录 %s 失败: %v", dir, err)
				}
			}
		}
	}

	return commonParent, closeFunc, nil
}

func (t *Transfer) getTorrentSearchPath(torrent downloader.Torrent) string {
	return getTorrentSearchPath(torrent)
}

// getTorrentSearchPath 获取种子的搜索路径
// 如果种子包含目录，返回种子目录路径
// 如果种子没有目录层级，返回空字符串（表示跳过）
func getTorrentSearchPath(torrent downloader.Torrent) string {
	if len(torrent.FileNames) == 0 {
		return ""
	}

	// 检查是否有目录层级
	var fileDirs []string
	hasRootFile := false
	hasSubDirFile := false

	for _, fileName := range torrent.FileNames {
		if !magnet.IsMediaCandidate(fileName) {
			continue
		}
		dir := filepath.Dir(fileName)
		// 如果 dir 不是 "."，说明文件在子目录中
		if dir != "." {
			hasSubDirFile = true
			fileDirs = append(fileDirs, dir)
		} else {
			hasRootFile = true
		}
	}

	// 如果没有目录层级，直接返回空字符串
	if !hasSubDirFile {
		return ""
	}

	// 如果既有根目录文件又有子目录文件，这是混合情况，返回空字符串
	if hasRootFile && hasSubDirFile {
		return ""
	}

	// 找到所有文件的公共父目录
	commonDir := findLongestCommonPrefix(fileDirs)
	if commonDir == "" {
		// 文件分散在不同的顶层目录中，跳过避免遍历整个下载目录
		return ""
	}

	// 返回种子目录的完整路径
	return filepath.Join(torrent.Path, commonDir)
}

func (t *Transfer) Reload(config interface{}) error {
	cfg, ok := config.(*Config)
	if !ok {
		return errors.New("配置类型错误")
	}
	if t.ticker != nil {
		t.ticker.Reset(time.Duration(cfg.Interval) * time.Minute)
	}
	t.config = *cfg
	return nil
}

func (t *Transfer) Transfer(ctx context.Context, hash string) error {
	return t.transferWhole(ctx, hash, false)
}

func (t *Transfer) transferWhole(ctx context.Context, hash string, automatic bool) error {
	t.torrentLocks.LockKey(hash)
	defer t.torrentLocks.UnlockKey(hash)

	torrent, err := t.torrentOperator.Get(ctx, hash)
	if err != nil {
		return errors.WithMessage(err, "获取种子失败")
	}
	if automatic && torrent.Status != downloader.TorrentStatusDownloaded && torrent.Status != downloader.TorrentStatusTransferredError {
		return nil
	}
	// 下载器可能已显示完成，但本地已选文件还未同步。空转移不能写入终态或发完成事件。
	if torrent.SubscriptionID != "" && len(torrent.FileNames) == 0 {
		return errs.NewBadRequest("种子文件清单尚未就绪，请等待同步后重试")
	}
	return t.transferTorrent(ctx, torrent, automatic)
}

func (t *Transfer) DeleteByOriginFile(ctx context.Context, originFile string) error {
	cleanOrigin := filepath.Clean(originFile)
	for {
		record, found, err := t.getTransferRecord(ctx, GetFileTransferredReq{OriginFile: cleanOrigin})
		if err != nil {
			return errors.WithMessage(err, "查询转移记录失败")
		}
		if !found {
			return nil
		}
		if record.NewFile == "" {
			return t.transferFiles.Del(ctx, DeleteFileTransferredReq{OriginFile: cleanOrigin})
		}
		targetKey := filepath.Clean(utils.GetFileBaseName(filepath.Clean(record.NewFile)))
		done, err := t.deleteOwnedUnderTargetLock(ctx, cleanOrigin, targetKey)
		if err != nil || done {
			return err
		}
	}
}

func (t *Transfer) deleteOwnedUnderTargetLock(ctx context.Context, cleanOrigin, targetKey string) (bool, error) {
	t.targetLocks.LockKey(targetKey)
	defer t.targetLocks.UnlockKey(targetKey)

	// 加锁后二次确认归属与锁键，避免并发迁走或覆盖期间错锁删除。
	record, found, err := t.getTransferRecord(ctx, GetFileTransferredReq{OriginFile: cleanOrigin})
	if err != nil {
		return false, errors.WithMessage(err, "查询转移记录失败")
	}
	if !found {
		return true, nil
	}
	if record.NewFile == "" {
		return true, t.transferFiles.Del(ctx, DeleteFileTransferredReq{OriginFile: cleanOrigin})
	}
	nextKey := filepath.Clean(utils.GetFileBaseName(filepath.Clean(record.NewFile)))
	if nextKey != targetKey {
		return false, nil
	}
	if err := os.Remove(record.NewFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, errors.WithMessagef(err, "删除媒体库文件 %s 失败", record.NewFile)
	}
	if err := t.transferFiles.Del(ctx, DeleteFileTransferredReq{OriginFile: cleanOrigin}); err != nil {
		return false, err
	}
	cleanOrphansIfNoVideo(ctx, record.NewFile)
	return true, nil
}

func (t *Transfer) ListTransferFiles(ctx context.Context, req ListFileTransferredReq) ([]FileTransferred, error) {
	return t.transferFiles.List(ctx, req)
}

func (t *Transfer) VisitActiveSources(ctx context.Context, visit func(FileTransferred)) error {
	return t.transferFiles.VisitActiveSources(ctx, visit)
}

func (t *Transfer) DeleteTransferCache(ctx context.Context, req DeleteFileTransferredReq) error {
	return t.transferFiles.Del(ctx, req)
}
