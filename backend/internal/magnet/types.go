package magnet

import (
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/types"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

const (
	MaxSubtitleFileSize        int64 = 10 << 20 // 单字幕文件上限 10MB
	MaxSubtitleUploadTotalSize int64 = 50 << 20 // 单次批量上传总计上限 50MB
)

// ParseTorrentRsp 解析种子响应
type ParseTorrentRsp struct {
	Torrent Torrent `json:"torrent"`
	TMDBID  string  `json:"tmdbID"`
}

// Torrent 种子文件
type Torrent struct {
	Hash  string        `json:"hash"`
	Name  string        `json:"name"`
	Files []TorrentFile `json:"files"`
	Size  int64         `json:"size"`
}

// TorrentFile 种子文件
type TorrentFile struct {
	FileName string           `json:"fileName"`
	Season   int              `json:"season"`
	Episode  int              `json:"episode"`
	Media    bool             `json:"media"`
	Download bool             `json:"download"`
	LinkFile string           `json:"linkFile"`
	Meta     *TorrentFileMeta `json:"meta,omitempty"` // 文件级别元数据，为空时使用任务级别
}

// IsMediaCandidate 判断种子中的相对路径是否可标记为入库视频。
func IsMediaCandidate(name string) bool {
	return utils.IsMediaFile(name) && fs.ValidPath(name) && filepath.IsLocal(name) && !strings.ContainsRune(name, '\x00')
}

func (f TorrentFile) MediaType(defaultType downloader.DownloadType) downloader.DownloadType {
	if f.Meta != nil {
		return f.Meta.MediaType
	}
	return defaultType
}

func (f *TorrentFile) NormalizeMedia() {
	if !IsMediaCandidate(f.FileName) {
		f.Media = false
		f.LinkFile = ""
	}
}

// TransferableFiles 按下载清单顺序返回已勾选的主视频，每个文件只出现一次。
func (t Task) TransferableFiles(torrent downloader.Torrent) ([]TorrentFile, error) {
	if t.TaskID == "" || t.TaskID != torrent.TaskID || torrent.SubscriptionID != "" || t.Torrent.Hash != torrent.Hash {
		return nil, errs.NewBadRequest("种子不属于此磁力任务")
	}
	if t.Status != TaskStatusInitSuccess {
		return nil, errs.NewBadRequest("请先确认下载任务")
	}
	switch torrent.Status {
	case downloader.TorrentStatusDownloaded, downloader.TorrentStatusTransferred, downloader.TorrentStatusTransferredError:
	default:
		return nil, errs.NewBadRequest("请等待下载完成后再转移")
	}
	if len(torrent.FileNames) == 0 || torrent.Path == "" {
		return nil, errs.NewBadRequest("请等待同步下载目录和文件列表后再转移")
	}
	selected := make(map[string]TorrentFile, len(t.Torrent.Files))
	for _, f := range t.Torrent.Files {
		kind := f.MediaType(t.DownloadType)
		if (kind == downloader.DownloadTypeTV || kind == downloader.DownloadTypeMovie) && f.Download && f.Media && IsMediaCandidate(f.FileName) {
			selected[f.FileName] = f
		}
	}
	var files []TorrentFile
	for _, name := range torrent.FileNames {
		if f, ok := selected[name]; ok {
			files = append(files, f)
			delete(selected, name)
		}
	}
	return files, nil
}

// TorrentFileMeta 文件级别元数据
type TorrentFileMeta struct {
	MediaType   downloader.DownloadType `json:"mediaType"` // tv 或 movie
	ChineseName string                  `json:"chineseName"`
	Year        string                  `json:"year"`
	TMDBID      int                     `json:"tmdbID"`
}

// AddTaskReq 添加下载任务请求
type AddTaskReq struct {
	MagnetLink string                  `json:"magnetLink"`
	Type       downloader.DownloadType `json:"type"`
}

// UpdateTaskReq 确认下载任务请求
type UpdateTaskReq struct {
	TaskID           string  `json:"taskID"`
	TMDBID           int     `json:"tmdbID"`
	ReleaseGroup     string  `json:"releaseGroup"`
	Torrent          Torrent `json:"torrent"`
	ContinueDownload *bool   `json:"continueDownload"`
}

// AddSubtitlesReq 添加字幕请求
type AddSubtitlesReq struct {
	SubtitleFiles    map[string]string `json:"subtitleFiles"`
	PreserveOriginal bool              `json:"preserveOriginal"`
}

// AddSubtitlesResp 添加字幕响应
type AddSubtitlesResp struct {
	SuccessCount     int               `json:"successCount"`
	SucceededSources []string          `json:"succeededSources,omitempty"`
	FailedDetails    map[string]string `json:"failedDetails"`
}

// UploadedSubtitle 单个待落盘的上传字幕
type UploadedSubtitle struct {
	SourceName    string
	TargetRelPath string
	Size          int64
	Content       io.Reader
}

// UploadSubtitlesReq 批量上传字幕请求
type UploadSubtitlesReq struct {
	TaskID    string
	Subtitles []UploadedSubtitle
}

// PreviewAddSubtitlesReq 预览添加字幕请求
type PreviewAddSubtitlesReq struct {
	SubtitlePath      string   `json:"subtitlePath"`
	SubtitleFileNames []string `json:"subtitleFileNames,omitempty"`
	EpisodeLocation   string   `json:"episodeLocation"`
	EpisodeOffset     *int     `json:"episodeOffset,omitempty"`
	Season            *int     `json:"season"`
	TaskID            string   `json:"-"`
	DstPath           string   `json:"dstPath"`
	ExtensionLevel    *int     `json:"extensionLevel"`
}

// PreviewAddSubtitlesResp 预览添加字幕响应
type PreviewAddSubtitlesResp struct {
	SubtileFiles map[string]AddSubtitlesResult `json:"subtitleFiles"`
}

type AddSubtitlesResult struct {
	SubtitleFile  string `json:"subtitleFile"`
	NewFileName   string `json:"newFileName,omitempty"`
	TargetPath    string `json:"targetPath,omitempty"`
	TargetRelPath string `json:"targetRelPath,omitempty"`
	Error         string `json:"error,omitempty"`
	MediaFileName string `json:"mediaFileName,omitempty"`
	MediaFilePath string `json:"mediaFilePath,omitempty"`
	TargetExists  bool   `json:"targetExists,omitempty"`
}

// Task 下载任务概览
type Task struct {
	TaskID       string                  `json:"taskID"`
	MagnetLink   string                  `json:"magnetLink"`
	Torrent      Torrent                 `json:"torrent"`
	CreatedAt    time.Time               `json:"createdAt"`
	DownloadType downloader.DownloadType `json:"downloadType"`
	Meta         Meta                    `json:"meta"`
	Status       TaskStatus              `json:"status"`
}

// TaskStatus 下载任务状态
type TaskStatus string

const (
	TaskStatusWaitingForParsing      TaskStatus = "waiting for parsing"
	TaskStatusWaitingForConfirmation TaskStatus = "waiting for confirmation"
	TaskStatusInitSuccess            TaskStatus = "init success"
)

// Meta 元数据信息
type Meta struct {
	ChineseName  string `json:"chineseName"`
	Year         string `json:"year"`
	TMDBID       int    `json:"tmdbID"`
	ReleaseGroup string `json:"releaseGroup"`
}

// ListTasksReq 列出下载任务请求
type ListTasksReq struct {
	SummaryOnly bool        `json:"-"` // 不读取磁力链接和种子文件清单
	TaskIDs     []string    `json:"taskIDs"`
	TorrentName string      `json:"torrentName"`
	Page        types.Page  `json:"page"`
	Order       types.Order `json:"order"`
}
