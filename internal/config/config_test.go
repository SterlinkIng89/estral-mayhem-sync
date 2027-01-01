package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/config"
)

func setMode(t *testing.T, mode string) {
	t.Helper()
	orig := config.Mode
	config.Mode = mode
	t.Cleanup(func() {
		config.Mode = orig
	})
}

func TestDefaultModeIsDev(t *testing.T) {
	if config.Mode != "dev" {
		t.Fatalf("Mode = %q, want %q", config.Mode, "dev")
	}
	if !config.IsDev() {
		t.Fatal("IsDev() = false, want true when Mode is dev")
	}
}

func TestDefaultDevAPIBaseIsLocalhostURL(t *testing.T) {
	const want = "http://localhost:3001"
	if config.DefaultDevAPIBase != want {
		t.Fatalf("DefaultDevAPIBase = %q, want %q", config.DefaultDevAPIBase, want)
	}
}

func TestDirAndLoadInDevMode(t *testing.T) {
	setMode(t, "dev")
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	gotDir, err := config.Dir()
	if err != nil {
		t.Fatalf("Dir() unexpected error: %v", err)
	}
	wantDir := filepath.Join(appData, "EstralMayhemSync-Dev")
	if gotDir != wantDir {
		t.Fatalf("Dir() = %q, want %q", gotDir, wantDir)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.APIBase != config.DefaultDevAPIBase {
		t.Fatalf("Load().APIBase = %q, want %q", cfg.APIBase, config.DefaultDevAPIBase)
	}
}

func TestDirAndLoadInProdMode(t *testing.T) {
	setMode(t, "prod")
	if config.IsDev() {
		t.Fatal("IsDev() = true, want false when Mode is prod")
	}
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	gotDir, err := config.Dir()
	if err != nil {
		t.Fatalf("Dir() unexpected error: %v", err)
	}
	wantDir := filepath.Join(appData, "EstralMayhemSync")
	if gotDir != wantDir {
		t.Fatalf("Dir() = %q, want %q", gotDir, wantDir)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.APIBase != config.DefaultAPIBase {
		t.Fatalf("Load().APIBase = %q, want %q", cfg.APIBase, config.DefaultAPIBase)
	}
}

func TestDirCreatesDirectoryWithAPPDATA(t *testing.T) {
	setMode(t, "prod")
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
	setMode(t, "prod")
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
	setMode(t, "prod")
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
	setMode(t, "prod")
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
	setMode(t, "prod")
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

func TestDefaultAPIBaseIsProductionURL(t *testing.T) {
	const want = "https://endpoints.estralinsight.com"
	if config.DefaultAPIBase != want {
		t.Fatalf("DefaultAPIBase = %q, want %q", config.DefaultAPIBase, want)
	}
}

func writeTestConfigJSON(t *testing.T, apiBase string) {
	t.Helper()
	setMode(t, "prod")
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	dir := filepath.Join(appData, "EstralMayhemSync")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll() unexpected error: %v", err)
	}
	payload, err := json.Marshal(map[string]string{"apiBase": apiBase})
	if err != nil {
		t.Fatalf("Marshal() unexpected error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), payload, 0o600); err != nil {
		t.Fatalf("WriteFile() unexpected error: %v", err)
	}
}

func TestLoadAcceptsAllowedAPIBaseURLs(t *testing.T) {
	cases := []string{
		"https://endpoints.estralinsight.com",
		"https://custom.example.com:8443/api",
		"http://localhost:3001",
		"http://LOCALHOST:3001",
		"http://127.0.0.1:3001",
		"http://[::1]:3001",
	}

	for _, apiBase := range cases {
		t.Run(apiBase, func(t *testing.T) {
			writeTestConfigJSON(t, apiBase)

			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("Load() unexpected error for %q: %v", apiBase, err)
			}
			if cfg.APIBase != apiBase {
				t.Fatalf("Load().APIBase = %q, want %q", cfg.APIBase, apiBase)
			}
		})
	}
}

func TestLoadRejectsDisallowedOrMalformedAPIBaseURLs(t *testing.T) {
	cases := []string{
		"http://example.com",
		"http://example.com:3001",
		"ftp://endpoints.estralinsight.com",
		"not-a-url",
		"://bad-url",
		"",
	}

	for _, apiBase := range cases {
		t.Run(apiBase, func(t *testing.T) {
			writeTestConfigJSON(t, apiBase)

			if _, err := config.Load(); err == nil {
				t.Fatalf("Load() expected error for %q, got nil", apiBase)
			}
		})
	}
}
