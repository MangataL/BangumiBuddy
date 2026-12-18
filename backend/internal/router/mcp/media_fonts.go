package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

type rebuildFontIndexInput struct {
	Force bool `json:"force,omitempty" jsonschema:"默认 false 执行增量同步；设为 true 强制全量重建字体索引"`
}

type checkSubtitleMissingFontsInput struct {
	SubtitlePath  string `json:"subtitlePath,omitempty" jsonschema:"服务器上的 ASS/SSA 字幕文件或目录路径（与 taskID、torrentHash、content、contentBase64 五选一）"`
	TaskID        string `json:"taskID,omitempty" jsonschema:"磁力任务 ID，检测该任务下载目录中的 ASS/SSA 字幕（自动叠加种子自带字体）"`
	TorrentHash   string `json:"torrentHash,omitempty" jsonschema:"种子哈希，检测该种子下载目录中的 ASS/SSA 字幕（自动叠加种子自带字体）"`
	Content       string `json:"content,omitempty" jsonschema:"UTF-8 编码的 ASS/SSA 字幕文本内容"`
	ContentBase64 string `json:"contentBase64,omitempty" jsonschema:"Base64 编码的 ASS/SSA 字幕原始内容"`
}

type importFontFileItem struct {
	FileName      string `json:"fileName" jsonschema:"字体文件名或字体压缩包文件名（如 font.ttf、fonts.zip）"`
	ContentBase64 string `json:"contentBase64,omitempty" jsonschema:"Base64 编码的文件字节（与 url 二选一）"`
	URL           string `json:"url,omitempty" jsonschema:"公网 HTTPS 文件直链，由服务端下载（与 contentBase64 二选一）"`
}

type importFontsInput struct {
	SourcePath string               `json:"sourcePath,omitempty" jsonschema:"服务器上的字体文件、字体目录或字体压缩包路径（与 files 二选一）"`
	Files      []importFontFileItem `json:"files,omitempty" jsonschema:"待上传导入的字体文件或字体压缩包列表（与 sourcePath 二选一）"`
}

var fontURLClient = func() *http.Client {
	client := newSafeSubtitleHTTPClient()
	client.Timeout = 60 * time.Second
	return client
}()

func registerFontTools(c *catalog, d Dependencies) {
	addTool(c, mcpoauth.LibraryRead, "list_fonts", "分页列出字幕字体索引中的字体。", readOnly,
		func(ctx context.Context, in mediaPage) (fontsOutput, error) {
			page, size, err := in.values()
			if err != nil {
				return fontsOutput{}, err
			}
			fonts, err := d.SubtitleOperator.ListFonts(ctx, subtitle.ListFontsReq{Page: page, PageSize: size})
			return mediaResult(fontsOutput{Fonts: append([]subtitle.Font{}, fonts...)}, err, "读取字体列表失败")
		})

	addTool(c, mcpoauth.LibraryRead, "get_font_index_stats", "查询字幕字体索引的条目数、初始化状态及是否需要重建。", readOnly,
		func(ctx context.Context, _ empty) (subtitle.FontMetaSetStats, error) {
			stats, err := d.SubtitleOperator.GetFontMetaSetStats(ctx)
			return mediaResult(stats, err, "读取字体索引统计失败")
		})

	addTool(c, mcpoauth.LibraryRead, "check_subtitle_missing_fonts",
		"检测 ASS/SSA 字幕相对于当前字体库缺失的字体。支持服务器路径、磁力任务 ID、种子哈希或直接传入字幕内容（五选一）。",
		readOnly,
		func(ctx context.Context, in checkSubtitleMissingFontsInput) (subtitle.MissingFontsCheckResult, error) {
			return handleCheckSubtitleMissingFonts(ctx, d, in)
		})

	addTool(c, mcpoauth.LibraryWrite, "rebuild_font_index",
		"同步字幕字体目录并更新字体索引。默认执行增量同步，传入 force=true 时强制全量重建。",
		write,
		func(ctx context.Context, in rebuildFontIndexInput) (subtitle.FontSyncResult, error) {
			res, err := d.SubtitleOperator.SyncFontMetaSet(ctx, in.Force)
			return mediaResult(res, err, "同步字体索引失败")
		})

	addTool(c, mcpoauth.LibraryWrite, "import_fonts",
		"导入未收录的字体文件或字体压缩包到字体库并增量更新索引。支持服务器路径（sourcePath）或上传内容/公网 HTTPS 直链（files）二选一。",
		write,
		func(ctx context.Context, in importFontsInput) (subtitle.FontImportResult, error) {
			return handleImportFonts(ctx, d, in)
		})
}

func countMissingFontCheckSources(in checkSubtitleMissingFontsInput) int {
	sources := 0
	for _, v := range []string{
		strings.TrimSpace(in.SubtitlePath),
		strings.TrimSpace(in.TaskID),
		strings.TrimSpace(in.TorrentHash),
		in.Content,
		strings.TrimSpace(in.ContentBase64),
	} {
		if v != "" {
			sources++
		}
	}
	return sources
}

func resolveTorrentForTask(ctx context.Context, d Dependencies, taskID string) (downloader.Torrent, bool, error) {
	if d.Magnet == nil || d.Torrents == nil {
		return downloader.Torrent{}, false, errors.New("磁力任务或种子服务未初始化")
	}
	task, err := d.Magnet.GetTask(ctx, taskID)
	if err != nil {
		return downloader.Torrent{}, false, errors.New("获取磁力任务失败")
	}
	if task.Status != magnet.TaskStatusInitSuccess {
		return downloader.Torrent{}, false, errors.New("磁力任务尚未确认下载，请先确认任务后再检测")
	}
	if strings.TrimSpace(task.Torrent.Hash) == "" {
		return downloader.Torrent{}, false, errors.New("磁力任务尚未关联种子")
	}
	torrent, err := d.Torrents.Get(ctx, task.Torrent.Hash)
	if err != nil {
		return downloader.Torrent{}, false, errors.New("获取任务对应种子失败")
	}
	incomplete := false
	if len(torrent.FileNames) == 0 {
		if len(task.Torrent.Files) == 0 {
			return downloader.Torrent{}, false, errors.New("磁力任务文件清单尚未就绪，请等待初始化或下载同步完成后再检测")
		}
		var selected []string
		for _, f := range task.Torrent.Files {
			if f.Download && strings.TrimSpace(f.FileName) != "" {
				selected = append(selected, f.FileName)
			}
		}
		if len(selected) == 0 {
			return downloader.Torrent{}, false, errors.New("磁力任务尚未选中任何待下载文件")
		}
		torrent.FileNames = selected
		incomplete = true
	}
	return torrent, incomplete, nil
}

func handleCheckSubtitleMissingFonts(ctx context.Context, d Dependencies, in checkSubtitleMissingFontsInput) (subtitle.MissingFontsCheckResult, error) {
	if d.SubtitleOperator == nil {
		return subtitle.MissingFontsCheckResult{}, errors.New("字幕字体服务未初始化")
	}
	if countMissingFontCheckSources(in) != 1 {
		return subtitle.MissingFontsCheckResult{}, errors.New("必须在 subtitlePath、taskID、torrentHash、content、contentBase64 中恰选其一")
	}

	switch {
	case strings.TrimSpace(in.SubtitlePath) != "":
		return checkMissingFontsByPath(ctx, d.SubtitleOperator, strings.TrimSpace(in.SubtitlePath))
	case strings.TrimSpace(in.TaskID) != "":
		torrent, incomplete, err := resolveTorrentForTask(ctx, d, strings.TrimSpace(in.TaskID))
		if err != nil {
			return subtitle.MissingFontsCheckResult{}, err
		}
		return checkMissingFontsByTorrent(ctx, d.SubtitleOperator, torrent, incomplete)
	case strings.TrimSpace(in.TorrentHash) != "":
		if d.Torrents == nil {
			return subtitle.MissingFontsCheckResult{}, errors.New("种子服务未初始化")
		}
		torrent, err := d.Torrents.Get(ctx, strings.TrimSpace(in.TorrentHash))
		if err != nil {
			return subtitle.MissingFontsCheckResult{}, errors.New("获取种子失败")
		}
		if len(torrent.FileNames) == 0 {
			return subtitle.MissingFontsCheckResult{}, errors.New("种子文件清单尚未就绪，请等待下载完成后再检测")
		}
		return checkMissingFontsByTorrent(ctx, d.SubtitleOperator, torrent, false)
	default:
		return checkMissingFontsInline(ctx, d.SubtitleOperator, in.Content, in.ContentBase64)
	}
}

func collectSubtitleFilesFromPath(rawPath string) ([]string, string, error) {
	absPath, err := filepath.Abs(rawPath)
	if err != nil {
		return nil, "", errors.New("解析字幕路径失败")
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "", errors.New("指定的字幕路径不存在")
		}
		return nil, "", errors.New("读取字幕路径信息失败")
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() || !isCheckableASSFile(absPath) {
			return nil, "", errors.New("仅支持检测 .ass 或 .ssa 字幕文件")
		}
		return []string{absPath}, filepath.Dir(absPath), nil
	}

	var files []string
	err = filepath.WalkDir(absPath, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path != absPath && errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if isCheckableASSFile(d.Name()) && !isSubsettedSubtitleName(d.Name()) {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, "", errors.New("扫描字幕目录失败")
	}
	sort.Strings(files)
	return files, absPath, nil
}

func checkMissingFontsByPath(ctx context.Context, subsetter subtitle.Subsetter, rawPath string) (subtitle.MissingFontsCheckResult, error) {
	files, baseDir, err := collectSubtitleFilesFromPath(rawPath)
	if err != nil {
		return subtitle.MissingFontsCheckResult{}, err
	}
	res, err := subsetter.CheckMissingFonts(ctx, files)
	if err != nil {
		return subtitle.MissingFontsCheckResult{}, errors.New("检测字幕缺失字体失败")
	}
	normalizeCheckResultPaths(&res, baseDir)
	return res, nil
}

func checkMissingFontsByTorrent(ctx context.Context, baseSubsetter subtitle.Subsetter, torrent downloader.Torrent, incomplete bool) (subtitle.MissingFontsCheckResult, error) {
	if strings.TrimSpace(torrent.Path) == "" {
		return subtitle.MissingFontsCheckResult{}, errors.New("种子下载目录尚未就绪")
	}
	if _, err := os.Stat(torrent.Path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return subtitle.MissingFontsCheckResult{}, errors.New("种子下载目录不存在")
		}
		return subtitle.MissingFontsCheckResult{}, errors.New("读取种子下载目录失败")
	}

	files, pendingSubtitles, scanErrs := collectTorrentSubtitles(torrent, incomplete)
	if incomplete && len(files) == 0 && len(scanErrs) == 0 {
		return subtitle.MissingFontsCheckResult{}, errors.New("磁力任务仍在下载中，尚未发现已落盘或已上传的字幕文件")
	}

	activeSubsetter := baseSubsetter
	usedTorrentFonts := false
	var fontDiag string

	fontFiles, missingFontsCount, closeFunc, fontErr := transfer.InspectTorrentFontFiles(ctx, torrent, !incomplete)
	if closeFunc != nil {
		defer closeFunc()
	}
	if fontErr != nil {
		fontDiag = "提取种子自带字体存在异常，部分或全部种子字体未参与本次检测"
	}
	if len(fontFiles) > 0 {
		tempSubsetter, tempErr := baseSubsetter.UsingTempFontFiles(ctx, fontFiles)
		if tempErr == nil && tempSubsetter != nil {
			activeSubsetter = tempSubsetter
			usedTorrentFonts = true
		} else if fontDiag == "" {
			fontDiag = "加载种子自带字体失败，本次仅基于主字体库检测"
		}
	}

	res, err := activeSubsetter.CheckMissingFonts(ctx, files)
	if err != nil {
		return subtitle.MissingFontsCheckResult{}, errors.New("检测种子字幕缺失字体失败")
	}
	res.UsedTorrentFonts = usedTorrentFonts
	if incomplete {
		var scopeParts []string
		if pendingSubtitles > 0 {
			scopeParts = append(scopeParts, fmt.Sprintf("%d 个计划字幕", pendingSubtitles))
		}
		if missingFontsCount > 0 {
			scopeParts = append(scopeParts, fmt.Sprintf("%d 个计划字体/字体包", missingFontsCount))
		}
		if len(scopeParts) > 0 {
			res.IncompleteWarning = fmt.Sprintf("任务仍在下载中，本次仅检测当前已落盘或已上传的字幕（尚有 %s 未落盘）", strings.Join(scopeParts, "、"))
		} else {
			res.IncompleteWarning = "任务仍在下载中，本次仅基于当前已落盘或已上传的文件检测"
		}
	}
	for k, v := range scanErrs {
		if res.Errors == nil {
			res.Errors = make(map[string]string)
		}
		res.Errors[k] = v
	}
	if fontDiag != "" {
		if res.Errors == nil {
			res.Errors = make(map[string]string)
		}
		res.Errors["_torrent_fonts"] = fontDiag
	}
	normalizeCheckResultPaths(&res, torrent.Path)
	return res, nil
}

func checkMissingFontsInline(ctx context.Context, subsetter subtitle.Subsetter, content, contentBase64 string) (subtitle.MissingFontsCheckResult, error) {
	var raw []byte
	if content != "" {
		if int64(len(content)) > magnet.MaxSubtitleFileSize {
			return subtitle.MissingFontsCheckResult{}, errors.New("字幕内容超过大小上限（10MB）")
		}
		raw = []byte(content)
	} else {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(contentBase64))
		if err != nil {
			return subtitle.MissingFontsCheckResult{}, errors.New("字幕 Base64 内容无效")
		}
		if len(decoded) == 0 {
			return subtitle.MissingFontsCheckResult{}, errors.New("字幕内容为空")
		}
		if int64(len(decoded)) > magnet.MaxSubtitleFileSize {
			return subtitle.MissingFontsCheckResult{}, errors.New("字幕内容超过大小上限（10MB）")
		}
		raw = decoded
	}

	tmpFile, err := os.CreateTemp("", "bb-check-sub-*.ass")
	if err != nil {
		return subtitle.MissingFontsCheckResult{}, errors.New("创建临时字幕文件失败")
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		return subtitle.MissingFontsCheckResult{}, errors.New("写入临时字幕文件失败")
	}
	if err := tmpFile.Close(); err != nil {
		return subtitle.MissingFontsCheckResult{}, errors.New("关闭临时字幕文件失败")
	}

	res, err := subsetter.CheckMissingFonts(ctx, []string{tmpPath})
	if err != nil {
		return subtitle.MissingFontsCheckResult{}, errors.New("检测字幕缺失字体失败")
	}
	replaceCheckResultPath(&res, tmpPath, "inline.ass")
	return res, nil
}

func collectTorrentSubtitles(torrent downloader.Torrent, incomplete bool) ([]string, int, map[string]string) {
	cleanRoot := filepath.Clean(torrent.Path)
	seen := make(map[string]struct{})
	scanErrs := make(map[string]string)
	pendingSubtitles := 0

	addIfValid := func(fullPath string, fromListing bool) {
		clean := filepath.Clean(fullPath)
		if _, dup := seen[clean]; dup {
			return
		}
		base := filepath.Base(clean)
		if !isCheckableASSFile(base) || isSubsettedSubtitleName(base) {
			return
		}
		info, err := os.Stat(clean)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				if fromListing {
					if incomplete {
						pendingSubtitles++
					} else {
						scanErrs[clean] = "字幕文件不存在或已被移走"
					}
				}
				return
			}
			scanErrs[clean] = "读取字幕文件失败"
			return
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return
		}
		seen[clean] = struct{}{}
	}

	for _, name := range torrent.FileNames {
		normalized := strings.ReplaceAll(name, `\`, "/")
		full := filepath.Clean(filepath.Join(cleanRoot, filepath.FromSlash(normalized)))
		rel, relErr := filepath.Rel(cleanRoot, full)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		addIfValid(full, true)
		// 同时覆盖挂载/上传到同视频旁的伴随外挂字幕。
		if utils.IsMediaFile(full) {
			companions, err := utils.FindSameBaseFiles(full)
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					scanErrs[full] = "扫描伴随字幕失败"
				}
				continue
			}
			for _, c := range companions {
				addIfValid(c, false)
			}
		}
	}

	files := make([]string, 0, len(seen))
	for f := range seen {
		files = append(files, f)
	}
	sort.Strings(files)
	return files, pendingSubtitles, scanErrs
}

func isCheckableASSFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".ass" || ext == ".ssa"
}

func isSubsettedSubtitleName(name string) bool {
	return strings.Contains(strings.ToLower(name), subtitle.SubtitleSubsetExt)
}

func normalizeCheckResultPaths(res *subtitle.MissingFontsCheckResult, baseDir string) {
	if baseDir == "" {
		return
	}
	relOf := func(p string) string {
		if rel, err := filepath.Rel(baseDir, p); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
		return filepath.ToSlash(p)
	}
	for i := range res.MissingFonts {
		for j, f := range res.MissingFonts[i].Files {
			res.MissingFonts[i].Files[j] = relOf(f)
		}
		sort.Strings(res.MissingFonts[i].Files)
	}
	if len(res.Errors) > 0 {
		next := make(map[string]string, len(res.Errors))
		for k, v := range res.Errors {
			next[relOf(k)] = v
		}
		res.Errors = next
	}
}

func replaceCheckResultPath(res *subtitle.MissingFontsCheckResult, oldPath, display string) {
	for i := range res.MissingFonts {
		for j, f := range res.MissingFonts[i].Files {
			if f == oldPath {
				res.MissingFonts[i].Files[j] = display
			}
		}
	}
	if len(res.Errors) > 0 {
		next := make(map[string]string, len(res.Errors))
		for k, v := range res.Errors {
			if k == oldPath {
				next[display] = v
			} else {
				next[k] = v
			}
		}
		res.Errors = next
	}
}

func handleImportFonts(ctx context.Context, d Dependencies, in importFontsInput) (subtitle.FontImportResult, error) {
	if d.SubtitleOperator == nil {
		return subtitle.FontImportResult{}, errors.New("字幕字体服务未初始化")
	}
	hasPath := strings.TrimSpace(in.SourcePath) != ""
	hasFiles := len(in.Files) > 0
	if hasPath == hasFiles {
		return subtitle.FontImportResult{}, errors.New("必须在 sourcePath 与 files 中二选一")
	}

	if hasPath {
		res, err := d.SubtitleOperator.ImportFontsFromPath(ctx, strings.TrimSpace(in.SourcePath))
		return mediaResult(res, err, "导入字体失败")
	}

	var (
		totalSize int64
		uploaded  = make([]subtitle.UploadedFont, 0, len(in.Files))
	)
	for _, item := range in.Files {
		fileName := strings.TrimSpace(item.FileName)
		if fileName == "" {
			return subtitle.FontImportResult{}, errors.New("待导入的字体文件名不能为空")
		}
		hasB64 := strings.TrimSpace(item.ContentBase64) != ""
		hasURL := strings.TrimSpace(item.URL) != ""
		if hasB64 == hasURL {
			return subtitle.FontImportResult{}, fmt.Errorf("文件 %s 必须在 contentBase64 与 url 中二选一", fileName)
		}

		limit := min(subtitle.MaxFontFileSize, subtitle.MaxFontUploadTotalSize-totalSize)
		if limit <= 0 {
			return subtitle.FontImportResult{}, errors.New("单次导入字体总大小超过上限（200MB）")
		}

		var raw []byte
		var err error
		if hasB64 {
			raw, err = base64.StdEncoding.DecodeString(strings.TrimSpace(item.ContentBase64))
			if err != nil {
				return subtitle.FontImportResult{}, fmt.Errorf("文件 %s 的 Base64 内容无效", fileName)
			}
			if len(raw) == 0 {
				return subtitle.FontImportResult{}, fmt.Errorf("文件 %s 内容为空", fileName)
			}
			if int64(len(raw)) > limit {
				return subtitle.FontImportResult{}, fmt.Errorf("文件 %s 超过大小上限", fileName)
			}
		} else {
			raw, err = fetchPublicFont(ctx, strings.TrimSpace(item.URL), fontURLClient, limit)
			if err != nil {
				return subtitle.FontImportResult{}, err
			}
		}

		totalSize += int64(len(raw))
		uploaded = append(uploaded, subtitle.UploadedFont{
			FileName: fileName,
			Size:     int64(len(raw)),
			Content:  bytes.NewReader(raw),
		})
	}

	res, err := d.SubtitleOperator.ImportFonts(ctx, uploaded)
	return mediaResult(res, err, "导入字体失败")
}

func fetchPublicFont(ctx context.Context, rawURL string, client *http.Client, maxBytes int64) ([]byte, error) {
	if _, err := validatePublicSubtitleURL(rawURL); err != nil {
		return nil, errors.New("字体直链必须是无凭据的公网 HTTPS 地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("构造字体下载请求失败")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("下载远程字体失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载远程字体失败（需返回完整 HTTP 200，实际 HTTP %d）", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, errors.New("读取远程字体内容失败")
	}
	if len(data) == 0 {
		return nil, errors.New("远程字体内容为空")
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("远程字体文件超过大小上限")
	}
	return data, nil
}
