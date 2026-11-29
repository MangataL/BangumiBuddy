package transfer

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mholt/archives"
	"github.com/pkg/errors"
	"github.com/samber/lo"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/notice"
	"github.com/MangataL/BangumiBuddy/internal/scrape"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile"
	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

//go:generate mockgen -destination transfer_mock.go -source $GOFILE -package $GOPACKAGE

var _ Interface = (*Transfer)(nil)

func NewTransfer(dep Dependency) *Transfer {
	ctx, cancel := context.WithCancel(context.Background())

	transfer := &Transfer{
		stop:            cancel,
		config:          dep.Config,
		torrentOperator: dep.TorrentOperator,
		downloader:      dep.Downloader,
		subscriber:      dep.Subscriber,
		bfParser:        dep.BangumiFileParser,
		transferFiles:   dep.TransferFiles,
		notifier:        dep.Notifier,
		magnetManager:   dep.MagnetManager,
		fontSubsetter:   dep.FontOperator,
		scraper:         dep.Scraper,
		washer:          dep.Washer,
	}

	go transfer.run(ctx)
	return transfer
}

type AfterTransferWasher interface {
	AfterTorrentTransfer(ctx context.Context, torrentHash string, auto bool)
}

type Dependency struct {
	Config
	downloader.TorrentOperator
	BangumiFileParser bangumifile.Parser
	Downloader        downloader.Interface
	Subscriber        subscriber.Interface
	TransferFiles     TransferFilesRepo
	Notifier          notice.Notifier
	MagnetManager     magnet.Interface
	FontOperator      subtitle.Subsetter
	Scraper           scrape.Interface
	Washer            AfterTransferWasher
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
	ticker          *time.Ticker
	stop            func()
	config          Config
	torrentOperator downloader.TorrentOperator
	downloader      downloader.Interface
	magnetManager   magnet.Interface
	subscriber      subscriber.Interface
	bfParser        bangumifile.Parser
	transferFiles   TransferFilesRepo
	notifier        notice.Notifier
	fontSubsetter   subtitle.Subsetter
	scraper         scrape.Interface
	washer          AfterTransferWasher
}

func (t *Transfer) run(ctx context.Context) {
	interval := t.config.Interval
	t.ticker = time.NewTicker(time.Duration(interval) * time.Minute)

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
		if err := t.transferTorrent(ctx, torrent, true); err != nil {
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
	fontPath, closeFunc, err := t.getFontPath(ctx, torrent)
	if err != nil {
		log.Warnf(ctx, "尝试获取字体库失败，使用默认字体库: %v", err)
	}
	if fontPath == "" {
		return nil, closeFunc
	}
	log.Infof(ctx, "使用临时字体目录: %s", fontPath)
	fontSubsetter, err := t.fontSubsetter.UsingTempFontDir(ctx, fontPath)
	if err != nil {
		log.Warnf(ctx, "使用临时字体目录创建字体库失败: %v", err)
	}
	return fontSubsetter, closeFunc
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

func (t *Transfer) transferTorrent(ctx context.Context, torrent downloader.Torrent, auto bool) (err error) {
	fontSubsetter, closeFunc := t.prepareTempFontSubsetter(ctx, torrent)
	defer closeFunc()

	var warning string
	if torrent.SubscriptionID != "" {
		err = t.transferTorrentForSubscribe(ctx, torrent, fontSubsetter)
	} else {
		warning, err = t.transferTorrentForTask(ctx, torrent, fontSubsetter)
	}
	transferState, transferDetail := resolveTorrentTransferStatus(warning, err)
	if setErr := t.torrentOperator.SetTorrentStatus(ctx, torrent.Hash, transferState, transferDetail, &downloader.SetTorrentStatusOptions{
		TransferType: t.config.TransferType,
	}); setErr != nil {
		return errors.WithMessagef(setErr, "设置种子(%s)转移状态失败", torrent.Hash)
	}
	if torrent.SubscriptionID != "" && err == nil && t.washer != nil {
		t.washer.AfterTorrentTransfer(ctx, torrent.Hash, auto)
	}
	return err
}

func (t *Transfer) transferTorrentForSubscribe(ctx context.Context, torrent downloader.Torrent, fontSubsetter subtitle.Subsetter) error {
	fileNames := torrent.FileNames
	transferErr := &transferError{fileNum: len(fileNames)}
	for _, fileName := range fileNames {
		path := filepath.Join(torrent.Path, fileName)
		if !utils.IsMediaFile(path) {
			continue
		}
		if err := t.transferFileForSubscribe(ctx, torrent, path, fileName, fontSubsetter); err != nil {
			log.Errorf(ctx, "文件 %s 转移失败： %v", fileName, err)
			transferErr.Append(err, fileName)
		}
	}
	return transferErr.ErrorOrNil()
}

func (t *Transfer) notifySubscriptionTransfer(
	ctx context.Context,
	torrent downloader.Torrent,
	bangumi subscriber.Bangumi,
	fileName, newFilePath string,
	transferred bool,
	transferErr error,
) {
	if !transferred && (torrent.Status == downloader.TorrentStatusTransferredError || transferErr == nil) {
		return
	}
	if err := t.notifier.NoticeSubscriptionTransferred(ctx, notice.NoticeSubscriptionTransferredReq{
		RSSGUID:       torrent.RSSGUID,
		FileName:      fileName,
		BangumiName:   bangumi.Name,
		Season:        bangumi.Season,
		ReleaseGroup:  bangumi.ReleaseGroup,
		Poster:        bangumi.PosterURL,
		MediaFilePath: newFilePath,
		Error:         transferErr,
	}); err != nil {
		log.Warnf(ctx, "通知转移失败: %v", err)
	}
}

func (t *Transfer) finishSubscribeFileTransfer(
	ctx context.Context,
	subscriptionID string,
	bangumi subscriber.Bangumi,
	episode int,
	newFilePath string,
	transferred bool,
) {
	if episode > 0 {
		if err := t.subscriber.HandleEpisodeTransferred(ctx, subscriptionID, episode); err != nil {
			log.Warnf(ctx, "更新订阅信息失败: %v", err)
		}
	}
	if !transferred || !t.scraper.Enable() {
		return
	}
	if err := t.scraper.AddMetadataFillTask(ctx, scrape.AddMetadataFillTaskReq{
		FilePath:    newFilePath,
		TMDBID:      bangumi.TMDBID,
		BangumiName: bangumi.Name,
		PosterURL:   bangumi.PosterURL,
		Season:      bangumi.Season,
		Episode:     episode,
	}); err != nil {
		log.Warnf(ctx, "添加元数据填充任务失败: %v", err)
	}
}

func (t *Transfer) transferFileForSubscribe(ctx context.Context, torrent downloader.Torrent, path, fileName string, fontSubsetter subtitle.Subsetter) error {
	bangumi, err := t.subscriber.Get(ctx, torrent.SubscriptionID)
	if err != nil {
		return errors.WithMessage(err, "文件转移时获取番剧信息失败")
	}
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
	checkPriority := func(ctx context.Context, newFileID string) (bool, error) {
		return t.checkPriority(ctx, newFilePriority{
			newFileID: newFileID,
			fileName:  fileName,
			priority:  bangumi.Priority,
		})
	}

	episode, newFilePath, transferred, err := t.transferFileWithCheckers(ctx, meta, checkPriority)
	t.notifySubscriptionTransfer(ctx, torrent, bangumi, fileName, newFilePath, transferred, err)
	if err != nil {
		return err
	}
	t.finishSubscribeFileTransfer(ctx, torrent.SubscriptionID, bangumi, episode, newFilePath, transferred)
	return nil
}

type newFilePriority struct {
	fileName  string
	priority  int
	newFileID string
}

// 检查优先级，返回是否应该进行转移以及可能的错误
func (t *Transfer) checkPriority(ctx context.Context, newFilePriority newFilePriority) (bool, error) {
	// 从缓存中获取优先级信息
	var priorityToCompare int
	transferred, err := t.transferFiles.Get(ctx, GetFileTransferredReq{
		NewFileID: newFilePriority.newFileID,
	})
	if err != nil {
		if !errors.Is(err, ErrFileTransferredNotFound) {
			return false, errors.WithMessage(err, "获取转移记录失败")
		}
		return true, nil
	} else {
		bangumi, err := t.subscriber.Get(ctx, transferred.SubscriptionID)
		if err != nil {
			if !errors.Is(err, subscriber.ErrSubscriberNotFound) {
				return false, errors.WithMessage(err, "获取番剧信息失败")
			}
			_ = t.transferFiles.Del(ctx, DeleteFileTransferredReq{
				SubscriptionID: transferred.SubscriptionID,
				NewFileID:      transferred.NewFileID,
			})
			return true, nil
		}
		priorityToCompare = bangumi.Priority
	}

	// 比较优先级
	if priorityToCompare > newFilePriority.priority {
		// 缓存的优先级更高，不进行转移
		log.Infof(ctx, "文件 %s 已存在更高优先级的版本，跳过转移", newFilePriority.fileName)
		return false, nil
	}

	// 当前文件优先级更高，删除现有文件
	log.Infof(ctx, "文件 %s 优先级(%d)不低于现有文件优先级(%d)，将覆盖现有文件",
		newFilePriority.fileName, newFilePriority.priority, priorityToCompare)

	if transferred.NewFile == "" {
		log.Warnf(ctx, "转移记录 %s 中没有新文件路径，跳过删除", transferred.NewFileID)
		return true, nil
	}
	_ = t.deleteTransferFiles(ctx, transferred.NewFile,
		withIgnoreNFOFile(),
		withFindBaseFileErrorHook(func(err error) error {
			log.Warnf(ctx, "删除低优先级文件时查找文件出错: %v", err)
			return nil
		}),
		withDeleteTransferFilesHook(func(files []string) {
			log.Infof(ctx, "由于将转移更高优先级的文件 %s，执行删除低优先级文件 %v", newFilePriority.fileName, files)
		}),
		withDeleteTransferFileErrorHook(func(file string, err error) error {
			log.Warnf(ctx, "删除低优先级文件 %s 失败: %v", file, err)
			return nil
		}),
		withDeleteTransferFilesSuccessHook(func(files []string) {
			log.Infof(ctx, "删除低优先级文件 %v 成功", files)
		}),
	)
	return true, nil
}

type transferChecker func(ctx context.Context, newFileID string) (bool, error)

func (t *Transfer) transferFileWithCheckers(ctx context.Context, meta Meta, checkers ...transferChecker) (int, string, bool, error) {
	log.Infof(ctx, "开始转移文件 %s", meta.FileName)
	bf, err := t.bfParser.Parse(ctx, meta.FileName,
		bangumifile.WithEpisodeLocation(meta.EpisodeLocation),
		bangumifile.WithEpisodeOffset(meta.EpisodeOffset),
	)
	if err != nil {
		return 0, "", false, err
	}
	episode := bf.Episode

	newFileID := fmt.Sprintf("%s/%s/%s", meta.ChineseName, strconv.Itoa(meta.Season), strconv.Itoa(episode))

	for _, checker := range checkers {
		shouldTransfer, err := checker(ctx, newFileID)
		if err != nil {
			return 0, "", false, errors.WithMessage(err, "检查优先级失败")
		}
		if !shouldTransfer {
			return episode, "", false, nil
		}
	}

	_, newFilePath, err := t.transferFileForTV(ctx, meta, episode, newFileID)
	if err != nil {
		return 0, "", false, errors.WithMessage(err, "转移文件失败")
	}
	return episode, newFilePath, true, nil
}

func (t *Transfer) transferFileForTV(ctx context.Context, meta Meta, episode int, newFileID string) (originFile string, newFilePath string, err error) {
	// 生成新文件路径
	newFilePathWithoutExt := t.generateNewFilePath(t.config.TVFormat, meta, episode)
	originFile, newFilePath, err = t.transferFile(ctx, newFilePathWithoutExt, meta, newFileID)
	return
}

func (t *Transfer) transferFile(ctx context.Context, newFilePathWithoutExt string, meta Meta, newFileID string) (originFile, newFilePath string, err error) {
	newFilePath = newFilePathWithoutExt + filepath.Ext(meta.FileName)

	// 在转移文件之前，检查是否有旧的转移记录
	// 如果有旧记录，则删除旧的转移记录
	oldTransferred, queryErr := t.transferFiles.Get(ctx, GetFileTransferredReq{
		OriginFile: meta.FilePath,
	})
	if queryErr == nil {
		_ = t.deleteTransferFiles(ctx, oldTransferred.NewFile,
			withFindBaseFileErrorHook(func(err error) error {
				return errors.WithMessage(err, "文件重新转移时，查找旧媒体库转移文件失败，跳过删除已转移媒体库文件")
			}),
			withDeleteTransferFilesHook(func(files []string) {
				log.Infof(ctx, "文件 %s 重新转移，删除旧媒体库转移文件 %v", meta.FileName, files)
			}),
			withDeleteTransferFileErrorHook(func(file string, err error) error {
				log.Warnf(ctx, "文件 %s 重新转移时，删除媒体库文件 %s 失败: %v", meta.FileName, file, err)
				return nil
			}),
			withDeleteTransferFilesSuccessHook(func(files []string) {
				log.Infof(ctx, "文件 %s 重新转移，删除旧媒体库转移文件 %v 成功", meta.FileName, files)
			}),
		)
	} else {
		if !errors.Is(queryErr, ErrFileTransferredNotFound) {
			log.Warnf(ctx, "文件 %s 重新转移时，查询旧媒体库转移文件缓存失败: %v", meta.FileName, queryErr)
		}
	}

	// 执行文件转移
	originFile, err = GetFileTransfer(t.config.TransferType).Transfer(ctx, meta.FilePath, newFilePath)
	if err != nil {
		return "", "", errors.WithMessage(err, "文件转移失败")
	}
	createdFiles := []string{newFilePath}
	rollback := func() {
		for i := len(createdFiles) - 1; i >= 0; i-- {
			if rmErr := os.Remove(createdFiles[i]); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				log.Warnf(ctx, "回滚媒体库文件 %s 失败: %v", createdFiles[i], rmErr)
			}
		}
	}
	// 查找并转移相关的字幕和音频文件
	relatedFiles, err := t.transferRelatedFilesTracked(ctx, meta, newFilePathWithoutExt)
	createdFiles = append(createdFiles, relatedFiles...)
	if err != nil {
		rollback()
		return "", "", errors.WithMessage(err, "转移相关文件失败")
	}
	if err := t.transferFiles.Set(ctx, FileTransferred{
		OriginFile:     originFile,
		BangumiName:    meta.ChineseName,
		Season:         meta.Season,
		SubscriptionID: meta.SubscriptionID,
		NewFile:        newFilePath,
		NewFileID:      newFileID,
	}); err != nil {
		rollback()
		return "", "", errors.WithMessage(err, "更新转移记录失败")
	}
	return originFile, newFilePath, nil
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

var audioExtensions = map[string]struct{}{
	".aac":  {},
	".ac3":  {},
	".dts":  {},
	".flac": {},
	".m4a":  {},
	".mka":  {},
	".mp3":  {},
	".ogg":  {},
}

// 转移相关的字幕和音频文件
func (t *Transfer) transferRelatedFiles(ctx context.Context, meta Meta, newFilePathWithoudExt string) error {
	_, err := t.transferRelatedFilesTracked(ctx, meta, newFilePathWithoudExt)
	return err
}

func (t *Transfer) expandRelatedSubtitleSubsets(
	ctx context.Context,
	meta Meta,
	mediaBase string,
	files []string,
) ([]string, error) {
	newFiles := make([]string, 0, len(files))
	for _, file := range files {
		suffix := strings.TrimPrefix(file, mediaBase)
		if t.config.EnableSubtitleSubset && needsFontSubset(suffix) {
			subsetPath := mediaBase + subtitle.SubtitleSubsetExt + suffix
			newFile, err := t.subsetSubtitle(ctx, meta, file, subsetPath)
			if err != nil {
				if !t.config.IgnoreSubsetError {
					return nil, errors.WithMessagef(err, "子集化字幕文件 %s 失败", file)
				}
				log.Warnf(ctx, "子集化字幕文件 %s 失败: %v，跳过", file, err)
			} else {
				newFiles = append(newFiles, newFile)
			}
		}
		newFiles = append(newFiles, file)
	}
	return newFiles, nil
}

func (t *Transfer) transferRelatedFilesTracked(ctx context.Context, meta Meta, newFilePathWithoudExt string) ([]string, error) {
	files, err := utils.FindSameBaseFiles(meta.FilePath)
	if err != nil {
		return nil, errors.WithMessage(err, "获取相关文件列表失败")
	}

	mediaBase := utils.GetFileBaseName(meta.FilePath)
	newFiles, err := t.expandRelatedSubtitleSubsets(ctx, meta, mediaBase, files)
	if err != nil {
		return nil, err
	}

	var transferred []string
	for _, file := range newFiles {
		if file == meta.FilePath {
			continue
		}
		fileExt := strings.TrimPrefix(file, mediaBase)
		isSubtitle := utils.IsSubtitleFile(fileExt)
		if _, isAudio := audioExtensions[fileExt]; !isSubtitle && !isAudio {
			continue
		}

		newRelatedFilePath := newFilePathWithoudExt + t.makeFileExt(fileExt, isSubtitle)
		log.Infof(ctx, "转移相关文件 %s 到 %s", file, newRelatedFilePath)
		if _, err := GetFileTransfer(t.config.TransferType).Transfer(ctx, file, newRelatedFilePath); err != nil {
			return transferred, errors.WithMessagef(err, "转移 %s 文件失败", file)
		}
		transferred = append(transferred, newRelatedFilePath)
	}

	return transferred, nil
}

func needsFontSubset(suffix string) bool {
	return utils.IsSubtitleFile(suffix) && !strings.Contains(suffix, subtitle.SubtitleSubsetExt)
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

func (t *Transfer) transferTorrentForTask(ctx context.Context, torrent downloader.Torrent, fontSubsetter subtitle.Subsetter) (string, error) {
	task, err := t.magnetManager.GetTask(ctx, torrent.TaskID)
	if err != nil {
		return "", errors.WithMessage(err, "获取任务失败")
	}
	if fontSubsetter == nil {
		fontSubsetter = t.fontSubsetter
	}
	taskFiles := lo.KeyBy(task.Torrent.Files, func(file magnet.TorrentFile) string { return file.FileName })
	var media []taskMedia
	for _, name := range torrent.FileNames {
		file, ok := taskFiles[name]
		if !ok {
			log.Warnf(ctx, "任务中没有找到文件 %s", name)
			continue
		}
		if !file.Download || !file.Media {
			continue
		}
		kind := task.DownloadType
		meta := Meta{
			ChineseName:   task.Meta.ChineseName,
			Year:          task.Meta.Year,
			FileName:      name,
			FilePath:      filepath.Join(torrent.Path, name),
			ReleaseGroup:  task.Meta.ReleaseGroup,
			FontSubsetter: fontSubsetter,
		}
		if file.Meta != nil {
			kind = file.Meta.MediaType
			meta.ChineseName = file.Meta.ChineseName
			meta.Year = file.Meta.Year
		}
		if kind == downloader.DownloadTypeTV || kind == downloader.DownloadTypeMovie {
			media = append(media, taskMedia{kind, file, meta})
		}
	}

	var warning string
	if t.config.EnableSubtitleSubset {
		missing := prepareTaskSubtitles(ctx, torrent.Path, media, fontSubsetter)
		if len(missing) > 0 {
			if t.config.IgnoreSubsetError {
				warning = "字幕子集化警告：" + missing.Error()
			} else {
				err = missing
			}
		}
	}
	successFilePaths := make(map[string]string)
	if err == nil {
		transferErr := &transferError{fileNum: len(media)}
		for _, m := range media {
			id := torrent.Hash + "-" + m.file.FileName
			var origin, dest string
			var fileErr error
			if m.kind == downloader.DownloadTypeTV {
				origin, dest, fileErr = t.transferForTaskTV(ctx, m.meta, m.file, id)
			} else {
				origin, dest, fileErr = t.transferForTaskMovie(ctx, m.meta, id)
			}
			if fileErr != nil {
				log.Errorf(ctx, "文件 %s 转移失败：%v", m.file.FileName, fileErr)
				transferErr.Append(fileErr, m.file.FileName)
			} else {
				successFilePaths[origin] = dest
			}
		}
		err = transferErr.ErrorOrNil()
	}
	if torrent.Status != downloader.TorrentStatusTransferredError || err == nil {
		if notifyErr := t.notifier.NoticeTaskTransferred(ctx, notice.NoticeTaskTransferredReq{
			BangumiName:    task.Meta.ChineseName,
			TorrentName:    torrent.Name,
			Error:          err,
			Warning:        warning,
			MediaFilePaths: successFilePaths,
		}); notifyErr != nil {
			log.Warnf(ctx, "通知任务转移结果失败: %v", notifyErr)
		}
	}
	return warning, err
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

// extractArchive 解压压缩包到指定目录（支持多种格式）
func extractArchive(ctx context.Context, archivePath, extractDir string) error {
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

	// 解压缩文件
	err = extractor.Extract(ctx, stream, func(ctx context.Context, f archives.FileInfo) error {
		targetPath := filepath.Join(extractDir, f.NameInArchive)
		if f.IsDir() {
			return os.MkdirAll(targetPath, os.ModePerm)
		}
		// 创建目标文件所在的目录
		if err := os.MkdirAll(filepath.Dir(targetPath), os.ModePerm); err != nil {
			return err
		}
		// 创建并写入文件
		outFile, err := os.Create(targetPath)
		if err != nil {
			return err
		}
		defer outFile.Close()
		srcFile, err := f.Open()
		if err != nil {
			return err
		}
		defer srcFile.Close()
		_, err = io.Copy(outFile, srcFile)
		return err
	})
	if err != nil {
		return errors.WithMessagef(err, "解压文件 %s 失败", archivePath)
	}

	return nil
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
	var fontDirs []string
	var tempDirs []string
	closeFunc := func() {} // 默认空实现

	// 确定要遍历的目录
	searchPath := t.getTorrentSearchPath(torrent)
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

// getTorrentSearchPath 获取种子的搜索路径
// 如果种子包含目录，返回种子目录路径
// 如果种子没有目录层级，返回空字符串（表示跳过）
func (t *Transfer) getTorrentSearchPath(torrent downloader.Torrent) string {
	if len(torrent.FileNames) == 0 {
		return ""
	}

	// 检查是否有目录层级
	var fileDirs []string
	hasRootFile := false
	hasSubDirFile := false

	for _, fileName := range torrent.FileNames {
		if !utils.IsMediaFile(fileName) {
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

func (t *Transfer) transferForTaskTV(ctx context.Context, meta Meta, file magnet.TorrentFile, newFileID string) (string, string, error) {
	meta.Season = file.Season
	originFile, newFilePath, err := t.transferFileForTV(ctx, meta, file.Episode, newFileID)
	return originFile, newFilePath, err
}

func (t *Transfer) transferForTaskMovie(ctx context.Context, meta Meta, newFileID string) (string, string, error) {
	newPath := filepath.Join(t.config.MoviePath, t.replaceCommonVar(t.config.MovieFormat, meta))
	originFile, newFilePath, err := t.transferFile(ctx, newPath, meta, newFileID)
	return originFile, newFilePath, err
}

func (t *Transfer) Close() {
	t.stop()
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
	torrent, err := t.torrentOperator.Get(ctx, hash)
	if err != nil {
		return errors.WithMessage(err, "获取种子失败")
	}
	return t.transferTorrent(ctx, torrent, false)
}

func (t *Transfer) DeleteTransferFile(ctx context.Context, file string) error {
	return t.deleteTransferFiles(ctx, file)
}

func (t *Transfer) deleteTransferFiles(ctx context.Context, file string, options ...deleteTransferFileOption) error {
	opt := deleteTransferFilesOptions{
		findBaseFileErrorHook: func(err error) error {
			return errors.WithMessage(err, "获取媒体库相关文件列表失败")
		},
		deleteTransferFilesHook: func(files []string) {
			log.Infof(ctx, "准备删除媒体库相关文件: %v", files)
		},
		deleteTransferFileErrorHook: func(file string, err error) error {
			return errors.WithMessagef(err, "删除媒体库文件 %s 失败", file)
		},
		deleteTransferFilesSuccessHook: func(files []string) {
			log.Infof(ctx, "删除媒体库相关文件成功: %v", files)
		},
	}

	for _, option := range options {
		option(&opt)
	}

	files, err := utils.FindSameBaseFiles(file)
	if err != nil {
		return opt.findBaseFileErrorHook(err)
	}
	if opt.ignoreNFOFile {
		files = lo.Filter(files, func(file string, _ int) bool {
			return !strings.EqualFold(filepath.Ext(file), ".nfo")
		})
	}
	if len(files) != 0 {
		opt.deleteTransferFilesHook(files)
		for _, file := range files {
			if err := os.Remove(file); err != nil {
				if err = opt.deleteTransferFileErrorHook(file, err); err != nil {
					return err
				}
			}
		}
		opt.deleteTransferFilesSuccessHook(files)
	}
	if err := t.transferFiles.Del(ctx, DeleteFileTransferredReq{
		NewFile: file,
	}); err != nil {
		log.Warnf(ctx, "删除转移缓存失败: %v", err)
	}
	return nil
}

type deleteTransferFilesOptions struct {
	findBaseFileErrorHook          func(err error) error
	deleteTransferFilesHook        func(files []string)
	deleteTransferFileErrorHook    func(file string, err error) error
	deleteTransferFilesSuccessHook func(files []string)
	ignoreNFOFile                  bool
}

type deleteTransferFileOption func(*deleteTransferFilesOptions)

func withFindBaseFileErrorHook(hook func(err error) error) deleteTransferFileOption {
	return func(options *deleteTransferFilesOptions) {
		options.findBaseFileErrorHook = hook
	}
}

func withDeleteTransferFilesHook(hook func(files []string)) deleteTransferFileOption {
	return func(options *deleteTransferFilesOptions) {
		options.deleteTransferFilesHook = hook
	}
}

func withDeleteTransferFileErrorHook(hook func(file string, err error) error) deleteTransferFileOption {
	return func(options *deleteTransferFilesOptions) {
		options.deleteTransferFileErrorHook = hook
	}
}

func withDeleteTransferFilesSuccessHook(hook func(files []string)) deleteTransferFileOption {
	return func(options *deleteTransferFilesOptions) {
		options.deleteTransferFilesSuccessHook = hook
	}
}

func withIgnoreNFOFile() deleteTransferFileOption {
	return func(options *deleteTransferFilesOptions) {
		options.ignoreNFOFile = true
	}
}

func (t *Transfer) GetTransferFile(ctx context.Context, filePath string) (string, error) {
	tf, err := t.transferFiles.Get(ctx, GetFileTransferredReq{
		OriginFile: filePath,
	})
	if err != nil {
		return "", errors.WithMessage(err, "获取转移文件失败")
	}
	return tf.NewFile, nil
}

func (t *Transfer) ListTransferFiles(ctx context.Context, req ListFileTransferredReq) ([]FileTransferred, error) {
	return t.transferFiles.List(ctx, req)
}

func (t *Transfer) DeleteTransferCache(ctx context.Context, req DeleteFileTransferredReq) error {
	return t.transferFiles.Del(ctx, req)
}
