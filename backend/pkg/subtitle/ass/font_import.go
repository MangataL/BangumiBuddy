package ass

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/mholt/archives"

	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/freetype"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

const (
	collectedFontsSubDir = "collected"
	uploadedFontsSubDir  = "uploaded"

	maxArchiveExtractBytes int64 = 512 * 1024 * 1024 // 压缩包解压总上限 512MB
)

type fontCandidate struct {
	displayName string
	preferred   string
	path        string
}

// CollectFontsFromDir 将目录中尚未被主字体库收录的字体自动入库到 <fontDir>/collected/。
// 同文件系统下优先创建硬链接不增加磁盘体积，跨文件系统（EXDEV）时降级为复制，并增量写入索引。
func (r *FontMetaSet) CollectFontsFromDir(ctx context.Context, srcDir string) (subtitle.FontImportResult, error) {
	if strings.TrimSpace(r.fontDir) == "" {
		return subtitle.FontImportResult{}, errors.New("未配置字体库目录")
	}
	absSrcDir, err := filepath.Abs(srcDir)
	if err != nil {
		return subtitle.FontImportResult{}, fmt.Errorf("解析源字体目录失败: %w", err)
	}
	absFontDir, err := filepath.Abs(r.fontDir)
	if err != nil {
		return subtitle.FontImportResult{}, fmt.Errorf("解析字体库目录失败: %w", err)
	}

	candidates, preFailures, err := walkDirFontCandidates(absSrcDir, absFontDir)
	if err != nil {
		return subtitle.FontImportResult{}, fmt.Errorf("遍历字体目录失败: %w", err)
	}
	if len(candidates) == 0 && len(preFailures) == 0 {
		stats, statsErr := r.repo.Stats(ctx)
		if statsErr != nil {
			return subtitle.FontImportResult{}, statsErr
		}
		return subtitle.FontImportResult{Total: stats.Total}, nil
	}
	return r.importCandidates(ctx, candidates, collectedFontsSubDir, true, preFailures)
}

// CollectFontsFromFiles 将明确归属于种子的字体文件列表中尚未收录的字体入库到 <fontDir>/collected/。
func (r *FontMetaSet) CollectFontsFromFiles(ctx context.Context, filePaths []string) (subtitle.FontImportResult, error) {
	if strings.TrimSpace(r.fontDir) == "" {
		return subtitle.FontImportResult{}, errors.New("未配置字体库目录")
	}
	absFontDir, err := filepath.Abs(r.fontDir)
	if err != nil {
		return subtitle.FontImportResult{}, fmt.Errorf("解析字体库目录失败: %w", err)
	}

	var (
		candidates  []fontCandidate
		preFailures = make(map[string]string)
		seen        = make(map[string]struct{}, len(filePaths))
	)
	for _, rawPath := range filePaths {
		absPath, absErr := filepath.Abs(rawPath)
		if absErr != nil {
			putFailureDetail(preFailures, filepath.Base(rawPath), fmt.Sprintf("解析路径失败: %v", absErr))
			continue
		}
		if _, dup := seen[absPath]; dup {
			continue
		}
		seen[absPath] = struct{}{}
		base := filepath.Base(absPath)
		if !utils.IsFontFile(base) || isIgnoredArchiveMetaFile(base) {
			continue
		}
		if isPathWithin(absFontDir, absPath) {
			continue
		}
		info, statErr := os.Stat(absPath)
		if statErr != nil {
			putFailureDetail(preFailures, base, fmt.Sprintf("读取字体文件失败: %v", statErr))
			continue
		}
		if !info.Mode().IsRegular() {
			putFailureDetail(preFailures, base, "跳过非普通文件")
			continue
		}
		candidates = append(candidates, fontCandidate{
			displayName: base,
			preferred:   base,
			path:        absPath,
		})
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].path < candidates[j].path
	})
	if len(candidates) == 0 && len(preFailures) == 0 {
		stats, statsErr := r.repo.Stats(ctx)
		if statsErr != nil {
			return subtitle.FontImportResult{}, statsErr
		}
		return subtitle.FontImportResult{Total: stats.Total}, nil
	}
	return r.importCandidates(ctx, candidates, collectedFontsSubDir, true, preFailures)
}

func walkDirFontCandidates(absSrcDir, excludeRoot string) ([]fontCandidate, map[string]string, error) {
	var (
		candidates  []fontCandidate
		preFailures = make(map[string]string)
	)
	err := filepath.WalkDir(absSrcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == absSrcDir {
				return walkErr
			}
			rel, relErr := filepath.Rel(absSrcDir, path)
			if relErr != nil {
				rel = filepath.Base(path)
			}
			putFailureDetail(preFailures, filepath.ToSlash(rel), fmt.Sprintf("读取失败: %v", walkErr))
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !utils.IsFontFile(d.Name()) || isIgnoredArchiveMetaFile(d.Name()) {
			return nil
		}
		absPath, absErr := filepath.Abs(path)
		if absErr != nil || isPathWithin(excludeRoot, absPath) {
			return nil
		}
		info, statErr := os.Stat(absPath)
		if statErr != nil {
			putFailureDetail(preFailures, d.Name(), fmt.Sprintf("读取字体文件失败: %v", statErr))
			return nil
		}
		if !info.Mode().IsRegular() {
			putFailureDetail(preFailures, d.Name(), "跳过非普通文件")
			return nil
		}
		candidates = append(candidates, fontCandidate{
			displayName: d.Name(),
			preferred:   d.Name(),
			path:        absPath,
		})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].path < candidates[j].path
	})
	return candidates, preFailures, nil
}

// ImportFonts 导入手动上传的字体文件或字体压缩包到 <fontDir>/uploaded/ 并增量更新索引。
func (r *FontMetaSet) ImportFonts(ctx context.Context, files []subtitle.UploadedFont) (subtitle.FontImportResult, error) {
	if strings.TrimSpace(r.fontDir) == "" {
		return subtitle.FontImportResult{}, errors.New("未配置字体库目录")
	}
	if len(files) == 0 {
		return subtitle.FontImportResult{}, errs.NewBadRequest("请至少提供一个字体文件或字体压缩包")
	}

	tempRoot, err := os.MkdirTemp("", "bb-font-upload-*")
	if err != nil {
		return subtitle.FontImportResult{}, fmt.Errorf("创建临时上传目录失败: %w", err)
	}
	defer os.RemoveAll(tempRoot)

	var (
		totalRead   int64
		candidates  []fontCandidate
		preFailures = make(map[string]string)
	)
	for i, item := range files {
		staged, written, failReason, fatalErr := stageUploadedFont(ctx, tempRoot, i, item, subtitle.MaxFontUploadTotalSize-totalRead)
		if fatalErr != nil {
			return subtitle.FontImportResult{}, fatalErr
		}
		totalRead += written
		if failReason != "" {
			putFailureDetail(preFailures, strings.TrimSpace(item.FileName), failReason)
			continue
		}
		candidates = append(candidates, staged...)
	}
	return r.importCandidates(ctx, candidates, uploadedFontsSubDir, false, preFailures)
}

func stageUploadedFont(
	ctx context.Context,
	tempRoot string,
	seq int,
	item subtitle.UploadedFont,
	remaining int64,
) (candidates []fontCandidate, written int64, failReason string, fatalErr error) {
	displayName := strings.TrimSpace(item.FileName)
	if displayName == "" {
		return nil, 0, "", errs.NewBadRequest("上传文件名不能为空")
	}
	safeName := sanitizeFontFileName(displayName)
	if safeName == "" {
		return nil, 0, "无效的文件名", nil
	}
	if item.Content == nil {
		return nil, 0, "文件内容为空", nil
	}
	isFont := utils.IsFontFile(safeName)
	if !isFont && !isSupportedFontArchive(safeName) {
		return nil, 0, "不支持的文件格式（仅支持字体文件或常见压缩包）", nil
	}
	limit := min(subtitle.MaxFontFileSize, remaining)
	if limit <= 0 {
		return nil, 0, "单次上传总大小超过上限（200MB）", nil
	}

	stagedDir := filepath.Join(tempRoot, fmt.Sprintf("upload_%04d", seq))
	if err := os.MkdirAll(stagedDir, 0755); err != nil {
		return nil, 0, "", fmt.Errorf("创建临时目录失败: %w", err)
	}
	stagedPath := filepath.Join(stagedDir, safeName)
	n, err := writeLimitedFile(stagedPath, item.Content, limit)
	if err != nil {
		return nil, 0, err.Error(), nil
	}
	if isFont {
		return []fontCandidate{{displayName: displayName, preferred: safeName, path: stagedPath}}, n, "", nil
	}
	extracted, err := extractFontsFromArchive(ctx, stagedPath, filepath.Join(tempRoot, fmt.Sprintf("extract_%04d", seq)), displayName)
	if err != nil {
		return nil, n, err.Error(), nil
	}
	if len(extracted) == 0 {
		return nil, n, "压缩包内未找到受支持的字体文件", nil
	}
	return extracted, n, "", nil
}

// ImportFontsFromPath 从服务器上的字体文件、目录或字体压缩包导入未收录字体到 <fontDir>/uploaded/ 并增量更新索引。
func (r *FontMetaSet) ImportFontsFromPath(ctx context.Context, sourcePath string) (subtitle.FontImportResult, error) {
	if strings.TrimSpace(r.fontDir) == "" {
		return subtitle.FontImportResult{}, errors.New("未配置字体库目录")
	}
	absSource, info, err := statImportSourcePath(sourcePath)
	if err != nil {
		return subtitle.FontImportResult{}, err
	}

	tempRoot, err := os.MkdirTemp("", "bb-font-import-*")
	if err != nil {
		return subtitle.FontImportResult{}, fmt.Errorf("创建临时目录失败: %w", err)
	}
	defer os.RemoveAll(tempRoot)

	candidates, preFailures, err := collectSourcePathCandidates(ctx, absSource, info.IsDir(), tempRoot)
	if err != nil {
		return subtitle.FontImportResult{}, err
	}
	if len(candidates) == 0 && len(preFailures) == 0 {
		return subtitle.FontImportResult{}, errs.NewBadRequest("指定路径中未找到受支持的字体文件或字体压缩包")
	}
	return r.importCandidates(ctx, candidates, uploadedFontsSubDir, false, preFailures)
}

func statImportSourcePath(sourcePath string) (string, fs.FileInfo, error) {
	cleanSource := strings.TrimSpace(sourcePath)
	if cleanSource == "" {
		return "", nil, errs.NewBadRequest("请提供字体文件、目录或压缩包路径")
	}
	absSource, err := filepath.Abs(cleanSource)
	if err != nil {
		return "", nil, fmt.Errorf("解析路径失败: %w", err)
	}
	info, err := os.Stat(absSource)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil, errs.NewBadRequest("指定路径不存在")
		}
		return "", nil, fmt.Errorf("读取路径信息失败: %w", err)
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return "", nil, errs.NewBadRequest("仅支持普通文件或目录路径")
	}
	return absSource, info, nil
}

func collectSourcePathCandidates(ctx context.Context, absSource string, isDir bool, tempRoot string) ([]fontCandidate, map[string]string, error) {
	var (
		candidates  []fontCandidate
		preFailures = make(map[string]string)
		archiveSeq  int
	)
	if !isDir {
		cands, reason := collectSingleFileCandidate(ctx, absSource, filepath.Base(absSource), false, tempRoot, &archiveSeq)
		if reason != "" {
			putFailureDetail(preFailures, filepath.Base(absSource), reason)
		}
		return cands, preFailures, nil
	}

	files, err := listRegularFilesSorted(absSource, preFailures)
	if err != nil {
		return nil, nil, fmt.Errorf("遍历目录失败: %w", err)
	}
	for _, path := range files {
		rel, relErr := filepath.Rel(absSource, path)
		if relErr != nil {
			rel = filepath.Base(path)
		}
		display := filepath.ToSlash(rel)
		cands, reason := collectSingleFileCandidate(ctx, path, display, true, tempRoot, &archiveSeq)
		if reason != "" {
			putFailureDetail(preFailures, display, reason)
		}
		candidates = append(candidates, cands...)
	}
	return candidates, preFailures, nil
}

func listRegularFilesSorted(root string, preFailures map[string]string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == root {
				return walkErr
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				rel = filepath.Base(path)
			}
			putFailureDetail(preFailures, filepath.ToSlash(rel), fmt.Sprintf("读取失败: %v", walkErr))
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func collectSingleFileCandidate(
	ctx context.Context,
	filePath, displayName string,
	fromDir bool,
	tempRoot string,
	archiveSeq *int,
) ([]fontCandidate, string) {
	baseName := filepath.Base(filePath)
	if isIgnoredArchiveMetaFile(baseName) {
		return nil, ""
	}
	if utils.IsFontFile(baseName) {
		return []fontCandidate{{displayName: displayName, preferred: baseName, path: filePath}}, ""
	}
	if isSupportedFontArchive(baseName) {
		*archiveSeq++
		extracted, err := extractFontsFromArchive(ctx, filePath, filepath.Join(tempRoot, fmt.Sprintf("extract_%04d", *archiveSeq)), displayName)
		if err != nil {
			return nil, err.Error()
		}
		if len(extracted) == 0 && !fromDir {
			return nil, "压缩包内未找到受支持的字体文件"
		}
		return extracted, ""
	}
	if !fromDir {
		return nil, "不支持的文件格式（仅支持字体文件或常见压缩包）"
	}
	return nil, ""
}

func (r *FontMetaSet) importCandidates(
	ctx context.Context,
	candidates []fontCandidate,
	subDir string,
	preferHardLink bool,
	preFailures map[string]string,
) (subtitle.FontImportResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	result := subtitle.FontImportResult{}
	if len(preFailures) > 0 {
		result.FailedDetails = make(map[string]string, len(preFailures))
		for k, v := range preFailures {
			result.FailedDetails[k] = v
		}
	}

	absFontDir, err := filepath.Abs(r.fontDir)
	if err != nil {
		return result, fmt.Errorf("解析字体库目录失败: %w", err)
	}
	targetDir := filepath.Join(absFontDir, subDir)

	var (
		upsertFonts []FontMeta
		removePaths []string
	)
	if len(candidates) > 0 {
		lib, err := freetype.NewLibrary()
		if err != nil {
			return result, fmt.Errorf("初始化FreeType库失败: %w", err)
		}
		defer lib.Done()

		pendingNames := make(map[string]bool)
		for _, cand := range candidates {
			metas, stalePaths, skipped, failReason := r.processFontCandidateLocked(ctx, lib, cand, targetDir, preferHardLink, pendingNames)
			if failReason != "" {
				if result.FailedDetails == nil {
					result.FailedDetails = make(map[string]string)
				}
				putFailureDetail(result.FailedDetails, cand.displayName, failReason)
				continue
			}
			if skipped {
				result.SkippedFiles++
				continue
			}
			removePaths = append(removePaths, stalePaths...)
			upsertFonts = append(upsertFonts, metas...)
			result.ImportedFiles++
		}
	}

	if len(upsertFonts) > 0 || len(removePaths) > 0 {
		addedFaces, err := r.repo.ApplyDelta(ctx, FontMetaDelta{
			RemovePaths: removePaths,
			UpsertFonts: upsertFonts,
		})
		if err != nil {
			return result, fmt.Errorf("写入字体索引失败: %w", err)
		}
		result.AddedFaces = addedFaces
	}

	stats, err := r.repo.Stats(ctx)
	if err != nil {
		return result, err
	}
	result.Total = stats.Total
	return result, nil
}

func (r *FontMetaSet) processFontCandidateLocked(
	ctx context.Context,
	lib *freetype.Library,
	cand fontCandidate,
	targetDir string,
	preferHardLink bool,
	pendingNames map[string]bool,
) (metas []FontMeta, stalePaths []string, skipped bool, failReason string) {
	info, statErr := os.Stat(cand.path)
	if statErr != nil {
		return nil, nil, false, fmt.Sprintf("读取字体文件失败: %v", statErr)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, false, "跳过非普通文件"
	}

	metas, parseErr := r.parseFontMetaWithLib(lib, cand.path, FileFingerprint{})
	if parseErr != nil {
		return nil, nil, false, fmt.Sprintf("解析字体失败: %v", parseErr)
	}
	if len(metas) == 0 {
		return nil, nil, false, "未提取到有效字体信息"
	}

	hasUnindexed, stalePaths, err := r.inspectUnindexedFacesLocked(ctx, metas, pendingNames)
	if err != nil {
		return nil, nil, false, fmt.Sprintf("检查字体索引失败: %v", err)
	}
	if !hasUnindexed {
		return nil, nil, true, ""
	}

	dstPath, err := placeFontFile(ctx, cand.path, targetDir, cand.preferred, preferHardLink)
	if err != nil {
		return nil, nil, false, fmt.Sprintf("保存字体文件失败: %v", err)
	}
	dstInfo, err := os.Stat(dstPath)
	if err != nil {
		return nil, nil, false, fmt.Sprintf("读取已保存字体信息失败: %v", err)
	}
	dstFP := fileFingerprintFromInfo(dstInfo)
	for i := range metas {
		metas[i].Location.Path = dstPath
		metas[i].File = dstFP
		pendingNames[FontNameKey(metas[i].FullName)] = true
	}
	return metas, stalePaths, false, ""
}

func (r *FontMetaSet) inspectUnindexedFacesLocked(
	ctx context.Context,
	metas []FontMeta,
	pendingNames map[string]bool,
) (hasUnindexed bool, stalePaths []string, err error) {
	seenStale := make(map[string]struct{})
	for _, m := range metas {
		if pendingNames[FontNameKey(m.FullName)] {
			continue
		}
		indexed, deadPaths, checkErr := r.checkFullNameStatusLocked(ctx, m.FullName)
		if checkErr != nil {
			return false, nil, checkErr
		}
		for _, p := range deadPaths {
			if _, dup := seenStale[p]; !dup {
				seenStale[p] = struct{}{}
				stalePaths = append(stalePaths, p)
			}
		}
		if !indexed {
			hasUnindexed = true
		}
	}
	return hasUnindexed, stalePaths, nil
}

func (r *FontMetaSet) checkFullNameStatusLocked(ctx context.Context, fullName string) (alive bool, deadPaths []string, err error) {
	key := FontNameKey(fullName)
	matches, err := r.repo.Find(ctx, FindFontMetaReq{FullName: fullName})
	if err != nil {
		return false, nil, err
	}
	for _, m := range matches {
		if FontNameKey(m.FullName) != key {
			continue
		}
		if m.Location.Path == "" {
			alive = true
			continue
		}
		if _, statErr := os.Stat(m.Location.Path); statErr == nil {
			alive = true
		} else if errors.Is(statErr, fs.ErrNotExist) {
			deadPaths = append(deadPaths, m.Location.Path)
		} else {
			return false, nil, fmt.Errorf("检查已索引字体路径 %s 失败: %w", m.Location.Path, statErr)
		}
	}
	return alive, deadPaths, nil
}

func placeFontFile(ctx context.Context, srcPath, targetDir, preferredName string, preferHardLink bool) (string, error) {
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return "", fmt.Errorf("创建目标字体目录失败: %w", err)
	}
	safeName := sanitizeFontFileName(preferredName)
	if safeName == "" {
		safeName = sanitizeFontFileName(filepath.Base(srcPath))
	}
	if safeName == "" {
		return "", errors.New("无效的字体文件名")
	}

	// 硬链接前解析符号链接，确保链接到真实普通文件而非链接本体。
	actualSrc := srcPath
	if resolved, err := filepath.EvalSymlinks(srcPath); err == nil {
		actualSrc = resolved
	}
	srcInfo, err := os.Stat(actualSrc)
	if err != nil {
		return "", err
	}

	ext := filepath.Ext(safeName)
	stem := strings.TrimSuffix(safeName, ext)
	var srcHash string
	ensureHash := func() (string, error) {
		if srcHash != "" {
			return srcHash, nil
		}
		h, hashErr := fileSHA256(actualSrc)
		if hashErr != nil {
			return "", fmt.Errorf("计算字体哈希失败: %w", hashErr)
		}
		srcHash = h
		return srcHash, nil
	}

	candidates := []func() (string, error){
		func() (string, error) { return filepath.Join(targetDir, safeName), nil },
		func() (string, error) {
			h, err := ensureHash()
			return filepath.Join(targetDir, fmt.Sprintf("%s_%s%s", stem, h[:8], ext)), err
		},
		func() (string, error) {
			h, err := ensureHash()
			return filepath.Join(targetDir, fmt.Sprintf("%s_%s%s", stem, h[:16], ext)), err
		},
		func() (string, error) {
			h, err := ensureHash()
			return filepath.Join(targetDir, fmt.Sprintf("%s_%s%s", stem, h, ext)), err
		},
	}

	tryPlace := func(dstPath string) (placed bool, err error) {
		dstInfo, statErr := os.Lstat(dstPath)
		if statErr == nil {
			if isSameOrIdenticalFontFile(actualSrc, srcInfo, dstPath, dstInfo) {
				return true, nil
			}
			return false, nil
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return false, statErr
		}

		err = linkOrCopyNoOverwrite(ctx, actualSrc, dstPath, preferHardLink)
		if err == nil {
			return true, nil
		}
		if errors.Is(err, os.ErrExist) {
			if afterInfo, afterErr := os.Lstat(dstPath); afterErr == nil && isSameOrIdenticalFontFile(actualSrc, srcInfo, dstPath, afterInfo) {
				return true, nil
			}
			return false, nil
		}
		return false, err
	}

	for _, nextDst := range candidates {
		dstPath, err := nextDst()
		if err != nil {
			return "", err
		}
		placed, err := tryPlace(dstPath)
		if err != nil {
			return "", err
		}
		if placed {
			return dstPath, nil
		}
	}

	h, err := ensureHash()
	if err != nil {
		return "", err
	}
	for seq := 2; seq <= 100; seq++ {
		dstPath := filepath.Join(targetDir, fmt.Sprintf("%s_%s_%d%s", stem, h[:8], seq, ext))
		placed, err := tryPlace(dstPath)
		if err != nil {
			return "", err
		}
		if placed {
			return dstPath, nil
		}
	}
	return "", fmt.Errorf("无法为字体 %s 分配不冲突的目标文件名", safeName)
}

func isSameOrIdenticalFontFile(srcPath string, srcInfo fs.FileInfo, dstPath string, dstInfo fs.FileInfo) bool {
	if dstInfo.IsDir() || dstInfo.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if os.SameFile(srcInfo, dstInfo) {
		return true
	}
	if !dstInfo.Mode().IsRegular() || dstInfo.Size() != srcInfo.Size() {
		return false
	}
	h1, err1 := fileSHA256(srcPath)
	h2, err2 := fileSHA256(dstPath)
	return err1 == nil && err2 == nil && h1 == h2
}

func linkOrCopyNoOverwrite(ctx context.Context, srcPath, dstPath string, preferHardLink bool) error {
	if preferHardLink {
		err := os.Link(srcPath, dstPath)
		if err == nil || errors.Is(err, os.ErrExist) {
			return err
		}
		if errors.Is(err, syscall.EXDEV) {
			log.Infof(ctx, "字体库与种子目录跨文件系统，降级为复制字体 %s 到 %s", filepath.Base(srcPath), dstPath)
		} else {
			log.Warnf(ctx, "硬链接字体 %s 到 %s 失败（%v），降级为复制", srcPath, dstPath, err)
		}
	}
	return copyFileNoOverwrite(srcPath, dstPath)
}

func copyFileNoOverwrite(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dir := filepath.Dir(dstPath)
	tmp, err := os.CreateTemp(dir, ".bbfont-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()

	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// 使用 os.Link 提交临时文件到目标路径，防止静默覆盖并发创建的异内容文件。
	if err := os.Link(tmpPath, dstPath); err != nil {
		return err
	}
	return nil
}

func writeLimitedFile(dstPath string, content io.Reader, maxBytes int64) (int64, error) {
	f, err := os.Create(dstPath)
	if err != nil {
		return 0, fmt.Errorf("创建临时文件失败: %w", err)
	}
	written, err := io.Copy(f, io.LimitReader(content, maxBytes+1))
	closeErr := f.Close()
	if err != nil {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("读取上传文件失败: %w", err)
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("关闭临时文件失败: %w", closeErr)
	}
	if written == 0 {
		_ = os.Remove(dstPath)
		return 0, errors.New("文件内容为空")
	}
	if written > maxBytes {
		_ = os.Remove(dstPath)
		return 0, errors.New("文件超过大小上限")
	}
	return written, nil
}

func extractFontsFromArchive(ctx context.Context, archivePath, extractDir, archiveDisplayName string) ([]fontCandidate, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return nil, fmt.Errorf("打开压缩包失败: %w", err)
	}
	defer file.Close()

	format, stream, err := archives.Identify(ctx, archivePath, file)
	if err != nil {
		return nil, fmt.Errorf("识别压缩包格式失败: %w", err)
	}
	extractor, ok := format.(archives.Extractor)
	if !ok {
		return nil, errors.New("不支持的压缩包格式")
	}

	var (
		candidates     []fontCandidate
		extractedBytes int64
		seq            int
	)
	err = extractor.Extract(ctx, stream, func(ctx context.Context, f archives.FileInfo) error {
		if f.IsDir() {
			return nil
		}
		if isIgnoredArchiveEntry(f.NameInArchive) {
			return nil
		}
		baseName := sanitizeFontFileName(filepath.Base(f.NameInArchive))
		if baseName == "" || !utils.IsFontFile(baseName) {
			return nil
		}
		remaining := maxArchiveExtractBytes - extractedBytes
		if remaining <= 0 {
			return errors.New("压缩包解压总大小超过上限（512MB）")
		}
		seq++
		subDir := filepath.Join(extractDir, fmt.Sprintf("%04d", seq))
		if err := os.MkdirAll(subDir, 0755); err != nil {
			return err
		}
		dstPath := filepath.Join(subDir, baseName)
		srcFile, err := f.Open()
		if err != nil {
			return err
		}
		defer srcFile.Close()

		n, err := writeLimitedFile(dstPath, srcFile, min(subtitle.MaxFontFileSize, remaining))
		if err != nil {
			return fmt.Errorf("解压 %s 失败: %w", baseName, err)
		}
		extractedBytes += n
		displayRel := sanitizeArchiveDisplayPath(f.NameInArchive, baseName)
		candidates = append(candidates, fontCandidate{
			displayName: archiveDisplayName + "/" + displayRel,
			preferred:   baseName,
			path:        dstPath,
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("解压压缩包失败: %w", err)
	}
	return candidates, nil
}

func sanitizeArchiveDisplayPath(nameInArchive, fallbackBase string) string {
	normalized := strings.ReplaceAll(nameInArchive, `\`, "/")
	var parts []string
	for _, seg := range strings.Split(normalized, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		return fallbackBase
	}
	return strings.Join(parts, "/")
}

func putFailureDetail(dst map[string]string, name, reason string) {
	if _, exists := dst[name]; !exists {
		dst[name] = reason
		return
	}
	for seq := 2; ; seq++ {
		key := fmt.Sprintf("%s (%d)", name, seq)
		if _, exists := dst[key]; !exists {
			dst[key] = reason
			return
		}
	}
}

func isSupportedFontArchive(fileName string) bool {
	lower := strings.ToLower(filepath.Base(fileName))
	for _, compound := range []string{".tar.gz", ".tar.bz2", ".tar.xz"} {
		if strings.HasSuffix(lower, compound) {
			return true
		}
	}
	switch strings.ToLower(filepath.Ext(lower)) {
	case ".zip", ".rar", ".7z", ".tar", ".tgz", ".gz", ".bz2", ".xz":
		return true
	default:
		return false
	}
}

func isIgnoredArchiveEntry(nameInArchive string) bool {
	normalized := filepath.ToSlash(nameInArchive)
	for _, seg := range strings.Split(normalized, "/") {
		if seg == "__MACOSX" {
			return true
		}
	}
	return isIgnoredArchiveMetaFile(filepath.Base(normalized))
}

func isIgnoredArchiveMetaFile(baseName string) bool {
	return strings.HasPrefix(baseName, "._")
}

func sanitizeFontFileName(raw string) string {
	name := strings.TrimSpace(raw)
	if name == "" || strings.ContainsRune(name, '\x00') {
		return ""
	}
	// 同时兼容 Windows 路径分隔符
	name = strings.ReplaceAll(name, `\`, "/")
	name = filepath.Base(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return ""
	}
	return name
}

func isPathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
