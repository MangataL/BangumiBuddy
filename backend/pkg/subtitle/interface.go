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
	GetFontMetaSetStats(ctx context.Context) (FontMetaSetStats, error)
	UsingTempFontDir(ctx context.Context, fontDir string) (Subsetter, error)
	ListFonts(ctx context.Context, req ListFontsReq) ([]Font, error)
}
