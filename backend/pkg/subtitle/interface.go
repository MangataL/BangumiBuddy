package subtitle

import "context"

// PreparedSubset writes the subsetted subtitle to newPath when configured to
// generate a separate file, or to replacePath otherwise. Returns "" if no
// subsetting is needed.
type PreparedSubset func(replacePath, newPath string) (string, error)

type Subsetter interface {
	PrepareSubset(ctx context.Context, filePath string) (PreparedSubset, error)
	SubsetFont(ctx context.Context, filePath, replacePath, newPath string) (string, error)
	InitFontMetaSet(ctx context.Context) error
	SyncFontMetaSet(ctx context.Context, force bool) (FontSyncResult, error)
	GetFontMetaSetStats(ctx context.Context) (FontMetaSetStats, error)
	UsingTempFontDir(ctx context.Context, fontDir string) (Subsetter, error)
	UsingTempFontFiles(ctx context.Context, filePaths []string) (Subsetter, error)
	CollectFontsFromDir(ctx context.Context, fontDir string) (FontImportResult, error)
	CollectFontsFromFiles(ctx context.Context, filePaths []string) (FontImportResult, error)
	ImportFonts(ctx context.Context, files []UploadedFont) (FontImportResult, error)
	ImportFontsFromPath(ctx context.Context, sourcePath string) (FontImportResult, error)
	CheckMissingFonts(ctx context.Context, filePaths []string) (MissingFontsCheckResult, error)
	ListFonts(ctx context.Context, req ListFontsReq) ([]Font, error)
}
