package autostart

import (
	"errors"
	"fmt"
	"strings"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/config"
	"golang.org/x/sys/windows/registry"
)

const (
	prodValueName = "EstralMayhemSync"
	devValueName  = "EstralMayhemSyncDev"
)

var valueName = resolveValueName()

func resolveValueName() string {
	if config.IsDev() {
		return devValueName
	}
	return prodValueName
}

// runKeyPath is injectable so tests can target a throwaway HKCU subkey.
var runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`

// Enable registers exePath in the current user's Windows Run key so the agent
// launches at login.
func Enable(exePath string) error {
	path := strings.Trim(strings.TrimSpace(exePath), `"`)
	if path == "" {
		return errors.New("autostart: executable path cannot be empty")
	}
	quoted := `"` + path + `"`

	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("autostart: create/open run key: %w", err)
	}
	defer k.Close()

	if err := k.SetStringValue(valueName, quoted); err != nil {
		return fmt.Errorf("autostart: set value %q: %w", valueName, err)
	}
	return nil
}

// Disable removes the agent entry from the current user's Windows Run key.
// Missing keys or values are treated as already disabled.
func Disable() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("autostart: open run key: %w", err)
	}
	defer k.Close()

	if err := k.DeleteValue(valueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("autostart: delete value %q: %w", valueName, err)
	}
	return nil
}

// IsEnabled reports whether the agent entry exists in the current user's
// Windows Run key.
func IsEnabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("autostart: open run key: %w", err)
	}
	defer k.Close()

	val, _, err := k.GetStringValue(valueName)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("autostart: read value %q: %w", valueName, err)
	}
	return strings.TrimSpace(val) != "", nil
}
