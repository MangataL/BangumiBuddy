package upgrade

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/MangataL/BangumiBuddy/internal/scrape"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"golang.org/x/mod/semver"
	"gorm.io/gorm"
)

// BuildVersion is supplied by the release build. Local builds use the newest manifest entry.
var BuildVersion string

//go:embed releases.json
var manifest []byte

type Release struct {
	Version         string   `json:"version"`
	Features        []string `json:"features,omitempty"`
	Fixes           []string `json:"fixes,omitempty"`
	BreakingChanges []string `json:"breakingChanges,omitempty"`
}

type ReleaseStatus struct {
	Release
	Changes []string `json:"changes"`
	Unread  bool     `json:"unread"`
}

type Status struct {
	CurrentVersion  string                  `json:"currentVersion"`
	PreviousVersion string                  `json:"previousVersion,omitempty"`
	Releases        []ReleaseStatus         `json:"releases"`
	PendingActions  []ScraperScheduleAction `json:"pendingActions"`
}

type ScraperScheduleAction struct {
	Kind                  string `json:"kind"`
	PreviousIntervalHours int    `json:"previousIntervalHours"`
	CheckCron             string `json:"checkCron"`
}

type ScraperSchedule interface {
	LegacyScraperIntervalHours() int
}

type upgradeState struct {
	ID                  int `gorm:"primaryKey;autoIncrement:false"`
	FreshInstall        bool
	FirstTrackedVersion string
	CurrentVersion      string
	PreviousVersion     string
	AcknowledgedVersion string
	NoticeHighVersion   string
	PendingNoticeFrom   *string // nil means settled; an empty version means the previous release is unknown.
}

func (state upgradeState) includes(version string) bool {
	return semver.Compare(version, state.FirstTrackedVersion) >= 0 && semver.Compare(version, state.CurrentVersion) <= 0
}

type Service struct {
	db       *gorm.DB
	version  string
	releases []Release
}

// Prepare runs before other components create their tables. Persist the initial
// classification even if this first startup fails before the server is ready.
func Prepare(db *gorm.DB) (*Service, error) {
	var releases []Release
	if err := json.Unmarshal(manifest, &releases); err != nil {
		return nil, err
	}
	return prepare(db, BuildVersion, releases)
}

func prepare(db *gorm.DB, running string, releases []Release) (*Service, error) {
	if len(releases) == 0 {
		return nil, fmt.Errorf("empty release manifest")
	}
	for i, release := range releases {
		if !validRelease(release.Version) || len(release.Features)+len(release.Fixes)+len(release.BreakingChanges) == 0 {
			return nil, fmt.Errorf("invalid release manifest entry %q", release.Version)
		}
		if i > 0 && semver.Compare(releases[i-1].Version, release.Version) <= 0 {
			return nil, fmt.Errorf("release versions must be newest first: %s", release.Version)
		}
	}
	if running == "" {
		running = releases[0].Version
	}
	if !validRelease(running) {
		return nil, fmt.Errorf("invalid build version %q", running)
	}

	err := db.Transaction(func(tx *gorm.DB) error {
		var existing bool
		if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name NOT GLOB 'sqlite_*')").Scan(&existing).Error; err != nil {
			return err
		}
		if err := tx.AutoMigrate(&upgradeState{}); err != nil {
			return err
		}
		state := upgradeState{ID: 1}
		return tx.Attrs(upgradeState{FreshInstall: !existing}).FirstOrCreate(&state).Error
	})
	if err != nil {
		return nil, err
	}
	return &Service{db: db, version: running, releases: releases}, nil
}

func validRelease(v string) bool {
	return semver.IsValid(v) && semver.Canonical(v)+semver.Build(v) == v
}

// RecordStartup is called once dependencies are ready and the listener is bound.
func (s *Service) RecordStartup(notify bool) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var state upgradeState
		if err := tx.First(&state, 1).Error; err != nil {
			return err
		}
		state.recordNotice(s.version, notify)
		if state.CurrentVersion == s.version {
			return tx.Save(&state).Error
		}
		if state.FirstTrackedVersion == "" {
			state.FirstTrackedVersion = s.version
			if state.FreshInstall {
				state.AcknowledgedVersion = s.version
			}
		}
		state.PreviousVersion = state.CurrentVersion
		state.CurrentVersion = s.version
		return tx.Save(&state).Error
	})
}

func (s *Service) Status(config ScraperSchedule) (Status, error) {
	var state upgradeState
	if err := s.db.First(&state, 1).Error; err != nil {
		return Status{}, err
	}
	status := Status{
		CurrentVersion:  state.CurrentVersion,
		PreviousVersion: state.PreviousVersion,
		Releases:        []ReleaseStatus{},
		PendingActions:  []ScraperScheduleAction{},
	}
	for _, release := range s.releases {
		if state.includes(release.Version) {
			status.Releases = append(status.Releases, ReleaseStatus{
				Release: release,
				Changes: slices.Concat(release.Features, release.Fixes, release.BreakingChanges),
				Unread:  semver.Compare(release.Version, state.AcknowledgedVersion) > 0,
			})
		}
	}
	if hours := config.LegacyScraperIntervalHours(); hours > 0 {
		status.PendingActions = append(status.PendingActions, ScraperScheduleAction{
			Kind:                  "scraper-check-cron",
			PreviousIntervalHours: hours,
			CheckCron:             scrape.DefaultCheckCron,
		})
	}
	return status, nil
}

func (s *Service) Acknowledge(displayed string) error {
	// Only release versions the client could have seen can advance the watermark.
	if !slices.ContainsFunc(s.releases, func(r Release) bool { return r.Version == displayed }) {
		return errs.NewBadRequest("未找到该版本的更新说明")
	}
	for {
		var state upgradeState
		if err := s.db.First(&state, 1).Error; err != nil {
			return err
		}
		if !state.includes(displayed) {
			return errs.NewBadRequest("该版本不在当前更新记录范围内")
		}
		if semver.Compare(displayed, state.AcknowledgedVersion) <= 0 {
			return nil
		}
		// Another browser may have acknowledged a newer release since our read.
		update := s.db.Model(&state).
			Where("current_version = ? AND acknowledged_version = ?", state.CurrentVersion, state.AcknowledgedVersion).
			Update("acknowledged_version", displayed)
		if update.Error != nil || update.RowsAffected > 0 {
			return update.Error
		}
	}
}
