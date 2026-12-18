package downloader

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"k8s.io/utils/keymutex"

	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/pkg/log"
)

var _ Interface = (*Manager)(nil)

func NewManager(dep Dependency) *Manager {
	return &Manager{
		torrentLocks: dep.TorrentLocks,
		downloader:   dep.Downloader,
		torrentOp:    dep.TorrentOperator,
		config:       dep.Config,
		events:       dep.Events,
	}
}

type Manager struct {
	torrentLocks keymutex.KeyMutex
	downloader   Downloader
	torrentOp    TorrentOperator
	events       *events.Bus
	config       Config
}

type Dependency struct {
	TorrentLocks keymutex.KeyMutex
	Downloader
	TorrentOperator
	Config
	Events *events.Bus
}

type Config struct {
	TVSavePath    string `mapstructure:"tv_save_path" json:"tvSavePath"`
	MovieSavePath string `mapstructure:"movie_save_path" json:"movieSavePath"`
}

type Downloader interface {
	GetTorrentFileNames(ctx context.Context, hash string) ([]string, error)
	GetCompletedTorrentFileNames(ctx context.Context, hash string) ([]string, error)
	GetDownloadStatuses(ctx context.Context, hashes []string) ([]DownloadStatus, error)
	AddTorrent(ctx context.Context, torrentLink, savePath, stopCondition string) error
	SetLocation(ctx context.Context, hash, savePath string) error
	GetTorrentName(ctx context.Context, hash string) (string, error)
	ListTorrentsStatus(ctx context.Context) ([]DownloadStatus, error)
	SetTorrentFilePriorities(ctx context.Context, hash string, files []TorrentFileSelection) error

	// SupplementTorrent 只追加下载指定文件，返回本批就绪状态及补选后的总大小。
	SupplementTorrent(ctx context.Context, hash string, names []string) (SupplementResult, error)
	DeleteTorrent(ctx context.Context, hash string) error
	ContinueDownload(ctx context.Context, hash string) error
}

func (m *Manager) GetTorrentFileNames(ctx context.Context, hash string) ([]string, error) {
	return m.downloader.GetTorrentFileNames(ctx, hash)
}

func (m *Manager) completedTorrentFileNames(ctx context.Context, hash string) ([]string, error) {
	fileNames, err := m.downloader.GetCompletedTorrentFileNames(ctx, hash)
	if err != nil {
		return nil, fmt.Errorf("获取已下载文件清单失败: %w", err)
	}
	if len(fileNames) == 0 {
		return nil, errors.New("下载器尚未返回已下载文件")
	}
	return fileNames, nil
}

func (m *Manager) SetTorrentFilePriorities(ctx context.Context, hash string, files []TorrentFileSelection) error {
	return m.downloader.SetTorrentFilePriorities(ctx, hash, files)
}

func (m *Manager) Download(ctx context.Context, req DownloadReq) error {
	// 获取种子当前状态
	statuses, err := m.GetDownloadStatuses(ctx, []string{req.Hash})
	if err != nil {
		return fmt.Errorf("获取种子状态失败: %w", err)
	}

	// 如果没有找到种子，添加新种子
	if len(statuses) == 0 {
		return m.addNewTorrent(ctx, req)
	}
	var fileNames []string
	if statuses[0].Status == TorrentStatusDownloaded {
		saved, err := m.torrentOp.Get(ctx, req.Hash)
		if err != nil && !errors.Is(err, ErrTorrentNotFound) {
			return fmt.Errorf("读取已有种子清单失败: %w", err)
		}
		fileNames = saved.FileNames
		if len(fileNames) == 0 {
			fileNames, err = m.completedTorrentFileNames(ctx, req.Hash)
			if err != nil {
				return err
			}
		}
	}

	savePath := m.getSavePath(req.SavePath, req.DownloadType)
	if err := m.downloader.SetLocation(ctx, req.Hash, savePath); err != nil {
		return fmt.Errorf("更新种子保存路径失败: %w", err)
	}

	statuses, err = m.GetDownloadStatuses(ctx, []string{req.Hash})
	if err != nil {
		return fmt.Errorf("更新种子保存路径后，获取种子状态失败: %w", err)
	}
	if len(statuses) == 0 {
		return fmt.Errorf("更新种子保存路径后未找到种子状态: %s", req.Hash)
	}
	status := statuses[0]

	// 创建种子信息
	torrent := Torrent{
		Hash:           req.Hash,
		Path:           savePath,
		SubscriptionID: req.SubscriptionID,
		TaskID:         req.TaskID,
		Name:           status.Name,
		FileNames:      fileNames,
		RSSGUID:        req.RSSGUID,
		RSSPublishedAt: req.RSSPublishedAt,
	}

	// 根据下载状态设置种子状态
	torrent.Status = status.Status
	if status.Status == TorrentStatusDownloaded && len(fileNames) == 0 {
		// 移动期间刚刚完成，交给下一轮下载状态同步同时保存清单和完成状态。
		torrent.Status = TorrentStatusDownloading
	}
	if status.Status == TorrentStatusDownloadError {
		torrent.StatusDetail = status.Error
	}

	// 保存种子信息
	if err := m.torrentOp.Save(ctx, torrent); err != nil {
		return fmt.Errorf("保存种子信息失败: %w", err)
	}

	return nil
}

// addNewTorrent 添加新的种子下载任务
func (m *Manager) addNewTorrent(ctx context.Context, req DownloadReq) error {
	if req.TorrentLink == "" {
		return errors.New("未提供种子链接")
	}
	savePath := m.getSavePath(req.SavePath, req.DownloadType)
	stopCondition := ""
	if req.NotStart {
		stopCondition = "MetadataReceived"
	}
	if err := m.downloader.AddTorrent(ctx, req.TorrentLink, savePath, stopCondition); err != nil {
		return fmt.Errorf("添加种子下载任务失败: %w", err)
	}

	// 获取种子信息
	name, err := m.downloader.GetTorrentName(ctx, req.Hash)
	if err != nil {
		return fmt.Errorf("获取种子信息失败: %w", err)
	}

	status := TorrentStatusDownloading
	if req.NotStart {
		status = TorrentStatusDownloadPaused
	}

	// 创建种子信息
	torrent := Torrent{
		Hash:           req.Hash,
		Path:           savePath,
		Status:         status,
		SubscriptionID: req.SubscriptionID,
		TaskID:         req.TaskID,
		Name:           name,
		RSSGUID:        req.RSSGUID,
		RSSPublishedAt: req.RSSPublishedAt,
	}

	// 保存种子信息
	if err := m.torrentOp.Save(ctx, torrent); err != nil {
		return fmt.Errorf("保存种子信息失败: %w", err)
	}

	return nil
}

func (m *Manager) getSavePath(savePath string, downloadType DownloadType) string {
	switch downloadType {
	case DownloadTypeTV:
		return filepath.Join(m.config.TVSavePath, savePath)
	case DownloadTypeMovie:
		return filepath.Join(m.config.MovieSavePath, savePath)
	default:
		return savePath
	}
}

// GetDownloadStatuses 实现Downloader接口的GetDownloadStatuses方法
func (m *Manager) GetDownloadStatuses(ctx context.Context, hashes []string) ([]DownloadStatus, error) {
	return m.downloader.GetDownloadStatuses(ctx, hashes)
}

func (m *Manager) Start(ctx context.Context) {
	go m.runMonitor(ctx)
}

// runMonitor 启动监控任务
func (m *Manager) runMonitor(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m.checkDownloadStatus()
		case <-ctx.Done():
			return
		}
	}
}

var downloadStatusTranslate = map[TorrentStatus]struct{}{
	TorrentStatusDownloading:    {},
	TorrentStatusDownloadError:  {},
	TorrentStatusDownloaded:     {},
	TorrentStatusDownloadPaused: {},
}

// checkDownloadStatus 检查下载状态并更新数据库
func (m *Manager) checkDownloadStatus() {
	ctx := log.NewContext()
	started := time.Now()
	statuses, err := m.downloader.ListTorrentsStatus(ctx)
	if err != nil {
		log.Errorf(ctx, "获取种子列表失败: %v", err)
		return
	}
	if len(statuses) == 0 {
		return
	}
	// 使用WaitGroup等待所有goroutine完成
	var wg sync.WaitGroup

	// 更新每个种子的状态
	for _, status := range statuses {
		wg.Add(1)

		// 为每个种子创建一个goroutine处理状态更新
		go func(status DownloadStatus) {
			defer wg.Done()

			if m.torrentLocks != nil {
				m.torrentLocks.LockKey(status.Hash)
				defer m.torrentLocks.UnlockKey(status.Hash)
			}
			// 获取种子信息
			torrent, err := m.torrentOp.Get(ctx, status.Hash)
			if err != nil {
				log.Errorf(ctx, "获取种子信息失败 [%s]: %v", status.Hash, err)
				return
			}

			// 跳过查询下载器期间已被补下载或转移修改的记录。
			if torrent.UpdatedAt.After(started) {
				return
			}
			if _, ok := downloadStatusTranslate[torrent.Status]; !ok {
				return
			}

			// 磁力任务的已下载清单已就绪，等待转移。qB 中其他文件的暂停状态不能撤销本次入库。
			if torrent.TaskID != "" && torrent.Status == TorrentStatusDownloaded && len(torrent.FileNames) > 0 {
				return
			}
			// 确定当前状态
			currentStatus := status.Status
			statusDetail := status.Error

			if torrent.Status != currentStatus ||
				(currentStatus == TorrentStatusDownloadError && torrent.StatusDetail != statusDetail) {
				var fileNames []string
				if currentStatus == TorrentStatusDownloaded {
					fileNames, err = m.completedTorrentFileNames(ctx, torrent.Hash)
					if err != nil {
						log.Errorf(ctx, "确认种子下载完成失败 [%s]: %v", status.Hash, err)
						return
					}
				}
				if err := m.torrentOp.SetTorrentStatus(ctx, torrent.Hash, currentStatus, statusDetail, &SetTorrentStatusOptions{
					FileNames: fileNames,
				}); err != nil {
					log.Errorf(ctx, "更新种子状态失败 [%s]: %v", status.Hash, err)
					return
				}
				m.events.TorrentDownloadStatusChanged.Publish(ctx, events.TorrentDownloadStatusChanged{
					Hash: torrent.Hash, TorrentName: torrent.Name, RSSGUID: torrent.RSSGUID,
					PreviousStatus: torrent.Status, Status: currentStatus,
					PreviousDetail: torrent.StatusDetail, Detail: statusDetail,
					Cost: status.Cost, Size: status.Size,
				})
			}
		}(status)
	}

	// 等待所有goroutine完成
	wg.Wait()
}

func (m *Manager) DeleteTorrentOrCleanup(ctx context.Context, torrent Torrent) error {
	statuses, err := m.GetDownloadStatuses(ctx, []string{torrent.Hash})
	if err != nil {
		return fmt.Errorf("查询下载器种子状态失败: %w", err)
	}
	if len(statuses) > 0 {
		if err := m.downloader.DeleteTorrent(ctx, torrent.Hash); err != nil {
			return fmt.Errorf("通过下载器删除种子失败: %w", err)
		}
	} else if err := cleanupAbsentTorrentFiles(torrent); err != nil {
		return err
	}
	if err := m.torrentOp.Delete(ctx, torrent.Hash); err != nil {
		return fmt.Errorf("删除种子记录失败: %w", err)
	}
	return nil
}

func cleanupAbsentTorrentFiles(torrent Torrent) error {
	if torrent.Path == "" {
		return nil
	}
	baseDir := filepath.Clean(torrent.Path)
	files := make([]string, 0, len(torrent.FileNames))
	for _, fileName := range torrent.FileNames {
		if fileName == "" {
			continue
		}
		rel, err := filepath.Rel(baseDir, filepath.Join(baseDir, fileName))
		if filepath.IsAbs(fileName) || err != nil || rel == "." || !filepath.IsLocal(rel) {
			return fmt.Errorf("种子文件路径无效(%s): %s", baseDir, fileName)
		}
		files = append(files, rel)
	}
	for _, file := range files {
		filePath := filepath.Join(baseDir, file)
		if err := os.Remove(filePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("删除种子文件失败(%s): %w", filePath, err)
		}
	}
	for _, file := range files {
		for dir := filepath.Dir(file); dir != "."; dir = filepath.Dir(dir) {
			if err := os.Remove(filepath.Join(baseDir, dir)); err != nil {
				break
			}
		}
	}
	return nil
}

func (m *Manager) Reload(config interface{}) error {
	cfg, ok := config.(*Config)
	if !ok {
		return errors.New("配置类型错误")
	}
	m.config = *cfg
	return nil
}

func (m *Manager) ContinueDownload(ctx context.Context, hash string) error {
	return m.downloader.ContinueDownload(ctx, hash)
}

func (m *Manager) SupplementTorrent(ctx context.Context, hash string, names []string) (SupplementResult, error) {
	return m.downloader.SupplementTorrent(ctx, hash, names)
}
