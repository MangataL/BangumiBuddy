package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/internal/web"
)

type uploadSubtitleItem struct {
	FileName      string `json:"fileName" jsonschema:"字幕文件名，需包含受支持的字幕后缀（如 ep01.sc.ass）"`
	Content       string `json:"content,omitempty" jsonschema:"UTF-8 字幕文本内容（与 contentBase64、url 三选一）"`
	ContentBase64 string `json:"contentBase64,omitempty" jsonschema:"Base64 编码的原始字幕字节，适用于非 UTF-8 编码（与 content、url 三选一）"`
	URL           string `json:"url,omitempty" jsonschema:"公网 HTTPS 字幕直链，由服务端下载（与 content、contentBase64 三选一）"`
}

type uploadSubtitlesInput struct {
	magnetTaskInput
	Subtitles       []uploadSubtitleItem `json:"subtitles" jsonschema:"待上传的字幕列表"`
	DstPath         string               `json:"dstPath,omitempty" jsonschema:"种子内的媒体文件或目录路径，省略时选择根目录"`
	EpisodeLocation string               `json:"episodeLocation,omitempty" jsonschema:"用于解析集数的位置规则"`
	EpisodeOffset   *int                 `json:"episodeOffset,omitempty" jsonschema:"字幕集数偏移量"`
	Season          *int                 `json:"season,omitempty" jsonschema:"目标剧集季度"`
	ExtensionLevel  *int                 `json:"extensionLevel,omitempty" jsonschema:"保留字幕文件名的扩展名层数，省略时全部保留"`
	SyncToLibrary   *bool                `json:"syncToLibrary,omitempty" jsonschema:"默认 true。写入下载目录后，若对应视频已可入库则自动同步到媒体库"`
}

type uploadedSubtitleSummary struct {
	FileName      string `json:"fileName"`
	NewFileName   string `json:"newFileName"`
	MediaFilePath string `json:"mediaFilePath,omitempty"`
}

type subtitleLibrarySyncOutput struct {
	Status    string                           `json:"status"` // synced | partial_failed | skipped | disabled
	Message   string                           `json:"message,omitempty"`
	Warning   string                           `json:"warning,omitempty"`
	Succeeded []string                         `json:"succeeded,omitempty"`
	Skipped   []string                         `json:"skipped,omitempty"`
	Failed    []transfer.MagnetTransferFailure `json:"failed,omitempty"`
}

type uploadSubtitlesOutput struct {
	SuccessCount  int                       `json:"successCount"`
	Written       []uploadedSubtitleSummary `json:"written"`
	FailedDetails map[string]string         `json:"failedDetails"`
	Sync          subtitleLibrarySyncOutput `json:"sync"`
}

// subtitleURLClient 允许单元测试注入受控 HTTP 客户端；生产环境默认使用带防 SSRF 拨号器的公网 HTTPS 客户端。
var subtitleURLClient = newSafeSubtitleHTTPClient()

func registerUploadSubtitlesTool(c *catalog, d Dependencies) {
	addTool(c, mcpoauth.LibraryWrite, "upload_subtitles",
		"直接上传字幕内容（UTF-8 文本、Base64 或公网 HTTPS 直链）到磁力任务下载目录，目标已有同名字幕时可能覆盖；默认在视频已可入库时自动同步对应视频到媒体库。",
		destructive,
		func(ctx context.Context, in uploadSubtitlesInput) (uploadSubtitlesOutput, error) {
			return handleUploadSubtitles(ctx, d, in)
		})
}

func handleUploadSubtitles(ctx context.Context, d Dependencies, in uploadSubtitlesInput) (uploadSubtitlesOutput, error) {
	fileNames, err := validateUploadSubtitlesInput(in)
	if err != nil {
		return uploadSubtitlesOutput{}, err
	}
	matches, err := matchUploadSubtitles(ctx, d.Magnet, in, fileNames)
	if err != nil {
		return uploadSubtitlesOutput{}, err
	}
	uploadItems, err := buildUploadedSubtitles(ctx, in.Subtitles, matches)
	if err != nil {
		return uploadSubtitlesOutput{}, err
	}

	result, err := d.Magnet.UploadSubtitles(ctx, magnet.UploadSubtitlesReq{
		TaskID:    in.TaskID,
		Subtitles: uploadItems,
	})
	if err != nil {
		return uploadSubtitlesOutput{}, errors.New("上传写入字幕失败")
	}

	out, mediaPaths := buildUploadSubtitlesOutput(result, matches)
	syncEnabled := in.SyncToLibrary == nil || *in.SyncToLibrary
	out.Sync = syncUploadedSubtitles(ctx, d.Web, in.TaskID, syncEnabled, mediaPaths)
	return out, nil
}

func validateUploadSubtitlesInput(in uploadSubtitlesInput) ([]string, error) {
	if strings.TrimSpace(in.TaskID) == "" {
		return nil, errors.New("需提供磁力任务 ID")
	}
	if len(in.Subtitles) == 0 {
		return nil, errors.New("需提供至少一个待上传的字幕")
	}

	fileNames := make([]string, 0, len(in.Subtitles))
	seenNames := make(map[string]struct{}, len(in.Subtitles))
	for _, item := range in.Subtitles {
		if err := magnet.ValidateSubtitleFileName(item.FileName); err != nil {
			return nil, errors.New("字幕文件名无效或格式不受支持")
		}
		if _, dup := seenNames[item.FileName]; dup {
			return nil, errors.New("待上传字幕列表包含重复文件名")
		}
		if countSubtitleSources(item) != 1 {
			return nil, errors.New("每条字幕必须在 content、contentBase64、url 中恰选其一")
		}
		seenNames[item.FileName] = struct{}{}
		fileNames = append(fileNames, item.FileName)
	}
	return fileNames, nil
}

func countSubtitleSources(item uploadSubtitleItem) int {
	sources := 0
	if item.Content != "" {
		sources++
	}
	if strings.TrimSpace(item.ContentBase64) != "" {
		sources++
	}
	if strings.TrimSpace(item.URL) != "" {
		sources++
	}
	return sources
}

func matchUploadSubtitles(ctx context.Context, m magnet.Interface, in uploadSubtitlesInput, fileNames []string) (map[string]magnet.AddSubtitlesResult, error) {
	preview, err := m.PreviewAddSubtitles(ctx, magnet.PreviewAddSubtitlesReq{
		TaskID:            in.TaskID,
		SubtitleFileNames: fileNames,
		DstPath:           in.DstPath,
		EpisodeLocation:   in.EpisodeLocation,
		EpisodeOffset:     in.EpisodeOffset,
		Season:            in.Season,
		ExtensionLevel:    in.ExtensionLevel,
	})
	if err != nil {
		return nil, errors.New("预览匹配字幕目标失败")
	}

	seenTargets := make(map[string]struct{}, len(fileNames))
	matches := make(map[string]magnet.AddSubtitlesResult, len(fileNames))
	for _, name := range fileNames {
		match, ok := preview.SubtileFiles[name]
		if !ok || match.Error != "" || match.TargetRelPath == "" {
			return nil, fmt.Errorf("字幕 %s 无法匹配到目标视频，请先调用 preview_subtitle_matches 检查", name)
		}
		if err := magnet.ValidateSubtitleTargetRelPath(match.TargetRelPath); err != nil {
			return nil, fmt.Errorf("字幕 %s 匹配出的目标路径无效，请调整匹配或扩展层级参数", name)
		}
		cleanTarget := filepath.ToSlash(filepath.Clean(filepath.FromSlash(match.TargetRelPath)))
		if _, dup := seenTargets[cleanTarget]; dup {
			return nil, errors.New("多个字幕重命名后目标路径冲突，请调整筛选或扩展层级")
		}
		seenTargets[cleanTarget] = struct{}{}
		matches[name] = match
	}
	return matches, nil
}

func buildUploadedSubtitles(ctx context.Context, items []uploadSubtitleItem, matches map[string]magnet.AddSubtitlesResult) ([]magnet.UploadedSubtitle, error) {
	var totalSize int64
	uploadItems := make([]magnet.UploadedSubtitle, 0, len(items))
	for _, item := range items {
		limit := min(magnet.MaxSubtitleFileSize, magnet.MaxSubtitleUploadTotalSize-totalSize)
		data, err := readUploadSubtitleBytes(ctx, item, limit)
		if err != nil {
			return nil, err
		}
		totalSize += int64(len(data))
		uploadItems = append(uploadItems, magnet.UploadedSubtitle{
			SourceName:    item.FileName,
			TargetRelPath: matches[item.FileName].TargetRelPath,
			Size:          int64(len(data)),
			Content:       bytes.NewReader(data),
		})
	}
	return uploadItems, nil
}

func buildUploadSubtitlesOutput(result magnet.AddSubtitlesResp, matches map[string]magnet.AddSubtitlesResult) (uploadSubtitlesOutput, []string) {
	out := uploadSubtitlesOutput{
		SuccessCount:  result.SuccessCount,
		Written:       make([]uploadedSubtitleSummary, 0, len(result.SucceededSources)),
		FailedDetails: make(map[string]string, len(result.FailedDetails)),
	}
	for name := range result.FailedDetails {
		out.FailedDetails[name] = "写入字幕失败"
	}
	mediaPaths := make([]string, 0, len(result.SucceededSources))
	seenMedia := make(map[string]struct{}, len(result.SucceededSources))
	for _, src := range result.SucceededSources {
		match := matches[src]
		out.Written = append(out.Written, uploadedSubtitleSummary{
			FileName:      src,
			NewFileName:   match.NewFileName,
			MediaFilePath: match.MediaFilePath,
		})
		if match.MediaFilePath != "" {
			if _, dup := seenMedia[match.MediaFilePath]; !dup {
				seenMedia[match.MediaFilePath] = struct{}{}
				mediaPaths = append(mediaPaths, match.MediaFilePath)
			}
		}
	}
	return out, mediaPaths
}

type classifiedSyncMedia struct {
	ready       []string
	downloading []string
	unselected  []string
	unavailable []string
}

func (c classifiedSyncMedia) allSkipped() []string {
	out := make([]string, 0, len(c.downloading)+len(c.unselected)+len(c.unavailable))
	out = append(out, c.downloading...)
	out = append(out, c.unselected...)
	out = append(out, c.unavailable...)
	return out
}

func (c classifiedSyncMedia) skipReasonSummary() string {
	var parts []string
	if len(c.downloading) > 0 {
		parts = append(parts, fmt.Sprintf("正在下载中（完成后将随任务自动入库）：%s", strings.Join(c.downloading, "、")))
	}
	if len(c.unselected) > 0 {
		parts = append(parts, fmt.Sprintf("未选中下载（不会自动入库）：%s", strings.Join(c.unselected, "、")))
	}
	if len(c.unavailable) > 0 {
		parts = append(parts, fmt.Sprintf("任务暂不可入库（状态异常或下载清单未就绪）：%s", strings.Join(c.unavailable, "、")))
	}
	return strings.Join(parts, "；")
}

func classifyMediaForSync(taskInfo web.MagnetTask, mediaPaths []string) classifiedSyncMedia {
	fileDownload := make(map[string]bool, len(taskInfo.Torrent.Files))
	for _, f := range taskInfo.Torrent.Files {
		fileDownload[f.FileName] = f.Download
	}
	downloading := taskInfo.DownloadStatus == downloader.TorrentStatusDownloading

	var c classifiedSyncMedia
	for _, path := range mediaPaths {
		if slices.Contains(taskInfo.TransferableFiles, path) {
			c.ready = append(c.ready, path)
			continue
		}
		if selected, known := fileDownload[path]; known && !selected {
			c.unselected = append(c.unselected, path)
			continue
		}
		if downloading {
			c.downloading = append(c.downloading, path)
			continue
		}
		c.unavailable = append(c.unavailable, path)
	}
	return c
}

func syncUploadedSubtitles(ctx context.Context, w web.Interface, taskID string, syncEnabled bool, mediaPaths []string) subtitleLibrarySyncOutput {
	if !syncEnabled {
		return subtitleLibrarySyncOutput{Status: "disabled", Message: "已跳过媒体库同步"}
	}
	if len(mediaPaths) == 0 || w == nil {
		return subtitleLibrarySyncOutput{Status: "skipped", Message: "无需要同步到媒体库的视频"}
	}
	taskInfo, err := w.GetMagnetTask(ctx, taskID)
	if err != nil {
		return subtitleLibrarySyncOutput{Status: "partial_failed", Message: "字幕已写入下载目录，但读取任务入库状态失败"}
	}
	classified := classifyMediaForSync(taskInfo, mediaPaths)
	skippedByState := classified.allSkipped()
	if len(classified.ready) == 0 {
		return subtitleLibrarySyncOutput{
			Status:  "skipped",
			Message: classified.skipReasonSummary(),
			Skipped: skippedByState,
		}
	}
	tr, err := w.TransferMagnetFiles(ctx, taskID, transfer.MagnetTransferReq{FileNames: classified.ready})
	if err != nil {
		return subtitleLibrarySyncOutput{Status: "partial_failed", Message: "字幕已写入下载目录，但同步媒体库失败", Skipped: skippedByState}
	}
	allSkipped := append(append([]string(nil), tr.Skipped...), skippedByState...)
	status, message := "synced", "已同步到媒体库"
	if len(tr.Failed) > 0 {
		status, message = "partial_failed", "字幕已写入下载目录，部分视频同步媒体库失败"
	}
	if reason := classified.skipReasonSummary(); reason != "" {
		message = fmt.Sprintf("%s；未参与同步：%s", message, reason)
	}
	return subtitleLibrarySyncOutput{
		Status:    status,
		Message:   message,
		Warning:   tr.Warning,
		Succeeded: tr.Succeeded,
		Skipped:   allSkipped,
		Failed:    tr.Failed,
	}
}

func readUploadSubtitleBytes(ctx context.Context, item uploadSubtitleItem, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, errors.New("单次上传字幕总大小超过上限（50MB）")
	}
	switch {
	case item.Content != "":
		if int64(len(item.Content)) > maxBytes {
			return nil, fmt.Errorf("字幕 %s 超过大小上限", item.FileName)
		}
		return []byte(item.Content), nil
	case strings.TrimSpace(item.ContentBase64) != "":
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(item.ContentBase64))
		if err != nil {
			return nil, fmt.Errorf("字幕 %s 的 Base64 内容无效", item.FileName)
		}
		if len(raw) == 0 {
			return nil, fmt.Errorf("字幕 %s 内容为空", item.FileName)
		}
		if int64(len(raw)) > maxBytes {
			return nil, fmt.Errorf("字幕 %s 超过大小上限", item.FileName)
		}
		return raw, nil
	default:
		return fetchPublicSubtitle(ctx, strings.TrimSpace(item.URL), subtitleURLClient, maxBytes)
	}
}

func validatePublicSubtitleURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" || u.User != nil {
		return nil, errors.New("字幕直链必须是无凭据的公网 HTTPS 地址")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return nil, errors.New("不允许访问本地或内网字幕地址")
	}
	if addr, err := netip.ParseAddr(host); err == nil && !isPublicSubtitleAddr(addr) {
		return nil, errors.New("不允许访问本地或内网字幕地址")
	}
	return u, nil
}

func fetchPublicSubtitle(ctx context.Context, rawURL string, client *http.Client, maxBytes int64) ([]byte, error) {
	if _, err := validatePublicSubtitleURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("构造字幕下载请求失败")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("下载远程字幕失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载远程字幕失败（需返回完整 HTTP 200，实际 HTTP %d）", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, errors.New("读取远程字幕内容失败")
	}
	if len(data) == 0 {
		return nil, errors.New("远程字幕内容为空")
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("远程字幕文件超过大小上限")
	}
	return data, nil
}

var reservedPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),   // RFC 6598 CGNAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF Protocol Assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("198.18.0.0/15"),   // Benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),     // Reserved
	netip.MustParsePrefix("2001:db8::/32"),   // Documentation
}

func isPublicSubtitleAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || !addr.IsGlobalUnicast() ||
		addr.IsPrivate() || addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	for _, prefix := range reservedPublicPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func newSafeSubtitleHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_ string, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return errors.New("无效的目标地址")
			}
			addr, err := netip.ParseAddr(host)
			if err != nil || !isPublicSubtitleAddr(addr) {
				return errors.New("不允许访问非公网 IP")
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			DialContext:         dialer.DialContext,
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			if _, err := validatePublicSubtitleURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}
