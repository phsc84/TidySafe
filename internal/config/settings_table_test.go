package config

import (
	"reflect"
	"testing"
)

// Every key of §7.1 is in the table of §7.4, and nothing else is.
func TestSettingsTableComplete(t *testing.T) {
	p := Default()
	seen := map[string]bool{}
	leaves(&p, func(key string, _ reflect.Value) {
		seen[key] = true
		if _, ok := settings[key]; !ok {
			t.Errorf("%s is not in the table of settings", key)
		}
	})
	for key := range settings {
		if !seen[key] {
			t.Errorf("%s is in the table, but not a setting", key)
		}
	}
}
