package subtitle

import "io"

type FontMetaSetStats struct {
	NeedsRebuild bool  `json:"needsRebuild"`
	Total        int64 `json:"total"`
	InitDone     bool  `json:"initDone"`
}

const (
	SubtitleSubsetExt = ".subset"

	MaxFontFileSize        int64 = 100 * 1024 * 1024 // 单文件上限 100MB（支持大字体压缩包）
	MaxFontUploadTotalSize int64 = 200 * 1024 * 1024 // 单次上传总大小上限 200MB
)

// FontSyncResult 字体库同步统计结果
type FontSyncResult struct {
	Added     int   `json:"added"`
	Updated   int   `json:"updated"`
	Removed   int   `json:"removed"`
	Unchanged int   `json:"unchanged"`
	Failed    int   `json:"failed"`
	Total     int64 `json:"total"`
}

// UploadedFont 待导入的上传字体文件（支持单字体或字体压缩包）
type UploadedFont struct {
	FileName string
	Size     int64
	Content  io.Reader
}

// FontImportResult 字体导入结果
type FontImportResult struct {
	ImportedFiles int               `json:"importedFiles"`
	AddedFaces    int               `json:"addedFaces"`
	SkippedFiles  int               `json:"skippedFiles"`
	FailedDetails map[string]string `json:"failedDetails,omitempty"`
	Total         int64             `json:"total"`
}

// MissingFontEntry 单款缺失字体的结构化详情
type MissingFontEntry struct {
	FontName   string   `json:"fontName"`
	BoldWeight int      `json:"boldWeight"`
	Italic     bool     `json:"italic"`
	StyleLabel string   `json:"styleLabel,omitempty"`
	Files      []string `json:"files"`
}

// MissingFontsCheckResult 字幕缺失字体检测结果
type MissingFontsCheckResult struct {
	CheckedFiles      int                `json:"checkedFiles"`
	SkippedFiles      int                `json:"skippedFiles"`
	UsedTorrentFonts  bool               `json:"usedTorrentFonts,omitempty"`
	IncompleteWarning string             `json:"incompleteWarning,omitempty"`
	HasMissing        bool               `json:"hasMissing"`
	MissingFonts      []MissingFontEntry `json:"missingFonts"`
	Errors            map[string]string  `json:"errors,omitempty"`
}

// ListFontsReq 查询字体请求
type ListFontsReq struct {
	Page     int `form:"page" json:"page"`
	PageSize int `form:"page_size" json:"pageSize"`
}

// Font 字体信息
type Font struct {
	FamilyName            string `json:"familyName"`
	FullName              string `json:"fullName"`
	PostScriptName        string `json:"postScriptName"`
	ChineseFamilyName     string `json:"chineseFamilyName"`
	ChineseFullName       string `json:"chineseFullName"`
	ChinesePostScriptName string `json:"chinesePostScriptName"`
	BoldWeight            int    `json:"boldWeight"` // 字重
	Italic                bool   `json:"italic"`     // 是否斜体
	FontFileName          string `json:"fontFileName"`
}
