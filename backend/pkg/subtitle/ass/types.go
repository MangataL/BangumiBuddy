package ass

import (
	"golang.org/x/text/cases"

	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/freetype"
)

type ParseFontSetOption func(*parseFontSetOptions)

type parseFontSetOptions struct {
	IgnoreFontExist bool
}

func IgnoreFontExist() ParseFontSetOption {
	return func(o *parseFontSetOptions) {
		o.IgnoreFontExist = true
	}
}

type FontSet map[Font]CodePoints

type Font = subtitle.FontStyle

type CodePoints map[rune]struct{}

func (c CodePoints) Copy() CodePoints {
	copy := make(CodePoints)
	for k, v := range c {
		copy[k] = v
	}
	return copy
}

type Dialogue struct {
	Style string
	Text  string
}

const (
	WeightNormal = 400
	WeightBold   = 700
)

type FontLocation struct {
	Path  string
	Index int
}

// FileFingerprint 记录字体文件的 (dev, ino, size, modTime) 联合指纹，用于增量同步与同盘重命名追踪。
type FileFingerprint struct {
	Dev     uint64
	Ino     uint64
	Size    int64
	ModTime int64
}

func (f FileFingerprint) Equal(other FileFingerprint) bool {
	return f.Dev == other.Dev && f.Ino == other.Ino && f.Size == other.Size && f.ModTime == other.ModTime
}

func (f FileFingerprint) HasInode() bool {
	return f.Ino != 0
}

type IndexedFileRecord struct {
	Fingerprint FileFingerprint
	FullNames   []string
}

type FontMetaDelta struct {
	RemovePaths []string
	RenamePaths map[string]string
	UpsertFonts []FontMeta
}

type FontType string

const (
	FontTypeTTF FontType = "ttf"
	FontTypeOTF FontType = "otf"
)

// FontNameKey 供临时库和 SQLite 按相同的 Unicode 大小写规则查询名称。
func FontNameKey(name string) string { return fontNameFold.String(name) }

var fontNameFold = cases.Fold()

type FontMeta struct {
	Aliases               []freetype.FontName
	FamilyName            string
	FullName              string
	PostScriptName        string
	ChineseFamilyName     string // 中文字体家族名（优先简体中文，其次繁体中文）
	ChineseFullName       string // 中文完整字体名
	ChinesePostScriptName string // 中文PostScript名称
	Location              FontLocation
	File                  FileFingerprint
	BoldWeight            int  // 字重
	Italic                bool // 是否斜体
	Type                  FontType
}

type FindFontReq struct {
	Font           Font
	UseOTF         bool
	UseSimilarFont bool
}
