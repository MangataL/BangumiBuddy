package qbittorrent

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/autobrr/go-qbittorrent"
	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

// 确保QBittorrent实现了Downloader接口
var _ downloader.Downloader = (*QBittorrent)(nil)

const (
	// 标签名称
	tag = "BangumiBuddy"
)

// Config qBittorrent配置接口
type Config struct {
	Host     string `mapstructure:"host" json:"host"`
	Username string `mapstructure:"username" json:"username"`
	Password string `mapstructure:"password" json:"password"`
}

// QBittorrent 实现Downloader接口
type QBittorrent struct {
	client      *qbittorrent.Client
	initMu      sync.Mutex
	initialized bool
}

// NewQBittorrent 创建一个新的QBittorrent实例
func NewQBittorrent(config Config) *QBittorrent {
	// 创建qBittorrent客户端
	client := qbittorrent.NewClient(qbittorrent.Config{
		Host:     config.Host,
		Username: config.Username,
		Password: config.Password,
	})
	return &QBittorrent{
		client: client,
	}
}

func CheckConnection(ctx context.Context, config Config) error {
	client := NewQBittorrent(config).client
	if config.Username == "" && config.Password == "" {
		// LoginCtx skips the network request for a trusted, passwordless subnet.
		_, err := client.GetAppVersionCtx(ctx)
		return err
	}
	if err := client.LoginCtx(ctx); err != nil {
		return fmt.Errorf("qbittorrent 登录失败，请检查配置的账号密码是否正确: %w", err)
	}
	return nil
}

func (q *QBittorrent) login() error {
	if err := q.client.Login(); err != nil {
		return fmt.Errorf("qbittorrent 登录失败，请检查配置的账号密码是否正确: %w", err)
	}
	return nil
}

func (q *QBittorrent) init() error {
	q.initMu.Lock()
	defer q.initMu.Unlock()

	if q.initialized {
		return nil
	}
	if err := q.login(); err != nil {
		return err
	}
	tags, err := q.client.GetTags()
	if err != nil {
		return fmt.Errorf("获取标签失败: %w", err)
	}
	if !slices.Contains(tags, tag) {
		if err := q.client.CreateTags([]string{tag}); err != nil {
			return fmt.Errorf("创建标签失败: %w", err)
		}
	}
	q.initialized = true
	return nil
}

func (q *QBittorrent) torrentFiles(ctx context.Context, hash string) (qbittorrent.TorrentFiles, error) {
	if err := q.init(); err != nil {
		return nil, err
	}
	files, err := q.client.GetFilesInformationCtx(ctx, strings.ToLower(hash))
	if err != nil {
		return nil, fmt.Errorf("获取种子文件列表失败: %w", err)
	}

	return *files, nil
}

func (q *QBittorrent) GetTorrentFileNames(ctx context.Context, hash string) ([]string, error) {
	files, err := q.torrentFiles(ctx, hash)
	if err != nil {
		return nil, err
	}
	fileNames := make([]string, 0, len(files))
	for _, file := range files {
		fileNames = append(fileNames, file.Name)
	}
	return fileNames, nil
}

func (q *QBittorrent) GetCompletedTorrentFileNames(ctx context.Context, hash string) ([]string, error) {
	files, err := q.torrentFiles(ctx, hash)
	if err != nil {
		return nil, err
	}

	var names []string
	for _, file := range files {
		if file.Priority == 0 {
			continue
		}
		if file.Progress < 1 || file.Name == "" {
			return nil, fmt.Errorf("选中的文件 %q 尚未就绪", file.Name)
		}
		names = append(names, file.Name)
	}
	return names, nil
}

// GetDownloadStatuses 实现Downloader接口的GetDownloadStatuses方法
func (q *QBittorrent) GetDownloadStatuses(ctx context.Context, hashes []string) ([]downloader.DownloadStatus, error) {
	return q.downloadStatuses(ctx, qbittorrent.TorrentFilterOptions{Hashes: hashes})
}

func (q *QBittorrent) downloadStatuses(ctx context.Context, options qbittorrent.TorrentFilterOptions) ([]downloader.DownloadStatus, error) {
	if err := q.init(); err != nil {
		return nil, err
	}
	// hashes 用 | 连接后放进 URL。即便是 64 位哈希也给代理的请求行留出余量。
	const batchSize = 100
	hashes := options.Hashes
	statuses := make([]downloader.DownloadStatus, 0, len(hashes))
	for {
		n := min(batchSize, len(hashes))
		options.Hashes = hashes[:n]
		torrents, err := q.client.GetTorrentsCtx(ctx, options)
		if err != nil {
			return nil, fmt.Errorf("获取种子列表失败: %w", err)
		}
		batch, err := q.convertTorrentsToDownloadStatuses(ctx, torrents)
		if err != nil {
			return nil, err
		}
		statuses = append(statuses, batch...)
		hashes = hashes[n:]
		if len(hashes) == 0 {
			return statuses, nil
		}
	}
}

func (q *QBittorrent) SetTorrentFilePriorities(ctx context.Context, hash string, files []downloader.TorrentFileSelection) error {
	if err := q.init(); err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("未提供文件选择信息")
	}
	fileSelections := make(map[string]bool, len(files))
	for _, file := range files {
		fileSelections[file.FileName] = file.Download
	}

	fileInfos, err := q.client.GetFilesInformationCtx(ctx, hash)
	if err != nil {
		return fmt.Errorf("获取种子文件信息失败: %w", err)
	}

	usedSelections := make(map[string]struct{}, len(files))
	downloadIDs := make([]string, 0, len(*fileInfos))
	skipIDs := make([]string, 0, len(*fileInfos))
	for _, info := range *fileInfos {
		download, ok := fileSelections[info.Name]
		if !ok {
			return fmt.Errorf("文件 %s 不在任务选择列表中", info.Name)
		}
		usedSelections[info.Name] = struct{}{}
		if download {
			downloadIDs = append(downloadIDs, strconv.Itoa(info.Index))
		} else {
			skipIDs = append(skipIDs, strconv.Itoa(info.Index))
		}
	}
	if len(usedSelections) != len(fileSelections) {
		return fmt.Errorf("任务选择列表包含未匹配的文件")
	}
	if len(downloadIDs) == 0 {
		return fmt.Errorf("未选择任何文件，无法开始下载")
	}

	if len(skipIDs) > 0 {
		if err := q.client.SetFilePriorityCtx(ctx, hash, strings.Join(skipIDs, "|"), 0); err != nil {
			return fmt.Errorf("设置文件为不下载失败: %w", err)
		}
	}
	if len(downloadIDs) > 0 {
		if err := q.client.SetFilePriorityCtx(ctx, hash, strings.Join(downloadIDs, "|"), 1); err != nil {
			return fmt.Errorf("设置文件下载失败: %w", err)
		}
	}
	return nil
}

func convertSingleTorrentStatus(t qbittorrent.Torrent) downloader.DownloadStatus {
	status := downloader.DownloadStatus{
		Hash:          t.Hash,
		Name:          t.Name,
		SavePath:      t.SavePath,
		Progress:      t.Progress,
		DownloadSpeed: t.DlSpeed,
		Size:          t.Size,
	}
	switch {
	case t.State == qbittorrent.TorrentStateError || t.State == qbittorrent.TorrentStateMissingFiles:
		status.Status = downloader.TorrentStatusDownloadError
	case t.State == qbittorrent.TorrentStateStoppedDl:
		status.Status = downloader.TorrentStatusDownloadPaused
	case t.AmountLeft == 0 && t.State != qbittorrent.TorrentStateMoving:
		status.Status = downloader.TorrentStatusDownloaded
		status.Cost = time.Duration(t.CompletionOn-t.AddedOn) * time.Second
	default:
		status.Status = downloader.TorrentStatusDownloading
	}
	return status
}

func (q *QBittorrent) convertTorrentsToDownloadStatuses(ctx context.Context, torrents []qbittorrent.Torrent) ([]downloader.DownloadStatus, error) {
	statuses := make([]downloader.DownloadStatus, len(torrents))
	var failed []int
	for i, t := range torrents {
		statuses[i] = convertSingleTorrentStatus(t)
		if statuses[i].Status == downloader.TorrentStatusDownloadError {
			failed = append(failed, i)
		}
	}
	// 错误详情只能逐个请求。属性暂不可用时保留列表中的状态。
	err := utils.ReadBatch(ctx, len(failed), func(index int) {
		status := &statuses[failed[index]]
		if props, err := q.client.GetTorrentPropertiesCtx(ctx, status.Hash); err == nil {
			status.Error = props.Comment
		}
	})
	return statuses, err
}

func (q *QBittorrent) AddTorrent(ctx context.Context, torrentLink, savePath, stopCondition string) error {
	if err := q.init(); err != nil {
		return err
	}
	options := &qbittorrent.TorrentAddOptions{
		SavePath: savePath,
		Tags:     tag,
	}
	opts := options.Prepare()

	if stopCondition != "" {
		opts["stopCondition"] = stopCondition
	}
	_, err := q.client.AddTorrentFromUrlCtx(ctx, torrentLink, opts)
	return err
}

func (q *QBittorrent) SetLocation(ctx context.Context, hash, savePath string) error {
	if err := q.init(); err != nil {
		return err
	}
	if err := q.client.AddTagsCtx(ctx, []string{hash}, tag); err != nil {
		return fmt.Errorf("添加标签失败: %w", err)
	}
	return q.client.SetLocationCtx(ctx, []string{hash}, savePath)
}

func (q *QBittorrent) GetTorrentName(ctx context.Context, hash string) (string, error) {
	if err := q.init(); err != nil {
		return "", err
	}
	var name string
	if err := wait.PollUntilContextTimeout(ctx, 500*time.Millisecond, 30*time.Second, false, func(ctx context.Context) (bool, error) {
		props, err := q.client.GetTorrentPropertiesCtx(ctx, hash)
		if err != nil {
			log.Errorf(ctx, "获取种子属性信息失败: %s", err)
			return false, nil
		}
		if props.Name != hash {
			name = props.Name
			return true, nil
		}
		return false, nil
	}); err != nil {
		return "", err
	}
	return name, nil
}

func (q *QBittorrent) ListTorrentsStatus(ctx context.Context, hashes []string) ([]downloader.DownloadStatus, error) {
	if len(hashes) == 0 {
		return nil, nil
	}
	return q.downloadStatuses(ctx, qbittorrent.TorrentFilterOptions{
		Filter: qbittorrent.TorrentFilterAll, Tag: tag, Hashes: hashes,
	})
}

// DeleteTorrent 删除种子文件
func (q *QBittorrent) DeleteTorrent(ctx context.Context, hash string) error {
	if err := q.init(); err != nil {
		return err
	}
	if err := q.client.DeleteTorrentsCtx(ctx, []string{hash}, true); err != nil {
		return fmt.Errorf("删除种子文件失败: %w", err)
	}
	return nil
}

func (q *QBittorrent) ContinueDownload(ctx context.Context, hash string) error {
	if err := q.init(); err != nil {
		return err
	}
	return q.client.ResumeCtx(ctx, []string{hash})
}

// 补下载只提升新增文件的优先级，不覆盖用户在 qB 中的其他选择。
func (q *QBittorrent) SupplementTorrent(ctx context.Context, hash string, names []string) (downloader.SupplementResult, error) {
	files, err := q.torrentFiles(ctx, hash)
	if err != nil {
		return downloader.SupplementResult{}, err
	}
	if len(files) == 0 {
		return downloader.SupplementResult{}, fmt.Errorf("下载器中未找到种子或文件清单")
	}
	ids, result, err := supplementSelection(files, names)
	if err != nil {
		return downloader.SupplementResult{}, err
	}
	if len(ids) > 0 {
		if err := q.client.SetFilePriorityCtx(ctx, hash, strings.Join(ids, "|"), 1); err != nil {
			return downloader.SupplementResult{}, fmt.Errorf("设置补下载优先级失败: %w", err)
		}
	}
	if !result.Ready {
		if err := q.ContinueDownload(ctx, hash); err != nil {
			return downloader.SupplementResult{}, fmt.Errorf("恢复补下载失败: %w", err)
		}
	}
	return result, nil
}

func supplementSelection(files qbittorrent.TorrentFiles, names []string) ([]string, downloader.SupplementResult, error) {
	wanted := make(map[string]bool, len(names))
	for _, name := range names {
		wanted[name] = true
	}
	var ids []string
	result := downloader.SupplementResult{Ready: true}
	for _, file := range files {
		// 进度以 qB 全部已选文件为分母。按文件只计一次，包含在 qB 手动勾选的文件。
		if file.Priority > 0 || wanted[file.Name] {
			result.SelectedSize += file.Size
		}
		if !wanted[file.Name] {
			continue
		}
		delete(wanted, file.Name)
		result.Ready = result.Ready && file.Progress >= 1
		if file.Priority == 0 {
			ids = append(ids, strconv.Itoa(file.Index))
		}
	}
	if len(wanted) > 0 {
		return nil, downloader.SupplementResult{}, fmt.Errorf("补下载文件与下载器中的种子清单不匹配")
	}
	return ids, result, nil
}
