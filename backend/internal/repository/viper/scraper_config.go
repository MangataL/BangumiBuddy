package viper

import (
	"strings"

	"github.com/MangataL/BangumiBuddy/internal/scrape"
)

const (
	ComponentNameScraper = ComponentName("scraper")
)

func (r *Repo) GetScraperConfig() (scrape.Config, error) {
	var config scrape.Config
	if err := r.GetComponentConfig(ComponentNameScraper, &config); err != nil {
		return scrape.Config{}, err
	}
	if strings.TrimSpace(config.CheckCron) == "" {
		config.CheckCron = scrape.DefaultCheckCron
	}
	return config, nil
}

func (r *Repo) SetScraperConfig(config *scrape.Config) error {
	return r.SetComponentConfig(ComponentNameScraper, config)
}

// LegacyScraperIntervalHours reports an active interval that has not yet been replaced by a saved Cron.
func (r *Repo) LegacyScraperIntervalHours() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.file.GetBool("scraper.enable") || strings.TrimSpace(r.file.GetString("scraper.check_cron")) != "" {
		return 0
	}
	return max(0, r.file.GetInt("scraper.check_interval"))
}
