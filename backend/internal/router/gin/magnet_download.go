package gin

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

// AddTorrentTask 添加磁力任务
// POST /apis/v1/magnets
func (r *Router) AddMagnetTask(c *gin.Context) {
	var req magnet.AddTaskReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}

	task, err := r.magnet.AddTask(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}

	c.JSON(http.StatusOK, task)
}

// InitMagnetTask 初始化磁力任务
// PUT /apis/v1/magnet/init/:id?tmdb_id=123
func (r *Router) InitMagnetTask(c *gin.Context) {
	taskID := c.Param("id")
	var tmdbID int
	tmdbIDParam := c.Query("tmdb_id")
	if tmdbIDParam != "" {
		var err error
		tmdbID, err = strconv.Atoi(tmdbIDParam)
		if err != nil {
			writeError(c, err)
			return
		}
	}
	task, err := r.magnet.InitTask(c.Request.Context(), taskID, tmdbID)
	if err != nil {
		writeError(c, err)
		return
	}

	c.JSON(http.StatusOK, task)
}

// UpdateMagnetTask 更新磁力任务
// PUT /apis/v1/magnets/:id
func (r *Router) UpdateMagnetTask(c *gin.Context) {
	taskID := c.Param("id")
	var req magnet.UpdateTaskReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}
	req.TaskID = taskID

	err := r.magnet.UpdateTask(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusOK)
}

type torrentSummary struct {
	Hash string `json:"hash"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type magnetTaskSummary struct {
	TaskID               string                   `json:"taskID"`
	Torrent              torrentSummary           `json:"torrent"`
	CreatedAt            time.Time                `json:"createdAt"`
	DownloadType         downloader.DownloadType  `json:"downloadType"`
	Meta                 magnet.Meta              `json:"meta"`
	Status               magnet.TaskStatus        `json:"status"`
	DownloadStatus       downloader.TorrentStatus `json:"downloadStatus"`
	DownloadStatusDetail string                   `json:"downloadStatusDetail"`
	DownloadSpeed        int64                    `json:"downloadSpeed"`
	Progress             float64                  `json:"progress"`
}

// ListMagnetTasks 列出磁力任务
// GET /apis/v1/magnets?page=1&page_size=10&summary=true
func (r *Router) ListMagnetTasks(c *gin.Context) {
	var req web.ListMagnetTasksReq
	if err := c.ShouldBindQuery(&req); err != nil {
		writeError(c, err)
		return
	}

	resp, err := r.web.ListMagnetTasks(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}

	if !req.Summary {
		c.JSON(http.StatusOK, resp)
		return
	}
	tasks := make([]magnetTaskSummary, len(resp.Tasks))
	for i, t := range resp.Tasks {
		tasks[i] = magnetTaskSummary{
			TaskID: t.TaskID, CreatedAt: t.CreatedAt, DownloadType: t.DownloadType, Meta: t.Meta, Status: t.Status,
			Torrent:        torrentSummary{Hash: t.Torrent.Hash, Name: t.Torrent.Name, Size: t.Torrent.Size},
			DownloadStatus: t.DownloadStatus, DownloadStatusDetail: t.DownloadStatusDetail,
			DownloadSpeed: t.DownloadSpeed, Progress: t.Progress,
		}
	}
	c.JSON(http.StatusOK, gin.H{"total": resp.Total, "tasks": tasks})
}

// GetMagnetTask 获取磁力任务
// GET /apis/v1/magnet/:id
func (r *Router) GetMagnetTask(c *gin.Context) {
	taskID := c.Param("id")
	task, err := r.web.GetMagnetTask(c.Request.Context(), taskID)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, task)
}

// DeleteMagnetTask 删除磁力任务
// DELETE /apis/v1/magnets/:id?delete_files=true
func (r *Router) DeleteMagnetTask(c *gin.Context) {
	taskID := c.Param("id")
	deleteFiles := c.Query("delete_files") == boolTrue
	err := r.web.DeleteMagnetTask(c.Request.Context(), taskID, deleteFiles)
	if err != nil {
		writeError(c, err)
		return
	}
}

// AddSubtitles 添加字幕
// POST /apis/v1/magnets/:id/subtitles
func (r *Router) AddSubtitles(c *gin.Context) {
	var req magnet.AddSubtitlesReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, r.magnet.AddSubtitles(c.Request.Context(), req))
}

// UploadSubtitles 上传本地字幕到磁力任务下载目录
// POST /apis/v1/magnets/:id/subtitles/upload
func (r *Router) UploadSubtitles(c *gin.Context) {
	const maxMultipartBodySize = magnet.MaxSubtitleUploadTotalSize + (5 << 20)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxMultipartBodySize)

	if err := c.Request.ParseMultipartForm(16 << 20); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "单次上传字幕总大小超过上限（50MB）"})
			return
		}
		writeError(c, errs.NewBadRequest("解析上传字幕表单失败"))
		return
	}
	if c.Request.MultipartForm != nil {
		defer func() {
			_ = c.Request.MultipartForm.RemoveAll()
		}()
	}

	files := c.Request.MultipartForm.File["files"]
	targets := c.Request.MultipartForm.Value["targetRelPaths"]
	if len(files) == 0 {
		writeError(c, errs.NewBadRequest("请至少上传一个字幕文件"))
		return
	}
	if len(files) != len(targets) {
		writeError(c, errs.NewBadRequest("上传文件与目标路径数量不一致"))
		return
	}

	items, opened, status, err := openUploadedSubtitles(files, targets)
	defer func() {
		for _, closer := range opened {
			_ = closer.Close()
		}
	}()
	if err != nil {
		if status == http.StatusRequestEntityTooLarge {
			c.JSON(status, gin.H{"error": err.Error()})
			return
		}
		writeError(c, err)
		return
	}

	resp, err := r.magnet.UploadSubtitles(c.Request.Context(), magnet.UploadSubtitlesReq{
		TaskID:    c.Param("id"),
		Subtitles: items,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func openUploadedSubtitles(files []*multipart.FileHeader, targets []string) ([]magnet.UploadedSubtitle, []io.Closer, int, error) {
	var totalSize int64
	opened := make([]io.Closer, 0, len(files))
	items := make([]magnet.UploadedSubtitle, 0, len(files))
	for i, header := range files {
		if header.Size == 0 {
			return nil, opened, http.StatusBadRequest, errs.NewBadRequest(fmt.Sprintf("字幕 %s 内容为空", header.Filename))
		}
		if header.Size > magnet.MaxSubtitleFileSize {
			return nil, opened, http.StatusRequestEntityTooLarge, fmt.Errorf("字幕 %s 超过单文件大小上限（10MB）", header.Filename)
		}
		totalSize += header.Size
		if totalSize > magnet.MaxSubtitleUploadTotalSize {
			return nil, opened, http.StatusRequestEntityTooLarge, errors.New("单次上传字幕总大小超过上限（50MB）")
		}
		f, err := header.Open()
		if err != nil {
			return nil, opened, http.StatusInternalServerError, fmt.Errorf("读取上传文件 %s 失败: %w", header.Filename, err)
		}
		opened = append(opened, f)
		items = append(items, magnet.UploadedSubtitle{
			SourceName:    header.Filename,
			TargetRelPath: targets[i],
			Size:          header.Size,
			Content:       io.LimitReader(f, magnet.MaxSubtitleFileSize+1),
		})
	}
	return items, opened, http.StatusOK, nil
}

// PreviewAddSubtitles 预览添加字幕
// POST /apis/v1/magnets/:id/subtitles/preview
func (r *Router) PreviewAddSubtitles(c *gin.Context) {
	taskID := c.Param("id")
	var req magnet.PreviewAddSubtitlesReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, err)
		return
	}
	req.TaskID = taskID
	resp, err := r.magnet.PreviewAddSubtitles(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

// FindTaskSimilarFiles 查找任务中相似的文件
// GET /apis/v1/magnets/:id/files?similar_file_path=xxx
func (r *Router) FindTaskSimilarFiles(c *gin.Context) {
	taskID := c.Param("id")
	filePath := c.Query("similar_file_path")
	files, err := r.magnet.FindTaskSimilarFiles(c.Request.Context(), taskID, filePath)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, files)
}

func (r *Router) TransferMagnetFiles(c *gin.Context) {
	var req transfer.MagnetTransferReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, errs.NewBadRequest("请指定要转移的文件"))
		return
	}
	result, err := r.web.TransferMagnetFiles(c.Request.Context(), c.Param("id"), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
