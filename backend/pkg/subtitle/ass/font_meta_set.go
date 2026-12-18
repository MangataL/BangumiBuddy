package ass

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/MangataL/BangumiBuddy/internal/types"
	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/freetype"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
	"github.com/samber/lo"
)

var (
	ErrFontNotFound = subtitle.ErrFontNotFound
)

type FontMetaSet struct {
	mu      sync.Mutex
	syncing atomic.Bool
	fontDir string
	repo    FontMetaRepository
}

type FontMetaRepository interface {
	Replace(ctx context.Context, fontMetas []FontMeta) error
	ApplyDelta(ctx context.Context, delta FontMetaDelta) (int, error)
	ListIndexedFiles(ctx context.Context) (map[string]IndexedFileRecord, error)
	Find(ctx context.Context, req FindFontMetaReq) ([]FontMeta, error)
	Stats(ctx context.Context) (subtitle.FontMetaSetStats, error)
}

type FindFontMetaReq struct {
	FullName              string
	PostScriptName        string
	FamilyName            string
	ChineseFullName       string
	ChinesePostScriptName string
	ChineseFamilyName     string
	Type                  FontType
	types.Page
}

func NewFontMetaSet(fontDir string, repo FontMetaRepository) *FontMetaSet {
	return &FontMetaSet{fontDir: fontDir, repo: repo}
}

func (r *FontMetaSet) GetFontMetaSetStats(ctx context.Context) (subtitle.FontMetaSetStats, error) {
	stats, err := r.repo.Stats(ctx)
	if err == nil && stats.Total > 0 && !r.syncing.Load() {
		stats.InitDone = true
	}
	return stats, err
}

func (r *FontMetaSet) ListFonts(ctx context.Context, req subtitle.ListFontsReq) ([]subtitle.Font, error) {
	fontMetas, err := r.repo.Find(ctx, FindFontMetaReq{
		Page: types.Page{
			Num:  req.Page,
			Size: req.PageSize,
		},
	})
	if err != nil {
		return nil, err
	}
	return lo.Map(fontMetas, func(fontMeta FontMeta, _ int) subtitle.Font {
		return subtitle.Font{
			FamilyName:            fontMeta.FamilyName,
			FullName:              fontMeta.FullName,
			PostScriptName:        fontMeta.PostScriptName,
			ChineseFamilyName:     fontMeta.ChineseFamilyName,
			ChineseFullName:       fontMeta.ChineseFullName,
			ChinesePostScriptName: fontMeta.ChinesePostScriptName,
			BoldWeight:            fontMeta.BoldWeight,
			Italic:                fontMeta.Italic,
			FontFileName:          strings.TrimPrefix(fontMeta.Location.Path, r.fontDir),
		}
	}), nil
}

func (r *FontMetaSet) Init(ctx context.Context, useSystemFontsDir bool) error {
	_, err := r.Sync(ctx, useSystemFontsDir, false)
	return err
}

// Sync 同步字体库索引。默认基于 (dev, ino, size, modTime) 联合指纹做增量同步，
// 检测到旧库需要重建、空库或 force=true 时执行全量重建。
func (r *FontMetaSet) Sync(ctx context.Context, useSystemFontsDir, force bool) (subtitle.FontSyncResult, error) {
	if !r.syncing.CompareAndSwap(false, true) {
		return subtitle.FontSyncResult{}, errors.New("字体库正在初始化中，请稍后再试")
	}
	defer r.syncing.Store(false)

	r.mu.Lock()
	defer r.mu.Unlock()

	stats, err := r.repo.Stats(ctx)
	if err != nil {
		return subtitle.FontSyncResult{}, fmt.Errorf("查询字体库状态失败: %w", err)
	}

	diskFiles, err := r.scanFontFiles(ctx, useSystemFontsDir)
	if err != nil {
		return subtitle.FontSyncResult{}, err
	}
	if len(diskFiles) == 0 {
		return r.handleEmptyDiskLocked(ctx, stats.Total)
	}

	sortedPaths := make([]string, 0, len(diskFiles))
	for p := range diskFiles {
		sortedPaths = append(sortedPaths, p)
	}
	sort.Strings(sortedPaths)

	if force || stats.NeedsRebuild || stats.Total == 0 {
		return r.fullRebuildLocked(ctx, sortedPaths, diskFiles)
	}
	return r.incrementalSyncLocked(ctx, sortedPaths, diskFiles)
}

func (r *FontMetaSet) handleEmptyDiskLocked(ctx context.Context, existingTotal int64) (subtitle.FontSyncResult, error) {
	if existingTotal == 0 {
		return subtitle.FontSyncResult{}, errors.New("未找到字体文件")
	}
	indexed, err := r.repo.ListIndexedFiles(ctx)
	if err != nil {
		return subtitle.FontSyncResult{}, err
	}
	if err := r.repo.Replace(ctx, nil); err != nil {
		return subtitle.FontSyncResult{}, fmt.Errorf("清理字体元数据失败: %w", err)
	}
	return subtitle.FontSyncResult{Removed: len(indexed), Total: 0}, nil
}

func (r *FontMetaSet) fullRebuildLocked(ctx context.Context, sortedPaths []string, diskFiles map[string]FileFingerprint) (subtitle.FontSyncResult, error) {
	lib, err := freetype.NewLibrary()
	if err != nil {
		return subtitle.FontSyncResult{}, fmt.Errorf("初始化FreeType库失败: %w", err)
	}
	defer lib.Done()

	var (
		allFontMetas []FontMeta
		failed       int
	)
	for _, fontPath := range sortedPaths {
		fontMetas, err := r.parseFontMetaWithLib(lib, fontPath, diskFiles[fontPath])
		if err != nil {
			log.Warnf(ctx, "解析字体元数据失败 %s: %s", fontPath, err)
			failed++
			continue
		}
		allFontMetas = append(allFontMetas, fontMetas...)
	}
	if len(allFontMetas) == 0 {
		return subtitle.FontSyncResult{}, errors.New("未找到可解析的字体")
	}
	if err := r.repo.Replace(ctx, allFontMetas); err != nil {
		return subtitle.FontSyncResult{}, fmt.Errorf("保存字体元数据失败: %w", err)
	}
	newStats, err := r.repo.Stats(ctx)
	if err != nil {
		return subtitle.FontSyncResult{}, err
	}
	return subtitle.FontSyncResult{
		Added:  len(sortedPaths) - failed,
		Failed: failed,
		Total:  newStats.Total,
	}, nil
}

type indexedDiff struct {
	unchanged     int
	renamed       int
	renamePaths   map[string]string
	removePaths   []string
	newPaths      []string
	modifiedPaths []string
	reElectPaths  []string
}

func diffIndexedFiles(sortedPaths []string, diskFiles map[string]FileFingerprint, indexed map[string]IndexedFileRecord) indexedDiff {
	diff := indexedDiff{renamePaths: make(map[string]string)}
	var missingPaths, candidateNewPaths, unchangedPaths []string

	for oldPath := range indexed {
		if _, exists := diskFiles[oldPath]; !exists {
			missingPaths = append(missingPaths, oldPath)
		}
	}
	sort.Strings(missingPaths)

	for _, p := range sortedPaths {
		oldRec, existed := indexed[p]
		if !existed {
			candidateNewPaths = append(candidateNewPaths, p)
		} else if oldRec.Fingerprint.Equal(diskFiles[p]) {
			diff.unchanged++
			unchangedPaths = append(unchangedPaths, p)
		} else {
			diff.modifiedPaths = append(diff.modifiedPaths, p)
		}
	}

	diff.newPaths, diff.removePaths = matchRenamedFiles(candidateNewPaths, missingPaths, diskFiles, indexed, diff.renamePaths)
	diff.renamed = len(diff.renamePaths)
	diff.reElectPaths = collectReElectPaths(diff.removePaths, diff.modifiedPaths, unchangedPaths, diff.renamePaths, indexed)
	return diff
}

func matchRenamedFiles(
	newPaths, missingPaths []string,
	diskFiles map[string]FileFingerprint,
	indexed map[string]IndexedFileRecord,
	renamePaths map[string]string,
) (trulyNew, removePaths []string) {
	missingByFP := make(map[FileFingerprint][]string)
	missingSet := make(map[string]struct{}, len(missingPaths))
	for _, oldPath := range missingPaths {
		missingSet[oldPath] = struct{}{}
		if fp := indexed[oldPath].Fingerprint; fp.HasInode() {
			missingByFP[fp] = append(missingByFP[fp], oldPath)
		}
	}

	for _, newPath := range newPaths {
		fp := diskFiles[newPath]
		if fp.HasInode() && len(missingByFP[fp]) > 0 {
			oldPath := missingByFP[fp][0]
			missingByFP[fp] = missingByFP[fp][1:]
			delete(missingSet, oldPath)
			renamePaths[oldPath] = newPath
			continue
		}
		trulyNew = append(trulyNew, newPath)
	}

	for oldPath := range missingSet {
		removePaths = append(removePaths, oldPath)
	}
	sort.Strings(removePaths)
	return trulyNew, removePaths
}

// collectReElectPaths 找出与已删除/已修改文件共享 FullName 的幸存候选文件（含重复文件与 TTC），
// 在同一事务内按字典序重选，防止删除某来源后集合字体或同名备用字体永久缺失。
func collectReElectPaths(
	removePaths, modifiedPaths, unchangedPaths []string,
	renamePaths map[string]string,
	indexed map[string]IndexedFileRecord,
) []string {
	if len(removePaths) == 0 && len(modifiedPaths) == 0 {
		return nil
	}
	affected := make(map[string]struct{})
	for _, p := range removePaths {
		for _, name := range indexed[p].FullNames {
			affected[FontNameKey(name)] = struct{}{}
		}
	}
	for _, p := range modifiedPaths {
		for _, name := range indexed[p].FullNames {
			affected[FontNameKey(name)] = struct{}{}
		}
	}
	if len(affected) == 0 {
		return nil
	}

	hasOverlap := func(names []string) bool {
		for _, name := range names {
			if _, hit := affected[FontNameKey(name)]; hit {
				return true
			}
		}
		return false
	}

	var reElect []string
	for _, p := range unchangedPaths {
		if hasOverlap(indexed[p].FullNames) {
			reElect = append(reElect, p)
		}
	}
	for oldPath, newPath := range renamePaths {
		if hasOverlap(indexed[oldPath].FullNames) {
			reElect = append(reElect, newPath)
		}
	}
	sort.Strings(reElect)
	return reElect
}

func (r *FontMetaSet) parseChangedFontPaths(
	ctx context.Context,
	newPaths, modifiedPaths, reElectPaths []string,
	diskFiles map[string]FileFingerprint,
) (upsertFonts []FontMeta, failedModified []string, added, updated, failed int, err error) {
	if len(newPaths) == 0 && len(modifiedPaths) == 0 && len(reElectPaths) == 0 {
		return nil, nil, 0, 0, 0, nil
	}
	lib, err := freetype.NewLibrary()
	if err != nil {
		return nil, nil, 0, 0, 0, fmt.Errorf("初始化FreeType库失败: %w", err)
	}
	defer lib.Done()

	type pathRole int
	const (
		roleNew pathRole = iota
		roleModified
		roleReElect
	)
	roleByPath := make(map[string]pathRole, len(newPaths)+len(modifiedPaths)+len(reElectPaths))
	allPaths := make([]string, 0, len(newPaths)+len(modifiedPaths)+len(reElectPaths))
	addWithRole := func(paths []string, role pathRole) {
		for _, p := range paths {
			if _, exists := roleByPath[p]; !exists {
				allPaths = append(allPaths, p)
			}
			roleByPath[p] = role
		}
	}
	addWithRole(reElectPaths, roleReElect)
	addWithRole(modifiedPaths, roleModified)
	addWithRole(newPaths, roleNew)
	// 按路径字典序统一解析和提交，确保冲突决胜顺序与全量重建完全一致。
	sort.Strings(allPaths)

	for _, fontPath := range allPaths {
		role := roleByPath[fontPath]
		metas, parseErr := r.parseFontMetaWithLib(lib, fontPath, diskFiles[fontPath])
		if parseErr != nil {
			log.Warnf(ctx, "解析字体元数据失败 %s: %s", fontPath, parseErr)
			if role == roleModified {
				failedModified = append(failedModified, fontPath)
			}
			if role != roleReElect {
				failed++
			}
			continue
		}
		upsertFonts = append(upsertFonts, metas...)
		switch role {
		case roleNew:
			added++
		case roleModified:
			updated++
		}
	}
	return upsertFonts, failedModified, added, updated, failed, nil
}

func (r *FontMetaSet) incrementalSyncLocked(ctx context.Context, sortedPaths []string, diskFiles map[string]FileFingerprint) (subtitle.FontSyncResult, error) {
	indexed, err := r.repo.ListIndexedFiles(ctx)
	if err != nil {
		return subtitle.FontSyncResult{}, err
	}

	diff := diffIndexedFiles(sortedPaths, diskFiles, indexed)
	upsertFonts, failedModified, added, updated, failed, err := r.parseChangedFontPaths(
		ctx, diff.newPaths, diff.modifiedPaths, diff.reElectPaths, diskFiles,
	)
	if err != nil {
		return subtitle.FontSyncResult{}, err
	}
	removePaths := append(append([]string(nil), diff.removePaths...), failedModified...)

	if len(removePaths) > 0 || len(diff.renamePaths) > 0 || len(upsertFonts) > 0 {
		if _, err := r.repo.ApplyDelta(ctx, FontMetaDelta{
			RemovePaths: removePaths,
			RenamePaths: diff.renamePaths,
			UpsertFonts: upsertFonts,
		}); err != nil {
			return subtitle.FontSyncResult{}, fmt.Errorf("增量保存字体元数据失败: %w", err)
		}
	}

	newStats, err := r.repo.Stats(ctx)
	if err != nil {
		return subtitle.FontSyncResult{}, err
	}
	return subtitle.FontSyncResult{
		Added:     added,
		Updated:   diff.renamed + updated,
		Removed:   len(diff.removePaths),
		Unchanged: diff.unchanged,
		Failed:    failed,
		Total:     newStats.Total,
	}, nil
}

type scanDirSpec struct {
	path     string
	optional bool
}

func (r *FontMetaSet) scanFontFiles(ctx context.Context, useSystemFontsDir bool) (map[string]FileFingerprint, error) {
	var dirs []scanDirSpec
	if r.fontDir != "" {
		dirs = append(dirs, scanDirSpec{path: r.fontDir, optional: false})
	}
	if useSystemFontsDir {
		for _, sysDir := range getDefaultFontPaths() {
			dirs = append(dirs, scanDirSpec{path: sysDir, optional: true})
		}
	}

	files := make(map[string]FileFingerprint)
	for _, spec := range dirs {
		rootInfo, statErr := os.Stat(spec.path)
		if statErr != nil {
			if spec.optional && errors.Is(statErr, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("读取字体目录 %s 失败: %w", spec.path, statErr)
		}
		if !rootInfo.IsDir() {
			return nil, fmt.Errorf("字体目录路径不是目录: %s", spec.path)
		}
		if err := walkRegularFontFiles(ctx, spec.path, files); err != nil {
			return nil, err
		}
	}
	return files, nil
}

func walkRegularFontFiles(ctx context.Context, root string, files map[string]FileFingerprint) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path != root && errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("遍历字体目录 %s 失败: %w", path, walkErr)
		}
		if d.IsDir() || !utils.IsFontFile(d.Name()) {
			return nil
		}
		absPath, err := filepath.Abs(path)
		if err != nil {
			return fmt.Errorf("解析字体路径 %s 失败: %w", path, err)
		}
		// 通过 os.Stat 跟随符号链接读取最终目标信息，确保指纹与 FreeType 实际解析对象一致且排除特殊文件。
		info, err := os.Stat(absPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			return fmt.Errorf("读取字体文件信息 %s 失败: %w", absPath, err)
		}
		if !info.Mode().IsRegular() {
			log.Warnf(ctx, "跳过非普通字体文件: %s", absPath)
			return nil
		}
		files[absPath] = fileFingerprintFromInfo(info)
		return nil
	})
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func (r *FontMetaSet) parseFontMeta(fontPath string) ([]FontMeta, error) {
	lib, err := freetype.NewLibrary()
	if err != nil {
		return nil, fmt.Errorf("初始化FreeType库失败: %w", err)
	}
	defer lib.Done()

	var fp FileFingerprint
	if info, err := os.Stat(fontPath); err == nil {
		fp = fileFingerprintFromInfo(info)
	}
	return r.parseFontMetaWithLib(lib, fontPath, fp)
}

func (r *FontMetaSet) parseFontMetaWithLib(lib *freetype.Library, fontPath string, fp FileFingerprint) ([]FontMeta, error) {
	// 获取字体类型
	fontType := getFontType(fontPath)

	// 先尝试加载索引0的字体，检查是否是字体集合
	face0, err := lib.NewFaceFromFile(fontPath, 0)
	if err != nil {
		return nil, fmt.Errorf("加载字体失败: %w", err)
	}

	numFaces := face0.NumFaces()
	if numFaces <= 1 {
		meta, err := r.extractFontMeta(face0, fontPath, 0, fontType, fp)
		face0.Done()
		if err != nil {
			return nil, err
		}
		return []FontMeta{meta}, nil
	}
	face0.Done()

	// 字体集合：遍历所有字体
	fontMetas := make([]FontMeta, 0, numFaces)
	for i := 0; i < numFaces; i++ {
		face, err := lib.NewFaceFromFile(fontPath, i)
		if err != nil {
			log.Warnf(context.Background(), "加载字体集合 %s 第 %d 个字体失败: %s", fontPath, i, err)
			continue
		}

		meta, err := r.extractFontMeta(face, fontPath, i, fontType, fp)
		face.Done()
		if err != nil {
			log.Warnf(context.Background(), "提取字体集合 %s 第 %d 个字体元数据失败: %s", fontPath, i, err)
			continue
		}
		fontMetas = append(fontMetas, meta)
	}
	return fontMetas, nil
}

// getFontType 根据文件扩展名获取字体类型
func getFontType(fontPath string) FontType {
	ext := strings.ToLower(filepath.Ext(fontPath))
	if ext == ".otf" || ext == ".otc" {
		return FontTypeOTF
	}
	return FontTypeTTF
}

// extractFontMeta 从 FreeType Face 提取字体元数据
func (r *FontMetaSet) extractFontMeta(face *freetype.Face, fontPath string, index int, fontType FontType, fp FileFingerprint) (FontMeta, error) {
	var meta FontMeta

	// 设置位置和文件指纹信息
	meta.Location = FontLocation{
		Path:  fontPath,
		Index: index,
	}
	meta.File = fp
	meta.Type = fontType

	// 提取字体名称（包括英文和中文）
	names := freetype.ExtractFontNames(face)
	names.FullName = cmp.Or(names.FullName, names.PostScriptName, names.FamilyName)
	if names.FullName == "" {
		return FontMeta{}, errors.New("字体缺少完整名称")
	}
	meta.Aliases = names.Aliases
	meta.FamilyName = names.FamilyName
	meta.FullName = names.FullName
	meta.PostScriptName = names.PostScriptName
	meta.ChineseFamilyName = names.ChineseFamilyName
	meta.ChineseFullName = names.ChineseFullName
	meta.ChinesePostScriptName = names.ChinesePostScriptName

	// 提取字重和倾斜度
	weight, italic, err := face.GetOS2Table()
	if err != nil {
		// 如果无法获取OS/2表，使用默认值
		log.Warnf(context.Background(), "无法获取字体 %s 的OS/2表: %s，使用默认值", fontPath, err)
		styleFlags := face.StyleFlags()
		meta.BoldWeight = WeightNormal
		if styleFlags&freetype.StyleFlagBold != 0 {
			meta.BoldWeight = WeightBold
		}
		meta.Italic = styleFlags&freetype.StyleFlagItalic != 0
	} else {
		meta.BoldWeight = weight
		meta.Italic = italic
	}

	return meta, nil
}

func (r *FontMetaSet) FindFontMeta(ctx context.Context, req FindFontReq) (FontMeta, error) {
	// 先查找TTF字体
	fontMetaTTF, deviationValueTTF, err := r.findFontMeta(ctx, req.Font, FontTypeTTF, req.UseSimilarFont)
	if !req.UseOTF || (err == nil && deviationValueTTF == exactFullNameMatch) {
		return fontMetaTTF, err
	}
	if err != nil {
		// ttf匹配不到时，如果可以尝试otf，则尝试otf，否则返回错误
		if errors.Is(err, ErrFontNotFound) {
			fontMeta, _, err := r.findFontMeta(ctx, req.Font, FontTypeOTF, req.UseSimilarFont)
			return fontMeta, err
		}
		return FontMeta{}, err
	}

	// 查找OTF字体
	fontMetaOTF, deviationValueOTF, err := r.findFontMeta(ctx, req.Font, FontTypeOTF, req.UseSimilarFont)
	if err != nil {
		// otf查找不到时返回最相似的TTF字体
		if errors.Is(err, ErrFontNotFound) {
			return fontMetaTTF, nil
		}
		return FontMeta{}, err
	}

	// 两者都查找成功，选择一个偏离值最小的字体
	if deviationValueTTF <= deviationValueOTF {
		return fontMetaTTF, nil
	}
	return fontMetaOTF, nil
}

// 偏差越小越优先。字体自身的完整名和 PostScript 名都优先于别名。
const (
	exactFullNameMatch   = -2
	exactPostScriptMatch = -1
)

func (r *FontMetaSet) findFontMeta(ctx context.Context, font Font, fontType FontType, useSimilarFont bool) (FontMeta, int, error) {
	key := FontNameKey(font.FontName)
	fullNames, err := r.repo.Find(ctx, FindFontMetaReq{
		FullName: font.FontName,
		Type:     fontType,
	})
	if err != nil {
		return FontMeta{}, 0, err
	}
	for _, candidate := range fullNames {
		if FontNameKey(candidate.FullName) == key {
			return candidate, exactFullNameMatch, nil
		}
	}

	postScriptNames, err := r.repo.Find(ctx, FindFontMetaReq{
		PostScriptName: font.FontName,
		Type:           fontType,
	})
	if err != nil {
		return FontMeta{}, 0, err
	}

	for _, candidate := range postScriptNames {
		if FontNameKey(candidate.PostScriptName) == key {
			return candidate, exactPostScriptMatch, nil
		}
	}
	if len(fullNames) > 0 {
		return fullNames[0], 0, nil
	}
	if len(postScriptNames) > 0 {
		return postScriptNames[0], 0, nil
	}

	if !useSimilarFont {
		return FontMeta{}, 0, ErrFontNotFound
	}

	// 查找同Family字体，寻找最相似的字体
	fontMetas, err := r.repo.Find(ctx, FindFontMetaReq{
		FamilyName: font.FontName,
		Type:       fontType,
	})
	if err != nil {
		return FontMeta{}, 0, err
	}
	var bestMatchFont FontMeta
	deviationValue := math.MaxInt
	for _, fontMeta := range fontMetas {
		if fontMeta.Italic != font.Italic {
			continue
		}
		if fontMeta.BoldWeight == font.BoldWeight {
			return fontMeta, 0, nil
		}
		deviation := int(math.Abs(float64(fontMeta.BoldWeight - font.BoldWeight)))
		if deviation < deviationValue {
			deviationValue = deviation
			bestMatchFont = fontMeta
		}
	}
	if deviationValue == math.MaxInt {
		return FontMeta{}, 0, ErrFontNotFound
	}

	return bestMatchFont, deviationValue, nil
}

func (r *FontMetaSet) UsingTempFontDir(ctx context.Context, fontDir string) (*FontMetaSet, error) {
	memRepo := NewMemoryRepository()
	tempSet := &FontMetaSet{
		fontDir: fontDir,
		repo:    memRepo,
	}
	if _, err := tempSet.Sync(ctx, false, true); err != nil {
		return nil, err
	}
	return &FontMetaSet{
		fontDir: fontDir,
		repo:    NewTempFontMetaRepository(memRepo, r.repo),
	}, nil
}

// UsingTempFontFiles 仅基于明确提供的字体文件列表构建临时叠加字体库。
func (r *FontMetaSet) UsingTempFontFiles(ctx context.Context, filePaths []string) (*FontMetaSet, error) {
	if len(filePaths) == 0 {
		return nil, errors.New("未找到字体文件")
	}
	lib, err := freetype.NewLibrary()
	if err != nil {
		return nil, fmt.Errorf("初始化FreeType库失败: %w", err)
	}
	defer lib.Done()

	sorted := append([]string(nil), filePaths...)
	sort.Strings(sorted)

	var allMetas []FontMeta
	for _, p := range sorted {
		absPath, absErr := filepath.Abs(p)
		if absErr != nil {
			continue
		}
		info, statErr := os.Stat(absPath)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		metas, parseErr := r.parseFontMetaWithLib(lib, absPath, fileFingerprintFromInfo(info))
		if parseErr != nil {
			log.Warnf(ctx, "解析临时字体元数据失败 %s: %s", absPath, parseErr)
			continue
		}
		allMetas = append(allMetas, metas...)
	}
	if len(allMetas) == 0 {
		return nil, errors.New("未找到可解析的字体")
	}
	memRepo := NewMemoryRepository()
	if err := memRepo.Replace(ctx, allMetas); err != nil {
		return nil, err
	}
	return &FontMetaSet{
		repo: NewTempFontMetaRepository(memRepo, r.repo),
	}, nil
}

// ParseFontMetaTest 测试用方法，直接解析字体元数据（不使用repository）
func (r *FontMetaSet) ParseFontMetaTest(fontPath string) ([]FontMeta, error) {
	return r.parseFontMeta(fontPath)
}
