package viper

import (
	"github.com/MangataL/BangumiBuddy/internal/subscriber/washer"
)

const (
	ComponentNameWash = ComponentName("wash")
)

func (r *Repo) GetWashConfig() (washer.Config, error) {
	var config washer.Config
	if err := r.GetComponentConfig(ComponentNameWash, &config); err != nil {
		return washer.Config{}, err
	}
	config.ScheduledWashCron = washer.NormalizeWashCron(config.ScheduledWashCron)
	return config, nil
}

func (r *Repo) SetWashConfig(config *washer.Config) error {
	return r.SetComponentConfig(ComponentNameWash, config)
}
