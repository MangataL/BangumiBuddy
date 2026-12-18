package ass

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/freetype"
)

func NewSubsetter(fontMetaSet *FontMetaSet, config FontSubsetterConfig) *Subsetter {
	return &Subsetter{
		parser:       NewParser(),
		fontMetaSet:  fontMetaSet,
		config:       config,
		fontEmbedder: NewFontEmbedder(),
	}
}

type FontSubsetterConfig struct {
	UseOTF            bool `mapstructure:"use_otf" json:"useOTF"`
	UseSimilarFont    bool `mapstructure:"use_similar_font" json:"useSimilarFont"`
	UseSystemFontsDir bool `mapstructure:"use_system_fonts_dir" json:"useSystemFontsDir"`
	CoverExistSubFont bool `mapstructure:"cover_exist_sub_font" json:"coverExistSubFont"`
	GenerateNewFile   bool `mapstructure:"generate_new_file" json:"generateNewFile"`
	CheckGlyphs       bool `mapstructure:"check_glyphs" json:"checkGlyphs"`
}

type Subsetter struct {
	parser       *Parser
	fontMetaSet  *FontMetaSet
	config       FontSubsetterConfig
	fontEmbedder *FontEmbedder
}

func (s *Subsetter) InitFontMetaSet(ctx context.Context) error {
	return s.fontMetaSet.Init(ctx, s.config.UseSystemFontsDir)
}

func (s *Subsetter) SyncFontMetaSet(ctx context.Context, force bool) (subtitle.FontSyncResult, error) {
	return s.fontMetaSet.Sync(ctx, s.config.UseSystemFontsDir, force)
}

func (s *Subsetter) CollectFontsFromDir(ctx context.Context, fontDir string) (subtitle.FontImportResult, error) {
	return s.fontMetaSet.CollectFontsFromDir(ctx, fontDir)
}

func (s *Subsetter) CollectFontsFromFiles(ctx context.Context, filePaths []string) (subtitle.FontImportResult, error) {
	return s.fontMetaSet.CollectFontsFromFiles(ctx, filePaths)
}

func (s *Subsetter) ImportFonts(ctx context.Context, files []subtitle.UploadedFont) (subtitle.FontImportResult, error) {
	return s.fontMetaSet.ImportFonts(ctx, files)
}

func (s *Subsetter) ImportFontsFromPath(ctx context.Context, sourcePath string) (subtitle.FontImportResult, error) {
	return s.fontMetaSet.ImportFontsFromPath(ctx, sourcePath)
}

func (s *Subsetter) SubsetFont(ctx context.Context, filePath, replacePath, newPath string) (string, error) {
	write, err := s.PrepareSubset(ctx, filePath)
	if err != nil {
		return "", err
	}
	return write(replacePath, newPath)
}

func (s *Subsetter) PrepareSubset(ctx context.Context, filePath string) (subtitle.PreparedSubset, error) {
	write, _, err := s.prepareSubset(ctx, filePath)
	return write, err
}

func (s *Subsetter) prepareSubset(ctx context.Context, filePath string) (subtitle.PreparedSubset, bool, error) {
	var parseFontOpts []ParseFontSetOption
	if !s.config.CoverExistSubFont {
		parseFontOpts = append(parseFontOpts, IgnoreFontExist())
	}
	fontSet, noNeedSubset, err := s.parser.ParseFontSet(ctx, filePath, parseFontOpts...)
	if err != nil {
		return nil, false, fmt.Errorf("解析字体集合失败: %w", err)
	}
	if noNeedSubset {
		log.Infof(ctx, "文件 %s 已经子集化，跳过处理", filePath)
		return func(string, string) (string, error) { return "", nil }, true, nil
	}
	subsetFonts, err := s.makeSubsetFonts(ctx, fontSet)
	if err != nil {
		return nil, false, fmt.Errorf("获取字体库信息失败: %w", err)
	}
	return func(replacePath, newPath string) (string, error) {
		outputPath := replacePath
		if s.config.GenerateNewFile {
			outputPath = newPath
		}
		return s.embedSubset(ctx, filePath, outputPath, subsetFonts)
	}, false, nil
}

func (s *Subsetter) CheckMissingFonts(ctx context.Context, filePaths []string) (subtitle.MissingFontsCheckResult, error) {
	result := subtitle.MissingFontsCheckResult{
		MissingFonts: []subtitle.MissingFontEntry{},
	}
	missingMap := make(map[subtitle.FontStyle]map[string]struct{})
	for _, filePath := range filePaths {
		ext := strings.ToLower(filepath.Ext(filePath))
		if ext != ".ass" && ext != ".ssa" {
			result.SkippedFiles++
			continue
		}
		_, skipped, err := s.prepareSubset(ctx, filePath)
		if skipped {
			result.SkippedFiles++
			continue
		}
		if err != nil {
			var absent subtitle.MissingFonts
			if errors.As(err, &absent) {
				result.CheckedFiles++
				recordMissingFonts(missingMap, absent, filePath)
				continue
			}
			if result.Errors == nil {
				result.Errors = make(map[string]string)
			}
			result.Errors[filePath] = err.Error()
			continue
		}
		result.CheckedFiles++
	}

	if len(missingMap) > 0 {
		result.HasMissing = true
		result.MissingFonts = buildMissingFontEntries(missingMap)
	}
	return result, nil
}

func recordMissingFonts(dst map[subtitle.FontStyle]map[string]struct{}, absent subtitle.MissingFonts, filePath string) {
	for font := range absent {
		if dst[font] == nil {
			dst[font] = make(map[string]struct{})
		}
		dst[font][filePath] = struct{}{}
	}
}

func buildMissingFontEntries(missingMap map[subtitle.FontStyle]map[string]struct{}) []subtitle.MissingFontEntry {
	entries := make([]subtitle.MissingFontEntry, 0, len(missingMap))
	for font, filesSet := range missingMap {
		files := make([]string, 0, len(filesSet))
		for f := range filesSet {
			files = append(files, f)
		}
		sort.Strings(files)
		entries = append(entries, subtitle.MissingFontEntry{
			FontName:   font.FontName,
			BoldWeight: font.BoldWeight,
			Italic:     font.Italic,
			StyleLabel: font.StyleLabel(),
			Files:      files,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].FontName != entries[j].FontName {
			return entries[i].FontName < entries[j].FontName
		}
		if entries[i].BoldWeight != entries[j].BoldWeight {
			return entries[i].BoldWeight < entries[j].BoldWeight
		}
		return !entries[i].Italic && entries[j].Italic
	})
	return entries
}

func (s *Subsetter) embedSubset(ctx context.Context, filePath, outputPath string, subsetFonts []SubsetFont) (string, error) {
	// 在子集化之前检查字形
	if s.config.CheckGlyphs {
		// 字体文件只在本次写入中复用，预检结果可以由整批字幕持有。
		subsetFonts = slices.Clone(subsetFonts)
		if err := s.checkGlyphs(subsetFonts); err != nil {
			return "", fmt.Errorf("字形检查失败: %w", err)
		}
	}

	// 并发执行子集化
	fonts, err := s.subsetFontsConcurrently(ctx, subsetFonts)
	if err != nil {
		return "", fmt.Errorf("字体子集化失败: %w", err)
	}

	// 嵌入字体到字幕文件
	writtenPath, err := s.fontEmbedder.EmbedFonts(ctx, filePath, outputPath, fonts)
	if err != nil {
		return "", fmt.Errorf("嵌入字体失败: %w", err)
	}

	log.Infof(ctx, "字体子集化完成，输出文件: %s", writtenPath)
	return writtenPath, nil
}

type SubsetFont struct {
	Font       Font
	CodePoints CodePoints
	Location   FontLocation
	FontData   []byte // 原始字体文件数据（用于传递给CGO）
}

func (s *Subsetter) makeSubsetFonts(ctx context.Context, fontSet FontSet) ([]SubsetFont, error) {
	var subsetFonts []SubsetFont
	missing := make(subtitle.MissingFonts)
	for font, codePoints := range fontSet {
		subsetFont, err := s.makeSubsetFont(ctx, font, codePoints)
		if errors.Is(err, ErrFontNotFound) {
			missing[font] = nil
			continue
		}
		if err != nil {
			return nil, err
		}
		subsetFonts = append(subsetFonts, subsetFont)
	}
	if len(missing) != 0 {
		return nil, missing
	}
	return subsetFonts, nil
}

func (s *Subsetter) makeSubsetFont(ctx context.Context, font Font, codePoints CodePoints) (SubsetFont, error) {
	req := FindFontReq{
		Font:           font,
		UseOTF:         s.config.UseOTF,
		UseSimilarFont: s.config.UseSimilarFont,
	}
	fontMeta, err := s.fontMetaSet.FindFontMeta(ctx, req)
	if err != nil {
		return SubsetFont{}, err
	}
	// 字体文件可能在上次建库后被移走，预检也要报告这类缺失。
	if _, err := os.Stat(fontMeta.Location.Path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return SubsetFont{}, ErrFontNotFound
		}
		return SubsetFont{}, fmt.Errorf("检查字体文件 %s 失败: %w", fontMeta.Location.Path, err)
	}
	subsetFont := SubsetFont{
		Font:       font,
		CodePoints: codePoints,
		Location:   fontMeta.Location,
	}
	return subsetFont, nil
}

// checkGlyphs 检查所有字体的字形
func (s *Subsetter) checkGlyphs(subsetFonts []SubsetFont) error {
	for i := range subsetFonts {
		subsetFont := &subsetFonts[i]

		// 读取字体文件数据
		fontData, err := os.ReadFile(subsetFont.Location.Path)
		if err != nil {
			return fmt.Errorf("读取字体文件失败[%s]: %w", subsetFont.Font.FontName, err)
		}

		// 保存字体数据供后续子集化使用
		subsetFont.FontData = fontData

		// 使用 sfnt 包检查字形
		missingGlyphs, err := s.checkGlyphsWithSfnt(fontData, subsetFont.Location.Index, subsetFont.CodePoints)
		if err != nil {
			return fmt.Errorf("检查字体字形失败[%s]: %w", subsetFont.Font.FontName, err)
		}

		// 如果有缺失的字形，返回错误
		if len(missingGlyphs) > 0 {
			return fmt.Errorf("字体 %s 缺失 %d 个字形: %s",
				subsetFont.Font.FontName,
				len(missingGlyphs),
				formatMissingGlyphs(missingGlyphs),
			)
		}
	}

	return nil
}

// checkGlyphsWithSfnt 使用 FreeType 检查字体是否包含指定的码点
func (s *Subsetter) checkGlyphsWithSfnt(fontData []byte, fontIndex int, codePoints CodePoints) ([]rune, error) {
	// 初始化 FreeType 库
	lib, err := freetype.NewLibrary()
	if err != nil {
		return nil, fmt.Errorf("初始化FreeType库失败: %w", err)
	}
	defer lib.Done()

	// 从内存加载字体
	face, err := lib.NewFaceFromMemory(fontData, fontIndex)
	if err != nil {
		return nil, fmt.Errorf("加载字体失败: %w", err)
	}
	defer face.Done()

	var missingGlyphs []rune

	// 检查每个码点
	for cp := range codePoints {
		if cp == 0 {
			continue
		}
		// 获取该码点的字形索引
		glyphIndex := face.GetCharIndex(cp)

		// glyphIndex 为 0 表示该字符没有对应的字形（.notdef）
		if glyphIndex == 0 {
			missingGlyphs = append(missingGlyphs, cp)
		}
	}

	return missingGlyphs, nil
}

// subsetFontsConcurrently 并发执行字体子集化
func (s *Subsetter) subsetFontsConcurrently(ctx context.Context, subsetFonts []SubsetFont) (map[Font][]byte, error) {
	g, ctx := errgroup.WithContext(ctx)

	var (
		fonts = make(map[Font][]byte)
		mu    sync.Mutex
	)

	for i := range subsetFonts {
		subsetFont := subsetFonts[i] // 使用指针

		g.Go(func() error {
			// 检查上下文是否已取消
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}

			// 执行子集化
			subsetData, err := s.subsetSingleFont(ctx, subsetFont)
			if err != nil {
				return fmt.Errorf("子集化字体失败[%s]: %w", subsetFont.Font.FontName, err)
			}

			mu.Lock()
			fonts[subsetFont.Font] = subsetData
			mu.Unlock()

			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return nil, err
	}

	return fonts, nil
}

// subsetSingleFont 执行单个字体的子集化
func (s *Subsetter) subsetSingleFont(ctx context.Context, subsetFont SubsetFont) ([]byte, error) {
	// 将CodePoints转换为rune切片
	codePoints := make([]rune, 0, len(subsetFont.CodePoints))
	for cp := range subsetFont.CodePoints {
		if cp == 0 {
			continue
		}
		codePoints = append(codePoints, cp)
	}

	// 补充一些常用字符，避免字幕里大量使用 \h 等转义导致缺失基础字符
	codePoints = appendAdditionalCodePoints(codePoints)

	// 如果字体数据已经加载（CheckGlyphs时加载），使用已加载的数据
	// 否则读取字体文件
	var fontData []byte
	var err error
	if len(subsetFont.FontData) > 0 {
		fontData = subsetFont.FontData
	} else {
		fontData, err = os.ReadFile(subsetFont.Location.Path)
		if err != nil {
			return nil, fmt.Errorf("读取字体文件失败: %w", err)
		}
	}

	// 调用harfbuzz进行子集化
	subfontData, err := CreateSubfontData(
		fontData,
		subsetFont.Location.Index,
		codePoints,
	)
	if err != nil {
		return nil, err
	}

	return subfontData, nil
}

// appendAdditionalCodePoints
// - 基本 ASCII 可见字符（含空格）
// - 全角 ASCII 区间
// 这些字符不参与缺字检查，但会参与子集化，避免字幕使用 \h 等转义时缺失基础字符。
func appendAdditionalCodePoints(dst []rune) []rune {
	for ch := rune(0x0020); ch <= 0x007e; ch++ {
		dst = append(dst, ch)
	}
	for ch := rune(0xff01); ch <= 0xff5e; ch++ {
		dst = append(dst, ch)
	}
	return dst
}

// formatMissingGlyphs 格式化缺失的字形，用于日志输出
func formatMissingGlyphs(glyphs []rune) string {
	if len(glyphs) == 0 {
		return ""
	}

	// 最多显示20个字符
	maxDisplay := 20
	if len(glyphs) > maxDisplay {
		return fmt.Sprintf("%s... (共%d个)", string(glyphs[:maxDisplay]), len(glyphs))
	}
	return string(glyphs)
}

func (s *Subsetter) GetFontMetaSetStats(ctx context.Context) (subtitle.FontMetaSetStats, error) {
	return s.fontMetaSet.GetFontMetaSetStats(ctx)
}

func (s *Subsetter) ListFonts(ctx context.Context, req subtitle.ListFontsReq) ([]subtitle.Font, error) {
	return s.fontMetaSet.ListFonts(ctx, req)
}

func (s *Subsetter) Reload(config interface{}) error {
	cfg, ok := config.(*FontSubsetterConfig)
	if !ok {
		return errors.New("配置类型错误")
	}
	s.config = *cfg
	return nil
}

func (s *Subsetter) UsingTempFontDir(ctx context.Context, fontDir string) (subtitle.Subsetter, error) {
	fms, err := s.fontMetaSet.UsingTempFontDir(ctx, fontDir)
	if err != nil {
		return nil, err
	}
	return NewSubsetter(fms, s.config), nil
}

func (s *Subsetter) UsingTempFontFiles(ctx context.Context, filePaths []string) (subtitle.Subsetter, error) {
	fms, err := s.fontMetaSet.UsingTempFontFiles(ctx, filePaths)
	if err != nil {
		return nil, err
	}
	return NewSubsetter(fms, s.config), nil
}
