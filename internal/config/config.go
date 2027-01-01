package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Mode selects the runtime environment ("dev" or "prod").
// Release builds override it to "prod" via -ldflags.
var Mode = "dev"

// DefaultAPIBase is the default production Estral Insight API base URL.
var DefaultAPIBase = "https://endpoints.estralinsight.com"

// DefaultDevAPIBase is the default local development API base URL.
var DefaultDevAPIBase = "http://localhost:3001"

const (
	dirName    = "EstralMayhemSync"
	devDirName = "EstralMayhemSync-Dev"
	fileName   = "config.json"
)

// IsDev reports whether the agent is running in development mode.
func IsDev() bool {
	return Mode == "dev"
}

// Config holds persisted agent settings and the device pairing token.
type Config struct {
	APIBase   string `json:"apiBase"`
	Token     string `json:"token"`
	AutoStart bool   `json:"autoStart"`
}

func defaultConfig() Config {
	apiBase := DefaultAPIBase
	if IsDev() {
		apiBase = DefaultDevAPIBase
	}
	return Config{
		APIBase: apiBase,
	}
}

func configDir() (string, error) {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return "", errors.New("config: APPDATA environment variable is not set")
	}
	name := dirName
	if IsDev() {
		name = devDirName
	}
	return filepath.Join(appData, name), nil
}

// Dir returns the environment-specific %APPDATA% directory, creating it with mode 0700 if needed.
func Dir() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("config: create directory %q: %w", dir, err)
	}
	return dir, nil
}

// Load reads config.json from Dir and returns defaults when the file is missing.
func Load() (Config, error) {
	dir, err := configDir()
	if err != nil {
		return Config{}, err
	}

	cfgPath := filepath.Join(dir, fileName)
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultConfig(), nil
		}
		return Config{}, fmt.Errorf("config: read %q: %w", cfgPath, err)
	}

	cfg := defaultConfig()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("config: parse %q: %w", cfgPath, err)
	}
	if err := validateAPIBase(cfg.APIBase); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func validateAPIBase(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return fmt.Errorf("config: invalid apiBase %q", rawURL)
	}
	if strings.EqualFold(u.Scheme, "https") {
		return nil
	}
	if strings.EqualFold(u.Scheme, "http") {
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("config: apiBase %q must use https (or http for loopback)", rawURL)
}

// Save atomically writes c to config.json using a temporary file and rename with mode 0600.
func Save(c Config) (err error) {
	dir, err := Dir()
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("config: marshal: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "config-*.tmp")
	if err != nil {
		return fmt.Errorf("config: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()

	if err = tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: chmod temp file: %w", err)
	}
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: write temp file: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: sync temp file: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("config: close temp file: %w", err)
	}

	cfgPath := filepath.Join(dir, fileName)
	if err = os.Rename(tmpName, cfgPath); err != nil {
		return fmt.Errorf("config: replace %q: %w", cfgPath, err)
	}
	return nil
}
