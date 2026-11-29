package viper

import (
	"fmt"
	"maps"

	"github.com/creasty/defaults"
	"github.com/mitchellh/mapstructure"
	"github.com/spf13/viper"
)

// ReadComponentConfig decodes the component without creating missing settings on disk.
func (r *Repo) ReadComponentConfig(name ComponentName, config any) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := defaults.Set(config); err != nil {
		return err
	}
	return r.file.UnmarshalKey(string(name), config)
}

// PatchComponentConfig merges a validated set of configuration keys into the current
// component. Decoding, application validation and publication share the repository lock.
func (r *Repo) PatchComponentConfig(name ComponentName, config any, patch map[string]any, validate func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := defaults.Set(config); err != nil {
		return err
	}
	var current map[string]any
	if raw := r.file.Get(string(name)); raw != nil {
		var ok bool
		current, ok = raw.(map[string]any)
		if !ok {
			return fmt.Errorf("component %s is not an object", name)
		}
	} else if err := mapstructure.Decode(config, &current); err != nil {
		return err
	}

	merged := mergeComponentValues(current, patch)
	candidate := viper.New()
	candidate.Set("component", merged)
	if err := candidate.UnmarshalKey("component", config); err != nil {
		return err
	}
	if err := validate(); err != nil {
		return err
	}
	return r.writeComponentLocked(name, config, merged)
}

func mergeComponentValues(current, patch map[string]any) map[string]any {
	merged := make(map[string]any, len(current)+len(patch))
	maps.Copy(merged, current)
	for key, value := range patch {
		if nested, ok := value.(map[string]any); ok {
			previous, _ := current[key].(map[string]any)
			value = mergeComponentValues(previous, nested)
		}
		merged[key] = value
	}
	return merged
}
