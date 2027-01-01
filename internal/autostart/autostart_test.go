package autostart

import (
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func setupTestKey(t *testing.T) string {
	t.Helper()

	origPath := runKeyPath
	testKey := fmt.Sprintf(`Software\EstralMayhemSyncTest\%d`, time.Now().UnixNano())
	runKeyPath = testKey

	t.Cleanup(func() {
		runKeyPath = origPath
		_ = registry.DeleteKey(registry.CURRENT_USER, testKey)
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\EstralMayhemSyncTest`)
	})

	return testKey
}

func TestEnableDisableIsEnabled(t *testing.T) {
	setupTestKey(t)

	enabled, err := IsEnabled()
	if err != nil {
		t.Fatalf("IsEnabled() before Enable failed: %v", err)
	}
	if enabled {
		t.Fatalf("expected IsEnabled() to be false before Enable")
	}

	if err := Enable(`C:\Estral\estral-mayhem-sync.exe`); err != nil {
		t.Fatalf("Enable() failed: %v", err)
	}

	enabled, err = IsEnabled()
	if err != nil {
		t.Fatalf("IsEnabled() after Enable failed: %v", err)
	}
	if !enabled {
		t.Fatalf("expected IsEnabled() to be true after Enable")
	}

	if err := Disable(); err != nil {
		t.Fatalf("Disable() failed: %v", err)
	}

	enabled, err = IsEnabled()
	if err != nil {
		t.Fatalf("IsEnabled() after Disable failed: %v", err)
	}
	if enabled {
		t.Fatalf("expected IsEnabled() to be false after Disable")
	}
}

func TestEnableQuotesPathWithSpaces(t *testing.T) {
	testKey := setupTestKey(t)

	exePath := `C:\Program Files\Estral Mayhem Sync\estral-mayhem-sync.exe`
	if err := Enable(exePath); err != nil {
		t.Fatalf("Enable() failed: %v", err)
	}

	k, err := registry.OpenKey(registry.CURRENT_USER, testKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("OpenKey() failed: %v", err)
	}
	defer k.Close()

	val, _, err := k.GetStringValue(valueName)
	if err != nil {
		t.Fatalf("GetStringValue(%q) failed: %v", valueName, err)
	}

	want := `"` + exePath + `"`
	if val != want {
		t.Fatalf("registry value = %q, want %q", val, want)
	}
}

func TestDisableWhenNotEnabledIsNoOp(t *testing.T) {
	setupTestKey(t)

	if err := Disable(); err != nil {
		t.Fatalf("Disable() when key does not exist failed: %v", err)
	}
}

func TestEnableRejectsEmptyPath(t *testing.T) {
	setupTestKey(t)

	if err := Enable(""); err == nil {
		t.Fatalf("expected Enable(\"\") to return an error")
	}
}
