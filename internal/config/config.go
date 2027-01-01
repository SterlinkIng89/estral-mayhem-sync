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

// DefaultAPIBase is the default Estral Insight API base URL.
// It can be overridden at build time with -ldflags "-X github.com/SterlinkIng89/estral-mayhem-sync/internal/config.DefaultAPIBase=<url>".
var DefaultAPIBase = "https://endpoints.estralinsight.com"

const (
	dirName  = "EstralMayhemSync"
	fileName = "config.json"
)

// Config holds persisted agent settings and the device pairing token.
type Config struct {
	APIBase   string `json:"apiBase"`
	Token     string `json:"token"`
	AutoStart bool   `json:"autoStart"`
}

func defaultConfig() Config {
	return Config{
		APIBase: DefaultAPIBase,
	}
}

func configDir() (string, error) {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return "", errors.New("config: APPDATA environment variable is not set")
	}
	return filepath.Join(appData, dirName), nil
}

// Dir returns %APPDATA%\EstralMayhemSync, creating it with mode 0700 if needed.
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
		return Config{}, fmt.Errorf("config: invalid apiBase in %q: %w", cfgPath, err)
	}
	return cfg, nil
}

func validateAPIBase(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("parse URL %q: %w", rawURL, err)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("URL %q is missing host", rawURL)
	}
	if strings.EqualFold(u.Scheme, "https") {
		return nil
	}
	if strings.EqualFold(u.Scheme, "http") {
		if strings.EqualFold(host, "localhost") {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("URL %q must use https or a loopback http host", rawURL)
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
