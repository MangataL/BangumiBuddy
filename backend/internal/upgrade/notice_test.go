package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MangataL/BangumiBuddy/internal/notice"
	"github.com/stretchr/testify/require"
)

func attempt(t *testing.T, s *Service, result error, count int) []notice.VersionUpdate {
	t.Helper()
	var sent []notice.VersionUpdate
	s.deliverPendingNotice(t.Context(), func(_ context.Context, req notice.VersionUpdate) error {
		sent = append(sent, req)
		return result
	}, make([]time.Duration, count))
	return sent
}

func TestUpgradeNoticeLifecycle(t *testing.T) {
	db := openDatabase(t)
	s := runVersion(t, db, "v1.2.0")
	require.Empty(t, attempt(t, s, nil, 1))

	s = runVersion(t, db, "v1.10.0")
	sent := attempt(t, s, errors.New("offline"), 3)
	require.Len(t, sent, 3)
	s = runVersion(t, db, "v1.10.0")
	retry := attempt(t, s, nil, 3)
	require.Equal(t, sent[:1], retry)
	require.Equal(t, "v1.2.0 → v1.10.0\n破坏性变更：破坏性变更\n新增：正式版\n修复：缺陷修复", retry[0].Body)
	status, err := s.Status(noLegacySchedule{})
	require.NoError(t, err)
	require.True(t, status.Releases[0].Unread)

	for _, v := range []string{"v1.10.0", "v1.2.0", "v1.3.0", "v1.10.0"} {
		require.Empty(t, attempt(t, runVersion(t, db, v), nil, 1))
	}
}

func TestLegacyNoticeIndependentOfAcknowledgement(t *testing.T) {
	db := openDatabase(t)
	require.NoError(t, db.Exec("CREATE TABLE torrents (id INTEGER PRIMARY KEY)").Error)
	s := runVersion(t, db, "v1.2.0")
	require.NoError(t, s.Acknowledge("v1.2.0"))
	sent := attempt(t, s, nil, 1)
	require.Len(t, sent, 1)
	require.Equal(t, "v1.2.0\n新增：本次更新", sent[0].Body)
}

func TestDisabledAtUpgradeIsNeverBackfilled(t *testing.T) {
	db := openDatabase(t)
	runVersion(t, db, "v1.2.0")
	s, err := prepare(db, "v1.3.0", testReleases)
	require.NoError(t, err)
	require.NoError(t, s.RecordStartup(false))
	require.Empty(t, attempt(t, runVersion(t, db, "v1.3.0"), nil, 1))
	s = runVersion(t, db, "v1.10.0")
	sent := attempt(t, s, nil, 1)
	require.Len(t, sent, 1)
	require.Contains(t, sent[0].Body, "v1.3.0 → v1.10.0")
	require.NotContains(t, sent[0].Body, "破坏性变更")
}

func TestNoticeMigrationFromTrackedVersion(t *testing.T) {
	for _, tc := range []struct {
		running   string
		wantCalls int
	}{{"v1.2.0", 0}, {"v1.1.0", 0}, {"v1.3.0", 1}} {
		t.Run(tc.running, func(t *testing.T) {
			db := openDatabase(t)
			require.NoError(t, db.Exec(`CREATE TABLE upgrade_states (id integer PRIMARY KEY, fresh_install numeric, first_tracked_version text, current_version text, previous_version text, acknowledged_version text)`).Error)
			require.NoError(t, db.Exec(`INSERT INTO upgrade_states VALUES (1, 1, 'v1.1.0', 'v1.2.0', 'v1.1.0', 'v1.1.0')`).Error)
			sent := attempt(t, runVersion(t, db, tc.running), nil, 1)
			require.Len(t, sent, tc.wantCalls)
			if tc.wantCalls > 0 {
				require.Contains(t, sent[0].Body, "v1.2.0 → v1.3.0")
			}
		})
	}
}

func TestPendingNoticeCoalescesAcrossMissedDeliveries(t *testing.T) {
	db := openDatabase(t)
	runVersion(t, db, "v1.1.0")
	runVersion(t, db, "v1.2.0")
	s := runVersion(t, db, "v1.3.0")
	sent := attempt(t, s, nil, 2)
	require.Len(t, sent, 1)
	require.Equal(t, "v1.1.0 → v1.3.0\n破坏性变更：破坏性变更\n新增：本次更新", sent[0].Body)
}

func TestDiscardPendingNoticeStopsRetries(t *testing.T) {
	db := openDatabase(t)
	runVersion(t, db, "v1.2.0")
	s := runVersion(t, db, "v1.3.0")
	calls := 0
	s.deliverPendingNotice(t.Context(), func(_ context.Context, req notice.VersionUpdate) error {
		calls++
		require.NoError(t, s.DiscardPendingNotice())
		return errors.New("offline")
	}, []time.Duration{0, 0, 0})
	require.Equal(t, 1, calls)
	require.Empty(t, attempt(t, runVersion(t, db, "v1.3.0"), nil, 1))
}

func TestDigestSizeAfterJSONEncoding(t *testing.T) {
	long := "v1.3.0\n破坏性变更：" + strings.Repeat("字😀<&\\\"\n", 1200)
	body := boundedDigest(long)
	b, err := json.Marshal(body)
	require.NoError(t, err)
	require.LessOrEqual(t, len(b), 2400)
	require.True(t, utf8.ValidString(body))
	require.True(t, strings.HasPrefix(body, "v1.3.0\n破坏性变更："))
	require.True(t, strings.HasSuffix(body, "完整更新说明见 WebUI"))
}
