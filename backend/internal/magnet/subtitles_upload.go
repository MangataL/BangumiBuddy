package magnet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

// resolveSubtitleSources 解析预览请求的字幕源：支持服务器路径或待上传字幕文件名列表，二者互斥。
func (m *Manager) resolveSubtitleSources(subtitlePath string, subtitleFileNames []string) ([]string, error) {
	hasPath := strings.TrimSpace(subtitlePath) != ""
	hasNames := len(subtitleFileNames) > 0
	if hasPath == hasNames {
		return nil, errs.NewBadRequest("请在 subtitlePath 与 subtitleFileNames 中二选一")
	}
	if hasPath {
		return m.getSubtitleFilesFromPath(subtitlePath)
	}
	seen := make(map[string]struct{}, len(subtitleFileNames))
	out := make([]string, 0, len(subtitleFileNames))
	for _, raw := range subtitleFileNames {
		if err := ValidateSubtitleFileName(raw); err != nil {
			return nil, err
		}
		if _, dup := seen[raw]; dup {
			return nil, errs.NewBadRequest(fmt.Sprintf("存在重复的字幕文件名: %s", raw))
		}
		seen[raw] = struct{}{}
		out = append(out, raw)
	}
	return out, nil
}

// ValidateSubtitleFileName 校验上传字幕的纯文件名合法性。
func ValidateSubtitleFileName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`+"\x00") {
		return errs.NewBadRequest(fmt.Sprintf("无效的字幕文件名: %s", name))
	}
	if filepath.Base(name) != name {
		return errs.NewBadRequest(fmt.Sprintf("字幕文件名不能包含路径: %s", name))
	}
	if !utils.IsSubtitleFile(name) {
		return errs.NewBadRequest(fmt.Sprintf("不支持的字幕文件格式: %s", name))
	}
	return nil
}

type resolvedUploadEntry struct {
	item       UploadedSubtitle
	targetPath string
}

// UploadSubtitles 将上传的字幕流安全校验后原子写入任务对应的下载目录。
func (m *Manager) UploadSubtitles(ctx context.Context, req UploadSubtitlesReq) (AddSubtitlesResp, error) {
	if strings.TrimSpace(req.TaskID) == "" {
		return AddSubtitlesResp{}, errs.NewBadRequest("需要提供磁力任务 ID")
	}
	if len(req.Subtitles) == 0 {
		return AddSubtitlesResp{}, errs.NewBadRequest("请至少提供一个待上传的字幕文件")
	}

	task, err := m.repository.GetTask(ctx, req.TaskID)
	if err != nil {
		return AddSubtitlesResp{}, fmt.Errorf("获取任务信息失败: %w", err)
	}
	if task.Status != TaskStatusInitSuccess {
		return AddSubtitlesResp{}, errs.NewBadRequest("请先解析并确认下载任务后再上传字幕")
	}

	torrent, err := m.torrentOp.Get(ctx, task.Torrent.Hash)
	if err != nil {
		return AddSubtitlesResp{}, fmt.Errorf("获取种子信息失败: %w", err)
	}
	if strings.TrimSpace(torrent.Path) == "" {
		return AddSubtitlesResp{}, errs.NewBadRequest("请等待同步种子下载目录后再上传字幕")
	}

	resolved, err := prepareUploadEntries(torrent.Path, req.Subtitles)
	if err != nil {
		return AddSubtitlesResp{}, err
	}

	resp := AddSubtitlesResp{FailedDetails: make(map[string]string)}
	var writtenTotal int64
	for _, entry := range resolved {
		limit := min(MaxSubtitleFileSize, MaxSubtitleUploadTotalSize-writtenTotal)
		if limit <= 0 {
			resp.FailedDetails[entry.item.SourceName] = "单次上传字幕总大小超过上限（50MB）"
			continue
		}
		n, writeErr := writeSubtitleAtomically(entry.targetPath, entry.item.Content, limit, entry.item.SourceName)
		if writeErr != nil {
			resp.FailedDetails[entry.item.SourceName] = writeErr.Error()
			continue
		}
		writtenTotal += n
		resp.SuccessCount++
		resp.SucceededSources = append(resp.SucceededSources, entry.item.SourceName)
	}
	return resp, nil
}

func prepareUploadEntries(torrentPath string, subs []UploadedSubtitle) ([]resolvedUploadEntry, error) {
	seenTargets := make(map[string]struct{}, len(subs))
	resolved := make([]resolvedUploadEntry, 0, len(subs))
	var declaredTotal int64
	for _, sub := range subs {
		if err := validateUploadedItemMeta(sub, &declaredTotal); err != nil {
			return nil, err
		}
		targetPath, err := resolveSafeSubtitleTargetPath(torrentPath, sub.TargetRelPath)
		if err != nil {
			return nil, err
		}
		if _, dup := seenTargets[targetPath]; dup {
			return nil, errs.NewBadRequest(fmt.Sprintf("存在重复的目标字幕路径: %s", sub.TargetRelPath))
		}
		seenTargets[targetPath] = struct{}{}
		resolved = append(resolved, resolvedUploadEntry{item: sub, targetPath: targetPath})
	}
	return resolved, nil
}

func validateUploadedItemMeta(sub UploadedSubtitle, declaredTotal *int64) error {
	if strings.TrimSpace(sub.SourceName) == "" {
		return errs.NewBadRequest("字幕源文件名不能为空")
	}
	if sub.Content == nil {
		return errs.NewBadRequest(fmt.Sprintf("字幕 %s 内容为空", sub.SourceName))
	}
	if sub.Size > MaxSubtitleFileSize {
		return errs.NewBadRequest(fmt.Sprintf("字幕 %s 超过单文件大小上限（10MB）", sub.SourceName))
	}
	if sub.Size > 0 {
		*declaredTotal += sub.Size
		if *declaredTotal > MaxSubtitleUploadTotalSize {
			return errs.NewBadRequest("单次上传字幕总大小超过上限（50MB）")
		}
	}
	return nil
}

func validateTargetRelPath(relPath string) error {
	return ValidateSubtitleTargetRelPath(relPath)
}

// ValidateSubtitleTargetRelPath 校验相对种子根目录的目标字幕路径格式与后缀合法性。
func ValidateSubtitleTargetRelPath(relPath string) error {
	if relPath == "" || relPath == "." || strings.ContainsAny(relPath, `\`+"\x00") {
		return errs.NewBadRequest(fmt.Sprintf("无效的目标字幕路径: %s", relPath))
	}
	if !fs.ValidPath(relPath) {
		return errs.NewBadRequest(fmt.Sprintf("目标字幕路径不合法: %s", relPath))
	}
	if !filepath.IsLocal(filepath.FromSlash(relPath)) {
		return errs.NewBadRequest(fmt.Sprintf("目标字幕路径不允许越界: %s", relPath))
	}
	if !utils.IsSubtitleFile(relPath) {
		return errs.NewBadRequest(fmt.Sprintf("目标路径不是受支持的字幕格式: %s", relPath))
	}
	return nil
}

func verifyNoSymlinkPath(cleanRoot, relPath string) error {
	parts := strings.Split(relPath, "/")
	cur := cleanRoot
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, statErr := os.Lstat(cur)
		if errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
		if statErr != nil {
			return fmt.Errorf("检查目标路径失败: %w", statErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errs.NewBadRequest(fmt.Sprintf("目标路径不允许指向符号链接: %s", relPath))
		}
		isLast := i == len(parts)-1
		if !isLast && !info.IsDir() {
			return errs.NewBadRequest(fmt.Sprintf("目标父路径不是目录: %s", relPath))
		}
		if isLast && info.IsDir() {
			return errs.NewBadRequest(fmt.Sprintf("目标路径已是目录，无法写入文件: %s", relPath))
		}
	}
	return nil
}

// resolveSafeSubtitleTargetPath 校验目标相对路径并拼出位于 root 子树内且不穿透符号链接的绝对路径。
func resolveSafeSubtitleTargetPath(root, relPath string) (string, error) {
	if err := validateTargetRelPath(relPath); err != nil {
		return "", err
	}
	cleanRoot := filepath.Clean(root)
	targetPath := filepath.Clean(filepath.Join(cleanRoot, filepath.FromSlash(relPath)))
	relCheck, err := filepath.Rel(cleanRoot, targetPath)
	if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", errs.NewBadRequest(fmt.Sprintf("目标字幕路径超出种子目录范围: %s", relPath))
	}
	if err := verifyNoSymlinkPath(cleanRoot, relPath); err != nil {
		return "", err
	}
	return targetPath, nil
}

func targetSubtitleFileMode(targetPath string) os.FileMode {
	if info, err := os.Lstat(targetPath); err == nil && info.Mode().IsRegular() {
		if perm := info.Mode().Perm(); perm != 0 {
			return perm
		}
	}
	return 0644
}

func copyAndCheckSubtitle(dst *os.File, content io.Reader, maxBytes int64, sourceName string) (int64, error) {
	reader := content
	if maxBytes > 0 {
		reader = io.LimitReader(content, maxBytes+1)
	}
	written, err := io.Copy(dst, reader)
	if err != nil {
		return 0, fmt.Errorf("写入字幕内容失败: %w", err)
	}
	if written == 0 {
		return 0, errs.NewBadRequest(fmt.Sprintf("字幕 %s 内容为空，拒绝写入", sourceName))
	}
	if maxBytes > 0 && written > maxBytes {
		return 0, errs.NewBadRequest(fmt.Sprintf("字幕 %s 超过大小上限", sourceName))
	}
	return written, nil
}

// writeSubtitleAtomically 将字幕内容原子写入目标路径。maxBytes > 0 时强制单文件大小上限，maxBytes == 0 不限单文件大小（供服务器本地复制）。
func writeSubtitleAtomically(targetPath string, content io.Reader, maxBytes int64, sourceName string) (int64, error) {
	if maxBytes < 0 {
		return 0, errs.NewBadRequest("单次上传字幕总大小超过上限（50MB）")
	}
	targetDir := filepath.Dir(targetPath)
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return 0, fmt.Errorf("创建目标目录失败: %w", err)
	}

	mode := targetSubtitleFileMode(targetPath)
	tmp, err := os.CreateTemp(targetDir, ".bbsubupload-*")
	if err != nil {
		return 0, fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	written, writeErr := copyAndCheckSubtitle(tmp, content, maxBytes, sourceName)
	if writeErr != nil {
		_ = tmp.Close()
		return 0, writeErr
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return 0, fmt.Errorf("设置字幕文件权限失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return 0, fmt.Errorf("关闭临时字幕文件失败: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return 0, fmt.Errorf("保存目标字幕失败: %w", err)
	}
	cleanup = false
	return written, nil
}
