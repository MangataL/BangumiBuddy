package gin

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
)

const fontUploadBodyOverhead int64 = 10 * 1024 * 1024

// InitSubtitleMetaSet 同步字幕字体库索引（默认增量同步，force=true 时强制全量重建）
// POST /apis/v1/subtitle/meta-sets?force=true
func (r *Router) InitSubtitleMetaSet(c *gin.Context) {
	force, _ := strconv.ParseBool(c.Query("force"))
	result, err := r.subtitleSubsetter.SyncFontMetaSet(c.Request.Context(), force)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// UploadFonts 手动上传字体文件或字体压缩包并增量入库
// POST /apis/v1/subtitle/meta-sets/fonts
func (r *Router) UploadFonts(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, subtitle.MaxFontUploadTotalSize+fontUploadBodyOverhead)
	form, err := c.MultipartForm()
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "单次上传字体总大小超过上限（200MB）"})
			return
		}
		writeError(c, errs.NewBadRequest("解析上传表单失败"))
		return
	}
	if form != nil {
		defer form.RemoveAll()
	}

	files := form.File["files"]
	if len(files) == 0 {
		writeError(c, errs.NewBadRequest("请选择至少一个字体文件或字体压缩包"))
		return
	}

	items, opened, status, err := openUploadedFonts(files)
	defer func() {
		for _, f := range opened {
			_ = f.Close()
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

	resp, err := r.subtitleSubsetter.ImportFonts(c.Request.Context(), items)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func openUploadedFonts(files []*multipart.FileHeader) ([]subtitle.UploadedFont, []io.Closer, int, error) {
	var totalSize int64
	opened := make([]io.Closer, 0, len(files))
	items := make([]subtitle.UploadedFont, 0, len(files))
	for _, header := range files {
		if header.Size == 0 {
			return nil, opened, http.StatusBadRequest, errs.NewBadRequest(fmt.Sprintf("文件 %s 内容为空", header.Filename))
		}
		if header.Size > subtitle.MaxFontFileSize {
			return nil, opened, http.StatusRequestEntityTooLarge, fmt.Errorf("文件 %s 超过单文件大小上限（100MB）", header.Filename)
		}
		totalSize += header.Size
		if totalSize > subtitle.MaxFontUploadTotalSize {
			return nil, opened, http.StatusRequestEntityTooLarge, errors.New("单次上传字体总大小超过上限（200MB）")
		}
		f, err := header.Open()
		if err != nil {
			return nil, opened, http.StatusInternalServerError, fmt.Errorf("读取上传文件 %s 失败: %w", header.Filename, err)
		}
		opened = append(opened, f)
		items = append(items, subtitle.UploadedFont{
			FileName: header.Filename,
			Size:     header.Size,
			Content:  io.LimitReader(f, subtitle.MaxFontFileSize+1),
		})
	}
	return items, opened, http.StatusOK, nil
}

// CountSubtitleMetaSet 统计字幕元数据集数量
// GET /apis/v1/subtitle/meta-sets/stats
func (r *Router) GetSubtitleMetaSetStats(c *gin.Context) {
	stats, err := r.subtitleSubsetter.GetFontMetaSetStats(c.Request.Context())
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, stats)
}

// ListFonts 列出所有字体
// GET /apis/v1/subtitle/meta-sets/fonts?page=1&page_size=10
func (r *Router) ListFonts(c *gin.Context) {
	var req subtitle.ListFontsReq
	if err := c.ShouldBindQuery(&req); err != nil {
		writeError(c, err)
		return
	}
	fonts, err := r.subtitleSubsetter.ListFonts(c.Request.Context(), req)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, fonts)
}
