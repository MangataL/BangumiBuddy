package upgrade

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/notice"
	"github.com/MangataL/BangumiBuddy/pkg/log"
	"golang.org/x/mod/semver"
)

func (state *upgradeState) recordNotice(running string, enabled bool) {
	if state.NoticeHighVersion == "" {
		// Existing upgrade tables predate channel notifications.
		for _, v := range []string{state.FirstTrackedVersion, state.PreviousVersion, state.CurrentVersion} {
			if semver.Compare(v, state.NoticeHighVersion) > 0 {
				state.NoticeHighVersion = v
			}
		}
	}
	previous := state.NoticeHighVersion
	change := semver.Compare(running, previous)
	if change > 0 {
		state.NoticeHighVersion = running
	}
	switch {
	case !enabled, change < 0:
		state.PendingNoticeFrom = nil
	case change > 0 && state.PendingNoticeFrom == nil && (previous != "" || !state.FreshInstall):
		state.PendingNoticeFrom = &previous
	}
}

func (s *Service) DiscardPendingNotice() error {
	return s.db.Model(&upgradeState{}).Where("id = 1 AND pending_notice_from IS NOT NULL").
		Update("pending_notice_from", nil).Error
}

func (s *Service) digest(state upgradeState) notice.VersionUpdate {
	from := *state.PendingNoticeFrom
	header := state.NoticeHighVersion
	if from != "" {
		header = from + " → " + header
	}
	var breaking, features, fixes []string
	for _, r := range s.releases {
		if !state.includes(r.Version) || semver.Compare(r.Version, from) <= 0 {
			continue
		}
		breaking = append(breaking, r.BreakingChanges...)
		features = append(features, r.Features...)
		fixes = append(fixes, r.Fixes...)
	}
	lines := []string{header}
	for _, group := range []struct {
		label string
		notes []string
	}{{"破坏性变更", breaking}, {"新增", features}, {"修复", fixes}} {
		for _, note := range group.notes {
			lines = append(lines, group.label+"："+note)
		}
	}
	if len(lines) == 1 {
		lines = append(lines, "此版本暂无更新说明。")
	}
	return notice.VersionUpdate{Title: "BangumiBuddy 已升级", Body: boundedDigest(strings.Join(lines, "\n"))}
}

// Budget the JSON-escaped body, leaving space for Bark/APNs metadata.
func boundedDigest(body string) string {
	const limit = 2400
	const suffix = "\n… 完整更新说明见 WebUI"
	size := func(s string) int {
		b, _ := json.Marshal(s)
		return len(b)
	}
	if size(body) <= limit {
		return body
	}
	runes := []rune(body)
	n := sort.Search(min(len(runes), limit)+1, func(i int) bool {
		return size(string(runes[:i])+suffix) > limit
	})
	return string(runes[:n-1]) + suffix
}

func (s *Service) DeliverPendingNotice(ctx context.Context, send func(context.Context, notice.VersionUpdate) error) {
	s.deliverPendingNotice(ctx, send, []time.Duration{0, 5 * time.Second, 30 * time.Second})
}

func (s *Service) deliverPendingNotice(ctx context.Context, send func(context.Context, notice.VersionUpdate) error, delays []time.Duration) {
	for i, delay := range delays {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		var state upgradeState
		db := s.db.WithContext(ctx)
		if err := db.First(&state, 1).Error; err != nil {
			log.Errorf(ctx, "读取升级通知失败: %v", err)
			continue
		}
		if state.PendingNoticeFrom == nil || state.CurrentVersion != s.version || state.NoticeHighVersion != s.version {
			return
		}
		if err := send(ctx, s.digest(state)); err != nil {
			// Transport errors can contain credentials in the request URL.
			log.Warnf(ctx, "版本 %s 的升级通知发送失败（第 %d/%d 次）", s.version, i+1, len(delays))
			continue
		}
		if err := db.Model(&upgradeState{}).Where("id = 1 AND notice_high_version = ?", s.version).
			Update("pending_notice_from", nil).Error; err != nil {
			log.Errorf(ctx, "记录升级通知投递结果失败: %v", err)
		}
		return
	}
}
