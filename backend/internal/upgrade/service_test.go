package upgrade

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var testReleases = []Release{
	{Version: "v1.10.0", Features: []string{"正式版"}},
	{Version: "v1.10.0-rc.1", Fixes: []string{"缺陷修复"}},
	{Version: "v1.3.0", BreakingChanges: []string{"破坏性变更"}},
	{Version: "v1.2.0", Features: []string{"本次更新"}},
	{Version: "v1.1.0", Features: []string{"旧功能"}},
}

func openDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.db")
	require.NoError(t, os.WriteFile(path, nil, 0600))
	db, err := gorm.Open(sqlite.Open(path))
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return db
}

func runVersion(t *testing.T, db *gorm.DB, v string) *Service {
	t.Helper()
	s, err := prepare(db, v, testReleases)
	require.NoError(t, err)
	require.NoError(t, s.RecordStartup(true))
	return s
}

type noLegacySchedule struct{}

func (noLegacySchedule) LegacyScraperIntervalHours() int { return 0 }

func expectReleases(t *testing.T, s *Service, previous string, visible, unread []string) {
	t.Helper()
	status, err := s.Status(noLegacySchedule{})
	require.NoError(t, err)
	require.Equal(t, s.version, status.CurrentVersion)
	require.Equal(t, previous, status.PreviousVersion)
	var gotVisible, gotUnread []string
	for _, r := range status.Releases {
		gotVisible = append(gotVisible, r.Version)
		if r.Unread {
			gotUnread = append(gotUnread, r.Version)
		}
	}
	require.Equal(t, visible, gotVisible)
	require.Equal(t, unread, gotUnread)
}

func TestFreshInstallAfterInterruptedStartup(t *testing.T) {
	db := openDatabase(t)
	_, err := prepare(db, "v1.1.0", testReleases)
	require.NoError(t, err)
	require.NoError(t, db.Exec("CREATE TABLE torrents (id INTEGER PRIMARY KEY)").Error)
	s := runVersion(t, db, "v1.2.0")
	expectReleases(t, s, "", []string{"v1.2.0"}, nil)
	s = runVersion(t, db, "v1.3.0")
	expectReleases(t, s, "v1.2.0", []string{"v1.3.0", "v1.2.0"}, []string{"v1.3.0"})
}

func TestAdoptionUpgradeRestartAndRollback(t *testing.T) {
	db := openDatabase(t)
	require.NoError(t, db.Exec("CREATE TABLE torrents (id INTEGER PRIMARY KEY)").Error)
	s := runVersion(t, db, "v1.2.0")
	expectReleases(t, s, "", []string{"v1.2.0"}, []string{"v1.2.0"})
	require.Error(t, s.Acknowledge("v1.3.0"))
	require.Error(t, s.Acknowledge("v1.1.0"))
	require.Error(t, s.Acknowledge(""))
	require.NoError(t, s.Acknowledge("v1.2.0"))
	require.NoError(t, s.Acknowledge("v1.2.0"))

	_, err := prepare(db, "v1.3.0", testReleases) // this binary never served
	require.NoError(t, err)
	s = runVersion(t, db, "v1.10.0")
	visible := []string{"v1.10.0", "v1.10.0-rc.1", "v1.3.0", "v1.2.0"}
	expectReleases(t, s, "v1.2.0", visible, visible[:3])
	s = runVersion(t, db, "v1.10.0")
	expectReleases(t, s, "v1.2.0", visible, visible[:3])
	require.NoError(t, s.Acknowledge("v1.3.0"))
	expectReleases(t, s, "v1.2.0", visible, visible[:2])
	require.NoError(t, s.Acknowledge("v1.10.0"))
	require.NoError(t, s.Acknowledge("v1.3.0"))
	expectReleases(t, s, "v1.2.0", visible, nil)

	s = runVersion(t, db, "v1.1.0")
	expectReleases(t, s, "v1.10.0", nil, nil)
	require.Error(t, s.Acknowledge("v1.10.0"))
	s = runVersion(t, db, "v1.10.0")
	expectReleases(t, s, "v1.1.0", visible, nil)
}

func TestEmbeddedRelease(t *testing.T) {
	s, err := Prepare(openDatabase(t))
	require.NoError(t, err)
	require.NoError(t, s.RecordStartup(true))
	expectReleases(t, s, "", []string{s.releases[0].Version}, nil)
}
