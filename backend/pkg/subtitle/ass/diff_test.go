package ass

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDiffIndexedFiles(t *testing.T) {
	t.Run("零 inode 平台移动不触发重命名复用", func(t *testing.T) {
		fp := FileFingerprint{Dev: 0, Ino: 0, Size: 100, ModTime: 200}
		indexed := map[string]IndexedFileRecord{
			"/fonts/a.ttf": {Fingerprint: fp, FullNames: []string{"Alpha"}},
		}
		disk := map[string]FileFingerprint{
			"/fonts/sub/a.ttf": fp,
		}
		diff := diffIndexedFiles([]string{"/fonts/sub/a.ttf"}, disk, indexed)
		require.Empty(t, diff.renamePaths)
		require.Equal(t, []string{"/fonts/sub/a.ttf"}, diff.newPaths)
		require.Equal(t, []string{"/fonts/a.ttf"}, diff.removePaths)
	})

	t.Run("同 inode 但不同 dev 不误判为重命名", func(t *testing.T) {
		indexed := map[string]IndexedFileRecord{
			"/fonts/a.ttf": {Fingerprint: FileFingerprint{Dev: 1, Ino: 42, Size: 100, ModTime: 200}, FullNames: []string{"Alpha"}},
		}
		disk := map[string]FileFingerprint{
			"/fonts/b.ttf": {Dev: 2, Ino: 42, Size: 100, ModTime: 200},
		}
		diff := diffIndexedFiles([]string{"/fonts/b.ttf"}, disk, indexed)
		require.Empty(t, diff.renamePaths)
		require.Equal(t, []string{"/fonts/b.ttf"}, diff.newPaths)
		require.Equal(t, []string{"/fonts/a.ttf"}, diff.removePaths)
	})

	t.Run("删除独立字体后命中共享全名的 TTC 进入补位重选", func(t *testing.T) {
		fpA := FileFingerprint{Dev: 1, Ino: 10, Size: 100, ModTime: 200}
		fpTTC := FileFingerprint{Dev: 1, Ino: 20, Size: 500, ModTime: 200}
		indexed := map[string]IndexedFileRecord{
			"/fonts/a.ttf":     {Fingerprint: fpA, FullNames: []string{"FontA"}},
			"/fonts/combo.ttc": {Fingerprint: fpTTC, FullNames: []string{"FontA", "FontB"}},
		}
		disk := map[string]FileFingerprint{
			"/fonts/combo.ttc": fpTTC,
		}
		diff := diffIndexedFiles([]string{"/fonts/combo.ttc"}, disk, indexed)
		require.Equal(t, []string{"/fonts/a.ttf"}, diff.removePaths)
		require.Equal(t, 1, diff.unchanged)
		require.Equal(t, []string{"/fonts/combo.ttc"}, diff.reElectPaths)
	})
}
