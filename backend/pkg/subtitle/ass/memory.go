package ass

import (
	"context"
	"strings"
	"sync"

	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass/freetype"
)

func NewMemoryRepository() FontMetaRepository {
	return &MemoryRepository{}
}

type MemoryRepository struct {
	mu          sync.RWMutex
	fonts       []FontMeta
	fileEntries map[string]IndexedFileRecord
}

func (r *MemoryRepository) Replace(ctx context.Context, fontMetas []FontMeta) error {
	fonts := make([]FontMeta, 0, len(fontMetas))
	positions := make(map[string]int, len(fontMetas))
	entries := make(map[string]IndexedFileRecord)
	for _, m := range fontMetas {
		if m.Location.Path != "" {
			rec := entries[m.Location.Path]
			rec.Fingerprint = m.File
			rec.FullNames = append(rec.FullNames, m.FullName)
			entries[m.Location.Path] = rec
		}
		key := strings.ToLower(m.FullName)
		if i, ok := positions[key]; ok {
			fonts[i] = m
			continue
		}
		positions[key] = len(fonts)
		fonts = append(fonts, m)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fonts = fonts
	r.fileEntries = entries
	return nil
}

func (r *MemoryRepository) ApplyDelta(ctx context.Context, delta FontMetaDelta) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	removeSet := make(map[string]struct{}, len(delta.RemovePaths)+len(delta.UpsertFonts))
	for _, p := range delta.RemovePaths {
		removeSet[p] = struct{}{}
	}
	for _, m := range delta.UpsertFonts {
		removeSet[m.Location.Path] = struct{}{}
	}

	kept := make([]FontMeta, 0, len(r.fonts)+len(delta.UpsertFonts))
	existingNames := make(map[string]struct{}, len(r.fonts))
	for _, m := range r.fonts {
		if _, removed := removeSet[m.Location.Path]; removed {
			continue
		}
		if newPath, renamed := delta.RenamePaths[m.Location.Path]; renamed {
			m.Location.Path = newPath
		}
		kept = append(kept, m)
		existingNames[strings.ToLower(m.FullName)] = struct{}{}
	}

	nextEntries := make(map[string]IndexedFileRecord, len(r.fileEntries)+len(delta.UpsertFonts))
	for p, rec := range r.fileEntries {
		if _, removed := removeSet[p]; removed {
			continue
		}
		if newPath, renamed := delta.RenamePaths[p]; renamed {
			p = newPath
		}
		nextEntries[p] = rec
	}

	added := 0
	for _, m := range delta.UpsertFonts {
		if m.Location.Path != "" {
			rec := nextEntries[m.Location.Path]
			rec.Fingerprint = m.File
			rec.FullNames = append(rec.FullNames, m.FullName)
			nextEntries[m.Location.Path] = rec
		}
		key := strings.ToLower(m.FullName)
		if _, exists := existingNames[key]; exists {
			continue
		}
		existingNames[key] = struct{}{}
		kept = append(kept, m)
		added++
	}
	r.fonts = kept
	r.fileEntries = nextEntries
	return added, nil
}

func (r *MemoryRepository) ListIndexedFiles(ctx context.Context) (map[string]IndexedFileRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	files := make(map[string]IndexedFileRecord, len(r.fileEntries))
	for p, rec := range r.fileEntries {
		files[p] = IndexedFileRecord{
			Fingerprint: rec.Fingerprint,
			FullNames:   append([]string(nil), rec.FullNames...),
		}
	}
	return files, nil
}

func hasFontName(m FontMeta, kind uint16, name string) bool {
	key := FontNameKey(name)
	for _, alias := range m.Aliases {
		if alias.Kind == kind && FontNameKey(alias.Value) == key {
			return true
		}
	}
	return false
}

func (r *MemoryRepository) Find(ctx context.Context, req FindFontMetaReq) ([]FontMeta, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	fontMetas := make([]FontMeta, 0)
	for _, fontMeta := range r.fonts {
		if req.FullName != "" &&
			!strings.EqualFold(fontMeta.FullName, req.FullName) &&
			!strings.EqualFold(fontMeta.ChineseFullName, req.FullName) && !hasFontName(fontMeta, freetype.NameIDFullName, req.FullName) {
			continue
		}
		if req.PostScriptName != "" &&
			!strings.EqualFold(fontMeta.PostScriptName, req.PostScriptName) &&
			!strings.EqualFold(fontMeta.ChinesePostScriptName, req.PostScriptName) && !hasFontName(fontMeta, freetype.NameIDPostScript, req.PostScriptName) {
			continue
		}
		if req.FamilyName != "" &&
			!strings.EqualFold(fontMeta.FamilyName, req.FamilyName) &&
			!strings.EqualFold(fontMeta.ChineseFamilyName, req.FamilyName) && !hasFontName(fontMeta, freetype.NameIDFamily, req.FamilyName) {
			continue
		}
		if req.Type != "" && fontMeta.Type != req.Type {
			continue
		}
		fontMetas = append(fontMetas, fontMeta)
	}
	return fontMetas, nil
}

func (r *MemoryRepository) Stats(ctx context.Context) (subtitle.FontMetaSetStats, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return subtitle.FontMetaSetStats{Total: int64(len(r.fonts))}, nil
}
