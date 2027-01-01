package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/config"
)

func TestDirCreatesDirectoryWithAPPDATA(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	got, err := config.Dir()
	if err != nil {
		t.Fatalf("Dir() unexpected error: %v", err)
	}

	want := filepath.Join(appData, "EstralMayhemSync")
	if got != want {
		t.Fatalf("Dir() = %q, want %q", got, want)
	}

	info, err := os.Stat(got)
	if err != nil {
		t.Fatalf("os.Stat(%q) unexpected error: %v", got, err)
	}
	if !info.IsDir() {
		t.Fatalf("expected %q to be a directory", got)
	}
}

func TestDirErrorsWhenAPPDATAMissing(t *testing.T) {
	t.Setenv("APPDATA", "")

	if _, err := config.Dir(); err == nil {
		t.Fatal("Dir() expected error when APPDATA is empty, got nil")
	}
}

func TestLoadReturnsDefaultsWhenMissing(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.APIBase != config.DefaultAPIBase {
		t.Fatalf("Load().APIBase = %q, want %q", cfg.APIBase, config.DefaultAPIBase)
	}
	if cfg.Token != "" {
		t.Fatalf("Load().Token = %q, want empty string", cfg.Token)
	}
	if cfg.AutoStart {
		t.Fatal("Load().AutoStart = true, want false")
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	want := config.Config{
		APIBase:   "https://custom.example.com",
		Token:     "test-token-value",
		AutoStart: true,
	}

	if err := config.Save(want); err != nil {
		t.Fatalf("Save() unexpected error: %v", err)
	}

	got, err := config.Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if got != want {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", got, want)
	}

	raw, err := os.ReadFile(filepath.Join(appData, "EstralMayhemSync", "config.json"))
	if err != nil {
		t.Fatalf("ReadFile() unexpected error: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("Unmarshal() unexpected error: %v", err)
	}
	for _, key := range []string{"apiBase", "token", "autoStart"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("config.json missing expected key %q: %s", key, string(raw))
		}
	}
}

func TestSaveAtomicLeavesNoTempFilesAndOverwrites(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	first := config.Config{
		APIBase:   "https://first.example.com",
		Token:     "first-token",
		AutoStart: false,
	}
	if err := config.Save(first); err != nil {
		t.Fatalf("first Save() unexpected error: %v", err)
	}

	second := config.Config{
		APIBase:   "https://second.example.com",
		Token:     "second-token",
		AutoStart: true,
	}
	if err := config.Save(second); err != nil {
		t.Fatalf("second Save() unexpected error: %v", err)
	}

	got, err := config.Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if got != second {
		t.Fatalf("overwrite mismatch: got %+v, want %+v", got, second)
	}

	dir := filepath.Join(appData, "EstralMayhemSync")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir() unexpected error: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.json" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("unexpected files in %q: [%s]", dir, strings.Join(names, ", "))
	}
}

func TestLoadReturnsErrorOnMalformedJSON(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	dir := filepath.Join(appData, "EstralMayhemSync")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll() unexpected error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("WriteFile() unexpected error: %v", err)
	}

	if _, err := config.Load(); err == nil {
		t.Fatal("Load() expected error on malformed JSON, got nil")
	}
}

func TestNotificationsOnDefaultsAndExplicitValues(t *testing.T) {
	enabled := true
	disabled := false

	cases := []struct {
		name string
		cfg  config.Config
		want bool
	}{
		{name: "nil", cfg: config.Config{}, want: true},
		{name: "true", cfg: config.Config{NotificationsEnabled: &enabled}, want: true},
		{name: "false", cfg: config.Config{NotificationsEnabled: &disabled}, want: false},
	}

	for _, tc := range cases {
		if got := tc.cfg.NotificationsOn(); got != tc.want {
			t.Fatalf("NotificationsOn() for %s = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLoadLegacyConfigWithoutNotificationsEnabled(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	dir := filepath.Join(appData, "EstralMayhemSync")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll() unexpected error: %v", err)
	}
	legacy := `{"apiBase":"https://legacy.example.com","token":"tok","autoStart":true}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(legacy), 0o600); err != nil {
		t.Fatalf("WriteFile() unexpected error: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.NotificationsEnabled != nil {
		t.Fatalf("NotificationsEnabled = %v, want nil", *cfg.NotificationsEnabled)
	}
	if !cfg.NotificationsOn() {
		t.Fatal("NotificationsOn() = false, want true for legacy config")
	}
}

func TestSaveAndLoadNotificationsEnabledPersistence(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	disabled := false
	if err := config.Save(config.Config{
		APIBase:              config.DefaultAPIBase,
		NotificationsEnabled: &disabled,
	}); err != nil {
		t.Fatalf("Save(false) unexpected error: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(appData, "EstralMayhemSync", "config.json"))
	if err != nil {
		t.Fatalf("ReadFile() unexpected error: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("Unmarshal() unexpected error: %v", err)
	}
	if got := string(fields["notificationsEnabled"]); got != "false" {
		t.Fatalf("notificationsEnabled = %q, want false", got)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.NotificationsEnabled == nil || *cfg.NotificationsEnabled {
		t.Fatalf("NotificationsEnabled = %v, want pointer to false", cfg.NotificationsEnabled)
	}
	if cfg.NotificationsOn() {
		t.Fatal("NotificationsOn() = true, want false after reload")
	}

	if err := config.Save(config.Config{APIBase: config.DefaultAPIBase}); err != nil {
		t.Fatalf("Save(nil) unexpected error: %v", err)
	}
	raw, err = os.ReadFile(filepath.Join(appData, "EstralMayhemSync", "config.json"))
	if err != nil {
		t.Fatalf("ReadFile() unexpected error: %v", err)
	}
	fields = nil
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("Unmarshal() unexpected error: %v", err)
	}
	if _, ok := fields["notificationsEnabled"]; ok {
		t.Fatalf("expected notificationsEnabled to be omitted when nil: %s", string(raw))
	}
}
