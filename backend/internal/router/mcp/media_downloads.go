package mcp

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/web"
)

type mediaPage struct {
	Page     int `json:"page,omitempty" jsonschema:"页码，默认 1"`
	PageSize int `json:"pageSize,omitempty" jsonschema:"每页结果数，默认 20"`
}

func (p mediaPage) values() (int, int, error) {
	page, size := p.Page, p.PageSize
	if page == 0 {
		page = 1
	}
	if size == 0 {
		size = 20
	}
	if page < 0 || size < 0 || page-1 > math.MaxInt/size {
		return 0, 0, errors.New("分页参数超出有效范围")
	}
	return page, size, nil
}

type recentTorrentsInput struct {
	mediaPage
	StartTime time.Time `json:"startTime,omitempty" jsonschema:"起始时间，使用 RFC 3339 格式"`
	EndTime   time.Time `json:"endTime,omitempty" jsonschema:"结束时间，使用 RFC 3339 格式"`
}

type recentTorrent struct {
	BangumiName string                   `json:"bangumiName"`
	Season      int                      `json:"season"`
	CreatedAt   time.Time                `json:"createdAt"`
	Status      downloader.TorrentStatus `json:"status"`
}

type recentTorrentsOutput struct {
	Total    int             `json:"total"`
	Torrents []recentTorrent `json:"torrents"`
}

type mediaTorrentInput struct {
	Hash string `json:"hash" jsonschema:"种子哈希"`
}

type mediaTorrentFiles struct {
	Files []web.File `json:"files"`
}

type deleteTorrentInput struct {
	mediaTorrentInput
	DeleteOriginFiles bool `json:"deleteOriginFiles,omitempty" jsonschema:"同时删除下载器任务和原始下载文件，默认 false。已转移文件总会被删除"`
}

type magnetTaskInput struct {
	TaskID string `json:"taskID" jsonschema:"磁力任务 ID"`
}

type similarTaskFilesInput struct {
	magnetTaskInput
	FilePath string `json:"similarFilePath" jsonschema:"种子内的参考文件相对路径"`
}

type similarTaskFilesOutput struct {
	Files []string `json:"files"`
}

type createMagnetInput struct {
	MagnetLink string                  `json:"magnetLink" jsonschema:"完整磁力链接"`
	Type       downloader.DownloadType `json:"type" jsonschema:"媒体类型，tv 或 movie"`
}

type initializeMagnetInput struct {
	magnetTaskInput
	TMDBID int `json:"tmdbID,omitempty" jsonschema:"TMDB ID，省略时按任务名称匹配"`
}

type updateMagnetInput struct {
	magnetTaskInput
	TMDBID           int            `json:"tmdbID" jsonschema:"任务的 TMDB ID"`
	ReleaseGroup     string         `json:"releaseGroup,omitempty" jsonschema:"字幕组"`
	Torrent          magnet.Torrent `json:"torrent" jsonschema:"任务返回的完整种子对象，可更新文件选择和元数据"`
	ContinueDownload *bool          `json:"continueDownload,omitempty" jsonschema:"设为 true 时恢复下载，默认保持当前下载状态"`
}

type deleteMagnetInput struct {
	magnetTaskInput
	DeleteFiles bool `json:"deleteFiles,omitempty" jsonschema:"同时删除下载器任务、原始下载文件及已转移文件，默认 false"`
}

type publicMagnetTask struct {
	TaskID       string                  `json:"taskID"`
	Torrent      magnet.Torrent          `json:"torrent"`
	CreatedAt    time.Time               `json:"createdAt"`
	DownloadType downloader.DownloadType `json:"downloadType"`
	Meta         magnet.Meta             `json:"meta"`
	Status       magnet.TaskStatus       `json:"status"`
}

type publicMagnetDownload struct {
	publicMagnetTask
	DownloadStatus downloader.TorrentStatus `json:"downloadStatus"`
	DownloadSpeed  int64                    `json:"downloadSpeed"`
	Progress       float64                  `json:"progress"`
}

type magnetTasksOutput struct {
	Total int                    `json:"total"`
	Tasks []publicMagnetDownload `json:"tasks"`
}

func magnetTaskSummary(t magnet.Task) publicMagnetTask {
	return publicMagnetTask{
		TaskID: t.TaskID, Torrent: t.Torrent, CreatedAt: t.CreatedAt,
		DownloadType: t.DownloadType, Meta: t.Meta, Status: t.Status,
	}
}

func magnetDownloadSummary(t web.MagnetTask) publicMagnetDownload {
	return publicMagnetDownload{
		publicMagnetTask: magnetTaskSummary(t.Task), DownloadStatus: t.DownloadStatus,
		DownloadSpeed: t.DownloadSpeed, Progress: t.Progress,
	}
}

func registerDownloadTools(c *catalog, w web.Interface, m magnet.Interface) {
	addTool(c, mcpoauth.DownloadRead, "list_recent_torrents", "分页列出最近创建的订阅种子，可按时间范围筛选。", readOnly,
		func(ctx context.Context, in recentTorrentsInput) (recentTorrentsOutput, error) {
			page, size, err := in.values()
			if err != nil {
				return recentTorrentsOutput{}, err
			}
			if !in.EndTime.IsZero() && in.StartTime.After(in.EndTime) {
				return recentTorrentsOutput{}, errors.New("起始时间不能晚于结束时间")
			}
			result, err := w.ListRecentUpdatedTorrents(ctx, web.ListRecentUpdatedTorrentsReq{
				StartTime: in.StartTime, EndTime: in.EndTime, Page: page, PageSize: size,
			})
			if err != nil {
				return recentTorrentsOutput{}, errors.New("读取最近种子失败")
			}
			out := recentTorrentsOutput{Total: result.Total, Torrents: make([]recentTorrent, 0, len(result.Torrents))}
			for _, t := range result.Torrents {
				out.Torrents = append(out.Torrents, recentTorrent{
					BangumiName: t.BangumiName, Season: t.Season, CreatedAt: t.CreatedAt, Status: t.Status,
				})
			}
			return out, nil
		})

	addTool(c, mcpoauth.DownloadRead, "list_torrent_files", "按种子哈希列出订阅种子的媒体文件及转移路径。", readOnly,
		func(ctx context.Context, in mediaTorrentInput) (mediaTorrentFiles, error) {
			if strings.TrimSpace(in.Hash) == "" {
				return mediaTorrentFiles{}, errors.New("需提供种子哈希")
			}
			files, err := w.GetBangumiTorrentFiles(ctx, in.Hash)
			return mediaResult(mediaTorrentFiles{Files: append([]web.File{}, files...)}, err, "读取种子文件失败")
		})

	addTool(c, mcpoauth.DownloadRead, "list_magnet_tasks", "分页列出磁力任务和下载进度。", readOnly,
		func(ctx context.Context, in mediaPage) (magnetTasksOutput, error) {
			page, size, err := in.values()
			if err != nil {
				return magnetTasksOutput{}, err
			}
			result, err := w.ListMagnetTasks(ctx, web.ListMagnetTasksReq{Page: page, PageSize: size})
			if err != nil {
				return magnetTasksOutput{}, errors.New("读取磁力任务列表失败")
			}
			out := magnetTasksOutput{Total: result.Total, Tasks: make([]publicMagnetDownload, 0, len(result.Tasks))}
			for _, task := range result.Tasks {
				out.Tasks = append(out.Tasks, magnetDownloadSummary(task))
			}
			return out, nil
		})

	addTool(c, mcpoauth.DownloadRead, "get_magnet_task", "读取磁力任务详情、文件选择和下载进度。", readOnly,
		func(ctx context.Context, in magnetTaskInput) (publicMagnetDownload, error) {
			if strings.TrimSpace(in.TaskID) == "" {
				return publicMagnetDownload{}, errors.New("需提供磁力任务 ID")
			}
			task, err := w.GetMagnetTask(ctx, in.TaskID)
			return mediaResult(magnetDownloadSummary(task), err, "读取磁力任务失败")
		})

	addTool(c, mcpoauth.DownloadRead, "find_similar_task_files", "查找磁力任务中与参考文件同目录且标题相近的媒体文件。", readOnly,
		func(ctx context.Context, in similarTaskFilesInput) (similarTaskFilesOutput, error) {
			if strings.TrimSpace(in.TaskID) == "" || strings.TrimSpace(in.FilePath) == "" {
				return similarTaskFilesOutput{}, errors.New("需提供磁力任务 ID 和参考文件路径")
			}
			files, err := m.FindTaskSimilarFiles(ctx, in.TaskID, in.FilePath)
			return mediaResult(similarTaskFilesOutput{Files: append([]string{}, files...)}, err, "查找相似文件失败")
		})

	addTool(c, mcpoauth.DownloadWrite, "transfer_torrent", "按种子哈希手动转移已下载文件到媒体库。", write,
		func(ctx context.Context, in mediaTorrentInput) (empty, error) {
			if strings.TrimSpace(in.Hash) == "" {
				return empty{}, errors.New("需提供种子哈希")
			}
			return mediaResult(empty{}, w.TransferTorrent(ctx, in.Hash), "转移种子文件失败")
		})

	addTool(c, mcpoauth.DownloadWrite, "create_magnet_task", "将磁力链接添加到下载器并解析元数据，等待用户确认下载。", write,
		func(ctx context.Context, in createMagnetInput) (publicMagnetTask, error) {
			if strings.TrimSpace(in.MagnetLink) == "" {
				return publicMagnetTask{}, errors.New("需提供磁力链接")
			}
			if in.Type != downloader.DownloadTypeTV && in.Type != downloader.DownloadTypeMovie {
				return publicMagnetTask{}, errors.New("媒体类型必须为 tv 或 movie")
			}
			task, err := m.AddTask(ctx, magnet.AddTaskReq{MagnetLink: in.MagnetLink, Type: in.Type})
			return mediaResult(magnetTaskSummary(task), err, "创建磁力任务失败")
		})

	addTool(c, mcpoauth.DownloadWrite, "initialize_magnet_task", "解析已有磁力任务的种子文件和媒体元数据，可指定 TMDB ID。", write,
		func(ctx context.Context, in initializeMagnetInput) (publicMagnetTask, error) {
			if strings.TrimSpace(in.TaskID) == "" || in.TMDBID < 0 {
				return publicMagnetTask{}, errors.New("需提供磁力任务 ID，并使用非负的 TMDB ID")
			}
			task, err := m.InitTask(ctx, in.TaskID, in.TMDBID)
			return mediaResult(magnetTaskSummary(task), err, "初始化磁力任务失败")
		})

	addTool(c, mcpoauth.DownloadWrite, "update_magnet_task", "确认或更新磁力任务的文件选择和元数据，可选择恢复下载。", write,
		func(ctx context.Context, in updateMagnetInput) (empty, error) {
			if strings.TrimSpace(in.TaskID) == "" || strings.TrimSpace(in.Torrent.Hash) == "" || in.TMDBID < 0 {
				return empty{}, errors.New("需提供磁力任务 ID、种子哈希和非负的 TMDB ID")
			}
			return mediaResult(empty{}, m.UpdateTask(ctx, magnet.UpdateTaskReq{
				TaskID: in.TaskID, TMDBID: in.TMDBID, ReleaseGroup: in.ReleaseGroup,
				Torrent: in.Torrent, ContinueDownload: in.ContinueDownload,
			}), "更新磁力任务失败")
		})

	addTool(c, mcpoauth.DeleteFiles, "delete_torrent", "删除种子对应的已转移媒体文件和转移记录。deleteOriginFiles 为 true 时还会删除下载器任务和原始下载文件。", destructive,
		func(ctx context.Context, in deleteTorrentInput) (empty, error) {
			if strings.TrimSpace(in.Hash) == "" {
				return empty{}, errors.New("需提供种子哈希")
			}
			return mediaResult(empty{}, w.DeleteTorrent(ctx, web.DeleteTorrentReq{
				Hash: in.Hash, DeleteOriginFiles: in.DeleteOriginFiles,
			}), "删除种子文件失败")
		})

	addTool(c, mcpoauth.DeleteFiles, "delete_magnet_task", "删除磁力任务和相应记录。deleteFiles 为 true 时还会删除下载器任务、原始下载文件及已转移文件。", destructive,
		func(ctx context.Context, in deleteMagnetInput) (empty, error) {
			if strings.TrimSpace(in.TaskID) == "" {
				return empty{}, errors.New("需提供磁力任务 ID")
			}
			return mediaResult(empty{}, w.DeleteMagnetTask(ctx, in.TaskID, in.DeleteFiles), "删除磁力任务失败")
		})
}
